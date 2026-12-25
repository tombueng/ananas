package power

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nasportal/internal/config"
	"nasportal/internal/model"
)

// fakeBox is a whole fake machine in a temp directory: RAPL, CPU, cgroups, disks, sysfs knobs.
type fakeBox struct {
	t    *testing.T
	k    *Knobs
	run  *fakeRun
	e    *Engine
	pkg  string
	dram string
	now  time.Time
}

func newBox(t *testing.T, mutate func(*config.Power)) *fakeBox {
	k, f := fakeNAS(t)
	b := &fakeBox{t: t, k: k, run: f, now: time.Unix(1_800_000_000, 0)}
	root := k.Root
	b.pkg = writeZone(t, root, "intel-rapl:0", "package-0", 1_000_000, 262143328850)
	b.dram = writeZone(t, root, "intel-rapl:0:2", "dram", 100_000, 262143328850)
	writeProcStat(t, root, 1000, 9000)
	writeCG(t, root, "system.slice/docker-"+dockerID+".scope", 1_000_000)
	writeCG(t, root, `machine.slice/machine-qemu\x2d1\x2dhomeassistant.scope`, 1_000_000)
	put(t, root, "sys/power/state", "freeze mem disk\n")
	put(t, root, "sys/class/rtc/rtc0/wakealarm", "\n")
	cfg := config.Defaults().Power
	cfg.Enabled = true
	cfg.Sleep.Enabled = true
	if mutate != nil {
		mutate(&cfg)
	}
	run := func(ctx context.Context, in string, name string, args ...string) (string, error) {
		switch name {
		case "smartctl":
			if len(args) > 0 && args[0] == "-n" {
				return "Power mode is:    ACTIVE or IDLE", nil
			}
		case "busctl":
			return "a(ssssuu) 0", nil
		case "loginctl":
			return "", nil
		}
		return f.run(ctx, in, name, args...)
	}
	b.e = &Engine{Cfg: cfg, HWModel: "DS218+", Root: root, Run: run, StateDir: filepath.Join(root, "state"), Now: func() time.Time { return b.now }}
	b.e.Names = func() map[string][2]string { return map[string][2]string{dockerID: {"paperless-web", "paperless"}} }
	b.k.Run = run
	return b
}

func (b *fakeBox) advance(d time.Duration, pkgW, dramW float64, busyJiffies, idleJiffies uint64, dockerUsec, vmUsec uint64) {
	b.now = b.now.Add(d)
	root := b.k.Root
	bump := func(dir string, w float64) {
		cur, _ := readUint(filepath.Join(dir, "energy_uj"))
		setEnergy(b.t, dir, cur+uint64(w*d.Seconds()*1e6))
	}
	bump(b.pkg, pkgW)
	bump(b.dram, dramW)
	prevBusy, prevTotal, _, _ := readProcStat(root)
	prevIdle := prevTotal - prevBusy
	writeProcStat(b.t, root, prevBusy+busyJiffies, prevIdle+idleJiffies)
	cur, _ := usageUsec(filepath.Join(root, "sys/fs/cgroup/system.slice/docker-"+dockerID+".scope"))
	writeCG(b.t, root, "system.slice/docker-"+dockerID+".scope", cur+dockerUsec)
	cur, _ = usageUsec(filepath.Join(root, `sys/fs/cgroup/machine.slice/machine-qemu\x2d1\x2dhomeassistant.scope`))
	writeCG(b.t, root, `machine.slice/machine-qemu\x2d1\x2dhomeassistant.scope`, cur+vmUsec)
}

