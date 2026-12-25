package snapdiff

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"nasportal/internal/model"
)

// snapshots: share has three, photo two
var svcSnaps = []string{
	"share.20261201T0100", "share.20261201T0200", "share.20261201T0300",
	"photo.20261201T0100", "photo.20261201T0200",
}

func svcDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, s := range svcSnaps {
		if err := os.MkdirAll(filepath.Join(dir, s), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// a file that only exists in the newest share snapshot
	os.WriteFile(filepath.Join(dir, "share.20261201T0300", "neu.txt"), []byte("hello"), 0o644)
	os.WriteFile(filepath.Join(dir, "share.20261201T0300", "andere.txt"), []byte("hi"), 0o644)
	return dir
}

type calls struct {
	mu     sync.Mutex
	order  []string
	active int32
	max    int32
}

func (c *calls) dumper() Dumper {
	return func(ctx context.Context, from, to string, line func(string) bool) error {
		n := atomic.AddInt32(&c.active, 1)
		defer atomic.AddInt32(&c.active, -1)
		for {
			m := atomic.LoadInt32(&c.max)
			if n <= m || atomic.CompareAndSwapInt32(&c.max, m, n) {
				break
			}
		}
		c.mu.Lock()
		c.order = append(c.order, to)
		c.mu.Unlock()
		time.Sleep(5 * time.Millisecond)
		for _, l := range []string{
			"snapshot ./" + to + " uuid=1",
			"mkfile ./" + to + "/o1-1-0",
			"rename ./" + to + "/o1-1-0 dest=./" + to + "/neu.txt",
			"mkfile ./" + to + "/o2-1-0",
			"rename ./" + to + "/o2-1-0 dest=./" + to + "/andere.txt",
		} {
			if !line(l) {
				break
			}
		}
		return nil
	}
}

func newSvc(t *testing.T, dir string, d Dumper) *Service {
	return &Service{Dir: dir, Cache: Cache{Dir: filepath.Join(t.TempDir(), "snapdiff")}, Dump: d,
		Loc: time.UTC, Now: time.Now}
}

func TestServiceComputesNewestFirstAndOneAtATime(t *testing.T) {
	dir := svcDir(t)
	c := &calls{}
	s := newSvc(t, dir, c.dumper())
	r, err := s.Summary(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Groups) != 2 || r.Groups[0].Group != "photo" || r.Groups[1].Group != "share" {
		t.Fatalf("groups %+v", r.Groups)
	}
	sh := r.Groups[1]
	if sh.Total != 2 || sh.Computed != 0 || !sh.Running || len(sh.Pairs) != 3 || sh.Pairs[2].State != "oldest" || sh.Pairs[0].State == "ready" {
		t.Fatalf("first answer %+v", sh)
	}
	s.Wait()
	if c.max != 1 {
		t.Errorf("%d processes at the same time", c.max)
	}
	// newest first inside the group
	var shareOrder []string
	for _, to := range c.order {
		if strings.HasPrefix(to, "share") {
			shareOrder = append(shareOrder, to)
		}
	}
	if len(shareOrder) != 2 || shareOrder[0] != "share.20261201T0300" {
		t.Errorf("order %v", c.order)
	}
	r, _ = s.Summary(context.Background(), "share")
	g := r.Groups[0]
	if g.Computed != 2 || g.Running || g.Pairs[0].State != "ready" {
		t.Fatalf("after %+v", g)
	}
	sum := g.Pairs[0].Summary
	if sum.Counts.Created != 2 || sum.Bytes.Added != 7 || sum.From != "share.20261201T0200" || sum.FromTime == 0 || sum.ToTime == 0 {
		t.Errorf("summary %+v", sum)
	}
	// stored with owner-only rights
	for _, n := range []string{"share.20261201T0200__share.20261201T0300.json", "share.20261201T0200__share.20261201T0300.items.json"} {
		fi, err := os.Stat(filepath.Join(s.Cache.Dir, n))
		if err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v", n, fi, err)
		}
	}
	if fi, _ := os.Stat(s.Cache.Dir); fi.Mode().Perm() != 0o700 {
		t.Errorf("folder mode %v", fi.Mode())
	}
}

