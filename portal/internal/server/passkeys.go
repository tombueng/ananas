package server

// Passkeys (WebAuthn): second factor and passwordless login, off with [auth] passkeys = false.
// The checks (challenge, origin, RP ID hash, signature, counter) run in the root helper.
//
//	GET  /api/account/passkeys                       list
//	POST /api/account/passkeys/register/start|finish register a passkey
//	POST /api/account/passkeys/{id}/rename|remove    remove needs the password unless the login is fresh
//	POST /api/login/passkey/start|finish             login (with a ticket: second factor)
//
// Without a ticket the passkey must verify the user (PIN or biometrics) and counts as two factors.

import (
	"net/http"
	"strings"
	"time"

	"nasportal/internal/auth"
	"nasportal/internal/model"
	"nasportal/internal/priv"
	"nasportal/internal/webauthn"
)

// freshLogin: removing a passkey needs no password this long after the login.
const freshLogin = 5 * time.Minute

func (s *Server) initPasskeys() {
	lock := time.Duration(s.cfg.Auth.LockoutMinutes) * time.Minute
	s.pkStart = auth.NewLimiter(s.cfg.Auth.MaxFailures*6, lock)
	if !s.cfg.Auth.Passkeys {
		return
	}
	id, origins, err := s.cfg.PasskeyRP()
	if err != nil && !s.src.Mock() {
		s.log.Printf("passkeys: %v – switched off", err)
		return
	}
	if err != nil { // demo: the browser on this machine
		id, origins = "localhost", nil
	}
	s.pkRP, s.pkOrigins, s.pkOn = id, origins, true
	s.log.Printf("passkeys: relying party %s, origins %s, user verification %s", id, strings.Join(origins, " "), s.pkUV())
}

func (s *Server) pkUV() string {
	if s.cfg.Auth.PasskeyUserVerification == "required" {
		return "required"
	}
	return "preferred"
}

// passkeyHere: passkeys can be used on the address the request came to.
func (s *Server) passkeyHere(r *http.Request) bool {
	if !s.pkOn {
		return false
	}
	host := r.Host
	if s.src.Mock() {
		h := host
		if i := strings.LastIndex(h, ":"); i >= 0 {
			h = h[:i]
		}
		if h == "localhost" {
			return true
		}
	}
	for _, o := range s.pkOrigins {
		if strings.EqualFold(o, "https://"+host) || (!s.opt.TLS && strings.EqualFold(o, "http://"+host)) {
			return true
		}
	}
	return false
}

func (s *Server) passkeyRoutes(mux muxer) {
	a := s.authed
	mux.HandleFunc("GET /api/account/passkeys", a(s.handlePasskeyList))
	mux.HandleFunc("POST /api/account/passkeys/register/start", a(s.handlePasskeyRegStart))
	mux.HandleFunc("POST /api/account/passkeys/register/finish", a(s.handlePasskeyRegFinish))
	mux.HandleFunc("POST /api/account/passkeys/{id}/rename", a(s.handlePasskeyRename))
	mux.HandleFunc("POST /api/account/passkeys/{id}/remove", a(s.handlePasskeyRemove))
	mux.HandleFunc("POST /api/login/passkey/start", s.handlePasskeyLoginStart)
	mux.HandleFunc("POST /api/login/passkey/finish", s.handlePasskeyLoginFinish)
}

func (s *Server) passkeyOff(w http.ResponseWriter) bool {
	if s.pkOn {
		return false
	}
	writeErr(w, http.StatusNotFound, "passkeys_off", "passkeys are switched off")
	return true
}

func (s *Server) handlePasskeyList(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	l, err := s.src.PasskeyList(s.actx(r, sess), sess.User)
	if err != nil {
		s.writeModelErr(w, err)
		return
	}
	l.Enabled = l.Enabled && s.pkOn
	l.PasswordRequired = time.Since(sess.Created) > freshLogin
	l.Required = s.totpRequired(sess)
	writeJSON(w, http.StatusOK, l)
}

