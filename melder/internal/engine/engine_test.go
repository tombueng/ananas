package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	_ "time/tzdata"

	"nasmelder/internal/check"
	"nasmelder/internal/config"
	"nasmelder/internal/model"
	"nasmelder/internal/notify"
	"nasmelder/internal/state"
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

type recorder struct {
	name string
	msgs []notify.Message
	err  error
}

func (r *recorder) Name() string { return r.name }
func (r *recorder) Send(_ context.Context, _ string, m notify.Message) error {
	r.msgs = append(r.msgs, m)
	return r.err
}

func setup(t *testing.T) (*Engine, *sys.Fake, *recorder) {
	t.Helper()
	cfg, err := config.Load(filepath.Join(testdata, "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	cfg.StateFile = filepath.Join(dir, "lib", "state.json")
	cfg.StatusFile = filepath.Join(dir, "run", "zustand.json")
	if err := os.MkdirAll(filepath.Dir(cfg.StateFile), 0o700); err != nil {
		t.Fatal(err)
	}
	f, err := sys.LoadFake(testdata)
	if err != nil {
		t.Fatal(err)
	}
	// Report at once: these tests are about the flow; TestDefaultDelays
	// covers the delays.
	cfg.Notify.WarnDelay, cfg.Notify.CriticalDelay = 0, 0
	// these tests are about reporting; repairing containers has its own test
	cfg.Checks.Docker.RestartStuck = false
	e := New(cfg, f, log.New(io.Discard, "", 0), state.New(), "test")
	rec := &recorder{name: "ntfy"}
	e.Channels = []notify.Channel{rec}
	return e, f, rec
}

// advance moves the clock; the hardware service keeps writing its state file.
func advance(e *Engine, f *sys.Fake, d time.Duration) {
	f.Time = f.Time.Add(d)
	if f.Texts == nil {
		f.Texts = map[string]string{}
	}
	f.Texts["/run/ds218plus/state.json"] = fmt.Sprintf(`{"time": %d, "cpu_temp": 52.0, "disk_temps": {"ata1": 33.0}, "fan_percent": 30, "fan_mode": "auto", "status": "ok"}`,
		f.Time.Add(-5*time.Second).Unix())
}

func TestCycleNotifiesOnceAndWritesFiles(t *testing.T) {
	e, f, rec := setup(t)
	if err := e.Cycle(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(rec.msgs) != 1 {
		t.Fatalf("messages: %d", len(rec.msgs))
	}
	m := rec.msgs[0]
	if m.Level != model.Critical || !strings.HasPrefix(m.Title, "KRITISCH: Dienst nginx.service läuft nicht (+") {
		t.Errorf("first message: %v %q", m.Level, m.Title)
	}
	// Info-level updates are below min_level and not sent.
	if strings.Contains(m.Body, "Updates verfügbar") {
		t.Error("info entry was notified")
	}

	// Status file for the web interface.
	data, err := os.ReadFile(e.Cfg.StatusFile)
	if err != nil {
		t.Fatal(err)
	}
	var st Status
	if err := json.Unmarshal(data, &st); err != nil {
		t.Fatal(err)
	}
	if st.Version != 1 || st.Host != "nas1" || st.Level != model.Critical || len(st.Checks) != 36 ||
		st.Counts["ok"] != 25 || st.Counts["info"] != 3 || st.Counts["warn"] != 7 || st.Counts["critical"] != 1 {
		t.Errorf("status: level %v, %d checks, counts %v", st.Level, len(st.Checks), st.Counts)
	}
	if st.Checks[0].Key != "start.sauber" || st.Checks[0].CheckLabel != "Start der NAS" || st.Interval != 300 {
		t.Errorf("first entry %+v", st.Checks[0])
	}
	if len(st.Notify.Channels) != 0 { // the config enables no channel; the recorder is injected
		t.Errorf("channels %v", st.Notify.Channels)
	}
	if fi, _ := os.Stat(e.Cfg.StatusFile); fi.Mode().Perm() != 0o644 {
		t.Errorf("status mode %v", fi.Mode())
	}
	if !strings.Contains(string(data), `"level": "critical"`) || !strings.Contains(string(data), `"since": "2026-11-28T10:00:00+01:00"`) {
		t.Error("status JSON format")
	}
	if fi, err := os.Stat(e.Cfg.StateFile); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("state file: %v", err)
	}

	// Next cycle: nothing new.
	advance(e, f, 5*time.Minute)
	if err := e.Cycle(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(rec.msgs) != 1 {
		t.Errorf("repeated message: %q", rec.msgs[len(rec.msgs)-1].Title)
	}

	// nginx recovers: "resolved" after the resolve delay (10 min).
	for i, c := range f.Commands {
		if len(c.Args) > 1 && c.Args[1] == "show" && strings.Contains(strings.Join(c.Args, " "), "nginx.service") {
			b, _ := os.ReadFile(filepath.Join(testdata, c.Stdout))
			f.Commands[i].Stdout = ""
			f.Commands[i].Text = strings.Replace(string(b), "ActiveState=failed\nSubState=failed\nResult=exit-code", "ActiveState=active\nSubState=running\nResult=success", 1)
		}
	}
	advance(e, f, 5*time.Minute)
	e.Cycle(context.Background())
	if len(rec.msgs) != 1 {
		t.Fatalf("resolved too early: %q", rec.msgs[len(rec.msgs)-1].Title)
	}
	advance(e, f, 10*time.Minute)
	e.Cycle(context.Background())
	if len(rec.msgs) != 2 || rec.msgs[1].Title != "Erledigt: Dienst nginx.service läuft nicht" || rec.msgs[1].Level != model.OK {
		t.Fatalf("resolved message: %+v", rec.msgs[len(rec.msgs)-1])
	}

	// State survives a restart: a new engine with the loaded state sends nothing.
	st2, err := state.Load(e.Cfg.StateFile)
	if err != nil {
		t.Fatal(err)
	}
	e2 := New(e.Cfg, f, log.New(io.Discard, "", 0), st2, "test")
	rec2 := &recorder{name: "ntfy"}
	e2.Channels = []notify.Channel{rec2}
	advance(e2, f, 5*time.Minute)
	e2.Cycle(context.Background())
	if len(rec2.msgs) != 0 {
		t.Errorf("after restart: %q", rec2.msgs[0].Title)
	}
	if countPrefix(f.Calls(), "apt-get") != 1 {
		t.Errorf("apt cache not persisted: %d apt runs", countPrefix(f.Calls(), "apt-get"))
	}
}

func countPrefix(calls []string, p string) int {
	n := 0
	for _, c := range calls {
		if strings.HasPrefix(c, p) {
			n++
		}
	}
	return n
}

func TestFailedSendIsRetried(t *testing.T) {
	e, f, rec := setup(t)
	rec.err = errors.New("HTTP 502")
	e.Cycle(context.Background())
	advance(e, f, 5*time.Minute)
	e.Cycle(context.Background())
	if len(rec.msgs) != 2 || rec.msgs[0].Title != rec.msgs[1].Title {
		t.Fatalf("not retried: %d", len(rec.msgs))
	}
	data, _ := os.ReadFile(e.Cfg.StatusFile)
	if !strings.Contains(string(data), `"last_error": "ntfy: HTTP 502"`) {
		t.Errorf("status lacks last_error:\n%s", data)
	}
	rec.err = nil
	advance(e, f, 5*time.Minute)
	e.Cycle(context.Background())
	advance(e, f, 5*time.Minute)
	e.Cycle(context.Background())
	if len(rec.msgs) != 3 {
		t.Errorf("after recovery: %d messages", len(rec.msgs))
	}
}

func TestNoChannelsLogsOnly(t *testing.T) {
	e, f, _ := setup(t)
	var buf strings.Builder
	e.Log = log.New(&buf, "", 0)
	e.Channels = nil
	e.Cycle(context.Background())
	if !strings.Contains(buf.String(), "notification new: critical systemd.unit.nginx.service") {
		t.Errorf("log:\n%s", buf.String())
	}
	buf.Reset()
	advance(e, f, 5*time.Minute)
	e.Cycle(context.Background())
	if buf.Len() != 0 {
		t.Errorf("logged again:\n%s", buf.String())
	}
}

func TestDailyReport(t *testing.T) {
	e, f, _ := setup(t)
	mail := &recorder{name: "mail"}
	e.Channels = []notify.Channel{mail}
	e.Cfg.Mail.Enabled = true
	e.Cfg.Notify.DailyReport = config.Clock{Minute: 9*60 + 30, Set: true}
	e.Cycle(context.Background())
	var reports int
	for _, m := range mail.msgs {
		if m.Report {
			reports++
			if !strings.HasPrefix(m.Title, "Tagesbericht: 1 kritisch, 7 Warnungen, 3 Info") {
				t.Errorf("report title %q", m.Title)
			}
		}
	}
	n := len(mail.msgs)
	advance(e, f, 5*time.Minute)
	e.Cycle(context.Background())
	if reports != 1 || len(mail.msgs) != n || e.State.LastReport != "2026-11-28" {
		t.Errorf("reports: %d, messages %d → %d", reports, n, len(mail.msgs))
	}
	// After a restart late in the evening no report for today.
	e.State.LastReport = ""
	f.Time = time.Date(2026, 11, 28, 23, 0, 0, 0, time.Local)
	n = len(mail.msgs)
	e.Cycle(context.Background())
	for _, m := range mail.msgs[n:] {
		if m.Report {
			t.Error("late report sent")
		}
	}
}

type slowCheck struct{}

func (slowCheck) Name() string { return "smart" }
func (slowCheck) Run(ctx context.Context, env *check.Env) []model.Result {
	<-ctx.Done()
	return []model.Result{{Check: "smart", Key: "smart.sda", Level: model.OK, Title: "teilweise"}}
}

type panicCheck struct{}

func (panicCheck) Name() string                                   { return "docker" }
func (panicCheck) Run(context.Context, *check.Env) []model.Result { panic("kaputt") }

func TestTimeoutAndPanic(t *testing.T) {
	env := &check.Env{Sys: &sys.Fake{}, Now: time.Now()}
	rs, ran := RunChecks(context.Background(), []check.Check{slowCheck{}, panicCheck{}}, env, 20*time.Millisecond)
	if !ran["smart"] || !ran["docker"] {
		t.Errorf("ran %v", ran)
	}
	keys := map[string]model.Result{}
	for _, r := range rs {
		keys[r.Check+"|"+r.Key] = r
	}
	if r := keys["smart|smart.timeout"]; r.Level != model.Warn || !strings.Contains(r.Text, "abgebrochen") {
		t.Errorf("timeout result: %+v", r)
	}
	if !keys["smart|*"].Keep || !keys["docker|*"].Keep {
		t.Error("timeout/panic must keep previous entries")
	}
	if _, partial := keys["smart|smart.sda"]; partial {
		t.Error("partial result of timed-out check used")
	}
	if r := keys["docker|docker.panic"]; r.Level != model.Warn || !strings.Contains(r.Text, "kaputt") {
		t.Errorf("panic result: %+v", r)
	}

	// The keep result protects open problems from being "resolved".
	st := state.New()
	all := map[string]bool{"smart": true, "docker": true}
	st.Update([]model.Result{{Check: "smart", Key: "smart.sdb", Level: model.Warn, Title: "x"}}, map[string]bool{"smart": true}, all, time.Now(), model.Warn, false)
	st.Update(rs, ran, all, time.Now(), model.Warn, false)
	if e := st.Entries["smart.sdb"]; e == nil || e.Gone || e.Level != model.Warn {
		t.Errorf("entry after timeout: %+v", e)
	}
}

// TestDefaultDelays runs the recorded scenario with the default settings:
// nothing is sent in the first run, the critical problem follows after the
// next check, the warnings after two hours, bundled with what is still open.
// With NASMELDER_BEISPIEL=<file> the rendered mails are written there.
func TestDefaultDelays(t *testing.T) {
	e, f, rec := setup(t)
	d := config.Defaults().Notify
	e.Cfg.Notify.WarnDelay, e.Cfg.Notify.CriticalDelay = d.WarnDelay, d.CriticalDelay
	e.Cycle(context.Background())
	if len(rec.msgs) != 0 {
		t.Fatalf("first run sent %q", rec.msgs[0].Title)
	}
	advance(e, f, 5*time.Minute)
	e.Cycle(context.Background())
	if len(rec.msgs) != 1 || rec.msgs[0].Title != "KRITISCH: Dienst nginx.service läuft nicht" {
		t.Fatalf("critical after 5 min: %d %+v", len(rec.msgs), rec.msgs)
	}
	for i := 0; i < 22; i++ { // until 1:55 after the start
		advance(e, f, 5*time.Minute)
		e.Cycle(context.Background())
	}
	if len(rec.msgs) != 1 {
		t.Fatalf("warning before warn_delay: %q", rec.msgs[len(rec.msgs)-1].Title)
	}
	advance(e, f, 5*time.Minute)
	e.Cycle(context.Background())
	if len(rec.msgs) != 2 {
		t.Fatalf("warnings after 2 h: %d messages", len(rec.msgs))
	}
	w := rec.msgs[1]
	if w.Level != model.Warn || !strings.Contains(w.Title, "(+6 weitere)") || !strings.HasPrefix(w.Body, "7 Punkte zu erledigen:\n• ") ||
		!strings.Contains(w.Body, "Weiterhin offen (schon gemeldet):\n• KRITISCH: Dienst nginx.service läuft nicht (seit 28.11.2026 10:00)") {
		t.Errorf("bundled warnings: %q\n%s", w.Title, w.Body)
	}
	for _, s := range []string{"Was ist los? ", "Ist es schlimm? ", "Musst du etwas tun? Ja, "} {
		if strings.Count(w.Body, s) != 7 {
			t.Errorf("%q: %d times, want 7:\n%s", s, strings.Count(w.Body, s), w.Body)
		}
	}
	if dir := os.Getenv("NASMELDER_BEISPIEL"); dir != "" {
		link := "https://nas.example.org:5001"
		var out strings.Builder
		write := func(name string, m notify.Message) {
			fmt.Fprintf(&out, "==================== %s ====================\nBetreff: %s\n\n%s\n\n-- \nnasmelder auf nas1. Aktueller Zustand: Weboberfläche oder „nasmelder check“.\n%s\n\n",
				name, notify.Subject("nas1", m), m.Body, link)
			if err := os.WriteFile(filepath.Join(dir, name+".html"), []byte(notify.RenderHTML("nas1", link, m)), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		write("mail-1-kritisch", rec.msgs[0])
		write("mail-2-sammelmail", rec.msgs[1])
		// A share changed, but its snapshot is old.
		f2, _ := sys.LoadFake(testdata)
		f2.Commands = append(f2.Commands,
			sys.FakeCommand{Args: []string{"btrfs", "subvolume", "show", "/volume1/Backup-Remote"}, Text: "\tGeneration: \t\t5319\n"},
			sys.FakeCommand{Args: []string{"btrfs", "subvolume", "show", "/volume1/.snapshots/Backup-Remote.20261126T2300"}, Text: "\tGen at creation: \t531\n"})
		sc := &check.Snapshots{Cfg: config.Defaults().Checks.Snapshots}
		for _, r := range sc.Run(context.Background(), &check.Env{Sys: f2, Now: f2.Now()}) {
			if r.Key != "snapshots.Backup-Remote" {
				continue
			}
			en := state.Entry{Key: r.Key, Check: r.Check, Level: r.Level, Title: r.Title, Text: r.Text, Impact: r.Impact, Action: r.Action,
				Since: f2.Now().Add(-2 * time.Hour), ProblemSince: f2.Now().Add(-2 * time.Hour)}
			write("mail-3-snapshot", notify.Compose([]state.Event{{Kind: state.KindNew, Entry: en}}, nil))
			en.NotifiedTitle, en.Level, en.Title = en.Title, model.OK, "Snapshot Backup-Remote: vor 12 Min."
			write("mail-4-erledigt", notify.Compose([]state.Event{{Kind: state.KindResolved, Entry: en}}, nil))
		}
		if err := os.WriteFile(filepath.Join(dir, "beispielmails.txt"), []byte(out.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStatusLegacyLink(t *testing.T) {
	for _, tc := range []struct{ file, other string }{{"state.json", "zustand.json"}, {"zustand.json", "state.json"}} {
		e, _, _ := setup(t)
		dir := t.TempDir()
		e.Cfg.StatusFile = filepath.Join(dir, tc.file)
		if err := e.WriteStatus("host", time.Now()); err != nil {
			t.Fatal(err)
		}
		a, err1 := os.ReadFile(filepath.Join(dir, tc.file))
		b, err2 := os.ReadFile(filepath.Join(dir, tc.other))
		if err1 != nil || err2 != nil || string(a) != string(b) || len(a) == 0 {
			t.Errorf("%s / %s: %v %v", tc.file, tc.other, err1, err2)
		}
		// second write keeps the link
		if err := e.WriteStatus("host", time.Now()); err != nil {
			t.Fatal(err)
		}
	}
}