func TestServiceResumesFromCacheAfterRestart(t *testing.T) {
	dir := svcDir(t)
	c := &calls{}
	s := newSvc(t, dir, c.dumper())
	s.Summary(context.Background(), "share")
	s.Wait()
	// "restart": new service, same cache, a dumper that must not run again
	s2 := &Service{Dir: dir, Cache: s.Cache, Loc: time.UTC, Dump: func(context.Context, string, string, func(string) bool) error {
		t.Error("computed again")
		return nil
	}}
	r, err := s2.Summary(context.Background(), "share")
	if err != nil || r.Groups[0].Computed != 2 {
		t.Fatalf("%v %+v", err, r)
	}
	s2.Wait()
	// a new snapshot only needs its own pair
	os.MkdirAll(filepath.Join(dir, "share.20261201T0400"), 0o755)
	var got []string
	s2.Dump = func(_ context.Context, from, to string, line func(string) bool) error {
		got = append(got, from+">"+to)
		return nil
	}
	s2.Summary(context.Background(), "share")
	s2.Wait()
	if len(got) != 1 || got[0] != "share.20261201T0300>share.20261201T0400" {
		t.Errorf("computed %v", got)
	}
}

func TestServiceDetailPagingAndFilter(t *testing.T) {
	dir := svcDir(t)
	s := newSvc(t, dir, (&calls{}).dumper())
	s.Summary(context.Background(), "share")
	s.Wait()
	ctx := context.Background()
	p, err := s.Detail(ctx, Query{To: "share.20261201T0300"})
	if err != nil || p.Total != 2 || len(p.Items) != 2 || p.Summary.Counts.Created != 2 {
		t.Fatalf("%v %+v", err, p)
	}
	p, _ = s.Detail(ctx, Query{To: "share.20261201T0300", Limit: 1, Offset: 1})
	if p.Total != 2 || len(p.Items) != 1 || p.Offset != 1 {
		t.Errorf("paging %+v", p)
	}
	p, _ = s.Detail(ctx, Query{To: "share.20261201T0300", Offset: 5})
	if p.Total != 2 || len(p.Items) != 0 {
		t.Errorf("past the end %+v", p)
	}
	p, _ = s.Detail(ctx, Query{To: "share.20261201T0300", Search: "NEU"})
	if p.Total != 1 || p.Items[0].Path != "neu.txt" {
		t.Errorf("search %+v", p)
	}
	p, _ = s.Detail(ctx, Query{To: "share.20261201T0300", Kind: KindDeleted})
	if p.Total != 0 {
		t.Errorf("kind %+v", p)
	}
	p, _ = s.Detail(ctx, Query{To: "share.20261201T0300", Kind: KindCreated, Dir: "."})
	if p.Total != 2 {
		t.Errorf("root files %+v", p)
	}
	p, _ = s.Detail(ctx, Query{To: "share.20261201T0300", Dir: "Fotos"})
	if p.Total != 0 {
		t.Errorf("dir %+v", p)
	}
	p, err = s.Detail(ctx, Query{To: "share.20261201T0300", Kind: KindMeta})
	if err != nil || p.Total != 0 || p.Items == nil {
		t.Errorf("meta %v %+v", err, p)
	}
	p, _ = s.Detail(ctx, Query{To: "share.20261201T0300", Limit: 100000})
	if len(p.Items) > 500 {
		t.Error("limit not capped")
	}
}

func TestServiceNameValidation(t *testing.T) {
	dir := svcDir(t)
	s := newSvc(t, dir, (&calls{}).dumper())
	ctx := context.Background()
	for _, to := range []string{"../etc", "share.20261201T0300/../..", "", "nope.20261201T0300", "share.20261201T0301", "/etc/passwd"} {
		if _, err := s.Detail(ctx, Query{To: to}); model.KindOf(err) != model.KindNotFound {
			t.Errorf("Detail(%q): %v", to, err)
		}
	}
	if _, err := s.Detail(ctx, Query{To: "share.20261201T0100"}); model.KindOf(err) != model.KindInvalid {
		t.Errorf("oldest: %v", err)
	}
	if _, err := s.Detail(ctx, Query{To: "share.20261201T0300", From: "../x"}); model.KindOf(err) != model.KindInvalid {
		t.Errorf("from: %v", err)
	}
	if _, err := s.Detail(ctx, Query{To: "share.20261201T0300", Kind: "x"}); model.KindOf(err) != model.KindInvalid {
		t.Errorf("kind: %v", err)
	}
	if _, err := s.Detail(ctx, Query{To: "share.20261201T0300"}); model.KindOf(err) != model.KindBusy {
		t.Errorf("not computed yet: %v", err)
	}
	if _, err := s.Summary(ctx, "../etc"); model.KindOf(err) != model.KindNotFound {
		t.Errorf("group: %v", err)
	}
	if _, err := s.Compute(ctx, "nope"); model.KindOf(err) != model.KindNotFound {
		t.Errorf("compute: %v", err)
	}
	if _, err := (&Service{Dir: filepath.Join(dir, "missing"), Cache: s.Cache}).Summary(ctx, ""); model.KindOf(err) != model.KindNotFound {
		t.Errorf("missing dir: %v", err)
	}
}

