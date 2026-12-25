package power

import (
	"context"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"nasportal/internal/config"
	"nasportal/internal/model"
	"nasportal/internal/sysexec"
)

// StatusVersion is the version of the status file and the API object.
const StatusVersion = 1

// minSample is the shortest time between two real samples; calls in between
// get the last result.
const minSample = 5 * time.Second

// Engine ties the parts together. One Engine lives in the root helper (reading,
// sampling, state), another is created by the `nasportal power …` command for
// the changes that need root outside the helper's sandbox.
type Engine struct {
	Cfg      config.Power
	HWModel  string // [hardware] model, for the device class
	Root     string // "/" or a test directory
	Run      sysexec.Cmd
	StateDir string
	Now      func() time.Time

	// HWDir: folder of the fan service (/run/ds218plus); a missing folder means the device has no such fan control.
	HWDir string
	// Hardware state (fan, temperatures); nil when there is no such service.
	Hardware    func() model.Hardware
	HardwareCmd func(line string) error
	// Names maps container ids to name and compose project.
	Names func() map[string][2]string
	// Sleep data sources (see SleepEnv).
	SMBSessions  func(ctx context.Context) (int, error)
	RunningVMs   func(ctx context.Context) ([]string, error)
	UPSOnBattery func() (bool, string)
	RunningJobs  func(ctx context.Context) []string
	// Events returns scheduled reboots/power-offs/sleeps for the conflict check.
	Events func(ctx context.Context) []Event
	// SleepSchedules returns the sleep schedules for the page ("calendar → wake").
	SleepSchedules func(ctx context.Context) []string
	// Remote runs a mutating `nasportal power …` command as root outside the
	// helper's sandbox (systemd-run). nil = do it in this process (the command line).
	Remote func(ctx context.Context, wait bool, args ...string) (string, error)
	// NetPrime: how long RunSleep waits between the two traffic readings (the command line sets 2 s).
	NetPrime time.Duration
	// ReadOnly: do not write the usage file (command line status).
	ReadOnly bool

	netMu    sync.Mutex
	mu       sync.Mutex
	rapl     *RAPL
	cpu      *CPUSampler
	netRate  *NetRate
	netKBps  float64
	last     *Status
	lastAt   time.Time
	usage    usageFile
	usageAt  time.Time
	usageOK  bool
	capsAt   time.Time
	caps     []Capability
	infos    []ProfileInfo
	wol      WOLStatus
	started  bool
	lastTick time.Time
}

func (e *Engine) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

func (e *Engine) root() string {
	if e.Root == "" {
		return "/"
	}
	return e.Root
}

func (e *Engine) statePath(f string) string { return filepath.Join(e.StateDir, f) }

func (e *Engine) knobs() *Knobs {
	k := &Knobs{Root: e.root(), Run: e.Run, Iface: e.Cfg.NetInterface}
	k.FanDir = e.HWDir
	if e.Hardware != nil && e.HardwareCmd != nil {
		k.FanState = func() (int, bool, bool) {
			hw := e.Hardware()
			if !hw.Available || hw.Stale || hw.State == nil || hw.State.FanPercent == nil {
				return 0, false, false
			}
			return *hw.State.FanPercent, hw.FanManual, true
		}
		k.FanSet = e.HardwareCmd
	}
	return k
}

func (e *Engine) sleepEnv() *SleepEnv {
	return &SleepEnv{Root: e.root(), Run: e.Run, Cfg: e.Cfg.Sleep, Now: e.now,
		SMBSessions: e.SMBSessions, RunningVMs: e.RunningVMs, UPSOnBattery: e.UPSOnBattery,
		NetKBps: e.currentNet, RunningJobs: e.RunningJobs}
}

