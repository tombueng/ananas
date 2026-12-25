package priv

// Energy control centre (package power). Reading (status) is cheap and also
// samples the RAPL counters, which only root can read. Every change goes
// through the helper, is audited, needs [power] enabled = true, and runs as
// `nasportal power …` in its own systemd unit, because the helper's sandbox
// (ProtectKernelTunables) keeps /sys read-only.
//
//	power.status    read: everything the page shows
//	power.apply     {profile, trial}
//	power.revert / power.confirm / power.reset
//	power.calibrate {watts}  0 removes the calibration
//	power.wol_set   {mode}   g (magic packet) or d
//	power.wake      {peer} or {mac, broadcast}
//	power.sleep     {sleep}  manual sleep, needs [power.sleep] enabled and a confirmation
//	power.sleep_schedule {mode, calendar, wake, label}  a schedule (powerschedules, action sleep)

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"nasportal/internal/hardware"
	"nasportal/internal/model"
	"nasportal/internal/power"
	"nasportal/internal/powerschedules"
)

// PowerArgs is the argument object of the power operations.
type PowerArgs struct {
	Profile   string                 `json:"profile,omitempty"`
	Trial     bool                   `json:"trial,omitempty"`
	Watts     float64                `json:"watts,omitempty"`
	Mode      string                 `json:"mode,omitempty"`
	Peer      string                 `json:"peer,omitempty"`
	MAC       string                 `json:"mac,omitempty"`
	Broadcast string                 `json:"broadcast,omitempty"`
	Calendar  string                 `json:"calendar,omitempty"`
	Wake      string                 `json:"wake,omitempty"`
	Label     string                 `json:"label,omitempty"`
	Sleep     *power.SleepNowRequest `json:"sleep,omitempty"`
}

// PowerBackend is the privileged power API.
type PowerBackend interface {
	PowerStatus(ctx context.Context) (power.Status, error)
	PowerApply(ctx context.Context, profile string, trial bool) error
	PowerRevert(ctx context.Context) error
	PowerConfirm(ctx context.Context) error
	PowerReset(ctx context.Context) error
	PowerCalibrate(ctx context.Context, watts float64) error
	PowerSetWOL(ctx context.Context, mode string) error
	PowerWake(ctx context.Context, peer, mac, broadcast string) error
	PowerSleepNow(ctx context.Context, rq power.SleepNowRequest) error
	PowerSleepSchedule(ctx context.Context, mode, calendar, wake, label string) (model.EnergySchedule, error)
}

var (
	_ PowerBackend = (*Direct)(nil)
	_ PowerBackend = Client{}
)

// powerState lives inside Direct.
type powerState struct {
	once sync.Once
	e    *power.Engine
	// tests
	run    func(ctx context.Context, stdin, name string, args ...string) (string, error)
	root   string
	remote func(ctx context.Context, wait bool, args ...string) (string, error)

	namesMu sync.Mutex
	names   map[string][2]string
	namesAt time.Time
}

func (d *Direct) powerEngine() *power.Engine {
	st := &d.pwr
	st.once.Do(func() {
		st.e = d.newPowerEngine()
		st.e.Remote = st.remote
		if st.e.Remote == nil {
			st.e.Remote = d.powerRemote
		}
	})
	return st.e
}

// LocalPowerEngine is the engine for `nasportal power …` (root, outside the
// helper's sandbox): it does the changes itself instead of asking a unit.
func (d *Direct) LocalPowerEngine() *power.Engine { return d.newPowerEngine() }

func (d *Direct) newPowerEngine() *power.Engine {
	st := &d.pwr
	run := st.run
	if run == nil {
		run = d.run
	}
	{
		e := &power.Engine{Cfg: d.cfg.Power, HWModel: d.cfg.Hardware.Model, Root: st.root, Run: run, StateDir: d.cfg.Helper.StateDir}
		if d.cfg.Hardware.StateFile != "" {
			e.HWDir = filepath.Dir(d.cfg.Hardware.StateFile)
			e.Hardware = func() model.Hardware {
				return hardware.ReadState(d.cfg.Hardware.StateFile, d.cfg.Hardware.Model, time.Now())
			}
			e.HardwareCmd = func(line string) error {
				return hardware.WriteCommand(d.cfg.Hardware.CmdFile, line, 3*time.Second)
			}
		}
		e.Names = func() map[string][2]string { return d.powerNames() }
		e.SMBSessions = func(ctx context.Context) (int, error) {
			s, err := d.SambaStatus(ctx)
			return s.Sessions, err
		}
		e.RunningVMs = func(ctx context.Context) ([]string, error) {
			vs, err := d.VMList(ctx)
			var out []string
			for _, v := range vs {
				if v.State == "running" {
					out = append(out, v.Name)
				}
			}
			return out, err
		}
		e.UPSOnBattery = func() (bool, string) { return upsOnBattery(d.cfg.UPS.StatusFile) }
		e.RunningJobs = func(context.Context) []string {
			var out []string
			for _, j := range d.jobs.List() {
				if j.State == "running" {
					out = append(out, j.Title)
				}
			}
			return out
		}
		e.Events = func(ctx context.Context) []power.Event {
			var out []power.Event
			if en, err := d.energyMgr().List(ctx); err == nil {
				for _, s := range en.Schedules {
					if s.Next > 0 {
						out = append(out, power.Event{ID: s.ID, Action: s.Action, Label: s.Label, Time: s.Next})
					}
				}
			}
			return out
		}
		e.SleepSchedules = func(ctx context.Context) []string {
			var out []string
			if en, err := d.energyMgr().List(ctx); err == nil {
				for _, s := range en.Schedules {
					if s.Action == "sleep" {
						out = append(out, s.ID+" "+s.Calendar+" → "+s.Wake+" ("+s.Mode+")")
					}
				}
			}
			return out
		}
		return e
	}
}

