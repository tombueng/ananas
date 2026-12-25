// Package server is the HTTP layer: JSON API, SSE, static frontend,
// sessions, CSRF protection and security headers.
package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime"
	"nasportal/internal/cloudsync"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"nasportal/internal/auth"
	"nasportal/internal/config"
	"nasportal/internal/devices"
	"nasportal/internal/hardware"
	"nasportal/internal/history"
	"nasportal/internal/jwt"
	"nasportal/internal/model"
	"nasportal/internal/oidc"
	"nasportal/internal/priv"
	"nasportal/internal/source"
	"nasportal/internal/tenant"
)

const (
	cookieName = "nasportal_sid"
	// with TLS the cookie carries the __Host- prefix: browsers then insist on Secure,
	// Path=/ and no Domain, so other origins of the host cannot set it
	hostCookieName = "__Host-nasportal_sid"
	csrfHeader     = "X-CSRF-Token"
	// set by the frontend while the user is actively working; only such requests extend the idle timeout
	activityHeader = "X-User-Activity"
	maxBody        = 64 << 10
)

type Options struct {
	Version      string
	SecureCookie bool
	TLS          bool
	Logger       *log.Logger
}

type Server struct {
	cfg        config.Config
	src        source.Source
	static     fs.FS
	opt        Options
	sessions   *auth.Sessions
	ipLimit    *auth.Limiter
	guardSem   chan struct{} // limits the reports of login lockouts to the firewall guard
	userLimit  *auth.Limiter
	tickets    *auth.Tickets
	loginGate  *auth.Gate
	hub        *hub
	history    *history.Recorder
	timeline   timelineCache
	setup      setupCache
	accounts   accountCache
	jwtKey     *jwt.Key
	oidc       *oidc.Provider // nil = single sign-on off (0.6.0)
	oidcLimit  *auth.Limiter  // failed token requests per client address
	devices    *devices.Store // trusted devices; nil = off (0.6.1)
	trustTTL   time.Duration
	consoles   int32
	log        *log.Logger
	csp        string
	frameExtra string // origins of embedded app tiles on other hosts (frame-src)
	networksC  networksCache
	pkOn       bool
	pkRP       string
	pkOrigins  []string
	pkStart    *auth.Limiter // passkey challenges per client address
	push       *pushState    // nil = web push off (push.go)
	tenantC    tenantCache
	tenantQ    quotaCache
	routes     []string
}

func New(cfg config.Config, src source.Source, static fs.FS, opt Options) *Server {
	lg := opt.Logger
	if lg == nil {
		lg = log.New(io.Discard, "", 0)
	}
	lock := time.Duration(cfg.Auth.LockoutMinutes) * time.Minute
	rec := history.New(cfg.History.Dir)
	if seeder, ok := src.(interface {
		HistorySeed(time.Time) map[string]float64
	}); ok && src.Mock() {
		rec.Dir = "" // never write simulated values
		rec.Seed(time.Now(), seeder.HistorySeed)
	} else if err := rec.Load(time.Now()); err != nil {
		lg.Printf("history: %v", err)
	}
	s := &Server{
		cfg: cfg, src: src, static: static, opt: opt, log: lg,
		sessions:  auth.NewSessions(time.Duration(cfg.Auth.SessionIdleMinutes)*time.Minute, time.Duration(cfg.Auth.SessionMaxHours)*time.Hour),
		ipLimit:   auth.NewLimiter(cfg.Auth.MaxFailures, lock),
		userLimit: auth.NewLimiter(cfg.Auth.MaxFailures*2, lock),
		tickets:   auth.NewTickets(),
		loginGate: auth.NewGate(2, 1),
		jwtKey:    &jwt.Key{Path: cfg.Auth.JWTKey},
		hub:       newHub(src, rec, lg.Printf),
		history:   rec,
		csp: "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; " +
			"font-src 'self'; connect-src 'self'; worker-src 'self'; manifest-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'",
	}
	s.guardSem = make(chan struct{}, 8)
	s.ipLimit.OnBlock = s.guardReport
	s.frameExtra = embedHosts(cfg.Apps)
	s.initOIDC()
	s.initDevices()
	s.initPasskeys()
	s.initPush()
	s.initSessions(src.Mock())
	return s
}

// Run starts background sampling; call once.
func (s *Server) Run(ctx context.Context) {
	go s.hub.run(ctx)
	if s.oidc != nil {
		go s.oidcJanitor(ctx)
	}
	if s.devices != nil {
		go s.devicesJanitor(ctx)
	}
}

