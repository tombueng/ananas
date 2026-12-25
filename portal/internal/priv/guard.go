package priv

// Firewall with automatic ban (package guard). The web process only asks; the
// root helper validates every argument again (addresses are parsed to
// netip values, sources and actions are whitelists) and runs the nft calls
// as argument vectors.
//
//	guard.status    read: state, bans, events, rules preview (nothing is loaded)
//	guard.settings  thresholds and source switches {settings}
//	guard.action    apply (loads with fall-back timer) | confirm | revert | off
//	guard.ban       ban an address by hand {addr, minutes, reason}
//	guard.unban     lift a ban {addr}
//	guard.report    a source reports a failed attempt {source, addr, reason}

import (
	"context"
	"log"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"time"

	"nasportal/internal/config"
	"nasportal/internal/guard"
	"nasportal/internal/model"
	"nasportal/internal/sysexec"
)

// GuardArgs is the argument object of the guard operations.
type GuardArgs struct {
	Addr     string          `json:"addr,omitempty"`
	Minutes  int             `json:"minutes,omitempty"`
	Reason   string          `json:"reason,omitempty"`
	Source   string          `json:"source,omitempty"`
	Settings *guard.Settings `json:"settings,omitempty"`
}

// GuardBackend is implemented by the helper client, the root helper and the demo source.
type GuardBackend interface {
	GuardStatus(ctx context.Context) (guard.Status, error)
	GuardSettings(ctx context.Context, s guard.Settings) (guard.Status, error)
	// GuardAction: apply, confirm, revert or off
	GuardAction(ctx context.Context, action string) (guard.Status, error)
	GuardBan(ctx context.Context, addr string, minutes int, reason string) (guard.Status, error)
	GuardUnban(ctx context.Context, addr string) (guard.Status, error)
	GuardReport(ctx context.Context, source, addr, reason string) error
}

var (
	_ GuardBackend = (*Direct)(nil)
	_ GuardBackend = Client{}
)

func grd(b Backend) (GuardBackend, error) {
	if g, ok := b.(GuardBackend); ok {
		return g, nil
	}
	return nil, model.Errorf(model.KindUnavailable, "the helper has no firewall guard")
}

func init() {
	adminOps["guard.status"] = opDef{false, func(ctx context.Context, b Backend, a Args) (any, error) {
		g, err := grd(b)
		if err != nil {
			return nil, err
		}
		return g.GuardStatus(ctx)
	}}
	adminOps["guard.settings"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		g, err := grd(b)
		if err != nil {
			return nil, err
		}
		if a.Guard == nil || a.Guard.Settings == nil {
			return nil, model.Errorf(model.KindInvalid, "missing settings")
		}
		return g.GuardSettings(ctx, *a.Guard.Settings)
	}}
	adminOps["guard.action"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		g, err := grd(b)
		if err != nil {
			return nil, err
		}
		return g.GuardAction(ctx, a.Action)
	}}
	adminOps["guard.ban"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		g, err := grd(b)
		if err != nil || a.Guard == nil {
			return nil, orInvalid(err, "missing arguments")
		}
		return g.GuardBan(ctx, a.Guard.Addr, a.Guard.Minutes, a.Guard.Reason)
	}}
	adminOps["guard.unban"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		g, err := grd(b)
		if err != nil || a.Guard == nil {
			return nil, orInvalid(err, "missing arguments")
		}
		return g.GuardUnban(ctx, a.Guard.Addr)
	}}
	// not "mutating": a source reports, there is no administrator; the ban is in the guard's own log
	adminOps["guard.report"] = opDef{false, func(ctx context.Context, b Backend, a Args) (any, error) {
		g, err := grd(b)
		if err != nil || a.Guard == nil {
			return nil, orInvalid(err, "missing arguments")
		}
		return none(g.GuardReport(ctx, a.Guard.Source, a.Guard.Addr, a.Guard.Reason))
	}}
}

func orInvalid(err error, msg string) error {
	if err != nil {
		return err
	}
	return model.Errorf(model.KindInvalid, "%s", msg)
}

// ---------------- client ----------------

