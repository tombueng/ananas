// Package updates reads the apt logs and works out when the installed
// version was published (built).
package updates

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"ananas-chronik/internal/legacy"
	"ananas-chronik/internal/store"
)

const (
	kindPkg = "update.package"
	// kindPkgOld is the legacy German kind name; reading both is a safety net
	kindPkgOld = "update.paket"
	kindApp    = "update.app"
	marker     = "updates.bis" // key in the settings table (unchanged, stored data)
)

// Service collects and shows the update history.
type Service struct {
	Store *store.Store
	// Root is put in front of all paths (tests).
	Root string

	mu   sync.Mutex
	asOf string
}

// Pkg is the change of one package (data of the event update.package).
type Pkg struct {
	Pkg       string `json:"package"`
	Old       string `json:"old"`
	New       string `json:"new"`
	Action    string `json:"action"` // install upgrade downgrade reinstall remove purge
	Published int64  `json:"published"`
	// Source says where "published" comes from: changelog, package_file, files
	Source string `json:"source"`
	Auto   bool   `json:"auto"`
	Result string `json:"result"`

	arch string
}

// Operation is one block of history.log.
type Operation struct {
	Start, End int64
	Command    string
	Pkgs       []Pkg
}

var pkgRe = regexp.MustCompile(`([^ ,()]+):([a-z0-9-]+) \(([^)]*)\)`)

var actions = map[string]string{"Install": "install", "Upgrade": "upgrade", "Downgrade": "downgrade",
	"Reinstall": "reinstall", "Remove": "remove", "Purge": "purge"}

func when(s string) int64 {
	t, err := time.ParseInLocation("2006-01-02 15:04:05", strings.Join(strings.Fields(s), " "), time.Local)
	if err != nil {
		return 0
	}
	return t.Unix()
}

// Parse reads history.log. Dry runs (--dry-run) do not count.
func Parse(r io.Reader) ([]Operation, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 8<<20)
	var out []Operation
	var v Operation
	var requested, broken bool
	done := func() {
		if v.Start > 0 && !strings.Contains(v.Command, "--dry-run") {
			auto := strings.Contains(v.Command, "unattended-upgrade") && !requested
			for i := range v.Pkgs {
				v.Pkgs[i].Auto = auto
				v.Pkgs[i].Result = "ok"
				if broken {
					v.Pkgs[i].Result = "error"
				}
			}
			out = append(out, v)
		}
		v, requested, broken = Operation{}, false, false
	}
	for sc.Scan() {
		k, w, ok := strings.Cut(sc.Text(), ": ")
		if !ok {
			continue
		}
		switch k {
		case "Start-Date":
			done()
			v.Start = when(w)
		case "End-Date":
			v.End = when(w)
		case "Commandline":
			v.Command = w
		case "Requested-By":
			requested = true
		case "Error":
			broken = true
		default:
			a := actions[k]
			if a == "" {
				continue
			}
			for _, m := range pkgRe.FindAllStringSubmatch(w, -1) {
				p := Pkg{Pkg: m[1], arch: m[2], Action: a}
				t := strings.Split(m[3], ", ")
				switch a {
				case "upgrade", "downgrade":
					if len(t) >= 2 {
						p.Old, p.New = t[0], t[1]
					}
				case "remove", "purge":
					p.Old = t[0]
				default:
					p.New = t[0]
					if a == "reinstall" {
						p.Old = t[0]
					}
				}
				v.Pkgs = append(v.Pkgs, p)
			}
		}
	}
	done()
	return out, sc.Err()
}

func openFile(path string) (io.ReadCloser, error) {
	f, err := os.Open(path)
	if err != nil || !strings.HasSuffix(path, ".gz") {
		return f, err
	}
	z, err := gzip.NewReader(f)
	if err != nil {
		f.Close()
		return nil, err
	}
	return struct {
		io.Reader
		io.Closer
	}{z, f}, nil
}

