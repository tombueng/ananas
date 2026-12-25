package power

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"nasportal/internal/config"
	"nasportal/internal/sysexec"
)

// SleepEnv gathers what the checks before sleeping need. The data of the
// portal (Samba, VMs, UPS, jobs) comes in as functions so that this package
// does not depend on the privileged backend.
type SleepEnv struct {
	Root string
	Run  sysexec.Cmd
	Cfg  config.PowerSleep
	Now  func() time.Time

	SMBSessions  func(ctx context.Context) (int, error)
	RunningVMs   func(ctx context.Context) ([]string, error)
	UPSOnBattery func() (bool, string)
	NetKBps      func() float64
	RunningJobs  func(ctx context.Context) []string
}

func (e *SleepEnv) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

// Blockers returns everything that would prevent the sleep right now.
// mode is "suspend" or "poweroff"; wake is the planned wake-up (zero = none).
func (e *SleepEnv) Blockers(ctx context.Context, mode string, wake time.Time) []Blocker {
	var out []Blocker
	add := func(b Blocker) { out = append(out, b) }

	// the mode must be possible at all
	if mode == "suspend" {
		if ok, why := CanSuspend(e.Root); !ok {
			add(Blocker{Kind: "mode", Name: "suspend", Reason: why, Hard: true})
		}
	}
	if !wake.IsZero() {
		if _, err := os.Stat(e.rtcAlarmPath()); err != nil {
			add(Blocker{Kind: "rtc", Name: e.Cfg.RTC, Reason: "no_wakealarm", Hard: true})
		}
	}

	// programs that must finish first
	if n := e.busyProcesses(); len(n) > 0 {
		for _, name := range sortedKeys(n) {
			add(Blocker{Kind: "process", Name: name, Reason: fmt.Sprintf("%d", n[name])})
		}
	}
	if e.Cfg.BlockOnSMB && e.SMBSessions != nil {
		if n, err := e.SMBSessions(ctx); err == nil && n > 0 {
			add(Blocker{Kind: "smb", Reason: strconv.Itoa(n)})
		}
	}
	if e.Cfg.BlockOnLogins {
		for _, u := range e.loginSessions(ctx) {
			add(Blocker{Kind: "login", Name: u, Reason: "session"})
		}
	}
	if e.Cfg.BlockOnVMs && e.RunningVMs != nil && mode == "suspend" {
		if vms, err := e.RunningVMs(ctx); err == nil {
			for _, v := range vms {
				if !contains(e.Cfg.IgnoreVMs, v) {
					add(Blocker{Kind: "vm", Name: v, Reason: "running"})
				}
			}
		}
	}
	if e.Cfg.BlockOnUPS && e.UPSOnBattery != nil {
		if on, st := e.UPSOnBattery(); on {
			add(Blocker{Kind: "ups", Name: st, Reason: "on_battery"})
		}
	}
	if e.Cfg.BlockOnNetwork && e.NetKBps != nil {
		if v := e.NetKBps(); v >= float64(e.Cfg.BusyNetKBps) {
			add(Blocker{Kind: "network", Reason: fmt.Sprintf("%.0f", v)})
		}
	}
	if e.RunningJobs != nil {
		for _, j := range e.RunningJobs(ctx) {
			add(Blocker{Kind: "job", Name: j, Reason: "running"})
		}
	}
	for _, in := range e.inhibitors(ctx, mode) {
		add(in)
	}
	for _, k := range e.keepAwake() {
		add(k)
	}
	return out
}

func sortedKeys(m map[string]int) []string {
	var k []string
	for n := range m {
		k = append(k, n)
	}
	sort.Strings(k)
	return k
}

func (e *SleepEnv) rtcAlarmPath() string {
	return filepath.Join(e.Root, "sys/class/rtc", e.Cfg.RTC, "wakealarm")
}

// CanSuspend reports whether the kernel can suspend to RAM at all.
func CanSuspend(root string) (bool, string) {
	b, err := os.ReadFile(filepath.Join(root, "sys/power/state"))
	if err != nil {
		return false, "no_sys_power"
	}
	if !contains(strings.Fields(string(b)), "mem") {
		return false, "no_mem_state"
	}
	return true, ""
}