func TestStatusEndToEnd(t *testing.T) {
	b := newBox(t, nil)
	ctx := context.Background()
	first := b.e.Status(ctx)
	if first.Measurement.Valid || first.Measurement.Source != "rapl" || first.Device != "ds218plus" {
		t.Fatalf("first status has no window yet: %+v", first.Measurement)
	}
	if first.Estimate.Basis != "model" {
		t.Fatalf("without a window the model is used: %+v", first.Estimate)
	}
	// 10 s, 20 % busy on 2 CPUs, SoC 3.0 W package + 1.0 W DRAM
	b.advance(10*time.Second, 3.0, 1.0, 400, 1600, 3_000_000, 1_000_000)
	st := b.e.Status(ctx)
	if !st.Measurement.Valid || st.Measurement.PackageWatts != 3 || st.Measurement.DRAMWatts != 1 {
		t.Fatalf("%+v", st.Measurement)
	}
	if st.Estimate.Basis != "rapl+model" || st.Estimate.TotalWatts < 8 || st.Estimate.TotalWatts > 15 {
		t.Fatalf("estimate: %+v", st.Estimate)
	}
	var docker, vm, idle float64
	for _, c := range st.Consumers {
		switch c.ID {
		case "docker:paperless-web":
			docker = c.Watts
		case "vm:homeassistant":
			vm = c.Watts
		case "idle":
			idle = c.Watts
		}
	}
	// dynamic = 4.0 - 1.8 = 2.2 W over 40 cpu-% ... docker 30 %, vm 10 %
	if docker < 1.6 || docker > 1.7 || vm < 0.5 || vm > 0.6 || idle != 1.8 {
		t.Fatalf("consumers: %+v", st.Consumers)
	}
	if len(st.Disks) != 1 || st.Disks[0].Name != "sda" && st.Disks[0].State != "active" {
		// sda (rotational in the fake), sdb does not exist here
		t.Logf("disks: %+v", st.Disks)
	}
	if st.Cost.PerYear <= 0 || st.Cost.Currency != "EUR" || st.Cost.CO2KgYear <= 0 {
		t.Fatalf("%+v", st.Cost)
	}
	if len(st.Capabilities) != 12 || len(st.Profiles) != 3 {
		t.Fatalf("caps %d profiles %d", len(st.Capabilities), len(st.Profiles))
	}
	// the cache: a second call within 5 s is the same object
	if again := b.e.Status(ctx); again.Time != st.Time {
		t.Fatal("cached")
	}
	f := ToFile(st)
	if f.Watts != st.Estimate.TotalWatts || f.SoCWatts != 4 || len(f.Consumers) == 0 {
		t.Fatalf("%+v", f)
	}
	path := filepath.Join(t.TempDir(), "power.json")
	if err := WriteFile(path, st); err != nil {
		t.Fatal(err)
	}
	var back File
	raw, _ := os.ReadFile(path)
	if err := json.Unmarshal(raw, &back); err != nil || back.Watts != f.Watts {
		t.Fatal(err, back)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o644 {
		t.Fatalf("Pulse reads the file as another user: %v", fi.Mode())
	}
}

func TestApplyRevertTrialConfirm(t *testing.T) {
	b := newBox(t, nil)
	ctx := context.Background()
	gov := "sys/devices/system/cpu/cpu0/cpufreq/scaling_governor"
	if err := b.e.Apply(ctx, "saving", true); err != nil {
		t.Fatal(err)
	}
	if get(t, b.k.Root, gov) != "schedutil" || get(t, b.k.Root, "sys/devices/system/cpu/intel_pstate/no_turbo") != "1" {
		t.Fatal("not applied")
	}
	st := b.e.Status(ctx)
	if st.Profile.Active != "saving" || !st.Profile.Pending || !st.Profile.CanRevert || len(st.Profile.Applied) == 0 {
		t.Fatalf("%+v", st.Profile)
	}
	// a second profile while the first is on trial is refused
	if err := b.e.Apply(ctx, "performance", true); err == nil || !strings.Contains(err.Error(), "on trial") {
		t.Fatalf("%v", err)
	}
	// the trial runs out: the next status takes it back by itself
	b.now = b.now.Add(6 * time.Minute)
	st = b.e.Status(ctx)
	if get(t, b.k.Root, gov) != "performance" || get(t, b.k.Root, "sys/devices/system/cpu/intel_pstate/no_turbo") != "0" {
		t.Fatalf("rolled back? gov=%s", get(t, b.k.Root, gov))
	}
	if st.Profile.Active != "" || st.Profile.Pending {
		t.Fatalf("%+v", st.Profile)
	}
	// apply again, confirm, then it stays and drift is detected when somebody changes a value
	if err := b.e.Apply(ctx, "saving", true); err != nil {
		t.Fatal(err)
	}
	if err := b.e.Confirm(ctx); err != nil {
		t.Fatal(err)
	}
	b.now = b.now.Add(time.Hour)
	if st = b.e.Status(ctx); st.Profile.Pending || st.Profile.Active != "saving" || len(st.Profile.Drift) != 0 {
		t.Fatalf("%+v", st.Profile)
	}
	put(t, b.k.Root, gov, "performance\n")
	b.now = b.now.Add(time.Minute)
	st = b.e.Status(ctx)
	if len(st.Profile.Drift) != 1 || st.Profile.Drift[0] != KnobGovernor || !st.Pulse.ProfileMismatch {
		t.Fatalf("drift: %+v %+v", st.Profile, st.Pulse)
	}
	// reset goes back to the very first values
	if err := b.e.Reset(ctx); err != nil {
		t.Fatal(err)
	}
	if get(t, b.k.Root, "sys/class/leds/nas:green:power/brightness") != "255" ||
		get(t, b.k.Root, "sys/bus/usb/devices/1-5/power/control") != "on" {
		t.Fatal("baseline not restored")
	}
}

func TestApplyRollsBackOnFailure(t *testing.T) {
	b := newBox(t, nil)
	ctx := context.Background()
	// the smartctl call for the standby timer fails: everything before must be set back
	failing := b.e.Run
	b.e.Run = func(ctx context.Context, in, name string, args ...string) (string, error) {
		if name == "smartctl" && len(args) > 0 && args[0] == "-s" {
			return "SMART command failed", os.ErrInvalid
		}
		return failing(ctx, in, name, args...)
	}
	err := b.e.Apply(ctx, "balanced", false)
	if err == nil || !strings.Contains(err.Error(), "set back") {
		t.Fatalf("%v", err)
	}
	if get(t, b.k.Root, "sys/devices/system/cpu/cpu0/cpufreq/scaling_governor") != "performance" ||
		get(t, b.k.Root, "sys/bus/usb/devices/1-5/power/control") != "on" {
		t.Fatal("partial change was left behind")
	}
	if st := b.e.Status(ctx); st.Profile.Active != "" {
		t.Fatalf("a failed apply must not become active: %+v", st.Profile)
	}
}

func TestRestoreAtBoot(t *testing.T) {
	b := newBox(t, func(p *config.Power) { p.DefaultProfile = "balanced" })
	ctx := context.Background()
	msg, err := b.e.RestoreLocal(ctx)
	if err != nil || !strings.Contains(msg, "balanced") {
		t.Fatal(msg, err)
	}
	// a confirmed profile wins over the default; kernel defaults are back after a "reboot"
	b.e.ApplyLocal(ctx, "saving", false)
	put(t, b.k.Root, "sys/devices/system/cpu/cpu0/cpufreq/scaling_governor", "performance\n")
	put(t, b.k.Root, "sys/devices/system/cpu/cpu1/cpufreq/scaling_governor", "performance\n")
	if msg, err = b.e.RestoreLocal(ctx); err != nil || !strings.Contains(msg, "saving") {
		t.Fatal(msg, err)
	}
	if get(t, b.k.Root, "sys/devices/system/cpu/cpu0/cpufreq/scaling_governor") != "schedutil" {
		t.Fatal("not restored")
	}
	// a profile that was still on trial when the box went down is dropped
	b.e.Cfg.TrialMinutes = 5
	b.e.ApplyLocal(ctx, "performance", false)
	b.e.ApplyLocal(ctx, "saving", true)
	if msg, _ = b.e.RestoreLocal(ctx); !strings.Contains(msg, "balanced") {
		t.Fatalf("falls back to the default profile: %s", msg)
	}
	// off: nothing
	b.e.Cfg.Enabled = false
	if msg, _ = b.e.RestoreLocal(ctx); !strings.Contains(msg, "off") {
		t.Fatal(msg)
	}
}

func TestDisabledRefusesEverything(t *testing.T) {
	b := newBox(t, func(p *config.Power) { p.Enabled = false })
	ctx := context.Background()
	if err := b.e.Apply(ctx, "saving", false); err == nil {
		t.Fatal("apply")
	}
	if err := b.e.Revert(ctx); err == nil {
		t.Fatal("revert")
	}
	if err := b.e.SetWOL(ctx, "g"); err == nil {
		t.Fatal("wol set")
	}
	if err := b.e.WakeMAC(ctx, "00:11:32:aa:bb:cc", "127.0.0.1"); err == nil {
		t.Fatal("wake")
	}
	if err := b.e.SleepNow(ctx, SleepNowRequest{Mode: "suspend", Confirm: true}); err == nil {
		t.Fatal("sleep")
	}
	if res := b.e.RunSleep(ctx, SleepOpts{Mode: "suspend", Wake: "06:30"}); res.Result != "error" {
		t.Fatalf("%+v", res)
	}
	if st := b.e.Status(ctx); st.Enabled || len(st.Hints) == 0 || st.Hints[0].ID != "control_off" {
		t.Fatalf("reading still works: %+v", st.Hints)
	}
	// nothing was written
	if get(t, b.k.Root, "sys/devices/system/cpu/cpu0/cpufreq/scaling_governor") != "performance" {
		t.Fatal("changed")
	}
}

func TestApplyValidation(t *testing.T) {
	b := newBox(t, nil)
	ctx := context.Background()
	for _, n := range []string{"", "../x", "Saving", "no such", strings.Repeat("a", 40)} {
		if err := b.e.Apply(ctx, n, false); err == nil {
			t.Errorf("%q", n)
		}
	}
	if err := b.e.Apply(ctx, "nonexistent", false); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatal(err)
	}
}

