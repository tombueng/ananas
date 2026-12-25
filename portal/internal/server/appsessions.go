package server

// Standard users: app-only sessions for signing in to OIDC apps (oidc.allow_standard_users).
// App sessions use their own cookie (appCookieName) and auth.Session.AppOnly; authed() and
// handleVerify refuse them, so they never reach the portal.

import (
	"context"
	"net/http"
	"net/url"
	"regexp"

	"nasportal/internal/auth"
	"nasportal/internal/model"
)

const (
	appCookieName     = "nasportal_app"
	hostAppCookieName = "__Host-nasportal_app"
)

// tenantGroupRe is the shape of the primary group of tenant accounts (internal/tenant.GroupName).
var tenantGroupRe = regexp.MustCompile(`^t-[a-z][a-z0-9-]{1,23}$`)

func (s *Server) appCookieName() string {
	if s.opt.SecureCookie {
		return s.suffixed(hostAppCookieName)
	}
	return s.suffixed(appCookieName)
}

// standardOn: the main switch is on and the provider runs.
func (s *Server) standardOn() bool {
	return s.cfg.OIDC.AllowStandardUsers && s.oidc != nil
}

// tenantLike: the account is or looks like a tenant account (state membership or a t-<id> group);
// tenant accounts must never become standard users.
func (s *Server) tenantLike(ctx context.Context, user string, groups []string) bool {
	for _, g := range groups {
		if tenantGroupRe.MatchString(g) {
			return true
		}
	}
	return s.isTenantAccount(ctx, user)
}

// isStandardUser decides from the account status (a fresh look at passwd, shadow and group).
func (s *Server) isStandardUser(ctx context.Context, st model.AccountStatus) bool {
	if !s.standardOn() {
		return false
	}
	switch {
	case !st.Exists || st.Locked || st.Expired:
		return false
	case !auth.RegularUID(st.UID):
		return false // root and system accounts; unknown UID counts as not regular
	case s.isSysadmin(st.Groups):
		return false
	case s.tenantLike(ctx, st.User, st.Groups):
		return false
	}
	return true
}

// appTarget checks that the login return target is the authorization endpoint of an app that names
// this standard user; returns the cleaned target.
func (s *Server) appTarget(target, host, user string, groups []string) (string, bool) {
	if s.oidc == nil || target == "" {
		return "", false
	}
	t, ok := s.safeTarget(target, host)
	if !ok {
		return "", false
	}
	u, err := url.Parse(t)
	if err != nil || u.Path != "/oidc/authorize" || u.Scheme+"://"+u.Host != s.cfg.OIDC.Issuer {
		return "", false
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return "", false
	}
	cl := s.oidc.Client(q.Get("client_id"))
	if cl == nil || !cl.Usable() || !cl.AllowedStandard(user, groups, s.cfg.Auth.AdminGroups) {
		return "", false
	}
	return t, true
}

// appLoginAllowed: may this account get an app session for this target (and nothing else)?
func (s *Server) appLoginAllowed(ctx context.Context, st model.AccountStatus, host, target string) (string, bool) {
	if !s.isStandardUser(ctx, st) {
		return "", false
	}
	return s.appTarget(target, host, st.User, st.Groups)
}

// setAppCookie sets the app-session cookie and removes the portal cookie of this browser.
func (s *Server) setAppCookie(w http.ResponseWriter, token string, remember bool) {
	c := &http.Cookie{Name: s.appCookieName(), Value: token, Path: "/", HttpOnly: true,
		Secure: s.opt.SecureCookie, SameSite: http.SameSiteLaxMode}
	if remember {
		c.MaxAge = int(s.sessions.RememberMax().Seconds())
	}
	http.SetCookie(w, c)
}

func (s *Server) clearCookie(w http.ResponseWriter, name string) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: "", Path: "/", MaxAge: -1, HttpOnly: true,
		Secure: s.opt.SecureCookie, SameSite: http.SameSiteLaxMode})
}

// dropOtherKind ends the session held under the other cookie, so a login never leaves one of the other kind.
func (s *Server) dropOtherKind(w http.ResponseWriter, r *http.Request, appOnly bool) {
	name := s.appCookieName()
	if appOnly {
		name = s.cookieName()
	}
	c, err := r.Cookie(name)
	if err != nil {
		return
	}
	if sess, ok := s.sessions.Get(c.Value, false); ok && sess.AppOnly != appOnly {
		s.sessions.Delete(sess.Token)
	}
	s.clearCookie(w, name)
}

// loginKind decides the session kind of a signed-in account: portal, app-only, or none.
func (s *Server) loginKind(ctx context.Context, r *http.Request, user string, groups []string, target string) (appOnly bool, redirect string, ok bool) {
	if s.mayLogin(ctx, user, groups) {
		return false, "", true
	}
	st, err := s.src.AccountStatus(ctx, user)
	if err != nil {
		return false, "", false
	}
	st.User = user
	t, ok := s.appLoginAllowed(ctx, st, r.Host, target)
	if !ok {
		return false, "", false
	}
	return true, t, true
}

// appSessionInfo is what the browser learns about an app session: nothing usable against the portal.
func appSessionInfo(sess auth.Session, redirect string) map[string]any {
	return map[string]any{"user": sess.User, "app_only": true, "expires": sess.Expires.Unix(), "redirect": redirect}
}

// refuseAppSession answers a portal entry point that was reached with an app session.
func refuseAppSession(w http.ResponseWriter) {
	writeErr(w, http.StatusForbidden, "app_session_only", "this session is for apps only")
}

// standardAllowedNow: the account is a standard user and the current app policy names it (fresh = bypass cache).
func (s *Server) standardAllowedNow(ctx context.Context, id string, clientID string, fresh bool) bool {
	cl := s.oidc.Client(clientID)
	if cl == nil || !cl.Usable() {
		return false
	}
	if fresh {
		s.forgetAccount(id)
	}
	if !s.accountValid(ctx, auth.Session{User: id, AppOnly: true}) {
		return false
	}
	s.accounts.mu.Lock()
	groups := append([]string(nil), s.accounts.m[id].groups...)
	s.accounts.mu.Unlock()
	return cl.AllowedStandard(id, groups, s.cfg.Auth.AdminGroups)
}

// logoutCookies ends the sessions of both kinds the browser sends and expires both cookies.
func (s *Server) logoutCookies(w http.ResponseWriter, r *http.Request) (users []string) {
	for _, name := range []string{s.cookieName(), s.appCookieName()} {
		if c, err := r.Cookie(name); err == nil {
			if sess, ok := s.sessions.Get(c.Value, false); ok {
				s.sessions.Delete(sess.Token)
				users = append(users, sess.User)
			}
		}
		s.clearCookie(w, name)
	}
	return users
}
