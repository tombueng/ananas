package server

// Btrfs quotas per share and home subvolume. Reading is for every session;
// switching on and changing limits is administrator-only and audited by the helper.

import (
	"net/http"

	"nasportal/internal/auth"
	"nasportal/internal/model"
	"nasportal/internal/priv"
)

func (s *Server) quotaRoutes(mux muxer) {
	be := func(w http.ResponseWriter) (priv.QuotaBackend, bool) {
		b, ok := s.src.(priv.QuotaBackend)
		if !ok {
			writeErr(w, http.StatusServiceUnavailable, string(model.KindUnavailable), "quotas are not available in this setup")
		}
		return b, ok
	}
	mux.HandleFunc("GET /api/quotas", s.authed(func(w http.ResponseWriter, r *http.Request, _ auth.Session) {
		if b, ok := be(w); ok {
			o, err := b.QuotaOverview(r.Context())
			s.result(w, o, err)
		}
	}))
	mux.HandleFunc("POST /api/quotas/enable", s.authed(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		if !s.onlyAdmin(w, sess) {
			return
		}
		var body struct {
			Mount   string `json:"mount"`
			Confirm bool   `json:"confirm"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		if b, ok := be(w); ok {
			s.result(w, nil, b.QuotaEnable(s.actx(r, sess), body.Mount, body.Confirm))
		}
	}))
	mux.HandleFunc("POST /api/quotas/disable", s.authed(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		if !s.onlyAdmin(w, sess) {
			return
		}
		var body struct {
			Mount   string `json:"mount"`
			Confirm bool   `json:"confirm"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		if b, ok := be(w); ok {
			s.result(w, nil, b.QuotaDisable(s.actx(r, sess), body.Mount, body.Confirm))
		}
	}))
	mux.HandleFunc("POST /api/quotas/limit", s.authed(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		if !s.onlyAdmin(w, sess) {
			return
		}
		var body struct {
			ID          string `json:"id"`
			Size        string `json:"size"`
			WarnPercent int    `json:"warn_percent"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		if b, ok := be(w); ok {
			s.result(w, nil, b.QuotaSetLimit(s.actx(r, sess), body.ID, body.Size, body.WarnPercent))
		}
	}))
	mux.HandleFunc("POST /api/quotas/unlimit", s.authed(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		if !s.onlyAdmin(w, sess) {
			return
		}
		var body struct {
			ID string `json:"id"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		if b, ok := be(w); ok {
			s.result(w, nil, b.QuotaRemoveLimit(s.actx(r, sess), body.ID))
		}
	}))
}