// Wait blocks until the sampler stopped after ctx was cancelled and the history was written (at most timeout).
func (s *Server) Wait(timeout time.Duration) { s.hub.wait(timeout) }

// Handler returns the complete HTTP handler.
func (s *Server) Handler() http.Handler {
	root := http.NewServeMux()
	rec := &routeRecorder{mux: root}
	var mux muxer = rec
	mux.HandleFunc("GET /api/meta", s.handleMeta)
	mux.HandleFunc("GET /manifest.webmanifest", s.handleManifest)
	mux.HandleFunc("POST /api/login", s.handleLogin)
	mux.HandleFunc("POST /api/logout", s.authed(s.handleLogout))
	mux.HandleFunc("GET /api/session", s.authed(s.handleSession))
	mux.HandleFunc("GET /api/auth/verify", s.handleVerify)
	mux.HandleFunc("GET /api/auth/target", s.authed(s.handleTarget))
	mux.HandleFunc("GET /api/system", s.authed(s.handleSystem))
	mux.HandleFunc("GET /api/hardware", s.authed(s.handleHardware))
	mux.HandleFunc("POST /api/hardware", s.authed(s.handleHardwareCmd))
	mux.HandleFunc("GET /api/ups", s.authed(s.handleUPS))
	mux.HandleFunc("GET /api/storage", s.authed(s.handleStorage))
	mux.HandleFunc("GET /api/services", s.authed(s.handleServices))
	mux.HandleFunc("GET /api/containers", s.authed(s.handleContainers))
	mux.HandleFunc("POST /api/containers/{id}/{action}", s.authed(s.handleContainerAction))
	mux.HandleFunc("GET /api/containers/{id}/logs", s.authed(s.handleContainerLogs))
	mux.HandleFunc("GET /api/vms", s.authed(s.handleVMs))
	mux.HandleFunc("POST /api/vms/{name}/{action}", s.authed(s.handleVMAction))
	mux.HandleFunc("GET /api/updates", s.authed(s.handleUpdates))
	mux.HandleFunc("GET /api/packages/changelog", s.authed(s.handleChangelog))
	mux.HandleFunc("GET /api/apps", s.authed(s.handleApps))
	mux.HandleFunc("GET /api/events", s.authed(s.handleEvents))
	mux.HandleFunc("GET /api/shares", s.authed(s.handleShares))
	mux.HandleFunc("GET /api/snapshots", s.authed(s.handleSnapshots))
	mux.HandleFunc("GET /api/network", s.authed(s.handleNetwork))
	mux.HandleFunc("GET /api/logs", s.authed(s.handleLogUnits))
	mux.HandleFunc("GET /api/logs/{unit}", s.authed(s.handleLogs))
	s.v04Routes(mux)
	s.v041Routes(mux)
	s.passkeyRoutes(mux)
	s.v042Routes(mux)
	s.v051Routes(mux)
	s.vmSnapRoutes(mux)
	s.vmHAOSRoutes(mux)
	s.autoUpdateRoutes(mux)
	s.quotaRoutes(mux)
	s.powerRoutes(mux)
	s.memoryRoutes(mux)
	s.mailRoutes(mux)
	s.snapdiffRoutes(mux)
	s.sftpRoutes(mux)
	s.cloudSyncRoutes(mux)
	s.logsRoutes(mux)
	s.appProgressRoutes(mux)
	s.pushRoutes(mux)
	s.storageAssistRoutes(mux)
	s.storageManagerRoutes(mux)
	s.clientBackupRoutes(mux)
	s.cloudBackupRoutes(mux)
	s.protectionRoutes(mux)
	mux.HandleFunc("POST /api/account/sessions/end", s.authed(s.handleEndOtherSessions))
	s.adminRoutes(mux)
	s.devicesRoutes(mux)
	s.oidcRoutes(mux)
	s.signInServiceRoutes(mux)
	s.originRoutes(mux)
	s.desktopRoutes(mux)
	s.processesRoutes(mux)
	s.assistantsRoutes(mux)
	s.explorerRoutes(mux)
	s.chronikRoutes(mux)
	s.tenantAPIRoutes(mux)
	s.tenantQuotaRoutes(mux)
	s.tenantActivityRoutes(mux)
	s.tenantAppsRoutes(mux)
	s.hostingRoutes(mux)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeErr(w, http.StatusNotFound, "notfound", "unknown API endpoint")
	})
	mux.HandleFunc("/", s.handleStatic)
	s.routes = rec.patterns
	return s.headers(s.legacyAliases(root))
}

