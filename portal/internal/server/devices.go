package server

// "Trust this device": after a TOTP check a browser can be trusted for auth.trust_device_days.
// The trust ends early when the password hash or TOTP secret changes, the account is locked, expired,
// deleted or leaves admin_groups, or the device is removed. The cookie holds up to four tokens (one per user).

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"nasportal/internal/auth"
	"nasportal/internal/devices"
	"nasportal/internal/model"
	"nasportal/internal/priv"
)

const (
	deviceCookie     = "nasportal_device"
	hostDeviceCookie = "__Host-nasportal_device"
	// legacy cookie names: still read, expired when the new cookie is set
	oldDeviceCookie     = "nasportal_geraet"
	oldHostDeviceCookie = "__Host-nasportal_geraet"
	// DevicesFile is the list of trusted devices in server.state_dir.
	DevicesFile     = "trusted-devices.json"
	oldDevicesFile  = "vertraute-geraete.json"
	maxCookieTokens = 4
	// reasons of removals (audit log)
	reasonUser  = "vom Benutzer entfernt"
	reasonAdmin = "in der Benutzerverwaltung entfernt"
)

var amrTrusted = []string{"pwd", "trusted_device"}

func (s *Server) initDevices() {
	days := s.cfg.Auth.TrustDeviceDays
	if days <= 0 {
		return
	}
	path := filepath.Join(s.cfg.Server.StateDir, DevicesFile)
	if _, err := os.Stat(path); err != nil {
		// take over the list of the legacy file name (the old file stays)
		if b, err := os.ReadFile(filepath.Join(s.cfg.Server.StateDir, oldDevicesFile)); err == nil {
			_ = os.WriteFile(path, b, 0o600)
		}
	}
	st, err := devices.Open(path)
	if err != nil {
		s.log.Printf("trusted devices: %v", err)
	}
	s.devices = st
	s.trustTTL = time.Duration(days) * 24 * time.Hour
}

func (s *Server) devicesRoutes(mux muxer) {
	a := s.authed
	mux.HandleFunc("GET /api/account/devices", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		s.writeDevices(w, r, sess.User)
	}))
	mux.HandleFunc("POST /api/account/devices/{id}/remove", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		s.removeDevice(w, r, sess, sess.User, r.PathValue("id"), reasonUser)
	}))
	mux.HandleFunc("POST /api/account/devices/remove-all", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		s.removeAllDevices(w, r, sess, sess.User, reasonUser)
	}))
	mux.HandleFunc("GET /api/accounts/users/{name}/devices", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		if name := r.PathValue("name"); auth.ValidUsername(name) {
			s.writeDevices(w, r, name)
			return
		}
		writeErr(w, http.StatusBadRequest, "invalid", "invalid user name")
	}))
	mux.HandleFunc("POST /api/accounts/users/{name}/devices/{id}/remove", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		s.removeDevice(w, r, sess, r.PathValue("name"), r.PathValue("id"), reasonAdmin)
	}))
	mux.HandleFunc("POST /api/accounts/users/{name}/devices/remove-all", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		s.removeAllDevices(w, r, sess, r.PathValue("name"), reasonAdmin)
	}))
}

func (s *Server) oldDeviceCookieName() string {
	if s.opt.SecureCookie {
		return s.suffixed(oldHostDeviceCookie)
	}
	return s.suffixed(oldDeviceCookie)
}

func (s *Server) deviceCookieName() string {
	if s.opt.SecureCookie {
		return s.suffixed(hostDeviceCookie)
	}
	return s.suffixed(deviceCookie)
}

// trustTokens are the well-formed tokens of the request's cookie.
func (s *Server) trustTokens(r *http.Request) []string {
	c, err := r.Cookie(s.deviceCookieName())
	if err != nil {
		if c, err = r.Cookie(s.oldDeviceCookieName()); err != nil {
			return nil
		}
	}
	var out []string
	for _, t := range strings.Split(c.Value, ".") {
		if devices.ValidToken(t) && !containsStr(out, t) {
			out = append(out, t)
		}
		if len(out) == maxCookieTokens {
			break
		}
	}
	return out
}

func (s *Server) writeTrustCookie(w http.ResponseWriter, tokens []string) {
	c := &http.Cookie{Name: s.deviceCookieName(), Path: "/", HttpOnly: true, Secure: s.opt.SecureCookie,
		SameSite: http.SameSiteLaxMode}
	if len(tokens) == 0 {
		c.MaxAge = -1
	} else {
		c.Value = strings.Join(tokens, ".")
		c.MaxAge = int(s.trustTTL.Seconds())
	}
	http.SetCookie(w, c)
	// the legacy cookie is dropped once the new one is written
	http.SetCookie(w, &http.Cookie{Name: s.oldDeviceCookieName(), Path: "/", MaxAge: -1, HttpOnly: true,
		Secure: s.opt.SecureCookie, SameSite: http.SameSiteLaxMode})
}

