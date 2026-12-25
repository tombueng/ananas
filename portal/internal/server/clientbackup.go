package server

// PC backup: Kopia repository server for PCs and Macs. Administrators only; changes are audited by the
// helper. A generated device password is only in the answer that creates it (Cache-Control: no-store).

import (
	"net/http"

	"nasportal/internal/auth"
	"nasportal/internal/model"
	"nasportal/internal/priv"
)

func (s *Server) clientBackupRoutes(mux muxer) {
	admin := func(h func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.ClientBackupBackend)) http.HandlerFunc {
		return s.authed(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
			if !s.onlyAdmin(w, sess) {
				return
			}
			b, ok := s.src.(priv.ClientBackupBackend)
			if !ok {
				writeErr(w, http.StatusServiceUnavailable, string(model.KindUnavailable), "the PC backup is not available in this setup")
				return
			}
			h(w, r, sess, b)
		})
	}
	mux.HandleFunc("GET /api/client-backup", admin(func(w http.ResponseWriter, r *http.Request, _ auth.Session, b priv.ClientBackupBackend) {
		o, err := b.ClientBackupOverview(r.Context(), r.URL.Query().Get("refresh") == "1")
		s.result(w, o, err)
	}))
	mux.HandleFunc("POST /api/client-backup/init", admin(func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.ClientBackupBackend) {
		s.result(w, nil, b.ClientBackupInit(s.actx(r, sess)))
	}))
	mux.HandleFunc("POST /api/client-backup/server", admin(func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.ClientBackupBackend) {
		var body struct {
			Action string `json:"action"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		s.result(w, nil, b.ClientBackupServer(s.actx(r, sess), body.Action))
	}))
	mux.HandleFunc("PUT /api/client-backup/retention", admin(func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.ClientBackupBackend) {
		var body model.ClientRetention
		if !readJSON(w, r, &body) {
			return
		}
		s.result(w, nil, b.ClientBackupRetention(s.actx(r, sess), body))
	}))
	mux.HandleFunc("POST /api/client-backup/devices", admin(func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.ClientBackupBackend) {
		var body struct {
			Name string `json:"name"`
			OS   string `json:"os"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		c, err := b.ClientBackupCreate(s.actx(r, sess), body.Name, body.OS)
		w.Header().Set("Cache-Control", "no-store")
		s.result(w, c, err)
	}))
	mux.HandleFunc("POST /api/client-backup/devices/{name}/password", admin(func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.ClientBackupBackend) {
		c, err := b.ClientBackupPassword(s.actx(r, sess), r.PathValue("name"))
		w.Header().Set("Cache-Control", "no-store")
		s.result(w, c, err)
	}))
	mux.HandleFunc("POST /api/client-backup/devices/{name}/lock", admin(func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.ClientBackupBackend) {
		s.result(w, nil, b.ClientBackupLock(s.actx(r, sess), r.PathValue("name")))
	}))
	mux.HandleFunc("POST /api/client-backup/devices/{name}/delete", admin(func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.ClientBackupBackend) {
		var body struct {
			Confirm         string `json:"confirm"`
			DeleteSnapshots bool   `json:"delete_snapshots"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		s.result(w, nil, b.ClientBackupDelete(s.actx(r, sess), r.PathValue("name"), body.DeleteSnapshots, body.Confirm))
	}))
	mux.HandleFunc("GET /api/client-backup/devices/{name}/setup", admin(func(w http.ResponseWriter, r *http.Request, _ auth.Session, b priv.ClientBackupBackend) {
		o, err := b.ClientBackupSetup(r.Context(), r.PathValue("name"), r.URL.Query().Get("os"))
		s.result(w, o, err)
	}))
}
