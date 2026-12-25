package mock

import (
	"context"
	"math"
	"strings"
	"sync"
	"time"

	"nasportal/internal/model"
	"nasportal/internal/power"
	"nasportal/internal/priv"
)

var _ priv.PowerBackend = (*Source)(nil)

// mockPower is the demo of the energy control centre: power control and
// sleeping are switched on, a plug-meter calibration can be entered, profiles
// switch (with the trial timer), and sleeping is refused by a running backup.
type mockPower struct {
	mu        sync.Mutex
	profile   string
	prev      string
	appliedAt time.Time
	pending   time.Time
	offset    float64
	offsetAt  time.Time
	meter     float64
	wol       string
	lastSleep *power.LastSleep
	sleepSch  []model.EnergySchedule
}

func powerWave(now time.Time, period float64, amp float64) float64 {
	return math.Sin(float64(now.UnixNano())/1e9/period) * amp
}

// PowerStatus returns plausible values that move with the clock.
func (s *Source) PowerStatus(context.Context) (power.Status, error) {
	m := &s.powerDemo
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	if !m.pending.IsZero() && now.After(m.pending) {
		m.profile, m.prev, m.pending = m.prev, "", time.Time{}
	}
	if m.wol == "" {
		m.wol = "d"
	}
	saving := m.profile == "saving"
	pkg, dram := 3.2+powerWave(now, 17, 0.9), 0.95+powerWave(now, 23, 0.1)
	if saving {
		pkg -= 0.9
	}
	busy := 22 + powerWave(now, 31, 12)
	disks := []power.DiskState{
		{Name: "sda", Model: "Samsung SSD 870 EVO 4TB", Transport: "ata", State: "active", Watts: 0.6},
		{Name: "sdb", Model: "WDC WD30EFRX-68AX9N0", Rotational: true, Transport: "ata", State: "active", Watts: 4.2, SinceChange: 5400},
	}
	if now.Hour() < 6 || saving {
		disks[1].State, disks[1].Watts, disks[1].StandbySeconds24h = "standby", 0.4, 31200
	}
	dc := pkg + dram + 3.5 + disks[0].Watts + disks[1].Watts + 0.2
	wall := dc/0.85 + m.offset
	parts := []power.Part{{ID: "soc", Watts: round2(pkg), Source: "measured"}, {ID: "dram", Watts: round2(dram), Source: "measured"},
		{ID: "board", Watts: 3.5, Source: "config"}, {ID: "disk:sda", Watts: disks[0].Watts, Source: "model"},
		{ID: "disk:sdb", Watts: disks[1].Watts, Source: "model"}, {ID: "fan", Watts: 0.2, Source: "model"},
		{ID: "psu_loss", Watts: round2(dc/0.85 - dc), Source: "model"}}
	if m.offset != 0 {
		parts = append(parts, power.Part{ID: "offset", Watts: m.offset, Source: "config"})
	}
	soc := pkg + dram
	dyn := soc - 1.8
	cons := []power.Consumer{
		{ID: "docker:immich-server", Kind: "docker", Name: "immich-server", Group: "immich", CPUPercent: 31, Watts: round2(dyn * 0.46)},
		{ID: "vm:homeassistant", Kind: "vm", Name: "homeassistant", CPUPercent: 14, Watts: round2(dyn * 0.21)},
		{ID: "docker:paperless-web", Kind: "docker", Name: "paperless-web", Group: "paperless", CPUPercent: 9, Watts: round2(dyn * 0.13)},
		{ID: "service:smbd.service", Kind: "service", Name: "smbd", CPUPercent: 3, Watts: round2(dyn * 0.05)},
		{ID: "docker:teddycloud", Kind: "docker", Name: "teddycloud", Group: "teddycloud", CPUPercent: 1, Watts: round2(dyn * 0.02)},
		{ID: "system", Kind: "system", Name: "system", CPUPercent: 9, Watts: round2(dyn * 0.13)},
		{ID: "idle", Kind: "idle", Name: "idle", Watts: 1.8},
	}
	for i := range cons {
		cons[i].Share = round2(cons[i].Watts / soc * 100)
	}
	caps := mockCaps()
	profiles := mockProfiles()
	est := power.Estimate{TotalWatts: round2(wall), DCWatts: round2(dc), Parts: parts, Basis: "rapl+model", Accuracy: "rapl_model",
		MeterWatts: 0, OffsetWatts: m.offset}
	if m.offset != 0 {
		est.Calibrated, est.Accuracy, est.CalibratedAt, est.CalibratedTo = true, "calibrated", m.offsetAt.Unix(), m.meter
	}
	st := power.Status{Version: power.StatusVersion, Time: now.Unix(), Enabled: true, SleepEnabled: true, TrialMinutes: 5, Device: "ds218plus",
		Measurement: power.Measurement{Source: "rapl", Valid: true, WindowSeconds: 30, PackageWatts: round2(pkg), CoreWatts: round2(pkg * 0.33),
			UncoreWatts: 0, DRAMWatts: round2(dram), CPUPercent: round2(busy), CPUs: 2, NetKBps: round2(40 + powerWave(now, 9, 30))},
		Estimate: est, Consumers: cons, Disks: disks,
		Cost:     power.BuildCost(round2(wall), 0.35, "EUR", 380, 0.087, 8.4),
		Profile:  power.ProfileState{Active: m.profile, AppliedAt: m.appliedAt.Unix(), CanRevert: m.profile != ""},
		Profiles: profiles, Capabilities: caps,
		WOL:   power.WOLStatus{Interface: "eth0", Supported: "pumbg", Current: m.wol, Magic: strings.Contains(m.wol, "g"), MAC: "00:11:32:aa:bb:cc"},
		Peers: []power.PeerState{{Name: "nas2", MAC: "00:11:32:dd:ee:ff", Host: "192.168.1.24", Reachable: ptr(true)}},
		Sleep: power.SleepStatus{Enabled: true, Mode: "suspend", CanSuspend: true, RTCWake: true, RTCName: "rtc0",
			Blockers: []power.Blocker{{Kind: "vm", Name: "homeassistant", Reason: "running"}, {Kind: "login", Name: "alice", Reason: "session"}},
			PostWake: []string{"wg-quick@wg-remote.service"}, LastResult: m.lastSleep},
		Pulse: power.PulseSummary{BaselineWatts: 9.1},
	}
	for _, sc := range m.sleepSch {
		st.Sleep.Schedules = append(st.Sleep.Schedules, sc.ID+" "+sc.Calendar+" → "+sc.Wake+" ("+sc.Mode+")")
	}
	if !m.pending.IsZero() {
		st.Profile.Pending, st.Profile.PendingUntil = true, m.pending.Unix()
		st.Profile.Applied = []power.AppliedItem{{Knob: "cpu.governor", Target: "cpu0", Old: "performance", New: "schedutil"}}
	}
	st.Hints = []power.Hint{{ID: "uncalibrated", Level: "info"}, {ID: "sleep_blocked", Level: "info", Params: map[string]string{"n": "2"}}}
	if !st.Estimate.Calibrated {
		st.Hints = append(st.Hints, power.Hint{ID: "hdd_standby", Level: "info", Params: map[string]string{"disks": "1", "watts": "3.8"}})
	}
	if !st.WOL.Magic {
		st.Hints = append(st.Hints, power.Hint{ID: "wol_off", Level: "warn"})
	}
	return st, nil
}