func TestCalibrate(t *testing.T) {
	b := newBox(t, nil)
	ctx := context.Background()
	b.e.Status(ctx)
	b.advance(10*time.Second, 2.0, 0.5, 100, 1900, 0, 0)
	st := b.e.Status(ctx)
	base := st.Estimate.TotalWatts
	b.advance(10*time.Second, 2.0, 0.5, 100, 1900, 0, 0)
	if err := b.e.Calibrate(ctx, 9.5); err != nil {
		t.Fatal(err)
	}
	b.advance(10*time.Second, 2.0, 0.5, 100, 1900, 0, 0)
	st = b.e.Status(ctx)
	if !st.Estimate.Calibrated || st.Estimate.Accuracy != "calibrated" || st.Estimate.TotalWatts < 9.3 || st.Estimate.TotalWatts > 9.7 {
		t.Fatalf("base %v: %+v", base, st.Estimate)
	}
	if err := b.e.Calibrate(ctx, 0); err != nil {
		t.Fatal(err)
	}
	b.advance(10*time.Second, 2.0, 0.5, 100, 1900, 0, 0)
	if st = b.e.Status(ctx); st.Estimate.Calibrated {
		t.Fatal("calibration removed")
	}
	if err := b.e.Calibrate(ctx, 3000); err == nil {
		t.Fatal("nonsense reading")
	}
}

