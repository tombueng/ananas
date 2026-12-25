package mock

// Sign-in origin rules and tunnel exposure in the demo: same packages and
// safety checks as the helper, kept in memory.

import (
	"context"
	"crypto/subtle"
	"strconv"
	"sync"
	"time"

	"nasportal/internal/access"
	"nasportal/internal/auth"
	"nasportal/internal/config"
	"nasportal/internal/model"
	"nasportal/internal/priv"
	"nasportal/internal/tunnelaccess"
)

var (
	_ priv.AccessBackend = (*Source)(nil)
	_ priv.TunnelBackend = (*Source)(nil)
)

type accessState struct {
	once sync.Once
	svc  *access.Service

	mu      sync.Mutex
	level   string
	pending *model.TunnelPending
	token   string
	ready   bool // firewall prepared (the demo starts with an old firewall)
}

func (s *Source) accessService() *access.Service {
	z := &s.accessData
	z.once.Do(func() {
		z.svc = &access.Service{Store: &access.Store{}, Accounts: func(ctx context.Context) ([]access.Account, error) {
			acc, _ := s.Accounts(ctx)
			out := []access.Account{}
			for _, u := range acc.Users {
				out = append(out, access.Account{Name: u.Name, Admin: u.Admin, Blocked: u.Locked})
			}
			return out, nil
		}}
		z.level = model.LevelOnlyBackup
		// the demo starts with a few different rules (the rest: from everywhere)
		_ = z.svc.Store.Set("alice", access.All())
		_ = z.svc.Store.Set("svetlana", model.LoginRule{Allowed: []string{"lan"}, Exceptions: []string{}})
		_ = z.svc.Store.Set("wartung", model.LoginRule{Allowed: []string{"lan", "tunnel"}, Exceptions: []string{"192.0.2.0/24"}})
	})
	return z.svc
}

// zugangRegel is the rule of a login account (nil = all origins).
func (s *Source) accessRule(user string) *model.LoginRule {
	r, err := s.accessService().Store.Rule(user)
	if err != nil {
		return &model.LoginRule{Allowed: []string{}, Exceptions: []string{}}
	}
	return r
}

func (s *Source) OriginSet(ctx context.Context, user string, r model.LoginRule) (err error) {
	defer func() { s.audit(ctx, "origin.set", map[string]any{"name": user, "origin": r}, err, "") }()
	return s.accessService().Set(ctx, user, r)
}

func (s *Source) OriginDefault(ctx context.Context, r model.LoginRule) (err error) {
	defer func() { s.audit(ctx, "origin.default", map[string]any{"origin": r}, err, "") }()
	return s.accessService().SetDefault(r)
}

func (s *Source) OriginAudit(ctx context.Context, ev model.OriginEvent) error {
	switch ev.Action {
	case "rejected", "session_ended":
	default:
		return model.Errorf(model.KindInvalid, "unknown event %q", ev.Action)
	}
	s.audit(ctx, "origin."+ev.Action, map[string]any{"user": ev.User, "class": ev.Class, "address": ev.IP, "reason": ev.Reason}, nil, "")
	return nil
}

// ---------------- tunnel exposure ----------------

func (s *Source) tunnelParams() tunnelaccess.Params {
	tz := s.cfg.TunnelAccess
	port := 5001
	if p := config.ListenPort(s.cfg.Server.HTTPS); p != "" {
		port, _ = strconv.Atoi(p)
	}
	apps := tz.AppPorts
	if len(apps) == 0 {
		apps = []int{5011}
	}
	return tunnelaccess.Params{Table: tz.Table, Chain: tz.Chain, Peer: tz.Peer, PortalPorts: []int{port}, AppPorts: apps,
		Blocked: tz.BlockedPorts}
}

func (s *Source) tunnelSecs() int {
	if n := s.cfg.TunnelAccess.ConfirmSeconds; n > 0 {
		return n
	}
	return 90
}

// tunnelTick rolls an unconfirmed change back once its time is up.
func (s *Source) tunnelTick() {
	z := &s.accessData
	if z.pending != nil && time.Now().Unix() > z.pending.Deadline {
		z.level, z.pending, z.token = z.pending.Alt, nil, ""
		s.audit(context.Background(), "tunnel.rollback", map[string]any{"reason": "not confirmed in time"}, nil, "")
	}
}