// syncTrustCookie drops tokens of removed devices from the cookie.
func (s *Server) syncTrustCookie(w http.ResponseWriter, r *http.Request) {
	toks := s.trustTokens(r)
	if s.devices == nil || len(toks) == 0 {
		return
	}
	owners := s.devices.Owners(toks)
	var keep []string
	for _, t := range toks {
		if owners[t] != "" {
			keep = append(keep, t)
		}
	}
	if len(keep) != len(toks) {
		s.writeTrustCookie(w, keep)
	}
}

// trustDevice trusts the requesting browser for user after a successful second factor; an older
// trust of the same browser and user is replaced.
func (s *Server) trustDevice(w http.ResponseWriter, r *http.Request, user string) (devices.Device, bool) {
	if s.devices == nil {
		return devices.Device{}, false
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	st, err := s.src.AccountStatus(ctx, user)
	if err != nil || !st.Exists || st.PwFP == "" || st.TOTPFP == "" {
		s.log.Printf("trusted devices: %q not trusted (account status: %v, totp %v)", user, err, st.TOTPFP != "")
		return devices.Device{}, false
	}
	ip := clientIP(r)
	actor := model.Actor{User: user, IP: ip}
	toks := s.trustTokens(r)
	owners := s.devices.Owners(toks)
	var keep []string
	for _, t := range toks {
		switch owners[t] {
		case "": // removed or expired
		case user:
			h := devices.HashToken(t)
			old, _ := s.devices.RemoveIf(user, func(d devices.Device) bool { return d.Hash == h })
			s.auditDevices(r.Context(), actor, "removed", old, "durch neues Vertrauen ersetzt")
		default:
			keep = append(keep, t)
		}
	}
	tok, d, evicted, err := s.devices.Add(user, devices.Label(r.UserAgent()), ip, st.PwFP, st.TOTPFP, s.trustTTL)
	if tok == "" {
		s.log.Printf("trusted devices: %v", err)
		return devices.Device{}, false
	}
	if err != nil {
		s.log.Printf("trusted devices: not saved: %v", err)
	}
	keep = append(keep, tok)
	if len(keep) > maxCookieTokens {
		keep = keep[len(keep)-maxCookieTokens:]
	}
	s.writeTrustCookie(w, keep)
	s.log.Printf("trusted device %s (%s) for %q ip=%s", d.ID, d.Label, user, ip)
	s.auditDevices(r.Context(), actor, "trusted", []devices.Device{d}, "")
	s.auditDevices(r.Context(), model.Actor{User: "system"}, "removed", evicted, "zu viele vertraute Geräte")
	return d, true
}

// trustedLogin: a valid trust token of this user whose fingerprints still match the account skips the second factor.
func (s *Server) trustedLogin(r *http.Request, user string) (devices.Device, bool) {
	if s.devices == nil {
		return devices.Device{}, false
	}
	toks := s.trustTokens(r)
	if len(toks) == 0 {
		return devices.Device{}, false
	}
	d, ok := s.devices.Find(toks, user)
	if !ok {
		return devices.Device{}, false
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	st, err := s.src.AccountStatus(ctx, user)
	if err != nil {
		s.log.Printf("trusted devices: account check %q: %v – asking for the code", user, err)
		return devices.Device{}, false
	}
	if s.checkDevices(user, st) > 0 {
		if _, still := s.devices.Find(toks, user); !still {
			return devices.Device{}, false
		}
	}
	ip := clientIP(r)
	if err := s.devices.Touch(d.ID, ip); err != nil {
		s.log.Printf("trusted devices: not saved: %v", err)
	}
	s.log.Printf("login with trusted device %s (%s) user=%q ip=%s – no second factor asked", d.ID, d.Label, user, ip)
	s.auditDevices(r.Context(), model.Actor{User: user, IP: ip}, "used", []devices.Device{d}, "")
	return d, true
}

// deviceProblem says why a device is no longer valid ("" = still fine).
func (s *Server) deviceProblem(st model.AccountStatus, d devices.Device) string {
	switch {
	case !st.Exists:
		return "Konto gelöscht"
	case st.Locked:
		return "Konto gesperrt"
	case st.Expired:
		return "Konto abgelaufen"
	case !auth.InAnyGroup(st.Groups, s.cfg.Auth.AdminGroups):
		return "nicht mehr in admin_groups"
	case st.PwFP != d.PwFP:
		return "Passwort geändert"
	case st.TOTPFP == "":
		return "Zwei-Faktor-Anmeldung entfernt"
	case st.TOTPFP != d.TOTPFP:
		return "Zwei-Faktor-Anmeldung neu eingerichtet"
	}
	return ""
}

// checkDevices removes devices of user that no longer fit the account (audited as "system"); returns how many.
func (s *Server) checkDevices(user string, st model.AccountStatus) int {
	if s.devices == nil {
		return 0
	}
	why := map[string]string{}
	gone, err := s.devices.RemoveIf(user, func(d devices.Device) bool {
		if w := s.deviceProblem(st, d); w != "" {
			why[d.ID] = w
			return true
		}
		return false
	})
	if err != nil {
		s.log.Printf("trusted devices: not saved: %v", err)
	}
	for _, d := range gone {
		s.log.Printf("trusted device %s of %q removed: %s", d.ID, user, why[d.ID])
		s.auditDevices(context.Background(), model.Actor{User: "system"}, "removed", []devices.Device{d}, why[d.ID])
	}
	return len(gone)
}

// revokeDevices removes all devices of user after a portal action (password set, TOTP off, locked …).
func (s *Server) revokeDevices(ctx context.Context, actor model.Actor, user, why string) {
	if s.devices == nil {
		return
	}
	gone, err := s.devices.RemoveUser(user)
	if err != nil {
		s.log.Printf("trusted devices: not saved: %v", err)
	}
	if len(gone) > 0 {
		s.log.Printf("removed %d trusted device(s) of %q: %s", len(gone), user, why)
	}
	s.auditDevices(ctx, actor, "removed", gone, why)
}

// geraeteJanitor removes expired devices and re-checks all owners hourly (catches console changes).
func (s *Server) devicesJanitor(ctx context.Context) {
	t := time.NewTimer(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.sweepDevices(ctx)
			t.Reset(time.Hour)
		}
	}
}

func (s *Server) sweepDevices(ctx context.Context) {
	expired, err := s.devices.Purge()
	if err != nil {
		s.log.Printf("trusted devices: not saved: %v", err)
	}
	s.auditDevices(ctx, model.Actor{User: "system"}, "removed", expired, "abgelaufen")
	for _, u := range s.devices.Users() {
		cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		st, err := s.src.AccountStatus(cctx, u)
		cancel()
		if err == nil {
			s.checkDevices(u, st)
		}
	}
}

func (s *Server) auditDevices(parent context.Context, actor model.Actor, action string, list []devices.Device, why string) {
	if len(list) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 5*time.Second)
	defer cancel()
	ctx = priv.WithActor(ctx, actor)
	for _, d := range list {
		ev := model.DeviceEvent{Action: action, User: d.User, ID: d.ID, Label: d.Label, Reason: why}
		if err := s.src.DeviceAudit(ctx, ev); err != nil {
			s.log.Printf("audit trusted device: %v", err)
		}
	}
}