func (s *Server) handlePasskeyRegStart(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	if s.passkeyOff(w) {
		return
	}
	var b struct {
		Password string `json:"password"`
	}
	if !readJSON(w, r, &b) {
		return
	}
	// like removing: needs the password unless the login is fresh (a stolen session must not add a key)
	if b.Password == "" && time.Since(sess.Created) > freshLogin {
		writeErr(w, http.StatusForbidden, "password_required", "enter your password to add a passkey")
		return
	}
	if ok, wait := s.pkStart.Attempt("ip:" + ipKey(clientIP(r))); !ok {
		s.writeRateLimit(w, int(wait.Seconds())+1)
		return
	}
	userKey := "user:" + strings.ToLower(sess.User)
	if b.Password != "" {
		if ok, wait := s.userLimit.Attempt(userKey); !ok {
			s.writeRateLimit(w, int(wait.Seconds())+1)
			return
		}
	}
	opt, err := s.src.PasskeyRegStart(s.actx(r, sess), sess.User, b.Password)
	if err != nil && model.KindOf(err) == model.KindDenied {
		time.Sleep(400 * time.Millisecond)
	} else if err == nil && b.Password != "" {
		s.userLimit.Reset(userKey)
	}
	s.resultJSON(w, opt, err)
}

func (s *Server) resultJSON(w http.ResponseWriter, v any, err error) {
	if err != nil {
		if model.KindOf(err) == model.KindBusy {
			s.writeRateLimit(w, 60)
			return
		}
		s.writeModelErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) handlePasskeyRegFinish(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	if s.passkeyOff(w) {
		return
	}
	var b webauthn.RegistrationResponse
	if !readJSON(w, r, &b) {
		return
	}
	ctx := s.actx(r, sess)
	hadFactor := s.hasSecondFactor(r, sess.User)
	p, err := s.src.PasskeyRegFinish(ctx, sess.User, b)
	if err != nil {
		if model.KindOf(err) == model.KindDenied {
			s.log.Printf("passkey registration refused user=%q ip=%s: %v", sess.User, clientIP(r), err)
			writeErr(w, http.StatusBadRequest, "bad_passkey", "the passkey was not accepted")
			return
		}
		s.writeModelErr(w, err)
		return
	}
	s.sessions.FinishSetup(sess.User)
	if !hadFactor {
		s.endSessions(sess.User, sess.Token, "passkey added")
	}
	writeJSON(w, http.StatusOK, p)
}

// hasSecondFactor: TOTP or at least one passkey.
func (s *Server) hasSecondFactor(r *http.Request, user string) bool {
	ctx := priv.WithActor(r.Context(), model.Actor{User: user, IP: clientIP(r)})
	if st, err := s.src.TOTPStatus(ctx, user); err == nil && st.Enabled {
		return true
	}
	l, err := s.src.PasskeyList(ctx, user)
	return err == nil && len(l.Passkeys) > 0
}

func (s *Server) handlePasskeyRename(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	var b struct {
		Name string `json:"name"`
	}
	if !readJSON(w, r, &b) {
		return
	}
	s.result(w, nil, s.src.PasskeyRename(s.actx(r, sess), sess.User, r.PathValue("id"), b.Name))
}

func (s *Server) handlePasskeyRemove(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	var b struct {
		Password string `json:"password"`
	}
	if !readJSON(w, r, &b) {
		return
	}
	if b.Password == "" && time.Since(sess.Created) > freshLogin {
		writeErr(w, http.StatusForbidden, "password_required", "enter your password to remove a passkey")
		return
	}
	ctx := s.actx(r, sess)
	if s.totpRequired(sess) {
		if l, err := s.src.PasskeyList(ctx, sess.User); err == nil && len(l.Passkeys) <= 1 {
			if st, err := s.src.TOTPStatus(ctx, sess.User); err != nil || !st.Enabled {
				writeErr(w, http.StatusForbidden, "totp_required", "a second factor is mandatory for your group")
				return
			}
		}
	}
	userKey := "user:" + strings.ToLower(sess.User)
	if b.Password != "" {
		if ok, wait := s.userLimit.Attempt(userKey); !ok {
			s.writeRateLimit(w, int(wait.Seconds())+1)
			return
		}
	}
	err := s.src.PasskeyDelete(ctx, sess.User, r.PathValue("id"), b.Password)
	if err != nil && model.KindOf(err) == model.KindDenied {
		time.Sleep(400 * time.Millisecond)
	} else if err == nil && b.Password != "" {
		s.userLimit.Reset(userKey)
	}
	if err != nil {
		s.writeModelErr(w, err)
		return
	}
	s.endSessions(sess.User, sess.Token, "passkey removed")
	s.result(w, nil, nil)
}

type passkeyStartReq struct {
	Username string `json:"username,omitempty"`
	Ticket   string `json:"ticket,omitempty"`
}

func (s *Server) handlePasskeyLoginStart(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		writeErr(w, http.StatusForbidden, "csrf", "cross-site request refused")
		return
	}
	if s.passkeyOff(w) {
		return
	}
	var req passkeyStartReq
	if !readJSON(w, r, &req) {
		return
	}
	ip := clientIP(r)
	if ok, wait := s.pkStart.Attempt("ip:" + ipKey(ip)); !ok {
		s.writeRateLimit(w, int(wait.Seconds())+1)
		return
	}
	user := strings.TrimSpace(req.Username)
	if req.Ticket != "" {
		tk, ok := s.tickets.Get(req.Ticket, ip)
		if !ok {
			writeErr(w, http.StatusUnauthorized, "ticket_invalid", "login step expired – enter the password again")
			return
		}
		user = tk.User
	} else if user != "" && !auth.ValidUsername(user) {
		writeErr(w, http.StatusBadRequest, "invalid", "invalid user name")
		return
	}
	opt, err := s.src.PasskeyLoginStart(priv.WithActor(r.Context(), model.Actor{User: user, IP: ip}), user)
	s.resultJSON(w, opt, err)
}

