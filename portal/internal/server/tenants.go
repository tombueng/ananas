package server

// Multi-tenancy. authed() resolves a tenant.Scope once per request. Everything that is
// not the device-level administrator is confined to the allow-list tenantRoutes: every
// other route answers 403, so a route that forgets to filter by tenant cannot leak
// system data (and a new route stays closed to tenants until listed). Tenant handlers
// check the scope themselves, and the root helper checks the acting account again.
//
// With [tenants] enabled = false nothing here is active: no tenant user can sign in,
// every sysadmin has the device-level scope and the routes answer 404.

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"nasportal/internal/auth"
	"nasportal/internal/model"
	"nasportal/internal/priv"
	"nasportal/internal/tenant"
)

// muxer is what the route functions need of a ServeMux.
type muxer interface {
	HandleFunc(pattern string, handler func(http.ResponseWriter, *http.Request))
}

// routeRecorder remembers every pattern registered through it (tests walk them).
type routeRecorder struct {
	mux      *http.ServeMux
	patterns []string
}

func (m *routeRecorder) HandleFunc(pattern string, h func(http.ResponseWriter, *http.Request)) {
	m.patterns = append(m.patterns, pattern)
	m.mux.HandleFunc(pattern, h)
}

// Routes lists the patterns of the last Handler() (tests).
func (s *Server) Routes() []string { return append([]string(nil), s.routes...) }

type tenantCache struct {
	mu sync.Mutex
	st tenant.State
	at time.Time
	ok bool
}

const tenantTTL = 5 * time.Second

func (s *Server) tenantsOn() bool { return s.cfg.Tenants.Enabled }

func (s *Server) tenantBackend() (priv.TenantBackend, bool) {
	if !s.tenantsOn() {
		return nil, false
	}
	b, ok := s.src.(priv.TenantBackend)
	return b, ok
}

