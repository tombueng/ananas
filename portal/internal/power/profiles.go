package power

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"nasportal/internal/config"
	"nasportal/internal/model"
)

// BuiltinProfiles are the three profiles that exist without any
// configuration. A profile of the same name in [power.profiles] replaces one.
// None of them touches Wake-on-LAN or the fan: both stay as they are.
func BuiltinProfiles() map[string]config.PowerProfile {
	t, f := true, false
	sb0, sb30, sb10 := 0, 30, 10
	return map[string]config.PowerProfile{
		"performance": {Label: "Performance", Governor: "performance", MaxFreqPercent: 100, NoTurbo: &f, StandbyMinutes: &sb0,
			SataLPM: "max_performance", EEE: &f},
		"balanced": {Label: "Balanced", Governor: "schedutil", MaxFreqPercent: 100, NoTurbo: &f, StandbyMinutes: &sb30,
			SataLPM: "med_power_with_dipm", USBAutosuspend: &t, EEE: &t},
		"saving": {Label: "Saving", Governor: "schedutil", MaxFreqPercent: 60, NoTurbo: &t, StandbyMinutes: &sb10,
			SataLPM: "med_power_with_dipm", USBAutosuspend: &t, PCIRuntimePM: &t, EEE: &t, LEDsOff: &t},
	}
}

func isBuiltin(name string) bool { _, ok := BuiltinProfiles()[name]; return ok }

// Profiles merges the built-in profiles and the configured ones.
func (e *Engine) Profiles() map[string]config.PowerProfile {
	m := BuiltinProfiles()
	for n, p := range e.Cfg.Profiles {
		m[n] = p
	}
	return m
}

// ProfileNames lists the names: built-in order first, then the others.
func ProfileNames(m map[string]config.PowerProfile) []string {
	order := []string{"performance", "balanced", "saving"}
	var out []string
	for _, n := range order {
		if _, ok := m[n]; ok {
			out = append(out, n)
		}
	}
	var rest []string
	for n := range m {
		if !isBuiltin(n) {
			rest = append(rest, n)
		}
	}
	sort.Strings(rest)
	return append(out, rest...)
}

func changeKey(c Change) string { return c.Knob + "|" + c.Target }

func (e *Engine) loadProfile() profileFile {
	var pf profileFile
	loadJSON(e.statePath(fileProfile), &pf)
	return pf
}

func (e *Engine) profileState(ctx context.Context) ProfileState {
	pf := e.loadProfile()
	ps := ProfileState{Active: pf.Active, AppliedAt: pf.AppliedAt, PendingUntil: pf.PendingUntil, Pending: pf.PendingUntil > 0, CanRevert: len(pf.Applied) > 0}
	for _, c := range pf.Applied {
		ps.Applied = append(ps.Applied, AppliedItem{Knob: c.Knob, Target: shortTarget(c), Old: c.Old, New: c.New})
	}
	if pf.Active != "" && pf.PendingUntil == 0 {
		if p, ok := e.Profiles()[pf.Active]; ok {
			changes, _ := e.knobs().Plan(ctx, p)
			seen := map[string]bool{}
			for _, c := range changes {
				if c.Knob == KnobStandby || seen[c.Knob] {
					continue // the disk timer cannot be read back
				}
				seen[c.Knob] = true
				ps.Drift = append(ps.Drift, c.Knob)
			}
		}
	}
	return ps
}

// shortTarget makes a path readable: the CPU, device or interface name only.
func shortTarget(c Change) string {
	t := c.Target
	if strings.Contains(t, "/") {
		parts := strings.Split(strings.TrimSuffix(t, "/"), "/")
		for i := len(parts) - 1; i >= 0; i-- {
			p := parts[i]
			if strings.HasPrefix(p, "cpu") && len(p) > 3 && p[3] >= '0' && p[3] <= '9' {
				return p
			}
			if strings.HasPrefix(p, "host") || strings.Contains(p, ":") {
				return p
			}
		}
		return parts[len(parts)-1]
	}
	return t
}

