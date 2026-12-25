package server

// Multi-tenancy: files, disk quotas and the activity view. The tenant always comes from
// the scope, never from the request (except for the device-level sysadmin).

import (
	"context"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"nasportal/internal/auth"
	"nasportal/internal/catalog"
	"nasportal/internal/model"
	"nasportal/internal/priv"
	"nasportal/internal/tenant"
)

// explorerTenantPatterns are the file explorer routes a tenant scope may call (permission "files").
// The root helper gives a tenant account exactly one root, its tenant folder, whatever the request names.
var explorerTenantPatterns = []string{
	"GET /api/explorer/shares", "GET /api/explorer/list", "GET /api/explorer/search",
	"GET /api/explorer/file", "HEAD /api/explorer/file", "GET /api/explorer/zip",
	"POST /api/explorer/upload", "POST /api/explorer/folder", "POST /api/explorer/rename",
	"POST /api/explorer/move", "POST /api/explorer/delete",
}

func init() {
	// not while a sysadmin acts in the tenant: tenant files are reached with the tenant accounts' rights only
	for _, p := range explorerTenantPatterns {
		tenantRoutes[p] = routeRule{perm: tenant.PermFiles, self: true}
	}
	tenantRoutes["GET /api/tenant/usage"] = routeRule{}
	tenantRoutes["GET /api/tenant/activity"] = routeRule{admin: true}
	tenantRoutes["GET /api/tenant/apps"] = routeRule{perm: tenant.PermApps, admin: true}
}

type quotaCache struct {
	mu sync.Mutex
	ov model.QuotaOverview
	at time.Time
	ok bool
}

const quotaTTL = 30 * time.Second