var hostOK = regexp.MustCompile(`^([A-Za-z0-9-]+(\.[A-Za-z0-9-]+)*|\[[0-9A-Fa-f:.]+\])$`)

// embedHosts: https origins of app tiles with embed = true on other hosts ({host} tiles are covered by frameSrc).
func embedHosts(apps []config.App) string {
	var out []string
	for _, a := range apps {
		if !a.Embed || strings.Contains(a.URL, "{host}") {
			continue
		}
		u, err := url.Parse(a.URL)
		if err != nil || u.Scheme != "https" || u.Host == "" || !hostOK.MatchString(u.Hostname()) {
			continue
		}
		o := "https://" + u.Host
		if !slices.Contains(out, o) {
			out = append(out, o)
		}
	}
	if len(out) == 0 {
		return ""
	}
	return " " + strings.Join(out, " ")
}

// frameSrc: desktop windows may show apps on other ports of the same host (https only).
func frameSrc(reqHost string) string {
	host := reqHost
	if h, _, err := net.SplitHostPort(reqHost); err == nil {
		host = h
		if strings.Contains(h, ":") {
			host = "[" + h + "]"
		}
	}
	if host == "" || len(host) > 255 || !hostOK.MatchString(host) {
		return "; frame-src 'self'"
	}
	return "; frame-src 'self' https://" + host + ":*"
}

func (s *Server) headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", s.csp+frameSrc(r.Host)+s.frameExtra)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), interest-cohort=()")
		if s.opt.TLS && s.cfg.Server.HSTS {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		} else if s.opt.TLS {
			// HSTS applies to the whole host name, every port: an entry from another service would lock out
			// plain-HTTP apps on other ports. Without the option the portal makes browsers forget it.
			h.Set("Strict-Transport-Security", "max-age=0")
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			h.Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

type authedHandler func(http.ResponseWriter, *http.Request, auth.Session)

// authed checks the session cookie and, for state-changing requests, the CSRF token and request origin.
func (s *Server) authed(h authedHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(s.cookieName())
		if err != nil {
			writeErr(w, http.StatusUnauthorized, "unauthenticated", "not logged in")
			return
		}
		mutating := r.Method != http.MethodGet && r.Method != http.MethodHead
		touch := mutating || r.Header.Get(activityHeader) == "1"
		sess, ok := s.sessions.Get(c.Value, touch)
		if !ok {
			writeErr(w, http.StatusUnauthorized, "unauthenticated", "session expired")
			return
		}
		if sess.AppOnly {
			refuseAppSession(w)
			return
		}
		if mutating {
			if !sameOrigin(r) {
				writeErr(w, http.StatusForbidden, "csrf", "cross-site request refused")
				return
			}
			if !auth.CheckCSRF(sess, r.Header.Get(csrfHeader)) {
				writeErr(w, http.StatusForbidden, "csrf", "missing or wrong CSRF token")
				return
			}
		}
		// the account may have been locked, deleted or demoted meanwhile
		if !s.accountValid(r.Context(), sess) {
			writeErr(w, http.StatusUnauthorized, "unauthenticated", "session ended")
			return
		}
		if !s.originSession(r, sess) {
			writeErr(w, http.StatusUnauthorized, "unauthenticated", "session ended")
			return
		}
		if sess.SetupOnly && !setupRoutes[r.URL.Path] {
			writeErr(w, http.StatusForbidden, "totp_setup_required", "set up two-factor login first")
			return
		}
		sc, ok := s.scopeOf(r.Context(), sess)
		if !ok {
			s.endSessions(sess.User, "", "no access any more")
			writeErr(w, http.StatusUnauthorized, "unauthenticated", "session ended")
			return
		}
		r = r.WithContext(tenant.WithScope(r.Context(), sc))
		if !sc.IsSystem() && !tenantAllowed(r, sc) {
			writeErr(w, http.StatusForbidden, "denied", "not available in this area")
			return
		}
		h(w, r, sess)
	}
}

// sameOrigin rejects requests a browser marks as cross-site or whose Origin names another host.
func sameOrigin(r *http.Request) bool {
	if v := r.Header.Get("Sec-Fetch-Site"); v == "cross-site" || v == "same-site" {
		return false
	}
	o := r.Header.Get("Origin")
	if o == "" || o == "null" {
		return o == "" // absent is fine (curl, old browsers); "null" is not
	}
	u, err := url.Parse(o)
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
}

