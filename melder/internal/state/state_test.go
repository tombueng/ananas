package state

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
	_ "time/tzdata"

	"nasmelder/internal/config"
	"nasmelder/internal/model"
)

func TestMain(m *testing.M) {
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		panic(err)
	}
	time.Local = loc
	os.Exit(m.Run())
}

var (
	t0  = time.Date(2026, 11, 28, 10, 0, 0, 0, time.Local) // 10:00, outside quiet hours
	all = map[string]bool{"smart": true, "docker": true, "filesystem": true}
	// policy reports at once (no warn/critical delay): these tests are about
	// the transitions; TestDelays covers the delays.
	policy = Policy{MinLevel: model.Warn, Remind: 24 * time.Hour, ResolveDelay: 10 * time.Minute,
		Quiet: config.ClockRange{From: 22 * 60, To: 7 * 60, Set: true}}
	// delayed is the default policy of nasmelder.
	delayed = func() Policy {
		p := policy
		p.WarnDelay, p.CriticalDelay = 2*time.Hour, 5*time.Minute
		return p
	}()
)

func res(check, key string, l model.Level, title string) model.Result {
	return model.Result{Check: check, Key: key, Level: l, Title: title}
}

// cycle runs Update + Pending + MarkNotified like the engine does.
func cycle(s *State, now time.Time, rs ...model.Result) []Event {
	return cycleWith(s, policy, false, now, rs...)
}

func cycleWith(s *State, p Policy, dropMissing bool, now time.Time, rs ...model.Result) []Event {
	ran := map[string]bool{}
	for _, r := range rs {
		ran[r.Check] = true
	}
	s.Update(rs, ran, all, now, p.MinLevel, dropMissing)
	evs := s.Pending(now, p)
	s.MarkNotified(evs, now)
	return evs
}

func kinds(evs []Event) []Kind {
	var k []Kind
	for _, e := range evs {
		k = append(k, e.Kind)
	}
	return k
}

func expectKinds(t *testing.T, step string, evs []Event, want ...Kind) {
	t.Helper()
	got := kinds(evs)
	if len(got) != len(want) {
		t.Fatalf("%s: events %v, want %v", step, got, want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("%s: events %v, want %v", step, got, want)
		}
	}
}

func TestLifecycle(t *testing.T) {
	s := New()
	ok := res("filesystem", "filesystem./volume1", model.OK, "/volume1: 70 % belegt")
	warn := res("filesystem", "filesystem./volume1", model.Warn, "/volume1 zu 87 % voll")
	crit := res("filesystem", "filesystem./volume1", model.Critical, "/volume1 zu 96 % voll")

	expectKinds(t, "ok at start", cycle(s, t0, ok))
	evs := cycle(s, t0.Add(5*time.Minute), warn)
	expectKinds(t, "new problem", evs, KindNew)
	if evs[0].From != model.OK || evs[0].Entry.Since != t0.Add(5*time.Minute) {
		t.Errorf("event: %+v", evs[0])
	}
	expectKinds(t, "unchanged", cycle(s, t0.Add(10*time.Minute), warn))
	expectKinds(t, "worse", cycle(s, t0.Add(15*time.Minute), crit), KindWorse)
	// Better needs to be stable for ResolveDelay.
	expectKinds(t, "better, not yet stable", cycle(s, t0.Add(20*time.Minute), warn))
	expectKinds(t, "better, stable", cycle(s, t0.Add(30*time.Minute), warn), KindBetter)
	// Reminder after 24 h without change.
	expectKinds(t, "before reminder", cycle(s, t0.Add(23*time.Hour), warn))
	expectKinds(t, "reminder", cycle(s, t0.Add(24*time.Hour+30*time.Minute), warn), KindReminder)
	expectKinds(t, "no double reminder", cycle(s, t0.Add(24*time.Hour+35*time.Minute), warn))
	// Resolved after the delay; the event carries the old title.
	expectKinds(t, "ok, not yet stable", cycle(s, t0.Add(25*time.Hour), ok))
	evs = cycle(s, t0.Add(25*time.Hour+10*time.Minute), ok)
	expectKinds(t, "resolved", evs, KindResolved)
	if evs[0].Entry.NotifiedTitle != "/volume1 zu 87 % voll" || evs[0].Entry.Title != "/volume1: 70 % belegt" {
		t.Errorf("resolved titles: %+v", evs[0].Entry)
	}
	expectKinds(t, "quiet afterwards", cycle(s, t0.Add(26*time.Hour), ok))
}