// quotaOverview returns the btrfs quota overview (cached: it runs several btrfs commands).
func (s *Server) quotaOverview(ctx context.Context) (model.QuotaOverview, bool) {
	b, ok := s.src.(priv.QuotaBackend)
	if !ok {
		return model.QuotaOverview{}, false
	}
	c := &s.tenantQ
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ok && time.Since(c.at) < quotaTTL {
		return c.ov, true
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	ov, err := b.QuotaOverview(ctx)
	if err != nil {
		return c.ov, c.ok
	}
	c.ov, c.at, c.ok = ov, time.Now(), true
	return ov, true
}

func (s *Server) forgetQuotas() {
	s.tenantQ.mu.Lock()
	s.tenantQ.ok = false
	s.tenantQ.mu.Unlock()
}

// tenantQuota is what the interface shows per tenant.
type tenantQuota struct {
	DiskGB    int     `json:"disk_gb"` // the configured limit (0 = none)
	Used      uint64  `json:"used"`
	UsedKnown bool    `json:"used_known"`
	Limit     uint64  `json:"limit"`
	Percent   float64 `json:"percent"`
	// State: ok, warn, full, nolimit, unavailable, none
	State       string `json:"state"`
	Reason      string `json:"reason,omitempty"` // quota_disabled, not_subvolume, not_btrfs, no_data
	WarnPercent int    `json:"warn_percent"`
	Enforced    bool   `json:"enforced"`
	Mismatch    bool   `json:"mismatch,omitempty"`
	Rescan      bool   `json:"rescan,omitempty"`
}

func quotaOfTenant(t tenant.Tenant, ov model.QuotaOverview, have bool) tenantQuota {
	q := tenantQuota{DiskGB: t.Limits.DiskGB, State: "none", WarnPercent: ov.WarnDefault}
	if !have {
		if q.DiskGB > 0 {
			q.State, q.Reason = "unavailable", "no_data"
		}
		return q
	}
	for _, g := range ov.Targets {
		if g.ID != "tenant:"+t.ID {
			continue
		}
		q.WarnPercent = g.WarnPercent
		q.State, q.Reason = g.State, g.Reason
		if g.State != "unavailable" {
			q.Used, q.UsedKnown, q.Limit, q.Percent = g.Used, true, g.Limit, g.Percent
			q.Enforced = g.Limit > 0
			q.Mismatch = q.Enforced && q.DiskGB > 0 && g.Limit != uint64(q.DiskGB)<<30
		}
		for _, m := range ov.Mounts {
			if m.Mount == g.Mount {
				q.Rescan = m.Rescan
			}
		}
		return q
	}
	if q.DiskGB > 0 {
		q.State, q.Reason = "unavailable", "not_subvolume"
	}
	return q
}

// tenantQuotaOf: the quota numbers of one tenant.
func (s *Server) tenantQuotaOf(ctx context.Context, t tenant.Tenant) tenantQuota {
	ov, have := s.quotaOverview(ctx)
	return quotaOfTenant(t, ov, have && ov.Available)
}

// quotaMount finds the btrfs mount the tenant folders live on ("" when they are not on btrfs subvolumes).
func quotaMount(ov model.QuotaOverview, base string) (string, bool) {
	for _, g := range ov.Targets {
		if g.Kind == "tenant" && g.Mount != "" {
			return g.Mount, true
		}
	}
	best := ""
	for _, m := range ov.Mounts {
		if (base == m.Mount || strings.HasPrefix(base, strings.TrimRight(m.Mount, "/")+"/")) && len(m.Mount) > len(best) {
			best = m.Mount
		}
	}
	return best, best != ""
}

func (s *Server) tenantQuotaRoutes(mux muxer) {
	a := s.authed
	be := func(w http.ResponseWriter) (priv.QuotaBackend, priv.TenantBackend, bool) {
		qb, ok := s.src.(priv.QuotaBackend)
		tb, ok2 := s.tenantBackend()
		if !ok || !ok2 {
			writeErr(w, http.StatusNotFound, string(model.KindUnavailable), "tenants or quotas are not available")
			return nil, nil, false
		}
		return qb, tb, true
	}
	sysOnly := func(w http.ResponseWriter, r *http.Request) bool {
		if err := tenant.FromContext(r.Context()).RequireSystem(); err != nil {
			s.writeModelErr(w, err)
			return false
		}
		return true
	}
	mux.HandleFunc("GET /api/tenant/usage", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		if !s.tenantsOn() {
			writeErr(w, http.StatusNotFound, string(model.KindUnavailable), "tenants are not available")
			return
		}
		sc := tenant.FromContext(r.Context())
		if sc.Tenant == "" {
			writeErr(w, http.StatusBadRequest, "invalid", "enter a tenant first")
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
		writeJSON(w, http.StatusOK, map[string]any{"tenant": t.ID, "name": t.Name, "quota": s.tenantQuotaOf(r.Context(), t),
			"users": len(st.MembersOf(t.ID)), "limits": t.Limits})
	}))
	mux.HandleFunc("GET /api/tenants/quotas", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		if _, tb, ok := be(w); !ok || !sysOnly(w, r) {
			return
		} else {
			s.forgetQuotas()
			ov, have := s.quotaOverview(r.Context())
			st, err := tb.TenantState(r.Context())
			if err != nil {
				s.writeModelErr(w, err)
				return
			}
			writeJSON(w, http.StatusOK, s.quotaPlan(st, ov, have && ov.Available))
		}
	}))
	change := func(act string) http.HandlerFunc {
		return a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
			qb, tb, ok := be(w)
			if !ok || !sysOnly(w, r) {
				return
			}
			var body struct {
				Confirm bool `json:"confirm"`
			}
			if !readJSON(w, r, &body) {
				return
			}
			ctx := s.tctx(r, sess)
			s.forgetQuotas()
			ov, have := s.quotaOverview(ctx)
			mount, found := quotaMount(ov, strings.TrimRight(s.cfg.Tenants.Base, "/"))
			if !have || !found {
				writeErr(w, http.StatusConflict, "conflict", "the tenant folders are not on a btrfs file system")
				return
			}
			var warnings []string
			switch act {
			case "enable":
				// the mount comes from the helper's own overview, never from the request
				if err := qb.QuotaEnable(ctx, mount, body.Confirm); err != nil {
					s.writeModelErr(w, err)
					return
				}
				fallthrough
			case "sync":
				res, err := tb.TenantApply(ctx, tenant.Request{Action: tenant.ActQuotaSync})
				s.forgetTenants()
				if err != nil {
					s.writeModelErr(w, err)
					return
				}
				warnings = res.Warnings
			case "disable":
				if err := qb.QuotaDisable(ctx, mount, body.Confirm); err != nil {
					s.writeModelErr(w, err)
					return
				}
			}
			s.forgetQuotas()
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "warnings": warnings})
		})
	}
	mux.HandleFunc("POST /api/tenants/quotas/enable", change("enable"))
	mux.HandleFunc("POST /api/tenants/quotas/disable", change("disable"))
	mux.HandleFunc("POST /api/tenants/quotas/sync", change("sync"))
}

// quotaPlan describes the quota state for the tenant folders and what the switch does; builds only, runs nothing.
func (s *Server) quotaPlan(st tenant.State, ov model.QuotaOverview, have bool) map[string]any {
	base := strings.TrimRight(s.cfg.Tenants.Base, "/")
	mount, found := "", false
	enabled, rescan := false, false
	if have {
		mount, found = quotaMount(ov, base)
		for _, m := range ov.Mounts {
			if m.Mount == mount {
				enabled, rescan = m.Enabled, m.Rescan
			}
		}
	}
	type row struct {
		ID    string      `json:"id"`
		Name  string      `json:"name"`
		Quota tenantQuota `json:"quota"`
	}
	rows := []row{}
	wanted, notEnforced := 0, 0
	for _, t := range st.Tenants {
		q := quotaOfTenant(t, ov, have)
		rows = append(rows, row{t.ID, t.Name, q})
		if t.Limits.DiskGB > 0 {
			wanted++
			if !q.Enforced || q.Mismatch {
				notEnforced++
			}
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID < rows[j].ID })
	plan := map[string]any{"available": have && found, "mount": mount, "enabled": enabled, "rescan": rescan,
		"base": base, "limits_wanted": wanted, "limits_not_enforced": notEnforced, "tenants": rows}
	if have && found {
		plan["enable_command"] = "btrfs quota enable -- " + mount
		plan["disable_command"] = "btrfs quota disable -- " + mount
	}
	return plan
}