// clientIP is the TCP peer, or – only for a peer on this machine (proxy) – the address in X-Real-IP / X-Forwarded-For.
func clientIP(r *http.Request) string {
	if a, _, fwd := clientAddr(r); fwd {
		return a.String()
	}
	if a := peerAddr(r); a.IsValid() {
		return a.String()
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(true)
	_ = enc.Encode(v)
}

func writeErr(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]string{"error": msg, "code": code})
}

func statusOf(k model.Kind) int {
	switch k {
	case model.KindInvalid:
		return http.StatusBadRequest
	case model.KindDenied:
		return http.StatusForbidden
	case model.KindNotFound:
		return http.StatusNotFound
	case model.KindBusy, model.KindConflict:
		return http.StatusConflict
	case model.KindUnavailable:
		return http.StatusServiceUnavailable
	}
	return http.StatusInternalServerError
}

func (s *Server) writeModelErr(w http.ResponseWriter, err error) {
	k := model.KindOf(err)
	writeErr(w, statusOf(k), string(k), err.Error())
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); ct != "application/json" {
		writeErr(w, http.StatusUnsupportedMediaType, "invalid", "Content-Type must be application/json")
		return false
	}
	raw, err := readAllLimited(http.MaxBytesReader(w, r.Body, maxBody), maxBody)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid", "malformed JSON body")
		return false
	}
	raw = legacyBody(raw) // old field names of the German API still work
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid", "malformed JSON body")
		return false
	}
	return true
}

func (s *Server) title(ctx context.Context) (string, string) {
	host := s.src.Info(ctx).Hostname
	t := s.cfg.UI.Title
	if t == "" {
		t = host
	}
	return t, host
}

func (s *Server) handleMeta(w http.ResponseWriter, r *http.Request) {
	title, host := s.title(r.Context())
	if !s.cfg.UI.ShowHostnameOnLogin {
		host = ""
		if s.cfg.UI.Title == "" {
			title = "NAS"
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"product": "nasportal", "version": s.opt.Version, "title": title, "hostname": host,
		"theme": s.cfg.UI.Theme, "language": s.cfg.UI.Language, "mock": s.src.Mock(),
		"model": s.cfg.Hardware.Model, "hardware": s.cfg.Hardware.StateFile != "",
		"trust_device_days": s.cfg.Auth.TrustDeviceDays, "remember_days": s.cfg.Auth.RememberDays,
		"capabilities":     s.capabilities(),
		"passkeys_enabled": s.pkOn, "passkeys": s.passkeyHere(r), "passkey_rp": s.pkRP,
	})
}

