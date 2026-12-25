package snapdiff

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"nasportal/internal/model"
	"nasportal/internal/snapshots"
)

// Dumper feeds the dump lines of the change from -> to (snapshot names) to
// line until it returns false.
type Dumper func(ctx context.Context, from, to string, line func(string) bool) error

// PipeFunc runs first | second and passes the output of second on (sysexec.Pipe).
type PipeFunc func(ctx context.Context, first, second []string, read func(io.Reader) error) error

var errStop = errors.New("stopped")

// ReadLines calls fn for every line; lines longer than 1 MiB (huge extended
// attributes) are cut. It returns errStop when fn asks to stop.
func ReadLines(r io.Reader, fn func(string) bool) error {
	br := bufio.NewReaderSize(r, 256<<10)
	var long []byte
	for {
		b, prefix, err := br.ReadLine()
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		if prefix {
			if len(long) < 1<<20 {
				long = append(long, b...)
			}
			continue
		}
		if len(long) > 0 {
			b = append(long, b...)
			long = long[:0]
		}
		if !fn(string(b)) {
			return errStop
		}
	}
}

// BtrfsDumper reads the changes with `btrfs send --no-data -p … | btrfs receive
// --dump`; both only read metadata. With ionice and nice available they run
// with the lowest priority, so the share stays fast while it works.
func BtrfsDumper(dir string, pipe PipeFunc) Dumper {
	prefix := []string{}
	if _, err := exec.LookPath("nice"); err == nil {
		prefix = []string{"nice", "-n", "19"}
		if _, err := exec.LookPath("ionice"); err == nil {
			prefix = append([]string{"ionice", "-c", "3"}, prefix...)
		}
	}
	with := func(a ...string) []string { return append(append([]string{}, prefix...), a...) }
	return func(ctx context.Context, from, to string, line func(string) bool) error {
		err := pipe(ctx,
			with("btrfs", "send", "--no-data", "-q", "-p", filepath.Join(dir, from), filepath.Join(dir, to)),
			with("btrfs", "receive", "--dump"),
			func(r io.Reader) error { return ReadLines(r, line) })
		if errors.Is(err, errStop) {
			return nil
		}
		return err
	}
}

type failure struct {
	at  time.Time
	msg string
}

type snapRef struct {
	Name string
	Time int64
}

// Service computes and serves the change summaries of all groups.
type Service struct {
	Dir         string // snapshot folder
	Cache       Cache
	Dump        Dumper
	FS          FS
	Limits      Limits
	PairTimeout time.Duration // per pair (default 120 s)
	RunLimit    time.Duration // per run of the worker (default 30 min)
	RetryAfter  time.Duration // before a failed pair is tried again (default 1 h)
	Loc         *time.Location
	Now         func() time.Time

	mu        sync.Mutex
	queue     []string
	running   bool
	current   string
	curPair   string
	memo      map[string]Summary
	failed    map[string]failure
	lastPrune time.Time
	// retried is when Compute last cleared the failed pairs of a group.
	retried map[string]time.Time
	wg      sync.WaitGroup
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) loc() *time.Location {
	if s.Loc != nil {
		return s.Loc
	}
	return time.Local
}

func (s *Service) fsys() FS {
	if s.FS != nil {
		return s.FS
	}
	return DirFS{Dir: s.Dir}
}

func (s *Service) limits() Limits {
	if s.Limits.MaxOps == 0 {
		return DefaultLimits()
	}
	return s.Limits
}

func dflt(d, v time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return v
}

// groups lists the snapshots of every group, oldest first.
func (s *Service) groups() (map[string][]snapRef, error) {
	names, err := snapshots.List(s.Dir)
	if err != nil {
		return nil, err
	}
	gs, _ := snapshots.Group(names, s.now(), 0, s.loc())
	out := map[string][]snapRef{}
	for _, g := range gs {
		l := make([]snapRef, 0, len(g.Snapshots))
		for i := len(g.Snapshots) - 1; i >= 0; i-- {
			l = append(l, snapRef{g.Snapshots[i].Name, g.Snapshots[i].Time})
		}
		out[g.Name] = l
	}
	return out, nil
}

