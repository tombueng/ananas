package priv

// VM snapshots and clones (package vms). The helper only calls virsh and
// virt-clone with fixed verbs; VM and snapshot names are validated again here
// (vms.ValidName, vms.ValidSnapshotName). No operation reverts a snapshot.
// Every change is audited and written as an event to the history database.

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"sync"
	"time"

	"nasportal/internal/audit"
	"nasportal/internal/chronik"
	"nasportal/internal/jobs"
	"nasportal/internal/model"
	"nasportal/internal/sysexec"
	"nasportal/internal/vms"
)

// VMSnapArgs: Name = VM, Snapshot, Description, NewName (clone), Settings.
type VMSnapArgs struct {
	Name        string                    `json:"name"`
	Snapshot    string                    `json:"snapshot,omitempty"`
	Description string                    `json:"description,omitempty"`
	NewName     string                    `json:"new_name,omitempty"`
	Settings    *model.VMSnapshotSettings `json:"settings,omitempty"`
}

// VMSnapBackend is the privileged snapshot and clone API.
type VMSnapBackend interface {
	VMSnapshots(ctx context.Context, vm string) (model.VMSnapshotInfo, error)
	VMSnapshotCreate(ctx context.Context, vm, name, description string) error
	VMSnapshotDelete(ctx context.Context, vm, name string) error
	VMSnapshotSettings(ctx context.Context, vm string, s model.VMSnapshotSettings) error
	VMClone(ctx context.Context, vm, newName string) (model.JobRef, error)
}

var (
	_ VMSnapBackend = (*Direct)(nil)
	_ VMSnapBackend = Client{}
)

// vmSnapState lives inside Direct.
type vmSnapState struct {
	once sync.Once
	s    *vms.Snapper
	// tests: fake virsh and fake virt-clone runner
	run  vms.Runner
	exec func(argv ...string) jobs.Runner
}

func (d *Direct) snapper() *vms.Snapper {
	st := &d.vmsnap
	st.once.Do(func() {
		st.s = &vms.Snapper{URI: d.cfg.VMs.URI, Run: st.run,
			StatePath: filepath.Join(d.cfg.Helper.StateDir, "vm-snapshots.json"),
			Notify:    d.vmSnapEvent}
	})
	return st.s
}

// vmSnapEvent writes the history event and, for things the portal does on
// its own, an audit entry (requests are audited by the helper already).
func (d *Direct) vmSnapEvent(e vms.Event) {
	data := map[string]any{"vm": e.VM, "result": e.Result, "auto": e.Auto}
	if e.Snapshot != "" {
		data["snapshot"] = e.Snapshot
	}
	if e.Detail != "" {
		data["detail"] = e.Detail
	}
	body, _ := json.Marshal(map[string]any{"kind": e.Kind, "t": time.Now().Unix(), "data": data})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// best effort: no history service is no reason to fail a snapshot
	_, _ = (chronik.Client{Socket: d.cfg.Chronik.Socket}).Do(ctx, http.MethodPost, "events", nil, body)
	if e.Auto && d.cfg.Admin.AuditLog != "" {
		var err error
		if e.Result != "ok" {
			err = model.Errorf(model.KindInternal, "%s", e.Detail)
		}
		_ = (&audit.Log{Path: d.cfg.Admin.AuditLog}).Write(model.Actor{User: "portal (automatic)"}, "vm.snapshot_auto",
			map[string]any{"kind": e.Kind, "vm": e.VM, "snapshot": e.Snapshot}, err, "")
	}
}

func (d *Direct) VMSnapshots(ctx context.Context, vm string) (model.VMSnapshotInfo, error) {
	return d.snapper().Info(ctx, vm)
}

func (d *Direct) VMSnapshotCreate(ctx context.Context, vm, name, description string) error {
	return d.snapper().Create(ctx, vm, name, description)
}

func (d *Direct) VMSnapshotDelete(ctx context.Context, vm, name string) error {
	return d.snapper().Delete(ctx, vm, name)
}

func (d *Direct) VMSnapshotSettings(ctx context.Context, vm string, s model.VMSnapshotSettings) error {
	return d.snapper().SetSettings(ctx, vm, s)
}

