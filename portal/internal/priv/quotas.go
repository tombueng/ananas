package priv

// Btrfs quotas per share and per home subvolume (package quotas). The helper
// only calls `btrfs quota` and `btrfs qgroup` with fixed verbs. Targets are
// named "share:<name>" or "home:<user>" and resolved from smb.conf and
// accounts.home_base by the helper itself, never from a path of the caller.
// Quotas are switched on only with confirm = true; nothing converts a folder
// into a subvolume.

import (
	"context"
	"os"
	"path/filepath"
	"sync"

	"nasportal/internal/model"
	"nasportal/internal/quotas"
	"nasportal/internal/samba"
	"nasportal/internal/storage"
	"nasportal/internal/sysexec"
)

// QuotaArgs: ID = "share:<name>" or "home:<user>", Mount for enable.
type QuotaArgs struct {
	ID      string `json:"id,omitempty"`
	Mount   string `json:"mount,omitempty"`
	Size    string `json:"size,omitempty"` // "500 GB", "1.5 TB"
	Warn    int    `json:"warn_percent,omitempty"`
	Confirm bool   `json:"confirm,omitempty"`
}

// QuotaBackend is the privileged quota API.
type QuotaBackend interface {
	QuotaOverview(ctx context.Context) (model.QuotaOverview, error)
	QuotaEnable(ctx context.Context, mount string, confirm bool) error
	// QuotaDisable is the undo of QuotaEnable (drops all limits of the file system).
	QuotaDisable(ctx context.Context, mount string, confirm bool) error
	QuotaSetLimit(ctx context.Context, id, size string, warn int) error
	QuotaRemoveLimit(ctx context.Context, id string) error
}

var (
	_ QuotaBackend = (*Direct)(nil)
	_ QuotaBackend = Client{}
)

// quotaState lives inside Direct.
type quotaState struct {
	once sync.Once
	m    *quotas.Manager
	// tests: fake btrfs, file system and subvolume lookups
	run    sysexec.Cmd
	fs     func(string) (*model.Filesystem, error)
	subvol func(string) bool
}

func (d *Direct) quotaMgr() *quotas.Manager {
	st := &d.quota
	st.once.Do(func() {
		run := st.run
		if run == nil {
			run = d.run
		}
		fs := st.fs
		tenantBase := ""
		if d.cfg.Tenants.Enabled {
			tenantBase = d.cfg.Tenants.Base
		}
		st.m = &quotas.Manager{Run: run, HomeBase: d.cfg.Accounts.HomeBase, TenantBase: tenantBase, DefaultWarn: d.cfg.Quotas.WarnPercent,
			StatePath:   filepath.Join(d.cfg.Helper.StateDir, "quotas.json"),
			FS:          func(p string) (*model.Filesystem, error) { return storage.FilesystemOf("/proc/self/mounts", p) },
			IsSubvolume: st.subvol,
			Shares: func() ([]model.Share, error) {
				data, err := os.ReadFile(d.cfg.Samba.Conf)
				if err != nil {
					return nil, err
				}
				conf, err := samba.Parse(data, os.ReadFile)
				if err != nil {
					return nil, err
				}
				return conf.Shares(), nil
			}}
		if fs != nil {
			st.m.FS = fs
		}
	})
	return st.m
}

func (d *Direct) QuotaOverview(ctx context.Context) (model.QuotaOverview, error) {
	return d.quotaMgr().Overview(ctx), nil
}

func (d *Direct) QuotaEnable(ctx context.Context, mount string, confirm bool) error {
	return d.quotaMgr().Enable(ctx, mount, confirm)
}

func (d *Direct) QuotaDisable(ctx context.Context, mount string, confirm bool) error {
	return d.quotaMgr().Disable(ctx, mount, confirm)
}

func (d *Direct) QuotaSetLimit(ctx context.Context, id, size string, warn int) error {
	return d.quotaMgr().SetLimit(ctx, id, size, warn)
}

func (d *Direct) QuotaRemoveLimit(ctx context.Context, id string) error {
	return d.quotaMgr().RemoveLimit(ctx, id)
}

func init() {
	need := func(b Backend) (QuotaBackend, error) {
		qb, ok := b.(QuotaBackend)
		if !ok {
			return nil, model.Errorf(model.KindUnavailable, "the helper cannot manage quotas")
		}
		return qb, nil
	}
	args := func(a Args) (QuotaArgs, error) {
		if a.Quota == nil {
			return QuotaArgs{}, model.Errorf(model.KindInvalid, "missing arguments")
		}
		return *a.Quota, nil
	}
	adminOps["quota.status"] = opDef{false, func(ctx context.Context, b Backend, a Args) (any, error) {
		qb, err := need(b)
		if err != nil {
			return nil, err
		}
		return qb.QuotaOverview(ctx)
	}}
	adminOps["quota.enable"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		qb, err := need(b)
		if err != nil {
			return nil, err
		}
		v, err := args(a)
		if err != nil {
			return nil, err
		}
		return none(qb.QuotaEnable(ctx, v.Mount, v.Confirm))
	}}
	adminOps["quota.disable"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		qb, err := need(b)
		if err != nil {
			return nil, err
		}
		v, err := args(a)
		if err != nil {
			return nil, err
		}
		return none(qb.QuotaDisable(ctx, v.Mount, v.Confirm))
	}}
	adminOps["quota.limit"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		qb, err := need(b)
		if err != nil {
			return nil, err
		}
		v, err := args(a)
		if err != nil {
			return nil, err
		}
		return none(qb.QuotaSetLimit(ctx, v.ID, v.Size, v.Warn))
	}}
	adminOps["quota.unlimit"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		qb, err := need(b)
		if err != nil {
			return nil, err
		}
		v, err := args(a)
		if err != nil {
			return nil, err
		}
		return none(qb.QuotaRemoveLimit(ctx, v.ID))
	}}
}

func (c Client) QuotaOverview(ctx context.Context) (model.QuotaOverview, error) {
	var out model.QuotaOverview
	err := c.call(ctx, "quota.status", Args{}, &out)
	return out, err
}

func (c Client) QuotaEnable(ctx context.Context, mount string, confirm bool) error {
	return c.call(ctx, "quota.enable", Args{Quota: &QuotaArgs{Mount: mount, Confirm: confirm}}, nil)
}

func (c Client) QuotaDisable(ctx context.Context, mount string, confirm bool) error {
	return c.call(ctx, "quota.disable", Args{Quota: &QuotaArgs{Mount: mount, Confirm: confirm}}, nil)
}

func (c Client) QuotaSetLimit(ctx context.Context, id, size string, warn int) error {
	return c.call(ctx, "quota.limit", Args{Quota: &QuotaArgs{ID: id, Size: size, Warn: warn}}, nil)
}

func (c Client) QuotaRemoveLimit(ctx context.Context, id string) error {
	return c.call(ctx, "quota.unlimit", Args{Quota: &QuotaArgs{ID: id}}, nil)
}
