package power

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nasportal/internal/config"
)

const busctlReal = `a(ssssuu) 3 "shutdown" "Libvirt QEMU" "QEMU/KVM virtual machines are running" "delay" 0 1069 "shutdown" "Unattended Upgrades Shutdown" "Laufende Aktualisierungen anhalten oder Aktualisierungen vor dem Herunterfahren durchf\303\274hren." "delay" 0 1101 "sleep:shutdown" "backup-hook" "Kopia \"nightly\" runs" "block" 1000 4242`

const loginctlReal = `1755 1026 alice         - 3758107 manager - no -
1758 1026 alice         - 3758201 user    - no -
1909 1030 nas2-backup - 3948374 user    - no -
1911 1030 nas2-backup - 3948386 manager - no -
`

func TestParseInhibitors(t *testing.T) {
	in := ParseInhibitors(busctlReal)
	if len(in) != 3 {
		t.Fatalf("%+v", in)
	}
	if in[1].Why != "Laufende Aktualisierungen anhalten oder Aktualisierungen vor dem Herunterfahren durchführen." || in[1].Mode != "delay" {
		t.Fatalf("%+v", in[1])
	}
	if in[2].Mode != "block" || in[2].Why != `Kopia "nightly" runs` || in[2].What != "sleep:shutdown" {
		t.Fatalf("%+v", in[2])
	}
	if len(ParseInhibitors(`a(ssssuu) 0`)) != 0 {
		t.Fatal("empty list")
	}
}

func TestParseSessions(t *testing.T) {
	u := ParseSessions(loginctlReal)
	if len(u) != 2 || u[0] != "alice" || u[1] != "nas2-backup" {
		t.Fatalf("only class user counts: %v", u)
	}
}

func sleepFixture(t *testing.T) (*SleepEnv, *[]string) {
	root := t.TempDir()
	put(t, root, "sys/power/state", "freeze mem disk\n")
	put(t, root, "sys/class/rtc/rtc0/wakealarm", "\n")
	put(t, root, "proc/100/comm", "bash\n")
	var calls []string
	cfg := config.Defaults().Power.Sleep
	cfg.Enabled = true
	e := &SleepEnv{Root: root, Cfg: cfg, Now: func() time.Time { return time.Unix(1_800_000_000, 0) }}
	e.Run = func(_ context.Context, _ string, name string, args ...string) (string, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		switch name {
		case "busctl":
			return `a(ssssuu) 0`, nil
		case "loginctl":
			return "", nil
		}
		return "", nil
	}
	return e, &calls
}

func kinds(bl []Blocker) string {
	var k []string
	for _, b := range bl {
		k = append(k, b.Kind+":"+b.Name)
	}
	return strings.Join(k, ",")
}

func TestBlockersNone(t *testing.T) {
	e, _ := sleepFixture(t)
	if bl := e.Blockers(context.Background(), "suspend", time.Unix(1_800_030_000, 0)); len(bl) != 0 {
		t.Fatalf("%+v", bl)
	}
}

func TestBlockersAll(t *testing.T) {
	e, _ := sleepFixture(t)
	put(t, e.Root, "proc/200/comm", "kopia\n")
	put(t, e.Root, "proc/201/comm", "kopia\n")
	put(t, e.Root, "proc/202/comm", "dpkg\n")
	e.SMBSessions = func(context.Context) (int, error) { return 2, nil }
	e.RunningVMs = func(context.Context) ([]string, error) { return []string{"homeassistant", "test"}, nil }
	e.Cfg.IgnoreVMs = []string{"test"}
	e.UPSOnBattery = func() (bool, string) { return true, "OB DISCHRG" }
	e.NetKBps = func() float64 { return 900 }
	e.RunningJobs = func(context.Context) []string { return []string{"apt upgrade"} }
	e.Run = func(_ context.Context, _ string, name string, args ...string) (string, error) {
		switch name {
		case "busctl":
			return busctlReal, nil
		case "loginctl":
			return loginctlReal, nil
		}
		return "", nil
	}
	put(t, e.Root, "run/ananas/keep-awake/photo-import", "reason=Immich import\npid=100\n")
	put(t, e.Root, "run/ananas/keep-awake/stale", "pid=99999\nreason=gone\n")
	put(t, e.Root, "run/ananas/keep-awake/expired", "until=1700000000\nreason=old\n")
	put(t, e.Root, "run/ananas/keep-awake/plain", "building the index\n")
	got := kinds(e.Blockers(context.Background(), "suspend", time.Unix(1_800_030_000, 0)))
	for _, want := range []string{"process:kopia", "process:dpkg", "smb:", "login:alice", "login:nas2-backup", "vm:homeassistant",
		"ups:OB DISCHRG", "network:", "job:apt upgrade", "inhibitor:backup-hook", "keep_awake:photo-import", "keep_awake:plain"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in %s", want, got)
		}
	}
	for _, not := range []string{"vm:test", "keep_awake:stale", "keep_awake:expired", "Libvirt", "inhibitor:Unattended"} {
		if strings.Contains(got, not) {
			t.Errorf("unexpected %s in %s", not, got)
		}
	}
	// a VM does not stop a power-off + wake plan the same way: only suspend freezes it (poweroff stops it cleanly anyway)
	got = kinds(e.Blockers(context.Background(), "poweroff", time.Unix(1_800_030_000, 0)))
	if strings.Contains(got, "vm:") {
		t.Errorf("poweroff must not be blocked by VMs: %s", got)
	}
}

