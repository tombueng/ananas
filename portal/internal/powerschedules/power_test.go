package powerschedules

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"nasportal/internal/model"
)

const analyzeOut = `  Original form: Mon..Fri 04:30
Normalized form: Mon..Fri *-*-* 04:30:00
    Next elapse: Mon 2026-11-30 04:30:00 CET
       (in UTC): Mon 2026-11-30 03:30:00 UTC
       From now: 1 day 21h left
   Iteration #2: Tue 2026-12-01 04:30:00 CET
       (in UTC): Tue 2026-12-01 03:30:00 UTC
       From now: 2 days left
`

func TestParseAnalyze(t *testing.T) {
	c := ParseAnalyze("Mon..Fri 04:30", analyzeOut)
	if c.Normalized != "Mon..Fri *-*-* 04:30:00" || len(c.Next) != 2 || c.Next[0] != 1796009400 {
		t.Fatalf("%+v", c)
	}
	if c := ParseAnalyze("2020-01-01", "Normalized form: 2020-01-01 00:00:00\n    Next elapse: never\n"); len(c.Next) != 0 {
		t.Fatal("never")
	}
}

type fake struct{ calls []string }

func (f *fake) run(_ context.Context, _ string, name string, args ...string) (string, error) {
	f.calls = append(f.calls, name+" "+strings.Join(args, " "))
	if name == "systemd-analyze" {
		if strings.Contains(args[len(args)-1], "kaputt") {
			return "Failed to parse calendar specification", os.ErrInvalid
		}
		if strings.HasPrefix(args[len(args)-1], "2020") {
			return "Normalized form: 2020-01-01 00:00:00\n    Next elapse: never\n", nil
		}
		return analyzeOut, nil
	}
	return "", nil
}

func TestCreateListDelete(t *testing.T) {
	dir := t.TempDir()
	root := t.TempDir()
	f := &fake{}
	m := &Manager{Dir: dir, Run: f.run, Root: root, Show: func(_ context.Context, unit string) model.TimerInfo {
		return model.TimerInfo{Unit: unit, Found: true, Active: "active", Next: 1796009400}
	}}
	ctx := context.Background()
	bad := []struct{ action, cal, label string }{
		{"halt", "Mon 04:30", ""}, {"reboot", "Mon 04:30\nExecStart=/bin/sh", ""}, {"reboot", "-x", ""},
		{"reboot", "kaputt 99:99", ""}, {"reboot", "2020-01-01", ""}, {"reboot", "Mon 04:30", "a\nb"},
	}
	for _, b := range bad {
		if _, err := m.Create(ctx, b.action, b.cal, b.label); err == nil {
			t.Errorf("accepted %+v", b)
		}
	}
	s, err := m.Create(ctx, "reboot", "Mon..Fri 04:30", "Wochentags 100% frisch")
	if err != nil {
		t.Fatal(err)
	}
	tb, _ := os.ReadFile(filepath.Join(dir, Prefix+s.ID+".timer"))
	sb, _ := os.ReadFile(filepath.Join(dir, Prefix+s.ID+".service"))
	if !strings.Contains(string(tb), "OnCalendar=Mon..Fri 04:30\n") || !strings.Contains(string(sb), "ExecStart=/usr/bin/systemctl reboot\n") ||
		!strings.Contains(string(sb), "100%% frisch") {
		t.Fatalf("units:\n%s\n%s", tb, sb)
	}
	if !strings.Contains(strings.Join(f.calls, ";"), "systemctl enable --now "+Prefix+s.ID+".timer") {
		t.Fatalf("calls %v", f.calls)
	}
	os.MkdirAll(filepath.Join(root, "run/systemd/shutdown"), 0o755)
	os.WriteFile(filepath.Join(root, "run/systemd/shutdown/scheduled"), []byte("USEC=1795900000000000\nWARN_WALL=1\nMODE=reboot\n"), 0o644)
	e, _ := m.List(ctx)
	if len(e.Schedules) != 1 || e.Schedules[0].Label != "Wochentags 100% frisch" || e.Schedules[0].Action != "reboot" ||
		e.Next == nil || e.Next.Source != "shutdown" || e.Next.Time != 1795900000 || e.Wake.Available {
		t.Fatalf("list %+v next %+v", e, e.Next)
	}
	os.Remove(filepath.Join(root, "run/systemd/shutdown/scheduled"))
	if e, _ := m.List(ctx); e.Next == nil || e.Next.ID != s.ID {
		t.Fatalf("next: %+v", e.Next)
	}
	if err := m.Delete(ctx, "../../x"); model.KindOf(err) != model.KindInvalid {
		t.Fatal("bad id")
	}
	if err := m.Delete(ctx, "abcdef"); model.KindOf(err) != model.KindNotFound {
		t.Fatal("missing id")
	}
	if err := m.Delete(ctx, s.ID); err != nil {
		t.Fatal(err)
	}
	if e, _ := m.List(ctx); len(e.Schedules) != 0 {
		t.Fatal("not deleted")
	}
}

