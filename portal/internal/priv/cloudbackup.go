package priv

// Cloud backup (package cloudbackup): one additional Kopia target in the cloud.
// The helper only starts the root script ananas-cloud-backup with fixed verbs
// and validated values in its environment; credentials travel in the request,
// are redacted from the audit log (audit.Clean) and are never part of an answer.
// Everything is off unless [backup.cloud] enabled = true.

import (
	"context"
	"sync"

	"nasportal/internal/cloudbackup"
	"nasportal/internal/config"
	"nasportal/internal/model"
)

// CloudBackupArgs: Mode is "", create or connect (setup); Forget also deletes the credentials file (disable).
type CloudBackupArgs struct {
	Settings    model.CloudBackupSettings    `json:"settings"`
	Credentials model.CloudBackupCredentials `json:"credentials"`
	Mode        string                       `json:"mode,omitempty"`
	Forget      bool                         `json:"forget,omitempty"`
	Paths       []string                     `json:"paths,omitempty"`
}

// CloudBackupBackend is the privileged cloud backup API.
type CloudBackupBackend interface {
	CloudBackupOverview(ctx context.Context) (model.CloudBackupOverview, error)
	CloudBackupTest(ctx context.Context, s model.CloudBackupSettings, c model.CloudBackupCredentials) (model.CloudBackupTest, error)
	CloudBackupSizes(ctx context.Context, paths []string) ([]model.CloudBackupSize, error)
	CloudBackupSetup(ctx context.Context, s model.CloudBackupSettings, c model.CloudBackupCredentials, mode string) (model.CloudBackupSetupResult, error)
	CloudBackupRun(ctx context.Context) error
	CloudBackupDisable(ctx context.Context, forget bool) error
}

var (
	_ CloudBackupBackend = (*Direct)(nil)
	_ CloudBackupBackend = Client{}
)

// cloudBackupState lives inside Direct.
type cloudBackupState struct {
	once sync.Once
	m    *cloudbackup.Manager
	// tests: fake script and programs
	run cloudbackup.Runner
}

// CloudBackupMgr builds the manager.
func CloudBackupMgr(cfg config.Config, run cloudbackup.Runner) *cloudbackup.Manager {
	if run == nil {
		run = cloudbackup.ExecRunner
	}
	// other sites' repositories and the PC backup repository are not offered as sources
	var skip []string
	for _, in := range cfg.Backup.Incoming {
		skip = append(skip, in.Path)
	}
	if cfg.ClientBackup.RepoDir != "" {
		skip = append(skip, cfg.ClientBackup.RepoDir)
	}
	return &cloudbackup.Manager{Cfg: cfg.Backup.Cloud, Run: run, ExcludePaths: skip}
}

func (d *Direct) cloudBackup() *cloudbackup.Manager {
	st := &d.cloud
	st.once.Do(func() { st.m = CloudBackupMgr(d.cfg, st.run) })
	return st.m
}

func (d *Direct) CloudBackupOverview(ctx context.Context) (model.CloudBackupOverview, error) {
	return d.cloudBackup().Overview(ctx), nil
}
func (d *Direct) CloudBackupTest(ctx context.Context, s model.CloudBackupSettings, c model.CloudBackupCredentials) (model.CloudBackupTest, error) {
	return d.cloudBackup().Test(ctx, s, c)
}
func (d *Direct) CloudBackupSizes(ctx context.Context, paths []string) ([]model.CloudBackupSize, error) {
	return d.cloudBackup().Sizes(ctx, paths)
}
func (d *Direct) CloudBackupSetup(ctx context.Context, s model.CloudBackupSettings, c model.CloudBackupCredentials, mode string) (model.CloudBackupSetupResult, error) {
	return d.cloudBackup().Setup(ctx, s, c, mode)
}
func (d *Direct) CloudBackupRun(ctx context.Context) error { return d.cloudBackup().RunNow(ctx) }
func (d *Direct) CloudBackupDisable(ctx context.Context, forget bool) error {
	return d.cloudBackup().Disable(ctx, forget)
}