func TestBlockersHardModeAndRTC(t *testing.T) {
	e, _ := sleepFixture(t)
	os.Remove(filepath.Join(e.Root, "sys/power/state"))
	os.Remove(filepath.Join(e.Root, "sys/class/rtc/rtc0/wakealarm"))
	bl := e.Blockers(context.Background(), "suspend", time.Unix(1_800_030_000, 0))
	if len(bl) != 2 || !bl[0].Hard || !bl[1].Hard || bl[0].Kind != "mode" || bl[1].Kind != "rtc" {
		t.Fatalf("%+v", bl)
	}
	put(t, e.Root, "sys/power/state", "freeze\n") // nothing to suspend to
	if ok, why := CanSuspend(e.Root); ok || why != "no_mem_state" {
		t.Fatal(ok, why)
	}
}

func TestNextWake(t *testing.T) {
	loc := time.FixedZone("x", 3600)
	now := time.Date(2026, 12, 2, 23, 30, 0, 0, loc)
	w, err := NextWake(now, "06:30", 10*time.Minute)
	if err != nil || !w.Equal(time.Date(2026, 12, 3, 6, 30, 0, 0, loc)) {
		t.Fatal(w, err)
	}
	now = time.Date(2026, 12, 2, 6, 25, 0, 0, loc)
	w, _ = NextWake(now, "06:30", 10*time.Minute) // too close: tomorrow
	if w.Day() != 3 {
		t.Fatal(w)
	}
	if _, err := NextWake(now, "25:99", 0); err == nil {
		t.Fatal("bad time")
	}
}

func TestConflicts(t *testing.T) {
	now := time.Unix(1000, 0).UTC()
	c := Conflicts(now, time.Unix(5000, 0), []Event{{ID: "a1", Action: "reboot", Time: 3000}, {ID: "b2", Action: "poweroff", Time: 6000}, {ID: "c3", Action: "reboot", Time: 500}})
	if len(c) != 1 || !strings.Contains(c[0], "reboot a1") {
		t.Fatalf("%v", c)
	}
}

func TestSleepSuspendFlow(t *testing.T) {
	e, calls := sleepFixture(t)
	wake := time.Unix(1_800_030_000, 0)
	var rec []LastSleep
	res := e.Sleep(context.Background(), SleepRequest{Mode: "suspend", Wake: wake}, func(l LastSleep) { rec = append(rec, l) })
	if res.Result != "slept" {
		t.Fatalf("%+v", res)
	}
	joined := strings.Join(*calls, "|")
	if !strings.Contains(joined, "systemctl suspend") {
		t.Fatal(joined)
	}
	if len(rec) != 1 || rec[0].Result != "sleeping" {
		t.Fatalf("the attempt must be recorded before sleeping: %+v", rec)
	}
	if e.AlarmSet() != 0 {
		t.Fatal("the alarm must be cleared after waking")
	}
}