// busyProcesses counts running programs by their kernel name (comm).
func (e *SleepEnv) busyProcesses() map[string]int {
	want := map[string]bool{}
	for _, n := range e.Cfg.BusyProcesses {
		want[n] = true
	}
	found := map[string]int{}
	if len(want) == 0 {
		return found
	}
	ents, _ := os.ReadDir(filepath.Join(e.Root, "proc"))
	self := strconv.Itoa(os.Getpid())
	for _, d := range ents {
		n := d.Name()
		if n == self || n[0] < '0' || n[0] > '9' {
			continue
		}
		b, err := os.ReadFile(filepath.Join(e.Root, "proc", n, "comm"))
		if err != nil {
			continue
		}
		if c := strings.TrimSpace(string(b)); want[c] {
			found[c]++
		}
	}
	return found
}

// ParseSessions reads `loginctl list-sessions --no-legend`: SESSION UID USER SEAT LEADER CLASS TTY …
// Only sessions of class "user" (a person logged in, SSH or console, or a
// backup job that logs in over SSH) count; "manager" is the user's systemd.
func ParseSessions(out string) []string {
	var users []string
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) >= 6 && f[5] == "user" {
			users = append(users, f[2])
		}
	}
	return users
}

func (e *SleepEnv) loginSessions(ctx context.Context) []string {
	out, err := e.Run(ctx, "", "loginctl", "list-sessions", "--no-legend", "--no-pager")
	if err != nil {
		return nil
	}
	return ParseSessions(out)
}

var inhibitRe = regexp.MustCompile(`"((?:[^"\\]|\\.)*)" "((?:[^"\\]|\\.)*)" "((?:[^"\\]|\\.)*)" "((?:[^"\\]|\\.)*)" (\d+) (\d+)`)

// Inhibitor is one entry of systemd-logind's list.
type Inhibitor struct{ What, Who, Why, Mode string }

// ParseInhibitors reads `busctl call … ListInhibitors`.
func ParseInhibitors(out string) []Inhibitor {
	var list []Inhibitor
	for _, m := range inhibitRe.FindAllStringSubmatch(out, -1) {
		list = append(list, Inhibitor{What: m[1], Who: unquote(m[2]), Why: unquote(m[3]), Mode: m[4]})
	}
	return list
}

var octalRe = regexp.MustCompile(`\\([0-7]{3})`)

// unquote undoes the C escapes busctl prints (\303\274 = ü).
func unquote(s string) string {
	b := []byte(s)
	out := octalRe.ReplaceAllFunc(b, func(m []byte) []byte {
		n, _ := strconv.ParseUint(string(m[1:]), 8, 8)
		return []byte{byte(n)}
	})
	return strings.ReplaceAll(string(out), `\"`, `"`)
}

// inhibitors lists blocking locks of other programs. "delay" locks (libvirt,
// unattended upgrades) only postpone shutdown briefly and do not count.
func (e *SleepEnv) inhibitors(ctx context.Context, mode string) []Blocker {
	out, err := e.Run(ctx, "", "busctl", "call", "org.freedesktop.login1", "/org/freedesktop/login1",
		"org.freedesktop.login1.Manager", "ListInhibitors")
	if err != nil {
		return nil
	}
	what := "sleep"
	if mode == "poweroff" {
		what = "shutdown"
	}
	var bl []Blocker
	for _, in := range ParseInhibitors(out) {
		if in.Mode == "block" && contains(strings.Split(in.What, ":"), what) {
			bl = append(bl, Blocker{Kind: "inhibitor", Name: in.Who, Reason: in.Why})
		}
	}
	return bl
}

