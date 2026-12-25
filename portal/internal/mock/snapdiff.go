package mock

// Demo data for the snapshot change summaries: the newest pairs show typical cases (few
// changes, time stamps only, mass deletion, ransomware-like pattern); older pairs
// "calculate" one after the other to show progress.

import (
	"context"
	"fmt"
	"hash/fnv"
	"math/rand"
	"sort"
	"strings"
	"sync"
	"time"

	"nasportal/internal/model"
	"nasportal/internal/priv"
	"nasportal/internal/snapdiff"
	"nasportal/internal/snapshots"
)

var _ priv.SnapdiffBackend = (*Source)(nil)

type mockDiffState struct {
	mu    sync.Mutex
	since time.Time
	memo  map[string]mockPair
}

type mockPair struct {
	sum snapdiff.Summary
	st  snapdiff.Stored
}

type pairRef struct {
	from, to         string
	fromTime, toTime int64
	idx              int // 0 = newest
}

// pairs lists the pairs of a group, newest first, and the name of the oldest snapshot.
func (s *Source) mockPairs(group string) ([]pairRef, string, bool) {
	s.mu.Lock()
	names := s.allSnapNames(time.Now())
	s.mu.Unlock()
	var snaps []model.Snapshot
	gs, _ := snapshots.Group(names, time.Now(), 0, time.Local)
	for _, g := range gs {
		if g.Name == group {
			snaps = g.Snapshots
		}
	}
	if len(snaps) == 0 {
		return nil, "", false
	}
	var out []pairRef
	for i := 0; i+1 < len(snaps); i++ { // snaps is newest first
		out = append(out, pairRef{from: snaps[i+1].Name, to: snaps[i].Name, fromTime: snaps[i+1].Time, toTime: snaps[i].Time, idx: i})
	}
	return out, snaps[len(snaps)-1].Name, true
}

func hashOf(s string) uint32 {
	h := fnv.New32a()
	h.Write([]byte(s))
	return h.Sum32()
}

// doneCount: how many of the newest pairs are calculated by now.
func (s *Source) mockDone(total int) int {
	st := &s.sdiff
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.since.IsZero() {
		st.since = time.Now()
	}
	n := 8 + int(time.Since(st.since)/(1500*time.Millisecond))
	return min(n, total)
}

func (s *Source) SnapdiffSummary(_ context.Context, group string) (snapdiff.Report, error) {
	s.mu.Lock()
	names := s.allSnapNames(time.Now())
	s.mu.Unlock()
	gs, _ := snapshots.Group(names, time.Now(), 0, time.Local)
	rep := snapdiff.Report{Groups: []snapdiff.GroupReport{}}
	found := group == ""
	for _, g := range gs {
		if group != "" && g.Name != group {
			continue
		}
		found = true
		pairs, oldest, _ := s.mockPairs(g.Name)
		done := s.mockDone(len(pairs))
		gr := snapdiff.GroupReport{Group: g.Name, Total: len(pairs), Running: done < len(pairs), Pairs: []snapdiff.PairStatus{}}
		for _, p := range pairs {
			ps := snapdiff.PairStatus{From: p.from, To: p.to}
			switch {
			case p.idx < done:
				m := s.mockPair(g.Name, p)
				sum := m.sum
				ps.State, ps.Summary = "ready", &sum
				gr.Computed++
			case p.idx == done:
				ps.State = "running"
			default:
				ps.State = "pending"
			}
			gr.Pairs = append(gr.Pairs, ps)
		}
		gr.Pairs = append(gr.Pairs, snapdiff.PairStatus{To: oldest, State: "oldest"})
		rep.Groups = append(rep.Groups, gr)
	}
	if !found {
		return rep, model.Errorf(model.KindNotFound, "no snapshots of %q", group)
	}
	return rep, nil
}

func (s *Source) SnapdiffCompute(ctx context.Context, group string) (snapdiff.Report, error) {
	return s.SnapdiffSummary(ctx, group)
}

func (s *Source) SnapdiffDetail(_ context.Context, q snapdiff.Query) (snapdiff.Page, error) {
	g, _, ok := snapshots.ParseName(q.To, time.Local)
	if !ok || strings.Contains(q.To, "/") {
		return snapdiff.Page{}, model.Errorf(model.KindNotFound, "snapshot %q does not exist", q.To)
	}
	pairs, _, ok := s.mockPairs(g)
	if !ok {
		return snapdiff.Page{}, model.Errorf(model.KindNotFound, "snapshot %q does not exist", q.To)
	}
	for _, p := range pairs {
		if p.to != q.To {
			continue
		}
		if q.From != "" && q.From != p.from {
			return snapdiff.Page{}, model.Errorf(model.KindInvalid, "only the change since the previous snapshot (%s) is available", p.from)
		}
		if p.idx >= s.mockDone(len(pairs)) {
			return snapdiff.Page{}, model.Errorf(model.KindBusy, "the changes of %s are not calculated yet", q.To)
		}
		m := s.mockPair(g, p)
		return snapdiff.SelectPage(m.sum, m.st, q), nil
	}
	return snapdiff.Page{}, model.Errorf(model.KindInvalid, "%q is the oldest snapshot, there is nothing to compare it with", q.To)
}