// logs returns history.log* from the oldest to the newest.
func (d *Service) logs() []string {
	basis := d.Root + "/var/log/apt/history.log"
	l, _ := filepath.Glob(basis + ".*.gz")
	no := func(p string) int {
		n, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(p, basis+"."), ".gz"))
		return n
	}
	slices.SortFunc(l, func(a, b string) int { return no(b) - no(a) })
	return append(l, basis)
}

// Collect adopts new operations from the apt logs.
func (d *Service) Collect() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	asOf := ""
	if st, err := os.Stat(d.Root + "/var/log/apt/history.log"); err == nil {
		asOf = fmt.Sprint(st.ModTime().UnixNano(), "/", st.Size())
	}
	if asOf != "" && asOf == d.asOf {
		return nil
	}
	to, _ := strconv.ParseInt(d.Store.Remembered(marker), 10, 64)
	now := d.Store.Now().Unix()
	days, _ := d.Store.Limits()
	old := now - int64(days)*86400
	new := to
	open := false
	var inst map[string]string
	count := 0
	for _, path := range d.logs() {
		// do not unpack rotated files again that end before the read position
		if st, err := os.Stat(path); err != nil || st.ModTime().Unix() < to {
			continue
		}
		f, err := openFile(path)
		if err != nil {
			log.Printf("Update-Verlauf: %v", err)
			continue
		}
		vs, err := Parse(f)
		f.Close()
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		for _, v := range vs {
			if v.Start < to || v.Start < old || open {
				continue
			}
			if v.End == 0 {
				if now-v.Start < 6*3600 { // probably still running
					open = true
					continue
				}
				v.End = v.Start
			}
			for _, p := range v.Pkgs {
				if p.Action != "remove" && p.Action != "purge" {
					if inst == nil {
						inst = d.installed()
					}
					p.Published, p.Source = d.Published(p.Pkg, p.arch, p.New, v.End, inst)
				}
				j, err := json.Marshal(p)
				if err != nil {
					return err
				}
				_, ok, err := d.Store.Event(v.End, kindPkg, j, fmt.Sprintf("paket:%d:%s:%s:%s", v.Start, p.Pkg, p.arch, p.Action))
				if err != nil {
					return err
				}
				if ok {
					count++
				}
			}
			new = max(new, v.Start)
		}
	}
	if new != to {
		if err := d.Store.Remember(marker, strconv.FormatInt(new, 10)); err != nil {
			return err
		}
	}
	if count > 0 {
		log.Printf("update history: %d entries adopted", count)
	}
	if !open {
		d.asOf = asOf
	}
	return nil
}