// summaryOf returns the stored summary of a pair (memory first, then disk).
func (s *Service) summaryOf(from, to string) (Summary, bool) {
	k := key(from, to)
	s.mu.Lock()
	if m, ok := s.memo[k]; ok {
		s.mu.Unlock()
		return m, true
	}
	s.mu.Unlock()
	m, err := s.Cache.LoadSummary(from, to)
	if err != nil {
		return Summary{}, false
	}
	s.mu.Lock()
	if s.memo == nil {
		s.memo = map[string]Summary{}
	}
	s.memo[k] = m
	s.mu.Unlock()
	return m, true
}

func (s *Service) failedRecently(k string) (failure, bool) {
	f, ok := s.failed[k]
	if ok && s.now().Sub(f.at) < dflt(s.RetryAfter, time.Hour) {
		return f, true
	}
	return failure{}, false
}

func (s *Service) report(name string, refs []snapRef) (GroupReport, int) {
	g := GroupReport{Group: name, Pairs: []PairStatus{}}
	pending := 0
	for i := len(refs) - 1; i >= 1; i-- {
		from, to := refs[i-1].Name, refs[i].Name
		g.Total++
		p := PairStatus{From: from, To: to}
		if sum, ok := s.summaryOf(from, to); ok {
			sum.FromTime, sum.ToTime = refs[i-1].Time, refs[i].Time
			p.State, p.Summary = "ready", &sum
			g.Computed++
		} else {
			k := key(from, to)
			s.mu.Lock()
			f, bad := s.failedRecently(k)
			cur := s.curPair == k
			s.mu.Unlock()
			switch {
			case bad:
				p.State, p.Error = "failed", f.msg
				g.Failed++
			case cur:
				p.State = "running"
				pending++
			default:
				p.State = "pending"
				pending++
			}
		}
		g.Pairs = append(g.Pairs, p)
	}
	if len(refs) > 0 {
		g.Pairs = append(g.Pairs, PairStatus{To: refs[0].Name, State: "oldest"})
	}
	s.mu.Lock()
	g.Running = s.running && (s.current == name || contains(s.queue, name))
	s.mu.Unlock()
	return g, pending
}

func contains(l []string, v string) bool {
	for _, x := range l {
		if x == v {
			return true
		}
	}
	return false
}

// Summary reports the progress and the summaries of one group ("" = all) and
// starts the calculation of missing pairs in the background.
func (s *Service) Summary(ctx context.Context, group string) (Report, error) {
	all, err := s.groups()
	if err != nil {
		return Report{}, err
	}
	s.prune(all)
	names := make([]string, 0, len(all))
	if group != "" {
		if _, ok := all[group]; !ok {
			return Report{}, model.Errorf(model.KindNotFound, "no snapshots of %q", group)
		}
		names = append(names, group)
	} else {
		for n := range all {
			names = append(names, n)
		}
		sort.Strings(names)
	}
	rep := Report{Groups: []GroupReport{}}
	var want []string
	for _, n := range names {
		g, pending := s.report(n, all[n])
		if pending > 0 {
			want = append(want, n)
		}
		rep.Groups = append(rep.Groups, g)
	}
	if len(want) > 0 {
		s.enqueue(want, false)
		for i := range rep.Groups {
			rep.Groups[i].Running = rep.Groups[i].Running || contains(want, rep.Groups[i].Group)
		}
	}
	return rep, nil
}

// computeRetryGap is the shortest time between two retries of failed pairs of one group.
const computeRetryGap = 30 * time.Second

