package server

// Firewall with automatic ban (package guard): state, settings, apply with fall-back timer, confirm,
// revert, off, ban and unban under /api/guard. Login lockouts are reported by Server.guardReport.

import (
	"context"
	"net/http"
	"strings"
	"time"

	"nasportal/internal/auth"
	"nasportal/internal/guard"
	"nasportal/internal/model"
	"nasportal/internal/priv"
)

func (s *Server) guardBackend(w http.ResponseWriter) (priv.GuardBackend, bool) {
	be, ok := s.src.(priv.GuardBackend)
	if !ok {
		writeErr(w, http.StatusServiceUnavailable, string(model.KindUnavailable), "the firewall guard is not available in this setup")
	}
	return be, ok
}

// guardReport tells the guard that a client address was locked out of login; fire and forget
// (a slow helper must not slow the login).
func (s *Server) guardReport(key string) {
	addr, ok := strings.CutPrefix(key, "ip:")
	if !ok {
		return
	}
	be, ok := s.src.(priv.GuardBackend)
	if !ok {
		return
	}
	select {
	case s.guardSem <- struct{}{}:
	default:
		return
	}
	go func() {
		defer func() { <-s.guardSem }()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := be.GuardReport(ctx, "login", addr, "login lockout"); err != nil {
			s.log.Printf("guard: report of %s: %v", addr, err)
		}
	}()
}

func (s *Server) guardRoutes(mux muxer) {
	a := s.authed
	mux.HandleFunc("GET /api/guard", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		if be, ok := s.guardBackend(w); ok {
			st, err := be.GuardStatus(s.actx(r, sess))
			s.result(w, st, err)
		}
	}))
	mux.HandleFunc("POST /api/guard/settings", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		be, ok := s.guardBackend(w)
		if !ok {
			return
		}
		var b struct {
			Settings guard.Settings `json:"settings"`
		}
		if !readJSON(w, r, &b) {
			return
		}
		st, err := be.GuardSettings(s.actx(r, sess), b.Settings)
		s.result(w, st, err)
	}))
	for _, act := range []string{"apply", "confirm", "revert", "off"} {
		mux.HandleFunc("POST /api/guard/"+act, a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
			if be, ok := s.guardBackend(w); ok {
				st, err := be.GuardAction(s.actx(r, sess), act)
				s.result(w, st, err)
			}
		}))
	}
	mux.HandleFunc("POST /api/guard/ban", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		be, ok := s.guardBackend(w)
		if !ok {
			return
		}
		var b struct {
			Addr    string `json:"addr"`
			Minutes int    `json:"minutes"`
			Reason  string `json:"reason"`
			Confirm bool   `json:"confirm"`
		}
		if !readJSON(w, r, &b) {
			return
		}
		if !b.Confirm {
			writeErr(w, http.StatusBadRequest, "confirm_required", "banning needs confirm=true")
			return
		}
		st, err := be.GuardBan(s.actx(r, sess), b.Addr, b.Minutes, b.Reason)
		s.result(w, st, err)
	}))
	mux.HandleFunc("POST /api/guard/unban", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		be, ok := s.guardBackend(w)
		if !ok {
			return
		}
		var b struct {
			Addr    string `json:"addr"`
			Confirm bool   `json:"confirm"`
		}
		if !readJSON(w, r, &b) {
			return
		}
		if !b.Confirm {
			writeErr(w, http.StatusBadRequest, "confirm_required", "lifting a ban needs confirm=true")
			return
		}
		st, err := be.GuardUnban(s.actx(r, sess), b.Addr)
		s.result(w, st, err)
	}))
}