func TestServiceFailureIsReportedAndRetriedOnRequest(t *testing.T) {
	dir := svcDir(t)
	var fail atomic.Bool
	fail.Store(true)
	var n atomic.Int32
	c := &calls{}
	good := c.dumper()
	s := newSvc(t, dir, func(ctx context.Context, from, to string, line func(string) bool) error {
		n.Add(1)
		if fail.Load() {
			return errors.New("btrfs: cannot open")
		}
		return good(ctx, from, to, line)
	})
	ctx := context.Background()
	s.Summary(ctx, "share")
	s.Wait()
	r, _ := s.Summary(ctx, "share")
	s.Wait()
	g := r.Groups[0]
	if g.Failed != 2 || g.Computed != 0 || g.Pairs[0].State != "failed" || !strings.Contains(g.Pairs[0].Error, "cannot open") {
		t.Fatalf("%+v", g)
	}
	calls := n.Load()
	s.Summary(ctx, "share") // polling does not hammer a failing pair
	s.Wait()
	if n.Load() != calls {
		t.Errorf("tried again without request: %d -> %d", calls, n.Load())
	}
	fail.Store(false)
	if _, err := s.Compute(ctx, "share"); err != nil {
		t.Fatal(err)
	}
	s.Wait()
	r, _ = s.Summary(ctx, "share")
	if r.Groups[0].Computed != 2 || r.Groups[0].Failed != 0 {
		t.Errorf("after compute %+v", r.Groups[0])
	}
}

func TestServiceTimeout(t *testing.T) {
	dir := svcDir(t)
	s := newSvc(t, dir, func(ctx context.Context, _, _ string, _ func(string) bool) error {
		<-ctx.Done()
		return ctx.Err()
	})
	s.PairTimeout = 30 * time.Millisecond
	s.Summary(context.Background(), "photo")
	s.Wait()
	r, _ := s.Summary(context.Background(), "photo")
	if p := r.Groups[0].Pairs[0]; p.State != "failed" || !strings.Contains(p.Error, "took longer") {
		t.Errorf("%+v", p)
	}
}

func TestServiceRunLimit(t *testing.T) {
	dir := svcDir(t)
	c := &calls{}
	s := newSvc(t, dir, c.dumper())
	s.RunLimit = time.Nanosecond
	s.Summary(context.Background(), "")
	s.Wait()
	if len(c.order) > 1 {
		t.Errorf("worked past the limit: %v", c.order)
	}
	// the next call goes on
	s.RunLimit = time.Hour
	s.Summary(context.Background(), "")
	s.Wait()
	r, _ := s.Summary(context.Background(), "")
	if r.Groups[0].Computed+r.Groups[1].Computed != 3 {
		t.Errorf("%+v", r)
	}
}

func TestServicePrunesDeletedSnapshots(t *testing.T) {
	dir := svcDir(t)
	s := newSvc(t, dir, (&calls{}).dumper())
	s.Summary(context.Background(), "share")
	s.Wait()
	if err := os.RemoveAll(filepath.Join(dir, "share.20261201T0100")); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(s.Cache.Dir, ".tmp-old"), []byte("x"), 0o600)
	os.Chtimes(filepath.Join(s.Cache.Dir, ".tmp-old"), time.Now().Add(-2*time.Hour), time.Now().Add(-2*time.Hour))
	s.Now = func() time.Time { return time.Now().Add(time.Hour) }
	r, _ := s.Summary(context.Background(), "share")
	if r.Groups[0].Total != 1 || r.Groups[0].Computed != 1 {
		t.Errorf("%+v", r.Groups[0])
	}
	ents, _ := os.ReadDir(s.Cache.Dir)
	var names []string
	for _, e := range ents {
		names = append(names, e.Name())
	}
	want := "share.20261201T0200__share.20261201T0300.items.json share.20261201T0200__share.20261201T0300.json"
	if strings.Join(names, " ") != want {
		t.Errorf("left: %v", names)
	}
}

