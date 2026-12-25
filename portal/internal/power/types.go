// Package power is the energy control centre: measuring (RAPL) and estimating
// the power draw, attributing it to containers, VMs and services, reading the
// state of the disks without waking them, energy profiles with roll-back,
// sleep with a wake-up alarm and the checks before it, and Wake-on-LAN.
//
// Reading works without root except the RAPL counters and the disk state (smartctl).
// Changes go only through Engine methods called by the root helper (or
// `nasportal power …` as root); nothing here runs a shell.
//
// Every number says where it comes from: "measured" = a counter of this device (RAPL),
// "model" = datasheet values from the configuration, "estimate" = shares derived from
// CPU time. Nothing is a wall-socket measurement unless the user calibrated it.
package power

// Status is the answer of GET /api/power and the content of the status file.
type Status struct {
	Version      int           `json:"version"`
	Time         int64         `json:"time"`
	Enabled      bool          `json:"enabled"`       // [power] enabled: changes allowed
	SleepEnabled bool          `json:"sleep_enabled"` // [power.sleep] enabled
	TrialMinutes int           `json:"trial_minutes"` // how long a profile stays on trial
	Device       string        `json:"device"`        // "ds218plus", "ds213j" or "generic"
	Measurement  Measurement   `json:"measurement"`
	Estimate     Estimate      `json:"estimate"`
	Consumers    []Consumer    `json:"consumers"`
	Disks        []DiskState   `json:"disks"`
	Cost         Cost          `json:"cost"`
	Profile      ProfileState  `json:"profile"`
	Profiles     []ProfileInfo `json:"profiles"`
	Capabilities []Capability  `json:"capabilities"`
	Sleep        SleepStatus   `json:"sleep"`
	WOL          WOLStatus     `json:"wol"`
	Peers        []PeerState   `json:"peers"`
	Hints        []Hint        `json:"hints"`
	Pulse        PulseSummary  `json:"pulse"`
	Errors       []string      `json:"errors,omitempty"`
}

// Measurement is what the device itself reports.
type Measurement struct {
	// Source: "rapl" (energy counters of the processor), "model" (no counter on this device).
	Source        string  `json:"source"`
	Valid         bool    `json:"valid"`          // a delta between two samples exists
	WindowSeconds float64 `json:"window_seconds"` // length of that delta
	PackageWatts  float64 `json:"package_watts"`
	CoreWatts     float64 `json:"core_watts"`
	UncoreWatts   float64 `json:"uncore_watts"`
	DRAMWatts     float64 `json:"dram_watts"`
	CPUPercent    float64 `json:"cpu_percent"` // busy share of all CPUs, 0-100
	CPUs          int     `json:"cpus"`
	NetKBps       float64 `json:"net_kbps"` // traffic of the physical port(s), KiB/s both directions
}

// Estimate is the power of the whole device (wall socket), modelled.
type Estimate struct {
	TotalWatts   float64 `json:"total_watts"`
	DCWatts      float64 `json:"dc_watts"`
	Parts        []Part  `json:"parts"`
	Basis        string  `json:"basis"` // "rapl+model" or "model"
	OffsetWatts  float64 `json:"offset_watts"`
	Calibrated   bool    `json:"calibrated"`
	CalibratedAt int64   `json:"calibrated_at,omitempty"`
	CalibratedTo float64 `json:"calibrated_to_watts,omitempty"`
	MeterWatts   float64 `json:"meter_idle_watts,omitempty"` // [power.model] measured_idle_watts
	MeterNotice  string  `json:"meter_notice,omitempty"`
	// Accuracy is a plain statement for the page: how far to trust the total.
	Accuracy string `json:"accuracy"` // "calibrated", "rapl_model", "model"
}

// Part is one line of the sum. Source: measured, model, config.
type Part struct {
	ID     string  `json:"id"` // soc, dram, board, disk:<name>, fan, psu_loss, offset
	Watts  float64 `json:"watts"`
	Source string  `json:"source"`
}

// Consumer is the estimated share of one container, VM or service. Watts is
// the SoC dynamic power split by CPU time; it is an estimate, never a measurement.
type Consumer struct {
	ID         string  `json:"id"`   // docker:<name>, vm:<name>, service:<unit>, system
	Kind       string  `json:"kind"` // docker, vm, service, system, idle
	Name       string  `json:"name"`
	Group      string  `json:"group,omitempty"` // compose project of a container
	CPUPercent float64 `json:"cpu_percent"`     // 100 = one full CPU
	Watts      float64 `json:"watts"`
	Share      float64 `json:"share"` // percent of the SoC power
}

// DiskState is read without waking the disk.
type DiskState struct {
	Name       string  `json:"name"` // sda
	Model      string  `json:"model,omitempty"`
	Rotational bool    `json:"rotational"`
	Transport  string  `json:"transport"` // ata, usb, nvme, other
	State      string  `json:"state"`     // active, standby, sleep, unknown, skipped
	Reason     string  `json:"reason,omitempty"`
	Watts      float64 `json:"watts"` // modelled
	// SinceChange: seconds since the state was first seen (this process).
	SinceChange int64 `json:"since_change,omitempty"`
	// StandbySeconds24h: how long it was in standby during the last 24 h (as sampled).
	StandbySeconds24h int64 `json:"standby_seconds_24h,omitempty"`
}

