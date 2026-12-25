package server

// Cloud backup: a second Kopia target in the cloud. Administrators only. Credentials never appear in an
// answer or the audit log; a generated repository password only in the answer that creates the repository.

import (
	"net/http"

	"nasportal/internal/auth"
	"nasportal/internal/model"
	"nasportal/internal/priv"
)

func (s *Server) cloudBackupRoutes(mux muxer) {
	admin := func(h func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.CloudBackupBackend)) http.HandlerFunc {
		return s.authed(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
			if !s.onlyAdmin(w, sess) {
				return
			}
			b, ok := s.src.(priv.CloudBackupBackend)
			if !ok {
				writeErr(w, http.StatusServiceUnavailable, string(model.KindUnavailable), "the cloud backup is not available in this setup")
				return
			}
			h(w, r, sess, b)
		})
	}
	type body struct {
		Settings    model.CloudBackupSettings    `json:"settings"`
		Credentials model.CloudBackupCredentials `json:"credentials"`
		Mode        string                       `json:"mode"`
		Forget      bool                         `json:"forget"`
		Paths       []string                     `json:"paths"`
	}
	mux.HandleFunc("GET /api/cloud-backup", admin(func(w http.ResponseWriter, r *http.Request, _ auth.Session, b priv.CloudBackupBackend) {
		o, err := b.CloudBackupOverview(r.Context())
		s.result(w, o, err)
	}))
	mux.HandleFunc("POST /api/cloud-backup/test", admin(func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.CloudBackupBackend) {
		var in body
		if !readJSON(w, r, &in) {
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		o, err := b.CloudBackupTest(s.actx(r, sess), in.Settings, in.Credentials)
		s.result(w, o, err)
	}))
	mux.HandleFunc("POST /api/cloud-backup/sizes", admin(func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.CloudBackupBackend) {
		var in body
		if !readJSON(w, r, &in) {
			return
		}
		o, err := b.CloudBackupSizes(s.actx(r, sess), in.Paths)
		s.result(w, o, err)
	}))
	mux.HandleFunc("POST /api/cloud-backup/setup", admin(func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.CloudBackupBackend) {
		var in body
		if !readJSON(w, r, &in) {
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		o, err := b.CloudBackupSetup(s.actx(r, sess), in.Settings, in.Credentials, in.Mode)
		s.result(w, o, err)
	}))
	mux.HandleFunc("POST /api/cloud-backup/run", admin(func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.CloudBackupBackend) {
		s.result(w, nil, b.CloudBackupRun(s.actx(r, sess)))
	}))
	mux.HandleFunc("POST /api/cloud-backup/disable", admin(func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.CloudBackupBackend) {
		var in body
		if !readJSON(w, r, &in) {
			return
		}
		s.result(w, nil, b.CloudBackupDisable(s.actx(r, sess), in.Forget))
	}))
}