// tick takes a profile back whose trial time ran out without confirmation.
// Called with e.mu held.
func (e *Engine) tick(ctx context.Context, now time.Time, st *Status) {
	if st.Profile.PendingUntil == 0 || now.Unix() < st.Profile.PendingUntil || !e.Cfg.Enabled {
		return
	}
	if err := e.doRevert(ctx, true); err != nil {
		st.Errors = append(st.Errors, "roll-back: "+err.Error())
		return
	}
	e.capsAt = time.Time{}
	st.Profile = e.profileState(ctx)
}

// ---------------------------------------------------------------- operations

// Apply switches to a profile. With trial it is taken back after
// [power] trial_minutes unless Confirm is called.
func (e *Engine) Apply(ctx context.Context, name string, trial bool) error {
	if err := e.checkEnabled(); err != nil {
		return err
	}
	if !profileNameRe.MatchString(name) {
		return model.Errorf(model.KindInvalid, "invalid profile name")
	}
	if _, ok := e.Profiles()[name]; !ok {
		return model.Errorf(model.KindNotFound, "profile %q does not exist", name)
	}
	defer e.Invalidate()
	if e.Remote != nil {
		args := []string{"apply", name}
		if trial {
			args = append(args, "--trial")
		}
		_, err := e.Remote(ctx, true, args...)
		return remoteErr(err)
	}
	return e.ApplyLocal(ctx, name, trial)
}

// remoteErr turns the text of a failed command into an error the API shows.
func remoteErr(err error) error {
	if err == nil {
		return nil
	}
	return model.Errorf(model.KindConflict, "%s", strings.TrimSpace(err.Error()))
}

// ApplyLocal does the work in this process (root, outside the helper's sandbox).
func (e *Engine) ApplyLocal(ctx context.Context, name string, trial bool) error {
	if err := e.checkEnabled(); err != nil {
		return err
	}
	p, ok := e.Profiles()[name]
	if !ok {
		return model.Errorf(model.KindNotFound, "profile %q does not exist", name)
	}
	pf := e.loadProfile()
	if pf.PendingUntil > 0 && pf.PendingUntil > e.now().Unix() {
		return model.Errorf(model.KindConflict, "profile %q is still on trial: confirm or take it back first", pf.Active)
	}
	k := e.knobs()
	changes, items := k.Plan(ctx, p)
	var done []Change
	for _, c := range changes {
		if err := k.Write(ctx, c); err != nil {
			for i := len(done) - 1; i >= 0; i-- {
				_ = k.Write(ctx, undo(done[i]))
			}
			return model.Errorf(model.KindConflict, "%s %s: %v (everything already changed was set back)", c.Knob, shortTarget(c), err)
		}
		done = append(done, c)
	}
	if pf.Baseline == nil {
		pf.Baseline = map[string]Change{}
	}
	for _, c := range done {
		if _, ok := pf.Baseline[changeKey(c)]; !ok {
			pf.Baseline[changeKey(c)] = c
		}
	}
	pf.Prev, pf.Active, pf.AppliedAt, pf.Applied, pf.PendingUntil = pf.Active, name, e.now().Unix(), done, 0
	if trial && e.Cfg.TrialMinutes > 0 && len(done) > 0 {
		pf.PendingUntil = e.now().Add(time.Duration(e.Cfg.TrialMinutes) * time.Minute).Unix()
	}
	_ = items
	return saveJSON(e.statePath(fileProfile), &pf)
}

// undo is the change that restores the old value. A disk timer whose old
// value could not be read goes to "off".
func undo(c Change) Change {
	old := c.Old
	if old == "unknown" {
		old = "0"
	}
	return Change{Knob: c.Knob, Target: c.Target, Old: c.New, New: old}
}

// Revert takes the last applied profile back.
func (e *Engine) Revert(ctx context.Context) error {
	if err := e.checkEnabled(); err != nil {
		return err
	}
	defer e.Invalidate()
	return e.doRevert(ctx, false)
}

func (e *Engine) doRevert(ctx context.Context, auto bool) error {
	if e.Remote != nil {
		args := []string{"revert"}
		if auto {
			args = append(args, "--auto")
		}
		_, err := e.Remote(ctx, true, args...)
		return remoteErr(err)
	}
	return e.RevertLocal(ctx)
}