func (s *Server) tenantActivityRoutes(mux muxer) {
	a := s.authed
	mux.HandleFunc("GET /api/tenant/activity", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		if !s.tenantsOn() {
			writeErr(w, http.StatusNotFound, string(model.KindUnavailable), "tenants are not available")
			return
		}
		sc := tenant.FromContext(r.Context())
		q := r.URL.Query()
		// a tenant scope sees its own tenant only; the device-level sysadmin sees all or the one named
		id := sc.Tenant
		if id == "" {
			if err := sc.RequireSystem(); err != nil {
				s.writeModelErr(w, err)
				return
			}
			id = q.Get("tenant")
		}
		if err := sc.RequireAdmin(); err != nil {
			s.writeModelErr(w, err)
			return
		}
		n, _ := strconv.Atoi(q.Get("lines"))
		if n <= 0 || n > 5000 {
			n = 5000
		}
		entries, err := s.src.AuditTail(r.Context(), n)
		if err != nil {
			s.writeModelErr(w, err)
			return
		}
		f := tenant.ActivityFilter{Tenant: id, AllTenants: sc.Tenant == "" && id == "", User: q.Get("user"), Kind: q.Get("kind"),
			Hide: sc.Tenant != ""}
		f.From, f.To = parseDay(q.Get("from"), false), parseDay(q.Get("to"), true)
		out, users := tenant.Activities(entries, f)
		limit, _ := strconv.Atoi(q.Get("limit"))
		if limit <= 0 || limit > 1000 {
			limit = 300
		}
		if len(out) > limit {
			out = out[:limit]
		}
		writeJSON(w, http.StatusOK, map[string]any{"entries": out, "users": users, "kinds": tenant.ActivityKinds, "tenant": id})
	}))
}

// parseDay reads "YYYY-MM-DD" (local time); end = the last second of the day.
func parseDay(v string, end bool) time.Time {
	if v == "" {
		return time.Time{}
	}
	t, err := time.ParseInLocation("2006-01-02", v, time.Local)
	if err != nil {
		return time.Time{}
	}
	if end {
		t = t.Add(24*time.Hour - time.Second)
	}
	return t
}

// tenantOfAccount is the ID of the active tenant of the account ("" for administrators, other accounts, disabled ones, or tenants off).
func (s *Server) tenantOfAccount(ctx context.Context, user string, groups []string) string {
	id, _, _, _ := s.tenantIdentity(ctx, user, groups)
	return id
}

// tenantIdentity returns tenant, role, permissions and tenant group of an account for sign-in claims; device administrators are never tenant accounts.
func (s *Server) tenantIdentity(ctx context.Context, user string, groups []string) (id, role string, perms []string, group string) {
	if !s.tenantsOn() || s.isSysadmin(groups) {
		return "", "", nil, ""
	}
	sc, ok := s.scopeOf(ctx, auth.Session{User: user, Groups: groups})
	if !ok || sc.Tenant == "" {
		return "", "", nil, ""
	}
	for _, p := range sc.Permissions {
		perms = append(perms, string(p))
	}
	if perms == nil {
		perms = []string{}
	}
	return sc.Tenant, string(sc.Role), perms, tenant.GroupName(sc.Tenant)
}

// tenantAppsRoutes: the apps a tenant may be offered (templates with tenant_ok); installing them for a tenant is not supported.
func (s *Server) tenantAppsRoutes(mux muxer) {
	mux.HandleFunc("GET /api/tenant/apps", s.authed(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		if !s.tenantsOn() {
			writeErr(w, http.StatusNotFound, string(model.KindUnavailable), "tenants are not available")
			return
		}
		sc := tenant.FromContext(r.Context())
		if sc.Tenant == "" {
			writeErr(w, http.StatusBadRequest, "invalid", "enter a tenant first")
			return
		}
		if err := sc.RequirePermission(tenant.PermApps); err != nil {
			s.writeModelErr(w, err)
			return
		}
		st, ok := s.tenantState(r.Context())
		if !ok {
			writeErr(w, http.StatusServiceUnavailable, string(model.KindUnavailable), "tenants are not available")
			return
		}
		t, _ := st.Tenant(sc.Tenant)
		apps := []catalog.TenantApp{}
		if k, err := s.src.CatalogState(r.Context()); err == nil && k.Available {
			apps = catalog.TenantAppsOf(k.Apps)
		}
		writeJSON(w, http.StatusOK, map[string]any{"apps": apps, "limits": map[string]int{"apps": t.Limits.Apps, "ram_mb": t.Limits.RAMMB},
			"installed": []string{}, "install_available": false, "tenant": t.ID})
	}))
}