func TestSleepPrevented(t *testing.T) {
	e, calls := sleepFixture(t)
	put(t, e.Root, "proc/300/comm", "kopia\n")
	res := e.Sleep(context.Background(), SleepRequest{Mode: "suspend", Wake: time.Unix(1_800_030_000, 0)}, nil)
	if res.Result != "prevented" || len(res.Blockers) != 1 {
		t.Fatalf("%+v", res)
	}
	for _, c := range *calls {
		if strings.HasPrefix(c, "systemctl") {
			t.Fatalf("nothing may be started: %s", c)
		}
	}
	if e.AlarmSet() != 0 {
		t.Fatal("no alarm when sleep is prevented")
	}
	// force overrides the soft blocker...
	if r := e.Sleep(context.Background(), SleepRequest{Mode: "suspend", Wake: time.Unix(1_800_030_000, 0), Force: true}, nil); r.Result != "slept" {
		t.Fatalf("%+v", r)
	}
	// ...but never a hard one
	os.Remove(filepath.Join(e.Root, "sys/class/rtc/rtc0/wakealarm"))
	if r := e.Sleep(context.Background(), SleepRequest{Mode: "suspend", Wake: time.Unix(1_800_030_000, 0), Force: true}, nil); r.Result != "prevented" {
		t.Fatalf("a hard blocker holds even when forced: %+v", r)
	}
}

func TestSleepDryRunAndDefer(t *testing.T) {
	e, calls := sleepFixture(t)
	put(t, e.Root, "proc/300/comm", "rsync\n")
	r := e.Sleep(context.Background(), SleepRequest{Mode: "suspend", Wake: time.Unix(1_800_030_000, 0), DryRun: true}, nil)
	if r.Result != "dry_run" || len(r.Blockers) != 1 {
		t.Fatalf("%+v", r)
	}
	// deferral: the blocker disappears after two polls
	n := 0
	e2, _ := sleepFixture(t)
	now := time.Unix(1_800_000_000, 0)
	e2.Now = func() time.Time { return now }
	e2.NetKBps = func() float64 {
		n++
		if n < 3 {
			return 5000
		}
		return 1
	}
	r = e2.Sleep(context.Background(), SleepRequest{Mode: "suspend", Wake: time.Unix(1_800_030_000, 0), Defer: time.Hour, Poll: time.Millisecond}, nil)
	if r.Result != "slept" || n < 3 {
		t.Fatalf("%+v after %d checks", r, n)
	}
	for _, c := range *calls {
		if strings.HasPrefix(c, "systemctl") {
			t.Fatal("dry run must not sleep")
		}
	}
}

func TestSleepNeedsWayBack(t *testing.T) {
	e, _ := sleepFixture(t)
	r := e.Sleep(context.Background(), SleepRequest{Mode: "poweroff"}, nil)
	if r.Result != "error" || !strings.Contains(r.Detail, "would not come back") {
		t.Fatalf("%+v", r)
	}
	// with Wake-on-LAN it is allowed
	if r := e.Sleep(context.Background(), SleepRequest{Mode: "poweroff", WOLMagic: true}, nil); r.Result != "slept" {
		t.Fatalf("%+v", r)
	}
}

func TestSleepPostWakeAndFailure(t *testing.T) {
	e, calls := sleepFixture(t)
	e.Cfg.PostWakeUnits = []string{"wg-quick@wg-nas2.service"}
	r := e.Sleep(context.Background(), SleepRequest{Mode: "suspend", Wake: time.Unix(1_800_030_000, 0)}, nil)
	if r.Result != "slept" || !strings.Contains(r.Detail, "wg-quick@wg-nas2.service: ok") {
		t.Fatalf("%+v", r)
	}
	if !strings.Contains(strings.Join(*calls, "|"), "systemctl restart wg-quick@wg-nas2.service") {
		t.Fatal(*calls)
	}
	e.Run = func(_ context.Context, _ string, name string, args ...string) (string, error) {
		if name == "systemctl" && args[0] == "suspend" {
			return "Failed to suspend: not allowed", fmt.Errorf("systemctl: exit 1")
		}
		return "", nil
	}
	r = e.Sleep(context.Background(), SleepRequest{Mode: "suspend", Wake: time.Unix(1_800_030_000, 0)}, nil)
	if r.Result != "error" || e.AlarmSet() != 0 {
		t.Fatalf("a failed suspend must clear the alarm: %+v %d", r, e.AlarmSet())
	}
}
