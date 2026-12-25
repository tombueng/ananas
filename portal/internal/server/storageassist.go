package server

// Storage assistant: second disk in bay 2, btrfs RAID1. Reading is for every session; planning
// and steps are administrator-only. Destructive steps need the typed "<device> <serial>", which
// the helper checks against lsblk; everything is refused while [storage_assistant] enabled = false.

import (
	"net/http"

	"nasportal/internal/auth"
	"nasportal/internal/model"
	"nasportal/internal/priv"
)

func (s *Server) storageAssistRoutes(mux muxer) {
	be := func(w http.ResponseWriter) (priv.StorageAssistBackend, bool) {
		b, ok := s.src.(priv.StorageAssistBackend)
		if !ok {
			writeErr(w, http.StatusServiceUnavailable, string(model.KindUnavailable), "the storage assistant is not available in this setup")
		}
		return b, ok
	}
	type body struct {
		Device        string `json:"device"`
		Confirm       string `json:"confirm"`
		ConfirmBackup bool   `json:"confirm_backup"`
	}
	mux.HandleFunc("GET /api/storage-assistant", s.authed(func(w http.ResponseWriter, r *http.Request, _ auth.Session) {
		if b, ok := be(w); ok {
			st, err := b.StorageAssistStatus(r.Context())
			s.result(w, st, err)
		}
	}))
	mux.HandleFunc("GET /api/storage-assistant/plan", s.authed(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		if !s.onlyAdmin(w, sess) {
			return
		}
		if b, ok := be(w); ok {
			p, err := b.StorageAssistPlan(s.actx(r, sess), r.URL.Query().Get("device"))
			s.result(w, p, err)
		}
	}))
	step := func(name string, fn func(b priv.StorageAssistBackend, r *http.Request, sess auth.Session, v body) (any, error)) {
		mux.HandleFunc("POST /api/storage-assistant/"+name, s.authed(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
			if !s.onlyAdmin(w, sess) {
				return
			}
			var v body
			if !readJSON(w, r, &v) {
				return
			}
			if b, ok := be(w); ok {
				out, err := fn(b, r, sess, v)
				s.result(w, out, err)
			}
		}))
	}
	step("smart-test", func(b priv.StorageAssistBackend, r *http.Request, sess auth.Session, v body) (any, error) {
		return nil, b.StorageAssistSmartTest(s.actx(r, sess), v.Device)
	})
	step("prepare", func(b priv.StorageAssistBackend, r *http.Request, sess auth.Session, v body) (any, error) {
		return nil, b.StorageAssistPrepare(s.actx(r, sess), v.Device, v.Confirm)
	})
	step("add", func(b priv.StorageAssistBackend, r *http.Request, sess auth.Session, v body) (any, error) {
		return nil, b.StorageAssistAdd(s.actx(r, sess), v.Device, v.Confirm, v.ConfirmBackup)
	})
	step("balance", func(b priv.StorageAssistBackend, r *http.Request, sess auth.Session, v body) (any, error) {
		return b.StorageAssistBalance(s.actx(r, sess), v.Device, v.Confirm, v.ConfirmBackup)
	})
	step("cancel", func(b priv.StorageAssistBackend, r *http.Request, sess auth.Session, v body) (any, error) {
		return nil, b.StorageAssistCancel(s.actx(r, sess))
	})
}
