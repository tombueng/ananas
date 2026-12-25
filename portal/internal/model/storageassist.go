package model

// Storage assistant: second disk in bay 2, conversion of the btrfs data
// volume to RAID1 (docs/admin/storage-assistant.md).

// Stage of the conversion, derived from what the system looks like right now
// (never from a stored flag):
//
//	disabled           [storage_assistant] enabled = false
//	unavailable        the volume is not a readable btrfs
//	no_disk            single device, no usable new disk found
//	ready_to_prepare   single device, at least one usable new disk
//	ready_to_add       new disk is prepared (partition + LUKS) but not in the volume yet
//	ready_to_balance   second device is in the volume, profiles are not RAID1 yet
//	balancing          a balance is running or paused
//	done               data and metadata are RAID1 on two or more devices
const (
	StageDisabled       = "disabled"
	StageUnavailable    = "unavailable"
	StageNoDisk         = "no_disk"
	StageReadyPrepare   = "ready_to_prepare"
	StageReadyAdd       = "ready_to_add"
	StageReadyBalance   = "ready_to_balance"
	StageBalancing      = "balancing"
	StageDone           = "done"
	RaidLevelOK         = "ok"
	RaidLevelWarning    = "warning"
	RaidLevelCritical   = "critical"
	RaidLevelInfo       = "info"
	storageAssistVerKey = 1
)

// RaidProfiles lists the profiles in use per chunk type. A type has more than
// one entry while a conversion is half done.
type RaidProfiles struct {
	Data     []string `json:"data"`
	Metadata []string `json:"metadata"`
	System   []string `json:"system"`
}

// DeviceErrors is one device's `btrfs device stats`.
type DeviceErrors struct {
	WriteIO    uint64 `json:"write_io"`
	ReadIO     uint64 `json:"read_io"`
	Flush      uint64 `json:"flush"`
	Corruption uint64 `json:"corruption"`
	Generation uint64 `json:"generation"`
}

// Total sums all counters.
func (e DeviceErrors) Total() uint64 {
	return e.WriteIO + e.ReadIO + e.Flush + e.Corruption + e.Generation
}

// RaidDevice is one device of the btrfs volume.
type RaidDevice struct {
	ID      int          `json:"id"`
	Path    string       `json:"path"` // "<missing>" for a device that is gone
	Size    uint64       `json:"size"`
	Used    uint64       `json:"used"`
	Missing bool         `json:"missing"`
	Errors  DeviceErrors `json:"errors"`
}

// BalanceState is `btrfs balance status`.
type BalanceState struct {
	Running bool    `json:"running"`
	Paused  bool    `json:"paused"`
	Done    uint64  `json:"done"`    // chunks balanced
	Total   uint64  `json:"total"`   // "about" so many chunks
	Percent float64 `json:"percent"` // 0..100
}

// DiskCandidate is a whole disk found by lsblk, with the verdict.
type DiskCandidate struct {
	Path      string `json:"path"` // /dev/sdb
	Name      string `json:"name"`
	Model     string `json:"model"`
	Serial    string `json:"serial"`
	Transport string `json:"transport"`
	Size      uint64 `json:"size"`
	Eligible  bool   `json:"eligible"`
	// Reasons: codes why the disk is not usable: in_use, has_partitions,
	// has_filesystem, has_partition_table, mounted, removable, read_only,
	// transport, no_serial, too_small, system_disk, not_a_disk
	Reasons []string `json:"reasons,omitempty"`
}

// PreparedDisk is a disk of which the assistant already made a LUKS container.
type PreparedDisk struct {
	Device      string `json:"device"`    // /dev/sdb
	Partition   string `json:"partition"` // /dev/sdb1
	Serial      string `json:"serial"`
	Mapper      string `json:"mapper"`      // /dev/mapper/daten2
	UUID        string `json:"uuid"`        // LUKS uuid
	Open        bool   `json:"open"`        // the mapper device exists
	InCrypttab  bool   `json:"in_crypttab"` // crypttab names it with the uuid
	InVolume    bool   `json:"in_volume"`   // already a device of the btrfs volume
	Keyslots    int    `json:"keyslots"`    // 0 = not read
	CrypttabRow string `json:"crypttab_line"`
}