func (s *Source) mockPair(group string, p pairRef) mockPair {
	st := &s.sdiff
	st.mu.Lock()
	defer st.mu.Unlock()
	if m, ok := st.memo[p.to]; ok {
		return m
	}
	if st.memo == nil {
		st.memo = map[string]mockPair{}
	}
	m := buildMockPair(group, p)
	st.memo[p.to] = m
	return m
}

type scen struct {
	created, modified, deleted, renamed, meta int
	delDir                                    string
	flags                                     []string
	cut                                       int // items that did not fit
	grow                                      int64
	partial                                   bool
}

func scenarioFor(group string, idx int, h uint32) scen {
	switch {
	case group == "share" && idx == 0:
		return scen{created: 3, modified: 5, meta: 12, grow: 12 << 20}
	case group == "share" && idx == 1:
		return scen{meta: 197}
	case group == "share" && idx == 2:
		return scen{deleted: 212, meta: 9, delDir: "Projekte/Alt-2019", flags: []string{snapdiff.FlagMassDelete}}
	case group == "share" && idx == 3:
		return scen{created: 9800, modified: 4511, meta: 2400, grow: 23 << 30, cut: 12311, flags: []string{snapdiff.FlagBigGrowth}}
	case group == "share" && idx == 4:
		return scen{modified: 1240, renamed: 1240, flags: []string{snapdiff.FlagMassChange, snapdiff.FlagManyRename}, grow: 3 << 20}
	case group == "share" && idx == 5:
		return scen{created: 40, modified: 3000, partial: true, flags: []string{snapdiff.FlagPartial}, grow: 80 << 20}
	case group == "photo" && idx == 0:
		return scen{created: 140, meta: 140, grow: 4200 << 20}
	case group == "homes" && idx == 0:
		return scen{modified: 2, meta: 21751}
	}
	switch h % 4 {
	case 0:
		return scen{meta: int(h%40) + 1}
	case 1:
		return scen{created: int(h%6) + 1, modified: int(h%9) + 1, grow: int64(h%90+1) << 20}
	case 2:
		return scen{modified: int(h%12) + 1, deleted: int(h%3) + 1, grow: int64(h%20) << 20}
	}
	return scen{created: int(h % 3), modified: int(h%4) + 1, renamed: int(h % 2), grow: int64(h%30) << 19}
}

