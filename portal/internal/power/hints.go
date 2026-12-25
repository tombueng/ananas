package power

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// pulse summarises what nasmelder checks. Called with e.mu held.
func (e *Engine) pulse(st *Status, now time.Time) PulseSummary {
	p := PulseSummary{ProfileMismatch: len(st.Profile.Drift) > 0}
	prof := e.Profiles()[st.Profile.Active]
	if prof.StandbyMinutes != nil && *prof.StandbyMinutes > 0 {
		p.WantedStandby = true
		for _, d := range st.Disks {
			if !d.Rotational || d.Transport != "ata" {
				continue
			}
			if h := e.usage.Disks[d.Name]; h != nil && now.Unix()-h.FirstSeen >= 7*86400 && (h.LastStandby == 0 || now.Unix()-h.LastStandby >= 7*86400) {
				p.DiskNeverStandby = true
			}
		}
	}
	if l := st.Sleep.LastResult; l != nil && l.Result == "prevented" && now.Unix()-l.Time < 36*3600 {
		p.SleepPrevented = true
	}
	if base, ok := e.usage.baseline(); ok {
		p.BaselineWatts = round2(base)
		cur, ok1 := e.usage.hourAvg(hourOf(now))
		prev, ok2 := e.usage.hourAvg(hourOf(now) - 1)
		thr := func(v float64) bool { return v > base*1.6 && v > base+3 }
		if ok1 && ok2 && thr(cur) && thr(prev) {
			p.AboveBase = true
		}
	}
	return p
}

// noCPUIdle: the kernel has no CPU idle driver ("none"), so the processor stays in its
// shallowest idle state; deeper states are the biggest saving of an idle x86 processor.
func (e *Engine) noCPUIdle() bool {
	b, err := os.ReadFile(filepath.Join(e.root(), "sys/devices/system/cpu/cpuidle/current_driver"))
	return err == nil && strings.TrimSpace(string(b)) == "none"
}

func f1(v float64) string { return fmt.Sprintf("%.1f", v) }

// hints are the saving tips and warnings. The text is in the front end; here
// only ids and numbers.
func (e *Engine) hints(st *Status, p Params) []Hint {
	var h []Hint
	add := func(id, level string, kv ...string) {
		m := map[string]string{}
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		h = append(h, Hint{ID: id, Level: level, Params: m})
	}
	cap := map[string]Capability{}
	for _, c := range st.Capabilities {
		cap[c.Knob] = c
	}
	if !e.Cfg.Enabled {
		add("control_off", "info")
	}
	if e.noCPUIdle() {
		add("no_cpuidle", "info")
	}
	if st.Measurement.Source == "model" {
		add("no_rapl", "info")
	}
	if !st.Estimate.Calibrated {
		add("uncalibrated", "info")
	}
	if st.Profile.Pending {
		add("profile_trial", "warn")
	}
	if len(st.Profile.Drift) > 0 {
		add("profile_drift", "warn")
	}
	spinning := 0
	for _, d := range st.Disks {
		if d.Rotational && d.Transport == "ata" {
			spinning++
		}
	}
	if spinning == 0 && len(st.Disks) > 0 {
		add("ssd_only", "info")
	}
	if spinning > 0 && st.Profile.Active != "balanced" && st.Profile.Active != "saving" && cap[KnobStandby].Supported {
		saved := float64(spinning) * (p.HDDActive - p.HDDStandby)
		add("hdd_standby", "info", "disks", fmt.Sprint(spinning), "watts", f1(saved))
	}
	if g := cap[KnobGovernor]; g.Supported && g.Current == "performance" && st.Measurement.CPUPercent < 15 && st.Measurement.Valid {
		add("governor_performance", "info")
	}
	if c := cap[KnobEEE]; c.Supported && c.Current == "off" {
		add("eee_off", "info")
	}
	if st.WOL.Interface != "" && !st.WOL.Magic && st.WOL.Note == "" && (len(e.Cfg.Peers) > 0 || e.Cfg.Sleep.Enabled) {
		add("wol_off", "warn")
	}
	if st.Sleep.Enabled && !st.Sleep.CanSuspend && e.Cfg.Sleep.Mode == "suspend" {
		add("no_suspend", "warn")
	}
	if !st.Sleep.Enabled && st.Sleep.CanSuspend {
		add("sleep_possible", "info")
	}
	if len(st.Sleep.Blockers) > 0 && st.Sleep.Enabled {
		add("sleep_blocked", "info", "n", fmt.Sprint(len(st.Sleep.Blockers)))
	}
	if st.Pulse.AboveBase {
		add("above_base", "warn", "base", f1(st.Pulse.BaselineWatts))
	}
	if st.Pulse.DiskNeverStandby {
		add("disk_never_standby", "warn")
	}
	if e.Cfg.Model.MeasuredIdleWatts > 0 && st.Estimate.Basis != "" {
		add("meter_vs_estimate", "info", "meter", f1(e.Cfg.Model.MeasuredIdleWatts), "estimate", f1(st.Estimate.TotalWatts))
	}
	return h
}
