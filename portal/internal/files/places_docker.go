package files

import (
	"encoding/json"
	"path/filepath"
)

// DockerOrte: the Docker places for administrators – the compose projects
// below /opt and Docker's data-root (from daemon.json). schonVergeben and
// vorhanden keep names unique and skip folders that do not exist.
func DockerPlaces(daemonJSON []byte, present func(string) bool, alreadyAssigned func(string) bool) map[string]RootInfo {
	out := map[string]RootInfo{}
	add := func(name, path, text string) {
		if path == "" || !filepath.IsAbs(path) || !present(path) || alreadyAssigned(name) {
			return
		}
		out[name] = RootInfo{Path: filepath.Clean(path), LocalOnly: true, Comment: text}
	}
	add("Docker-Projekte", "/opt", "/opt (Compose-Projekte von Arcane, Dateimanager u. a.)")
	var d struct {
		DataRoot string `json:"data-root"`
	}
	if json.Unmarshal(daemonJSON, &d) == nil && d.DataRoot != "" {
		add("Docker-Daten", d.DataRoot, d.DataRoot+" (Images, Volumes und Container-Daten)")
	}
	return out
}