// currentNet returns the LAN traffic of the physical port in KiB/s, sampling
// anew when the last sample is two seconds old. It is what the sleep checks
// use; the status loop shares the same counters.
func (e *Engine) currentNet() float64 {
	e.netMu.Lock()
	defer e.netMu.Unlock()
	if e.netRate == nil {
		e.netRate = &NetRate{Root: e.root()}
	}
	var ports []string
	if p := e.knobs().Port(); p != "" {
		ports = append(ports, p)
	}
	if v := e.netRate.KBps(e.now(), ports); v >= 0 {
		e.netKBps = v
	}
	return e.netKBps
}

// Device returns "ds218plus", "ds213j" or "generic" from the model name.
func Device(hwModel string, hasRAPL bool) string {
	m := strings.ToLower(strings.NewReplacer("+", "plus", " ", "", "-", "").Replace(hwModel))
	switch {
	case strings.Contains(m, "ds218plus"):
		return "ds218plus"
	case strings.Contains(m, "ds213j"):
		return "ds213j"
	}
	return "generic"
}

func (e *Engine) init() {
	if e.started {
		return
	}
	e.started = true
	e.rapl = &RAPL{Root: e.root()}
	_ = e.rapl.Discover()
	e.cpu = &CPUSampler{Root: e.root(), Names: e.Names}
	e.netMu.Lock()
	if e.netRate == nil {
		e.netRate = &NetRate{Root: e.root()}
	}
	e.netMu.Unlock()
	if !e.ReadOnly {
		loadJSON(e.statePath(fileUsage), &e.usage)
	}
	e.usageAt = e.now()
}

func (e *Engine) checkEnabled() error {
	if !e.Cfg.Enabled {
		return model.Errorf(model.KindUnavailable, "power control is off ([power] enabled = false); measuring and showing still work")
	}
	return nil
}

var profileNameRe = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

// Status returns the current picture. It samples at most every five seconds;
// closer calls return the last result.
func (e *Engine) Status(ctx context.Context) Status {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.init()
	now := e.now()
	if e.last != nil && now.Sub(e.lastAt) < minSample {
		return *e.last
	}
	st := e.build(ctx, now)
	e.last, e.lastAt = &st, now
	return st
}

// Invalidate drops the cached status (after a change).
func (e *Engine) Invalidate() {
	e.mu.Lock()
	e.last = nil
	e.capsAt = time.Time{}
	e.mu.Unlock()
}

