package server

// Two-factor login (TOTP) and the backup status. POST /api/login {username, password}
// answers {"totp_required": true, "ticket", "expires"}; POST /api/login/totp {ticket, code}
// then gives the session. Sessions of users who must set up TOTP (auth.totp_required_groups)
// are restricted to the setup routes until the second factor is confirmed.

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"nasportal/internal/auth"
	"nasportal/internal/model"
	"nasportal/internal/priv"
	"nasportal/internal/totp"
)

// setupRoutes work for setup-only sessions.
var setupRoutes = map[string]bool{
	"/api/session": true, "/api/logout": true, "/api/account/totp": true,
	"/api/account/totp/start": true, "/api/account/totp/confirm": true,
	"/api/account/passkeys": true, "/api/account/passkeys/register/start": true,
	"/api/account/passkeys/register/finish": true,
}

func (s *Server) v041Routes(mux muxer) {
	a := s.authed
	mux.HandleFunc("POST /api/login/totp", s.handleLoginTOTP)
	mux.HandleFunc("GET /api/account/totp", a(s.handleTOTPStatus))
	mux.HandleFunc("POST /api/account/totp/start", a(s.handleTOTPStart))
	mux.HandleFunc("POST /api/account/totp/confirm", a(s.handleTOTPConfirm))
	mux.HandleFunc("POST /api/account/totp/disable", a(s.handleTOTPDisable))
	mux.HandleFunc("GET /api/backup", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		b, err := s.src.Backup(s.actx(r, sess))
		if err == nil && !b.Send.Configured {
			// the outgoing direction is known to the history service (Kopia jobs), not to the helper
			if c := s.outsideCheck(r.Context()); c.Done {
				b.Send = model.BackupSend{Configured: true, Targets: []string{}}
			} else if c.Hint == "die erste Sicherung läuft noch" {
				b.Send.Note, b.Send.NoteEN = c.Hint, c.HintEN
			}
		}
		s.result(w, b, err)
	}))
}

func (s *Server) writeRateLimit(w http.ResponseWriter, secs int) {
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "too many failed logins",
		"code": "ratelimit", "retry_after": secs})
}

// finishLogin creates the session and answers like a successful login; amr is the OIDC "amr" claim.
func (s *Server) finishLogin(w http.ResponseWriter, r *http.Request, user string, groups []string, setupOnly, remember bool, target string, amr []string, extra map[string]any) {
	ip := clientIP(r)
	// a portal session, or for standard users an app session for the app in the target; anything else is refused like a wrong password
	appOnly, appTarget, allowed := s.loginKind(r.Context(), r, user, groups, target)
	if !allowed {
		s.log.Printf("login refused user=%q ip=%s: no access to the portal and no app named", logUser(user), ip)
		time.Sleep(400 * time.Millisecond)
		writeErr(w, http.StatusUnauthorized, "bad_credentials", "invalid username or password")
		return
	}
	s.ipLimit.Refund("ip:" + ipKey(ip)) // only this attempt; the failures of the IP stay (P1-2)
	s.userLimit.Reset("user:" + strings.ToLower(user))
	if appOnly {
		sess := s.sessions.CreateApp(user, groups, remember, amr...)
		s.sessions.SetOrigin(sess.Token, string(s.class(r)))
		s.dropOtherKind(w, r, true)
		s.setAppCookie(w, sess.Token, sess.Remember)
		s.log.Printf("login ok (app only) user=%q ip=%s class=%s remember=%v", user, ip, s.class(r), sess.Remember)
		info := appSessionInfo(*sess, appTarget)
		for k, v := range extra {
			info[k] = v
		}
		writeJSON(w, http.StatusOK, info)
		return
	}
	sess := s.sessions.CreateLogin(user, groups, setupOnly, remember, amr...)
	s.sessions.SetOrigin(sess.Token, string(s.class(r)))
	s.dropOtherKind(w, r, false)
	s.sessionCookie(w, sess.Token, sess.Remember)
	s.log.Printf("login ok user=%q ip=%s class=%s setup_only=%v remember=%v", user, ip, s.class(r), setupOnly, sess.Remember)
	info := s.sessionInfo(*sess)
	for k, v := range extra {
		info[k] = v
	}
	if t, ok := s.safeTarget(target, r.Host); ok && !setupOnly {
		info["redirect"] = t
	}
	writeJSON(w, http.StatusOK, info)
}

type totpLoginReq struct {
	Ticket      string `json:"ticket"`
	Code        string `json:"code"`
	Target      string `json:"target,omitempty"`
	TrustDevice bool   `json:"trust_device,omitempty"`
	Remember    bool   `json:"remember,omitempty"`
}

