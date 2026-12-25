package server

import (
	"net/http"
	"os"
	"path/filepath"
	"regexp"

	"nasportal/catalog"
)

var catalogIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// catalogIcon serves the icon.svg of a catalogue app: the installed template
// folder first, the copy embedded in the binary as fallback. The SVG is
// locked down so that it can only be drawn, never run.
func (s *Server) catalogIcon(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !catalogIDRe.MatchString(id) {
		http.NotFound(w, r)
		return
	}
	data, err := os.ReadFile(filepath.Join(s.cfg.Catalog.Dir, id, "icon.svg"))
	if err != nil {
		data, err = catalog.Files.ReadFile(id + "/icon.svg")
	}
	if err != nil || len(data) > 512<<10 {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "image/svg+xml")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, max-age=86400")
	_, _ = w.Write(data)
}
