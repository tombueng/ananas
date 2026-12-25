package priv

// Storage assistant 2 (package storageassist): disk manager, new volume,
// disk replacement of a degraded RAID1 and reduction to fewer disks. Helper
// operations:
//
//	storage_manager.disks           read: all disks with partitions, signatures, locks
//	storage_manager.disk_plan       read: dry run of wipe / gpt / partition
//	storage_manager.disk_op         wipefs / new GPT / new partition (typed "<device> <serial>")
//	storage_manager.volume_plan     read: dry run of a new volume
//	storage_manager.volume_create   job: partitions, LUKS2, mkfs.btrfs, mount
//	storage_manager.replace_plan    read: dry run of btrfs replace for a degraded volume
//	storage_manager.replace_prepare partition + LUKS2 container of the new disk
//	storage_manager.replace         job: btrfs replace start
//	storage_manager.shrink_plan     read: dry run of the reduction
//	storage_manager.shrink          job: balance convert, device remove
//
// Cancelling a job is storage_assist.cancel. Everything except the plans is refused unless
// [storage_assistant] enabled = true, is audited and re-checked against a fresh lsblk and
// btrfs reading. No argument reaches a shell.

import (
	"context"

	"nasportal/internal/model"
	"nasportal/internal/storageassist"
)

// StorageOpArgs carries the parameters of all operations above (unused ones stay empty).
type StorageOpArgs struct {
	Op            string   `json:"op,omitempty"` // wipe, gpt, partition
	Device        string   `json:"device,omitempty"`
	SizeMiB       uint64   `json:"size_mib,omitempty"`
	PartType      string   `json:"part_type,omitempty"` // linux, luks, efi, swap
	Name          string   `json:"name,omitempty"`
	Profile       string   `json:"profile,omitempty"` // single, raid1, raid10
	Devices       []string `json:"devices,omitempty"`
	Encrypt       bool     `json:"encrypt,omitempty"`
	Label         string   `json:"label,omitempty"`
	Mount         string   `json:"mount,omitempty"`
	DevID         int      `json:"devid,omitempty"`
	Remove        string   `json:"remove,omitempty"`
	Confirm       string   `json:"confirm,omitempty"`
	ConfirmBackup bool     `json:"confirm_backup,omitempty"`
}

// StorageManagerBackend is implemented by the helper client, the root helper
// and the demo source.
type StorageManagerBackend interface {
	StorageDisks(ctx context.Context) (model.DiskManager, error)
	StorageDiskPlan(ctx context.Context, a StorageOpArgs) (model.StoragePlan, error)
	StorageDiskOp(ctx context.Context, a StorageOpArgs) error
	StorageVolumePlan(ctx context.Context, a StorageOpArgs) (model.StoragePlan, error)
	StorageVolumeCreate(ctx context.Context, a StorageOpArgs) (model.JobRef, error)
	StorageReplacePlan(ctx context.Context, a StorageOpArgs) (model.StoragePlan, error)
	StorageReplacePrepare(ctx context.Context, a StorageOpArgs) error
	StorageReplace(ctx context.Context, a StorageOpArgs) (model.JobRef, error)
	StorageShrinkPlan(ctx context.Context, a StorageOpArgs) (model.StoragePlan, error)
	StorageShrink(ctx context.Context, a StorageOpArgs) (model.JobRef, error)
}

var (
	_ StorageManagerBackend = (*Direct)(nil)
	_ StorageManagerBackend = Client{}
)

// StorageJobLock is the job lock of all jobs of the storage assistant 2
// (one at a time; the RAID1 balance has its own lock and is checked by the plans).
const StorageJobLock = "storage-op"

// DiskParams and VolumeParams convert the wire arguments.
func (a StorageOpArgs) DiskParams() storageassist.DiskOpParams {
	return storageassist.DiskOpParams{SizeMiB: a.SizeMiB, Type: a.PartType, Name: a.Name}
}

func (a StorageOpArgs) VolumeParams() storageassist.VolumeParams {
	return storageassist.VolumeParams{Profile: a.Profile, Devices: a.Devices, Encrypt: a.Encrypt, Label: a.Label, Mount: a.Mount}
}

func (d *Direct) StorageDisks(ctx context.Context) (model.DiskManager, error) {
	return d.storageAssist().Disks(ctx)
}

func (d *Direct) StorageDiskPlan(ctx context.Context, a StorageOpArgs) (model.StoragePlan, error) {
	return d.storageAssist().DiskPlan(ctx, a.Op, a.Device, a.DiskParams())
}

func (d *Direct) StorageDiskOp(ctx context.Context, a StorageOpArgs) error {
	return d.storageAssist().DiskOp(ctx, a.Op, a.Device, a.Confirm, a.DiskParams())
}

func (d *Direct) StorageVolumePlan(ctx context.Context, a StorageOpArgs) (model.StoragePlan, error) {
	return d.storageAssist().VolumePlan(ctx, a.VolumeParams())
}

func (d *Direct) StorageVolumeCreate(ctx context.Context, a StorageOpArgs) (model.JobRef, error) {
	run, err := d.storageAssist().VolumeRunner(ctx, a.VolumeParams(), a.Confirm)
	if err != nil {
		return model.JobRef{}, err
	}
	return d.startJob(ctx, "storage-volume", storageassist.VolumeJobTitle, StorageJobLock, run, a.Label)
}

