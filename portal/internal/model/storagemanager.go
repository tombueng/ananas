package model

// Storage assistant 2: disk manager, new volume, disk replacement and
// reduction to one disk (docs/admin/storage-assistant.md). Plans reuse
// StoragePlan; everything here is read-only data.

// Disk manager roles and lock reasons (codes are translated by the UI).
//
//	Role: system (root file system), volume (device of the data volume),
//	      mounted, holder (open container or logical volume on top),
//	      signed (has a signature or partition table), free (nothing on it)
//	Lock reasons: system, in_volume, mounted, swap, holder_active, read_only,
//	      no_serial, not_a_disk, volume_unreadable
const (
	DiskRoleSystem  = "system"
	DiskRoleVolume  = "volume"
	DiskRoleMounted = "mounted"
	DiskRoleHolder  = "holder"
	DiskRoleSigned  = "signed"
	DiskRoleFree    = "free"
)

// DiskNode is one block device of the lsblk tree.
type DiskNode struct {
	Path       string     `json:"path"`
	Type       string     `json:"type"` // disk, loop, part, crypt, lvm, raid1, ...
	Size       uint64     `json:"size"`
	Model      string     `json:"model,omitempty"`
	Serial     string     `json:"serial,omitempty"`
	Transport  string     `json:"transport,omitempty"`
	FSType     string     `json:"fstype,omitempty"`
	Label      string     `json:"label,omitempty"`
	UUID       string     `json:"uuid,omitempty"`
	PartLabel  string     `json:"part_label,omitempty"`
	PartTable  string     `json:"part_table,omitempty"` // gpt, dos
	Used       uint64     `json:"used"`                 // bytes used in the file system (0 = unknown)
	Mounts     []string   `json:"mounts"`
	Signatures []string   `json:"signatures"` // file system, LUKS, RAID, partition table codes
	Children   []DiskNode `json:"children,omitempty"`
}

// ManagedDisk is a whole disk with its verdict.
type ManagedDisk struct {
	DiskNode
	Role        string   `json:"role"`
	Locked      bool     `json:"locked"`
	LockReasons []string `json:"lock_reasons"`
	// Actions: wipe, gpt, partition (empty while locked)
	Actions []string `json:"actions"`
	// Fresh: nothing on it, usable for a new volume
	Fresh bool `json:"fresh"`
	// NewVolume: fresh and allowed for a new volume (transport, serial)
	NewVolume   bool     `json:"new_volume"`
	FreshReason []string `json:"fresh_reasons,omitempty"`
}

// DiskManager is the answer of GET /api/storage-assistant/disks.
type DiskManager struct {
	Enabled bool          `json:"enabled"`
	Checked int64         `json:"checked"`
	Error   string        `json:"error,omitempty"`
	Disks   []ManagedDisk `json:"disks"`
}

// Signature is one signature wipefs found (read only, `wipefs --no-act --json`).
type Signature struct {
	Device string `json:"device"`
	Offset string `json:"offset"`
	Type   string `json:"type"`
	UUID   string `json:"uuid,omitempty"`
	Label  string `json:"label,omitempty"`
}

// PlanDisk is one disk of a multi-disk plan.
type PlanDisk struct {
	Device string `json:"device"`
	Serial string `json:"serial"`
	Model  string `json:"model"`
	Size   uint64 `json:"size"`
}

// PlanProposal is a line for /etc/fstab or /etc/crypttab. The portal never
// writes it; it only shows (and, after a job, prints) the checked line.
type PlanProposal struct {
	Kind string `json:"kind"` // fstab, crypttab
	Line string `json:"line"`
	// Placeholder: the line still contains <uuid>, the real value is known after the job
	Placeholder bool `json:"placeholder"`
}