type loginReq struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Target   string `json:"target,omitempty"` // ?target= of /login, checked by SafeTarget
	Remember bool   `json:"remember,omitempty"`
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		writeErr(w, http.StatusForbidden, "csrf", "cross-site request refused")
		return
	}
	var req loginReq
	if !readJSON(w, r, &req) {
		return
	}
	ip := clientIP(r)
	user := strings.TrimSpace(req.Username)
	// count the attempt before the password is checked (a success resets it); allow only a few checks at once
	if !s.loginAttempt(w, ip, user) {
		return
	}
	release, ok := s.loginGate.Enter(ipKey(ip))
	if !ok {
		s.writeRateLimit(w, 2)
		return
	}
	acc, err := s.src.Authenticate(priv.WithActor(r.Context(), model.Actor{User: user, IP: ip}), user, req.Password)
	release()
	// a standard user (oidc.allow_standard_users) may only sign in to an app that names it; anything else answers like a wrong password
	appOnly := false
	if err == nil && !s.mayLogin(r.Context(), acc.User, acc.Groups) {
		st := model.AccountStatus{User: acc.User, Exists: true, UID: acc.UID, Groups: acc.Groups}
		if _, ok := s.appLoginAllowed(r.Context(), st, r.Host, req.Target); ok &&
			(!s.totpRequired(auth.Session{Groups: acc.Groups}) || acc.TOTP || acc.Passkeys) {
			appOnly = true
		} else {
			err = auth.ErrNotAdmin
		}
	}
	if err != nil {
		s.log.Printf("login failed user=%q ip=%s: %v", logUser(user), ip, err)
		time.Sleep(400 * time.Millisecond) // slow down guessing
		switch {
		case model.KindOf(err) == model.KindBusy:
			s.writeRateLimit(w, 60)
		case errors.Is(err, auth.ErrNotAdmin), model.KindOf(err) == model.KindDenied:
			// no difference between "wrong password" and "right password, but not an admin"; the reason is only logged
			writeErr(w, http.StatusUnauthorized, "bad_credentials", "invalid username or password")
		default:
			s.writeModelErr(w, err)
		}
		return
	}
	if !s.loginOrigin(w, r, acc.User, acc.Origin) {
		return
	}
	if acc.TOTP || acc.Passkeys {
		// password right, second factor missing: short-lived ticket bound to the IP; code attempts are limited separately
		s.ipLimit.Refund("ip:" + ipKey(ip)) // only this attempt; the failures of the IP stay (P1-2)
		s.userLimit.Reset("user:" + strings.ToLower(user))
		_, stepUp := r.Cookie(stepUpCookie)
		if d, ok := s.trustedLogin(r, acc.User); ok && stepUp != nil && !appOnly {
			s.finishLogin(w, r, acc.User, acc.Groups, false, req.Remember, req.Target, amrTrusted,
				map[string]any{"factor": "device", "device": d.Label})
			return
		}
		tok, exp := s.tickets.Create(acc.User, acc.Groups, ip, req.Target)
		s.log.Printf("login password ok user=%q ip=%s – waiting for the second factor", acc.User, ip)
		methods := []string{}
		if acc.TOTP {
			methods = append(methods, "totp")
		}
		resp := map[string]any{"totp_required": true, "ticket": tok, "expires": exp.Unix(),
			"expires_in": int(auth.TicketTTL.Seconds()), "trust_days": s.trustDays()}
		if acc.Passkeys {
			if s.passkeyHere(r) {
				methods = append(methods, "passkey")
			} else {
				resp["passkey_rp"] = s.pkRP
			}
		}
		resp["methods"] = methods
		writeJSON(w, http.StatusOK, resp)
		return
	}
	s.finishLogin(w, r, acc.User, acc.Groups, s.totpRequired(auth.Session{Groups: acc.Groups}), req.Remember, req.Target, []string{"pwd"}, nil)
}

func (s *Server) sessionInfo(sess auth.Session) map[string]any {
	idle := s.cfg.Auth.SessionIdleMinutes
	if sess.Remember {
		idle = s.cfg.Auth.RememberDays * 24 * 60
	}
	info := map[string]any{"user": sess.User, "csrf": sess.CSRF, "expires": sess.Expires.Unix(),
		"idle_minutes": idle, "remember": sess.Remember, "totp_setup_required": sess.SetupOnly}
	if sc := s.scopeInfo(context.Background(), sess); sc != nil {
		info["scope"] = sc
	}
	return info
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	s.sessions.Delete(sess.Token)
	http.SetCookie(w, &http.Cookie{Name: s.cookieName(), Value: "", Path: "/", MaxAge: -1, HttpOnly: true,
		Secure: s.opt.SecureCookie, SameSite: http.SameSiteLaxMode})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleSession(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	writeJSON(w, http.StatusOK, s.sessionInfo(sess))
}

func (s *Server) handleSystem(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	info := s.src.Info(r.Context())
	hist, last := s.hub.history()
	if last.T != 0 {
		info.CPU = last.CPU
		for i := range info.Interfaces {
			if rt, ok := last.Net[info.Interfaces[i].Name]; ok {
				info.Interfaces[i].RX, info.Interfaces[i].TX = rt.RX, rt.TX
			}
		}
	}
	title, _ := s.title(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"info": info, "history": hist, "title": title,
		"interval": SampleInterval.Seconds(), "omv_available": s.src.OMVAvailable(), "mock": s.src.Mock()})
}

func (s *Server) handleHardware(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	writeJSON(w, http.StatusOK, s.src.Hardware(r.Context()))
}

// handleUPS returns the UPS state ({"enabled":false} when [ups] is off).
func (s *Server) handleUPS(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	writeJSON(w, http.StatusOK, s.src.UPS(r.Context()))
}

type hwReq struct {
	Command string `json:"command"`
	Value   int    `json:"value,omitempty"`
}

