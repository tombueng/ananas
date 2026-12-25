package server

// Changelog of an installed package for the timeline; read-only, from /usr/share/doc.

import (
	"errors"
	"net/http"

	"nasportal/internal/auth"
	"nasportal/internal/packages"
)

func (s *Server) handleChangelog(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	q := r.URL.Query()
	name := q.Get("name")
	if !packages.ValidName(name) {
		writeErr(w, http.StatusBadRequest, "invalid", "invalid package name")
		return
	}
	c, err := packages.Read(name, q.Get("arch"), q.Get("from"), q.Get("to"))
	switch {
	case errors.Is(err, packages.ErrNotFound):
		writeErr(w, http.StatusNotFound, "not_found", "no changelog for "+name+" on this system")
	case err != nil:
		writeErr(w, http.StatusBadRequest, "invalid", err.Error())
	default:
		writeJSON(w, http.StatusOK, c)
	}
}
