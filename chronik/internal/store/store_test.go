package store

import (
	"encoding/json"
	"math/rand"
	"path/filepath"
	"testing"
	"time"
)

func new(t *testing.T) (*Store, *time.Time) {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "c.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	now := time.Unix(1_800_000_000, 0)
	s.Now = func() time.Time { return now }
	return s, &now
}

func TestPointsWriteAndRead(t *testing.T) {
	s, now := new(t)
	t0 := now.Unix() - 3600
	for i := int64(0); i < 60; i++ {
		if err := s.Add(Point{Series: "sys.cpu", Unit: "%", T: t0 + i*60, Value: float64(i)}); err != nil {
			t.Fatal(err)
		}
	}
	// the same point in time does not count twice
	s.Add(Point{Series: "sys.cpu", T: t0, Value: 1000})
	sch, m, err := s.Points([]string{"sys.cpu", "gibt.es.nicht"}, t0, t0+3600, 0)
	if err != nil {
		t.Fatal(err)
	}
	if sch != 60 || len(m["sys.cpu"]) != 60 || len(m["gibt.es.nicht"]) != 0 {
		t.Fatalf("step %d, %d points", sch, len(m["sys.cpu"]))
	}
	if m["sys.cpu"][5].Mean != 5 {
		t.Fatalf("value %v", m["sys.cpu"][5])
	}
	// coarser: mean and maximum per step
	sch, m, _ = s.Points([]string{"sys.cpu"}, t0, t0+3600, 600)
	if sch != 600 || len(m["sys.cpu"]) < 6 {
		t.Fatalf("step %d, %d points", sch, len(m["sys.cpu"]))
	}
	w := m["sys.cpu"][1]
	if w.Max <= w.Mean {
		t.Fatalf("Max %v <= Mittel %v", w.Max, w.Mean)
	}
	l, _ := s.SeriesList("sys.")
	if len(l) != 1 || l[0].Unit != "%" || l[0].First != t0 || l[0].Last != t0+59*60 {
		t.Fatalf("Serien %+v", l)
	}
}

func TestStepLimited(t *testing.T) {
	s, now := new(t)
	j := now.Unix()
	if got := s.Step(j-86400, j, 0); got != 300 {
		t.Errorf("24 h: %d", got)
	}
	if got := s.Step(j-365*86400, j, 0); got < 365*86400/600 {
		t.Errorf("1 Jahr: %d", got)
	}
	// 30 days of raw values would be 43200 points: gets coarser
	if got := s.Step(j-30*86400, j, 60); got < 4320 {
		t.Errorf("30 d bei 60 s: %d", got)
	}
	// older than the raw values: only aggregated
	if got := s.Step(j-40*86400, j-39*86400, 60); got != Dense {
		t.Errorf("old: %d", got)
	}
}

func TestAgeAndSize(t *testing.T) {
	s, now := new(t)
	j := now.Unix()
	// points 90 days old (only aggregated) and fresh ones
	for d := int64(0); d < 90; d++ {
		s.Add(Point{Series: "a", T: j - d*86400, Value: 1})
	}
	s.Add(Point{Series: "nur.alt", T: j - 80*86400, Value: 1})
	s.Event(j-80*86400, "x.alt", nil, "")
	s.Event(j-1, "x.neu", nil, "")
	if err := s.SetLimits(30, 1<<30); err != nil {
		t.Fatal(err)
	}
	if err := s.Cleanup(); err != nil {
		t.Fatal(err)
	}
	a, _ := s.Usage()
	if a.Oldest < j-31*86400 || a.Oldest > j-29*86400 {
		t.Fatalf("oldest value %d (now %d)", a.Oldest, j)
	}
	if l, _ := s.SeriesList(""); len(l) != 1 || l[0].Name != "a" {
		t.Fatalf("series after the cleanup: %+v", l)
	}
	if es, _ := s.Events("x.", 0, 1<<40, 10); len(es) != 1 || es[0].Kind != "x.neu" {
		t.Fatalf("Ereignisse: %+v", es)
	}
	// a vanished series can be created again
	if err := s.Add(Point{Series: "nur.alt", T: j, Value: 2}); err != nil {
		t.Fatal(err)
	}
	if _, m, err := s.Points([]string{"nur.alt"}, j-100, j, 60); err != nil || len(m["nur.alt"]) != 1 {
		t.Fatalf("%v %v", m, err)
	}
}

