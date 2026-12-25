// Package pakete reads the Debian changelog of an installed package, so an
// update in the timeline can show what changed between two versions. Only
// the local copy under /usr/share/doc is read, nothing is fetched.
package packages

import (
	"bufio"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// DocRoot is where the package documentation lives.
var DocRoot = "/usr/share/doc"

// Limits: entries returned without a known "from" version, and bytes read.
const (
	maxEntries = 40
	noFromMax  = 8
	maxBytes   = 8 << 20
)

var (
	nameRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]{0,100}$`)
	archRe   = regexp.MustCompile(`^[a-z0-9-]{1,20}$`)
	headRe   = regexp.MustCompile(`^(\S+) \(([^)]+)\) ([^;]*);`)
	trailRe  = regexp.MustCompile(`^ -- (.*?) <[^>]*>\s+(.+)$`)
	cveRe    = regexp.MustCompile(`CVE-\d{4}-\d{4,}`)
	bugRe    = regexp.MustCompile(`(?i)closes:\s*((?:#?\d+[,\s]*)+)`)
	bugNumRe = regexp.MustCompile(`\d+`)
)

// ErrNotFound: no changelog for this package on the system.
var ErrNotFound = errors.New("no changelog")

// Entry is one version in the changelog.
type Entry struct {
	Version string   `json:"version"`
	Dist    string   `json:"dist"`
	Author  string   `json:"author,omitempty"` // name only, no address
	Date    int64    `json:"date,omitempty"`
	Text    string   `json:"text"`
	CVEs    []string `json:"cves,omitempty"`
	Bugs    []string `json:"bugs,omitempty"` // Debian bug numbers (Closes:)
}

// Changelog is the answer for one package.
type Changelog struct {
	Name     string  `json:"name"`
	Source   string  `json:"source"`
	From     string  `json:"from,omitempty"`
	To       string  `json:"to,omitempty"`
	Complete bool    `json:"complete"` // all entries between from and to are included
	Debian   bool    `json:"debian"`   // built for a Debian suite (links to the Debian trackers make sense)
	Security bool    `json:"security"` // at least one entry came through the security archive
	Entries  []Entry `json:"entries"`
	File     string  `json:"file"`
}

// ValidName reports whether name can be a Debian package name.
func ValidName(name string) bool { return nameRe.MatchString(name) }

// Read returns the entries after "from" up to and including "to". Without a
// match for "to" it starts at the newest entry; without a match for "from"
// it returns at most a few entries.
func Read(name, arch, from, to string) (Changelog, error) {
	if !ValidName(name) || (arch != "" && !archRe.MatchString(arch)) {
		return Changelog{}, errors.New("invalid package name")
	}
	dir := filepath.Join(DocRoot, name)
	var cands []string
	if arch != "" {
		cands = append(cands, "changelog.Debian."+arch+".gz")
	}
	cands = append(cands, "changelog.Debian.gz", "changelog.gz", "changelog.Debian", "changelog")
	var f *os.File
	var path string
	for _, c := range cands {
		p := filepath.Join(dir, c)
		// the doc dir may be a symlink to the one of the source package;
		// it must stay below DocRoot
		real, err := filepath.EvalSymlinks(p)
		if err != nil || !strings.HasPrefix(real, filepath.Clean(DocRoot)+string(filepath.Separator)) {
			continue
		}
		if f, err = os.Open(real); err == nil {
			path = p
			break
		}
	}
	if f == nil {
		return Changelog{}, ErrNotFound
	}
	defer f.Close()
	var r io.Reader = f
	if strings.HasSuffix(path, ".gz") {
		gz, err := gzip.NewReader(f)
		if err != nil {
			return Changelog{}, err
		}
		defer gz.Close()
		r = gz
	}
	all, source := parse(io.LimitReader(r, maxBytes))
	out := Changelog{Name: name, Source: source, From: from, To: to, File: path, Entries: []Entry{}}
	if len(all) == 0 {
		return out, nil
	}
	start := 0
	for i, e := range all {
		if to != "" && e.Version == to {
			start = i
			break
		}
	}
	end := -1
	for i := start; i < len(all); i++ {
		if from != "" && all[i].Version == from {
			end = i
			break
		}
	}
	if end >= 0 {
		out.Complete = true
	} else {
		end = start + noFromMax
	}
	if end > len(all) {
		end = len(all)
	}
	if end-start > maxEntries {
		end, out.Complete = start+maxEntries, false
	}
	out.Entries = append(out.Entries, all[start:end]...)
	for _, e := range out.Entries {
		if isDebianSuite(e.Dist) {
			out.Debian = true
		}
		if strings.Contains(e.Dist, "security") {
			out.Security = true
		}
	}
	return out, nil
}

// parse returns the entries, newest first, and the source package name
// from the first header.
func parse(r io.Reader) ([]Entry, string) {
	var out []Entry
	source := ""
	var cur *Entry
	var body []string
	flush := func() {
		if cur != nil {
			cur.Text = strings.TrimRight(strings.Join(trimIndent(body), "\n"), "\n ")
			cur.CVEs = uniq(cveRe.FindAllString(cur.Text, -1))
			for _, m := range bugRe.FindAllStringSubmatch(cur.Text, -1) {
				cur.Bugs = append(cur.Bugs, bugNumRe.FindAllString(m[1], -1)...)
			}
			cur.Bugs = uniq(cur.Bugs)
			out = append(out, *cur)
		}
		cur, body = nil, nil
	}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if m := headRe.FindStringSubmatch(line); m != nil && !strings.HasPrefix(line, " ") {
			flush()
			cur = &Entry{Version: m[2], Dist: strings.TrimSpace(m[3])}
			if source == "" {
				source = m[1]
			}
			continue
		}
		if cur == nil {
			continue
		}
		if m := trailRe.FindStringSubmatch(line); m != nil {
			cur.Author = strings.TrimSpace(m[1])
			for _, layout := range []string{time.RFC1123Z, "Mon, _2 Jan 2006 15:04:05 -0700", "Mon, 2 Jan 2006 15:04:05 -0700"} {
				if t, err := time.Parse(layout, strings.TrimSpace(m[2])); err == nil {
					cur.Date = t.Unix()
					break
				}
			}
			flush()
			continue
		}
		body = append(body, line)
	}
	flush()
	return out, source
}

// trimIndent drops leading/trailing empty lines and the common two-space indent.
func trimIndent(lines []string) []string {
	for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = strings.TrimPrefix(l, "  ")
	}
	return out
}

func uniq(v []string) []string {
	if len(v) == 0 {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, x := range v {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	sort.Strings(out)
	return out
}

func isDebianSuite(dist string) bool {
	for _, d := range strings.Fields(dist) {
		d = strings.SplitN(d, "-", 2)[0]
		switch d {
		case "unstable", "sid", "experimental", "testing", "stable", "oldstable", "forky", "trixie", "bookworm", "bullseye", "buster", "duke":
			return true
		}
	}
	return false
}