func TestFlappingIsSuppressed(t *testing.T) {
	s := New()
	warn := res("docker", "docker.teddycloud", model.Warn, "ungesund")
	expectKinds(t, "new", cycle(s, t0, warn), KindNew)
	// Briefly fine, then bad again: no resolved/new pair.
	expectKinds(t, "fine 5 min", cycle(s, t0.Add(5*time.Minute)))
	expectKinds(t, "bad again", cycle(s, t0.Add(10*time.Minute), warn))
}

func TestQuietHours(t *testing.T) {
	s := New()
	night := time.Date(2026, 11, 28, 23, 30, 0, 0, time.Local)
	warn := res("filesystem", "filesystem./", model.Warn, "voll")
	crit := res("smart", "smart.sda", model.Critical, "SMART meldet Ausfall")
	evs := cycle(s, night, warn, crit)
	expectKinds(t, "night: only critical", evs, KindNew)
	if evs[0].Entry.Key != "smart.sda" {
		t.Errorf("got %s", evs[0].Entry.Key)
	}
	// The warning is delivered when the quiet hours end.
	morning := time.Date(2026, 11, 29, 7, 0, 0, 0, time.Local)
	evs = cycle(s, morning, warn, crit)
	expectKinds(t, "morning", evs, KindNew)
	if evs[0].Entry.Key != "filesystem./" {
		t.Errorf("got %s", evs[0].Entry.Key)
	}
	// A warning that came and went during the night is never sent.
	s2 := New()
	cycle(s2, night, warn)
	cycle(s2, night.Add(time.Hour), res("filesystem", "filesystem./", model.OK, "ok"))
	expectKinds(t, "gone by morning", cycle(s2, morning, res("filesystem", "filesystem./", model.OK, "ok")))
	// Reminders wait for the morning, even for critical problems.
	s3 := New()
	cycle(s3, t0, crit)
	expectKinds(t, "reminder at night", cycle(s3, night.Add(24*time.Hour), crit))
	expectKinds(t, "reminder in the morning", cycle(s3, morning.Add(24*time.Hour), crit), KindReminder)
}

func TestGoneAndKeep(t *testing.T) {
	s := New()
	a := res("docker", "docker.a", model.Warn, "a kaputt")
	b := res("docker", "docker.b", model.Warn, "b kaputt")
	summary := res("docker", "docker", model.OK, "alles gut")
	expectKinds(t, "two problems", cycle(s, t0, a, b), KindNew, KindNew)

	// Docker API unreachable: keep everything ("docker.*").
	keep := model.Result{Check: "docker", Key: "docker.*", Keep: true}
	down := res("docker", "docker", model.Warn, "Docker nicht erreichbar")
	expectKinds(t, "api down", cycle(s, t0.Add(5*time.Minute), keep, down), KindNew)
	if s.Entries["docker.a"] == nil || s.Entries["docker.a"].Gone {
		t.Fatal("kept entry vanished")
	}
	// Container a removed, b fine: both disappear from the results.
	cycle(s, t0.Add(10*time.Minute), summary)
	if !s.Entries["docker.a"].Gone {
		t.Fatal("missing key not marked gone")
	}
	evs := cycle(s, t0.Add(20*time.Minute), summary)
	expectKinds(t, "resolved after delay", evs, KindResolved, KindResolved, KindResolved)
	if len(s.Entries) != 1 || s.Entries["docker"] == nil {
		t.Errorf("entries after resolution: %v", s.Entries)
	}
	// OK entries that disappear are dropped silently.
	cycle(s, t0.Add(30*time.Minute), res("docker", "docker.c", model.OK, "x"))
	if s.Entries["docker"] != nil {
		t.Error("vanished OK entry kept")
	}

	// Keep without previous state stores the result (sleeping disk).
	sleep := model.Result{Check: "smart", Key: "smart.sdc", Level: model.OK, Title: "schläft", Keep: true}
	cycle(s, t0, sleep)
	if s.Entries["smart.sdc"] == nil {
		t.Fatal("keep without previous state not stored")
	}
	// Keep with previous problem keeps the problem.
	cycle(s, t0, res("smart", "smart.sdc", model.Warn, "8 schwebende Sektoren"))
	cycle(s, t0.Add(time.Hour), sleep)
	if e := s.Entries["smart.sdc"]; e.Level != model.Warn || e.Title != "8 schwebende Sektoren" {
		t.Errorf("sleeping disk lost its problem: %+v", e)
	}
}

