package server

// OpenID Connect provider: single sign-on for apps on the NAS. The portal login
// is the only login; apps get an authorization code and exchange it for tokens.
//
//	GET      /.well-known/openid-configuration   discovery
//	GET      /oidc/jwks                          public signing key
//	GET/POST /oidc/authorize                     authorization endpoint
//	POST     /oidc/token                         token endpoint
//	GET/POST /oidc/userinfo                      userinfo endpoint
//	GET/POST /oidc/logout                        end_session_endpoint
//
// /oidc/authorize uses the portal session cookie of the issuer host; without a
// complete session it redirects to /login?target=<authorize URL>.

import (
	"context"
	"errors"
	"html/template"
	"mime"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"nasportal/internal/auth"
	"nasportal/internal/model"
	"nasportal/internal/oidc"
	"nasportal/internal/priv"
)

// OIDCKeyFile is the signing key's file name in server.state_dir.
const OIDCKeyFile = "oidc-signing-key.pem"

// initOIDC builds the provider when oidc.issuer is set; errors switch it off (503), not the portal.
func (s *Server) initOIDC() {
	if !s.cfg.OIDC.Enabled() {
		return
	}
	lock := time.Duration(s.cfg.Auth.LockoutMinutes) * time.Minute
	s.oidcLimit = auth.NewLimiter(s.cfg.Auth.MaxFailures*4, lock)
	p, warn, err := oidc.New(s.cfg.OIDC, filepath.Join(s.cfg.Server.StateDir, OIDCKeyFile))
	for _, w := range warn {
		s.log.Printf("oidc: %s", w)
	}
	if err != nil {
		s.log.Printf("oidc: provider off: %v", err)
		return
	}
	s.oidc = p
	names := make([]string, 0, len(s.cfg.OIDC.Clients))
	for _, c := range p.Clients() {
		names = append(names, c.ID)
	}
	s.log.Printf("oidc: issuer %s, key %s, clients %s", p.Issuer, p.Key().ID, strings.Join(names, ", "))
}

func (s *Server) oidcRoutes(mux muxer) {
	notFound := func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) }
	// never the frontend's index.html for these paths
	mux.HandleFunc("/oidc/", notFound)
	mux.HandleFunc("/.well-known/", notFound)
	if !s.cfg.OIDC.Enabled() {
		return
	}
	mux.HandleFunc("GET /.well-known/openid-configuration", s.handleOIDCDiscovery)
	mux.HandleFunc("GET /oidc/jwks", s.handleOIDCJWKS)
	mux.HandleFunc("GET /oidc/authorize", s.handleOIDCAuthorize)
	mux.HandleFunc("POST /oidc/authorize", s.handleOIDCAuthorize)
	mux.HandleFunc("POST /oidc/token", s.handleOIDCToken)
	mux.HandleFunc("GET /oidc/userinfo", s.handleOIDCUserinfo)
	mux.HandleFunc("POST /oidc/userinfo", s.handleOIDCUserinfo)
	mux.HandleFunc("GET /oidc/logout", s.handleOIDCLogout)
	mux.HandleFunc("POST /oidc/logout", s.handleOIDCLogout)
}

// oidcJanitor purges expired codes and tokens every minute.
func (s *Server) oidcJanitor(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.oidc.Purge()
		}
	}
}