func ptr[T any](v T) *T { return &v }

func mockCaps() []power.Capability {
	c := func(k string, ok bool, reason, cur string, opts ...string) power.Capability {
		return power.Capability{Knob: k, Supported: ok, Reason: reason, Current: cur, Options: opts, Verified: "read"}
	}
	return []power.Capability{
		c(power.KnobGovernor, true, "", "schedutil", "performance", "schedutil"), c(power.KnobEPP, false, "no_epp", ""),
		c(power.KnobMaxFreq, true, "", "2500000 kHz (800000–2500000)"), c(power.KnobNoTurbo, true, "", "0", "0", "1"),
		c(power.KnobStandby, true, "", "1"), c(power.KnobSataLPM, true, "", "keep_firmware_settings"),
		c(power.KnobUSB, false, "no_usb_targets", ""), c(power.KnobPCI, true, "", "9"),
		c(power.KnobEEE, true, "", "on", "on", "off"), c(power.KnobWOL, true, "", "d", "g", "d"),
		c(power.KnobFan, true, "", "auto"), c(power.KnobLEDs, false, "no_switchable_leds", ""),
	}
}

func mockProfiles() []power.ProfileInfo {
	it := func(k, v string, ok bool, why string) power.ProfileItem {
		return power.ProfileItem{Knob: k, Value: v, Supported: ok, Reason: why}
	}
	return []power.ProfileInfo{
		{Name: "performance", Label: "Performance", Builtin: true, Settings: []power.ProfileItem{it("cpu.governor", "performance", true, ""),
			it("cpu.max_freq", "100 %", true, ""), it("cpu.no_turbo", "0", true, ""), it("disk.standby", "off", true, ""), it("sata.lpm", "max_performance", true, ""), it("net.eee", "off", true, "")}},
		{Name: "balanced", Label: "Balanced", Builtin: true, Settings: []power.ProfileItem{it("cpu.governor", "schedutil", true, ""),
			it("cpu.max_freq", "100 %", true, ""), it("disk.standby", "30 min (code 241)", true, ""), it("sata.lpm", "med_power_with_dipm", true, ""),
			it("usb.autosuspend", "auto", false, "no_usb_targets"), it("net.eee", "on", true, "")}},
		{Name: "saving", Label: "Saving", Builtin: true, Settings: []power.ProfileItem{it("cpu.governor", "schedutil", true, ""),
			it("cpu.max_freq", "60 %", true, ""), it("cpu.no_turbo", "1", true, ""), it("disk.standby", "10 min (code 120)", true, ""),
			it("sata.lpm", "med_power_with_dipm", true, ""), it("pci.runtime_pm", "auto", true, ""), it("net.eee", "on", true, ""), it("leds", "off", false, "no_switchable_leds")}},
	}
}