// Compute starts (or prioritises) the calculation of a group and also tries
// pairs that failed before (at most every computeRetryGap per group). There is only one worker, so at
// most one btrfs process runs, however often it is called.
func (s *Service) Compute(ctx context.Context, group string) (Report, error) {
	all, err := s.groups()
	if err != nil {
		return Report{}, err
	}
	refs, ok := all[group]
	if !ok {
		return Report{}, model.Errorf(model.KindNotFound, "no snapshots of %q", group)
	}
	s.mu.Lock()
	// Retry failed pairs at most every 30 s per group: btrfs over big snapshots must not be a way to keep the disk busy.
	if s.retried == nil {
		s.retried = map[string]time.Time{}
	}
	if now := s.now(); now.Sub(s.retried[group]) >= computeRetryGap {
		s.retried[group] = now
		for i := 1; i < len(refs); i++ {
			delete(s.failed, key(refs[i-1].Name, refs[i].Name))
		}
	}
	s.mu.Unlock()
	s.enqueue([]string{group}, true)
	g, _ := s.report(group, refs)
	g.Running = true
	return Report{Groups: []GroupReport{g}}, nil
}

func (s *Service) enqueue(groups []string, front bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, g := range groups {
		if g == s.current && s.running {
			continue
		}
		if i := indexOf(s.queue, g); i >= 0 {
			if !front {
				continue
			}
			s.queue = append(s.queue[:i], s.queue[i+1:]...)
		}
		if front {
			s.queue = append([]string{g}, s.queue...)
		} else {
			s.queue = append(s.queue, g)
		}
	}
	if !s.running && len(s.queue) > 0 {
		s.running = true
		s.wg.Add(1)
		go s.work()
	}
}

func indexOf(l []string, v string) int {
	for i, x := range l {
		if x == v {
			return i
		}
	}
	return -1
}

// Wait blocks until the worker is idle (tests).
func (s *Service) Wait() { s.wg.Wait() }

// work takes group after group; one pair at a time, so at most one btrfs
// process runs. It ends after RunLimit and leaves the rest for the next call.
func (s *Service) work() {
	defer s.wg.Done()
	deadline := s.now().Add(dflt(s.RunLimit, 30*time.Minute))
	for {
		s.mu.Lock()
		if len(s.queue) == 0 || s.now().After(deadline) {
			s.queue, s.running, s.current, s.curPair = nil, false, "", ""
			s.mu.Unlock()
			return
		}
		g := s.queue[0]
		s.queue = s.queue[1:]
		s.current = g
		s.mu.Unlock()
		s.workGroup(g, deadline)
	}
}

func (s *Service) workGroup(group string, deadline time.Time) {
	all, err := s.groups()
	if err != nil {
		return
	}
	refs := all[group]
	for i := len(refs) - 1; i >= 1; i-- { // newest first, then backwards
		if s.now().After(deadline) {
			return
		}
		from, to := refs[i-1].Name, refs[i].Name
		k := key(from, to)
		if _, ok := s.summaryOf(from, to); ok {
			continue
		}
		s.mu.Lock()
		_, bad := s.failedRecently(k)
		s.mu.Unlock()
		if bad {
			continue
		}
		s.mu.Lock()
		s.curPair = k
		s.mu.Unlock()
		err := s.computePair(from, to, refs[i-1].Time, refs[i].Time)
		s.mu.Lock()
		s.curPair = ""
		if err != nil {
			if s.failed == nil {
				s.failed = map[string]failure{}
			}
			s.failed[k] = failure{at: s.now(), msg: err.Error()}
		} else {
			delete(s.failed, k)
		}
		s.mu.Unlock()
	}
}

func (s *Service) computePair(from, to string, ft, tt int64) error {
	ctx, cancel := context.WithTimeout(context.Background(), dflt(s.PairTimeout, 120*time.Second))
	defer cancel()
	an := NewAnalyzer(s.fsys(), from, to, s.limits())
	if err := s.Dump(ctx, from, to, an.Feed); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("took longer than %s", dflt(s.PairTimeout, 120*time.Second))
		}
		return err
	}
	res := an.Finish()
	res.Summary.FromTime, res.Summary.ToTime = ft, tt
	if err := s.Cache.Save(res, s.now()); err != nil {
		return err
	}
	res.Summary.Computed = s.now().Unix()
	s.mu.Lock()
	if s.memo == nil {
		s.memo = map[string]Summary{}
	}
	s.memo[key(from, to)] = res.Summary
	s.mu.Unlock()
	return nil
}