// BackupCheck is the state of the last Kopia backup and of the snapshots.
type BackupCheck struct {
	Known    bool    `json:"known"`
	LastOK   int64   `json:"last_ok"`
	AgeHours float64 `json:"age_hours"`
	MaxHours int     `json:"max_hours"`
	Fresh    bool    `json:"fresh"`
	Job      string  `json:"job,omitempty"` // the job that decides (oldest of the listed jobs, or the newest of all)
	// LatestSnapshot is the newest local snapshot (0 = none or unknown); information only.
	LatestSnapshot int64 `json:"latest_snapshot"`
}

// StorageAssistStatus is the answer of GET /api/storage-assistant.
type StorageAssistStatus struct {
	Enabled   bool         `json:"enabled"`
	Available bool         `json:"available"`
	Error     string       `json:"error,omitempty"`
	Checked   int64        `json:"checked"`
	Mount     string       `json:"mount"`
	UUID      string       `json:"uuid,omitempty"`
	Label     string       `json:"label,omitempty"`
	Stage     string       `json:"stage"`
	Level     string       `json:"level"` // ok, warning, critical, info
	Redundant bool         `json:"redundant"`
	Degraded  bool         `json:"degraded"`
	Missing   int          `json:"missing"`
	Used      uint64       `json:"used"` // btrfs "FS bytes used"
	Profiles  RaidProfiles `json:"profiles"`
	Devices   []RaidDevice `json:"devices"`
	Errors    uint64       `json:"errors"` // sum of all device counters
	Balance   BalanceState `json:"balance"`
	// Candidates and Prepared stay empty while the assistant is off.
	Candidates []DiskCandidate `json:"candidates"`
	Prepared   *PreparedDisk   `json:"prepared,omitempty"`
	Backup     *BackupCheck    `json:"backup,omitempty"`
	// Job is the running or last balance job of this process ("" = none).
	Job string `json:"job,omitempty"`
}

// PlanFinding is one check result of a plan. Code is stable and translated by
// the UI; Detail carries values for the text (English, also fine for logs).
type PlanFinding struct {
	Code   string `json:"code"`
	Detail string `json:"detail,omitempty"`
}

// PlanStep is one step of the dry run.
type PlanStep struct {
	ID          string   `json:"id"` // partition, luks_format, luks_open, keyslot, crypttab, device_add, balance; assistant 2: wipe, gpt, new_partition, mkfs, mount, replace, resize, convert, device_remove, fstab, ...
	Commands    []string `json:"commands"`
	Destructive bool     `json:"destructive"`
	// Manual: the portal never does this step; the administrator does.
	Manual bool `json:"manual"`
	Done   bool `json:"done"`
}

// StoragePlan is the dry run for one disk: nothing has been changed.
type StoragePlan struct {
	Device            string        `json:"device"`
	Serial            string        `json:"serial"`
	Model             string        `json:"model"`
	Size              uint64        `json:"size"`
	Allowed           bool          `json:"allowed"` // no blocker
	Blockers          []PlanFinding `json:"blockers"`
	Warnings          []PlanFinding `json:"warnings"`
	Confirm           string        `json:"confirm"` // the text an administrator must type: "<device> <serial>"
	Steps             []PlanStep    `json:"steps"`
	Backup            BackupCheck   `json:"backup"`
	NeedBackupConfirm bool          `json:"need_backup_confirm"`
	SMART             *SMART        `json:"smart,omitempty"`
	// Assistant 2 (disk manager, new volume, replace, shrink); empty for the RAID1 plan.
	Op         string         `json:"op,omitempty"` // wipe, gpt, partition, volume, replace, shrink
	Devices    []PlanDisk     `json:"devices,omitempty"`
	Signatures []Signature    `json:"signatures,omitempty"`
	Proposals  []PlanProposal `json:"proposals,omitempty"`
	Profile    string         `json:"profile,omitempty"`
	Mount      string         `json:"mount,omitempty"`
}

// RaidPulse is the content of the status file for Pulse (nasmelder).
type RaidPulse struct {
	Version   int          `json:"version"`
	Updated   int64        `json:"updated"`
	Enabled   bool         `json:"enabled"`
	Level     string       `json:"level"` // ok, warning, critical
	Stage     string       `json:"stage"`
	Redundant bool         `json:"redundant"`
	Degraded  bool         `json:"degraded"`
	Missing   int          `json:"missing"`
	Devices   int          `json:"devices"`
	Errors    uint64       `json:"errors"`
	Balancing bool         `json:"balancing"`
	Profiles  RaidProfiles `json:"profiles"`
	Message   string       `json:"message"`
}

// StorageAssistVersion is the version of the status file.
const StorageAssistVersion = storageAssistVerKey
