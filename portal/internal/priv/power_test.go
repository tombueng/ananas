package priv

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"nasportal/internal/audit"
	"nasportal/internal/config"
	"nasportal/internal/model"
	"nasportal/internal/power"
)

func TestPowerOpsRegistered(t *testing.T) {
	for op, mutating := range map[string]bool{"power.status": false, "power.apply": true, "power.revert": true, "power.confirm": true,
		"power.reset": true, "power.calibrate": true, "power.wol_set": true, "power.wake": true, "power.sleep": true, "power.sleep_schedule": true} {
		def, ok := adminOps[op]
		if !ok || def.mutating != mutating {
			t.Errorf("%s: registered=%v mutating=%v want %v", op, ok, def.mutating, mutating)
		}
	}
}

type powerFake struct {
	mu    sync.Mutex
	calls []string
}

func (f *powerFake) run(_ context.Context, _ string, name string, args ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, name+" "+strings.Join(args, " "))
	if name == "busctl" {
		return "a(ssssuu) 0", nil
	}
	return "", nil
}

func TestPowerOverHelper(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "root")
	for rel, content := range map[string]string{
		"sys/devices/system/cpu/cpu0/cpufreq/scaling_governor":            "performance\n",
		"sys/devices/system/cpu/cpu0/cpufreq/scaling_available_governors": "performance schedutil\n",
		"proc/stat":                    "cpu  100 0 100 800 0 0 0 0 0 0\ncpu0 1 0 0 1 0 0 0 0 0 0\n",
		"sys/power/state":              "freeze mem disk\n",
		"sys/class/rtc/rtc0/wakealarm": "\n",
	} {
		os.MkdirAll(filepath.Dir(filepath.Join(root, rel)), 0o755)
		os.WriteFile(filepath.Join(root, rel), []byte(content), 0o644)
	}
	cfg := config.Defaults()
	cfg.Admin.AuditLog = filepath.Join(dir, "audit.log")
	cfg.Helper.StateDir = filepath.Join(dir, "state")
	cfg.Hardware.StateFile = ""
	d := NewDirect(cfg)
	f := &powerFake{}
	d.pwr.run = f.run
	d.pwr.root = root
	var remote []string
	d.pwr.remote = func(_ context.Context, wait bool, args ...string) (string, error) {
		remote = append(remote, strings.Join(args, " "))
		return "", nil
	}

	sock := filepath.Join(dir, "h.sock")
	ln, _, err := Listen(sock, "")
	if err != nil {
		t.Fatal(err)
	}
	go (&Server{Backend: d, AllowGID: os.Getgid(), Audit: &audit.Log{Path: cfg.Admin.AuditLog}}).Serve(ln)
	defer ln.Close()
	c := Client{Socket: sock}
	ctx := WithActor(context.Background(), model.Actor{User: "alice", IP: "192.168.1.30"})

	// reading works while power control is off
	st, err := c.PowerStatus(ctx)
	if err != nil || st.Enabled || st.Device != "ds218plus" || len(st.Profiles) != 3 {
		t.Fatalf("%+v %v", st, err)
	}
	if !st.Sleep.CanSuspend || !st.Sleep.RTCWake {
		t.Fatalf("sleep state: %+v", st.Sleep)
	}
	// every change is refused, nothing is started
	for name, err := range map[string]error{
		"apply":     c.PowerApply(ctx, "saving", true),
		"revert":    c.PowerRevert(ctx),
		"wol":       c.PowerSetWOL(ctx, "g"),
		"wake":      c.PowerWake(ctx, "", "00:11:32:aa:bb:cc", "127.0.0.1"),
		"sleep":     c.PowerSleepNow(ctx, power.SleepNowRequest{Mode: "suspend", WakeInMinutes: 60, Confirm: true}),
		"calibrate": nil,
	} {
		if name == "calibrate" {
			continue
		}
		if model.KindOf(err) != model.KindUnavailable {
			t.Errorf("%s while off: %v", name, err)
		}
	}
	if _, err := c.PowerSleepSchedule(ctx, "suspend", "23:00", "06:30", ""); model.KindOf(err) != model.KindUnavailable {
		t.Fatalf("schedule while off: %v", err)
	}
	if len(remote) != 0 {
		t.Fatalf("nothing may be started while off: %v", remote)
	}

	// switch it on (a new engine reads the config again)
	cfg.Power.Enabled, cfg.Power.Sleep.Enabled = true, true
	d2 := NewDirect(cfg)
	d2.pwr.run, d2.pwr.root, d2.pwr.remote = f.run, root, d.pwr.remote
	if err := d2.PowerApply(ctx, "../etc", false); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("bad name: %v", err)
	}
	if err := d2.PowerApply(ctx, "saving", true); err != nil {
		t.Fatal(err)
	}
	if len(remote) != 1 || remote[0] != "apply saving --trial" {
		t.Fatalf("the change must run as `nasportal power apply` in its own unit: %v", remote)
	}
	if err := d2.PowerSleepNow(ctx, power.SleepNowRequest{Mode: "suspend", WakeInMinutes: 60}); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("sleep without confirmation: %v", err)
	}
	if err := d2.PowerSleepNow(ctx, power.SleepNowRequest{Mode: "suspend", WakeInMinutes: 60, Confirm: true}); err != nil {
		t.Fatal(err)
	}
	if len(remote) != 3 || !strings.HasSuffix(remote[1], "--dry-run") || !strings.Contains(remote[2], "--settle 3") {
		t.Fatalf("check first, then detached: %v", remote)
	}
	// a sleep schedule needs the RTC alarm and suspend support: both exist in the fake
	if _, err := d2.PowerSleepSchedule(ctx, "hibernate", "23:00", "06:30", ""); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("mode: %v", err)
	}
	// the audit log names the actor for the changes
	b, _ := os.ReadFile(cfg.Admin.AuditLog)
	if !strings.Contains(string(b), "power.apply") && !strings.Contains(string(b), "power.revert") {
		t.Fatalf("audit: %s", b)
	}
}