func (s *Server) handleHardwareCmd(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	var req hwReq
	if !readJSON(w, r, &req) {
		return
	}
	line, err := hardware.ParseCommand(req.Command, req.Value)
	if err != nil {
		s.writeModelErr(w, err)
		return
	}
	if err := s.src.HardwareCommand(r.Context(), line); err != nil {
		s.writeModelErr(w, err)
		return
	}
	s.log.Printf("hardware %q by %s", line, sess.User)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "command": line})
}

func (s *Server) handleStorage(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	writeJSON(w, http.StatusOK, s.src.Storage(r.Context()))
}

func (s *Server) handleServices(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	list, err := s.src.Services(r.Context())
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"available": false, "error": err.Error(), "services": []any{}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"available": true, "services": list})
}

func (s *Server) handleContainers(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	writeJSON(w, http.StatusOK, s.src.Containers(r.Context()))
}

func (s *Server) handleContainerAction(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	id, action := r.PathValue("id"), r.PathValue("action")
	if err := s.src.ContainerAction(r.Context(), id, action); err != nil {
		s.writeModelErr(w, err)
		return
	}
	s.log.Printf("container %s %q by %s", action, id, sess.User)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleContainerLogs(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	tail, _ := strconv.Atoi(r.URL.Query().Get("tail"))
	lines, err := s.src.ContainerLogs(r.Context(), r.PathValue("id"), tail)
	if err != nil {
		s.writeModelErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"lines": lines})
}

func (s *Server) handleVMs(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	writeJSON(w, http.StatusOK, s.src.VMs(r.Context()))
}

func (s *Server) handleVMAction(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	name, action := r.PathValue("name"), r.PathValue("action")
	if err := s.src.VMAction(r.Context(), name, action); err != nil {
		s.writeModelErr(w, err)
		return
	}
	s.log.Printf("vm %s %q by %s", action, name, sess.User)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleUpdates(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	writeJSON(w, http.StatusOK, s.src.Updates(r.Context(), r.URL.Query().Get("refresh") == "1"))
}

func (s *Server) handleApps(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	apps := s.src.Apps(r.Context())
	if k, err := s.src.CatalogState(s.actx(r, sess)); err == nil {
		apps = append(apps, catalogApps(k, apps)...)
	}
	writeJSON(w, http.StatusOK, map[string]any{"apps": apps})
}

// catalogApps: the installed catalogue apps as tiles, except those already in the list.
func catalogApps(k model.Catalog, present []model.App) []model.App {
	var out []model.App
	for _, ka := range k.Apps {
		if !ka.Installed || ka.WebPort == 0 {
			continue
		}
		port := fmt.Sprintf(":%d", ka.WebPort)
		twice := false
		for _, a := range present {
			if a.ID == ka.ID || a.ID == "katalog-"+ka.ID || strings.Contains(a.URL, port+"/") || strings.HasSuffix(a.URL, port) {
				twice = true
				break
			}
		}
		if twice {
			continue
		}
		scheme, path := ka.WebScheme, ka.WebPath
		if scheme == "" {
			scheme = "http"
		}
		if path == "" {
			path = "/"
		}
		h := model.AppHealth{State: "up"}
		if ka.Running == 0 || ka.Running < ka.Containers {
			h = model.AppHealth{State: "down", Error: "Container läuft nicht / container not running"}
		}
		app := model.App{ID: "katalog-" + ka.ID, Name: ka.Name, Description: ka.Description,
			DescriptionEN: ka.DescriptionEN, Icon: "app", Category: ka.Category,
			URL: fmt.Sprintf("%s://{host}:%d%s", scheme, ka.WebPort, path), Health: h}
		if ka.Gateway {
			app.URL, app.Embed = fmt.Sprintf("https://{host}:%d%s", ka.WebPort, path), true
		}
		out = append(out, app)
	}
	return out
}

func (s *Server) handleShares(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	writeJSON(w, http.StatusOK, s.src.Shares(r.Context()))
}

func (s *Server) handleNetwork(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	writeJSON(w, http.StatusOK, s.src.Network(r.Context()))
}

func (s *Server) handleLogUnits(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	units := s.src.LogUnits()
	if units == nil {
		units = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"units": units})
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	unit := r.PathValue("unit")
	lines, _ := strconv.Atoi(r.URL.Query().Get("lines"))
	out, err := s.src.Logs(r.Context(), unit, lines)
	if err != nil {
		s.writeModelErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"unit": unit, "lines": out})
}

