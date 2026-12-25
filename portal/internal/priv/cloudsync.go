package priv

// Cloud sync (package cloudsync, docs/admin/cloud-sync.md): folders of shares are copied or mirrored to cloud storage
// with rclone. Not the cloud backup (cloudbackup.go, Kopia snapshots). Helper operations:
//
//	cloudsync.status   read: rclone, connections (no secrets), jobs, shares, form definitions
//	cloudsync.plan     read: dry run of a change (nothing is changed)
//	cloudsync.apply    {request, confirm} as a job; the confirmation is the title of the plan
//	cloudsync.test     tests a connection (rclone lsd, 30 s); audited, nothing changes
//	cloudsync.dryrun   read: the last dry run of a job with its first files
//	cloudsync.log      read: the log of a run (last 200 lines, secrets masked)
//
// Without [cloudsync] enabled = true the helper refuses all of them (status answers enabled=false).
// Secrets only travel inside request.remote.credentials; the audit log masks them, no answer or log has one.

import (
	"context"
	"sync"

	"nasportal/internal/cloudsync"
	"nasportal/internal/model"
)

// CloudSyncArgs is the argument object of the cloud sync operations.
type CloudSyncArgs struct {
	Request cloudsync.Request `json:"request"`
	Name    string            `json:"name,omitempty"`
	Run     string            `json:"run,omitempty"`
	Confirm string            `json:"confirm,omitempty"`
}

// CloudSyncBackend is implemented by the helper client, the root helper and the demo source.
type CloudSyncBackend interface {
	CloudSyncStatus(ctx context.Context) (cloudsync.Status, error)
	CloudSyncPlan(ctx context.Context, req cloudsync.Request) (cloudsync.Plan, error)
	CloudSyncApply(ctx context.Context, req cloudsync.Request, confirm string) (model.JobRef, error)
	CloudSyncTest(ctx context.Context, name string) (cloudsync.TestResult, error)
	CloudSyncDryResult(ctx context.Context, name string) (cloudsync.DryRun, error)
	CloudSyncLog(ctx context.Context, name, run string) (cloudsync.LogView, error)
}

var (
	_ CloudSyncBackend = (*Direct)(nil)
	_ CloudSyncBackend = Client{}
)

// cloudSyncState lives inside Direct.
type cloudSyncState struct {
	once sync.Once
	svc  *cloudsync.Service
	// tests: replace the service
	tweak func(*cloudsync.Service)
}

func (d *Direct) cloudSyncOn() error {
	if !d.cfg.CloudSync.Enabled {
		return model.Errorf(model.KindUnavailable, "cloud sync is switched off ([cloudsync] enabled)")
	}
	return nil
}

func (d *Direct) cloudSyncService() *cloudsync.Service {
	st := &d.cloudSyncSt
	st.once.Do(func() {
		st.svc = cloudsync.FromConfig(d.cfg)
		st.svc.Run = d.run
		st.svc.ConfigPath = d.ConfigPath
		st.svc.Shares = func() ([]cloudsync.ShareDef, error) {
			l, err := d.sftpShares()
			if err != nil {
				return nil, err
			}
			out := make([]cloudsync.ShareDef, 0, len(l))
			for _, x := range l {
				out = append(out, cloudsync.ShareDef{Name: x.Name, Path: x.Path})
			}
			return out, nil
		}
		if st.tweak != nil {
			st.tweak(st.svc)
		}
	})
	return st.svc
}

func (d *Direct) CloudSyncStatus(ctx context.Context) (cloudsync.Status, error) {
	if d.cloudSyncOn() != nil {
		return cloudsync.Status{Enabled: false, Remotes: []cloudsync.RemoteView{}, Jobs: []cloudsync.JobView{}, Shares: []cloudsync.ShareInfo{}, Types: []cloudsync.TypeSpec{}}, nil
	}
	svc := d.cloudSyncService()
	st := svc.Status(ctx)
	svc.WriteStatusFile()
	return st, nil
}

func (d *Direct) CloudSyncPlan(ctx context.Context, req cloudsync.Request) (cloudsync.Plan, error) {
	if err := d.cloudSyncOn(); err != nil {
		return cloudsync.Plan{}, err
	}
	return d.cloudSyncService().Plan(ctx, req), nil
}

func (d *Direct) CloudSyncApply(ctx context.Context, req cloudsync.Request, confirm string) (model.JobRef, error) {
	if err := d.cloudSyncOn(); err != nil {
		return model.JobRef{}, err
	}
	p, run, err := d.cloudSyncService().Prepare(ctx, req, confirm, actorOf(ctx).User)
	if err != nil {
		return model.JobRef{}, err
	}
	return d.startJob(ctx, "cloudsync", p.Title, "cloudsync", run, "")
}