func TestCacheIgnoresOldFormat(t *testing.T) {
	c := Cache{Dir: t.TempDir()}
	if err := c.Save(Result{Summary: Summary{Version: Version, From: "a.20261201", To: "a.20261202"}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := c.LoadSummary("a.20261201", "a.20261202"); err != nil {
		t.Fatal(err)
	}
	c.Save(Result{Summary: Summary{Version: Version + 1, From: "b.20261201", To: "b.20261202"}}, time.Now())
	if _, err := c.LoadSummary("b.20261201", "b.20261202"); !errors.Is(err, ErrMissing) {
		t.Errorf("newer format: %v", err)
	}
	if _, err := c.LoadSummary("x.20261201", "x.20261202"); !errors.Is(err, ErrMissing) {
		t.Errorf("missing: %v", err)
	}
	os.WriteFile(filepath.Join(c.Dir, "c.20261201__c.20261202.json"), []byte("{broken"), 0o600)
	if _, err := c.LoadSummary("c.20261201", "c.20261202"); err == nil {
		t.Error("broken file accepted")
	}
}

func TestBtrfsDumper(t *testing.T) {
	var first, second []string
	pipe := func(ctx context.Context, f, s []string, read func(io.Reader) error) error {
		first, second = f, s
		return read(strings.NewReader("snapshot ./b x\nmkfile ./b/a\nmkfile ./b/c\nmkfile ./b/d\n"))
	}
	var got []string
	err := BtrfsDumper("/volume1/.snapshots", pipe)(context.Background(), "a.1", "b.2", func(l string) bool {
		got = append(got, l)
		return len(got) < 3 // stop early
	})
	if err != nil || len(got) != 3 {
		t.Fatalf("%v %v", err, got)
	}
	join := func(l []string) string { return strings.Join(l, " ") }
	if !strings.HasSuffix(join(first), "btrfs send --no-data -q -p /volume1/.snapshots/a.1 /volume1/.snapshots/b.2") || !strings.HasSuffix(join(second), "btrfs receive --dump") {
		t.Errorf("%v | %v", first, second)
	}
	// errors of the programs reach the caller
	boom := func(context.Context, []string, []string, func(io.Reader) error) error {
		return errors.New("btrfs: no such subvolume")
	}
	if err := BtrfsDumper("/x", boom)(context.Background(), "a", "b", func(string) bool { return true }); err == nil {
		t.Error("error swallowed")
	}
}

func TestReadLinesLongLine(t *testing.T) {
	long := strings.Repeat("x", 3<<20)
	var n, longest int
	err := ReadLines(strings.NewReader("a\n"+long+"\nb\n"), func(l string) bool {
		n++
		longest = max(longest, len(l))
		return true
	})
	if err != nil || n != 3 || longest > 2<<20 {
		t.Errorf("%v %d %d", err, n, longest)
	}
}

func TestServiceComputeRetriesFailedPairsOnlyEvery30Seconds(t *testing.T) {
	dir := svcDir(t)
	var n atomic.Int32
	s := newSvc(t, dir, func(ctx context.Context, from, to string, line func(string) bool) error {
		n.Add(1)
		return errors.New("btrfs: cannot open")
	})
	now := time.Now()
	s.Now = func() time.Time { return now }
	ctx := context.Background()
	s.Summary(ctx, "share")
	s.Wait()
	if _, err := s.Compute(ctx, "share"); err != nil { // first click: failed pairs are tried again
		t.Fatal(err)
	}
	s.Wait()
	after := n.Load()
	for i := 0; i < 5; i++ { // a burst of clicks does nothing more
		s.Compute(ctx, "share")
		s.Wait()
	}
	if n.Load() != after {
		t.Errorf("repeated compute calls retried failing pairs: %d -> %d", after, n.Load())
	}
	now = now.Add(31 * time.Second)
	s.Compute(ctx, "share")
	s.Wait()
	if n.Load() == after {
		t.Error("after 30 seconds a retry must be possible")
	}
}