// RevertLocal restores the values before the last apply.
func (e *Engine) RevertLocal(ctx context.Context) error {
	pf := e.loadProfile()
	if len(pf.Applied) == 0 {
		pf.PendingUntil = 0
		return saveJSON(e.statePath(fileProfile), &pf)
	}
	k := e.knobs()
	var failed []string
	for i := len(pf.Applied) - 1; i >= 0; i-- {
		c := pf.Applied[i]
		if c.Old == "" {
			continue // the value before is not known, nothing to restore
		}
		if err := k.Write(ctx, undo(c)); err != nil {
			failed = append(failed, fmt.Sprintf("%s %s: %v", c.Knob, shortTarget(c), err))
		}
	}
	pf.Active, pf.Prev, pf.Applied, pf.PendingUntil, pf.AppliedAt = pf.Prev, "", nil, 0, e.now().Unix()
	if err := saveJSON(e.statePath(fileProfile), &pf); err != nil {
		return err
	}
	if len(failed) > 0 {
		return model.Errorf(model.KindConflict, "not everything could be restored: %s", strings.Join(failed, "; "))
	}
	return nil
}

// Confirm keeps a profile that is on trial.
func (e *Engine) Confirm(ctx context.Context) error {
	if err := e.checkEnabled(); err != nil {
		return err
	}
	defer e.Invalidate()
	if e.Remote != nil {
		_, err := e.Remote(ctx, true, "confirm")
		return remoteErr(err)
	}
	return e.ConfirmLocal()
}

// ConfirmLocal clears the trial timer.
func (e *Engine) ConfirmLocal() error {
	pf := e.loadProfile()
	pf.PendingUntil = 0
	return saveJSON(e.statePath(fileProfile), &pf)
}

// Reset sets every setting back to the value it had before this feature
// first changed it.
func (e *Engine) Reset(ctx context.Context) error {
	if err := e.checkEnabled(); err != nil {
		return err
	}
	defer e.Invalidate()
	if e.Remote != nil {
		_, err := e.Remote(ctx, true, "reset")
		return remoteErr(err)
	}
	return e.ResetLocal(ctx)
}

// ResetLocal restores the baseline.
func (e *Engine) ResetLocal(ctx context.Context) error {
	pf := e.loadProfile()
	k := e.knobs()
	var failed []string
	keys := make([]string, 0, len(pf.Baseline))
	for key := range pf.Baseline {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		c := pf.Baseline[key]
		if c.Old == "" {
			continue
		}
		if err := k.Write(ctx, undo(c)); err != nil {
			failed = append(failed, fmt.Sprintf("%s %s: %v", c.Knob, shortTarget(c), err))
		}
	}
	pf = profileFile{}
	if err := saveJSON(e.statePath(fileProfile), &pf); err != nil {
		return err
	}
	if len(failed) > 0 {
		return model.Errorf(model.KindConflict, "not everything could be restored: %s", strings.Join(failed, "; "))
	}
	return nil
}

// RestoreLocal runs at boot: the sysfs values are back to the kernel defaults,
// so the confirmed profile (or [power] default_profile) is applied again. A
// profile that was only on trial when the machine went down is dropped.
func (e *Engine) RestoreLocal(ctx context.Context) (string, error) {
	if !e.Cfg.Enabled {
		return "power control is off, nothing to restore", nil
	}
	pf := e.loadProfile()
	name := pf.Active
	if pf.PendingUntil > 0 {
		pf = profileFile{Baseline: pf.Baseline}
		_ = saveJSON(e.statePath(fileProfile), &pf)
		name = ""
	}
	if name == "" {
		name = e.Cfg.DefaultProfile
	}
	if name == "" {
		return "no profile to restore", nil
	}
	if _, ok := e.Profiles()[name]; !ok {
		return "", fmt.Errorf("profile %q does not exist any more", name)
	}
	if err := e.ApplyLocal(ctx, name, false); err != nil {
		return "", err
	}
	return "restored profile " + name, nil
}