func (d *Direct) CloudSyncTest(ctx context.Context, name string) (cloudsync.TestResult, error) {
	if err := d.cloudSyncOn(); err != nil {
		return cloudsync.TestResult{}, err
	}
	return d.cloudSyncService().Test(ctx, name)
}

func (d *Direct) CloudSyncDryResult(ctx context.Context, name string) (cloudsync.DryRun, error) {
	if err := d.cloudSyncOn(); err != nil {
		return cloudsync.DryRun{}, err
	}
	return d.cloudSyncService().DryResult(name)
}

func (d *Direct) CloudSyncLog(ctx context.Context, name, run string) (cloudsync.LogView, error) {
	if err := d.cloudSyncOn(); err != nil {
		return cloudsync.LogView{}, err
	}
	return d.cloudSyncService().Log(name, run)
}

func init() {
	need := func(b Backend) (CloudSyncBackend, error) {
		cb, ok := b.(CloudSyncBackend)
		if !ok {
			return nil, model.Errorf(model.KindUnavailable, "the helper cannot manage cloud sync")
		}
		return cb, nil
	}
	args := func(a Args) CloudSyncArgs {
		if a.CloudSync == nil {
			return CloudSyncArgs{}
		}
		return *a.CloudSync
	}
	op := func(mut bool, f func(ctx context.Context, cb CloudSyncBackend, v CloudSyncArgs) (any, error)) opDef {
		return opDef{mut, func(ctx context.Context, b Backend, a Args) (any, error) {
			cb, err := need(b)
			if err != nil {
				return nil, err
			}
			return f(ctx, cb, args(a))
		}}
	}
	adminOps["cloudsync.status"] = op(false, func(ctx context.Context, cb CloudSyncBackend, v CloudSyncArgs) (any, error) {
		return cb.CloudSyncStatus(ctx)
	})
	adminOps["cloudsync.plan"] = op(false, func(ctx context.Context, cb CloudSyncBackend, v CloudSyncArgs) (any, error) {
		return cb.CloudSyncPlan(ctx, v.Request)
	})
	adminOps["cloudsync.apply"] = op(true, func(ctx context.Context, cb CloudSyncBackend, v CloudSyncArgs) (any, error) {
		return cb.CloudSyncApply(ctx, v.Request, v.Confirm)
	})
	// a connection test reaches out to the cloud with the stored credentials: audited although it changes nothing
	adminOps["cloudsync.test"] = op(true, func(ctx context.Context, cb CloudSyncBackend, v CloudSyncArgs) (any, error) {
		return cb.CloudSyncTest(ctx, v.Name)
	})
	adminOps["cloudsync.dryrun"] = op(false, func(ctx context.Context, cb CloudSyncBackend, v CloudSyncArgs) (any, error) {
		return cb.CloudSyncDryResult(ctx, v.Name)
	})
	adminOps["cloudsync.log"] = op(false, func(ctx context.Context, cb CloudSyncBackend, v CloudSyncArgs) (any, error) {
		return cb.CloudSyncLog(ctx, v.Name, v.Run)
	})
}

func (c Client) CloudSyncStatus(ctx context.Context) (cloudsync.Status, error) {
	return callT[cloudsync.Status](c, ctx, "cloudsync.status", nil)
}

func (c Client) CloudSyncPlan(ctx context.Context, req cloudsync.Request) (cloudsync.Plan, error) {
	return callT[cloudsync.Plan](c, ctx, "cloudsync.plan", Args{CloudSync: &CloudSyncArgs{Request: req}})
}

func (c Client) CloudSyncApply(ctx context.Context, req cloudsync.Request, confirm string) (model.JobRef, error) {
	return callT[model.JobRef](c, ctx, "cloudsync.apply", Args{CloudSync: &CloudSyncArgs{Request: req, Confirm: confirm}})
}

func (c Client) CloudSyncTest(ctx context.Context, name string) (cloudsync.TestResult, error) {
	return callT[cloudsync.TestResult](c, ctx, "cloudsync.test", Args{CloudSync: &CloudSyncArgs{Name: name}})
}

func (c Client) CloudSyncDryResult(ctx context.Context, name string) (cloudsync.DryRun, error) {
	return callT[cloudsync.DryRun](c, ctx, "cloudsync.dryrun", Args{CloudSync: &CloudSyncArgs{Name: name}})
}

func (c Client) CloudSyncLog(ctx context.Context, name, run string) (cloudsync.LogView, error) {
	return callT[cloudsync.LogView](c, ctx, "cloudsync.log", Args{CloudSync: &CloudSyncArgs{Name: name, Run: run}})
}