// handleEvents streams live samples and hardware state changes as Server-Sent Events;
// with ?range=24h|7d it answers the event timeline as JSON instead.
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	if r.URL.Query().Has("range") {
		s.handleTimeline(w, r, sess)
		return
	}
	rc := http.NewResponseController(w)
	ch, ok := s.hub.subscribe()
	if !ok {
		writeErr(w, http.StatusServiceUnavailable, "busy", "too many live connections")
		return
	}
	defer s.hub.unsubscribe(ch)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w, "retry: 3000\n\n")
	if hw, err := json.Marshal(s.src.Hardware(r.Context())); err == nil {
		fmt.Fprintf(w, "event: hardware\ndata: %s\n\n", hw)
	}
	rc.Flush()
	check := time.NewTicker(15 * time.Second)
	defer check.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case e := <-ch:
			if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", e.name, e.data); err != nil {
				return
			}
			rc.Flush()
		case <-check.C:
			if _, ok := s.sessions.Get(sess.Token, false); !ok {
				fmt.Fprintf(w, "event: logout\ndata: {}\n\n")
				rc.Flush()
				return
			}
			fmt.Fprintf(w, ": keepalive\n\n")
			rc.Flush()
		}
	}
}

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if name == "" {
		name = "index.html"
	}
	st, err := fs.Stat(s.static, name)
	if err != nil || st.IsDir() {
		if strings.HasPrefix(name, "assets/") || path.Ext(name) != "" {
			http.NotFound(w, r)
			return
		}
		name = "index.html" // client-side route
	}
	if strings.HasPrefix(name, "assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else if strings.HasPrefix(name, "icons/") {
		w.Header().Set("Cache-Control", "public, max-age=86400")
	} else {
		// index.html, sw.js, offline.html: always revalidate so a new service worker is found at start
		w.Header().Set("Cache-Control", "no-cache")
	}
	ctype := mime.TypeByExtension(path.Ext(name))
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Add("Vary", "Accept-Encoding")
	serve := name
	if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		if _, err := fs.Stat(s.static, name+".gz"); err == nil {
			serve = name + ".gz"
			w.Header().Set("Content-Encoding", "gzip")
		}
	}
	f, err := s.static.Open(serve)
	if err != nil {
		if name == "index.html" {
			http.Error(w, "frontend not built – run `make` (see README)", http.StatusServiceUnavailable)
			return
		}
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	rs, ok := f.(io.ReadSeeker)
	if !ok {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	http.ServeContent(w, r, "", time.Time{}, rs)
}

// RedirectHandler sends plain HTTP requests to the HTTPS port.
func RedirectHandler(httpsPort string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if strings.Contains(host, ":") { // bare IPv6
			host = "[" + host + "]"
		}
		target := "https://" + host
		if httpsPort != "443" {
			target += ":" + httpsPort
		}
		target += r.URL.RequestURI()
		http.Redirect(w, r, target, http.StatusMovedPermanently)
	})
}

// cookieName is the session cookie's name.
func (s *Server) cookieName() string {
	if s.opt.SecureCookie {
		return s.suffixed(hostCookieName)
	}
	return s.suffixed(cookieName)
}

// suffixed adds server.cookie_suffix to a cookie name.
func (s *Server) suffixed(name string) string {
	if s.cfg.Server.CookieSuffix == "" {
		return name
	}
	return name + "_" + s.cfg.Server.CookieSuffix
}

// capabilities tells the interface which optional parts this device has (no Docker, libvirt, nginx ...).
func (s *Server) capabilities() map[string]bool {
	if s.src.Mock() {
	}
	has := func(path string) bool { _, err := os.Stat(path); return err == nil }
	look := func(bin string) bool { _, err := exec.LookPath(bin); return err == nil }
	docker := s.cfg.Docker.Socket == "" || has(s.cfg.Docker.Socket)
	return map[string]bool{
		"docker":  docker,
		"vms":     look("virsh"),
		"gateway": look("nginx") || has("/usr/sbin/nginx"),
		"tenants": s.cfg.Tenants.Enabled,
		"hosting": s.cfg.Hosting.Enabled && docker,
		"memory":  s.cfg.Memory.Enabled,
		"sftp":    s.cfg.SFTP.Enabled,
		// cloud sync: switched on and enough RAM; the page itself says when rclone is missing
		"cloudsync": s.cfg.CloudSync.Enabled && cloudsync.ReadRAMMB("/proc/meminfo") >= cloudsync.MinRAMMB,
	}
}