// A warning for one hour must not cause a
// mail, neither "new" nor "resolved".
func TestDelays(t *testing.T) {
	s := New()
	ok := res("snapshots", "snapshots.homes", model.OK, "Snapshot homes: vor 10 Min.")
	warn := res("snapshots", "snapshots.homes", model.Warn, "Freigabe „homes“: letzter Snapshot vor 31 Std.")
	all["snapshots"] = true
	defer delete(all, "snapshots")
	cycleWith(s, delayed, false, t0, ok)
	for m := 5; m <= 65; m += 5 {
		expectKinds(t, "short warning", cycleWith(s, delayed, false, t0.Add(time.Duration(m)*time.Minute), warn))
	}
	for m := 70; m <= 120; m += 5 {
		expectKinds(t, "back to ok", cycleWith(s, delayed, false, t0.Add(time.Duration(m)*time.Minute), ok))
	}
	// A warning that lasts is reported once warn_delay has passed.
	start := t0.Add(3 * time.Hour)
	expectKinds(t, "warning starts", cycleWith(s, delayed, false, start, warn))
	expectKinds(t, "after 1:55", cycleWith(s, delayed, false, start.Add(115*time.Minute), warn))
	expectKinds(t, "after 2:00", cycleWith(s, delayed, false, start.Add(2*time.Hour), warn), KindNew)

	// Critical: confirmed by the next check, not at first sight.
	s2 := New()
	crit := res("smart", "smart.sda", model.Critical, "SSD sda: SMART meldet Ausfall")
	expectKinds(t, "critical first seen", cycleWith(s2, delayed, false, t0, crit))
	expectKinds(t, "critical confirmed", cycleWith(s2, delayed, false, t0.Add(5*time.Minute), crit), KindNew)

	// Hopping between warning and critical: the clock runs from the first
	// sign of the problem, not from the last change of level.
	s3 := New()
	w := res("smart", "smart.sdb", model.Warn, "warm")
	c := res("smart", "smart.sdb", model.Critical, "heiß")
	var got []Event
	for m := 0; m <= 120; m += 5 {
		r := w
		if (m/5)%2 == 1 {
			r = c
		}
		got = append(got, cycleWith(s3, delayed, false, t0.Add(time.Duration(m)*time.Minute), r)...)
	}
	expectKinds(t, "hopping", got, KindNew)
	if !got[0].Entry.ProblemSince.Equal(t0) {
		t.Errorf("problem since %v, want %v", got[0].Entry.ProblemSince, t0)
	}

	// State file of an older version: no ProblemSince, the level's Since counts.
	s4 := New()
	s4.Entries["smart.sdc"] = &Entry{Key: "smart.sdc", Check: "smart", Level: model.Warn, Since: t0.Add(-3 * time.Hour), Notified: model.OK}
	evs := cycleWith(s4, delayed, false, t0, res("smart", "smart.sdc", model.Warn, "x"))
	expectKinds(t, "old state file", evs, KindNew)
}