// installed reads package:architecture -> version from the dpkg database.
func (d *Service) installed() map[string]string {
	m := map[string]string{}
	f, err := os.Open(d.Root + "/var/lib/dpkg/status")
	if err != nil {
		return m
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	var p, a, v string
	is := false
	for sc.Scan() {
		z := sc.Text()
		if z == "" {
			if is {
				m[p+":"+a] = v
			}
			p, a, v, is = "", "", "", false
			continue
		}
		if x, ok := strings.CutPrefix(z, "Package: "); ok {
			p = x
		} else if x, ok := strings.CutPrefix(z, "Architecture: "); ok {
			a = x
		} else if x, ok := strings.CutPrefix(z, "Version: "); ok {
			v = x
		} else if x, ok := strings.CutPrefix(z, "Status: "); ok {
			is = strings.HasSuffix(x, " installed")
		}
	}
	if is {
		m[p+":"+a] = v
	}
	return m
}

var binNMU = regexp.MustCompile(`\+b\d+$`)

// Published determines when the version was built:
//  1. date of its changelog entry under /usr/share/doc,
//  2. else (docs not installed) from the .deb in the apt cache,
//  3. else the newest modification time of the installed files. dpkg packages
//     clamp all times to SOURCE_DATE_EPOCH, i.e. the changelog date.
func (d *Service) Published(pkg, arch, version string, applied int64, inst map[string]string) (int64, string) {
	if version == "" || strings.ContainsAny(pkg+arch+version, "/\\*?[") {
		return 0, ""
	}
	doc := d.Root + "/usr/share/doc/" + pkg + "/"
	versions := []string{version}
	if o := binNMU.ReplaceAllString(version, ""); o != version {
		versions = append(versions, o)
	}
	for _, v := range versions {
		for _, n := range []string{"changelog.Debian." + arch + ".gz", "changelog.Debian.gz", "changelog.gz"} {
			if t := changelogDate(doc+n, v); t > 0 {
				return t, "changelog"
			}
		}
	}
	file := strings.ReplaceAll(version, ":", "%3a")
	for _, a := range []string{arch, "all"} {
		if t := debDate(d.Root + "/var/cache/apt/archives/" + pkg + "_" + file + "_" + a + ".deb"); t > 0 {
			return t, "package_file"
		}
	}
	for _, a := range []string{arch, "all"} {
		if inst[pkg+":"+a] != version {
			continue
		}
		if t := d.fileDate(pkg, arch, applied+60); t > 0 {
			return t, "files"
		}
	}
	return 0, ""
}

func changelogDate(path, version string) int64 {
	f, err := openFile(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	found := false
	head := " (" + version + ") "
	for sc.Scan() {
		z := sc.Text()
		if z != "" && z[0] != ' ' && z[0] != '\t' {
			if strings.Contains(z, head) {
				found = true
			}
			continue
		}
		if found && strings.HasPrefix(z, " -- ") {
			i := strings.Index(z, ">  ")
			if i < 0 {
				return 0
			}
			t, err := time.Parse("Mon, 2 Jan 2006 15:04:05 -0700", strings.Join(strings.Fields(z[i+3:]), " "))
			if err != nil {
				return 0
			}
			return t.Unix()
		}
	}
	return 0
}

// debDate reads the time of the first ar entry (debian-binary).
func debDate(path string) int64 {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	b := make([]byte, 36)
	if _, err := io.ReadFull(f, b); err != nil || string(b[:8]) != "!<arch>\n" {
		return 0
	}
	t, _ := strconv.ParseInt(strings.TrimSpace(string(b[24:36])), 10, 64)
	// 0 or very old: placeholder
	if t < 1_000_000_000 {
		return 0
	}
	return t
}

func (d *Service) fileDate(pkg, arch string, maxCount int64) int64 {
	b, err := os.ReadFile(d.Root + "/var/lib/dpkg/info/" + pkg + ":" + arch + ".list")
	if err != nil {
		b, err = os.ReadFile(d.Root + "/var/lib/dpkg/info/" + pkg + ".list")
	}
	if err != nil {
		return 0
	}
	var new int64
	for _, p := range strings.Split(string(b), "\n") {
		if p == "" || strings.HasPrefix(p, "/etc/") {
			continue
		}
		st, err := os.Lstat(d.Root + p)
		if err != nil || !st.Mode().IsRegular() {
			continue
		}
		if t := st.ModTime().Unix(); t > new && t <= maxCount && t > 1_000_000_000 {
			new = t
		}
	}
	return new
}

// Entry is one row of GET /v1/updates.
type Entry struct {
	T         int64  `json:"t"`
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Old       string `json:"old"`
	New       string `json:"new"`
	Action    string `json:"action"`
	Published int64  `json:"published"`
	DelayS    int64  `json:"delay_s"`
	Auto      bool   `json:"auto"`
	Result    string `json:"result"`
}

// Month summarises one month.
type Month struct {
	Month       string `json:"month"`
	Count       int    `json:"count"`
	DelayMedian int64  `json:"delay_median_s"`
}

// Statistics over the period.
type Statistics struct {
	Count       int     `json:"count"`
	DelayMedian int64   `json:"delay_median_s"`
	DelayMax    int64   `json:"delay_max_s"`
	PerMonth    []Month `json:"per_month"`
}

// Response of GET /v1/updates.
type Response struct {
	Entries    []Entry    `json:"entries"`
	Statistics Statistics `json:"statistics"`
}

// whenValue takes Unix seconds or RFC 3339 (Docker "Created").
func whenValue(raw json.RawMessage) int64 {
	var n float64
	if json.Unmarshal(raw, &n) == nil {
		return int64(max(n, 0))
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			return max(t.Unix(), 0)
		}
	}
	return 0
}

func median(l []int64) int64 {
	if len(l) == 0 {
		return 0
	}
	slices.Sort(l)
	m := len(l) / 2
	if len(l)%2 == 1 {
		return l[m]
	}
	return (l[m-1] + l[m]) / 2
}

func entry(e store.Event) (Entry, bool) {
	var x struct {
		Pkg       string          `json:"package"`
		Name      string          `json:"name"`
		Service   string          `json:"service"`
		Old       string          `json:"old"`
		New       string          `json:"new"`
		Action    string          `json:"action"`
		Published json.RawMessage `json:"published"`
		Auto      bool            `json:"auto"`
		Result    string          `json:"result"`
	}
	// wrong types of single fields keep the rest; old data has German keys
	_ = json.Unmarshal(legacy.Normalize(e.Data), &x)
	r := Entry{T: e.T, Old: x.Old, New: x.New, Action: x.Action, Auto: x.Auto, Result: resultName(x.Result),
		Published: whenValue(x.Published)}
	switch e.Kind {
	case kindPkg, kindPkgOld:
		r.Kind, r.Name = "package", x.Pkg
	case kindApp:
		r.Kind, r.Name = "app", x.Name
		if x.Service != "" && x.Service != x.Name {
			r.Name += "/" + x.Service
		}
		if r.Action == "" {
			r.Action = "upgrade"
		}
	default:
		return r, false
	}
	if r.Published > 0 {
		r.DelayS = max(r.T-r.Published, 0)
	}
	return r, true
}

// countsForDelay: reinstalling old packages says nothing about how fast
// updates arrive.
func countsForDelay(e Entry) bool {
	return e.Published > 0 && e.Action == "upgrade" && (e.Result == "" || e.Result == "ok")
}

// View composes GET /v1/updates; the statistics cover the whole period,
// limit only the list.
func (d *Service) View(from, to int64, limit int) (Response, error) {
	res := Response{Entries: []Entry{}, Statistics: Statistics{PerMonth: []Month{}}}
	var all []Entry
	for _, kind := range []string{kindPkg, kindPkgOld, kindApp} {
		es, err := d.Store.Events(kind, from, to, 20000)
		if err != nil {
			return res, err
		}
		for _, e := range es {
			if x, ok := entry(e); ok {
				all = append(all, x)
			}
		}
	}
	slices.SortStableFunc(all, func(a, b Entry) int { return int(b.T - a.T) })
	var delay []int64
	months := map[string]*Month{}
	perMonth := map[string][]int64{}
	var names []string
	for _, e := range all {
		m := time.Unix(e.T, 0).Local().Format("2006-01")
		if months[m] == nil {
			months[m] = &Month{Month: m}
			names = append(names, m)
		}
		months[m].Count++
		if countsForDelay(e) {
			delay = append(delay, e.DelayS)
			perMonth[m] = append(perMonth[m], e.DelayS)
			res.Statistics.DelayMax = max(res.Statistics.DelayMax, e.DelayS)
		}
	}
	res.Statistics.Count = len(all)
	res.Statistics.DelayMedian = median(delay)
	slices.Sort(names)
	for _, n := range names {
		months[n].DelayMedian = median(perMonth[n])
		res.Statistics.PerMonth = append(res.Statistics.PerMonth, *months[n])
	}
	res.Entries = append(res.Entries, all[:min(len(all), limit)]...)
	return res, nil
}

// resultName maps the German result words of older data to the English ones.
func resultName(r string) string {
	switch r {
	case "fehler":
		return "error"
	case "zurueckgerollt":
		return "rolled_back"
	case "nur_gemeldet":
		return "reported_only"
	}
	return r
}