// handleLoginTOTP is the second login step; wrong codes count into the same lockout as wrong passwords.
func (s *Server) handleLoginTOTP(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		writeErr(w, http.StatusForbidden, "csrf", "cross-site request refused")
		return
	}
	var req totpLoginReq
	if !readJSON(w, r, &req) {
		return
	}
	ip := clientIP(r)
	if ok, wait := s.ipLimit.Attempt("ip:" + ipKey(ip)); !ok { // M-2: counted before the check
		s.writeRateLimit(w, int(wait.Seconds())+1)
		return
	}
	tk, ok := s.tickets.Get(req.Ticket, ip)
	if !ok {
		time.Sleep(400 * time.Millisecond)
		writeErr(w, http.StatusUnauthorized, "ticket_invalid", "login step expired – enter the password again")
		return
	}
	userKey := "user:" + strings.ToLower(tk.User)
	if ok, wait := s.userLimit.Attempt(userKey); !ok {
		s.writeRateLimit(w, int(wait.Seconds())+1)
		return
	}
	ctx := priv.WithActor(r.Context(), model.Actor{User: tk.User, IP: ip})
	res, err := s.src.TOTPVerify(ctx, tk.User, req.Code)
	if err != nil {
		if model.KindOf(err) == model.KindBusy {
			s.writeRateLimit(w, 300)
			return
		}
		s.tickets.Fail(req.Ticket)
		s.log.Printf("login second factor failed user=%q ip=%s: %v", tk.User, ip, err)
		time.Sleep(400 * time.Millisecond)
		if model.KindOf(err) == model.KindDenied {
			writeErr(w, http.StatusUnauthorized, "bad_code", "wrong code")
			return
		}
		s.writeModelErr(w, err)
		return
	}
	// the rule may have changed since the password step
	if st, err := s.src.AccountStatus(ctx, tk.User); err == nil && !s.loginOrigin(w, r, tk.User, st.Origin) {
		s.tickets.Delete(req.Ticket)
		return
	}
	s.tickets.Delete(req.Ticket)
	target := req.Target
	if target == "" {
		target = tk.Target
	}
	extra := map[string]any{"factor": res.Factor, "recovery_left": res.RecoveryLeft}
	if req.TrustDevice && s.mayLogin(r.Context(), tk.User, tk.Groups) { // never for an app-only sign-in
		if d, ok := s.trustDevice(w, r, tk.User); ok {
			extra["trusted_until"] = d.Expires.Unix()
		}
	}
	s.finishLogin(w, r, tk.User, tk.Groups, false, req.Remember, target, []string{"pwd", "otp"}, extra)
}

// trustDays is 0 when "Trust this device" is off.
func (s *Server) trustDays() int {
	if s.devices == nil {
		return 0
	}
	return s.cfg.Auth.TrustDeviceDays
}

func (s *Server) totpRequired(sess auth.Session) bool {
	return auth.InAnyGroup(sess.Groups, s.cfg.Auth.TOTPRequiredGroups)
}

// totpErr maps throttling to 429 and everything else as usual.
func (s *Server) totpErr(w http.ResponseWriter, err error) {
	if model.KindOf(err) == model.KindBusy {
		s.writeRateLimit(w, 300)
		return
	}
	s.writeModelErr(w, err)
}

func (s *Server) handleTOTPStatus(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	st, err := s.src.TOTPStatus(s.actx(r, sess), sess.User)
	if err != nil {
		s.writeModelErr(w, err)
		return
	}
	st.Required = s.totpRequired(sess)
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleTOTPStart(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	st, err := s.src.TOTPStart(s.actx(r, sess), sess.User)
	if err != nil {
		s.writeModelErr(w, err)
		return
	}
	if st.SVG, err = totp.QRSVG(st.URI); err != nil {
		s.writeModelErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleTOTPConfirm(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	var b struct {
		Code        string `json:"code"`
		TrustDevice bool   `json:"trust_device,omitempty"` // 0.6.1
	}
	if !readJSON(w, r, &b) {
		return
	}
	res, err := s.src.TOTPConfirm(s.actx(r, sess), sess.User, b.Code)
	if err != nil {
		s.totpErr(w, err)
		return
	}
	s.sessions.FinishSetup(sess.User)
	// sessions opened with the password only end now
	s.endSessions(sess.User, sess.Token, "two-factor login enabled")
	// devices trusted for an earlier secret (e.g. before a totp reset) go
	s.revokeDevices(r.Context(), model.Actor{User: sess.User, IP: clientIP(r)}, sess.User, "Zwei-Faktor-Anmeldung neu eingerichtet")
	trusted := false
	if b.TrustDevice {
		_, trusted = s.trustDevice(w, r, sess.User)
	}
	if !trusted {
		s.syncTrustCookie(w, r)
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleTOTPDisable(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	var b struct {
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if !readJSON(w, r, &b) {
		return
	}
	if s.totpRequired(sess) {
		writeErr(w, http.StatusForbidden, "totp_required", "two-factor login is mandatory for your group")
		return
	}
	userKey := "user:" + strings.ToLower(sess.User)
	if ok, wait := s.userLimit.Attempt(userKey); !ok {
		s.writeRateLimit(w, int(wait.Seconds())+1)
		return
	}
	err := s.src.TOTPDisable(s.actx(r, sess), sess.User, b.Password, b.Code)
	if err != nil && model.KindOf(err) == model.KindDenied {
		time.Sleep(400 * time.Millisecond)
	} else if err == nil {
		s.userLimit.Reset(userKey)
	}
	if err != nil {
		s.totpErr(w, err)
		return
	}
	s.endSessions(sess.User, sess.Token, "two-factor login disabled")
	s.revokeDevices(r.Context(), model.Actor{User: sess.User, IP: clientIP(r)}, sess.User, "Zwei-Faktor-Anmeldung abgeschaltet")
	s.syncTrustCookie(w, r)
	s.result(w, nil, nil)
}
