package server

// Memory page routes (internal/memory): administrators only, not on the tenant
// allow-list; plan/apply/undo are refused while [memory] enabled = false.

import (
	"net/http"

	"nasportal/internal/auth"
	"nasportal/internal/memory"
	"nasportal/internal/model"
	"nasportal/internal/priv"
)

func (s *Server) memoryRoutes(mux muxer) {
	be := func(w http.ResponseWriter) (priv.MemoryBackend, bool) {
		b, ok := s.src.(priv.MemoryBackend)
		if !ok {
			writeErr(w, http.StatusServiceUnavailable, string(model.KindUnavailable), "the memory page is not available in this setup")
		}
		return b, ok
	}
	admin := func(h func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.MemoryBackend)) func(http.ResponseWriter, *http.Request, auth.Session) {
		return func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
			if !s.onlyAdmin(w, sess) {
				return
			}
			if b, ok := be(w); ok {
				h(w, r, sess, b)
			}
		}
	}
	mux.HandleFunc("GET /api/memory", s.authed(admin(func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.MemoryBackend) {
		st, err := b.MemoryStatus(s.actx(r, sess))
		s.result(w, st, err)
	})))
	mux.HandleFunc("POST /api/memory/plan", s.authed(admin(func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.MemoryBackend) {
		var req memory.Request
		if !readJSON(w, r, &req) {
			return
		}
		p, err := b.MemoryPlan(s.actx(r, sess), req)
		s.result(w, p, err)
	})))
	mux.HandleFunc("POST /api/memory/apply", s.authed(admin(func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.MemoryBackend) {
		var body priv.MemoryArgs
		if !readJSON(w, r, &body) {
			return
		}
		ref, err := b.MemoryApply(s.actx(r, sess), body.Request, body.Confirm)
		s.result(w, ref, err)
	})))
	mux.HandleFunc("POST /api/memory/revert", s.authed(admin(func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.MemoryBackend) {
		var body struct {
			Confirm string `json:"confirm"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		ref, err := b.MemoryRevert(s.actx(r, sess), body.Confirm)
		s.result(w, ref, err)
	})))
}