// VMClone checks everything, then copies in a job (virt-clone, --auto-clone).
func (d *Direct) VMClone(ctx context.Context, vm, newName string) (model.JobRef, error) {
	sn := d.snapper()
	plan, err := sn.PrepareClone(ctx, vm, newName)
	if err != nil {
		return model.JobRef{}, err
	}
	mk := d.vmsnap.exec
	if mk == nil {
		mk = func(argv ...string) jobs.Runner { return jobs.Exec("", sysexec.Env, argv...) }
	}
	inner := mk(plan.Argv...)
	return d.startJob(ctx, "vm-clone", "Clone VM "+vm+" to "+newName, "vm-clone:"+vm,
		func(c context.Context, emit func(string)) error {
			err := inner(c, emit)
			sn.Cloned(vm, newName, err)
			return err
		}, newName)
}

func init() {
	need := func(b Backend) (VMSnapBackend, error) {
		sb, ok := b.(VMSnapBackend)
		if !ok {
			return nil, model.Errorf(model.KindUnavailable, "the helper cannot manage VM snapshots")
		}
		return sb, nil
	}
	args := func(a Args) (VMSnapArgs, error) {
		if a.VMSnap == nil {
			return VMSnapArgs{}, model.Errorf(model.KindInvalid, "missing arguments")
		}
		return *a.VMSnap, nil
	}
	adminOps["vm.snapshots"] = opDef{false, func(ctx context.Context, b Backend, a Args) (any, error) {
		sb, err := need(b)
		if err != nil {
			return nil, err
		}
		v, err := args(a)
		if err != nil {
			return nil, err
		}
		return sb.VMSnapshots(ctx, v.Name)
	}}
	adminOps["vm.snapshot_create"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		sb, err := need(b)
		if err != nil {
			return nil, err
		}
		v, err := args(a)
		if err != nil {
			return nil, err
		}
		return none(sb.VMSnapshotCreate(ctx, v.Name, v.Snapshot, v.Description))
	}}
	adminOps["vm.snapshot_delete"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		sb, err := need(b)
		if err != nil {
			return nil, err
		}
		v, err := args(a)
		if err != nil {
			return nil, err
		}
		return none(sb.VMSnapshotDelete(ctx, v.Name, v.Snapshot))
	}}
	adminOps["vm.snapshot_settings"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		sb, err := need(b)
		if err != nil {
			return nil, err
		}
		v, err := args(a)
		if err != nil {
			return nil, err
		}
		if v.Settings == nil {
			return nil, model.Errorf(model.KindInvalid, "missing settings")
		}
		return none(sb.VMSnapshotSettings(ctx, v.Name, *v.Settings))
	}}
	adminOps["vm.clone"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		sb, err := need(b)
		if err != nil {
			return nil, err
		}
		v, err := args(a)
		if err != nil {
			return nil, err
		}
		return sb.VMClone(ctx, v.Name, v.NewName)
	}}
}

func (c Client) VMSnapshots(ctx context.Context, vm string) (model.VMSnapshotInfo, error) {
	var out model.VMSnapshotInfo
	err := c.call(ctx, "vm.snapshots", Args{VMSnap: &VMSnapArgs{Name: vm}}, &out)
	return out, err
}

func (c Client) VMSnapshotCreate(ctx context.Context, vm, name, description string) error {
	return c.call(ctx, "vm.snapshot_create", Args{VMSnap: &VMSnapArgs{Name: vm, Snapshot: name, Description: description}}, nil)
}

func (c Client) VMSnapshotDelete(ctx context.Context, vm, name string) error {
	return c.call(ctx, "vm.snapshot_delete", Args{VMSnap: &VMSnapArgs{Name: vm, Snapshot: name}}, nil)
}

func (c Client) VMSnapshotSettings(ctx context.Context, vm string, s model.VMSnapshotSettings) error {
	return c.call(ctx, "vm.snapshot_settings", Args{VMSnap: &VMSnapArgs{Name: vm, Settings: &s}}, nil)
}

func (c Client) VMClone(ctx context.Context, vm, newName string) (model.JobRef, error) {
	var out model.JobRef
	err := c.call(ctx, "vm.clone", Args{VMSnap: &VMSnapArgs{Name: vm, NewName: newName}}, &out)
	return out, err
}
