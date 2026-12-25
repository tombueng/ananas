package priv

// Helper operations for image data of the update check, energy schedules and network
// changes with automatic rollback.

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"nasportal/internal/config"
	"nasportal/internal/model"
	"nasportal/internal/netedit"
	"nasportal/internal/powerschedules"
	"nasportal/internal/vms"
)

// V042Backend are the privileged operations of image updates, energy schedules and network changes.
type V042Backend interface {
	DockerImages(ctx context.Context) ([]model.ImageInfo, error)
	EnergyList(ctx context.Context) (model.Energy, error)
	EnergyCheck(ctx context.Context, calendar string) (model.EnergyCheck, error)
	EnergyCreate(ctx context.Context, action, calendar, label string) (model.EnergySchedule, error)
	EnergyDelete(ctx context.Context, id string) error
	NetStatus(ctx context.Context) (model.NetConfig, error)
	NetPreview(ctx context.Context, s model.NetSettings) (model.NetPreview, error)
	NetApply(ctx context.Context, s model.NetSettings) (model.NetApply, error)
	NetConfirm(ctx context.Context, id, token, localIP string) error
	NetRevert(ctx context.Context, id string) error
}

func init() {
	needNet := func(a Args) (model.NetSettings, error) {
		if a.Net == nil {
			return model.NetSettings{}, model.Errorf(model.KindInvalid, "missing settings")
		}
		return *a.Net, nil
	}
	ops := map[string]opDef{
		"docker.images": {false, func(ctx context.Context, b Backend, a Args) (any, error) { return b.DockerImages(ctx) }},
		"energy.list":   {false, func(ctx context.Context, b Backend, a Args) (any, error) { return b.EnergyList(ctx) }},
		"energy.check": {false, func(ctx context.Context, b Backend, a Args) (any, error) {
			return b.EnergyCheck(ctx, a.Calendar)
		}},
		"energy.create": {true, func(ctx context.Context, b Backend, a Args) (any, error) {
			return b.EnergyCreate(ctx, a.Action, a.Calendar, a.Label)
		}},
		"energy.delete": {true, func(ctx context.Context, b Backend, a Args) (any, error) { return none(b.EnergyDelete(ctx, a.ID)) }},
		"net.status":    {false, func(ctx context.Context, b Backend, a Args) (any, error) { return b.NetStatus(ctx) }},
		"net.preview": {false, func(ctx context.Context, b Backend, a Args) (any, error) {
			s, err := needNet(a)
			if err != nil {
				return nil, err
			}
			return b.NetPreview(ctx, s)
		}},
		"net.apply": {true, func(ctx context.Context, b Backend, a Args) (any, error) {
			s, err := needNet(a)
			if err != nil {
				return nil, err
			}
			return b.NetApply(ctx, s)
		}},
		"net.confirm": {true, func(ctx context.Context, b Backend, a Args) (any, error) {
			return none(b.NetConfirm(ctx, a.ID, a.Token, a.LocalIP))
		}},
		"net.revert": {true, func(ctx context.Context, b Backend, a Args) (any, error) { return none(b.NetRevert(ctx, a.ID)) }},
	}
	for k, v := range ops {
		adminOps[k] = v
	}
}

// ---------------- client ----------------

func (c Client) DockerImages(ctx context.Context) ([]model.ImageInfo, error) {
	return callT[[]model.ImageInfo](c, ctx, "docker.images", nil)
}
func (c Client) EnergyList(ctx context.Context) (model.Energy, error) {
	return callT[model.Energy](c, ctx, "energy.list", nil)
}
func (c Client) EnergyCheck(ctx context.Context, calendar string) (model.EnergyCheck, error) {
	return callT[model.EnergyCheck](c, ctx, "energy.check", Args{Calendar: calendar})
}
func (c Client) EnergyCreate(ctx context.Context, action, calendar, label string) (model.EnergySchedule, error) {
	return callT[model.EnergySchedule](c, ctx, "energy.create", Args{Action: action, Calendar: calendar, Label: label})
}
func (c Client) EnergyDelete(ctx context.Context, id string) error {
	return c.call(ctx, "energy.delete", Args{ID: id}, nil)
}
func (c Client) NetStatus(ctx context.Context) (model.NetConfig, error) {
	return callT[model.NetConfig](c, ctx, "net.status", nil)
}
func (c Client) NetPreview(ctx context.Context, s model.NetSettings) (model.NetPreview, error) {
	return callT[model.NetPreview](c, ctx, "net.preview", Args{Net: &s})
}
func (c Client) NetApply(ctx context.Context, s model.NetSettings) (model.NetApply, error) {
	return callT[model.NetApply](c, ctx, "net.apply", Args{Net: &s})
}
func (c Client) NetConfirm(ctx context.Context, id, token, localIP string) error {
	return c.call(ctx, "net.confirm", Args{ID: id, Token: token, LocalIP: localIP}, nil)
}
func (c Client) NetRevert(ctx context.Context, id string) error {
	return c.call(ctx, "net.revert", Args{ID: id}, nil)
}