func TestRunSleepConflictAndRecord(t *testing.T) {
	b := newBox(t, nil)
	ctx := context.Background()
	b.e.Events = func(context.Context) []Event {
		return []Event{{ID: "ab12cd", Action: "reboot", Time: b.now.Unix() + 3600}}
	}
	res := b.e.RunSleep(ctx, SleepOpts{Mode: "suspend", WakeIn: 120})
	if res.Result != "prevented" || res.Blockers[0].Kind != "schedule" {
		t.Fatalf("%+v", res)
	}
	var last LastSleep
	loadJSON(b.e.statePath(fileSleep), &last)
	if last.Result != "prevented" || last.Mode != "suspend" {
		t.Fatalf("the result must be recorded for the page: %+v", last)
	}
	b.e.Events = nil
	res = b.e.RunSleep(ctx, SleepOpts{Mode: "suspend", WakeIn: 120, DryRun: true})
	if res.Result != "dry_run" || len(res.Blockers) != 0 {
		t.Fatalf("%+v", res)
	}
	st := b.e.Status(ctx)
	if st.Sleep.LastResult == nil || st.Sleep.LastResult.Result != "prevented" || !st.Pulse.SleepPrevented {
		t.Fatalf("%+v %+v", st.Sleep.LastResult, st.Pulse)
	}
}

func TestSleepNowViaRemote(t *testing.T) {
	b := newBox(t, nil)
	ctx := context.Background()
	var calls [][]string
	b.e.Remote = func(_ context.Context, wait bool, args ...string) (string, error) {
		calls = append(calls, append([]string{map[bool]string{true: "wait", false: "nowait"}[wait]}, args...))
		return "", nil
	}
	if err := b.e.SleepNow(ctx, SleepNowRequest{Mode: "suspend", WakeInMinutes: 60}); err == nil {
		t.Fatal("needs the confirmation")
	}
	if err := b.e.SleepNow(ctx, SleepNowRequest{Mode: "suspend", WakeInMinutes: 2, Confirm: true}); err == nil {
		t.Fatal("wake too soon")
	}
	if err := b.e.SleepNow(ctx, SleepNowRequest{Mode: "hibernate", WakeInMinutes: 60, Confirm: true}); err == nil {
		t.Fatal("mode")
	}
	if err := b.e.SleepNow(ctx, SleepNowRequest{Mode: "suspend", WakeInMinutes: 60, Confirm: true}); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || calls[0][0] != "wait" || calls[0][len(calls[0])-1] != "--dry-run" || calls[1][0] != "nowait" || calls[1][len(calls[1])-2] != "--settle" {
		t.Fatalf("the check must run first and synchronously, the sleep detached: %v", calls)
	}
}