func (s *Source) TunnelStatus(context.Context) (model.TunnelStand, error) {
	s.accessService()
	z := &s.accessData
	z.mu.Lock()
	defer z.mu.Unlock()
	s.tunnelTick()
	p := s.tunnelParams()
	st := model.TunnelStand{Available: z.ready, State: "ok", Level: z.level, File: s.cfg.TunnelAccess.File, Table: s.cfg.TunnelAccess.Table,
		Chain: s.cfg.TunnelAccess.Chain, Peer: s.cfg.TunnelAccess.Peer, PortalPorts: p.PortalPorts, AppPorts: p.AppPorts,
		BlockedPorts: append([]int{}, p.Blocked...), Confirm: s.tunnelSecs(), Rules: map[string]string{}}
	for _, lv := range tunnelaccess.Levels {
		if l, err := tunnelaccess.Rules(lv, p); err == nil {
			txt := ""
			for i, x := range l {
				if i > 0 {
					txt += "\n"
				}
				txt += x
			}
			st.Rules[lv] = txt
		}
	}
	if !z.ready {
		st.State, st.Preparable = "not_prepared", true
		st.Technology = "nft list chain " + st.Table + " " + st.Chain + ": Error: No such file or directory"
		st.Failure = st.Technology
	}
	if z.pending != nil {
		c := *z.pending
		st.Pending, st.Level = &c, c.Fresh
	}
	return st, nil
}

func (s *Source) TunnelPreview(_ context.Context, level string) (model.TunnelPreview, error) {
	if !tunnelaccess.ValidLevel(level) {
		return model.TunnelPreview{}, model.Errorf(model.KindInvalid, "unknown level %q", level)
	}
	txt, err := tunnelaccess.Render(level, s.tunnelParams())
	if err != nil {
		return model.TunnelPreview{}, model.Errorf(model.KindInvalid, "%v", err)
	}
	m := &tunnelaccess.Manager{Cfg: config.TunnelAccess{File: "/demo", Table: s.cfg.TunnelAccess.Table, Chain: s.cfg.TunnelAccess.Chain,
		Peer: s.cfg.TunnelAccess.Peer, ConfirmSeconds: s.tunnelSecs()}, PortalPort: s.tunnelParams().PortalPorts[0]}
	v, err := m.Preview(level)
	if err != nil {
		return v, err
	}
	v.Rules = txt
	return v, nil
}

func (s *Source) TunnelApply(ctx context.Context, level, class string) (ap model.TunnelApply, err error) {
	defer func() { s.audit(ctx, "tunnel.apply", map[string]any{"level": level, "class": class}, err, "") }()
	v, err := s.TunnelPreview(ctx, level)
	if err != nil {
		return ap, err
	}
	s.accessService()
	z := &s.accessData
	z.mu.Lock()
	defer z.mu.Unlock()
	s.tunnelTick()
	if !z.ready {
		return ap, model.Errorf(model.KindConflict, "the firewall is not prepared")
	}
	if z.pending != nil {
		return ap, model.Errorf(model.KindConflict, "a change is waiting for confirmation")
	}
	if level == z.level {
		return ap, model.Errorf(model.KindConflict, "the level is already %s", level)
	}
	a, _ := priv.ActorFrom(ctx)
	now := time.Now()
	p := &model.TunnelPending{ID: "demo" + strconv.FormatInt(now.Unix(), 36), Fresh: level, Alt: z.level, From: a.User, Class: class,
		Created: now.Unix(), Deadline: now.Add(time.Duration(s.tunnelSecs()) * time.Second).Unix()}
	z.pending, z.token = p, auth.RandomToken(12)
	return model.TunnelApply{Pending: *p, Token: z.token, Rules: v.Rules}, nil
}

func (s *Source) TunnelConfirm(ctx context.Context, id, token, class string) (err error) {
	defer func() { s.audit(ctx, "tunnel.confirm", map[string]any{"id": id, "class": class}, err, "") }()
	s.accessService()
	z := &s.accessData
	z.mu.Lock()
	defer z.mu.Unlock()
	s.tunnelTick()
	if z.pending == nil || z.pending.ID != id {
		return model.Errorf(model.KindNotFound, "no change waiting for confirmation")
	}
	if subtle.ConstantTimeCompare([]byte(token), []byte(z.token)) != 1 {
		return model.Errorf(model.KindDenied, "wrong confirmation token")
	}
	if z.pending.Class == "tunnel" && class != "tunnel" {
		return model.Errorf(model.KindDenied, "confirm from the tunnel (the change was made through it)")
	}
	z.level, z.pending, z.token = z.pending.Fresh, nil, ""
	return nil
}

func (s *Source) TunnelBack(ctx context.Context, id string) (err error) {
	defer func() { s.audit(ctx, "tunnel.revert", map[string]any{"id": id}, err, "") }()
	s.accessService()
	z := &s.accessData
	z.mu.Lock()
	defer z.mu.Unlock()
	if z.pending == nil || z.pending.ID != id {
		return model.Errorf(model.KindNotFound, "no change waiting for confirmation")
	}
	z.level, z.pending, z.token = z.pending.Alt, nil, ""
	return nil
}

func (s *Source) TunnelPrepare(ctx context.Context) (res model.TunnelPrepared, err error) {
	defer func() { s.audit(ctx, "tunnel.prepare", nil, err, "") }()
	s.accessService()
	z := &s.accessData
	z.mu.Lock()
	defer z.mu.Unlock()
	if !z.ready {
		z.ready = true
		res = model.TunnelPrepared{Changed: true, Loaded: true, Backup: s.cfg.TunnelAccess.PreparationFile + ".vor-zugang"}
	}
	return res, nil
}