// SetWOL switches Wake-on-LAN of this device (ethtool -s <port> wol g|d).
func (e *Engine) SetWOL(ctx context.Context, mode string) error {
	if err := e.checkEnabled(); err != nil {
		return err
	}
	if mode != "g" && mode != "d" {
		return model.Errorf(model.KindInvalid, "mode must be g (magic packet) or d (off)")
	}
	defer e.Invalidate()
	if e.Remote != nil {
		_, err := e.Remote(ctx, true, "wol", "--set", mode)
		return remoteErr(err)
	}
	return e.SetWOLLocal(ctx, mode)
}

// SetWOLLocal does it in this process.
func (e *Engine) SetWOLLocal(ctx context.Context, mode string) error {
	k := e.knobs()
	port := k.Port()
	if port == "" {
		return model.Errorf(model.KindUnavailable, "no physical network port found")
	}
	return k.Write(ctx, Change{Knob: KnobWOL, Target: port, New: mode})
}

// Calibrate stores the offset that makes the estimate equal a plug meter
// reading taken now. 0 removes the calibration.
func (e *Engine) Calibrate(ctx context.Context, meterWatts float64) error {
	defer e.Invalidate()
	if meterWatts == 0 {
		if err := os.Remove(e.statePath(fileCalib)); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	st := e.Status(ctx)
	if !st.Measurement.Valid && st.Measurement.Source == "rapl" {
		return model.Errorf(model.KindUnavailable, "the first measurement window is not complete yet, try again in a few seconds")
	}
	off, err := Calibration(meterWatts, st.Estimate.TotalWatts-st.Estimate.OffsetWatts)
	if err != nil {
		return err
	}
	return saveJSON(e.statePath(fileCalib), calibFile{Offset: off, At: e.now().Unix(), Meter: meterWatts})
}

// WakePeer sends a magic packet to a configured peer.
func (e *Engine) WakePeer(ctx context.Context, name string) error {
	if err := e.checkEnabled(); err != nil {
		return err
	}
	for _, p := range e.Cfg.Peers {
		if p.Name == name {
			mac, err := ParseMAC(p.MAC)
			if err != nil {
				return model.Errorf(model.KindInvalid, "%v", err)
			}
			return e.send(ctx, mac, p.Broadcast)
		}
	}
	return model.Errorf(model.KindNotFound, "no peer %q in [[power.peers]]", name)
}

// WakeMAC sends a magic packet to any MAC address.
func (e *Engine) WakeMAC(ctx context.Context, mac, broadcast string) error {
	if err := e.checkEnabled(); err != nil {
		return err
	}
	m, err := ParseMAC(mac)
	if err != nil {
		return model.Errorf(model.KindInvalid, "%v", err)
	}
	return e.send(ctx, m, broadcast)
}

func (e *Engine) send(ctx context.Context, mac []byte, broadcast string) error {
	if err := SendWOL(ctx, mac, broadcast); err != nil {
		return model.Errorf(model.KindUnavailable, "sending the packet failed: %v", err)
	}
	return nil
}

// ---------------------------------------------------------------- sleeping

// SleepNowRequest is a manual sleep from the portal.
type SleepNowRequest struct {
	Mode          string `json:"mode"`
	WakeInMinutes int    `json:"wake_in_minutes,omitempty"`
	Wake          string `json:"wake,omitempty"` // "06:30"
	Force         bool   `json:"force,omitempty"`
	Confirm       bool   `json:"confirm"`
}

// SleepNow starts a sleep and returns at once (the command runs in its own
// unit; a suspend would otherwise freeze the answer). Only with confirmation.
func (e *Engine) SleepNow(ctx context.Context, rq SleepNowRequest) error {
	if err := e.checkEnabled(); err != nil {
		return err
	}
	if !e.Cfg.Sleep.Enabled {
		return model.Errorf(model.KindUnavailable, "sleeping is off ([power.sleep] enabled = false)")
	}
	if !rq.Confirm {
		return model.Errorf(model.KindInvalid, "sleeping needs an explicit confirmation")
	}
	args, err := sleepArgs(rq)
	if err != nil {
		return err
	}
	if e.Remote == nil {
		return model.Errorf(model.KindUnavailable, "sleeping can only be started through the helper or the command line")
	}
	// check first, so that a refusal is answered here and not lost in a unit
	dry := append(append([]string{}, args...), "--dry-run")
	if out, err := e.Remote(ctx, true, dry...); err != nil {
		_ = out
		return remoteErr(err)
	}
	_, err = e.Remote(ctx, false, append(args, "--settle", "3")...)
	e.Invalidate()
	return remoteErr(err)
}

func sleepArgs(rq SleepNowRequest) ([]string, error) {
	if rq.Mode != "suspend" && rq.Mode != "poweroff" {
		return nil, model.Errorf(model.KindInvalid, "mode must be suspend or poweroff")
	}
	args := []string{"sleep", "--mode", rq.Mode}
	switch {
	case rq.Wake != "":
		if _, err := time.Parse("15:04", rq.Wake); err != nil {
			return nil, model.Errorf(model.KindInvalid, "wake must look like 06:30")
		}
		args = append(args, "--wake", rq.Wake)
	case rq.WakeInMinutes >= 5 && rq.WakeInMinutes <= 7*24*60:
		args = append(args, "--wake-in", strconv.Itoa(rq.WakeInMinutes))
	case rq.WakeInMinutes == 0:
		// no wake-up time: only allowed when Wake-on-LAN is the way back (checked when running)
	default:
		return nil, model.Errorf(model.KindInvalid, "wake_in_minutes must be between 5 and 10080")
	}
	if rq.Force {
		args = append(args, "--force")
	}
	return args, nil
}

// SleepOpts is what the command line passes to RunSleep.
type SleepOpts struct {
	Mode      string
	Wake      string // "06:30"
	WakeIn    int    // minutes
	Force     bool
	DryRun    bool
	Scheduled bool
	Settle    time.Duration
}

// RunSleep is the whole procedure: choose the wake-up time, check, sleep.
// It writes power-sleep.json so that the page can show what happened.
func (e *Engine) RunSleep(ctx context.Context, o SleepOpts) SleepResult {
	if !e.Cfg.Enabled || !e.Cfg.Sleep.Enabled {
		return SleepResult{Result: "error", Detail: "sleeping is off ([power] enabled and [power.sleep] enabled must both be true)"}
	}
	env := e.sleepEnv()
	e.currentNet() // first reading; the second comes from the check itself, two seconds later
	if e.NetPrime > 0 {
		time.Sleep(e.NetPrime)
	}
	now := e.now()
	var wake time.Time
	var err error
	switch {
	case o.Wake != "":
		wake, err = NextWake(now, o.Wake, 10*time.Minute)
		if err != nil {
			return SleepResult{Result: "error", Detail: err.Error()}
		}
	case o.WakeIn > 0:
		wake = now.Add(time.Duration(o.WakeIn) * time.Minute)
	}
	mode := o.Mode
	if mode == "" {
		mode = e.Cfg.Sleep.Mode
	}
	var extra []Blocker
	if !wake.IsZero() && e.Events != nil {
		for _, c := range Conflicts(now, wake, e.Events(ctx)) {
			extra = append(extra, Blocker{Kind: "schedule", Reason: c})
		}
	}
	rq := SleepRequest{Mode: mode, Wake: wake, Force: o.Force, DryRun: o.DryRun, WOLMagic: e.knobs().WOL(ctx).Magic, Settle: o.Settle}
	if o.Scheduled && e.Cfg.Sleep.DeferMinutes > 0 {
		rq.Defer = time.Duration(e.Cfg.Sleep.DeferMinutes) * time.Minute
	}
	record := func(l LastSleep) {
		if !o.DryRun {
			_ = saveJSON(e.statePath(fileSleep), l)
		}
	}
	if len(extra) > 0 && !o.Force {
		res := SleepResult{Result: "prevented", Blockers: extra}
		if o.DryRun {
			res.Result = "dry_run"
		}
		record(LastSleep{Time: now.Unix(), Result: res.Result, Mode: mode, Blockers: extra})
		return res
	}
	res := env.Sleep(ctx, rq, record)
	res.Blockers = append(extra, res.Blockers...)
	last := LastSleep{Time: now.Unix(), Result: res.Result, Mode: mode, Detail: res.Detail, Blockers: res.Blockers, WokeAt: res.WokeAt}
	record(last)
	return res
}
