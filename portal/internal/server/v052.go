package server

// Session and account checks: sessions end when an account is locked, deleted, loses its
// admin group or changes its password; every request re-checks the account (cached per user).

import (
	"context"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"nasportal/internal/auth"
	"nasportal/internal/model"
)

// accountTTL is how long the result of an account check is reused.
const accountTTL = 30 * time.Second

type accountCache struct {
	mu  sync.Mutex
	m   map[string]accountEntry
	ttl time.Duration
}

type accountEntry struct {
	at     time.Time
	ok     bool // may use the portal: administrator or tenant account
	std    bool // may sign in to apps only: standard user (oidc.allow_standard_users)
	groups []string
	name   string           // full name (GECOS), for the OIDC claim "name"
	rule   *model.LoginRule // sign-in origin rule; nil = all origins
	known  bool             // the rule comes from a real account check
	pwfp   string           // fingerprint of the password hash ("" = unknown)
}

// endSessions ends the sessions of user (except one token) and forgets the cached account state.
func (s *Server) endSessions(user, except, why string) {
	if n := s.sessions.DeleteUser(user, except); n > 0 {
		s.log.Printf("ended %d session(s) of %q: %s", n, user, why)
	}
	s.forgetAccount(user)
	if except != "" {
		// the kept session belongs to the account as it is now (a changed password must not end it)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if st, err := s.src.AccountStatus(ctx, user); err == nil && st.PwFP != "" {
			s.sessions.SetPwFP(user, except, st.PwFP)
		}
	}
}

func (s *Server) forgetAccount(user string) {
	s.accounts.mu.Lock()
	delete(s.accounts.m, user)
	s.accounts.mu.Unlock()
}

// accountValid checks that the account of a session still exists, is not locked or expired
// and is still in an admin group (or a tenant account; app-only: still a standard user).
// Results are cached for accountTTL; if the helper cannot be asked the last known result
// counts, so a helper restart does not throw out working sessions.
func (s *Server) accountValid(ctx context.Context, sess auth.Session) bool {
	c := &s.accounts
	ttl := c.ttl
	if ttl == 0 {
		ttl = accountTTL
	}
	c.mu.Lock()
	e, cached := c.m[sess.User]
	c.mu.Unlock()
	verdict := func(e accountEntry) bool {
		if sess.AppOnly {
			return e.std
		}
		return e.ok
	}
	pwChanged := func(fp string) bool { return sess.PwFP != "" && fp != "" && sess.PwFP != fp }
	if cached && time.Since(e.at) < ttl {
		if pwChanged(e.pwfp) {
			s.sessions.Delete(sess.Token)
			return false
		}
		return verdict(e)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	st, err := s.src.AccountStatus(ctx, sess.User)
	if err != nil {
		s.log.Printf("account check %q: %v", sess.User, err)
		if !cached {
			// helper not reachable and nothing known: administrator portal sessions stay (a helper
			// restart must not lock the administration out), app-only sessions end
			return !sess.AppOnly
		}
		return verdict(e)
	}
	ok := st.Exists && !st.Locked && !st.Expired && (auth.InAnyGroup(st.Groups, s.cfg.Auth.AdminGroups) || s.isTenantAccount(ctx, sess.User))
	c.mu.Lock()
	if c.m == nil {
		c.m = map[string]accountEntry{}
	}
	std := !ok && s.isStandardUser(ctx, st)
	ne := accountEntry{at: time.Now(), ok: ok, std: std, groups: st.Groups, name: st.Name, rule: st.Origin, known: true, pwfp: st.PwFP}
	c.m[sess.User] = ne
	c.mu.Unlock()
	s.checkDevices(sess.User, st) // 0.6.1: trusted devices follow the account
	if ok || std {
		switch {
		case sess.Token != "" && sess.PwFP == "" && st.PwFP != "":
			s.sessions.SetPwFP(sess.User, sess.Token, st.PwFP) // first check of this session: remember the password it belongs to
		case pwChanged(st.PwFP):
			s.log.Printf("ended a session of %q: password changed", sess.User)
			s.sessions.Delete(sess.Token)
			return false
		}
	}
	switch {
	case ok:
		s.sessions.SetGroups(sess.User, st.Groups)
		// a portal account has no business with an app-only session any more
		s.sessions.DeleteUserKind(sess.User, true)
	case std:
		s.sessions.SetGroups(sess.User, st.Groups)
		if n := s.sessions.DeleteUserKind(sess.User, false); n > 0 {
			s.log.Printf("ended %d session(s) of %q: %s", n, sess.User, accountReason(st))
		}
	default:
		s.endSessions(sess.User, "", accountReason(st))
	}
	return verdict(ne)
}

func accountReason(st model.AccountStatus) string {
	switch {
	case !st.Exists:
		return "account no longer exists"
	case st.Locked:
		return "account locked"
	case st.Expired:
		return "account expired"
	}
	return "no longer in an admin group"
}

// handleEndOtherSessions ends all other sessions of the logged-in user.
func (s *Server) handleEndOtherSessions(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	n := s.sessions.DeleteUser(sess.User, sess.Token)
	s.log.Printf("user %q ended %d other session(s)", sess.User, n)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "ended": n})
}

// ipKey groups IPv6 addresses by /64: one connection usually owns a whole /64, so single addresses would not limit anything.
func ipKey(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	a = a.Unmap()
	if a.Is6() {
		p, _ := a.Prefix(64)
		return p.String()
	}
	return a.String()
}

// loginAttempt counts a login attempt for the client address and user name (atomically, before the password check); false: answered 429.
func (s *Server) loginAttempt(w http.ResponseWriter, ip, user string) bool {
	if ok, wait := s.ipLimit.Attempt("ip:" + ipKey(ip)); !ok {
		s.writeRateLimit(w, int(wait.Seconds())+1)
		return false
	}
	if ok, wait := s.userLimit.Attempt("user:" + strings.ToLower(user)); !ok {
		s.writeRateLimit(w, int(wait.Seconds())+1)
		return false
	}
	return true
}

// logUser keeps typed passwords out of the log: only valid user names are written.
func logUser(u string) string {
	if auth.ValidUsername(u) {
		return u
	}
	return "<ungültig>"
}