// Cost: money and CO2 from the current power and the recorded energy.
type Cost struct {
	Currency   string  `json:"currency"`
	PriceKWh   float64 `json:"price_kwh"`
	PerHour    float64 `json:"per_hour"`
	PerDay     float64 `json:"per_day"`
	PerMonth   float64 `json:"per_month"`
	PerYear    float64 `json:"per_year"`
	KWhDay     float64 `json:"kwh_day"`
	KWhYear    float64 `json:"kwh_year"`
	CO2KgYear  float64 `json:"co2_kg_year,omitempty"`
	CO2Grams   int     `json:"co2_grams_per_kwh,omitempty"`
	Basis      string  `json:"basis"` // "current power extrapolated"
	TodayKWh   float64 `json:"today_kwh"`
	TodayCost  float64 `json:"today_cost"`
	TodayHours float64 `json:"today_hours"` // how much of today has been recorded
}

// ProfileInfo describes one selectable profile and what it would change here.
type ProfileInfo struct {
	Name     string        `json:"name"`
	Label    string        `json:"label"`
	Builtin  bool          `json:"builtin"`
	Settings []ProfileItem `json:"settings"`
}

// ProfileItem is one setting of a profile and whether this device supports it.
type ProfileItem struct {
	Knob      string `json:"knob"`
	Value     string `json:"value"`
	Supported bool   `json:"supported"`
	Reason    string `json:"reason,omitempty"`
}

// ProfileState: what was applied last and what is live now.
type ProfileState struct {
	Active       string        `json:"active,omitempty"`
	AppliedAt    int64         `json:"applied_at,omitempty"`
	Pending      bool          `json:"pending"` // trial: will be taken back
	PendingUntil int64         `json:"pending_until,omitempty"`
	Drift        []string      `json:"drift,omitempty"` // knobs whose live value differs from the profile
	Applied      []AppliedItem `json:"applied,omitempty"`
	CanRevert    bool          `json:"can_revert"`
}

// AppliedItem is one setting that was written, with the value before.
type AppliedItem struct {
	Knob   string `json:"knob"`
	Target string `json:"target,omitempty"`
	Old    string `json:"old"`
	New    string `json:"new"`
}

// Capability is what this device can do for one knob.
type Capability struct {
	Knob      string   `json:"knob"`
	Supported bool     `json:"supported"`
	Reason    string   `json:"reason,omitempty"`
	Current   string   `json:"current,omitempty"`
	Options   []string `json:"options,omitempty"`
	// Verified: "read" = only detected by reading; the write path was not
	// exercised on this device by the developers (always the case here).
	Verified string `json:"verified"`
}

// SleepStatus: can this device sleep, and what would prevent it right now.
type SleepStatus struct {
	Enabled     bool       `json:"enabled"`
	Mode        string     `json:"mode"`
	CanSuspend  bool       `json:"can_suspend"`
	SuspendNote string     `json:"suspend_note,omitempty"`
	RTCWake     bool       `json:"rtc_wake"`
	RTCName     string     `json:"rtc_name,omitempty"`
	WakeAlarm   int64      `json:"wake_alarm,omitempty"` // epoch of the alarm set now, 0 = none
	Blockers    []Blocker  `json:"blockers"`
	WouldSleep  bool       `json:"would_sleep"` // true: nothing prevents it now
	Schedules   []string   `json:"schedules,omitempty"`
	PostWake    []string   `json:"post_wake_units,omitempty"`
	Conflicts   []string   `json:"conflicts,omitempty"`
	LastResult  *LastSleep `json:"last,omitempty"`
}

// LastSleep is the outcome of the last scheduled or manual sleep attempt.
type LastSleep struct {
	Time     int64     `json:"time"`
	Result   string    `json:"result"` // slept, prevented, skipped, error, dry_run
	Mode     string    `json:"mode"`
	Detail   string    `json:"detail,omitempty"`
	Blockers []Blocker `json:"blockers,omitempty"`
	WokeAt   int64     `json:"woke_at,omitempty"`
}

// Blocker is one reason why sleeping would be prevented right now.
type Blocker struct {
	Kind   string `json:"kind"` // process, smb, login, vm, ups, network, inhibitor, keep_awake, job, rtc, mode
	Name   string `json:"name,omitempty"`
	Reason string `json:"reason"`
	Hard   bool   `json:"hard"` // cannot be overridden by "force"
}

// WOLStatus: Wake-on-LAN of this device (so another device can wake it).
type WOLStatus struct {
	Interface string `json:"interface,omitempty"`
	Supported string `json:"supported,omitempty"` // letters from ethtool, "pumbg"
	Current   string `json:"current,omitempty"`   // letters now, "g" = magic packet
	Magic     bool   `json:"magic"`
	MAC       string `json:"mac,omitempty"`
	Note      string `json:"note,omitempty"`
}

// PeerState is one WoL target of [[power.peers]].
type PeerState struct {
	Name      string `json:"name"`
	MAC       string `json:"mac"`
	Host      string `json:"host,omitempty"`
	Reachable *bool  `json:"reachable,omitempty"`
}

// Hint is a hint or saving tip. Level: info, warn.
type Hint struct {
	ID     string            `json:"id"`
	Level  string            `json:"level"`
	Params map[string]string `json:"params,omitempty"`
}

// PulseSummary is what nasmelder needs (also part of the status file).
type PulseSummary struct {
	ProfileMismatch  bool    `json:"profile_mismatch"`   // an applied profile does not hold any more
	DiskNeverStandby bool    `json:"disk_never_standby"` // a spinning disk was not in standby for 7 days although standby is wanted
	SleepPrevented   bool    `json:"sleep_prevented"`    // sleep is scheduled and something prevents it
	AboveBase        bool    `json:"above_base"`         // power clearly above the usual
	BaselineWatts    float64 `json:"baseline_watts,omitempty"`
	WantedStandby    bool    `json:"wanted_standby"`
}
