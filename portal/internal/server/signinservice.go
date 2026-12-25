package server

// Sign-in service page: the apps (OpenID Connect clients) of the built-in provider.
//
//	GET  /api/sign-in-service/clients               list (never a secret)
//	POST /api/sign-in-service/clients               create        {client}
//	POST /api/sign-in-service/clients/{id}/update   change        {client}
//	POST /api/sign-in-service/clients/{id}/delete   remove        {confirm: id}
//	POST /api/sign-in-service/clients/{id}/secret   new secret    {}
//	POST /api/sign-in-service/check                 check input   {client}
//
// Admin session only; POST routes go through authed(). The root helper changes the
// configuration and writes the audit log; the running provider takes the new client
// list at once (SetClients). A new secret is in the answer of that one request only.

import (
	"context"
	"net/http"
	"sort"
	"strings"

	"nasportal/internal/auth"
	"nasportal/internal/config"
	"nasportal/internal/model"
	"nasportal/internal/oidc"
	"nasportal/internal/priv"
)

// signInReq is the body of the POST routes of the sign-in service.
type signInReq struct {
	Client  *priv.OIDCClientSpec `json:"client,omitempty"`
	Confirm string               `json:"confirm,omitempty"`
}

// oidcAppView is one app as the page shows it.
type oidcAppView struct {
	ID                     string   `json:"id"`
	Name                   string   `json:"name"`
	Public                 bool     `json:"public"`
	RequirePKCE            bool     `json:"require_pkce"`
	RedirectURIs           []string `json:"redirect_uris"`
	PostLogoutRedirectURIs []string `json:"post_logout_redirect_uris"`
	AllowedGroups          []string `json:"allowed_groups"`
	AllowedUsers           []string `json:"allowed_users"`
	AllowedTenants         []string `json:"allowed_tenants"`
	MFA                    string   `json:"mfa"`
	MFAOrigins             []string `json:"mfa_origins"`
	Claims                 []string `json:"claims"` // names of the extra claims (edited in the file only)
	Patterns               bool     `json:"patterns"`
	SecretFile             string   `json:"secret_file,omitempty"`
	SecretOK               bool     `json:"secret_ok"`
	Active                 bool     `json:"active"`
	// StandardAccess: the app names non-administrator accounts and has no tenant restriction, so normal users may use it (if the main switch is on)
	StandardAccess bool `json:"standard_access"`
}

// oidcAppsView is the answer of every route except check.
type oidcAppsView struct {
	Issuer        string        `json:"issuer"`
	DiscoveryURL  string        `json:"discovery_url"`
	Enabled       bool          `json:"enabled"` // oidc.issuer is set
	Running       bool          `json:"running"` // the provider runs in this process
	Mock          bool          `json:"mock,omitempty"`
	StandardUsers bool          `json:"standard_users"`
	Problem       string        `json:"problem,omitempty"`
	Clients       []oidcAppView `json:"clients"`
	Secret        string        `json:"secret,omitempty"`
	Reloaded      bool          `json:"reloaded,omitempty"` // the change is active without a restart
	Warnings      []string      `json:"warnings,omitempty"`
}

func (s *Server) signInServiceRoutes(mux muxer) {
	a := func(h authedHandler) http.HandlerFunc {
		return s.authed(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
			if !auth.InAnyGroup(sess.Groups, s.cfg.Auth.AdminGroups) {
				writeErr(w, http.StatusForbidden, "denied", "administrators only")
				return
			}
			h(w, r, sess)
		})
	}
	mux.HandleFunc("GET /api/app-access", a(s.handleAppAccess))
	mux.HandleFunc("GET /api/sign-in-service/standard-users", a(s.handleStandardUsers))
	mux.HandleFunc("GET /api/sign-in-service/clients", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		be, ok := s.oidcClientBackend(w)
		if !ok {
			return
		}
		st, err := be.OIDCClients(s.actx(r, sess))
		if err != nil {
			s.writeModelErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, s.oidcAppsView(st))
	}))
	mux.HandleFunc("POST /api/sign-in-service/check", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		var b signInReq
		if !readJSON(w, r, &b) {
			return
		}
		if b.Client == nil {
			writeErr(w, http.StatusBadRequest, "invalid", "missing client")
			return
		}
		cl := priv.NewOIDCClient(*b.Client, nil)
		p := priv.CheckOIDCClient(cl)
		if p == nil {
			p = []priv.OIDCClientProblem{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": len(p) == 0, "problems": p})
	}))
	mux.HandleFunc("POST /api/sign-in-service/clients", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		be, ok := s.oidcClientBackend(w)
		if !ok {
			return
		}
		var b signInReq
		if !readJSON(w, r, &b) {
			return
		}
		if b.Client == nil {
			writeErr(w, http.StatusBadRequest, "invalid", "missing client")
			return
		}
		st, err := be.OIDCClientCreate(s.actx(r, sess), *b.Client)
		s.oidcChanged(w, sess, "created "+b.Client.ID, st, err)
	}))
	mux.HandleFunc("POST /api/sign-in-service/clients/{id}/{action}", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		be, ok := s.oidcClientBackend(w)
		if !ok {
			return
		}
		id := r.PathValue("id")
		if !priv.ValidOIDCClientID(id) {
			writeErr(w, http.StatusBadRequest, "invalid", "invalid app id")
			return
		}
		var b signInReq
		if !readJSON(w, r, &b) {
			return
		}
		ctx := s.actx(r, sess)
		switch r.PathValue("action") {
		case "update":
			if b.Client == nil || b.Client.ID != id {
				writeErr(w, http.StatusBadRequest, "invalid", "client.id must match the app")
				return
			}
			st, err := be.OIDCClientUpdate(ctx, *b.Client)
			s.oidcChanged(w, sess, "changed "+id, st, err)
		case "delete":
			st, err := be.OIDCClientDelete(ctx, id, b.Confirm)
			s.oidcChanged(w, sess, "deleted "+id, st, err)
		case "secret":
			st, err := be.OIDCClientSecret(ctx, id)
			s.oidcChanged(w, sess, "new secret for "+id, st, err)
		default:
			writeErr(w, http.StatusNotFound, "notfound", "unknown action")
		}
	}))
}

