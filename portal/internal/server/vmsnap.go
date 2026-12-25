package server

// VM snapshots and clones. Listing is for every session; creating, deleting, the switches and
// cloning are administrator-only (audited by the helper). There is deliberately no revert route.

import (
	"net/http"

	"nasportal/internal/auth"
	"nasportal/internal/model"
	"nasportal/internal/priv"
)

func (s *Server) vmSnapRoutes(mux muxer) {
	be := func(w http.ResponseWriter) (priv.VMSnapBackend, bool) {
		b, ok := s.src.(priv.VMSnapBackend)
		if !ok {
			writeErr(w, http.StatusServiceUnavailable, string(model.KindUnavailable), "VM snapshots are not available in this setup")
		}
		return b, ok
	}
	mux.HandleFunc("GET /api/vms/{name}/snapshots", s.authed(func(w http.ResponseWriter, r *http.Request, _ auth.Session) {
		if b, ok := be(w); ok {
			info, err := b.VMSnapshots(r.Context(), r.PathValue("name"))
			s.result(w, info, err)
		}
	}))
	mux.HandleFunc("POST /api/vms/{name}/snapshots", s.authed(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		if !s.onlyAdmin(w, sess) {
			return
		}
		var body struct {
			Name        string `json:"name"`
			Description string `json:"description"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		if b, ok := be(w); ok {
			s.result(w, nil, b.VMSnapshotCreate(s.actx(r, sess), r.PathValue("name"), body.Name, body.Description))
		}
	}))
	mux.HandleFunc("DELETE /api/vms/{name}/snapshots/{snapshot}", s.authed(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		if !s.onlyAdmin(w, sess) {
			return
		}
		if b, ok := be(w); ok {
			s.result(w, nil, b.VMSnapshotDelete(s.actx(r, sess), r.PathValue("name"), r.PathValue("snapshot")))
		}
	}))
	mux.HandleFunc("PUT /api/vms/{name}/snapshot-settings", s.authed(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		if !s.onlyAdmin(w, sess) {
			return
		}
		var body model.VMSnapshotSettings
		if !readJSON(w, r, &body) {
			return
		}
		if b, ok := be(w); ok {
			s.result(w, nil, b.VMSnapshotSettings(s.actx(r, sess), r.PathValue("name"), body))
		}
	}))
	mux.HandleFunc("POST /api/vms/{name}/clone", s.authed(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		if !s.onlyAdmin(w, sess) {
			return
		}
		var body struct {
			Name string `json:"name"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		if b, ok := be(w); ok {
			ref, err := b.VMClone(s.actx(r, sess), r.PathValue("name"), body.Name)
			s.result(w, ref, err)
		}
	}))
}
