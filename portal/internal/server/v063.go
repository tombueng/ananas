package server

// Sessions survive a restart of the portal, and "remember me" gives a browser a long session
// (auth.remember_days without use, at most auth.remember_max_days).

import (
	"net/http"
	"time"
)

// SessionsFile holds the sessions in server.state_dir (0600, only hashes of the session tokens).
const SessionsFile = "sessions.json"

func (s *Server) initSessions(mock bool) {
	a := s.cfg.Auth
	if a.RememberDays > 0 {
		s.sessions.SetRemember(time.Duration(a.RememberDays)*24*time.Hour, time.Duration(a.RememberMaxDays)*24*time.Hour)
	}
	if mock || s.cfg.Server.StateDir == "" {
		return // demo: sessions stay in memory
	}
	path := stateFile(s.cfg.Server.StateDir, SessionsFile, "sitzungen.json")
	if err := s.sessions.Persist(path, func(err error) { s.log.Printf("sessions: saving failed: %v", err) }); err != nil {
		s.log.Printf("sessions: %v", err)
		return
	}
	s.log.Printf("sessions: %d restored from %s", s.sessions.Count(), path)
}

// sessionCookie sets the session cookie; a remembered session gets a persistent one, others a browser-session cookie.
func (s *Server) sessionCookie(w http.ResponseWriter, token string, remember bool) {
	c := &http.Cookie{Name: s.cookieName(), Value: token, Path: "/", HttpOnly: true,
		Secure: s.opt.SecureCookie, SameSite: http.SameSiteLaxMode}
	if remember {
		c.MaxAge = int(s.sessions.RememberMax().Seconds())
	}
	http.SetCookie(w, c)
}