func (s *Server) handleOIDCDiscovery(w http.ResponseWriter, r *http.Request) {
	if s.oidc == nil {
		oauthErr(w, http.StatusServiceUnavailable, "temporarily_unavailable", "OIDC provider not available – see the portal log")
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=300")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	writeJSON(w, http.StatusOK, s.oidc.Discovery())
}

func (s *Server) handleOIDCJWKS(w http.ResponseWriter, r *http.Request) {
	if s.oidc == nil {
		oauthErr(w, http.StatusServiceUnavailable, "temporarily_unavailable", "OIDC provider not available – see the portal log")
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=300")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	writeJSON(w, http.StatusOK, s.oidc.JWKS())
}

func (s *Server) handleOIDCAuthorize(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	p := s.oidc
	if p == nil {
		s.oidcPage(w, http.StatusServiceUnavailable, pageUnavailable, "")
		return
	}
	q, ok := oidcParams(w, r)
	if !ok {
		s.oidcPage(w, http.StatusBadRequest, pageBadRequest, "")
		return
	}
	ip := clientIP(r)
	// 1. client and redirect_uri: errors are shown here, never redirected, until both are verified
	if len(q["client_id"]) > 1 || len(q["redirect_uri"]) > 1 {
		s.oidcPage(w, http.StatusBadRequest, pageBadRequest, "client_id/redirect_uri")
		return
	}
	clientID, redirectURI := q.Get("client_id"), q.Get("redirect_uri")
	cl := p.Client(clientID)
	if cl == nil {
		s.log.Printf("oidc authorize: unknown client %q ip=%s", logClient(clientID), ip)
		s.oidcPage(w, http.StatusBadRequest, pageUnknownClient, clientID)
		return
	}
	if redirectURI == "" || !cl.HasRedirectURI(redirectURI) {
		s.log.Printf("oidc authorize: client %s: redirect_uri not registered ip=%s", cl.ID, ip)
		s.oidcPage(w, http.StatusBadRequest, pageBadRedirect, redirectURI)
		return
	}
	if !cl.Usable() {
		s.oidcPage(w, http.StatusServiceUnavailable, pageClientOff, cl.DisplayName())
		return
	}
	state := q.Get("state")
	status := http.StatusFound
	if r.Method == http.MethodPost {
		status = http.StatusSeeOther
	}
	reply := func(v url.Values) {
		if state != "" {
			v.Set("state", state)
		}
		v.Set("iss", p.Issuer) // RFC 9207
		sep := "?"
		if strings.Contains(redirectURI, "?") {
			sep = "&"
		}
		http.Redirect(w, r, redirectURI+sep+v.Encode(), status)
	}
	fail := func(code, desc string) {
		reply(url.Values{"error": {code}, "error_description": {desc}})
	}

	// 2. the request itself – errors go back to the app
	for k, v := range q {
		if len(v) > 1 {
			fail("invalid_request", "parameter "+k+" given more than once")
			return
		}
	}
	switch {
	case q.Has("request"):
		fail("request_not_supported", "request objects are not supported")
		return
	case q.Has("request_uri"):
		fail("request_uri_not_supported", "request_uri is not supported")
		return
	case q.Get("response_type") == "":
		fail("invalid_request", "response_type missing")
		return
	case q.Get("response_type") != "code":
		fail("unsupported_response_type", "only response_type=code is supported")
		return
	case q.Get("response_mode") != "" && q.Get("response_mode") != "query":
		fail("invalid_request", "only response_mode=query is supported")
		return
	case len(state) > 1024 || len(q.Get("nonce")) > 512:
		fail("invalid_request", "state or nonce too long")
		return
	}
	scopes := strings.Fields(q.Get("scope"))
	if !containsStr(scopes, "openid") {
		fail("invalid_scope", "scope must contain openid")
		return
	}
	challenge, method := q.Get("code_challenge"), q.Get("code_challenge_method")
	switch {
	case challenge == "" && method != "":
		fail("invalid_request", "code_challenge_method without code_challenge")
		return
	case challenge == "" && cl.RequirePKCE:
		fail("invalid_request", "this client must use PKCE (code_challenge_method=S256)")
		return
	case challenge != "" && method != "S256":
		fail("invalid_request", "only code_challenge_method=S256 is supported")
		return
	case challenge != "" && !oidc.ValidChallenge(challenge):
		fail("invalid_request", "malformed code_challenge")
		return
	}
	prompts := strings.Fields(q.Get("prompt"))
	promptNone, promptLogin := containsStr(prompts, "none"), containsStr(prompts, "login")
	if promptNone && len(prompts) > 1 {
		fail("invalid_request", "prompt=none cannot be combined with other values")
		return
	}
	maxAge := -1
	if v := q.Get("max_age"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			fail("invalid_request", "max_age must be a non-negative number")
			return
		}
		maxAge = n
	}

	// 3. the session cookie of the issuer host is the one that counts
	query := r.URL.RawQuery
	if r.Method == http.MethodPost {
		query = q.Encode()
	}
	if !strings.EqualFold(hostOnly(r.Host), s.issuerHost()) {
		http.Redirect(w, r, p.Issuer+"/oidc/authorize?"+query, status)
		return
	}
	sess, ok := s.oidcSession(r)
	if ok && (promptLogin || (maxAge >= 0 && time.Since(sess.Created) > time.Duration(maxAge)*time.Second)) {
		// a fresh login is wanted: end this session and return without the prompt (avoids a login loop)
		if promptNone {
			fail("login_required", "a new login is required")
			return
		}
		s.endBrowserSession(w, sess)
		ok = false
		q.Del("prompt")
		q.Del("max_age")
		query = q.Encode()
	}
	if !ok {
		if promptNone {
			fail("login_required", "not logged in to the portal")
			return
		}
		back := p.Issuer + "/oidc/authorize?" + query
		if len(back) > 2048 {
			s.oidcPage(w, http.StatusBadRequest, pageBadRequest, "request too long")
			return
		}
		http.Redirect(w, r, p.Issuer+"/login?target="+url.QueryEscape(back), status)
		return
	}

	tid, trole, tperms, tgroup := s.tenantIdentity(r.Context(), sess.User, sess.Groups)
	allowed := cl.AllowedIn(sess.User, sess.Groups, tid)
	if sess.AppOnly {
		// a standard user: only an app that names the account (allowed_users, or a group it has)
		tid, trole, tperms, tgroup = "", "", nil, ""
		allowed = cl.AllowedStandard(sess.User, sess.Groups, s.cfg.Auth.AdminGroups)
	}
	if !allowed {
		why := "not in allowed_groups (" + strings.Join(cl.AllowedGroups, ", ") + ")"
		if sess.AppOnly {
			why = "standard user: the app does not name this account (allowed_users, allowed_groups)"
		}
		s.log.Printf("oidc login denied user=%q client=%s ip=%s: %s", sess.User, cl.ID, ip, why)
		s.oidcAudit(r, model.OIDCEvent{Action: "login", Client: cl.ID, User: sess.User, Error: why})
		fail("access_denied", "you are not allowed to use this app")
		return
	}
	if cl.NeedsMFA(string(s.class(r))) && !oidc.HasSecondFactor(sess.AMR) {
		if _, again := r.Cookie(stepUpCookie); again == nil {
			clearStepUp(w, s.opt.SecureCookie)
			// back from sign-in without a code: the account has no second factor set up
			s.oidcAudit(r, model.OIDCEvent{Action: "login", Client: cl.ID, User: sess.User, Error: "second factor required, none set up"})
			if sess.AppOnly {
				s.endBrowserSession(w, sess)
				s.oidcPage(w, http.StatusForbidden, pageBadRequest, "this app needs a second factor, which is not set up for your account: ask the administrator")
				return
			}
			s.oidcPage(w, http.StatusForbidden, pageBadRequest, "this app needs a second factor: set up the one-time code or a passkey in your portal account first")
			return
		}
		if promptNone {
			fail("login_required", "a second factor is required")
			return
		}
		s.log.Printf("oidc step-up user=%q client=%s origin=%s", sess.User, cl.ID, s.class(r))
		s.endBrowserSession(w, sess)
		back := p.Issuer + "/oidc/authorize?" + query
		if len(back) > 2048 {
			s.oidcPage(w, http.StatusBadRequest, pageBadRequest, "request too long")
			return
		}
		http.SetCookie(w, &http.Cookie{Name: stepUpCookie, Value: "1", Path: "/", MaxAge: 600, HttpOnly: true,
			Secure: s.opt.SecureCookie, SameSite: http.SameSiteLaxMode})
		http.Redirect(w, r, p.Issuer+"/login?target="+url.QueryEscape(back), status)
		return
	}
	// the gate is passed: the marker of an earlier step-up has done its job
	if _, has := r.Cookie(stepUpCookie); has == nil {
		clearStepUp(w, s.opt.SecureCookie)
	}
	id := oidc.Identity{Login: sess.User, Name: s.accountName(sess.User), Groups: sess.Groups, AuthTime: sess.Created, AMR: sess.AMR,
		Tenant: tid, TenantRole: trole, Permissions: tperms, Standard: sess.AppOnly}
	if tgroup != "" && !auth.InAnyGroup(id.Groups, []string{tgroup}) {
		id.Groups = append(append([]string{}, id.Groups...), tgroup) // the tenant group is always among the groups
	}
	code, err := p.IssueCode(oidc.Request{ClientID: cl.ID, RedirectURI: redirectURI, Nonce: q.Get("nonce"),
		Challenge: challenge, Scopes: oidc.GrantedScopes(scopes)}, id)
	if err != nil {
		s.log.Printf("oidc authorize: %v", err)
		fail("temporarily_unavailable", "try again later")
		return
	}
	s.log.Printf("oidc login ok user=%q client=%s ip=%s", sess.User, cl.ID, ip)
	s.oidcAudit(r, model.OIDCEvent{Action: "login", Client: cl.ID, User: sess.User})
	reply(url.Values{"code": {code}})
}

// oidcParams returns the request parameters: query of a GET, form body of a POST.
func oidcParams(w http.ResponseWriter, r *http.Request) (url.Values, bool) {
	if r.Method != http.MethodPost {
		if len(r.URL.RawQuery) > 8192 {
			return nil, false
		}
		q, err := url.ParseQuery(r.URL.RawQuery)
		return q, err == nil
	}
	if ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); ct != "application/x-www-form-urlencoded" {
		return nil, false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		return nil, false
	}
	return r.PostForm, true
}