// ---------------- direct (runs as root) ----------------

func (d *Direct) DockerImages(ctx context.Context) ([]model.ImageInfo, error) {
	return d.docker.Images(ctx)
}

func (d *Direct) energyMgr() *powerschedules.Manager {
	return &powerschedules.Manager{Dir: d.cfg.PowerSchedules.UnitDir, Run: d.run}
}
func (d *Direct) EnergyList(ctx context.Context) (model.Energy, error) {
	return d.energyMgr().List(ctx)
}
func (d *Direct) EnergyCheck(ctx context.Context, cal string) (model.EnergyCheck, error) {
	return d.energyMgr().CheckCalendar(ctx, cal)
}
func (d *Direct) EnergyCreate(ctx context.Context, action, cal, label string) (model.EnergySchedule, error) {
	return d.energyMgr().Create(ctx, action, cal, label)
}
func (d *Direct) EnergyDelete(ctx context.Context, id string) error {
	return d.energyMgr().Delete(ctx, id)
}

// NetStateFile is where a pending network change is kept: in the helper's
// own root-only directory, never in server.state_dir.
func NetStateFile(cfg config.Config) string {
	return filepath.Join(cfg.Helper.StateDir, "network-pending.json")
}

// NetEnv is the rollback environment derived from the configuration.
func NetEnv(cfg config.Config) netedit.Env {
	return netedit.EnvFor(cfg.NetworkSettings, NetStateFile(cfg), cfg.Admin.BackupDir, cfg.Admin.AuditLog, "")
}

func (d *Direct) netMgr() *netedit.Manager {
	self, err := os.Executable()
	if err != nil {
		self = "/usr/bin/nasportal"
	}
	return &netedit.Manager{Cfg: d.cfg.NetworkSettings, StateFile: NetStateFile(d.cfg), BackupDir: d.cfg.Admin.BackupDir,
		AuditLog: d.cfg.Admin.AuditLog, Self: self, ConfigPath: d.ConfigPath, Run: d.run, Attached: d.netAttached,
		IfaceAddrs: netedit.InterfaceAddrs}
}

// netAttached finds VMs and macvlan/ipvlan containers on the bridge.
func (d *Direct) netAttached(ctx context.Context) []model.NetAttached {
	out := []model.NetAttached{}
	iface := d.cfg.NetworkSettings.Interface
	if names, err := vms.BridgedTo(ctx, d.cfg.VMs.URI, iface); err == nil {
		for _, n := range names {
			out = append(out, model.NetAttached{Kind: "vm", Name: n})
		}
	}
	if cts, err := d.docker.BridgeContainers(ctx, iface); err == nil {
		for _, c := range cts {
			name, detail, _ := strings.Cut(c, "\x00")
			out = append(out, model.NetAttached{Kind: "container", Name: name, Detail: detail})
		}
	}
	return out
}

func (d *Direct) NetStatus(ctx context.Context) (model.NetConfig, error) {
	return d.netMgr().Status(ctx), nil
}
func (d *Direct) NetPreview(ctx context.Context, s model.NetSettings) (model.NetPreview, error) {
	return d.netMgr().Preview(ctx, s)
}
func (d *Direct) NetApply(ctx context.Context, s model.NetSettings) (model.NetApply, error) {
	return d.netMgr().Apply(ctx, s, actorOf(ctx).User)
}
func (d *Direct) NetConfirm(ctx context.Context, id, token, localIP string) error {
	return d.netMgr().Confirm(ctx, id, token, localIP)
}
func (d *Direct) NetRevert(ctx context.Context, id string) error { return d.netMgr().Revert(ctx, id) }
