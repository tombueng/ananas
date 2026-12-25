package priv

// Sign-in origin of the users and exposure of the station to the tunnel.
//
// The rules (package zugang) are read here, in the helper: Authenticate and
// AccountStatus hand the rule of the user to the web process, which decides
// by the address of each request. Changing a rule goes through the safety
// checks of zugang.Dienst (format, at least one administrator in the home
// network). The tunnel exposure writes an nft file for a chain of the
// existing tunnel firewall (package tunnelzugang) with automatic rollback.

import (
	"context"
	"os"
	"path/filepath"
	"strconv"

	"nasportal/internal/access"
	"nasportal/internal/audit"
	"nasportal/internal/config"
	"nasportal/internal/model"
	"nasportal/internal/sysexec"
	"nasportal/internal/tunnelaccess"
)

// ZugangBackend is the privileged part of the sign-in origin rules.
type AccessBackend interface {
	// HerkunftSetzen sets the rule of one user.
	OriginSet(ctx context.Context, user string, r model.LoginRule) error
	// HerkunftVorgabe sets the rule new users get.
	OriginDefault(ctx context.Context, r model.LoginRule) error
	// HerkunftAudit writes an audit entry (refused sign-in, ended session).
	OriginAudit(ctx context.Context, ev model.OriginEvent) error
}

// TunnelBackend is the privileged part of the tunnel exposure.
type TunnelBackend interface {
	TunnelStatus(ctx context.Context) (model.TunnelStand, error)
	TunnelPreview(ctx context.Context, level string) (model.TunnelPreview, error)
	// TunnelAnwenden loads a level and waits for the confirmation; klasse is
	// the origin class of the browser (a change made through the tunnel must
	// be confirmed through the tunnel).
	TunnelApply(ctx context.Context, level, class string) (model.TunnelApply, error)
	TunnelConfirm(ctx context.Context, id, token, class string) error
	TunnelBack(ctx context.Context, id string) error
	// TunnelVorbereiten patches an older tunnel firewall (empty chain + jump), only if needed.
	TunnelPrepare(ctx context.Context) (model.TunnelPrepared, error)
}

var (
	_ AccessBackend = (*Direct)(nil)
	_ AccessBackend = Client{}
	_ TunnelBackend = (*Direct)(nil)
	_ TunnelBackend = Client{}
)

func init() {
	adminOps["origin.set"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		zb, ok := b.(AccessBackend)
		if !ok || a.Origin == nil {
			return nil, model.Errorf(model.KindInvalid, "missing rule")
		}
		return none(zb.OriginSet(ctx, a.Name, *a.Origin))
	}}
	adminOps["origin.default"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		zb, ok := b.(AccessBackend)
		if !ok || a.Origin == nil {
			return nil, model.Errorf(model.KindInvalid, "missing rule")
		}
		return none(zb.OriginDefault(ctx, *a.Origin))
	}}
	// not "mutating": the operation is the audit entry itself
	adminOps["origin.audit"] = opDef{false, func(ctx context.Context, b Backend, a Args) (any, error) {
		zb, ok := b.(AccessBackend)
		if !ok || a.OriginEvent == nil {
			return nil, model.Errorf(model.KindInvalid, "missing event")
		}
		return none(zb.OriginAudit(ctx, *a.OriginEvent))
	}}
	tb := func(b Backend) (TunnelBackend, error) {
		t, ok := b.(TunnelBackend)
		if !ok {
			return nil, model.Errorf(model.KindUnavailable, "the tunnel exposure cannot be changed in this setup")
		}
		return t, nil
	}
	adminOps["tunnel.status"] = opDef{false, func(ctx context.Context, b Backend, a Args) (any, error) {
		t, err := tb(b)
		if err != nil {
			return nil, err
		}
		return t.TunnelStatus(ctx)
	}}
	adminOps["tunnel.preview"] = opDef{false, func(ctx context.Context, b Backend, a Args) (any, error) {
		t, err := tb(b)
		if err != nil {
			return nil, err
		}
		return t.TunnelPreview(ctx, a.Level)
	}}
	adminOps["tunnel.apply"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		t, err := tb(b)
		if err != nil {
			return nil, err
		}
		return t.TunnelApply(ctx, a.Level, a.Class)
	}}
	adminOps["tunnel.confirm"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		t, err := tb(b)
		if err != nil {
			return nil, err
		}
		return none(t.TunnelConfirm(ctx, a.ID, a.Token, a.Class))
	}}
	adminOps["tunnel.prepare"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		t, err := tb(b)
		if err != nil {
			return nil, err
		}
		return t.TunnelPrepare(ctx)
	}}
	adminOps["tunnel.revert"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		t, err := tb(b)
		if err != nil {
			return nil, err
		}
		return none(t.TunnelBack(ctx, a.ID))
	}}
}

// ---------------- client ----------------

