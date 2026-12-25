package server

// Sign-in origin: from which network a user may sign in (rule per user) and how far
// the other station reaches through the tunnel.
//
//	GET  /api/origin                          class and address of this request
//	POST /api/accounts/users/{name}/origin    set the rule of a user
//	POST /api/accounts/origin-default         set the default for new users
//	GET  /api/tunnel-access                   state of the tunnel exposure
//	POST /api/tunnel-access/preview|apply|confirm|revert|prepare
//
// The class of a request comes from the TCP peer. Forwarding headers (X-Real-IP,
// X-Forwarded-For) count only when the peer is loopback, i.e. a proxy on this machine;
// everybody else cannot choose their address. Containers reach the portal over the
// Docker bridge (class lan).

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"nasportal/internal/access"
	"nasportal/internal/auth"
	"nasportal/internal/model"
	"nasportal/internal/origin"
	"nasportal/internal/priv"
)

// networksTTL: how long the networks of the machine's own interfaces are reused.
const networksTTL = 10 * time.Minute

type networksCache struct {
	mu sync.Mutex
	n  origin.Networks
	at time.Time
}

// networks returns the configured networks plus the global IPv6 prefixes of the own interfaces.
func (s *Server) networks() origin.Networks {
	c := &s.networksC
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.at.IsZero() && time.Since(c.at) < networksTTL {
		return c.n
	}
	n, err := origin.Parse(s.cfg.Networks.LAN, s.cfg.Networks.Tunnel, origin.Auto()...)
	if err != nil { // the configuration was checked at start; stay with the old value
		s.log.Printf("netze: %v", err)
		if c.at.IsZero() {
			n, _ = origin.Parse(nil, nil)
		} else {
			return c.n
		}
	}
	c.n, c.at = n, time.Now()
	return n
}

// peerAddr is the TCP peer of the request.
func peerAddr(r *http.Request) netip.Addr {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	a, err := netip.ParseAddr(strings.Trim(host, "[]"))
	if err != nil {
		return netip.Addr{}
	}
	return a.Unmap().WithZone("")
}

// forwarded returns the address a proxy on this machine reports: X-Real-IP, else the last X-Forwarded-For entry.
func forwarded(r *http.Request) (netip.Addr, bool) {
	if v := strings.TrimSpace(r.Header.Get("X-Real-IP")); v != "" {
		if a, err := netip.ParseAddr(v); err == nil {
			return a.Unmap().WithZone(""), true
		}
	}
	if v := r.Header.Get("X-Forwarded-For"); v != "" {
		parts := strings.Split(v, ",")
		if a, err := netip.ParseAddr(strings.TrimSpace(parts[len(parts)-1])); err == nil {
			return a.Unmap().WithZone(""), true
		}
	}
	return netip.Addr{}, false
}

// clientAddr is the peer address, or for a loopback peer what the proxy reports; fwd: a proxy
// header was used; proxied: the peer is loopback.
func clientAddr(r *http.Request) (a netip.Addr, proxied, fwd bool) {
	p := peerAddr(r)
	if p.IsValid() && p.IsLoopback() {
		if f, ok := forwarded(r); ok {
			return f, true, true
		}
		return p, true, false
	}
	return p, false, false
}

// class is the origin class of a request.
func (s *Server) class(r *http.Request) origin.Art {
	a, _, _ := clientAddr(r)
	if !a.IsValid() {
		return origin.Internet
	}
	return s.networks().Class(a)
}

// originAllowed applies a rule to the request.
func (s *Server) originAllowed(r *http.Request, rule *model.LoginRule) bool {
	if rule == nil {
		return true
	}
	a, _, _ := clientAddr(r)
	if !a.IsValid() {
		return false
	}
	return access.Allowed(rule, s.networks().Class(a), a)
}

// originAudit writes a refused sign-in or an ended session to the audit log.
func (s *Server) originAudit(r *http.Request, ev model.OriginEvent) {
	zb, ok := s.src.(priv.AccessBackend)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
	defer cancel()
	ctx = priv.WithActor(ctx, model.Actor{User: ev.User, IP: clientIP(r)})
	ev.IP, ev.Class = clientIP(r), string(s.class(r))
	if err := zb.OriginAudit(ctx, ev); err != nil {
		s.log.Printf("herkunft audit: %v", err)
	}
}

// loginOrigin checks the origin rule of a user whose password was right. A refusal looks
// like a wrong password and is audited with user, address and class.
func (s *Server) loginOrigin(w http.ResponseWriter, r *http.Request, user string, rule *model.LoginRule) bool {
	if s.originAllowed(r, rule) {
		return true
	}
	ip, k := clientIP(r), s.class(r)
	s.log.Printf("login refused by origin rule user=%q ip=%s class=%s", logUser(user), ip, k)
	s.originAudit(r, model.OriginEvent{Action: "rejected", User: user, Reason: "Anmeldung von dieser Herkunft nicht erlaubt"})
	time.Sleep(400 * time.Millisecond)
	writeErr(w, http.StatusUnauthorized, "bad_credentials", "invalid username or password")
	return false
}