// oidcSession returns the session that counts for app sign-in: the complete portal
// session, else the app session of a standard user (oidc.allow_standard_users).
func (s *Server) oidcSession(r *http.Request) (auth.Session, bool) {
	if c, err := r.Cookie(s.cookieName()); err == nil {
		sess, ok := s.sessions.Get(c.Value, true) // signing in to an app is user activity
		// the per-app client policy decides which app they may use
		if ok && !sess.AppOnly {
			if sess.SetupOnly || !s.mayLogin(r.Context(), sess.User, sess.Groups) || !s.accountValid(r.Context(), sess) {
				return auth.Session{}, false
			}
			// app sign-in follows the user's origin rule (token/userinfo requests come from the server, not judged)
			if !s.originSession(r, sess) {
				return auth.Session{}, false
			}
			// accountValid may have refreshed the groups
			return s.sessions.Get(c.Value, false)
		}
	}
	// the app session of a standard user lives under its own cookie
	if !s.standardOn() {
		return auth.Session{}, false
	}
	c, err := r.Cookie(s.appCookieName())
	if err != nil {
		return auth.Session{}, false
	}
	sess, ok := s.sessions.Get(c.Value, true)
	if !ok || !sess.AppOnly || sess.SetupOnly || !s.accountValid(r.Context(), sess) || !s.originSession(r, sess) {
		return auth.Session{}, false
	}
	return s.sessions.Get(c.Value, false)
}