type passkeyLoginReq struct {
	webauthn.AssertionResponse
	Ticket   string `json:"ticket,omitempty"`
	Target   string `json:"target,omitempty"`
	Remember bool   `json:"remember,omitempty"`
}

func (s *Server) handlePasskeyLoginFinish(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		writeErr(w, http.StatusForbidden, "csrf", "cross-site request refused")
		return
	}
	if s.passkeyOff(w) {
		return
	}
	var req passkeyLoginReq
	if !readJSON(w, r, &req) {
		return
	}
	ip := clientIP(r)
	if ok, wait := s.ipLimit.Attempt("ip:" + ipKey(ip)); !ok { // counted before the check, a success resets it
		s.writeRateLimit(w, int(wait.Seconds())+1)
		return
	}
	expect, target := "", req.Target
	if req.Ticket != "" {
		tk, ok := s.tickets.Get(req.Ticket, ip)
		if !ok {
			time.Sleep(400 * time.Millisecond)
			writeErr(w, http.StatusUnauthorized, "ticket_invalid", "login step expired – enter the password again")
			return
		}
		expect = tk.User
		if target == "" {
			target = tk.Target
		}
	}
	ctx := priv.WithActor(r.Context(), model.Actor{User: expect, IP: ip})
	res, err := s.src.PasskeyLoginFinish(ctx, expect, req.AssertionResponse)
	if err != nil {
		if req.Ticket != "" {
			s.tickets.Fail(req.Ticket)
		}
		if model.KindOf(err) == model.KindBusy {
			s.writeRateLimit(w, 60)
			return
		}
		s.log.Printf("passkey login failed user=%q ip=%s: %v", logUser(expect), ip, err)
		time.Sleep(400 * time.Millisecond)
		if model.KindOf(err) == model.KindDenied {
			writeErr(w, http.StatusUnauthorized, "bad_passkey", "the passkey was not accepted")
			return
		}
		s.writeModelErr(w, err)
		return
	}
	if req.Ticket == "" && !res.UV {
		s.log.Printf("passkey login refused user=%q ip=%s: no user verification", res.User, ip)
		time.Sleep(400 * time.Millisecond)
		writeErr(w, http.StatusUnauthorized, "passkey_needs_uv", "this passkey cannot sign in without a password")
		return
	}
	st, err := s.src.AccountStatus(ctx, res.User)
	_, appOK := s.appLoginAllowed(ctx, st, r.Host, target)
	if err != nil || !st.Exists || st.Locked || st.Expired || !(auth.InAnyGroup(st.Groups, s.cfg.Auth.AdminGroups) || appOK) {
		s.log.Printf("passkey login refused user=%q ip=%s: account not allowed (%v)", res.User, ip, err)
		time.Sleep(400 * time.Millisecond)
		writeErr(w, http.StatusUnauthorized, "bad_passkey", "the passkey was not accepted")
		return
	}
	if !s.loginOrigin(w, r, res.User, st.Origin) {
		return
	}
	amr := []string{"hwk", "user", "mfa"}
	if req.Ticket != "" {
		s.tickets.Delete(req.Ticket)
		amr = []string{"pwd", "hwk", "user", "mfa"} // password + key: two factors, with or without UV
	}
	s.finishLogin(w, r, res.User, st.Groups, false, req.Remember, target, amr,
		map[string]any{"factor": "passkey", "passkey": res.Name})
}