// originSession is the per-request check of a session: the user's rule must allow the
// current address, otherwise the session ends.
func (s *Server) originSession(r *http.Request, sess auth.Session) bool {
	s.accounts.mu.Lock()
	e, cached := s.accounts.m[sess.User]
	s.accounts.mu.Unlock()
	a, proxied, fwd := clientAddr(r)
	ok := false
	switch {
	case cached && e.known:
		switch {
		case proxied && !fwd && sess.Origin != "":
			// auth_request without X-Real-IP: the real address is unknown, so the sign-in class counts
			ok = access.AllowedClass(e.rule, origin.Art(sess.Origin))
		default:
			ok = s.originAllowed(r, e.rule)
		}
	default:
		// rule unknown (helper unreachable, nothing cached): only the session's origin class is fine
		ok = a.IsValid() && sess.Origin != "" && string(s.networks().Class(a)) == sess.Origin
	}
	if ok {
		return true
	}
	k := s.class(r)
	s.sessions.Delete(sess.Token)
	s.log.Printf("session of %q ended: address %s (class %s, signed in from %q) not allowed", logUser(sess.User), clientIP(r), k, sess.Origin)
	s.originAudit(r, model.OriginEvent{Action: "session_ended", User: sess.User,
		Reason: "Adresse nicht mehr erlaubt (angemeldet von: " + orDash(sess.Origin) + ")"})
	return false
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func (s *Server) originRoutes(mux muxer) {
	a := func(h authedHandler) http.HandlerFunc {
		return s.authed(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
			if !auth.InAnyGroup(sess.Groups, s.cfg.Auth.AdminGroups) {
				writeErr(w, http.StatusForbidden, "denied", "administrators only")
				return
			}
			h(w, r, sess)
		})
	}
	mux.HandleFunc("GET /api/origin", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		n := s.networks()
		addr, _, _ := clientAddr(r)
		writeJSON(w, http.StatusOK, map[string]any{
			"class": string(s.class(r)), "address": addr.String(), "signed_in_from": sess.Origin,
			"networks": map[string][]string{"lan": n.Prefixes(origin.LAN), "tunnel": n.Prefixes(origin.Tunnel)},
		})
	}))
	mux.HandleFunc("POST /api/accounts/users/{name}/origin", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		zb, ok := s.src.(priv.AccessBackend)
		if !ok {
			writeErr(w, http.StatusServiceUnavailable, string(model.KindUnavailable), "sign-in origins cannot be managed in this setup")
			return
		}
		var rule model.LoginRule
		if !readJSON(w, r, &rule) {
			return
		}
		name := r.PathValue("name")
		n, err := access.Normalize(rule)
		if err != nil {
			s.writeModelErr(w, err)
			return
		}
		if name == sess.User && !s.originAllowed(r, &n) {
			writeErr(w, http.StatusConflict, "selbstaussperrung",
				"you would lock yourself out: the rule must allow the network you are using now ("+string(s.class(r))+")")
			return
		}
		err = zb.OriginSet(s.actx(r, sess), name, n)
		if err == nil {
			s.forgetAccount(name) // the new rule counts from the next request
		}
		s.result(w, nil, err)
	}))
	mux.HandleFunc("POST /api/accounts/origin-default", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		zb, ok := s.src.(priv.AccessBackend)
		if !ok {
			writeErr(w, http.StatusServiceUnavailable, string(model.KindUnavailable), "sign-in origins cannot be managed in this setup")
			return
		}
		var rule model.LoginRule
		if !readJSON(w, r, &rule) {
			return
		}
		s.result(w, nil, zb.OriginDefault(s.actx(r, sess), rule))
	}))

	tb := func(w http.ResponseWriter) (priv.TunnelBackend, bool) {
		t, ok := s.src.(priv.TunnelBackend)
		if !ok {
			writeErr(w, http.StatusServiceUnavailable, string(model.KindUnavailable), "the tunnel exposure cannot be changed in this setup")
		}
		return t, ok
	}
	mux.HandleFunc("GET /api/tunnel-access", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		t, ok := tb(w)
		if !ok {
			return
		}
		st, err := t.TunnelStatus(s.actx(r, sess))
		s.result(w, st, err)
	}))
	type levelReq struct {
		Level string `json:"level"`
		ID    string `json:"id"`
		Token string `json:"token"`
	}
	mux.HandleFunc("POST /api/tunnel-access/preview", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		t, ok := tb(w)
		if !ok {
			return
		}
		var b levelReq
		if !readJSON(w, r, &b) {
			return
		}
		v, err := t.TunnelPreview(s.actx(r, sess), model.NormLevel(b.Level))
		s.result(w, v, err)
	}))
	mux.HandleFunc("POST /api/tunnel-access/apply", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		t, ok := tb(w)
		if !ok {
			return
		}
		var b levelReq
		if !readJSON(w, r, &b) {
			return
		}
		ap, err := t.TunnelApply(s.actx(r, sess), model.NormLevel(b.Level), string(s.class(r)))
		w.Header().Set("Cache-Control", "no-store")
		s.result(w, ap, err)
	}))
	mux.HandleFunc("POST /api/tunnel-access/confirm", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		t, ok := tb(w)
		if !ok {
			return
		}
		var b levelReq
		if !readJSON(w, r, &b) {
			return
		}
		s.result(w, nil, t.TunnelConfirm(s.actx(r, sess), b.ID, b.Token, string(s.class(r))))
	}))
	mux.HandleFunc("POST /api/tunnel-access/prepare", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		t, ok := tb(w)
		if !ok {
			return
		}
		res, err := t.TunnelPrepare(s.actx(r, sess))
		s.result(w, res, err)
	}))
	mux.HandleFunc("POST /api/tunnel-access/revert", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		t, ok := tb(w)
		if !ok {
			return
		}
		var b levelReq
		if !readJSON(w, r, &b) {
			return
		}
		s.result(w, nil, t.TunnelBack(s.actx(r, sess), b.ID))
	}))
}
