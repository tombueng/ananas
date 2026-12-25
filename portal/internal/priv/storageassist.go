package priv

// Storage assistant (package storageassist): second disk in bay 2, btrfs
// RAID1. Helper operations:
//
//	storage_assist.status      read: volume, profiles, devices, error counters, candidates
//	storage_assist.plan        read: dry run for one disk (nothing is changed)
//	storage_assist.smart_test  short SMART self-test of a usable or prepared disk
//	storage_assist.prepare     partition + LUKS2 container (needs the typed "<device> <serial>")
//	storage_assist.add         btrfs device add (typed confirmation, crypttab entry, backup check)
//	storage_assist.balance     btrfs balance start -dconvert=raid1 -mconvert=raid1 as a job
//	storage_assist.cancel      btrfs balance cancel
//
// Everything except status and plan is refused unless [storage_assistant] enabled = true,
// is audited and re-checked here: the device name must match a whole-disk pattern and
// lsblk, the confirmation is compared with lsblk's serial number. No argument reaches a shell.

import (
	"context"
	"sync"
	"time"

	"nasportal/internal/model"
	"nasportal/internal/storageassist"
)

// StorageAssistArgs: Device is a whole disk (/dev/sdb), Confirm the typed
// "<device> <serial>", ConfirmBackup accepts an outdated or unknown backup.
type StorageAssistArgs struct {
	Device        string `json:"device,omitempty"`
	Confirm       string `json:"confirm,omitempty"`
	ConfirmBackup bool   `json:"confirm_backup,omitempty"`
}

// StorageAssistBackend is implemented by the helper client, the root helper
// and the demo source.
type StorageAssistBackend interface {
	StorageAssistStatus(ctx context.Context) (model.StorageAssistStatus, error)
	StorageAssistPlan(ctx context.Context, device string) (model.StoragePlan, error)
	StorageAssistSmartTest(ctx context.Context, device string) error
	StorageAssistPrepare(ctx context.Context, device, confirm string) error
	StorageAssistAdd(ctx context.Context, device, confirm string, confirmBackup bool) error
	StorageAssistBalance(ctx context.Context, device, confirm string, confirmBackup bool) (model.JobRef, error)
	StorageAssistCancel(ctx context.Context) error
}

var (
	_ StorageAssistBackend = (*Direct)(nil)
	_ StorageAssistBackend = Client{}
)

// storageAssistState lives inside Direct.
type storageAssistState struct {
	once sync.Once
	m    *storageassist.Manager
	// tests: replace the programs, files and clocks of the manager
	tweak func(*storageassist.Manager)
}

func (d *Direct) storageAssist() *storageassist.Manager {
	st := &d.sassist
	st.once.Do(func() {
		c := d.cfg.StorageAssist
		st.m = &storageassist.Manager{
			S: storageassist.Settings{Enabled: c.Enabled, Mount: c.Mount, KeyFile: c.KeyFile, Mapper: c.MapperName,
				Crypttab: c.Crypttab, Transports: c.Transports, MaxBackupAge: time.Duration(c.MaxBackupAgeHours) * time.Hour,
				TraceDir: c.BackupTraceDir, BackupJobs: c.BackupJobs, SnapshotDir: d.cfg.Snapshots.Dir},
			Run: d.run}
		if st.tweak != nil {
			st.tweak(st.m)
		}
	})
	return st.m
}

func (d *Direct) StorageAssistStatus(ctx context.Context) (model.StorageAssistStatus, error) {
	return d.storageAssist().Status(ctx), nil
}

func (d *Direct) StorageAssistPlan(ctx context.Context, device string) (model.StoragePlan, error) {
	return d.storageAssist().Plan(ctx, device)
}

func (d *Direct) StorageAssistSmartTest(ctx context.Context, device string) error {
	return d.storageAssist().SmartShort(ctx, device)
}

func (d *Direct) StorageAssistPrepare(ctx context.Context, device, confirm string) error {
	return d.storageAssist().Prepare(ctx, device, confirm)
}