// upsOnBattery reads the UPS status file the portal itself writes.
func upsOnBattery(path string) (bool, string) {
	if path == "" {
		return false, ""
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return false, ""
	}
	var u model.UPS
	if json.Unmarshal(b, &u) != nil || !u.Enabled || !u.Available {
		return false, ""
	}
	if u.OnBattery || u.LowBattery {
		st := ""
		if u.State != nil {
			st = u.State.StatusRaw
		}
		return true, st
	}
	return false, ""
}

// powerNames maps container ids to name and compose project (cached for 30 s).
func (d *Direct) powerNames() map[string][2]string {
	st := &d.pwr
	st.namesMu.Lock()
	defer st.namesMu.Unlock()
	if st.names != nil && time.Since(st.namesAt) < 30*time.Second {
		return st.names
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	m := map[string][2]string{}
	if cs, err := d.docker.List(ctx); err == nil {
		for _, c := range cs {
			m[c.ID] = [2]string{c.Name, c.Project}
		}
	}
	st.names, st.namesAt = m, time.Now()
	return m
}

// powerRemote starts `nasportal power <args>` as root in its own transient unit.
// wait = the answer comes after the command ended; else it runs detached.
func (d *Direct) powerRemote(ctx context.Context, wait bool, args ...string) (string, error) {
	self := "/usr/bin/nasportal"
	if exe, err := os.Executable(); err == nil && !strings.Contains(exe, ".test") {
		self = exe
	}
	cmd := []string{"--quiet", "--collect", "--description=nasportal power " + args[0]}
	if wait {
		cmd = append(cmd, "--wait", "--pipe")
	} else {
		cmd = append(cmd, "--unit=nasportal-power-"+args[0]+"-"+strconv.FormatInt(time.Now().Unix(), 10))
	}
	cmd = append(cmd, self, "power")
	cmd = append(cmd, args...)
	if d.ConfigPath != "" {
		cmd = append(cmd, "--config", d.ConfigPath)
	}
	return d.run(ctx, "", "systemd-run", cmd...)
}

func (d *Direct) PowerStatus(ctx context.Context) (power.Status, error) {
	return d.powerEngine().Status(ctx), nil
}
func (d *Direct) PowerApply(ctx context.Context, profile string, trial bool) error {
	return d.powerEngine().Apply(ctx, profile, trial)
}
func (d *Direct) PowerRevert(ctx context.Context) error  { return d.powerEngine().Revert(ctx) }
func (d *Direct) PowerConfirm(ctx context.Context) error { return d.powerEngine().Confirm(ctx) }
func (d *Direct) PowerReset(ctx context.Context) error   { return d.powerEngine().Reset(ctx) }
func (d *Direct) PowerCalibrate(ctx context.Context, watts float64) error {
	return d.powerEngine().Calibrate(ctx, watts)
}
func (d *Direct) PowerSetWOL(ctx context.Context, mode string) error {
	return d.powerEngine().SetWOL(ctx, mode)
}
func (d *Direct) PowerWake(ctx context.Context, peer, mac, broadcast string) error {
	if peer != "" {
		return d.powerEngine().WakePeer(ctx, peer)
	}
	return d.powerEngine().WakeMAC(ctx, mac, broadcast)
}
func (d *Direct) PowerSleepNow(ctx context.Context, rq power.SleepNowRequest) error {
	return d.powerEngine().SleepNow(ctx, rq)
}

// PowerSleepSchedule creates a sleep timer. It needs both switches and the
// device must be able to wake itself (RTC alarm) or wake on a magic packet.
func (d *Direct) PowerSleepSchedule(ctx context.Context, mode, cal, wake, label string) (model.EnergySchedule, error) {
	e := d.powerEngine()
	if !d.cfg.Power.Enabled || !d.cfg.Power.Sleep.Enabled {
		return model.EnergySchedule{}, model.Errorf(model.KindUnavailable, "sleeping is off ([power] enabled and [power.sleep] enabled must both be true)")
	}
	st := e.Status(ctx)
	if !st.Sleep.RTCWake {
		return model.EnergySchedule{}, model.Errorf(model.KindUnavailable, "this device has no RTC wake-up alarm (%s): a sleep schedule could not wake it", filepath.Join("/sys/class/rtc", st.Sleep.RTCName, "wakealarm"))
	}
	if mode == "suspend" && !st.Sleep.CanSuspend {
		return model.EnergySchedule{}, model.Errorf(model.KindUnavailable, "this device cannot suspend to RAM (/sys/power/state has no \"mem\"); use poweroff")
	}
	return d.energyMgr().CreateSleep(ctx, mode, cal, wake, label)
}

var _ = powerschedules.Prefix

func init() {
	need := func(b Backend) (PowerBackend, error) {
		pb, ok := b.(PowerBackend)
		if !ok {
			return nil, model.Errorf(model.KindUnavailable, "the helper has no energy control")
		}
		return pb, nil
	}
	args := func(a Args) PowerArgs {
		if a.Power == nil {
			return PowerArgs{}
		}
		return *a.Power
	}
	adminOps["power.status"] = opDef{false, func(ctx context.Context, b Backend, a Args) (any, error) {
		pb, err := need(b)
		if err != nil {
			return nil, err
		}
		return pb.PowerStatus(ctx)
	}}
	mut := func(name string, f func(ctx context.Context, pb PowerBackend, v PowerArgs) (any, error)) {
		adminOps[name] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
			pb, err := need(b)
			if err != nil {
				return nil, err
			}
			return f(ctx, pb, args(a))
		}}
	}
	mut("power.apply", func(ctx context.Context, pb PowerBackend, v PowerArgs) (any, error) {
		return none(pb.PowerApply(ctx, v.Profile, v.Trial))
	})
	mut("power.revert", func(ctx context.Context, pb PowerBackend, v PowerArgs) (any, error) { return none(pb.PowerRevert(ctx)) })
	mut("power.confirm", func(ctx context.Context, pb PowerBackend, v PowerArgs) (any, error) {
		return none(pb.PowerConfirm(ctx))
	})
	mut("power.reset", func(ctx context.Context, pb PowerBackend, v PowerArgs) (any, error) { return none(pb.PowerReset(ctx)) })
	mut("power.calibrate", func(ctx context.Context, pb PowerBackend, v PowerArgs) (any, error) {
		return none(pb.PowerCalibrate(ctx, v.Watts))
	})
	mut("power.wol_set", func(ctx context.Context, pb PowerBackend, v PowerArgs) (any, error) {
		return none(pb.PowerSetWOL(ctx, v.Mode))
	})
	mut("power.wake", func(ctx context.Context, pb PowerBackend, v PowerArgs) (any, error) {
		return none(pb.PowerWake(ctx, v.Peer, v.MAC, v.Broadcast))
	})
	mut("power.sleep", func(ctx context.Context, pb PowerBackend, v PowerArgs) (any, error) {
		if v.Sleep == nil {
			return nil, model.Errorf(model.KindInvalid, "missing arguments")
		}
		return none(pb.PowerSleepNow(ctx, *v.Sleep))
	})
	mut("power.sleep_schedule", func(ctx context.Context, pb PowerBackend, v PowerArgs) (any, error) {
		return pb.PowerSleepSchedule(ctx, v.Mode, v.Calendar, v.Wake, v.Label)
	})
}