func buildMockPair(group string, p pairRef) mockPair {
	h := hashOf(p.to)
	sc := scenarioFor(group, p.idx, h)
	r := rand.New(rand.NewSource(int64(h)))
	sum := snapdiff.Summary{Version: snapdiff.Version, From: p.from, To: p.to, FromTime: p.fromTime, ToTime: p.toTime,
		Computed: p.toTime + 40, Flags: sc.flags, Partial: sc.partial, Truncated: sc.cut, Top: []snapdiff.TopDir{}}
	if sc.flags == nil {
		sum.Flags = []string{}
	}
	if sc.created+sc.modified+sc.deleted+sc.renamed == 0 {
		sum.Flags = append(sum.Flags, snapdiff.FlagNothing)
	}
	sum.Counts = snapdiff.Counts{Created: sc.created, Modified: sc.modified, Deleted: sc.deleted, Renamed: sc.renamed, MetadataOnly: sc.meta}
	if sc.delDir != "" {
		sum.Counts.DirsDeleted = 6
	}
	pools := []struct {
		dir, name, ext string
		min, max       int64
	}{
		{"Fotos/2026", "IMG_%04d", ".jpg", 3 << 20, 6 << 20},
		{"Dokumente/Verträge", "Vertrag %d", ".pdf", 100 << 10, 900 << 10},
		{"Projekte/nasportal", "notizen-%d", ".md", 1 << 10, 40 << 10},
		{"Musik/Alben", "Titel %02d", ".flac", 20 << 20, 40 << 20},
	}
	var items []snapdiff.Item
	var added, removed int64
	mt := func() int64 { return p.toTime - int64(r.Intn(3500)) }
	old := func() int64 { return p.fromTime - int64(r.Intn(86400*400)) }
	n := 0
	mk := func(kind string, count int, big bool) {
		for i := 0; i < count; i++ {
			pl := pools[(h+uint32(n))%uint32(len(pools))]
			size := pl.min + r.Int63n(pl.max-pl.min)
			if sc.grow > 0 && kind == snapdiff.KindCreated && count > 0 {
				size = max(1, sc.grow/int64(sc.created+1))
			}
			n++
			it := snapdiff.Item{Path: fmt.Sprintf("%s/"+pl.name+"%s", pl.dir, n, pl.ext), Kind: kind, Type: "file"}
			switch kind {
			case snapdiff.KindCreated:
				it.After = &snapdiff.Side{Size: size, MTime: mt()}
				added += size
			case snapdiff.KindDeleted:
				it.Before = &snapdiff.Side{Size: size, MTime: old()}
				removed += size
			case snapdiff.KindModified:
				grow := size / int64(5+r.Intn(20))
				it.Before = &snapdiff.Side{Size: size, MTime: old()}
				it.After = &snapdiff.Side{Size: size + grow, MTime: mt()}
				added += grow
			case snapdiff.KindRenamed:
				it.From = it.Path
				it.Path += ".locked"
				if group == "share" && p.idx == 4 {
					it.From = strings.TrimSuffix(it.Path, ".locked")
				}
				it.After = &snapdiff.Side{Size: size, MTime: mt()}
				it.Before = &snapdiff.Side{Size: size, MTime: old()}
			}
			items = append(items, it)
		}
	}
	if sc.delDir != "" {
		var total int64
		for i := 0; i < 24; i++ {
			size := int64(40<<20) + r.Int63n(300<<20)
			total += size
			items = append(items, snapdiff.Item{Path: fmt.Sprintf("%s/Video/Aufnahme %02d.mkv", sc.delDir, i+1), Kind: snapdiff.KindDeleted, Type: "file", Before: &snapdiff.Side{Size: size, MTime: old()}})
		}
		items = append(items, snapdiff.Item{Path: sc.delDir, Kind: snapdiff.KindDeleted, Type: "dir", Files: 24, Bytes: total})
		removed += total
		sc.deleted -= 24
	}
	mk(snapdiff.KindDeleted, min(sc.deleted, 300), false)
	mk(snapdiff.KindCreated, min(sc.created, 1500), true)
	mk(snapdiff.KindModified, min(sc.modified, 400), false)
	mk(snapdiff.KindRenamed, min(sc.renamed, 100), false)
	if sc.created+sc.modified+sc.deleted+sc.renamed > len(items) && sc.cut == 0 {
		// fewer items than counted: the list is cut
		sum.Truncated = sc.created + sc.modified + sc.deleted + sc.renamed - len(items)
	}
	sort.SliceStable(items, func(i, j int) bool {
		if (items[i].Kind == snapdiff.KindDeleted) != (items[j].Kind == snapdiff.KindDeleted) {
			return items[i].Kind == snapdiff.KindDeleted
		}
		return mockWeight(items[i]) > mockWeight(items[j])
	})
	if len(items) > 2000 {
		items = items[:2000]
	}
	sum.Bytes = snapdiff.Bytes{Added: max(added, sc.grow), Removed: removed}
	sum.Bytes.Delta = sum.Bytes.Added - sum.Bytes.Removed
	// where
	byDir := map[string]*snapdiff.TopDir{}
	for _, it := range items {
		if it.Type == "dir" {
			continue
		}
		d := it.Path[:strings.LastIndex(it.Path, "/")]
		t := byDir[d]
		if t == nil {
			t = &snapdiff.TopDir{Dir: d}
			byDir[d] = t
		}
		switch it.Kind {
		case snapdiff.KindCreated:
			t.Created++
			t.Bytes += it.After.Size
		case snapdiff.KindModified:
			t.Modified++
			t.Bytes += it.After.Size - it.Before.Size
		case snapdiff.KindDeleted:
			t.Deleted++
			t.Bytes += it.Before.Size
		case snapdiff.KindRenamed:
			t.Renamed++
		}
	}
	for _, t := range byDir {
		sum.Top = append(sum.Top, *t)
	}
	sort.Slice(sum.Top, func(i, j int) bool { return sum.Top[i].Bytes > sum.Top[j].Bytes })
	if len(sum.Top) > 8 {
		sum.Top = sum.Top[:8]
	}
	// ignored entries
	meta := []snapdiff.Item{}
	for i := 0; i < min(sc.meta, 500); i++ {
		meta = append(meta, snapdiff.Item{Path: fmt.Sprintf("Fotos/2025/IMG_%04d.jpg", i+1), Kind: snapdiff.KindMeta, Type: "file", After: &snapdiff.Side{Size: 4 << 20, MTime: p.fromTime - 86400*30}})
	}
	if sc.meta > len(meta) {
		sum.MetaTruncated = sc.meta - len(meta)
	}
	return mockPair{sum: sum, st: snapdiff.Stored{Items: items, Meta: meta}}
}

func mockWeight(it snapdiff.Item) int64 {
	if it.Type == "dir" {
		return it.Bytes
	}
	var w int64
	if it.Before != nil {
		w = it.Before.Size
	}
	if it.After != nil && it.After.Size > w {
		w = it.After.Size
	}
	return w
}
