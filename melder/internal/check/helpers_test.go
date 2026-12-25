package check

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	_ "time/tzdata"

	"nasmelder/internal/config"
	"nasmelder/internal/model"
	"nasmelder/internal/sys"
)

const testdata = "../../testdata"

func TestMain(m *testing.M) {
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		panic(err)
	}
	time.Local = loc
	os.Exit(m.Run())
}

// fake loads the recorded scenario.
func fake(t *testing.T) *sys.Fake {
	t.Helper()
	f, err := sys.LoadFake(testdata)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// emptyFake is a system with nothing but a clock.
func emptyFake() *sys.Fake {
	return &sys.Fake{Dir: testdata, Time: time.Date(2026, 11, 28, 10, 0, 0, 0, time.Local)}
}

func envOf(s sys.System) *Env {
	return &Env{Sys: s, Now: s.Now()}
}

func readTestdata(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(testdata, name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func defaults() config.Checks { return config.Defaults().Checks }

// byKey indexes results.
func byKey(t *testing.T, rs []model.Result) map[string]model.Result {
	t.Helper()
	m := map[string]model.Result{}
	for _, r := range rs {
		if _, dup := m[r.Key]; dup {
			t.Errorf("duplicate key %q", r.Key)
		}
		m[r.Key] = r
	}
	return m
}

func want(t *testing.T, rs map[string]model.Result, key string, lvl model.Level, substr ...string) model.Result {
	t.Helper()
	r, ok := rs[key]
	if !ok {
		keys := make([]string, 0, len(rs))
		for k := range rs {
			keys = append(keys, k)
		}
		t.Fatalf("no result %q (have %v)", key, keys)
	}
	if r.Level != lvl {
		t.Errorf("%s: level %v, want %v (%s – %s)", key, r.Level, lvl, r.Title, r.Text)
	}
	all := r.Title + " | " + r.Text + " | " + r.Impact + " | " + r.Action
	for _, s := range substr {
		if !strings.Contains(all, s) {
			t.Errorf("%s: %q missing in %q", key, s, all)
		}
	}
	// Every warning or critical problem says why it matters and what to do;
	// anything without an action for the user must be Info.
	if r.Level >= model.Warn && !r.Keep && (r.Action == "" || r.Impact == "") {
		t.Errorf("%s: problem without impact or action (%q, %q)", key, r.Impact, r.Action)
	}
	for _, s := range []string{r.Title, r.Text, r.Impact, r.Action} {
		if strings.Contains(s, "/srv/dev-disk-by-uuid") {
			t.Errorf("%s: internal path shown: %q", key, s)
		}
	}
	return r
}

func run(t *testing.T, c Check, env *Env) map[string]model.Result {
	t.Helper()
	return byKey(t, c.Run(context.Background(), env))
}

func jsonUnmarshal(b []byte, v any) error { return json.Unmarshal(b, v) }

func loadScenarioConfig(t *testing.T) config.Config {
	t.Helper()
	cfg, err := config.Load(filepath.Join(testdata, "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}
