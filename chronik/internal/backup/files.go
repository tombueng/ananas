// Package backup evaluates what kopia-run (package nasmelder) records:
//
//	/run/kopia/kopia-<job>.progress    last progress line
//	/run/kopia/kopia-<job>.source      "<no> TAB <count> TAB <path>"
//	/run/kopia/kopia-<job>.run.json    running run (start, finished sources)
//	/var/lib/kopia/<job>.runs         one JSON line per run
//	/var/lib/kopia/<job>.history      older form, follow-up runs only
//	/var/lib/kopia/<job>.ok           last complete run (modification time)
//	/var/lib/kopia/<job>.folders      backed-up folders, one per line
package backup

import (
	"encoding/json"

	"ananas-chronik/internal/legacy"

	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Source is the result of one source in a run.
type Source struct {
	Path           string `json:"path"`
	ReadB          int64  `json:"read_b"`
	UnchangedB     int64  `json:"unchanged_b"`
	UploadedB      int64  `json:"uploaded_b"`
	Files          int64  `json:"files"`
	FilesUnchanged int64  `json:"files_unchanged"`
	Seconds        int64  `json:"seconds"`
	Done           *bool  `json:"done,omitempty"`
}

// Run is one line of <job>.runs.
type Run struct {
	Job     string   `json:"job,omitempty"`
	Start   int64    `json:"start"`
	End     int64    `json:"end"`
	RC      int      `json:"rc"`
	Folders []string `json:"folders,omitempty"`
	Sources []Source `json:"sources"`
}

// Sums over all sources of the run.
func (l Run) Sums() (read, unchanged, uploaded int64) {
	for _, q := range l.Sources {
		read += q.ReadB
		unchanged += q.UnchangedB
		uploaded += q.UploadedB
	}
	return
}

// runningRun is the content of <job>.run.json.
type runningRun struct {
	Start        int64    `json:"start"`
	SourcesTotal int      `json:"sources_total"`
	Folders      []string `json:"folders"`
	Sources      []Source `json:"sources"`
	Current      struct {
		No    int    `json:"no"`
		Path  string `json:"path"`
		Start int64  `json:"start"`
	} `json:"current"`
}

// ParseRuns reads <job>.runs; broken lines are skipped.
func ParseRuns(text string) []Run {
	var out []Run
	for _, z := range strings.Split(text, "\n") {
		var l Run
		if strings.TrimSpace(z) == "" || json.Unmarshal(legacy.Normalize([]byte(z)), &l) != nil || l.End <= 0 {
			continue
		}
		out = append(out, l)
	}
	slices.SortStableFunc(out, func(a, b Run) int { return int(a.End - b.End) })
	return out
}

// Progress is a progress line of "kopia snapshot create".
type Progress struct {
	Files, FilesUnchanged                int64
	ReadB, UnchangedB, UploadedB, TotalB int64
	Percent                              float64
}

var rowRe = regexp.MustCompile(`(\d+) hashed \(([^)]*)\), (\d+) cached \(([^)]*)\), uploaded (.+?)(?:, estimating\.*|, estimated (.+?) \(([\d.]+)%\)(?: (\S+) left)?)?\s*$`)

var units = map[string]float64{"B": 1, "KB": 1e3, "MB": 1e6, "GB": 1e9, "TB": 1e12, "PB": 1e15,
	"KiB": 1 << 10, "MiB": 1 << 20, "GiB": 1 << 30, "TiB": 1 << 40}

func bytesFrom(s string) int64 {
	f := strings.Fields(s)
	if len(f) != 2 {
		return 0
	}
	n, err := strconv.ParseFloat(f[0], 64)
	if err != nil {
		return 0
	}
	return int64(n*units[f[1]] + 0.5)
}

// ParseProgress reads the last progress line of the text.
func ParseProgress(text string) (Progress, bool) {
	rows := strings.FieldsFunc(text, func(r rune) bool { return r == '\n' || r == '\r' })
	for i := len(rows) - 1; i >= 0; i-- {
		m := rowRe.FindStringSubmatch(rows[i])
		if m == nil {
			continue
		}
		var f Progress
		f.Files, _ = strconv.ParseInt(m[1], 10, 64)
		f.ReadB = bytesFrom(m[2])
		f.FilesUnchanged, _ = strconv.ParseInt(m[3], 10, 64)
		f.UnchangedB = bytesFrom(m[4])
		f.UploadedB = bytesFrom(m[5])
		if m[6] != "" {
			f.TotalB = bytesFrom(m[6])
			f.Percent, _ = strconv.ParseFloat(m[7], 64)
		}
		return f, true
	}
	return Progress{}, false
}

// HistoryRuns joins the lines of <job>.history (one per source) into
// runs: a new run begins when a source repeats
// or more than 24 hours lie between.
func HistoryRuns(text string) []Run {
	type entry struct {
		t int64
		q Source
	}
	var es []entry
	for _, z := range strings.Split(text, "\n") {
		p := strings.SplitN(z, "\t", 3)
		if len(p) != 3 {
			continue
		}
		t, err := strconv.ParseInt(p[0], 10, 64)
		f, ok := ParseProgress(p[2])
		if err != nil || !ok {
			continue
		}
		es = append(es, entry{t, Source{Path: p[1], ReadB: f.ReadB, UnchangedB: f.UnchangedB,
			UploadedB: f.UploadedB, Files: f.Files + f.FilesUnchanged, FilesUnchanged: f.FilesUnchanged}})
	}
	slices.SortStableFunc(es, func(a, b entry) int { return int(a.t - b.t) })
	var out []Run
	seen := map[string]bool{}
	for _, e := range es {
		if len(out) == 0 || seen[e.q.Path] || e.t-out[len(out)-1].End > 86400 {
			out = append(out, Run{Start: e.t, End: e.t})
			seen = map[string]bool{}
		}
		l := &out[len(out)-1]
		l.End = e.t
		l.Sources = append(l.Sources, e.q)
		seen[e.q.Path] = true
	}
	return out
}
