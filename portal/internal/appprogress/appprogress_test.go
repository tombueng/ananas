package appprogress

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"nasportal/internal/model"
)

type fake struct {
	mu    sync.Mutex
	calls [][]string
	ans   map[string]string // id of the counter (found in the query) -> answer
	fail  bool
}

func (f *fake) run(_ context.Context, stdin string, name string, args ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, append([]string{name}, args...))
	if f.fail {
		return "psql: error: connection refused\nmore", errors.New("exit 2")
	}
	q := args[len(args)-1]
	switch {
	case strings.Contains(q, "smart_search"):
		return f.ans["clip"], nil
	case strings.Contains(q, "facesRecognizedAt"):
		return f.ans["faces"], nil
	case strings.Contains(q, "metadataExtractedAt"):
		return f.ans["metadata"], nil
	}
	return f.ans["assets"], nil
}

func containers(state string) func(context.Context) ([]model.Container, error) {
	return func(context.Context) ([]model.Container, error) {
		return []model.Container{
			{Name: "immich_server", Project: "immich", State: "running"},
			{Name: "immich_postgres", Project: "immich", State: state},
		}, nil
	}
}

func TestImmichSpecValid(t *testing.T) {
	if e := Immich.Spec.Errors(); len(e) != 0 {
		t.Fatal(e)
	}
}

func TestReadImmich(t *testing.T) {
	f := &fake{ans: map[string]string{"assets": "200", "metadata": "200", "faces": "50", "clip": "0"}}
	now := time.Unix(1000, 0)
	r := &Reader{Run: f.run, Containers: containers("running"), Now: func() time.Time { return now }}
	l := r.Read(context.Background(), nil, Builtin())
	if len(l.Apps) != 1 || l.Apps[0].App != "immich" {
		t.Fatalf("%+v", l)
	}
	cs := l.Apps[0].Counters
	if len(cs) != 4 || cs[0].Value != 200 || cs[0].Percent != 0 || cs[1].Percent != 100 || cs[2].Percent != 25 || cs[3].Percent != 0 || cs[3].Total != 200 {
		t.Fatalf("%+v", cs)
	}
	// fixed command line, read-only session, no shell
	want := []string{"docker", "exec", "-e", "PGOPTIONS=-c default_transaction_read_only=on", "immich_postgres", "psql", "-X", "-U", "postgres", "-d", "immich", "-At", "-c"}
	for _, c := range f.calls {
		if strings.Join(c[:len(c)-1], " ") != strings.Join(want, " ") {
			t.Fatalf("command: %v", c)
		}
	}
	if len(f.calls) != 4 {
		t.Fatalf("calls: %d", len(f.calls))
	}
	// second read inside the TTL answers from the cache
	r.Read(context.Background(), nil, Builtin())
	if len(f.calls) != 4 {
		t.Fatalf("cache missed: %d", len(f.calls))
	}
	now = now.Add(time.Minute)
	r.Read(context.Background(), nil, Builtin())
	if len(f.calls) != 8 {
		t.Fatalf("cache did not expire: %d", len(f.calls))
	}
}

func TestEmptyLibrary(t *testing.T) {
	f := &fake{ans: map[string]string{"assets": "0", "metadata": "0", "faces": "0", "clip": "0"}}
	r := &Reader{Run: f.run, Containers: containers("running")}
	cs := r.Read(context.Background(), Builtin()).Apps[0].Counters
	if cs[1].Percent != 100 {
		t.Fatalf("%+v", cs[1])
	}
}

func TestNotRunningNotAsked(t *testing.T) {
	f := &fake{}
	for _, state := range []string{"exited", "restarting"} {
		r := &Reader{Run: f.run, Containers: containers(state)}
		if l := r.Read(context.Background(), Builtin()); len(l.Apps) != 0 || l.Error != "" {
			t.Fatalf("%s: %+v", state, l)
		}
	}
	// another project with the same container name does not count
	r := &Reader{Run: f.run, Containers: func(context.Context) ([]model.Container, error) {
		return []model.Container{{Name: "immich_postgres", Project: "other", State: "running"}}, nil
	}}
	if l := r.Read(context.Background(), Builtin()); len(l.Apps) != 0 {
		t.Fatalf("%+v", l)
	}
	if len(f.calls) != 0 {
		t.Fatalf("asked anyway: %v", f.calls)
	}
}