// ---------------- client ----------------

func (c Client) PowerStatus(ctx context.Context) (power.Status, error) {
	return callT[power.Status](c, ctx, "power.status", Args{})
}
func (c Client) PowerApply(ctx context.Context, profile string, trial bool) error {
	return c.call(ctx, "power.apply", Args{Power: &PowerArgs{Profile: profile, Trial: trial}}, nil)
}
func (c Client) PowerRevert(ctx context.Context) error {
	return c.call(ctx, "power.revert", Args{}, nil)
}
func (c Client) PowerConfirm(ctx context.Context) error {
	return c.call(ctx, "power.confirm", Args{}, nil)
}
func (c Client) PowerReset(ctx context.Context) error { return c.call(ctx, "power.reset", Args{}, nil) }
func (c Client) PowerCalibrate(ctx context.Context, watts float64) error {
	return c.call(ctx, "power.calibrate", Args{Power: &PowerArgs{Watts: watts}}, nil)
}
func (c Client) PowerSetWOL(ctx context.Context, mode string) error {
	return c.call(ctx, "power.wol_set", Args{Power: &PowerArgs{Mode: mode}}, nil)
}
func (c Client) PowerWake(ctx context.Context, peer, mac, broadcast string) error {
	return c.call(ctx, "power.wake", Args{Power: &PowerArgs{Peer: peer, MAC: mac, Broadcast: broadcast}}, nil)
}
func (c Client) PowerSleepNow(ctx context.Context, rq power.SleepNowRequest) error {
	return c.call(ctx, "power.sleep", Args{Power: &PowerArgs{Sleep: &rq}}, nil)
}
func (c Client) PowerSleepSchedule(ctx context.Context, mode, calendar, wake, label string) (model.EnergySchedule, error) {
	return callT[model.EnergySchedule](c, ctx, "power.sleep_schedule", Args{Power: &PowerArgs{Mode: mode, Calendar: calendar, Wake: wake, Label: label}})
}
