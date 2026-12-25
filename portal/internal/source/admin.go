package source

import (
	"context"
	"time"

	"nasportal/internal/model"
	"nasportal/internal/stacks"
	"nasportal/internal/system"
)

// RebootSettings reads the unattended-upgrades file (world-readable).
func (l *Live) RebootSettings(context.Context) model.RebootSettings {
	return system.ReadReboot(l.cfg.Updates.UnattendedConf)
}

// Tasks reads the configured timers (systemctl show needs no root).
func (l *Live) Tasks(ctx context.Context) ([]model.Task, error) {
	return system.Tasks(ctx, l.cfg.Tasks.Timers)
}

// Stacks combines discovered compose stacks with the container list.
func (l *Live) Stacks(ctx context.Context) ([]model.Stack, []model.Container, error) {
	st, err := l.priv.StackList(ctx)
	if err != nil {
		return nil, nil, err
	}
	c := l.Containers(ctx)
	if !c.Available {
		return st, []model.Container{}, model.Errorf(model.KindUnavailable, "%s", c.Error)
	}
	st, loose := stacks.Attach(st, c.Containers)
	if loose == nil {
		loose = []model.Container{}
	}
	return st, loose, nil
}

// Overrides that also clear caches.

func (l *Live) dropCaches() {
	l.mu.Lock()
	l.ctr, l.smb, l.snap = nil, nil, nil
	l.mu.Unlock()
}

func (l *Live) ShareCreate(ctx context.Context, spec model.ShareSpec, acl []model.ACLEntry) error {
	defer l.dropCaches()
	return l.priv.ShareCreate(ctx, spec, acl)
}

func (l *Live) ShareUpdate(ctx context.Context, spec model.ShareSpec) error {
	defer l.dropCaches()
	return l.priv.ShareUpdate(ctx, spec)
}

func (l *Live) ShareRemove(ctx context.Context, name string) error {
	defer l.dropCaches()
	return l.priv.ShareRemove(ctx, name)
}

func (l *Live) SnapshotCreate(ctx context.Context, share string) (model.JobRef, error) {
	defer l.dropCaches()
	return l.priv.SnapshotCreate(ctx, share)
}

func (l *Live) StackAction(ctx context.Context, name, action string) (model.JobRef, error) {
	defer l.dropCaches()
	return l.priv.StackAction(ctx, name, action)
}

func (l *Live) SmartTest(ctx context.Context, dev, kind string) error {
	err := l.priv.SmartTest(ctx, dev, kind)
	l.mu.Lock()
	delete(l.smartAt, dev)
	l.mu.Unlock()
	return err
}

func (l *Live) ScrubAction(ctx context.Context, mount, action string) error {
	err := l.priv.ScrubAction(ctx, mount, action)
	time.Sleep(300 * time.Millisecond) // let the kernel register the scrub before the next status read
	return err
}