func (s *Source) PowerApply(_ context.Context, profile string, trial bool) error {
	m := &s.powerDemo
	m.mu.Lock()
	defer m.mu.Unlock()
	known := false
	for _, p := range mockProfiles() {
		known = known || p.Name == profile
	}
	if !known {
		return model.Errorf(model.KindNotFound, "profile %q does not exist", profile)
	}
	if !m.pending.IsZero() {
		return model.Errorf(model.KindConflict, "profile %q is still on trial: confirm or take it back first", m.profile)
	}
	m.prev, m.profile, m.appliedAt = m.profile, profile, time.Now()
	if trial {
		m.pending = time.Now().Add(5 * time.Minute)
	}
	return nil
}

func (s *Source) PowerRevert(context.Context) error {
	m := &s.powerDemo
	m.mu.Lock()
	defer m.mu.Unlock()
	m.profile, m.prev, m.pending = m.prev, "", time.Time{}
	return nil
}

func (s *Source) PowerConfirm(context.Context) error {
	m := &s.powerDemo
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pending = time.Time{}
	return nil
}

func (s *Source) PowerReset(context.Context) error {
	m := &s.powerDemo
	m.mu.Lock()
	defer m.mu.Unlock()
	m.profile, m.prev, m.pending = "", "", time.Time{}
	return nil
}

func (s *Source) PowerCalibrate(_ context.Context, watts float64) error {
	m := &s.powerDemo
	m.mu.Lock()
	defer m.mu.Unlock()
	if watts == 0 {
		m.offset, m.meter = 0, 0
		return nil
	}
	if watts < 1 || watts > 500 {
		return model.Errorf(model.KindInvalid, "the meter reading must be between 1 and 500 W")
	}
	m.offset, m.meter, m.offsetAt = round2(watts-11.4), watts, time.Now()
	return nil
}

func (s *Source) PowerSetWOL(_ context.Context, mode string) error {
	m := &s.powerDemo
	m.mu.Lock()
	defer m.mu.Unlock()
	if mode != "g" && mode != "d" {
		return model.Errorf(model.KindInvalid, "mode must be g (magic packet) or d (off)")
	}
	m.wol = mode
	return nil
}

func (s *Source) PowerWake(_ context.Context, peer, mac, _ string) error {
	if peer != "" && peer != "nas2" {
		return model.Errorf(model.KindNotFound, "no peer %q in [[power.peers]]", peer)
	}
	if peer == "" {
		if _, err := power.ParseMAC(mac); err != nil {
			return model.Errorf(model.KindInvalid, "%v", err)
		}
	}
	return nil
}

func (s *Source) PowerSleepNow(_ context.Context, rq power.SleepNowRequest) error {
	if !rq.Confirm {
		return model.Errorf(model.KindInvalid, "sleeping needs an explicit confirmation")
	}
	if !rq.Force {
		return model.Errorf(model.KindConflict, "prevented by vm homeassistant running; prevented by login alice session")
	}
	m := &s.powerDemo
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lastSleep = &power.LastSleep{Time: time.Now().Unix(), Result: "dry_run", Mode: rq.Mode, Detail: "demo: nothing is put to sleep"}
	return nil
}

func (s *Source) PowerSleepSchedule(_ context.Context, mode, cal, wake, label string) (model.EnergySchedule, error) {
	if mode != "suspend" && mode != "poweroff" {
		return model.EnergySchedule{}, model.Errorf(model.KindInvalid, "mode must be suspend or poweroff")
	}
	m := &s.powerDemo
	m.mu.Lock()
	defer m.mu.Unlock()
	sc := model.EnergySchedule{ID: "5c1e0a", Action: "sleep", Calendar: cal, Label: label, Mode: mode, Wake: wake, Timer: "nasportal-power-5c1e0a.timer", Active: "active",
		Next: time.Now().Add(6 * time.Hour).Unix()}
	m.sleepSch = append(m.sleepSch, sc)
	return sc, nil
}