func (c Client) GuardStatus(ctx context.Context) (guard.Status, error) {
	return callT[guard.Status](c, ctx, "guard.status", nil)
}
func (c Client) GuardSettings(ctx context.Context, s guard.Settings) (guard.Status, error) {
	return callT[guard.Status](c, ctx, "guard.settings", Args{Guard: &GuardArgs{Settings: &s}})
}
func (c Client) GuardAction(ctx context.Context, action string) (guard.Status, error) {
	return callT[guard.Status](c, ctx, "guard.action", Args{Action: action})
}
func (c Client) GuardBan(ctx context.Context, addr string, minutes int, reason string) (guard.Status, error) {
	return callT[guard.Status](c, ctx, "guard.ban", Args{Guard: &GuardArgs{Addr: addr, Minutes: minutes, Reason: reason}})
}
func (c Client) GuardUnban(ctx context.Context, addr string) (guard.Status, error) {
	return callT[guard.Status](c, ctx, "guard.unban", Args{Guard: &GuardArgs{Addr: addr}})
}
func (c Client) GuardReport(ctx context.Context, source, addr, reason string) error {
	return c.call(ctx, "guard.report", Args{Guard: &GuardArgs{Source: source, Addr: addr, Reason: reason}}, nil)
}

// ---------------- root helper ----------------

// GuardMgr builds the manager (also used by the command line and the
// fall-back timer). The never-ban list is the built-in one, [guard].never_ban,
// the networks of [networks] and the addresses of this machine.
func GuardMgr(cfg config.Config, self, configPath string, run sysexec.Cmd) *guard.Manager {
	var local []string
	if addrs, err := net.InterfaceAddrs(); err == nil {
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok {
				if ip, ok := netip.AddrFromSlice(ipn.IP); ok {
					local = append(local, ip.Unmap().String())
				}
			}
		}
	}
	never, _ := guard.NeverList(cfg.Guard.NeverBan, cfg.Networks.LAN, cfg.Networks.Tunnel, local)
	return &guard.Manager{Cfg: cfg.Guard, Never: never, FS: guard.OSFS{Dir: filepath.Join(cfg.Helper.StateDir, "guard")},
		Run: func(ctx context.Context, name string, args ...string) (string, error) {
			ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			return run(ctx, "", name, args...)
		},
		Self: self, ConfigPath: configPath, StatusFile: cfg.Guard.StatusFile}
}

func (d *Direct) guardMgr() *guard.Manager {
	self, err := os.Executable()
	if err != nil {
		self = "/usr/bin/nasportal"
	}
	return GuardMgr(d.cfg, self, d.ConfigPath, d.run)
}

func (d *Direct) GuardStatus(ctx context.Context) (guard.Status, error) {
	return d.guardMgr().Status(ctx)
}
func (d *Direct) GuardSettings(ctx context.Context, s guard.Settings) (guard.Status, error) {
	return d.guardMgr().SetSettings(ctx, s, actorOf(ctx).User)
}
func (d *Direct) GuardAction(ctx context.Context, action string) (guard.Status, error) {
	m, who := d.guardMgr(), actorOf(ctx).User
	switch action {
	case "apply":
		return m.Apply(ctx, d.cfg.Guard.ConfirmSeconds, who)
	case "confirm":
		return m.Confirm(ctx, who)
	case "revert":
		return m.Revert(ctx, who)
	case "off":
		return m.Off(ctx, who)
	}
	return guard.Status{}, model.Errorf(model.KindInvalid, "unknown action %q", action)
}
func (d *Direct) GuardBan(ctx context.Context, addr string, minutes int, reason string) (guard.Status, error) {
	return d.guardMgr().Ban(ctx, addr, minutes, reason, actorOf(ctx).User)
}
func (d *Direct) GuardUnban(ctx context.Context, addr string) (guard.Status, error) {
	return d.guardMgr().Unban(ctx, addr, actorOf(ctx).User)
}
func (d *Direct) GuardReport(ctx context.Context, source, addr, reason string) error {
	_, err := d.guardMgr().Report(ctx, source, addr, reason)
	return err
}

// GuardLoop runs in the helper: reads the sshd source (when switched on)
// and keeps the status file for Pulse fresh. It does nothing while the guard
// was never used and is off.
func GuardLoop(ctx context.Context, cfg config.Config, configPath string, lg *log.Logger) {
	m := GuardMgr(cfg, "", configPath, sysexec.Run)
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if !m.Used() {
				continue
			}
			if _, err := m.ScanSSH(ctx); err != nil {
				lg.Printf("guard: ssh source: %v", err)
			}
			if _, err := m.Status(ctx); err != nil {
				lg.Printf("guard: status: %v", err)
			}
		}
	}
}