// stepUpCookie marks a browser sent to sign in again because an app needs a second
// factor; login then ignores trusted devices (also breaks loops without a second factor).
const stepUpCookie = "nasportal_stepup"

// clearStepUp expires the step-up marker (set while the user signs in with a code).
func clearStepUp(w http.ResponseWriter, secure bool) {
	http.SetCookie(w, &http.Cookie{Name: stepUpCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true,
		Secure: secure, SameSite: http.SameSiteLaxMode})
}

func (s *Server) endBrowserSession(w http.ResponseWriter, sess auth.Session) {
	s.sessions.Delete(sess.Token)
	name := s.cookieName()
	if sess.AppOnly {
		name = s.appCookieName()
	}
	s.clearCookie(w, name)
}

func (s *Server) issuerHost() string {
	u, err := url.Parse(s.cfg.OIDC.Issuer)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

func hostOnly(h string) string {
	if hh, _, err := net.SplitHostPort(h); err == nil {
		h = hh
	}
	return strings.ToLower(strings.Trim(h, "[]"))
}

// safeTarget accepts login return targets: https on the portal host (SafeTarget) or the issuer's origin.
func (s *Server) safeTarget(target, requestHost string) (string, bool) {
	if t, ok := SafeTarget(target, requestHost); ok {
		return t, true
	}
	iss := s.cfg.OIDC.Issuer
	if iss == "" || len(target) > 2048 || !strings.HasPrefix(target, iss+"/") {
		return "", false
	}
	u, err := url.Parse(target)
	if err != nil || u.User != nil || u.Opaque != "" || u.Scheme+"://"+u.Host != iss || strings.ContainsAny(u.Host, "\\@") {
		return "", false
	}
	u.Fragment = ""
	return u.String(), true
}

func oauthErr(w http.ResponseWriter, status int, code, desc string) {
	writeJSON(w, status, map[string]string{"error": code, "error_description": desc})
}

func (s *Server) handleOIDCToken(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Pragma", "no-cache")
	p := s.oidc
	if p == nil {
		oauthErr(w, http.StatusServiceUnavailable, "temporarily_unavailable", "OIDC provider not available")
		return
	}
	ip := clientIP(r)
	limKey := "oidc:" + ipKey(ip)
	if ok, wait := s.oidcLimit.Allow(limKey); !ok {
		h.Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		oauthErr(w, http.StatusTooManyRequests, "temporarily_unavailable", "too many failed requests – try again later")
		return
	}
	if ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); ct != "application/x-www-form-urlencoded" {
		oauthErr(w, http.StatusBadRequest, "invalid_request", "Content-Type must be application/x-www-form-urlencoded")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		oauthErr(w, http.StatusBadRequest, "invalid_request", "malformed form body")
		return
	}
	f := r.PostForm
	for k, v := range f {
		if len(v) > 1 {
			oauthErr(w, http.StatusBadRequest, "invalid_request", "parameter "+k+" given more than once")
			return
		}
	}
	failClient := func(id, why string) {
		s.oidcLimit.Fail(limKey)
		s.log.Printf("oidc token: client authentication failed client=%q ip=%s: %s", logClient(id), ip, why)
		s.oidcAudit(r, model.OIDCEvent{Action: "token", Client: id, Error: "client authentication failed: " + why})
		h.Set("WWW-Authenticate", `Basic realm="nasportal", charset="UTF-8"`)
		oauthErr(w, http.StatusUnauthorized, "invalid_client", "client authentication failed")
	}
	var id string
	var secrets []string
	bu, bp, basic := r.BasicAuth()
	switch {
	case basic && f.Has("client_secret"):
		oauthErr(w, http.StatusBadRequest, "invalid_request", "use only one client authentication method")
		return
	case basic:
		// RFC 6749 2.3.1: the secret may be form-encoded; try as sent and decoded
		id = formDecode(bu)
		if bp != "" {
			secrets = []string{bp}
			if d := formDecode(bp); d != bp {
				secrets = append(secrets, d)
			}
		}
		if fid := f.Get("client_id"); fid != "" && fid != id {
			oauthErr(w, http.StatusBadRequest, "invalid_request", "client_id differs from the authenticated client")
			return
		}
	case f.Get("client_secret") != "":
		id = f.Get("client_id")
		secrets = []string{f.Get("client_secret")}
	default:
		id = f.Get("client_id")
	}
	var cl *oidc.Client
	if len(secrets) == 0 {
		// no secret: only public clients (auth method "none"); their codes are bound to PKCE
		if cl = p.AuthenticatePublic(id); cl == nil {
			failClient(id, "no client credentials")
			return
		}
	} else if cl = p.Authenticate(id, secrets...); cl == nil {
		why := "unknown client or wrong secret"
		if c := p.Client(id); c != nil && c.Public {
			why = "a public client must not send a secret"
		}
		failClient(id, why)
		return
	}
	switch gt := f.Get("grant_type"); gt {
	case "authorization_code":
	case "":
		oauthErr(w, http.StatusBadRequest, "invalid_request", "grant_type missing")
		return
	default:
		oauthErr(w, http.StatusBadRequest, "unsupported_grant_type", "only authorization_code is supported")
		return
	}
	// a standard user's code is re-checked against account and app policy (may have changed since authorize)
	if cid, cclient, found := p.PeekCode(f.Get("code")); found && cid.Standard && cclient == cl.ID {
		if !s.standardOn() || !s.standardAllowedNow(r.Context(), cid.Login, cl.ID, true) {
			p.SpendCode(f.Get("code"))
			s.oidcLimit.Fail(limKey)
			s.log.Printf("oidc token: standard user %q no longer allowed for client=%s ip=%s", cid.Login, cl.ID, ip)
			s.oidcAudit(r, model.OIDCEvent{Action: "token", Client: cl.ID, User: cid.Login, Error: "standard user no longer allowed for this app"})
			oauthErr(w, http.StatusBadRequest, "invalid_grant", "the account is no longer allowed to use this app")
			return
		}
	}
	resp, user, err := p.Redeem(cl.ID, f.Get("code"), f.Get("redirect_uri"), f.Get("code_verifier"))
	if err != nil {
		var ge *oidc.GrantError
		if errors.As(err, &ge) {
			s.oidcLimit.Fail(limKey)
			s.log.Printf("oidc token: invalid_grant client=%s user=%q ip=%s: %s", cl.ID, user, ip, ge.Desc)
			s.oidcAudit(r, model.OIDCEvent{Action: "token", Client: cl.ID, User: user, Error: ge.Desc})
			oauthErr(w, http.StatusBadRequest, "invalid_grant", ge.Desc)
			return
		}
		s.log.Printf("oidc token: %v", err)
		oauthErr(w, http.StatusInternalServerError, "server_error", "cannot issue the tokens")
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func formDecode(s string) string {
	if d, err := url.QueryUnescape(s); err == nil {
		return d
	}
	return s
}

func (s *Server) handleOIDCUserinfo(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Pragma", "no-cache")
	p := s.oidc
	if p == nil {
		oauthErr(w, http.StatusServiceUnavailable, "temporarily_unavailable", "OIDC provider not available")
		return
	}
	tok := ""
	if a := r.Header.Get("Authorization"); a != "" {
		scheme, v, _ := strings.Cut(a, " ")
		if !strings.EqualFold(scheme, "Bearer") {
			h.Set("WWW-Authenticate", `Bearer realm="nasportal", error="invalid_request"`)
			oauthErr(w, http.StatusUnauthorized, "invalid_request", "use the Bearer scheme")
			return
		}
		tok = strings.TrimSpace(v)
	} else if r.Method == http.MethodPost {
		if ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); ct == "application/x-www-form-urlencoded" {
			r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
			if r.ParseForm() == nil {
				tok = r.PostForm.Get("access_token")
			}
		}
	}
	if tok == "" {
		h.Set("WWW-Authenticate", `Bearer realm="nasportal"`)
		oauthErr(w, http.StatusUnauthorized, "invalid_request", "access token missing")
		return
	}
	claims, login, ok := p.UserInfo(tok)
	if ok {
		if tid, cid, found := p.TokenIdentity(tok); found && tid.Standard {
			// standard user: still a standard user, and the app still names it
			if !s.standardOn() || !s.standardAllowedNow(r.Context(), login, cid, false) {
				p.RevokeUser(login)
				ok = false
			}
		} else if !s.accountValid(r.Context(), auth.Session{User: login}) {
			p.RevokeUser(login) // locked, deleted or no longer an admin meanwhile
			ok = false
		}
	}
	if !ok {
		h.Set("WWW-Authenticate", `Bearer realm="nasportal", error="invalid_token", error_description="unknown or expired access token"`)
		oauthErr(w, http.StatusUnauthorized, "invalid_token", "unknown or expired access token")
		return
	}
	writeJSON(w, http.StatusOK, claims)
}

func (s *Server) handleOIDCLogout(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	p := s.oidc
	if p == nil {
		s.oidcPage(w, http.StatusServiceUnavailable, pageUnavailable, "")
		return
	}
	q, ok := oidcParams(w, r)
	if !ok {
		q = url.Values{}
	}
	// which client? client_id and/or id_token_hint (our signature; expired is fine)
	var cl *oidc.Client
	trusted := true
	if hint := q.Get("id_token_hint"); hint != "" {
		auds, err := p.HintClients(hint)
		if err != nil {
			s.log.Printf("oidc logout: id_token_hint rejected: %v", err)
			trusted = false
		}
		for _, a := range auds {
			if c := p.Client(a); c != nil {
				cl = c
				break
			}
		}
	}
	if cid := q.Get("client_id"); cid != "" {
		c := p.Client(cid)
		if cl != nil && c != cl {
			trusted = false // client_id and hint disagree
		}
		cl = c
	}
	if !trusted {
		cl = nil
	}
	clientID := ""
	if cl != nil {
		clientID = cl.ID
	}
	// both kinds: the portal session and the app session of a standard user
	for _, user := range s.logoutCookies(w, r) {
		s.log.Printf("oidc logout user=%q client=%s ip=%s", user, clientID, clientIP(r))
		s.oidcAudit(r, model.OIDCEvent{Action: "logout", Client: clientID, User: user})
	}
	if plr := q.Get("post_logout_redirect_uri"); plr != "" {
		if cl != nil && cl.HasPostLogoutURI(plr) {
			if st := q.Get("state"); st != "" {
				sep := "?"
				if strings.Contains(plr, "?") {
					sep = "&"
				}
				plr += sep + url.Values{"state": {st}}.Encode()
			}
			http.Redirect(w, r, plr, http.StatusFound)
			return
		}
		s.log.Printf("oidc logout: post_logout_redirect_uri not registered for client %q – going to the login page", clientID)
	}
	http.Redirect(w, r, "/login", http.StatusFound)
}

// oidcAudit writes an event to the audit log (through the root helper).
func (s *Server) oidcAudit(r *http.Request, ev model.OIDCEvent) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
	defer cancel()
	ctx = priv.WithActor(ctx, model.Actor{User: ev.User, IP: clientIP(r)})
	if err := s.src.OIDCAudit(ctx, ev); err != nil {
		s.log.Printf("oidc audit: %v", err)
	}
}