func (s *Server) oidcClientBackend(w http.ResponseWriter) (priv.OIDCClientBackend, bool) {
	be, ok := s.src.(priv.OIDCClientBackend)
	if !ok {
		writeErr(w, http.StatusServiceUnavailable, string(model.KindUnavailable), "sign-in apps cannot be managed in this setup")
	}
	return be, ok
}

// oidcChanged hands the new client list to the running provider and answers with it (and any new secret).
func (s *Server) oidcChanged(w http.ResponseWriter, sess auth.Session, what string, st priv.OIDCClientsState, err error) {
	if err != nil {
		s.writeModelErr(w, err)
		return
	}
	var warn []string
	reloaded := false
	if s.oidc != nil {
		list := make([]config.OIDCClient, len(st.Clients))
		for i, c := range st.Clients {
			list[i] = c.Config()
		}
		warn = s.oidc.SetClients(list)
		reloaded = true
		for _, x := range warn {
			s.log.Printf("oidc: %s", x)
		}
	}
	s.log.Printf("oidc: app %s by %s (active at once: %v)", what, logUser(sess.User), reloaded)
	v := s.oidcAppsView(st)
	v.Secret, v.Reloaded, v.Warnings = st.Secret, reloaded, warn
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) oidcAppsView(st priv.OIDCClientsState) oidcAppsView {
	v := oidcAppsView{Issuer: st.Issuer, Enabled: st.Issuer != "", Running: s.oidc != nil, Mock: s.src.Mock(),
		StandardUsers: s.cfg.OIDC.AllowStandardUsers,
		Problem:       st.Problem, Clients: []oidcAppView{}}
	if s.src.Mock() {
		v.Running = true // the demo shows the page as on a running NAS
	}
	if v.Enabled {
		v.DiscoveryURL = st.Issuer + "/.well-known/openid-configuration"
	}
	nz := func(l []string) []string {
		if l == nil {
			return []string{}
		}
		return l
	}
	for _, c := range st.Clients {
		a := oidcAppView{ID: c.ID, Name: c.Name, Public: c.Public, RequirePKCE: c.RequirePKCE || c.Public,
			RedirectURIs: nz(c.RedirectURIs), PostLogoutRedirectURIs: nz(c.PostLogoutRedirectURIs), AllowedGroups: nz(c.AllowedGroups),
			AllowedUsers: nz(c.AllowedUsers), AllowedTenants: nz(c.AllowedTenants), MFA: c.MFA, MFAOrigins: nz(c.MFAOrigins),
			Claims: []string{}, SecretFile: c.SecretFile, SecretOK: c.SecretOK}
		a.StandardAccess = (&oidc.Client{AllowedGroups: c.AllowedGroups, AllowedUsers: c.AllowedUsers, AllowedTenants: c.AllowedTenants}).
			NamesStandardUsers(s.cfg.Auth.AdminGroups)
		for n := range c.Claims {
			a.Claims = append(a.Claims, n)
		}
		sort.Strings(a.Claims)
		for _, u := range append(append([]string{}, c.RedirectURIs...), c.PostLogoutRedirectURIs...) {
			if strings.Contains(u, "*") || config.IsRedirectPattern(u) {
				a.Patterns = true
			}
		}
		switch {
		case s.oidc != nil:
			pc := s.oidc.Client(c.ID)
			a.Active = pc != nil && pc.Usable()
		case s.src.Mock():
			a.Active = c.SecretOK
		}
		v.Clients = append(v.Clients, a)
	}
	return v
}

// standardUserView is one account the app lists can name (GET /api/sign-in-service/standard-users).
type standardUserView struct {
	Name     string   `json:"name"`
	FullName string   `json:"full_name,omitempty"`
	Groups   []string `json:"groups"`
}

// standardCandidate: the account could sign in to apps as a standard user: regular UID, not locked, no administrator, no tenant account.
func (s *Server) standardCandidate(ctx context.Context, u model.User) bool {
	return auth.RegularUID(u.UID) && !u.Locked && !s.isSysadmin(u.Groups) && !s.tenantLike(ctx, u.Name, u.Groups)
}

// handleStandardUsers: suggestions for allowed_users and the state of the main switch (standard accounts only).
func (s *Server) handleStandardUsers(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	ctx := s.actx(r, sess)
	acc, err := s.src.Accounts(ctx)
	if err != nil {
		s.writeModelErr(w, err)
		return
	}
	users := []standardUserView{}
	for _, u := range acc.Users {
		if s.standardCandidate(ctx, u) {
			users = append(users, standardUserView{Name: u.Name, FullName: u.FullName, Groups: nzList(u.Groups)})
		}
	}
	sort.Slice(users, func(i, j int) bool { return users[i].Name < users[j].Name })
	writeJSON(w, http.StatusOK, map[string]any{"enabled": s.cfg.OIDC.AllowStandardUsers, "users": users})
}
