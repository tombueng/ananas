package server

// Automatic updates page: ananas-appupdate projects, the nightly Home Assistant update and Debian updates.
// Administrators only; every change names its action in "confirm" and is audited by the helper. Not on the
// tenant allow-list.

import (
	"net/http"

	"nasportal/internal/auth"
	"nasportal/internal/autoupdate"
	"nasportal/internal/model"
	"nasportal/internal/priv"
)

func (s *Server) autoUpdateRoutes(mux muxer) {
	be := func(w http.ResponseWriter) (priv.AutoUpdateBackend, bool) {
		b, ok := s.src.(priv.AutoUpdateBackend)
		if !ok {
			writeErr(w, http.StatusServiceUnavailable, string(model.KindUnavailable), "automatic updates are not available in this setup")
		}
		return b, ok
	}
	mux.HandleFunc("GET /api/updates/auto", s.authed(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		if !s.onlyAdmin(w, sess) {
			return
		}
		if b, ok := be(w); ok {
			st, err := b.AutoUpdateStatus(s.actx(r, sess))
			s.result(w, st, err)
		}
	}))
	mux.HandleFunc("PUT /api/updates/auto/apps/{name}", s.authed(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		if !s.onlyAdmin(w, sess) {
			return
		}
		var body struct {
			Mode    string `json:"mode"`
			Confirm string `json:"confirm"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		if !needConfirm(w, body.Confirm, "updates.app_mode:"+r.PathValue("name")) {
			return
		}
		if b, ok := be(w); ok {
			s.result(w, nil, b.AutoUpdateAppMode(s.actx(r, sess), r.PathValue("name"), body.Mode))
		}
	}))
	mux.HandleFunc("PUT /api/updates/auto/ha", s.authed(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		if !s.onlyAdmin(w, sess) {
			return
		}
		var body struct {
			autoupdate.HASettings
			Confirm string `json:"confirm"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		if !needConfirm(w, body.Confirm, "updates.ha_settings") {
			return
		}
		if b, ok := be(w); ok {
			s.result(w, nil, b.AutoUpdateHASettings(s.actx(r, sess), body.HASettings))
		}
	}))
	mux.HandleFunc("POST /api/updates/auto/ha/check", s.authed(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		if !s.onlyAdmin(w, sess) {
			return
		}
		if b, ok := be(w); ok {
			ref, err := b.AutoUpdateHACheck(s.actx(r, sess))
			s.result(w, ref, err)
		}
	}))
	mux.HandleFunc("POST /api/updates/auto/ha/run", s.authed(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		if !s.onlyAdmin(w, sess) {
			return
		}
		var body struct {
			Confirm string `json:"confirm"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		if !needConfirm(w, body.Confirm, "updates.ha_run") {
			return
		}
		if b, ok := be(w); ok {
			s.result(w, nil, b.AutoUpdateHARun(s.actx(r, sess)))
		}
	}))
}

// needConfirm refuses a change whose body lacks the action name in "confirm" (not made by the page's own dialog).
func needConfirm(w http.ResponseWriter, got, want string) bool {
	if got != want {
		writeErr(w, http.StatusBadRequest, string(model.KindInvalid), "confirm must be "+want)
		return false
	}
	return true
}
