package server

// Single sign-on for other web apps behind nginx (auth_request):
//
//	location = /_portal_auth {
//	    internal;
//	    proxy_pass https://127.0.0.1:5001/api/auth/verify;
//	    proxy_pass_request_body off;
//	    proxy_set_header Content-Length "";
//	    proxy_set_header Cookie $http_cookie;
//	}
//
// The session cookie is host-only with Path=/ and SameSite=Lax, so the browser also
// sends it to other ports of the same host and on the redirect back from the login page.

import (
	"encoding/base64"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"nasportal/internal/auth"
	"nasportal/internal/jwt"
)

// handleVerify answers nginx: 204 with X-Remote-User/X-Remote-Groups for a valid admin session,
// 401 otherwise, 403 if ?group= is given and the user is not a member. Failures do not count as failed logins.
func (s *Server) handleVerify(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	c, err := r.Cookie(s.cookieName())
	if err != nil {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	sess, ok := s.sessions.Get(c.Value, true)
	if !ok || sess.SetupOnly || sess.AppOnly || !auth.InAnyGroup(sess.Groups, s.cfg.Auth.AdminGroups) || !s.accountValid(r.Context(), sess) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	// nginx should send X-Real-IP $remote_addr (docs/admin/oidc.md)
	if !s.originSession(r, sess) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if g := r.URL.Query().Get("group"); g != "" && !auth.InAnyGroup(sess.Groups, []string{g}) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	w.Header().Set("X-Remote-User", sess.User)
	w.Header().Set("X-Remote-Groups", strings.Join(sess.Groups, ","))
	// a signed, short-lived token for the app behind nginx, only for nginx itself (loopback)
	if key := s.jwtKey.Get(); key != nil && loopbackRequest(r) {
		aud := r.URL.Query().Get("aud")
		if !slices.Contains(jwt.Audiences, aud) {
			aud = "dateimanager"
		}
		if tok, err := jwt.Sign(key, jwt.NewFor(sess.User, sess.Groups, aud, time.Now())); err == nil {
			w.Header().Set("X-Portal-Token", tok)
			// Cockpit takes user and token as Basic credentials (checked by PAM); nginx cannot base64-encode itself
			if aud == "cockpit" {
				w.Header().Set("X-Basic-Auth", base64.StdEncoding.EncodeToString([]byte(sess.User+":"+tok)))
			}
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleTarget(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	t, ok := s.safeTarget(r.URL.Query().Get("target"), r.Host)
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid", "target not allowed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"redirect": t})
}

// SafeTarget accepts only https URLs on the portal's host name (any port), without user info: no open redirects.
func SafeTarget(target, requestHost string) (string, bool) {
	if target == "" || len(target) > 2048 {
		return "", false
	}
	u, err := url.Parse(target)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Host == "" || u.Opaque != "" {
		return "", false
	}
	host := requestHost
	if h, _, err := net.SplitHostPort(requestHost); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if host == "" || !strings.EqualFold(u.Hostname(), host) {
		return "", false
	}
	if strings.ContainsAny(u.Host, "\\@") {
		return "", false
	}
	u.Fragment = ""
	return u.String(), true
}

// loopbackRequest: the TCP peer is this host (nginx auth_request).
func loopbackRequest(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