func init() {
	reg := func(op string, mutating bool, f func(ctx context.Context, cb CloudBackupBackend, v CloudBackupArgs) (any, error)) {
		adminOps[op] = opDef{mutating, func(ctx context.Context, b Backend, a Args) (any, error) {
			cb, ok := b.(CloudBackupBackend)
			if !ok {
				return nil, model.Errorf(model.KindUnavailable, "the helper cannot manage the cloud backup")
			}
			var v CloudBackupArgs
			if a.CloudBackup != nil {
				v = *a.CloudBackup
			}
			return f(ctx, cb, v)
		}}
	}
	reg("cloud_backup.status", false, func(ctx context.Context, cb CloudBackupBackend, _ CloudBackupArgs) (any, error) {
		return cb.CloudBackupOverview(ctx)
	})
	// the test sends credentials but changes nothing, so it is not audited (no credentials in the log)
	reg("cloud_backup.test", false, func(ctx context.Context, cb CloudBackupBackend, v CloudBackupArgs) (any, error) {
		return cb.CloudBackupTest(ctx, v.Settings, v.Credentials)
	})
	reg("cloud_backup.sizes", false, func(ctx context.Context, cb CloudBackupBackend, v CloudBackupArgs) (any, error) {
		return cb.CloudBackupSizes(ctx, v.Paths)
	})
	reg("cloud_backup.setup", true, func(ctx context.Context, cb CloudBackupBackend, v CloudBackupArgs) (any, error) {
		return cb.CloudBackupSetup(ctx, v.Settings, v.Credentials, v.Mode)
	})
	reg("cloud_backup.run", true, func(ctx context.Context, cb CloudBackupBackend, _ CloudBackupArgs) (any, error) {
		return none(cb.CloudBackupRun(ctx))
	})
	reg("cloud_backup.disable", true, func(ctx context.Context, cb CloudBackupBackend, v CloudBackupArgs) (any, error) {
		return none(cb.CloudBackupDisable(ctx, v.Forget))
	})
}

func (c Client) CloudBackupOverview(ctx context.Context) (model.CloudBackupOverview, error) {
	var out model.CloudBackupOverview
	err := c.call(ctx, "cloud_backup.status", Args{CloudBackup: &CloudBackupArgs{}}, &out)
	return out, err
}
func (c Client) CloudBackupTest(ctx context.Context, s model.CloudBackupSettings, cr model.CloudBackupCredentials) (model.CloudBackupTest, error) {
	var out model.CloudBackupTest
	err := c.call(ctx, "cloud_backup.test", Args{CloudBackup: &CloudBackupArgs{Settings: s, Credentials: cr}}, &out)
	return out, err
}
func (c Client) CloudBackupSizes(ctx context.Context, paths []string) ([]model.CloudBackupSize, error) {
	var out []model.CloudBackupSize
	err := c.call(ctx, "cloud_backup.sizes", Args{CloudBackup: &CloudBackupArgs{Paths: paths}}, &out)
	return out, err
}
func (c Client) CloudBackupSetup(ctx context.Context, s model.CloudBackupSettings, cr model.CloudBackupCredentials, mode string) (model.CloudBackupSetupResult, error) {
	var out model.CloudBackupSetupResult
	err := c.call(ctx, "cloud_backup.setup", Args{CloudBackup: &CloudBackupArgs{Settings: s, Credentials: cr, Mode: mode}}, &out)
	return out, err
}
func (c Client) CloudBackupRun(ctx context.Context) error {
	return c.call(ctx, "cloud_backup.run", Args{CloudBackup: &CloudBackupArgs{}}, nil)
}
func (c Client) CloudBackupDisable(ctx context.Context, forget bool) error {
	return c.call(ctx, "cloud_backup.disable", Args{CloudBackup: &CloudBackupArgs{Forget: forget}}, nil)
}