func TestSizesLimit(t *testing.T) {
	s, now := new(t)
	j := now.Unix()
	r := rand.New(rand.NewSource(1))
	var ps []Point
	for i := 0; i < 100; i++ {
		for k := int64(0); k < 8000; k++ {
			ps = append(ps, Point{Series: "s" + string(rune('a'+i%26)) + string(rune('a'+i/26)), T: j - 28*86400 + k*300, Value: r.Float64() * 1000})
		}
	}
	if err := s.Add(ps...); err != nil {
		t.Fatal(err)
	}
	s.Flush()
	s.db.Exec("PRAGMA wal_checkpoint(TRUNCATE)")
	full := s.Size()
	limit := int64(MinBytes)
	if full < limit*3/2 {
		t.Skipf("Testdaten zu klein (%d)", full)
	}
	if err := s.SetLimits(365, limit); err != nil {
		t.Fatal(err)
	}
	if err := s.Cleanup(); err != nil {
		t.Fatal(err)
	}
	if g := s.Size(); g > limit {
		t.Fatalf("size %d > limit %d (before %d)", g, limit, full)
	}
	a, _ := s.Usage()
	if a.Points == 0 || a.Oldest <= j-28*86400 {
		t.Fatalf("the oldest values should be gone: %+v", a)
	}
}

func TestEventsAndTokens(t *testing.T) {
	s, _ := new(t)
	id1, ok, _ := s.Event(10, "a.b", json.RawMessage(`{"x":1}`), "k")
	_, ok2, _ := s.Event(10, "a.b", nil, "k")
	if !ok || ok2 || id1 == 0 {
		t.Fatalf("key: %v %v", ok, ok2)
	}
	s.Event(20, "a.c", nil, "")
	s.Event(30, "b.c", nil, "")
	es, _ := s.Events("a.", 0, 100, 10)
	if len(es) != 2 || es[0].Kind != "a.c" || string(es[1].Data) != `{"x":1}` {
		t.Fatalf("%+v", es)
	}
	if err := s.TokenNew("foo", "h1"); err != nil {
		t.Fatal(err)
	}
	if err := s.TokenNew("foo", "h2"); err != ErrPresent {
		t.Fatalf("%v", err)
	}
	if n, _ := s.TokenName("h1"); n != "foo" {
		t.Fatal(n)
	}
	if n, _ := s.TokenName("nope"); n != "" {
		t.Fatal(n)
	}
	if ok, _ := s.TokenDelete("foo"); !ok {
		t.Fatal("delete")
	}
}

func TestRestartKeepsData(t *testing.T) {
	dir := t.TempDir()
	s, _ := Open(filepath.Join(dir, "c.db"))
	s.Add(Point{Series: "x", T: time.Now().Unix(), Value: 3})
	s.Close()
	s, err := Open(filepath.Join(dir, "c.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if l, _ := s.SeriesList(""); len(l) != 1 {
		t.Fatalf("%+v", l)
	}
	if _, m, _ := s.Points([]string{"x"}, time.Now().Unix()-100, time.Now().Unix()+100, 0); len(m["x"]) != 1 {
		t.Fatal("point missing after restart")
	}
	var av int
	s.db.QueryRow("PRAGMA auto_vacuum").Scan(&av)
	if av != 2 {
		t.Fatalf("auto_vacuum %d", av)
	}
}

// Without stored limits one year and 10 GiB apply, and the cleanup enforces the age.
func TestDefaultRetentionIsOneYear(t *testing.T) {
	s, now := new(t)
	j := now.Unix()
	if d, b := s.Limits(); d != 365 || b != 10<<30 {
		t.Fatalf("defaults %d days %d bytes", d, b)
	}
	s.Add(Point{Series: "old", T: j - 400*86400, Value: 1}, Point{Series: "year", T: j - 300*86400, Value: 1})
	s.Event(j-400*86400, "x.old", nil, "")
	s.Event(j-300*86400, "x.year", nil, "")
	if err := s.Cleanup(); err != nil {
		t.Fatal(err)
	}
	if l, _ := s.SeriesList(""); len(l) != 1 || l[0].Name != "year" {
		t.Fatalf("series: %+v", l)
	}
	if es, _ := s.Events("x.", 0, 1<<40, 10); len(es) != 1 || es[0].Kind != "x.year" {
		t.Fatalf("events: %+v", es)
	}
}

func TestEventsResultIsBounded(t *testing.T) {
	s, now := new(t)
	pad := make([]byte, 16<<10-20)
	for i := range pad {
		pad[i] = 'a'
	}
	big := json.RawMessage(`{"x":"` + string(pad) + `"}`)
	for i := 0; i < 400; i++ {
		if _, _, err := s.Event(now.Unix()-int64(i), "app.a.x", big, ""); err != nil {
			t.Fatal(err)
		}
	}
	es, err := s.Events("app.a.", 0, 1<<40, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if len(es) == 0 || len(es) > MaxEventsBytes/len(big)+1 || len(es) == 400 {
		t.Fatalf("%d events returned", len(es))
	}
	if es[0].T != now.Unix() {
		t.Error("the newest event must come first")
	}
}
