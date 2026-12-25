package source

import (
	"context"

	"nasportal/internal/model"
	"nasportal/internal/priv"
)

var _ priv.VMSnapBackend = (*Live)(nil)

func (l *Live) vmSnap() (priv.VMSnapBackend, error) {
	if b, ok := l.priv.(priv.VMSnapBackend); ok {
		return b, nil
	}
	return nil, model.Errorf(model.KindUnavailable, "VM snapshots are not available in this setup")
}

func (l *Live) VMSnapshots(ctx context.Context, vm string) (model.VMSnapshotInfo, error) {
	b, err := l.vmSnap()
	if err != nil {
		return model.VMSnapshotInfo{}, err
	}
	return b.VMSnapshots(ctx, vm)
}

func (l *Live) VMSnapshotCreate(ctx context.Context, vm, name, description string) error {
	b, err := l.vmSnap()
	if err != nil {
		return err
	}
	return b.VMSnapshotCreate(ctx, vm, name, description)
}

func (l *Live) VMSnapshotDelete(ctx context.Context, vm, name string) error {
	b, err := l.vmSnap()
	if err != nil {
		return err
	}
	return b.VMSnapshotDelete(ctx, vm, name)
}

func (l *Live) VMSnapshotSettings(ctx context.Context, vm string, s model.VMSnapshotSettings) error {
	b, err := l.vmSnap()
	if err != nil {
		return err
	}
	return b.VMSnapshotSettings(ctx, vm, s)
}

func (l *Live) VMClone(ctx context.Context, vm, newName string) (model.JobRef, error) {
	b, err := l.vmSnap()
	if err != nil {
		return model.JobRef{}, err
	}
	return b.VMClone(ctx, vm, newName)
}
