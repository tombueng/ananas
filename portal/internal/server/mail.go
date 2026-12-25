package server

// Mail readiness check, GET /api/mail/check?domain=…[&selector=…]: read only,
// administrators only, not on the tenant allow-list.

import (
	"net/http"

	"nasportal/internal/auth"
	"nasportal/internal/model"
	"nasportal/internal/priv"
)

func (s *Server) mailRoutes(mux muxer) {
	mux.HandleFunc("GET /api/mail/check", s.authed(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		if !s.onlyAdmin(w, sess) {
			return
		}
		b, ok := s.src.(priv.MailBackend)
		if !ok {
			writeErr(w, http.StatusServiceUnavailable, string(model.KindUnavailable), "the mail check is not available in this setup")
			return
		}
		rep, err := b.MailCheck(s.actx(r, sess), r.URL.Query().Get("domain"), r.URL.Query().Get("selector"))
		s.result(w, rep, err)
	}))
}