func (e *Engine) build(ctx context.Context, now time.Time) Status {
	st := Status{Version: StatusVersion, Time: now.Unix(), Enabled: e.Cfg.Enabled, SleepEnabled: e.Cfg.Sleep.Enabled, TrialMinutes: e.Cfg.TrialMinutes,
		Consumers: []Consumer{}, Disks: []DiskState{}, Hints: []Hint{}, Peers: []PeerState{}, Capabilities: []Capability{}, Profiles: []ProfileInfo{}}
	var raplR RAPLReading
	hasRAPL := e.rapl.Available()
	if hasRAPL {
		r, err := e.rapl.Sample(now)
		if err != nil {
			st.Errors = append(st.Errors, "rapl: "+err.Error())
		}
		raplR = r
	}
	cpu, err := e.cpu.Sample(now)
	if err != nil {
		st.Errors = append(st.Errors, "cpu: "+err.Error())
	}
	e.currentNet()
	st.Device = Device(e.HWModel, hasRAPL)
	dt := float64(0)
	if raplR.Valid {
		dt = raplR.Seconds
	} else if cpu.Valid {
		dt = cpu.Seconds
	}

	// measurement
	st.Measurement = Measurement{Source: "model", Valid: cpu.Valid, WindowSeconds: cpu.Seconds, CPUPercent: round2(cpu.BusyPct), CPUs: cpu.CPUs, NetKBps: round2(e.netKBps)}
	if hasRAPL {
		st.Measurement.Source = "rapl"
		st.Measurement.Valid = raplR.Valid
		st.Measurement.WindowSeconds = raplR.Seconds
		st.Measurement.PackageWatts, st.Measurement.CoreWatts = round2(raplR.Package), round2(raplR.Core)
		st.Measurement.UncoreWatts, st.Measurement.DRAMWatts = round2(raplR.Uncore), round2(raplR.DRAM)
	}

	// disks (never wakes them)
	var calib calibFile
	loadJSON(e.statePath(fileCalib), &calib)
	params := ParamsFor(e.Cfg.Model, hasRAPL, calib.Offset)
	for _, d := range ListDisks(e.root()) {
		state, reason := ProbeDisk(ctx, e.Run, d)
		ds := DiskState{Name: d.Name, Model: d.Model, Rotational: d.Rotational, Transport: d.Transport, State: state, Reason: reason,
			Watts: round2(params.DiskWatts(d.Rotational, state))}
		if state == "skipped" {
			ds.Watts = 0
		}
		if !e.ReadOnly && state != "skipped" && state != "unknown" {
			e.usage.note(d.Name, state, now, noteSeconds(dt, e.Cfg.Interval))
			if h := e.usage.Disks[d.Name]; h != nil {
				ds.SinceChange, ds.StandbySeconds24h = now.Unix()-h.Since, h.standby24h(now)
			}
		}
		st.Disks = append(st.Disks, ds)
	}

	fan := -1
	var hw model.Hardware
	if e.Hardware != nil {
		hw = e.Hardware()
		if hw.Available && !hw.Stale && hw.State != nil && hw.State.FanPercent != nil {
			fan = *hw.State.FanPercent
		}
	}
	est, soc, floor := BuildEstimate(EstimateInput{P: params, Rapl: raplR, HasRAPL: hasRAPL, CPUBusyPct: cpu.BusyPct, Disks: st.Disks, FanPercent: fan})
	est.MeterWatts, est.MeterNotice = e.Cfg.Model.MeasuredIdleWatts, e.Cfg.Model.MeasuredIdleNotice
	if params.OffsetStored {
		est.CalibratedAt, est.CalibratedTo = calib.At, calib.Meter
	}
	st.Estimate = est
	if cpu.Valid {
		st.Consumers = TopConsumers(Attribute(cpu, soc, floor), 12)
		for i := range st.Consumers {
			st.Consumers[i].Watts = round2(st.Consumers[i].Watts)
			st.Consumers[i].Share = round2(st.Consumers[i].Share)
			st.Consumers[i].CPUPercent = round2(st.Consumers[i].CPUPercent)
		}
	}

	// energy and cost
	if !e.ReadOnly && dt > 0 && (raplR.Valid || cpu.Valid) {
		e.usage.addEnergy(now, est.TotalWatts, noteSeconds(dt, e.Cfg.Interval))
		e.saveUsage(now)
	}
	kwh, hours := e.usage.today(now)
	st.Cost = BuildCost(est.TotalWatts, e.Cfg.PriceKWh, e.Cfg.Currency, e.Cfg.CO2GramsPerKWh, kwh, hours)

	// profiles, capabilities
	e.refreshCaps(ctx, now)
	st.Capabilities, st.Profiles, st.WOL = e.caps, e.infos, e.wol
	st.Profile = e.profileState(ctx)
	e.fanGuard(&st, hw)
	e.tick(ctx, now, &st)

	// sleeping
	st.Sleep = e.sleepStatus(ctx, now)

	// peers
	for _, p := range e.Cfg.Peers {
		ps := PeerState{Name: p.Name, MAC: p.MAC, Host: p.Host}
		if p.Host != "" {
			r := Reachable(ctx, p.Host, p.ProbePort)
			ps.Reachable = &r
		}
		st.Peers = append(st.Peers, ps)
	}

	st.Pulse = e.pulse(&st, now)
	st.Hints = e.hints(&st, params)
	return st
}

// noteSeconds: the time a sample stands for (the real window, else the loop interval).
func noteSeconds(dt float64, interval int) float64 {
	if dt > 0 {
		return dt
	}
	return float64(interval)
}