func TestCreateSleepListDelete(t *testing.T) {
	dir := t.TempDir()
	f := &fake{}
	m := &Manager{Dir: dir, Run: f.run, Root: t.TempDir(), Show: func(_ context.Context, unit string) model.TimerInfo {
		return model.TimerInfo{Unit: unit, Found: true, Active: "active", Next: 1796009400}
	}}
	ctx := context.Background()
	for _, c := range []struct{ mode, wake string }{{"hibernate", "06:30"}, {"suspend", "6:30"}, {"suspend", "24:00"}, {"suspend", "06:30;rm"}} {
		if _, err := m.CreateSleep(ctx, c.mode, "Mon..Fri 23:00", c.wake, ""); err == nil {
			t.Errorf("%+v must be refused", c)
		}
	}
	if _, err := m.Create(ctx, "sleep", "Mon..Fri 23:00", ""); err == nil {
		t.Fatal("the generic Create must not create sleep schedules (no wake time)")
	}
	s, err := m.CreateSleep(ctx, "suspend", "Mon..Fri 23:00", "06:30", "Nachts")
	if err != nil {
		t.Fatal(err)
	}
	if s.Action != "sleep" || s.Mode != "suspend" || s.Wake != "06:30" {
		t.Fatalf("%+v", s)
	}
	b, _ := os.ReadFile(filepath.Join(dir, Prefix+s.ID+".service"))
	if !strings.Contains(string(b), "ExecStart=/usr/bin/nasportal power sleep --scheduled --mode suspend --wake 06:30\n") ||
		!strings.Contains(string(b), "TimeoutStartSec=infinity") {
		t.Fatalf("%s", b)
	}
	e, _ := m.List(ctx)
	if len(e.Schedules) != 1 || e.Schedules[0].Action != "sleep" || e.Schedules[0].Wake != "06:30" || e.Schedules[0].Mode != "suspend" || e.Schedules[0].Label != "Nachts" {
		t.Fatalf("%+v", e.Schedules)
	}
	if e.Next == nil || e.Next.Action != "sleep" {
		t.Fatalf("%+v", e.Next)
	}
	if err := m.Delete(ctx, s.ID); err != nil {
		t.Fatal(err)
	}
}

func TestWakeAvailableWithRTC(t *testing.T) {
	root := t.TempDir()
	m := &Manager{Dir: t.TempDir(), Run: (&fake{}).run, Root: root, Show: func(context.Context, string) model.TimerInfo { return model.TimerInfo{} }}
	if e, _ := m.List(context.Background()); e.Wake.Available || e.Wake.Reason == "" {
		t.Fatalf("%+v", e.Wake)
	}
	os.MkdirAll(filepath.Join(root, "sys/class/rtc/rtc0"), 0o755)
	os.WriteFile(filepath.Join(root, "sys/class/rtc/rtc0/wakealarm"), nil, 0o644)
	if e, _ := m.List(context.Background()); !e.Wake.Available || !e.Wake.RTCPresent || e.Wake.Reason != "" {
		t.Fatalf("%+v", e.Wake)
	}
}
