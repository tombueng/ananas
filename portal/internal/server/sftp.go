package server

// SFTP access of the device (internal/sftp): a second sshd offering single shares or folders to
// people outside the home network. Administrators only, not on the tenant allow-list; the helper
// refuses changes while [sftp] enabled = false.

import (
	"net/http"

	"nasportal/internal/auth"
	"nasportal/internal/model"
	"nasportal/internal/priv"
	"nasportal/internal/sftp"
)

func (s *Server) sftpRoutes(mux muxer) {
	be := func(w http.ResponseWriter) (priv.SFTPBackend, bool) {
		b, ok := s.src.(priv.SFTPBackend)
		if !ok {
			writeErr(w, http.StatusServiceUnavailable, string(model.KindUnavailable), "the SFTP access is not available in this setup")
		}
		return b, ok
	}
	admin := func(h func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.SFTPBackend)) func(http.ResponseWriter, *http.Request, auth.Session) {
		return func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
			if !s.onlyAdmin(w, sess) {
				return
			}
			if b, ok := be(w); ok {
				h(w, r, sess, b)
			}
		}
	}
	mux.HandleFunc("GET /api/sftp", s.authed(admin(func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.SFTPBackend) {
		st, err := b.SFTPStatus(s.actx(r, sess))
		s.result(w, st, err)
	})))
	mux.HandleFunc("GET /api/sftp/log", s.authed(admin(func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.SFTPBackend) {
		l, err := b.SFTPLog(s.actx(r, sess))
		s.result(w, l, err)
	})))
	mux.HandleFunc("POST /api/sftp/plan", s.authed(admin(func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.SFTPBackend) {
		var req sftp.Request
		if !readJSON(w, r, &req) {
			return
		}
		p, err := b.SFTPPlan(s.actx(r, sess), req)
		s.result(w, p, err)
	})))
	mux.HandleFunc("POST /api/sftp/test", s.authed(admin(func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.SFTPBackend) {
		var body struct {
			Name string `json:"name"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		p, err := b.SFTPTest(s.actx(r, sess), body.Name)
		s.result(w, p, err)
	})))
	mux.HandleFunc("POST /api/sftp/apply", s.authed(admin(func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.SFTPBackend) {
		var body priv.SFTPArgs
		if !readJSON(w, r, &body) {
			return
		}
		ref, err := b.SFTPApply(s.actx(r, sess), body.Request, body.Confirm)
		s.result(w, ref, err)
	})))
	mux.HandleFunc("POST /api/sftp/accounts", s.authed(admin(func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.SFTPBackend) {
		var body priv.SFTPArgs
		if !readJSON(w, r, &body) {
			return
		}
		if body.Account == nil {
			writeErr(w, http.StatusBadRequest, string(model.KindInvalid), "missing account")
			return
		}
		ref, err := b.SFTPAccountSave(s.actx(r, sess), *body.Account, body.Confirm)
		s.result(w, ref, err)
	})))
	mux.HandleFunc("POST /api/sftp/accounts/delete", s.authed(admin(func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.SFTPBackend) {
		var body priv.SFTPArgs
		if !readJSON(w, r, &body) {
			return
		}
		ref, err := b.SFTPAccountDelete(s.actx(r, sess), body.Name, body.Confirm)
		s.result(w, ref, err)
	})))
	mux.HandleFunc("POST /api/sftp/revert", s.authed(admin(func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.SFTPBackend) {
		var body struct {
			Confirm string `json:"confirm"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		ref, err := b.SFTPRevert(s.actx(r, sess), body.Confirm)
		s.result(w, ref, err)
	})))
}
