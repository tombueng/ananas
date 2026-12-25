package priv

// Automatic updates page (package autoupdate, docs/admin/auto-updates.md). Helper operations:
//
//	updates.auto_status   read: apps (ananas-appupdate), Home Assistant, unattended-upgrades
//	updates.app_mode      {project, mode}: writes <state_dir>/modes.json (auto | notify | off)
//	updates.ha_settings   {ha}: parts to update, time and timer of the nightly Home Assistant run
//	updates.ha_check      job: `ananas-ha-update --check` (read only)
//	updates.ha_run        starts ananas-ha-update.service (the timer's own service)
//
// Nothing here installs a package or pulls an image itself. Names, modes and times are validated
// again in package autoupdate, and a project must exist in the status file of ananas-appupdate.

import (
	"context"
	"sync"

	"nasportal/internal/autoupdate"
	"nasportal/internal/jobs"
	"nasportal/internal/model"
	"nasportal/internal/sysexec"
)

// AutoUpdateArgs is the argument object of the operations above.
type AutoUpdateArgs struct {
	Project string                 `json:"project,omitempty"`
	Mode    string                 `json:"mode,omitempty"`
	HA      *autoupdate.HASettings `json:"ha,omitempty"`
}

// AutoUpdateBackend is implemented by the helper client, the root helper and the demo source.
type AutoUpdateBackend interface {
	AutoUpdateStatus(ctx context.Context) (autoupdate.Status, error)
	AutoUpdateAppMode(ctx context.Context, project, mode string) error
	AutoUpdateHASettings(ctx context.Context, s autoupdate.HASettings) error
	AutoUpdateHACheck(ctx context.Context) (model.JobRef, error)
	AutoUpdateHARun(ctx context.Context) error
}

var (
	_ AutoUpdateBackend = (*Direct)(nil)
	_ AutoUpdateBackend = Client{}
)

// autoUpdateState lives inside Direct.
type autoUpdateState struct {
	once sync.Once
	svc  *autoupdate.Service
	// tests: replace the service and the program of the check job
	tweak func(*autoupdate.Service)
	exec  func(argv ...string) jobs.Runner
}

func (d *Direct) autoUpdateService() *autoupdate.Service {
	st := &d.autoUpd
	st.once.Do(func() {
		st.svc = &autoupdate.Service{Root: "/", Run: d.run}
		if st.tweak != nil {
			st.tweak(st.svc)
		}
	})
	return st.svc
}

func (d *Direct) AutoUpdateStatus(ctx context.Context) (autoupdate.Status, error) {
	return d.autoUpdateService().Status(ctx), nil
}

func (d *Direct) AutoUpdateAppMode(ctx context.Context, project, mode string) error {
	return d.autoUpdateService().SetAppMode(ctx, project, mode)
}

func (d *Direct) AutoUpdateHASettings(ctx context.Context, s autoupdate.HASettings) error {
	return d.autoUpdateService().SetHASettings(ctx, s)
}

// AutoUpdateHACheck runs the script in check mode as a job (it talks to the VM and takes a while).
func (d *Direct) AutoUpdateHACheck(ctx context.Context) (model.JobRef, error) {
	svc := d.autoUpdateService()
	if !svc.HAAvailable() {
		return model.JobRef{}, model.Errorf(model.KindUnavailable, "Home Assistant updates are not installed on this device")
	}
	mk := d.autoUpd.exec
	if mk == nil {
		mk = func(argv ...string) jobs.Runner { return jobs.Exec("", sysexec.Env, argv...) }
	}
	return d.startJob(ctx, "ha-update-check", "Check Home Assistant updates", "ha-update", mk(autoupdate.HAUpdateNowArgv()...), "")
}

func (d *Direct) AutoUpdateHARun(ctx context.Context) error {
	return d.autoUpdateService().StartHAUpdate(ctx)
}

func init() {
	need := func(b Backend) (AutoUpdateBackend, error) {
		ab, ok := b.(AutoUpdateBackend)
		if !ok {
			return nil, model.Errorf(model.KindUnavailable, "the helper cannot manage automatic updates")
		}
		return ab, nil
	}
	args := func(a Args) AutoUpdateArgs {
		if a.AutoUpdate == nil {
			return AutoUpdateArgs{}
		}
		return *a.AutoUpdate
	}
	adminOps["updates.auto_status"] = opDef{false, func(ctx context.Context, b Backend, a Args) (any, error) {
		ab, err := need(b)
		if err != nil {
			return nil, err
		}
		return ab.AutoUpdateStatus(ctx)
	}}
	adminOps["updates.app_mode"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		ab, err := need(b)
		if err != nil {
			return nil, err
		}
		v := args(a)
		return none(ab.AutoUpdateAppMode(ctx, v.Project, v.Mode))
	}}
	adminOps["updates.ha_settings"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		ab, err := need(b)
		if err != nil {
			return nil, err
		}
		v := args(a)
		if v.HA == nil {
			return nil, model.Errorf(model.KindInvalid, "missing settings")
		}
		return none(ab.AutoUpdateHASettings(ctx, *v.HA))
	}}
	adminOps["updates.ha_check"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		ab, err := need(b)
		if err != nil {
			return nil, err
		}
		return ab.AutoUpdateHACheck(ctx)
	}}
	adminOps["updates.ha_run"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		ab, err := need(b)
		if err != nil {
			return nil, err
		}
		return none(ab.AutoUpdateHARun(ctx))
	}}
}

func (c Client) AutoUpdateStatus(ctx context.Context) (autoupdate.Status, error) {
	var out autoupdate.Status
	err := c.call(ctx, "updates.auto_status", Args{}, &out)
	return out, err
}

func (c Client) AutoUpdateAppMode(ctx context.Context, project, mode string) error {
	return c.call(ctx, "updates.app_mode", Args{AutoUpdate: &AutoUpdateArgs{Project: project, Mode: mode}}, nil)
}

func (c Client) AutoUpdateHASettings(ctx context.Context, s autoupdate.HASettings) error {
	return c.call(ctx, "updates.ha_settings", Args{AutoUpdate: &AutoUpdateArgs{HA: &s}}, nil)
}

func (c Client) AutoUpdateHACheck(ctx context.Context) (model.JobRef, error) {
	var out model.JobRef
	err := c.call(ctx, "updates.ha_check", Args{}, &out)
	return out, err
}

func (c Client) AutoUpdateHARun(ctx context.Context) error {
	return c.call(ctx, "updates.ha_run", Args{}, nil)
}