// prune removes cache files of snapshots that btrbk has deleted since (at most every 10 minutes).
func (s *Service) prune(all map[string][]snapRef) {
	s.mu.Lock()
	if s.now().Sub(s.lastPrune) < 10*time.Minute {
		s.mu.Unlock()
		return
	}
	s.lastPrune = s.now()
	s.mu.Unlock()
	valid := map[string]bool{}
	for _, refs := range all {
		for i := 1; i < len(refs); i++ {
			valid[key(refs[i-1].Name, refs[i].Name)] = true
		}
	}
	s.Cache.Prune(valid, s.now())
	s.mu.Lock()
	for k := range s.memo {
		if !valid[k] {
			delete(s.memo, k)
		}
	}
	for k := range s.failed {
		if !valid[k] {
			delete(s.failed, k)
		}
	}
	s.mu.Unlock()
}

// Detail returns one page of the items of a pair. The names are checked
// against the list of existing snapshots; nothing of the request reaches a
// file path.
func (s *Service) Detail(_ context.Context, q Query) (Page, error) {
	all, err := s.groups()
	if err != nil {
		return Page{}, err
	}
	var refs []snapRef
	idx := -1
	for _, r := range all {
		for i := range r {
			if r[i].Name == q.To {
				refs, idx = r, i
			}
		}
	}
	if idx < 0 {
		return Page{}, model.Errorf(model.KindNotFound, "snapshot %q does not exist", q.To)
	}
	if idx == 0 {
		return Page{}, model.Errorf(model.KindInvalid, "%q is the oldest snapshot, there is nothing to compare it with", q.To)
	}
	from := refs[idx-1].Name
	if q.From != "" && q.From != from {
		return Page{}, model.Errorf(model.KindInvalid, "only the change since the previous snapshot (%s) is available", from)
	}
	switch q.Kind {
	case "", KindCreated, KindModified, KindDeleted, KindRenamed, KindMeta:
	default:
		return Page{}, model.Errorf(model.KindInvalid, "unknown kind %q", q.Kind)
	}
	sum, ok := s.summaryOf(from, q.To)
	if !ok {
		return Page{}, model.Errorf(model.KindBusy, "the changes of %s are not calculated yet", q.To)
	}
	sum.FromTime, sum.ToTime = refs[idx-1].Time, refs[idx].Time
	st, err := s.Cache.LoadStored(from, q.To)
	if err != nil {
		return Page{}, model.Errorf(model.KindBusy, "the changes of %s are not available (%v)", q.To, err)
	}
	return SelectPage(sum, st, q), nil
}

// SelectPage filters and pages the lists of a pair (also used by the demo source).
func SelectPage(sum Summary, st Stored, q Query) Page {
	src := st.Items
	if q.Kind == KindMeta {
		src = st.Meta
	}
	dir := strings.Trim(q.Dir, "/")
	needle := strings.ToLower(q.Search)
	var match []Item
	for _, it := range src {
		if q.Kind != "" && q.Kind != KindMeta && it.Kind != q.Kind {
			continue
		}
		if dir == "." && strings.Contains(it.Path, "/") {
			continue
		}
		if dir != "" && dir != "." && it.Path != dir && !strings.HasPrefix(it.Path, dir+"/") {
			continue
		}
		if needle != "" && !strings.Contains(strings.ToLower(it.Path), needle) && !strings.Contains(strings.ToLower(it.From), needle) {
			continue
		}
		match = append(match, it)
	}
	limit := q.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	off := q.Offset
	if off < 0 {
		off = 0
	}
	p := Page{Summary: sum, Total: len(match), Offset: off, Items: []Item{}}
	if off < len(match) {
		end := min(off+limit, len(match))
		p.Items = match[off:end]
	}
	return p
}