// accountName is the full name of a user from the last account check.
func (s *Server) accountName(user string) string {
	s.accounts.mu.Lock()
	defer s.accounts.mu.Unlock()
	return s.accounts.m[user].name
}

// logClient keeps junk out of the log.
func logClient(id string) string {
	if len(id) > 64 || strings.ContainsFunc(id, func(r rune) bool { return r < 0x21 || r > 0x7e }) {
		return "<ungültig>"
	}
	return id
}

func containsStr(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

type oidcPageKind int

const (
	pageBadRequest oidcPageKind = iota
	pageUnknownClient
	pageBadRedirect
	pageClientOff
	pageUnavailable
)

var oidcTexts = map[string]map[oidcPageKind][2]string{
	"de": {
		pageBadRequest:    {"Ungültige Anmeldeanfrage", "Die Anwendung hat eine fehlerhafte Anfrage geschickt."},
		pageUnknownClient: {"Unbekannte Anwendung", "Diese Anwendung ist im Portal nicht eingetragen (Abschnitt [[oidc.clients]] der Konfiguration)."},
		pageBadRedirect:   {"Rücksprungadresse nicht eingetragen", "Die Anwendung möchte nach der Anmeldung an eine Adresse zurück, die für sie nicht eingetragen ist (redirect_uri). Aus Sicherheitsgründen geht es hier nicht weiter."},
		pageClientOff:     {"Anwendung nicht verfügbar", "Das Geheimnis dieser Anwendung konnte beim Start des Portals nicht gelesen werden – siehe Protokoll des Portals."},
		pageUnavailable:   {"Zentrale Anmeldung nicht verfügbar", "Die zentrale Anmeldung (OIDC) konnte nicht gestartet werden – siehe Protokoll des Portals."},
	},
	"en": {
		pageBadRequest:    {"Invalid sign-in request", "The app sent a malformed request."},
		pageUnknownClient: {"Unknown app", "This app is not registered with the portal ([[oidc.clients]] in the configuration)."},
		pageBadRedirect:   {"Return address not registered", "The app wants to return to an address that is not registered for it (redirect_uri). For security reasons the sign-in stops here."},
		pageClientOff:     {"App not available", "The secret of this app could not be read when the portal started – see the portal log."},
		pageUnavailable:   {"Single sign-on not available", "Single sign-on (OIDC) could not be started – see the portal log."},
	},
}

var oidcPageTmpl = template.Must(template.New("oidc").Parse(`<!doctype html>
<html lang="{{.Lang}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="robots" content="noindex"><title>{{.Title}}</title>
<style>body{font-family:system-ui,sans-serif;max-width:38rem;margin:4rem auto;padding:0 1rem;line-height:1.5;color:#1b1f24;background:#f6f7f9}
@media (prefers-color-scheme:dark){body{color:#e6e8eb;background:#14171a}a{color:#8ab4ff}}
h1{font-size:1.35rem}code{font-size:.9em;word-break:break-all}</style></head>
<body><h1>{{.Title}}</h1><p>{{.Text}}</p>{{if .Detail}}<p><code>{{.Detail}}</code></p>{{end}}<p><a href="/">{{.Back}}</a></p></body></html>
`))

// oidcPage shows an error in the browser instead of redirecting anywhere.
func (s *Server) oidcPage(w http.ResponseWriter, status int, kind oidcPageKind, detail string) {
	lang := s.cfg.UI.Language
	if oidcTexts[lang] == nil {
		lang = "de"
	}
	t := oidcTexts[lang][kind]
	back := "Zum Portal"
	if lang == "en" {
		back = "To the portal"
	}
	if len(detail) > 300 {
		detail = detail[:300] + "…"
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_ = oidcPageTmpl.Execute(w, map[string]string{"Lang": lang, "Title": t[0], "Text": t[1], "Detail": detail, "Back": back})
}
