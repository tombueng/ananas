package updater

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/BurntSushi/toml"
)

// markerFile marks the app folders created by the nasportal catalogue;
// markerFileLegacy is the old name, still read and kept in step.
const (
	markerFile       = ".nasportal-catalog.json"
	markerFileLegacy = ".nasportal-katalog.json"
)

// markerPaths returns the existing marker files of an app folder (new name first).
func markerPaths(folder string) []string {
	var out []string
	for _, n := range []string{markerFile, markerFileLegacy} {
		if _, err := os.Stat(filepath.Join(folder, n)); err == nil {
			out = append(out, filepath.Join(folder, n))
		}
	}
	return out
}

type catalogMeta struct {
	Image     string   `toml:"image"`
	WebPort   int      `toml:"web_port"`
	WebPath   string   `toml:"web_path"`
	WebScheme string   `toml:"web_scheme"`
	Folders   []string `toml:"folders"`
}

// catalogApps lists the installed catalogue apps below dir.
func catalogApps(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() || !nameRe.MatchString(e.Name()) {
			continue
		}
		var mk struct {
			ID      string `json:"id"`
			Removed bool   `json:"removed"`
		}
		for _, mp := range markerPaths(filepath.Join(dir, e.Name())) {
			b, err := os.ReadFile(mp)
			if err == nil && json.Unmarshal(b, &mk) == nil && mk.ID == e.Name() && !mk.Removed {
				out = append(out, e.Name())
			}
			break // the first existing marker decides
		}
	}
	return out
}

// setMarkerImage records the new image of the app (the portal removes it on
// uninstall); all other fields stay.
func setMarkerImage(folder, image string) {
	for _, p := range markerPaths(folder) {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		m := map[string]any{}
		if json.Unmarshal(b, &m) != nil {
			continue
		}
		m["image"] = image
		if b, err = json.MarshalIndent(m, "", "  "); err == nil {
			writeFile(p, append(b, '\n'), 0o644)
		}
	}
}

var (
	imageLineRe = regexp.MustCompile(`(?m)^([ \t]+image:[ \t]*)(\S+)[ \t]*$`)
	varRe       = regexp.MustCompile(`\$\{([A-Za-z0-9_]+)\}`)
)

// shape is a compose file without comments, blank lines and image names.
func shape(b []byte) string {
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		t := strings.TrimSpace(l)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		out = append(out, imageLineRe.ReplaceAllString(l, "${1}X"))
	}
	return strings.Join(out, "\n")
}

func replaceImages(b []byte, repl map[string]string) []byte {
	return imageLineRe.ReplaceAllFunc(b, func(line []byte) []byte {
		m := imageLineRe.FindSubmatch(line)
		if n, ok := repl[string(m[2])]; ok {
			return append(append([]byte{}, m[1]...), n...)
		}
		return line
	})
}

func imagesOf(b []byte) []string {
	var out []string
	for _, m := range imageLineRe.FindAllSubmatch(b, -1) {
		out = append(out, string(m[2]))
	}
	return out
}

// templatePlan is the result of comparing an app with the catalogue.
type templatePlan struct {
	Content []byte // new compose.yaml, nil = unchanged
	Blocked string // a newer template exists but cannot be applied
	Newer   []string
}

// planTemplate decides how a newer catalogue version is applied. installed
// is the compose.yaml of the app, base the template it was last known to be
// equal to (nil = unknown). Edits of the user are never overwritten.
func planTemplate(installed, template, base []byte, envKeys map[string]bool, folder string, folders []string) templatePlan {
	var p templatePlan
	old, new := imagesOf(installed), imagesOf(template)
	// newer images of the template, matched by repository
	repl := map[string]string{}
	for _, o := range old {
		for _, n := range new {
			if o != n && sameRepo(o, n) && !older(tagOf(n), tagOf(o)) {
				repl[o] = n
				p.Newer = append(p.Newer, n)
			}
		}
	}
	if len(repl) == 0 {
		return p
	}
	var missing []string
	for _, m := range varRe.FindAllSubmatch(template, -1) {
		if !envKeys[string(m[1])] {
			missing = append(missing, string(m[1]))
		}
	}
	newFolder := ""
	for _, f := range folders {
		if _, err := os.Stat(filepath.Join(folder, f)); err != nil {
			newFolder = f
		}
	}
	unmodified := base != nil && string(base) == string(installed)
	switch {
	case shape(installed) == shape(template):
		p.Content = replaceImages(installed, repl)
	case base != nil && shape(base) == shape(template):
		p.Content = replaceImages(installed, repl) // only images changed in the catalogue; keep the user's edits
	case unmodified && len(missing) == 0 && newFolder == "":
		p.Content = template
	case unmodified && len(missing) > 0:
		p.Blocked = "neue Vorlage braucht zusätzliche Einstellungen (" + strings.Join(missing, ", ") + "); App im Katalog neu installieren (Daten behalten)"
	case unmodified:
		p.Blocked = "neue Vorlage braucht den Ordner " + newFolder + "; App im Katalog neu installieren (Daten behalten)"
	default:
		p.Blocked = "Vorlage hat sich im Aufbau geändert und compose.yaml weicht von ihr ab: bitte von Hand anpassen"
	}
	return p
}

func readTemplate(catalogDir, id string) ([]byte, catalogMeta, error) {
	var m catalogMeta
	b, err := os.ReadFile(filepath.Join(catalogDir, id, "compose.yaml"))
	if err != nil {
		return nil, m, err
	}
	mb, err := os.ReadFile(filepath.Join(catalogDir, id, "meta.toml"))
	if err != nil {
		return nil, m, err
	}
	if _, err := toml.Decode(string(mb), &m); err != nil {
		return nil, m, fmt.Errorf("meta.toml: %w", err)
	}
	return b, m, nil
}

func envKeys(path string) map[string]bool {
	out := map[string]bool{}
	b, _ := os.ReadFile(path)
	for _, l := range strings.Split(string(b), "\n") {
		if k, _, ok := strings.Cut(strings.TrimSpace(l), "="); ok && !strings.HasPrefix(k, "#") {
			out[k] = true
		}
	}
	return out
}