func (d *Direct) StorageAssistAdd(ctx context.Context, device, confirm string, confirmBackup bool) error {
	return d.storageAssist().Add(ctx, device, confirm, confirmBackup)
}

func (d *Direct) StorageAssistBalance(ctx context.Context, device, confirm string, confirmBackup bool) (model.JobRef, error) {
	m := d.storageAssist()
	run, err := m.BalanceRunner(ctx, device, confirm, confirmBackup)
	if err != nil {
		return model.JobRef{}, err
	}
	ref, err := d.startJob(ctx, "storage-balance", storageassist.BalanceTitle, "storage-balance", run, device)
	if err == nil {
		m.SetJob(ref.Job)
	}
	return ref, err
}

func (d *Direct) StorageAssistCancel(ctx context.Context) error {
	return d.storageAssist().Cancel(ctx)
}

func init() {
	args := func(a Args) StorageAssistArgs {
		if a.StorageAssist == nil {
			return StorageAssistArgs{}
		}
		return *a.StorageAssist
	}
	adminOps["storage_assist.status"] = opDef{false, func(ctx context.Context, b Backend, a Args) (any, error) {
		return b.StorageAssistStatus(ctx)
	}}
	adminOps["storage_assist.plan"] = opDef{false, func(ctx context.Context, b Backend, a Args) (any, error) {
		return b.StorageAssistPlan(ctx, args(a).Device)
	}}
	adminOps["storage_assist.smart_test"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		return none(b.StorageAssistSmartTest(ctx, args(a).Device))
	}}
	adminOps["storage_assist.prepare"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		v := args(a)
		return none(b.StorageAssistPrepare(ctx, v.Device, v.Confirm))
	}}
	adminOps["storage_assist.add"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		v := args(a)
		return none(b.StorageAssistAdd(ctx, v.Device, v.Confirm, v.ConfirmBackup))
	}}
	adminOps["storage_assist.balance"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		v := args(a)
		return b.StorageAssistBalance(ctx, v.Device, v.Confirm, v.ConfirmBackup)
	}}
	adminOps["storage_assist.cancel"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		return none(b.StorageAssistCancel(ctx))
	}}
}

func (c Client) StorageAssistStatus(ctx context.Context) (model.StorageAssistStatus, error) {
	return callT[model.StorageAssistStatus](c, ctx, "storage_assist.status", nil)
}

func (c Client) StorageAssistPlan(ctx context.Context, device string) (model.StoragePlan, error) {
	return callT[model.StoragePlan](c, ctx, "storage_assist.plan", Args{StorageAssist: &StorageAssistArgs{Device: device}})
}

func (c Client) StorageAssistSmartTest(ctx context.Context, device string) error {
	return c.call(ctx, "storage_assist.smart_test", Args{StorageAssist: &StorageAssistArgs{Device: device}}, nil)
}

func (c Client) StorageAssistPrepare(ctx context.Context, device, confirm string) error {
	return c.call(ctx, "storage_assist.prepare", Args{StorageAssist: &StorageAssistArgs{Device: device, Confirm: confirm}}, nil)
}

func (c Client) StorageAssistAdd(ctx context.Context, device, confirm string, confirmBackup bool) error {
	return c.call(ctx, "storage_assist.add", Args{StorageAssist: &StorageAssistArgs{Device: device, Confirm: confirm, ConfirmBackup: confirmBackup}}, nil)
}

func (c Client) StorageAssistBalance(ctx context.Context, device, confirm string, confirmBackup bool) (model.JobRef, error) {
	return callT[model.JobRef](c, ctx, "storage_assist.balance", Args{StorageAssist: &StorageAssistArgs{Device: device, Confirm: confirm, ConfirmBackup: confirmBackup}})
}

func (c Client) StorageAssistCancel(ctx context.Context) error {
	return c.call(ctx, "storage_assist.cancel", Args{}, nil)
}