func (c Client) OriginSet(ctx context.Context, user string, r model.LoginRule) error {
	return c.call(ctx, "origin.set", Args{Name: user, Origin: &r}, nil)
}
func (c Client) OriginDefault(ctx context.Context, r model.LoginRule) error {
	return c.call(ctx, "origin.default", Args{Origin: &r}, nil)
}
func (c Client) OriginAudit(ctx context.Context, ev model.OriginEvent) error {
	return c.call(ctx, "origin.audit", Args{OriginEvent: &ev}, nil)
}
func (c Client) TunnelStatus(ctx context.Context) (model.TunnelStand, error) {
	return callT[model.TunnelStand](c, ctx, "tunnel.status", nil)
}
func (c Client) TunnelPreview(ctx context.Context, level string) (model.TunnelPreview, error) {
	return callT[model.TunnelPreview](c, ctx, "tunnel.preview", Args{Level: level})
}
func (c Client) TunnelApply(ctx context.Context, level, class string) (model.TunnelApply, error) {
	return callT[model.TunnelApply](c, ctx, "tunnel.apply", Args{Level: level, Class: class})
}
func (c Client) TunnelConfirm(ctx context.Context, id, token, class string) error {
	return c.call(ctx, "tunnel.confirm", Args{ID: id, Token: token, Class: class}, nil)
}
func (c Client) TunnelPrepare(ctx context.Context) (model.TunnelPrepared, error) {
	return callT[model.TunnelPrepared](c, ctx, "tunnel.prepare", nil)
}
func (c Client) TunnelBack(ctx context.Context, id string) error {
	return c.call(ctx, "tunnel.revert", Args{ID: id}, nil)
}

// ---------------- direct (runs as root) ----------------

func (d *Direct) accessStore() *access.Store { return d.accessService().Store }

func (d *Direct) accessService() *access.Service {
	d.accessOnce.Do(func() {
		d.accessSvc = &access.Service{Store: &access.Store{Path: d.cfg.Networks.LoginOriginFile}, Accounts: d.accessAccounts}
	})
	return d.accessSvc
}

func (d *Direct) accessAccounts(ctx context.Context) ([]access.Account, error) {
	a := d.accountsMgr().List(ctx)
	if !a.Available {
		return nil, model.Errorf(model.KindUnavailable, "accounts cannot be read: %s", a.Error)
	}
	out := make([]access.Account, 0, len(a.Users))
	for _, u := range a.Users {
		out = append(out, access.Account{Name: u.Name, Admin: u.Admin, Blocked: u.Locked})
	}
	return out, nil
}

// zugangRegel returns the rule of a user for the web process. nil = no entry
// (all origins). A damaged file refuses every
// sign-in until `nasportal access-reset` is run: failing open would
// switch the protection off unnoticed.
func (d *Direct) accessRule(user string) *model.LoginRule {
	r, err := d.accessStore().Rule(user)
	if err != nil {
		return &model.LoginRule{Allowed: []string{}, Exceptions: []string{}}
	}
	return r
}

func (d *Direct) OriginSet(ctx context.Context, user string, r model.LoginRule) error {
	return d.accessService().Set(ctx, user, r)
}

func (d *Direct) OriginDefault(_ context.Context, r model.LoginRule) error {
	return d.accessService().SetDefault(r)
}

// HerkunftAudit writes a refused sign-in or an ended session to the audit log.
func (d *Direct) OriginAudit(ctx context.Context, ev model.OriginEvent) error {
	switch ev.Action {
	case "rejected", "session_ended":
	default:
		return model.Errorf(model.KindInvalid, "unknown event %q", ev.Action)
	}
	actor := actorOf(ctx)
	actor.User = cleanUser(actor.User)
	params := map[string]any{"user": cleanUser(ev.User), "class": cleanText(ev.Class, 16), "address": cleanText(ev.IP, 64)}
	if ev.Reason != "" {
		params["reason"] = cleanText(ev.Reason, 200)
	}
	return (&audit.Log{Path: d.cfg.Admin.AuditLog}).Write(actor, "origin."+ev.Action, params, nil, "")
}

func cleanText(s string, max int) string {
	b := make([]rune, 0, len(s))
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			r = ' '
		}
		b = append(b, r)
		if len(b) >= max {
			break
		}
	}
	return string(b)
}

// TunnelMgr builds the manager of the tunnel exposure (also used by the
// rollback command).
func TunnelMgr(cfg config.Config, self, configPath string, run sysexec.Cmd) *tunnelaccess.Manager {
	port := 0
	if p := config.ListenPort(cfg.Server.HTTPS); p != "" {
		port, _ = strconv.Atoi(p)
	}
	return &tunnelaccess.Manager{Cfg: cfg.TunnelAccess, PortalPort: port,
		StateFile: filepath.Join(cfg.Helper.StateDir, "tunnel-pending.json"),
		Self:      self, ConfigPath: configPath, AuditLog: cfg.Admin.AuditLog, Run: run}
}

func (d *Direct) tunnelMgr() *tunnelaccess.Manager {
	self, err := os.Executable()
	if err != nil {
		self = "/usr/bin/nasportal"
	}
	return TunnelMgr(d.cfg, self, d.ConfigPath, d.run)
}

func (d *Direct) TunnelStatus(ctx context.Context) (model.TunnelStand, error) {
	return d.tunnelMgr().Status(ctx), nil
}
func (d *Direct) TunnelPreview(_ context.Context, level string) (model.TunnelPreview, error) {
	return d.tunnelMgr().Preview(level)
}
func (d *Direct) TunnelApply(ctx context.Context, level, class string) (model.TunnelApply, error) {
	return d.tunnelMgr().Apply(ctx, level, actorOf(ctx).User, class)
}
func (d *Direct) TunnelConfirm(ctx context.Context, id, token, class string) error {
	return d.tunnelMgr().Confirm(ctx, id, token, class)
}
func (d *Direct) TunnelBack(ctx context.Context, id string) error {
	return d.tunnelMgr().Revert(ctx, id)
}
func (d *Direct) TunnelPrepare(ctx context.Context) (model.TunnelPrepared, error) {
	return d.tunnelMgr().Prepare(ctx)
}