// tenantState returns the tenant state (cached for a few seconds; the last known state counts if the helper is unreachable).
func (s *Server) tenantState(ctx context.Context) (tenant.State, bool) {
	b, ok := s.tenantBackend()
	if !ok {
		return tenant.State{}, false
	}
	c := &s.tenantC
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ok && time.Since(c.at) < tenantTTL {
		return c.st, true
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	st, err := b.TenantState(ctx)
	if err != nil {
		s.log.Printf("tenants: %v", err)
		return c.st, c.ok
	}
	c.st, c.at, c.ok = st, time.Now(), true
	return st, true
}

func (s *Server) forgetTenants() {
	s.tenantC.mu.Lock()
	s.tenantC.ok = false
	s.tenantC.mu.Unlock()
}

func (s *Server) isSysadmin(groups []string) bool {
	return auth.InAnyGroup(groups, s.cfg.Auth.AdminGroups)
}

// scopeOf resolves the scope of a session; ok is false when the account has no access at all.
func (s *Server) scopeOf(ctx context.Context, sess auth.Session) (tenant.Scope, bool) {
	if s.isSysadmin(sess.Groups) {
		sc := tenant.Scope{User: sess.User, Role: tenant.RoleSysadmin, Sysadmin: true}
		if sess.ActingTenant != "" && s.tenantsOn() {
			if st, ok := s.tenantState(ctx); ok {
				if t, found := st.Tenant(sess.ActingTenant); found {
					sc.Tenant, sc.Role, sc.ActingAs = t.ID, tenant.RoleAdmin, "admin"
					sc.Permissions = append([]tenant.Permission{}, tenant.AllPermissions...)
				} else {
					s.sessions.SetActingTenant(sess.Token, "") // the tenant is gone
				}
			}
		}
		return sc, true
	}
	if !s.tenantsOn() {
		return tenant.Scope{}, false
	}
	st, ok := s.tenantState(ctx)
	if !ok {
		return tenant.Scope{}, false
	}
	t, m, found := st.Resolve(sess.User)
	if !found || t.Disabled || m.Disabled {
		return tenant.Scope{}, false
	}
	perms := m.Permissions
	if m.Role == tenant.RoleAdmin {
		perms = tenant.AllPermissions
	}
	return tenant.Scope{User: sess.User, Tenant: t.ID, Role: m.Role, Permissions: append([]tenant.Permission{}, perms...)}, true
}

// mayLogin: administrators, and members of an active tenant when tenants are on.
func (s *Server) mayLogin(ctx context.Context, user string, groups []string) bool {
	if s.isSysadmin(groups) {
		return true
	}
	if !s.tenantsOn() {
		return false
	}
	_, ok := s.scopeOf(ctx, auth.Session{User: user, Groups: groups})
	return ok
}

type routeRule struct {
	perm   tenant.Permission
	admin  bool
	acting bool
	// self: not while a sysadmin acts in the tenant (it is about the own account)
	self bool
}

// tenantRoutes are all routes a tenant scope may call. Nothing else.
var tenantRoutes = map[string]routeRule{
	"GET /api/session":                                          {},
	"POST /api/logout":                                          {},
	"GET /api/desktop":                                          {},
	"PUT /api/desktop":                                          {},
	"GET /api/tenant":                                           {},
	"POST /api/tenant/leave":                                    {acting: true},
	"GET /api/tenant/users":                                     {perm: tenant.PermUsers, admin: true},
	"POST /api/tenant/users":                                    {perm: tenant.PermUsers, admin: true},
	"PATCH /api/tenant/users/{name}":                            {perm: tenant.PermUsers, admin: true},
	"DELETE /api/tenant/users/{name}":                           {perm: tenant.PermUsers, admin: true},
	"POST /api/tenant/users/{name}/password":                    {perm: tenant.PermUsers, admin: true},
	"POST /api/tenant/users/{name}/second-factor/reset":         {perm: tenant.PermUsers, admin: true},
	"POST /api/tenant/password":                                 {self: true},
	"GET /api/hosting/runtimes":                                 {perm: tenant.PermHosting},
	"GET /api/hosting/sites":                                    {perm: tenant.PermHosting},
	"POST /api/hosting/sites":                                   {perm: tenant.PermHosting},
	"GET /api/hosting/sites/{id}":                               {perm: tenant.PermHosting},
	"PATCH /api/hosting/sites/{id}":                             {perm: tenant.PermHosting},
	"DELETE /api/hosting/sites/{id}":                            {perm: tenant.PermHosting},
	"POST /api/hosting/sites/{id}/{action}":                     {perm: tenant.PermHosting},
	"GET /api/hosting/sites/{id}/logs":                          {perm: tenant.PermHosting},
	"GET /api/hosting/sites/{id}/stats":                         {perm: tenant.PermHosting},
	"GET /api/hosting/logs/sources":                             {perm: tenant.PermHosting},
	"GET /api/hosting/logs/query":                               {perm: tenant.PermHosting},
	"GET /api/hosting/logs/export":                              {perm: tenant.PermHosting},
	"GET /api/hosting/sites/{id}/domains/{domain}/check":        {perm: tenant.PermHosting},
	"POST /api/hosting/sites/{id}/domains/{domain}/certificate": {perm: tenant.PermHosting},
	"GET /api/hosting/sites/{id}/cron":                          {perm: tenant.PermHosting},
	"POST /api/hosting/sites/{id}/cron/{job}/run":               {perm: tenant.PermHosting},
	"GET /api/hosting/sites/{id}/databases":                     {perm: tenant.PermHosting},
	"POST /api/hosting/sites/{id}/databases":                    {perm: tenant.PermHosting},
	"DELETE /api/hosting/sites/{id}/databases/{name}":           {perm: tenant.PermHosting},
	"POST /api/hosting/sites/{id}/databases/{name}/password":    {perm: tenant.PermHosting},
	"POST /api/hosting/sites/{id}/databases/{name}/dump":        {perm: tenant.PermHosting},
	"POST /api/hosting/sites/{id}/databases/{name}/reveal":      {perm: tenant.PermHosting},
	"GET /api/hosting/sites/{id}/sftp":                          {perm: tenant.PermHosting},
	"GET /api/hosting/sites/{id}/sftp/log":                      {perm: tenant.PermHosting},
	"POST /api/hosting/sites/{id}/sftp/accounts":                {perm: tenant.PermHosting},
	"PUT /api/hosting/sites/{id}/sftp/accounts/{account}":       {perm: tenant.PermHosting},
	"DELETE /api/hosting/sites/{id}/sftp/accounts/{account}":    {perm: tenant.PermHosting},
	"GET /api/account/totp":                                     {self: true},
	"POST /api/account/totp/start":                              {self: true},
	"POST /api/account/totp/confirm":                            {self: true},
	"POST /api/account/totp/disable":                            {self: true},
	"POST /api/account/sessions/end":                            {self: true},
}

// TenantRoutes lists the allow-list (tests, documentation).
func TenantRoutes() []string {
	var out []string
	for p := range tenantRoutes {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// tenantAllowed decides whether a request outside the device level may run.
func tenantAllowed(r *http.Request, sc tenant.Scope) bool {
	rule, ok := tenantRoutes[r.Pattern]
	if !ok {
		return false
	}
	if rule.admin && !sc.IsAdmin() {
		return false
	}
	if rule.perm != "" && !sc.Has(rule.perm) {
		return false
	}
	if rule.acting && sc.ActingAs == "" {
		return false
	}
	if rule.self && sc.ActingAs != "" {
		return false
	}
	return true
}

// scopeInfo is the "scope" object of /api/session.
func (s *Server) scopeInfo(ctx context.Context, sess auth.Session) map[string]any {
	if !s.tenantsOn() {
		return nil
	}
	sc, ok := s.scopeOf(ctx, sess)
	if !ok {
		return nil
	}
	info := map[string]any{"kind": "system", "tenant": "", "role": string(sc.Role), "permissions": sc.Permissions,
		"sysadmin": sc.Sysadmin, "acting": sc.ActingAs != "", "acting_as": sc.ActingAs}
	if sc.Tenant != "" {
		info["kind"] = "tenant"
		info["tenant"] = sc.Tenant
		if st, ok := s.tenantState(ctx); ok {
			if t, found := st.Tenant(sc.Tenant); found {
				info["tenant_name"] = t.Name
			}
		}
	}
	return info
}

type userJSON struct {
	Name         string              `json:"name"`
	User         string              `json:"user"`
	FullName     string              `json:"full_name"`
	Role         tenant.Role         `json:"role"`
	Permissions  []tenant.Permission `json:"permissions"`
	Disabled     bool                `json:"disabled"`
	Created      string              `json:"created,omitempty"`
	Me           bool                `json:"me,omitempty"`
	SecondFactor bool                `json:"second_factor,omitempty"`
}

type tenantJSON struct {
	tenant.Tenant
	Users  []userJSON `json:"users"`
	Folder string     `json:"folder"`
}

func toUsers(ms []tenant.Membership, me string) []userJSON {
	out := make([]userJSON, 0, len(ms))
	for _, m := range ms {
		perms := m.Permissions
		if m.Role == tenant.RoleAdmin {
			perms = tenant.AllPermissions
		}
		out = append(out, userJSON{Name: m.Local(), User: m.User, FullName: m.FullName, Role: m.Role,
			Permissions: perms, Disabled: m.Disabled, Created: m.Created, Me: m.User == me})
	}
	return out
}

func (s *Server) tenantView(st tenant.State, t tenant.Tenant) tenantJSON {
	return tenantJSON{Tenant: t, Users: toUsers(st.MembersOf(t.ID), ""), Folder: strings.TrimRight(s.cfg.Tenants.Base, "/") + "/" + t.ID}
}

// tctx is the context for calls to the helper: the actor carries the tenant fields.
func (s *Server) tctx(r *http.Request, sess auth.Session) context.Context { return s.actx(r, sess) }

func (s *Server) tenantAPIRoutes(mux muxer) {
	a := s.authed
	be := func(w http.ResponseWriter) (priv.TenantBackend, bool) {
		b, ok := s.tenantBackend()
		if !ok {
			writeErr(w, http.StatusNotFound, string(model.KindUnavailable), "tenants are not available")
		}
		return b, ok
	}
	sysOnly := func(w http.ResponseWriter, r *http.Request) bool {
		if err := tenant.FromContext(r.Context()).RequireSystem(); err != nil {
			s.writeModelErr(w, err)
			return false
		}
		return true
	}
	apply := func(w http.ResponseWriter, ctx context.Context, b priv.TenantBackend, req tenant.Request) (tenant.Result, bool) {
		res, err := b.TenantApply(ctx, req)
		s.forgetTenants()
		if err != nil {
			s.writeModelErr(w, err)
			return res, false
		}
		return res, true
	}

	mux.HandleFunc("GET /api/tenants", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		b, ok := be(w)
		if !ok || !sysOnly(w, r) {
			return
		}
		st, err := b.TenantState(r.Context())
		if err != nil {
			s.writeModelErr(w, err)
			return
		}
		list := make([]tenantJSON, 0, len(st.Tenants))
		for _, t := range st.Tenants {
			list = append(list, s.tenantView(st, t))
		}
		sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
		writeJSON(w, http.StatusOK, map[string]any{"tenants": list, "permissions": tenant.AllPermissions,
			"base": s.cfg.Tenants.Base})
	}))
	mux.HandleFunc("POST /api/tenants", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		b, ok := be(w)
		if !ok || !sysOnly(w, r) {
			return
		}
		var body struct {
			ID     string         `json:"id"`
			Name   string         `json:"name"`
			Limits *tenant.Limits `json:"limits"`
			Admin  *struct {
				Name     string `json:"name"`
				FullName string `json:"full_name"`
				Password string `json:"password"`
			} `json:"admin"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		ctx := s.tctx(r, sess)
		res, ok := apply(w, ctx, b, tenant.Request{Action: tenant.ActTenantCreate, Tenant: body.ID, Name: body.Name, Limits: body.Limits})
		if !ok {
			return
		}
		if body.Admin != nil {
			fn := body.Admin.FullName
			_, ok := apply(w, ctx, b, tenant.Request{Action: tenant.ActUserCreate, Tenant: body.ID, Name: body.Admin.Name,
				FullName: &fn, Password: body.Admin.Password, Role: tenant.RoleAdmin})
			if !ok {
				return // the tenant exists; the error says why the administrator could not be created
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": body.ID, "warnings": res.Warnings})
	}))
	mux.HandleFunc("GET /api/tenants/{id}", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		b, ok := be(w)
		if !ok || !sysOnly(w, r) {
			return
		}
		st, err := b.TenantState(r.Context())
		if err != nil {
			s.writeModelErr(w, err)
			return
		}
		t, found := st.Tenant(r.PathValue("id"))
		if !found {
			writeErr(w, http.StatusNotFound, "notfound", "tenant does not exist")
			return
		}
		writeJSON(w, http.StatusOK, s.tenantView(st, t))
	}))
	mux.HandleFunc("PATCH /api/tenants/{id}", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		b, ok := be(w)
		if !ok || !sysOnly(w, r) {
			return
		}
		var body struct {
			Name     string         `json:"name"`
			Limits   *tenant.Limits `json:"limits"`
			Disabled *bool          `json:"disabled"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		id := r.PathValue("id")
		res, ok := apply(w, s.tctx(r, sess), b, tenant.Request{Action: tenant.ActTenantUpdate, Tenant: id, Name: body.Name,
			Limits: body.Limits, Disabled: body.Disabled})
		if !ok {
			return
		}
		if body.Disabled != nil && *body.Disabled {
			s.endTenantSessions(id)
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "warnings": res.Warnings})
	}))
	mux.HandleFunc("DELETE /api/tenants/{id}", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		b, ok := be(w)
		if !ok || !sysOnly(w, r) {
			return
		}
		id := r.PathValue("id")
		res, ok := apply(w, s.tctx(r, sess), b, tenant.Request{Action: tenant.ActTenantDelete, Tenant: id,
			Confirm: r.URL.Query().Get("confirm")})
		if !ok {
			return
		}
		s.sessions.ClearActingTenant(id)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "warnings": res.Warnings})
	}))
	mux.HandleFunc("POST /api/tenants/{id}/enter", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		b, ok := be(w)
		if !ok || !sysOnly(w, r) {
			return
		}
		id := r.PathValue("id")
		ctx := priv.WithActor(r.Context(), model.Actor{User: sess.User, IP: clientIP(r), Tenant: id, ActingAs: "admin"})
		if _, ok := apply(w, ctx, b, tenant.Request{Action: tenant.ActTenantEnter, Tenant: id}); !ok {
			return
		}
		s.sessions.SetActingTenant(sess.Token, id)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "tenant": id})
	}))
	mux.HandleFunc("POST /api/tenant/leave", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		b, ok := be(w)
		if !ok {
			return
		}
		sc := tenant.FromContext(r.Context())
		if sc.ActingAs == "" || sc.Tenant == "" {
			writeErr(w, http.StatusConflict, "conflict", "you are not acting in a tenant")
			return
		}
		ctx := priv.WithActor(r.Context(), model.Actor{User: sess.User, IP: clientIP(r), Tenant: sc.Tenant, ActingAs: sc.ActingAs})
		if _, ok := apply(w, ctx, b, tenant.Request{Action: tenant.ActTenantLeave, Tenant: sc.Tenant}); !ok {
			return
		}
		s.sessions.SetActingTenant(sess.Token, "")
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	}))

	inTenant := func(w http.ResponseWriter, r *http.Request) (tenant.Scope, bool) {
		sc := tenant.FromContext(r.Context())
		if sc.Tenant == "" {
			writeErr(w, http.StatusBadRequest, "invalid", "enter a tenant first")
			return sc, false
		}
		return sc, true
	}
	userAdmin := func(w http.ResponseWriter, r *http.Request) (tenant.Scope, bool) {
		sc, ok := inTenant(w, r)
		if !ok {
			return sc, false
		}
		if err := sc.RequireAdmin(); err != nil {
			s.writeModelErr(w, err)
			return sc, false
		}
		if err := sc.RequirePermission(tenant.PermUsers); err != nil {
			s.writeModelErr(w, err)
			return sc, false
		}
		return sc, true
	}
	mux.HandleFunc("GET /api/tenant", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		sc, ok := inTenant(w, r)
		if !ok {
			return
		}
		st, ok := s.tenantState(r.Context())
		if !ok {
			writeErr(w, http.StatusServiceUnavailable, string(model.KindUnavailable), "tenants are not available")
			return
		}
		t, found := st.Tenant(sc.Tenant)
		if !found {
			writeErr(w, http.StatusNotFound, "notfound", "tenant does not exist")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"tenant": t, "role": sc.Role, "permissions": sc.Permissions,
			"users": len(st.MembersOf(t.ID)), "acting": sc.ActingAs != "", "folder": s.tenantView(st, t).Folder})
	}))
	mux.HandleFunc("GET /api/tenant/users", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		sc, ok := userAdmin(w, r)
		if !ok {
			return
		}
		st, ok := s.tenantState(r.Context())
		if !ok {
			writeErr(w, http.StatusServiceUnavailable, string(model.KindUnavailable), "tenants are not available")
			return
		}
		t, _ := st.Tenant(sc.Tenant)
		users := toUsers(st.MembersOf(sc.Tenant), sess.User)
		for i := range users {
			if ts, err := s.src.TOTPStatus(r.Context(), users[i].User); err == nil {
				users[i].SecondFactor = ts.Enabled
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"users": users,
			"limits": t.Limits, "permissions": tenant.AllPermissions, "tenant": t.ID, "tenant_name": t.Name,
			"min_password": s.cfg.Accounts.MinPassword})
	}))
	mux.HandleFunc("POST /api/tenant/users", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		sc, ok := userAdmin(w, r)
		if !ok {
			return
		}
		b, ok := be(w)
		if !ok {
			return
		}
		var body struct {
			Name        string              `json:"name"`
			FullName    string              `json:"full_name"`
			Password    string              `json:"password"`
			Role        tenant.Role         `json:"role"`
			Permissions []tenant.Permission `json:"permissions"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		fn := body.FullName
		if _, ok := apply(w, s.tctx(r, sess), b, tenant.Request{Action: tenant.ActUserCreate, Tenant: sc.Tenant, Name: body.Name,
			FullName: &fn, Password: body.Password, Role: body.Role, Permissions: body.Permissions}); ok {
			writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		}
	}))
	mux.HandleFunc("PATCH /api/tenant/users/{name}", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		sc, ok := userAdmin(w, r)
		if !ok {
			return
		}
		b, ok := be(w)
		if !ok {
			return
		}
		var body struct {
			FullName    *string             `json:"full_name"`
			Role        tenant.Role         `json:"role"`
			Permissions []tenant.Permission `json:"permissions"`
			Disabled    *bool               `json:"disabled"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		name := r.PathValue("name")
		if _, ok := apply(w, s.tctx(r, sess), b, tenant.Request{Action: tenant.ActUserUpdate, Tenant: sc.Tenant, Name: name,
			FullName: body.FullName, Role: body.Role, Permissions: body.Permissions, Disabled: body.Disabled}); !ok {
			return
		}
		if linux, err := tenant.LinuxName(sc.Tenant, name); err == nil {
			if body.Disabled != nil && *body.Disabled {
				s.endSessions(linux, "", "account disabled")
			} else {
				s.forgetAccount(linux)
			}
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}))
	mux.HandleFunc("DELETE /api/tenant/users/{name}", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		sc, ok := userAdmin(w, r)
		if !ok {
			return
		}
		b, ok := be(w)
		if !ok {
			return
		}
		name := r.PathValue("name")
		q := r.URL.Query()
		if _, ok := apply(w, s.tctx(r, sess), b, tenant.Request{Action: tenant.ActUserDelete, Tenant: sc.Tenant, Name: name,
			Confirm: q.Get("confirm"), DeleteHome: q.Get("delete_home") == "1"}); !ok {
			return
		}
		if linux, err := tenant.LinuxName(sc.Tenant, name); err == nil {
			s.endSessions(linux, "", "account deleted")
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}))
	mux.HandleFunc("POST /api/tenant/users/{name}/password", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		sc, ok := userAdmin(w, r)
		if !ok {
			return
		}
		b, ok := be(w)
		if !ok {
			return
		}
		var body struct {
			Password string `json:"password"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		name := r.PathValue("name")
		linux, lerr := tenant.LinuxName(sc.Tenant, name)
		if lerr == nil && linux == sess.User {
			// a hijacked session must not set the password without knowing the current one
			writeErr(w, http.StatusForbidden, "denied", "use the account settings to change your own password")
			return
		}
		if _, ok := apply(w, s.tctx(r, sess), b, tenant.Request{Action: tenant.ActUserPassword, Tenant: sc.Tenant, Name: name,
			Password: body.Password}); !ok {
			return
		}
		if lerr == nil {
			s.endSessions(linux, sess.Token, "password reset")
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}))
	mux.HandleFunc("POST /api/tenant/users/{name}/second-factor/reset", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		sc, ok := userAdmin(w, r)
		if !ok {
			return
		}
		b, ok := be(w)
		if !ok {
			return
		}
		name := r.PathValue("name")
		linux, err := tenant.LinuxName(sc.Tenant, name)
		if err != nil {
			s.writeModelErr(w, err)
			return
		}
		if linux == sess.User {
			writeErr(w, http.StatusForbidden, "denied", "use the account settings for your own second factor")
			return
		}
		if _, ok := apply(w, s.tctx(r, sess), b, tenant.Request{Action: tenant.ActUserMFAReset, Tenant: sc.Tenant, Name: name}); !ok {
			return
		}
		s.endSessions(linux, "", "second factor reset")
		s.revokeDevices(r.Context(), model.Actor{User: sess.User, IP: clientIP(r)}, linux, "Zweiter Faktor zurückgesetzt")
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}))
	mux.HandleFunc("POST /api/tenant/password", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		sc, ok := inTenant(w, r)
		if !ok {
			return
		}
		b, ok := be(w)
		if !ok {
			return
		}
		var body struct {
			Current  string `json:"current"`
			Password string `json:"password"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		// the current-password check is a password guess like the login: same limits and delay
		ip := clientIP(r)
		if !s.loginAttempt(w, ip, sess.User) {
			return
		}
		release, ok := s.loginGate.Enter(ipKey(ip))
		if !ok {
			s.writeRateLimit(w, 2)
			return
		}
		_, err := s.src.Authenticate(priv.WithActor(r.Context(), model.Actor{User: sess.User, IP: ip}), sess.User, body.Current)
		release()
		if err != nil {
			time.Sleep(400 * time.Millisecond) // slow down guessing
			writeErr(w, http.StatusForbidden, "denied", "the current password is wrong")
			return
		}
		s.ipLimit.Refund("ip:" + ipKey(ip))
		s.userLimit.Reset("user:" + strings.ToLower(sess.User))
		_, local, _ := tenant.SplitName(sess.User)
		// the actor is the account itself; the helper lets only tenant admins set passwords, so this uses the self-service action
		if _, ok := apply(w, s.tctx(r, sess), b, tenant.Request{Action: tenant.ActSelfPassword, Tenant: sc.Tenant, Name: local, Password: body.Password}); ok {
			s.endSessions(sess.User, sess.Token, "password changed")
			writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		}
	}))
}

// endTenantSessions ends the sessions of all members of a disabled tenant.
func (s *Server) endTenantSessions(id string) {
	st, ok := s.tenantState(context.Background())
	if !ok {
		return
	}
	for _, m := range st.MembersOf(id) {
		s.endSessions(m.User, "", "tenant disabled")
	}
	s.sessions.ClearActingTenant(id)
}

// isTenantAccount: the account is a member of a tenant (tenants on); whether it is active is decided in scopeOf.
func (s *Server) isTenantAccount(ctx context.Context, user string) bool {
	if !s.tenantsOn() {
		return false
	}
	st, ok := s.tenantState(ctx)
	if !ok {
		return false
	}
	_, ok = st.Member(user)
	return ok
}