func (e *Engine) saveUsage(now time.Time) {
	if now.Sub(e.usageAt) < 5*time.Minute {
		return
	}
	e.usageAt = now
	e.usage.prune(now)
	if err := saveJSON(e.statePath(fileUsage), &e.usage); err != nil {
		e.usageOK = false
	} else {
		e.usageOK = true
	}
}

// Flush writes the usage file now (at shutdown).
func (e *Engine) Flush() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.ReadOnly || !e.started {
		return
	}
	e.usage.prune(e.now())
	_ = saveJSON(e.statePath(fileUsage), &e.usage)
}

func (e *Engine) refreshCaps(ctx context.Context, now time.Time) {
	if e.caps != nil && now.Sub(e.capsAt) < time.Minute {
		return
	}
	k := e.knobs()
	e.caps = k.Detect(ctx)
	e.wol = k.WOL(ctx)
	profiles := e.Profiles()
	e.infos = e.infos[:0]
	for _, name := range ProfileNames(profiles) {
		p := profiles[name]
		_, items := k.Plan(ctx, p)
		if items == nil {
			items = []ProfileItem{}
		}
		e.infos = append(e.infos, ProfileInfo{Name: name, Label: labelOf(name, p), Builtin: isBuiltin(name) && !e.overridden(name), Settings: items})
	}
	e.capsAt = now
}

func (e *Engine) overridden(name string) bool {
	_, ok := e.Cfg.Profiles[name]
	return ok
}

func labelOf(name string, p config.PowerProfile) string {
	if p.Label != "" {
		return p.Label
	}
	return name
}

// sleepStatus: can this device sleep, and what would prevent it right now.
func (e *Engine) sleepStatus(ctx context.Context, now time.Time) SleepStatus {
	s := SleepStatus{Enabled: e.Cfg.Sleep.Enabled, Mode: e.Cfg.Sleep.Mode, Blockers: []Blocker{}, PostWake: e.Cfg.Sleep.PostWakeUnits}
	env := e.sleepEnv()
	s.CanSuspend, s.SuspendNote = CanSuspend(e.root())
	s.RTCName = e.Cfg.Sleep.RTC
	_, rtcErr := statFile(env.rtcAlarmPath())
	s.RTCWake = rtcErr == nil
	s.WakeAlarm = env.AlarmSet()
	var wake time.Time
	if s.RTCWake {
		wake = now.Add(8 * time.Hour) // only to include the RTC check; the real time is chosen when sleeping
	}
	s.Blockers = env.Blockers(ctx, e.Cfg.Sleep.Mode, wake)
	if s.Blockers == nil {
		s.Blockers = []Blocker{}
	}
	s.WouldSleep = len(s.Blockers) == 0
	if e.SleepSchedules != nil {
		s.Schedules = e.SleepSchedules(ctx)
	}
	var last LastSleep
	loadJSON(e.statePath(fileSleep), &last)
	if last.Time != 0 {
		s.LastResult = &last
	}
	return s
}

// Fan guard: a profile that fixes the fan speed must never let the device
// overheat. Above these temperatures the fan goes back to automatic at once.
const (
	fanGuardCPU  = 80.0
	fanGuardDisk = 52.0
)

func (e *Engine) fanGuard(st *Status, hw model.Hardware) {
	if !e.Cfg.Enabled || e.HardwareCmd == nil || !hw.Available || hw.Stale || hw.State == nil || !hw.FanManual {
		return
	}
	prof, ok := e.Profiles()[st.Profile.Active]
	if !ok || prof.Fan == nil || *prof.Fan == 0 {
		return
	}
	hot := hw.State.CPUTemp != nil && *hw.State.CPUTemp >= fanGuardCPU
	for _, t := range hw.State.DiskTemps {
		hot = hot || t >= fanGuardDisk
	}
	if !hot {
		return
	}
	if err := e.HardwareCmd("auto"); err != nil {
		st.Errors = append(st.Errors, "fan guard: "+err.Error())
		return
	}
	st.Errors = append(st.Errors, "fan guard: too warm, the fan is automatic again")
}
