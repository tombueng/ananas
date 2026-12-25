package backup

// Files of kopia-run for the amount display (format binding):
//
//	/var/lib/kopia/<job>.sizes   per source "path TAB bytes TAB files TAB epoch"
//	                                   (estimate with "kopia snapshot estimate"; per path the newest wins)
//	/var/lib/kopia/<job>.done    per finished source of the running pass
//	                                   "epoch TAB path TAB total_b TAB uploaded_b TAB files";
//	                                   deleted after a run with rc=0, stays after a pause or abort

import (
	"slices"
	"strconv"
	"strings"
)

// Size is the estimated size of a source.
type Size struct {
	Bytes, Files, T int64
}

// ParseSizes reads <job>.sizes; broken lines are skipped.
func ParseSizes(text string) map[string]Size {
	m := map[string]Size{}
	for _, z := range strings.Split(text, "\n") {
		p := strings.Split(strings.TrimRight(z, "\r"), "\t")
		if len(p) < 4 || p[0] == "" {
			continue
		}
		b, e1 := strconv.ParseInt(strings.TrimSpace(p[1]), 10, 64)
		n, e2 := strconv.ParseInt(strings.TrimSpace(p[2]), 10, 64)
		t, e3 := strconv.ParseInt(strings.TrimSpace(p[3]), 10, 64)
		if e1 != nil || e2 != nil || e3 != nil || b < 0 || n < 0 {
			continue
		}
		if old, ok := m[p[0]]; ok && old.T > t {
			continue
		}
		m[p[0]] = Size{Bytes: b, Files: n, T: t}
	}
	return m
}

// DoneRow is a finished source of the running pass.
type DoneRow struct {
	T      int64
	Path   string
	TotalB int64 // scanned: new (hashed) + unchanged (cached)
	UpB    int64
	Files  int64
}

// ParseDone reads <job>.done. Per path the newest line counts; the
// result is ordered by time.
func ParseDone(text string) []DoneRow {
	var out []DoneRow
	for _, z := range strings.Split(text, "\n") {
		p := strings.Split(strings.TrimRight(z, "\r"), "\t")
		if len(p) < 5 || p[1] == "" {
			continue
		}
		t, e1 := strconv.ParseInt(strings.TrimSpace(p[0]), 10, 64)
		g, e2 := strconv.ParseInt(strings.TrimSpace(p[2]), 10, 64)
		h, e3 := strconv.ParseInt(strings.TrimSpace(p[3]), 10, 64)
		n, e4 := strconv.ParseInt(strings.TrimSpace(p[4]), 10, 64)
		if e1 != nil || e2 != nil || e3 != nil || e4 != nil || g < 0 || h < 0 {
			continue
		}
		f := DoneRow{T: t, Path: p[1], TotalB: g, UpB: h, Files: max(n, 0)}
		if i := slices.IndexFunc(out, func(x DoneRow) bool { return x.Path == f.Path }); i >= 0 {
			if out[i].T > f.T {
				continue
			}
			out = slices.Delete(out, i, i+1)
		}
		out = append(out, f)
	}
	slices.SortStableFunc(out, func(a, b DoneRow) int { return int(a.T - b.T) })
	return out
}