func TestQueryFailureAndGarbage(t *testing.T) {
	f := &fake{fail: true}
	r := &Reader{Run: f.run, Containers: containers("running")}
	a := r.Read(context.Background(), Builtin()).Apps[0]
	if !strings.Contains(a.Error, "connection refused") || strings.Contains(a.Error, "more") {
		t.Fatalf("error: %q", a.Error)
	}
	for _, c := range a.Counters {
		if c.Known {
			t.Fatalf("known: %+v", c)
		}
	}
	// failures are not cached
	f.fail = false
	f.ans = map[string]string{"assets": "10", "metadata": "x", "faces": "1", "clip": "1"}
	a = r.Read(context.Background(), Builtin()).Apps[0]
	if a.Error == "" || !a.Counters[0].Known || a.Counters[1].Known {
		t.Fatalf("%+v", a)
	}
}

func TestContainerListError(t *testing.T) {
	r := &Reader{Run: (&fake{}).run, Containers: func(context.Context) ([]model.Container, error) { return nil, errors.New("no docker") }}
	if l := r.Read(context.Background(), Builtin()); l.Error == "" || len(l.Apps) != 0 {
		t.Fatalf("%+v", l)
	}
}

func TestCatalogEntryWinsOverBuiltin(t *testing.T) {
	f := &fake{ans: map[string]string{"assets": "1", "metadata": "1", "faces": "1", "clip": "1"}}
	cat := Immich
	cat.Name = "Immich (catalogue)"
	r := &Reader{Run: f.run, Containers: containers("running")}
	l := r.Read(context.Background(), []Entry{cat}, Builtin())
	if len(l.Apps) != 1 || l.Apps[0].Name != "Immich (catalogue)" {
		t.Fatalf("%+v", l)
	}
}

func TestSpecErrors(t *testing.T) {
	ok := func() Spec {
		s := Immich.Spec
		s.Counters = append([]Counter{}, s.Counters...)
		return s
	}
	cases := map[string]func(*Spec){
		"kind":      func(s *Spec) { s.Kind = "sh" },
		"container": func(s *Spec) { s.Container = "a b" },
		"user":      func(s *Spec) { s.User = "-x; rm" },
		"insert":    func(s *Spec) { s.Counters[0].Query = "INSERT INTO asset VALUES (1)" },
		"semicolon": func(s *Spec) { s.Counters[0].Query = "SELECT 1; DROP TABLE asset" },
		"update":    func(s *Spec) { s.Counters[0].Query = "UPDATE asset SET x=1" },
		"copy":      func(s *Spec) { s.Counters[0].Query = `SELECT 1 \! id` },
		"dup id":    func(s *Spec) { s.Counters[1].ID = "assets" },
		"of":        func(s *Spec) { s.Counters[1].Of = "nope" },
		"of self":   func(s *Spec) { s.Counters[1].Of = "metadata" },
		"none":      func(s *Spec) { s.Counters = nil },
		"label":     func(s *Spec) { s.Counters[0].Label = "" },
	}
	for name, mod := range cases {
		s := ok()
		mod(&s)
		if len(s.Errors()) == 0 {
			t.Errorf("%s: accepted", name)
		}
	}
	// an invalid spec is never run
	s := ok()
	s.Counters[0].Query = "DELETE FROM asset"
	f := &fake{}
	r := &Reader{Run: f.run, Containers: containers("running")}
	if l := r.Read(context.Background(), []Entry{{App: "immich", Name: "x", Project: "immich", Spec: s}}); len(l.Apps) != 0 || len(f.calls) != 0 {
		t.Fatalf("%+v %v", l, f.calls)
	}
}