func (d *Direct) StorageReplacePlan(ctx context.Context, a StorageOpArgs) (model.StoragePlan, error) {
	return d.storageAssist().ReplacePlan(ctx, a.Device, a.DevID)
}

func (d *Direct) StorageReplacePrepare(ctx context.Context, a StorageOpArgs) error {
	return d.storageAssist().ReplacePrepare(ctx, a.Device, a.Confirm)
}

func (d *Direct) StorageReplace(ctx context.Context, a StorageOpArgs) (model.JobRef, error) {
	run, err := d.storageAssist().ReplaceRunner(ctx, a.Device, a.DevID, a.Confirm, a.ConfirmBackup)
	if err != nil {
		return model.JobRef{}, err
	}
	return d.startJob(ctx, "storage-replace", storageassist.ReplaceJobTitle, StorageJobLock, run, a.Device)
}

func (d *Direct) StorageShrinkPlan(ctx context.Context, a StorageOpArgs) (model.StoragePlan, error) {
	return d.storageAssist().ShrinkPlan(ctx, a.Remove)
}

func (d *Direct) StorageShrink(ctx context.Context, a StorageOpArgs) (model.JobRef, error) {
	run, err := d.storageAssist().ShrinkRunner(ctx, a.Remove, a.Confirm, a.ConfirmBackup)
	if err != nil {
		return model.JobRef{}, err
	}
	return d.startJob(ctx, "storage-shrink", storageassist.ShrinkJobTitle, StorageJobLock, run, a.Remove)
}

func init() {
	args := func(a Args) StorageOpArgs {
		if a.StorageManager == nil {
			return StorageOpArgs{}
		}
		return *a.StorageManager
	}
	type fn = func(ctx context.Context, b Backend, a Args) (any, error)
	reg := func(name string, mutating bool, f fn) { adminOps["storage_manager."+name] = opDef{mutating, f} }
	reg("disks", false, func(ctx context.Context, b Backend, a Args) (any, error) { return b.StorageDisks(ctx) })
	reg("disk_plan", false, func(ctx context.Context, b Backend, a Args) (any, error) { return b.StorageDiskPlan(ctx, args(a)) })
	reg("disk_op", true, func(ctx context.Context, b Backend, a Args) (any, error) { return none(b.StorageDiskOp(ctx, args(a))) })
	reg("volume_plan", false, func(ctx context.Context, b Backend, a Args) (any, error) { return b.StorageVolumePlan(ctx, args(a)) })
	reg("volume_create", true, func(ctx context.Context, b Backend, a Args) (any, error) { return b.StorageVolumeCreate(ctx, args(a)) })
	reg("replace_plan", false, func(ctx context.Context, b Backend, a Args) (any, error) { return b.StorageReplacePlan(ctx, args(a)) })
	reg("replace_prepare", true, func(ctx context.Context, b Backend, a Args) (any, error) {
		return none(b.StorageReplacePrepare(ctx, args(a)))
	})
	reg("replace", true, func(ctx context.Context, b Backend, a Args) (any, error) { return b.StorageReplace(ctx, args(a)) })
	reg("shrink_plan", false, func(ctx context.Context, b Backend, a Args) (any, error) { return b.StorageShrinkPlan(ctx, args(a)) })
	reg("shrink", true, func(ctx context.Context, b Backend, a Args) (any, error) { return b.StorageShrink(ctx, args(a)) })
}

func (c Client) sm(a StorageOpArgs) Args { return Args{StorageManager: &a} }

func (c Client) StorageDisks(ctx context.Context) (model.DiskManager, error) {
	return callT[model.DiskManager](c, ctx, "storage_manager.disks", nil)
}

func (c Client) StorageDiskPlan(ctx context.Context, a StorageOpArgs) (model.StoragePlan, error) {
	return callT[model.StoragePlan](c, ctx, "storage_manager.disk_plan", c.sm(a))
}

func (c Client) StorageDiskOp(ctx context.Context, a StorageOpArgs) error {
	return c.call(ctx, "storage_manager.disk_op", c.sm(a), nil)
}

func (c Client) StorageVolumePlan(ctx context.Context, a StorageOpArgs) (model.StoragePlan, error) {
	return callT[model.StoragePlan](c, ctx, "storage_manager.volume_plan", c.sm(a))
}

func (c Client) StorageVolumeCreate(ctx context.Context, a StorageOpArgs) (model.JobRef, error) {
	return callT[model.JobRef](c, ctx, "storage_manager.volume_create", c.sm(a))
}

func (c Client) StorageReplacePlan(ctx context.Context, a StorageOpArgs) (model.StoragePlan, error) {
	return callT[model.StoragePlan](c, ctx, "storage_manager.replace_plan", c.sm(a))
}

func (c Client) StorageReplacePrepare(ctx context.Context, a StorageOpArgs) error {
	return c.call(ctx, "storage_manager.replace_prepare", c.sm(a), nil)
}

func (c Client) StorageReplace(ctx context.Context, a StorageOpArgs) (model.JobRef, error) {
	return callT[model.JobRef](c, ctx, "storage_manager.replace", c.sm(a))
}

func (c Client) StorageShrinkPlan(ctx context.Context, a StorageOpArgs) (model.StoragePlan, error) {
	return callT[model.StoragePlan](c, ctx, "storage_manager.shrink_plan", c.sm(a))
}

func (c Client) StorageShrink(ctx context.Context, a StorageOpArgs) (model.JobRef, error) {
	return callT[model.JobRef](c, ctx, "storage_manager.shrink", c.sm(a))
}
