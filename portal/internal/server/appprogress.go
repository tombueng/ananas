package server

// GET /api/app-progress: progress counters of running apps (Immich: media,
// metadata, faces, smart search). Reading only, for every session. The helper
// asks fixed queries; nothing of the request reaches it.

import (
	"net/http"

	"nasportal/internal/auth"
	"nasportal/internal/model"
	"nasportal/internal/priv"
)

func (s *Server) appProgressRoutes(mux muxer) {
	mux.HandleFunc("GET /api/app-progress", s.authed(func(w http.ResponseWriter, r *http.Request, _ auth.Session) {
		b, ok := s.src.(priv.AppProgressBackend)
		if !ok {
			writeErr(w, http.StatusServiceUnavailable, string(model.KindUnavailable), "app progress is not available in this setup")
			return
		}
		v, err := b.AppProgress(r.Context())
		s.result(w, v, err)
	}))
}
