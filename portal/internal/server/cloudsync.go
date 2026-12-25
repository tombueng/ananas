package server

// Cloud sync (internal/cloudsync): folders of shares are copied or mirrored to cloud storage with rclone.
// Administrators only, not on the tenant allow-list. While [cloudsync] enabled = false the helper refuses
// and reading answers {"enabled": false}. No answer contains a secret.

import (
	"net/http"

	"nasportal/internal/auth"
	"nasportal/internal/model"
	"nasportal/internal/priv"
)

func (s *Server) cloudSyncRoutes(mux muxer) {
	be := func(w http.ResponseWriter) (priv.CloudSyncBackend, bool) {
		b, ok := s.src.(priv.CloudSyncBackend)
		if !ok {
			writeErr(w, http.StatusServiceUnavailable, string(model.KindUnavailable), "cloud sync is not available in this setup")
		}
		return b, ok
	}
	admin := func(h func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.CloudSyncBackend)) func(http.ResponseWriter, *http.Request, auth.Session) {
		return func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
			if !s.onlyAdmin(w, sess) {
				return
			}
			if b, ok := be(w); ok {
				h(w, r, sess, b)
			}
		}
	}
	mux.HandleFunc("GET /api/cloudsync", s.authed(admin(func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.CloudSyncBackend) {
		st, err := b.CloudSyncStatus(s.actx(r, sess))
		s.result(w, st, err)
	})))
	mux.HandleFunc("GET /api/cloudsync/dryrun", s.authed(admin(func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.CloudSyncBackend) {
		d, err := b.CloudSyncDryResult(s.actx(r, sess), r.URL.Query().Get("name"))
		s.result(w, d, err)
	})))
	mux.HandleFunc("GET /api/cloudsync/log", s.authed(admin(func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.CloudSyncBackend) {
		l, err := b.CloudSyncLog(s.actx(r, sess), r.URL.Query().Get("name"), r.URL.Query().Get("run"))
		s.result(w, l, err)
	})))
	mux.HandleFunc("POST /api/cloudsync/plan", s.authed(admin(func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.CloudSyncBackend) {
		var body priv.CloudSyncArgs
		if !readJSON(w, r, &body) {
			return
		}
		p, err := b.CloudSyncPlan(s.actx(r, sess), body.Request)
		s.result(w, p, err)
	})))
	mux.HandleFunc("POST /api/cloudsync/apply", s.authed(admin(func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.CloudSyncBackend) {
		var body priv.CloudSyncArgs
		if !readJSON(w, r, &body) {
			return
		}
		ref, err := b.CloudSyncApply(s.actx(r, sess), body.Request, body.Confirm)
		s.result(w, ref, err)
	})))
	mux.HandleFunc("POST /api/cloudsync/test", s.authed(admin(func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.CloudSyncBackend) {
		var body struct {
			Name string `json:"name"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		t, err := b.CloudSyncTest(s.actx(r, sess), body.Name)
		s.result(w, t, err)
	})))
}
