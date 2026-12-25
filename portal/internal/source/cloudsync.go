package source

import (
	"context"

	"nasportal/internal/cloudsync"
	"nasportal/internal/model"
	"nasportal/internal/priv"
)

var _ priv.CloudSyncBackend = (*Live)(nil)

func (l *Live) cloudSync() (priv.CloudSyncBackend, error) {
	if b, ok := l.priv.(priv.CloudSyncBackend); ok {
		return b, nil
	}
	return nil, model.Errorf(model.KindUnavailable, "cloud sync is not available in this setup")
}

func (l *Live) CloudSyncStatus(ctx context.Context) (cloudsync.Status, error) {
	b, err := l.cloudSync()
	if err != nil {
		return cloudsync.Status{}, err
	}
	return b.CloudSyncStatus(ctx)
}

func (l *Live) CloudSyncPlan(ctx context.Context, req cloudsync.Request) (cloudsync.Plan, error) {
	b, err := l.cloudSync()
	if err != nil {
		return cloudsync.Plan{}, err
	}
	return b.CloudSyncPlan(ctx, req)
}

func (l *Live) CloudSyncApply(ctx context.Context, req cloudsync.Request, confirm string) (model.JobRef, error) {
	b, err := l.cloudSync()
	if err != nil {
		return model.JobRef{}, err
	}
	return b.CloudSyncApply(ctx, req, confirm)
}

func (l *Live) CloudSyncTest(ctx context.Context, name string) (cloudsync.TestResult, error) {
	b, err := l.cloudSync()
	if err != nil {
		return cloudsync.TestResult{}, err
	}
	return b.CloudSyncTest(ctx, name)
}

func (l *Live) CloudSyncDryResult(ctx context.Context, name string) (cloudsync.DryRun, error) {
	b, err := l.cloudSync()
	if err != nil {
		return cloudsync.DryRun{}, err
	}
	return b.CloudSyncDryResult(ctx, name)
}

func (l *Live) CloudSyncLog(ctx context.Context, name, run string) (cloudsync.LogView, error) {
	b, err := l.cloudSync()
	if err != nil {
		return cloudsync.LogView{}, err
	}
	return b.CloudSyncLog(ctx, name, run)
}
