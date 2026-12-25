package server

import (
	"encoding/json"
	"net/http"
)

// handleManifest answers the public Web App Manifest; it carries only the display
// name and is revalidated on every start so a renamed device shows up.
func (s *Server) handleManifest(w http.ResponseWriter, r *http.Request) {
	name := s.cfg.UI.Title
	if name == "" {
		name = "AnaNAS"
	}
	icon := func(src, sizes, purpose string) map[string]string {
		return map[string]string{"src": src, "sizes": sizes, "type": "image/png", "purpose": purpose}
	}
	m := map[string]any{
		"name":             name,
		"short_name":       name,
		"description":      "NAS portal",
		"id":               "/",
		"start_url":        "/",
		"scope":            "/",
		"display":          "standalone",
		"background_color": "#17191c",
		"theme_color":      "#17191c",
		"icons": []map[string]string{
			icon("/icons/icon-192.png", "192x192", "any"),
			icon("/icons/icon-512.png", "512x512", "any"),
			icon("/icons/maskable-512.png", "512x512", "maskable"),
		},
		"shortcuts": []map[string]any{{
			"name": "Quick status", "short_name": "Status", "url": "/quick",
			"icons": []map[string]string{icon("/icons/icon-192.png", "192x192", "any")},
		}},
	}
	h := w.Header()
	h.Set("Content-Type", "application/manifest+json")
	h.Set("Cache-Control", "no-cache")
	json.NewEncoder(w).Encode(m)
}
