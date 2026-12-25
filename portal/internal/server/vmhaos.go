package server

// Home Assistant OS assistant: both routes are administrator-only.

import (
	"net/http"

	"nasportal/internal/auth"
	"nasportal/internal/model"
	"nasportal/internal/priv"
)

func (s *Server) vmHAOSRoutes(mux muxer) {
	be := func(w http.ResponseWriter) (priv.VMHAOSBackend, bool) {
		b, ok := s.src.(priv.VMHAOSBackend)
		if !ok {
			writeErr(w, http.StatusServiceUnavailable, string(model.KindUnavailable), "the Home Assistant OS assistant is not available in this setup")
		}
		return b, ok
	}
	mux.HandleFunc("GET /api/vm-haos", s.authed(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		if !s.onlyAdmin(w, sess) {
			return
		}
		if b, ok := be(w); ok {
			info, err := b.VMHAOSInfo(r.Context())
			s.result(w, info, err)
		}
	}))
	mux.HandleFunc("POST /api/vm-haos", s.authed(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		if !s.onlyAdmin(w, sess) {
			return
		}
		var body model.HAOSParams
		if !readJSON(w, r, &body) {
			return
		}
		if b, ok := be(w); ok {
			ref, err := b.VMHAOSCreate(s.actx(r, sess), body)
			s.result(w, ref, err)
		}
	}))
}