type deviceJSON struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Created  int64  `json:"created"`
	LastUsed int64  `json:"last_used"`
	Expires  int64  `json:"expires"`
	LastIP   string `json:"last_ip"`
	Current  bool   `json:"current"` // this browser
}

func (s *Server) writeDevices(w http.ResponseWriter, r *http.Request, user string) {
	out := map[string]any{"enabled": s.devices != nil, "days": s.cfg.Auth.TrustDeviceDays, "devices": []deviceJSON{}}
	if s.devices != nil {
		mine := map[string]bool{}
		for _, t := range s.trustTokens(r) {
			mine[devices.HashToken(t)] = true
		}
		list := []deviceJSON{}
		for _, d := range s.devices.List(user) {
			list = append(list, deviceJSON{ID: d.ID, Label: d.Label, Created: d.Created.Unix(), LastUsed: d.LastUsed.Unix(),
				Expires: d.Expires.Unix(), LastIP: d.LastIP, Current: mine[d.Hash]})
		}
		out["devices"] = list
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) removeDevice(w http.ResponseWriter, r *http.Request, sess auth.Session, user, id, why string) {
	if s.devices == nil {
		writeErr(w, http.StatusNotFound, "notfound", "trusted devices are switched off")
		return
	}
	d, ok, err := s.devices.Remove(user, id)
	if !ok {
		writeErr(w, http.StatusNotFound, "notfound", "no such trusted device")
		return
	}
	if err != nil {
		s.log.Printf("trusted devices: not saved: %v", err)
	}
	s.log.Printf("trusted device %s of %q removed by %q", d.ID, user, sess.User)
	s.auditDevices(r.Context(), model.Actor{User: sess.User, IP: clientIP(r)}, "removed", []devices.Device{d}, why)
	s.syncTrustCookie(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "removed": 1})
}

func (s *Server) removeAllDevices(w http.ResponseWriter, r *http.Request, sess auth.Session, user, why string) {
	if s.devices == nil || !auth.ValidUsername(user) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "removed": 0})
		return
	}
	gone, err := s.devices.RemoveUser(user)
	if err != nil {
		s.log.Printf("trusted devices: not saved: %v", err)
	}
	s.auditDevices(r.Context(), model.Actor{User: sess.User, IP: clientIP(r)}, "removed", gone, why)
	s.syncTrustCookie(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "removed": len(gone)})
}
