package mock

// Simulated tenants for the demo and the tests: the same tenant.Service as the
// root helper, with a Host that keeps the accounts in the mock login files, so
// the rules (names, groups, rights) behave exactly like on the NAS.

import (
	"context"
	"encoding/json"
	"sync"

	"nasportal/internal/accounts"
	"nasportal/internal/audit"
	"nasportal/internal/auth"
	"nasportal/internal/model"
	"nasportal/internal/priv"
	"nasportal/internal/tenant"
)

var _ priv.TenantBackend = (*Source)(nil)

type tenantMock struct {
	once sync.Once
	svc  *tenant.Service
}

func (s *Source) tenantService() (*tenant.Service, error) {
	if !s.cfg.Tenants.Enabled {
		return nil, model.Errorf(model.KindUnavailable, "tenants are switched off ([tenants] enabled)")
	}
	t := &s.tenantData
	t.once.Do(func() {
		t.svc = &tenant.Service{Store: &tenant.Store{}, Host: mockTenantHost{s}, Base: s.cfg.Tenants.Base,
			MinPassword: s.cfg.Accounts.MinPassword}
		s.seedTenants(t.svc)
	})
	return t.svc, nil
}

// seedTenants creates one demo tenant so the pages have something to show.
func (s *Source) seedTenants(svc *tenant.Service) {
	ctx := priv.WithActor(context.Background(), model.Actor{User: "admin", IP: "127.0.0.1"})
	actor := model.Actor{User: "admin"}
	apply := func(r tenant.Request) { _, _ = svc.Apply(ctx, actor, r) }
	apply(tenant.Request{Action: tenant.ActTenantCreate, Tenant: "meier", Name: "Familie Meier",
		Limits: &tenant.Limits{Users: 5, Sites: 3, Apps: 4, RAMMB: 2048, DiskGB: 50, CPUPercent: 100}})
	name := "Anna Meier"
	apply(tenant.Request{Action: tenant.ActUserCreate, Tenant: "meier", Name: "anna", FullName: &name,
		Password: "demo-Meier-Anna-1", Role: tenant.RoleAdmin})
	name = "Ben Meier"
	apply(tenant.Request{Action: tenant.ActUserCreate, Tenant: "meier", Name: "ben", FullName: &name,
		Password: "demo-Meier-Ben-1", Role: tenant.RoleUser, Permissions: []tenant.Permission{tenant.PermFiles}})
	apply(tenant.Request{Action: tenant.ActTenantCreate, Tenant: "werkstatt", Name: "Werkstatt Huber",
		Limits: &tenant.Limits{Users: 3}})
}

func (s *Source) TenantState(context.Context) (tenant.State, error) {
	svc, err := s.tenantService()
	if err != nil {
		return tenant.State{}, err
	}
	return svc.State()
}

func (s *Source) TenantApply(ctx context.Context, r tenant.Request) (res tenant.Result, err error) {
	svc, err := s.tenantService()
	if err != nil {
		return tenant.Result{}, err
	}
	a, _ := priv.ActorFrom(ctx)
	res, err = svc.Apply(ctx, a, r)
	// like the helper: audit the change, never the password
	params := map[string]any{}
	if b, merr := json.Marshal(map[string]any{"tenant": r}); merr == nil {
		_ = json.Unmarshal(b, &params)
	}
	op := "tenant.apply"
	if r.Action == tenant.ActTenantEnter || r.Action == tenant.ActTenantLeave {
		op = r.Action
	}
	s.admin().audit.Write(a, op, audit.Clean(params), err, "")
	return res, err
}

type mockTenantHost struct{ s *Source }

func (h mockTenantHost) mgr() *accounts.Manager {
	return &accounts.Manager{Cfg: accounts.Config{AdminGroups: h.s.cfg.Auth.AdminGroups, MinUID: 1033, NoLogin: "/usr/sbin/nologin"}, Files: h.s.files}
}
func (h mockTenantHost) IsSysadmin(user string) bool {
	_, admin, ok := h.mgr().Lookup(user)
	return ok && admin
}
func (h mockTenantHost) UserInfo(user string) (string, bool) {
	pg, _, ok := h.mgr().Lookup(user)
	return pg, ok
}
func (h mockTenantHost) GroupExists(g string) bool { return h.mgr().GroupExists(g) }
func (h mockTenantHost) CreateGroup(_ context.Context, g string) error {
	h.s.files.addGroup(g)
	return nil
}
func (h mockTenantHost) DeleteGroup(_ context.Context, g string) error {
	h.s.files.removeGroup(g)
	return nil
}
func (h mockTenantHost) CreateFolder(context.Context, string, string) error { return nil }
func (h mockTenantHost) CreateUser(ctx context.Context, u tenant.HostUser) error {
	gid, ok := h.s.files.groupID(u.PrimaryGroup)
	if !ok {
		return model.Errorf(model.KindUnavailable, "group %q is missing", u.PrimaryGroup)
	}
	uid := 5000
	h.s.mu.Lock()
	for _, x := range h.s.tenantUIDs {
		if x >= uid {
			uid = x + 1
		}
	}
	h.s.tenantUIDs = append(h.s.tenantUIDs, uid)
	h.s.mu.Unlock()
	h.s.files.add(u.Name, uid, u.Password, nil)
	h.s.files.set(u.Name, func(e *mockLogin) { e.gid = gid })
	_ = h.s.accessService().NewUser(u.Name)
	return nil
}
func (h mockTenantHost) SetPassword(_ context.Context, user, password string) error {
	hh, _ := hashPW(password)
	h.s.files.set(user, func(e *mockLogin) { e.hash = hh })
	return nil
}
func (h mockTenantHost) SetLocked(_ context.Context, user string, lock bool) error {
	h.s.files.set(user, func(e *mockLogin) { e.locked = lock })
	return nil
}
func (h mockTenantHost) DeleteUser(_ context.Context, user string, _ bool) error {
	h.s.files.remove(user)
	return nil
}

func (h mockTenantHost) ResetSecondFactor(_ context.Context, user string) error {
	return h.s.totpStore().Reset(user)
}

// SetQuota keeps the limit in the demo quota state. Like on the device it fails while
// quotas are off (the tenant is created anyway; "Apply limits" sets it later).
func (h mockTenantHost) SetQuota(_ context.Context, tenantID string, gb int) error {
	m := &h.s.quotaDemo
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.enabled {
		return model.Errorf(model.KindConflict, "quotas are not enabled on /volume1")
	}
	if m.limits == nil {
		m.limits, m.warn = map[string]uint64{}, map[string]int{}
	}
	m.limits["tenant:"+tenantID] = uint64(gb) * gib
	return nil
}

func hashPW(pw string) (string, error) { return auth.HashSHA512(pw, auth.RandomToken(9)[:12]) }