// keepAwake reads the files of the keep-awake directory. A file holds
// lines "pid=<n>", "until=<epoch>" and "reason=<text>" (or just a text). It
// counts while the pid still runs (if given) and the time has not passed.
func (e *SleepEnv) keepAwake() []Blocker {
	if e.Cfg.KeepAwakeDir == "" {
		return nil
	}
	ents, _ := os.ReadDir(filepath.Join(e.Root, e.Cfg.KeepAwakeDir))
	var out []Blocker
	for _, f := range ents {
		if f.IsDir() || strings.HasPrefix(f.Name(), ".") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(e.Root, e.Cfg.KeepAwakeDir, f.Name()))
		if err != nil || len(b) > 4096 {
			continue
		}
		reason, pid, until := "", 0, int64(0)
		for _, l := range strings.Split(string(b), "\n") {
			l = strings.TrimSpace(l)
			switch {
			case strings.HasPrefix(l, "pid="):
				pid, _ = strconv.Atoi(strings.TrimPrefix(l, "pid="))
			case strings.HasPrefix(l, "until="):
				until, _ = strconv.ParseInt(strings.TrimPrefix(l, "until="), 10, 64)
			case strings.HasPrefix(l, "reason="):
				reason = strings.TrimPrefix(l, "reason=")
			case l != "" && reason == "":
				reason = l
			}
		}
		if pid > 0 {
			if _, err := os.Stat(filepath.Join(e.Root, "proc", strconv.Itoa(pid))); err != nil {
				continue // the owner is gone: stale file
			}
		}
		if until > 0 && e.now().Unix() >= until {
			continue
		}
		out = append(out, Blocker{Kind: "keep_awake", Name: f.Name(), Reason: reason})
	}
	return out
}

// NextWake returns the next time hh:mm (24 h, local) that is at least
// minAhead away from now.
func NextWake(now time.Time, hhmm string, minAhead time.Duration) (time.Time, error) {
	t, err := time.Parse("15:04", hhmm)
	if err != nil {
		return time.Time{}, fmt.Errorf("wake time must look like 06:30")
	}
	w := time.Date(now.Year(), now.Month(), now.Day(), t.Hour(), t.Minute(), 0, 0, now.Location())
	for w.Before(now.Add(minAhead)) {
		w = w.AddDate(0, 0, 1)
	}
	return w, nil
}

// Event is something scheduled (reboot, power-off, another sleep).
type Event struct {
	ID, Action, Label string
	Time              int64
}

// Conflicts lists scheduled events that fall between now and the wake-up time
// (a power-off or reboot while sleeping would act on a sleeping device, or
// another sleep timer would shorten the sleep).
func Conflicts(now, wake time.Time, events []Event) []string {
	var out []string
	for _, ev := range events {
		if ev.Time > now.Unix() && ev.Time < wake.Unix() {
			out = append(out, fmt.Sprintf("%s %s %s", ev.Action, ev.ID, time.Unix(ev.Time, 0).In(now.Location()).Format("2006-01-02 15:04")))
		}
	}
	return out
}

// SetWakeAlarm programs the RTC alarm and reads it back. It clears an old
// alarm first (the kernel refuses to set a new one while one is pending).
func (e *SleepEnv) SetWakeAlarm(wake time.Time) error {
	p := e.rtcAlarmPath()
	if err := os.WriteFile(p, []byte("0\n"), 0o644); err != nil {
		return fmt.Errorf("rtc: %w", err)
	}
	if err := os.WriteFile(p, []byte(strconv.FormatInt(wake.Unix(), 10)+"\n"), 0o644); err != nil {
		return fmt.Errorf("rtc: %w", err)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	if got, _ := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); got != wake.Unix() {
		return fmt.Errorf("rtc: alarm reads back %q, expected %d", strings.TrimSpace(string(b)), wake.Unix())
	}
	return nil
}

// ClearWakeAlarm removes a pending alarm.
func (e *SleepEnv) ClearWakeAlarm() {
	_ = os.WriteFile(e.rtcAlarmPath(), []byte("0\n"), 0o644)
}

// AlarmSet returns the alarm that is pending (0 = none).
func (e *SleepEnv) AlarmSet() int64 {
	b, err := os.ReadFile(e.rtcAlarmPath())
	if err != nil {
		return 0
	}
	n, _ := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	return n
}

