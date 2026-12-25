package mock

// Demo of storage assistant 2: the real storageassist.Manager runs against the simulated
// system of storageassist.go (one data volume on one disk, one blank disk).
// No real program is started.

import (
	"context"

	"nasportal/internal/model"
	"nasportal/internal/priv"
)

var _ priv.StorageManagerBackend = (*Source)(nil)

func (s *Source) StorageDisks(ctx context.Context) (model.DiskManager, error) {
	return s.saMgr().Disks(ctx)
}

func (s *Source) StorageDiskPlan(ctx context.Context, a priv.StorageOpArgs) (model.StoragePlan, error) {
	return s.saMgr().DiskPlan(ctx, a.Op, a.Device, a.DiskParams())
}

func (s *Source) StorageDiskOp(ctx context.Context, a priv.StorageOpArgs) (err error) {
	defer func() { s.audit(ctx, "storage_manager.disk_op", opParams(a), err, "") }()
	return s.saMgr().DiskOp(ctx, a.Op, a.Device, a.Confirm, a.DiskParams())
}

func (s *Source) StorageVolumePlan(ctx context.Context, a priv.StorageOpArgs) (model.StoragePlan, error) {
	return s.saMgr().VolumePlan(ctx, a.VolumeParams())
}

func (s *Source) StorageVolumeCreate(ctx context.Context, a priv.StorageOpArgs) (ref model.JobRef, err error) {
	defer func() { s.audit(ctx, "storage_manager.volume_create", opParams(a), err, ref.Job) }()
	run, err := s.saMgr().VolumeRunner(ctx, a.VolumeParams(), a.Confirm)
	if err != nil {
		return model.JobRef{}, err
	}
	return s.start(ctx, "storage-volume", "Create btrfs volume", priv.StorageJobLock, run, a.Label)
}

func (s *Source) StorageReplacePlan(ctx context.Context, a priv.StorageOpArgs) (model.StoragePlan, error) {
	return s.saMgr().ReplacePlan(ctx, a.Device, a.DevID)
}

func (s *Source) StorageReplacePrepare(ctx context.Context, a priv.StorageOpArgs) (err error) {
	defer func() { s.audit(ctx, "storage_manager.replace_prepare", opParams(a), err, "") }()
	return s.saMgr().ReplacePrepare(ctx, a.Device, a.Confirm)
}

func (s *Source) StorageReplace(ctx context.Context, a priv.StorageOpArgs) (ref model.JobRef, err error) {
	defer func() { s.audit(ctx, "storage_manager.replace", opParams(a), err, ref.Job) }()
	run, err := s.saMgr().ReplaceRunner(ctx, a.Device, a.DevID, a.Confirm, a.ConfirmBackup)
	if err != nil {
		return model.JobRef{}, err
	}
	return s.start(ctx, "storage-replace", "Replace btrfs device", priv.StorageJobLock, run, a.Device)
}

func (s *Source) StorageShrinkPlan(ctx context.Context, a priv.StorageOpArgs) (model.StoragePlan, error) {
	return s.saMgr().ShrinkPlan(ctx, a.Remove)
}

func (s *Source) StorageShrink(ctx context.Context, a priv.StorageOpArgs) (ref model.JobRef, err error) {
	defer func() { s.audit(ctx, "storage_manager.shrink", opParams(a), err, ref.Job) }()
	run, err := s.saMgr().ShrinkRunner(ctx, a.Remove, a.Confirm, a.ConfirmBackup)
	if err != nil {
		return model.JobRef{}, err
	}
	return s.start(ctx, "storage-shrink", "Reduce btrfs volume to fewer devices", priv.StorageJobLock, run, a.Remove)
}

func opParams(a priv.StorageOpArgs) map[string]any {
	m := map[string]any{}
	for k, v := range map[string]string{"op": a.Op, "device": a.Device, "profile": a.Profile, "label": a.Label, "mount": a.Mount,
		"remove": a.Remove, "confirm": a.Confirm, "name": a.Name, "part_type": a.PartType} {
		if v != "" {
			m[k] = v
		}
	}
	if len(a.Devices) > 0 {
		m["devices"] = a.Devices
	}
	if a.Encrypt {
		m["encrypt"] = true
	}
	if a.SizeMiB > 0 {
		m["size_mib"] = a.SizeMiB
	}
	if a.DevID > 0 {
		m["devid"] = a.DevID
	}
	if a.ConfirmBackup {
		m["confirm_backup"] = true
	}
	return m
}