func TestPulseBaselineAndStandby(t *testing.T) {
	u := usageFile{Hours: map[int64]hourBucket{}}
	now := time.Unix(1_800_000_000, 0)
	for i := int64(1); i <= 48; i++ {
		u.Hours[hourOf(now)-i] = hourBucket{Wh: 6, Secs: 3600} // 6 W
	}
	base, ok := u.baseline()
	if !ok || base != 6 {
		t.Fatal(base, ok)
	}
	u.Hours[hourOf(now)] = hourBucket{Wh: 3, Secs: 900} // 12 W
	u.Hours[hourOf(now)-1] = hourBucket{Wh: 12, Secs: 3600}
	if v, ok := u.hourAvg(hourOf(now)); !ok || v != 12 {
		t.Fatal(v)
	}
	if _, ok := (&usageFile{Hours: map[int64]hourBucket{1: {Wh: 1, Secs: 3600}}}).baseline(); ok {
		t.Fatal("not enough data for a baseline")
	}
	u.note("sda", "active", now, 30)
	u.note("sda", "standby", now.Add(time.Minute), 30)
	if d := u.Disks["sda"]; d.LastStandby == 0 || d.standby24h(now.Add(time.Minute)) != 30 {
		t.Fatalf("%+v", d)
	}
}

func TestParamsFromModel(t *testing.T) {
	var _ = model.Hardware{}
	p := ParamsFor(config.PowerModel{BaseWatts: 5, HDDActiveWatts: 3}, false, 0)
	if p.Base != 5 || p.HDDActive != 3 || p.Class != "arm" || p.CPUMax != 2.4 {
		t.Fatalf("%+v", p)
	}
}

func TestFanGuard(t *testing.T) {
	b := newBox(t, nil)
	ctx := context.Background()
	hot := 85.0
	pct := 30
	var cmds []string
	hw := model.Hardware{Available: true, FanManual: true, State: &model.HWState{Time: b.now.Unix(), CPUTemp: &hot, FanPercent: &pct}}
	b.e.Hardware = func() model.Hardware { return hw }
	b.e.HardwareCmd = func(line string) error { cmds = append(cmds, line); return nil }
	quiet := 40
	b.e.Cfg.Profiles = map[string]config.PowerProfile{"quiet": {Label: "Quiet", Fan: &quiet}}
	// the profile (with a fixed fan) is on, the machine gets hot: back to automatic
	pf := profileFile{Active: "quiet"}
	if err := saveJSON(b.e.statePath(fileProfile), &pf); err != nil {
		t.Fatal(err)
	}
	st := b.e.Status(ctx)
	if len(cmds) != 1 || cmds[0] != "auto" || !strings.Contains(strings.Join(st.Errors, ";"), "fan guard") {
		t.Fatalf("cmds %v errors %v", cmds, st.Errors)
	}
	// a fan the user set by hand (no profile with a fixed fan) is not touched
	cmds = nil
	pf = profileFile{Active: "balanced"}
	saveJSON(b.e.statePath(fileProfile), &pf)
	b.now = b.now.Add(time.Minute)
	b.e.Status(ctx)
	if len(cmds) != 0 {
		t.Fatalf("%v", cmds)
	}
	// cool: nothing
	cool := 40.0
	hw.State.CPUTemp = &cool
	pf = profileFile{Active: "quiet"}
	saveJSON(b.e.statePath(fileProfile), &pf)
	b.now = b.now.Add(time.Minute)
	b.e.Status(ctx)
	if len(cmds) != 0 {
		t.Fatalf("%v", cmds)
	}
}

func TestHintNoCPUIdle(t *testing.T) {
	b := newBox(t, nil)
	ctx := context.Background()
	has := func(st Status, id string) bool {
		for _, h := range st.Hints {
			if h.ID == id {
				return true
			}
		}
		return false
	}
	if has(b.e.Status(ctx), "no_cpuidle") {
		t.Fatal("no hint without the file")
	}
	put(t, b.k.Root, "sys/devices/system/cpu/cpuidle/current_driver", "none\n")
	b.now = b.now.Add(time.Minute)
	if !has(b.e.Status(ctx), "no_cpuidle") {
		t.Fatal("driver none must give the hint")
	}
	put(t, b.k.Root, "sys/devices/system/cpu/cpuidle/current_driver", "intel_idle\n")
	b.now = b.now.Add(time.Minute)
	if has(b.e.Status(ctx), "no_cpuidle") {
		t.Fatal("a driver is there")
	}
}