// SleepRequest is one sleep attempt.
type SleepRequest struct {
	Mode   string // suspend, poweroff
	Wake   time.Time
	Force  bool // soft blockers are ignored (manual, confirmed)
	DryRun bool
	// Defer: retry every Poll until this long has passed (scheduled sleeps).
	Defer time.Duration
	Poll  time.Duration
	// WOLMagic: this device wakes on a magic packet, so a missing RTC is not fatal.
	WOLMagic bool
	// Sleep is waited for before systemctl runs, so the caller can answer first.
	Settle time.Duration
}

// SleepResult is what happened.
type SleepResult struct {
	Result   string // slept, prevented, error, dry_run
	Detail   string
	Blockers []Blocker
	WokeAt   int64
}

// Sleep checks, programs the alarm and sleeps. For "suspend" the call returns
// after the device woke up again; the alarm is cleared and the post-wake
// units are restarted. For "poweroff" it returns when systemctl was accepted.
func (e *SleepEnv) Sleep(ctx context.Context, rq SleepRequest, record func(LastSleep)) SleepResult {
	if rq.Mode != "suspend" && rq.Mode != "poweroff" {
		return SleepResult{Result: "error", Detail: "mode must be suspend or poweroff"}
	}
	poll := rq.Poll
	if poll <= 0 {
		poll = time.Minute
	}
	deadline := e.now().Add(rq.Defer)
	var bl []Blocker
	for {
		bl = e.Blockers(ctx, rq.Mode, rq.Wake)
		if rq.WOLMagic {
			bl = dropRTC(bl, rq.Wake.IsZero())
		}
		if blocked(bl, rq.Force) {
			if rq.DryRun || e.now().Add(poll).After(deadline) {
				return SleepResult{Result: map[bool]string{true: "dry_run", false: "prevented"}[rq.DryRun], Blockers: bl}
			}
			select {
			case <-ctx.Done():
				return SleepResult{Result: "error", Detail: ctx.Err().Error(), Blockers: bl}
			case <-time.After(poll):
				continue
			}
		}
		break
	}
	if rq.DryRun {
		return SleepResult{Result: "dry_run", Blockers: bl}
	}
	if !rq.Wake.IsZero() {
		if err := e.SetWakeAlarm(rq.Wake); err != nil {
			if !rq.WOLMagic {
				return SleepResult{Result: "error", Detail: err.Error(), Blockers: bl}
			}
		}
	} else if !rq.WOLMagic {
		return SleepResult{Result: "error", Detail: "no wake-up time and no Wake-on-LAN: the device would not come back"}
	}
	if record != nil {
		record(LastSleep{Time: e.now().Unix(), Result: "sleeping", Mode: rq.Mode})
	}
	if rq.Settle > 0 {
		time.Sleep(rq.Settle)
	}
	out, err := e.Run(ctx, "", "systemctl", rq.Mode)
	if err != nil {
		e.ClearWakeAlarm()
		return SleepResult{Result: "error", Detail: out}
	}
	res := SleepResult{Result: "slept", WokeAt: e.now().Unix()}
	if rq.Mode == "suspend" {
		e.ClearWakeAlarm()
		res.Detail = e.PostWake(ctx)
	}
	return res
}

// blocked: hard blockers always count, soft ones unless forced.
func blocked(bl []Blocker, force bool) bool {
	for _, b := range bl {
		if b.Hard || !force {
			return true
		}
	}
	return false
}

// dropRTC removes the RTC blocker when Wake-on-LAN is the way back.
func dropRTC(bl []Blocker, noWake bool) []Blocker {
	var out []Blocker
	for _, b := range bl {
		if b.Kind == "rtc" {
			continue
		}
		out = append(out, b)
	}
	return out
}

// PostWake restarts the configured units after waking (for example the
// tunnel) and returns a short report.
func (e *SleepEnv) PostWake(ctx context.Context) string {
	var parts []string
	for _, u := range e.Cfg.PostWakeUnits {
		if out, err := e.Run(ctx, "", "systemctl", "restart", u); err != nil {
			parts = append(parts, u+": "+out)
		} else {
			parts = append(parts, u+": ok")
		}
	}
	return strings.Join(parts, "; ")
}

var keepAwakeNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// ValidKeepAwakeName: file name in the keep-awake directory.
func ValidKeepAwakeName(n string) bool { return keepAwakeNameRe.MatchString(n) }