// Keys that vanish in the first run after a start (configuration changed,
// e.g. /srv/dev-disk-by-uuid-… renamed to /volume1) are dropped silently.
func TestDropMissingAfterRestart(t *testing.T) {
	s := New()
	old := res("filesystem", "filesystem./srv/dev-disk-by-uuid-bb83", model.Warn, "zu 87 % voll")
	expectKinds(t, "reported", cycle(s, t0, old), KindNew)
	renamed := res("filesystem", "filesystem./volume1", model.Warn, "/volume1 zu 87 % voll")
	expectKinds(t, "first run after restart", cycleWith(s, policy, true, t0.Add(5*time.Minute), renamed), KindNew)
	if s.Entries[old.Key] != nil {
		t.Error("renamed key kept")
	}
	expectKinds(t, "no resolved message", cycle(s, t0.Add(30*time.Minute), renamed))
}

func TestOpenKnownAndTouch(t *testing.T) {
	s := New()
	a := res("docker", "docker.a", model.Warn, "a")
	b := res("smart", "smart.sda", model.Critical, "b")
	cycle(s, t0, a, b)
	open := s.OpenKnown(policy, map[string]bool{"docker.a": true})
	if len(open) != 1 || open[0].Key != "smart.sda" {
		t.Fatalf("open %+v", open)
	}
	s.Touch(open, t0.Add(20*time.Hour))
	// The reminder of b now runs from the touch, a's from the first message.
	expectKinds(t, "reminder only for a", cycle(s, t0.Add(25*time.Hour), a, b), KindReminder)
	if s.Entries["docker.a"].NotifiedAt != t0.Add(25*time.Hour) {
		t.Error("reminder for wrong entry")
	}
}

func TestDisabledCheckDropped(t *testing.T) {
	s := New()
	cycle(s, t0, res("smart", "smart.sda", model.Warn, "x"))
	s.Update(nil, map[string]bool{}, map[string]bool{"docker": true}, t0.Add(time.Minute), model.Warn, false)
	if len(s.Entries) != 0 {
		t.Errorf("entries of disabled check kept: %v", s.Entries)
	}
	if evs := s.Pending(t0.Add(time.Minute), policy); len(evs) != 0 {
		t.Errorf("events: %v", evs)
	}
}

func TestSaveLoad(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	s, err := Load(path)
	if err != nil || len(s.Entries) != 0 {
		t.Fatalf("missing file: %v %v", s, err)
	}
	cycle(s, t0, res("smart", "smart.sda", model.Critical, "kaputt"))
	s.Memory["updates"] = []byte(`{"last_run":"2026-11-28T10:00:00+01:00"}`)
	s.LastReport = "2026-11-28"
	if err := s.Save(path); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(path)
	if st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode())
	}
	l, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	e := l.Entries["smart.sda"]
	if e == nil || e.Level != model.Critical || e.Notified != model.Critical || !e.Since.Equal(t0) || l.LastReport != "2026-11-28" {
		t.Errorf("round trip: %+v", e)
	}
	var mem struct {
		LastRun time.Time `json:"last_run"`
	}
	if err := json.Unmarshal(l.Memory["updates"], &mem); err != nil || !mem.LastRun.Equal(t0) {
		t.Errorf("memory: %s", l.Memory["updates"])
	}
	os.WriteFile(path, []byte("{kaputt"), 0o600)
	if _, err := Load(path); err == nil {
		t.Error("corrupt file accepted")
	}
	os.WriteFile(path, []byte(`{"version": 99}`), 0o600)
	if _, err := Load(path); err == nil {
		t.Error("wrong version accepted")
	}
}

func TestVisibleOrder(t *testing.T) {
	s := New()
	cycle(s, t0, res("docker", "docker", model.OK, "d"), res("smart", "smart.sdb", model.OK, "b"),
		res("smart", "smart.sda", model.OK, "a"), res("filesystem", "filesystem./", model.OK, "f"))
	v := s.Visible([]string{"smart", "filesystem", "docker"})
	var keys []string
	for _, e := range v {
		keys = append(keys, e.Key)
	}
	want := []string{"smart.sda", "smart.sdb", "filesystem./", "docker"}
	for i := range want {
		if keys[i] != want[i] {
			t.Fatalf("order %v, want %v", keys, want)
		}
	}
}
