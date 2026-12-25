package model

// Btrfs quotas (qgroups) per share and per home subvolume.

// QuotaMount is one btrfs file system that holds a share or home folder.
type QuotaMount struct {
	Mount   string `json:"mount"`
	Enabled bool   `json:"enabled"` // `btrfs quota status`: quotas are on
	Rescan  bool   `json:"rescan"`  // a rescan is running, numbers are incomplete
	Error   string `json:"error,omitempty"`
}

// QuotaTarget is one share or home folder with its usage and limit.
// State: "ok", "warn" (at or above the warning threshold), "full" (limit
// reached), "nolimit" (quotas on, no limit set) or "unavailable" (see Reason).
type QuotaTarget struct {
	ID        string `json:"id"`   // "share:<name>" or "home:<user>"
	Kind      string `json:"kind"` // "share", "home" or "tenant"
	Name      string `json:"name"`
	Path      string `json:"path"`
	Mount     string `json:"mount,omitempty"`
	Subvolume bool   `json:"subvolume"`
	State     string `json:"state"`
	// Reason when State is "unavailable": "not_btrfs", "not_subvolume",
	// "quota_disabled" or "no_data".
	Reason      string  `json:"reason,omitempty"`
	Used        uint64  `json:"used"`      // referenced bytes
	Exclusive   uint64  `json:"exclusive"` // bytes only this subvolume holds
	Limit       uint64  `json:"limit"`     // 0 = no limit
	Percent     float64 `json:"percent"`   // used / limit * 100, 0 without limit
	WarnPercent int     `json:"warn_percent"`
}

// QuotaOverview is the answer of GET /api/quotas.
type QuotaOverview struct {
	Available   bool          `json:"available"`
	Error       string        `json:"error,omitempty"`
	WarnDefault int           `json:"warn_default"`
	Mounts      []QuotaMount  `json:"mounts"`
	Targets     []QuotaTarget `json:"targets"`
	// Home folders below accounts.home_base: how many exist and how many are
	// their own subvolume (only those can get a quota and are listed).
	HomesTotal  int   `json:"homes_total"`
	HomesSubvol int   `json:"homes_subvolume"`
	Checked     int64 `json:"checked"`
}

// QuotaPulse is the content of the status file for Pulse (nasmelder).
type QuotaPulse struct {
	Version     int                `json:"version"`
	Updated     int64              `json:"updated"`
	WarnDefault int                `json:"warn_default"`
	Enabled     bool               `json:"enabled"`  // quotas are on for at least one file system
	Warnings    int                `json:"warnings"` // targets in state warn or full
	Full        int                `json:"full"`
	Targets     []QuotaPulseTarget `json:"targets"`
}

// QuotaPulseTarget lists only targets that have a limit.
type QuotaPulseTarget struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Kind        string  `json:"kind"`
	Used        uint64  `json:"used"`
	Limit       uint64  `json:"limit"`
	Percent     float64 `json:"percent"`
	WarnPercent int     `json:"warn_percent"`
	State       string  `json:"state"`
}
