// Package updater updates Docker Compose projects with a recovery point
// and automatic rollback.
package updater

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// Modes of a project.
const (
	ModeAuto   = "auto"
	ModeReport = "notify"
	ModeOff    = "off"
)

// legacyModes maps the old (German) mode values to the current ones.
var legacyModes = map[string]string{"melden": ModeReport, "aus": ModeOff}

// normalizeMode returns the current name of a mode value (old values are still accepted).
func normalizeMode(m string) string {
	if n, ok := legacyModes[m]; ok {
		return n
	}
	return m
}

// Duration is a time.Duration written as "10m" in the configuration.
type Duration time.Duration

// MarshalText writes "90s" (the journal is JSON).
func (d Duration) MarshalText() ([]byte, error) { return []byte(time.Duration(d).String()), nil }

// UnmarshalText parses "90s", "10m".
func (d *Duration) UnmarshalText(b []byte) error {
	v, err := time.ParseDuration(string(b))
	if err != nil || v < 0 {
		return fmt.Errorf("invalid duration %q", b)
	}
	*d = Duration(v)
	return nil
}

// Project is one [[project]] entry.
type Project struct {
	Name      string   `toml:"name"`         // compose project name
	Folder    string   `toml:"folder"`       // project directory
	Files     []string `toml:"files"`        // compose files (relative to folder or absolute)
	EnvFile   string   `toml:"env_file"`     // optional --env-file
	Mode      string   `toml:"mode"`         // auto | notify | off
	Data      []string `toml:"data"`         // folders that belong to the app state
	NoData    []string `toml:"exclude_data"` // writable mounts that are not part of the recovery point
	Web       string   `toml:"web"`          // URL that must answer after an update
	CheckTime Duration `toml:"check_time"`
}

// Config is /etc/ananas-appupdate/config.toml.
type Config struct {
	AppsDir       string    `toml:"apps_dir"`
	CatalogDir    string    `toml:"catalog_dir"`
	CatalogMode   string    `toml:"catalog_mode"`
	ForeignMode   string    `toml:"foreign_mode"`
	StateDir      string    `toml:"state_dir"`
	StatusFile    string    `toml:"status_file"`
	ChronikSocket string    `toml:"chronik_socket"`
	CheckTime     Duration  `toml:"check_time"`
	Stable        Duration  `toml:"stable"`
	Interval      Duration  `toml:"interval"`
	KeepDays      int       `toml:"keep_days"`
	Projects      []Project `toml:"project"`

	// Warnings lists deprecated configuration keys that were read (one entry per key).
	Warnings []string `toml:"-"`
}

// Defaults returns the configuration without a file.
func Defaults() Config {
	return Config{
		AppsDir:       "/volume1/docker",
		CatalogDir:    "/usr/share/nasportal/catalog",
		CatalogMode:   ModeAuto,
		ForeignMode:   ModeAuto,
		StateDir:      "/var/lib/ananas-appupdate",
		StatusFile:    "/run/ananas/app-update.json",
		ChronikSocket: "/run/ananas-chronik/api.sock",
		CheckTime:     Duration(10 * time.Minute),
		Stable:        Duration(90 * time.Second),
		Interval:      Duration(5 * time.Second),
		KeepDays:      14,
	}
}

var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

func validMode(m string) bool { return m == ModeAuto || m == ModeReport || m == ModeOff }

// legacyKeys maps the old (German) configuration keys to the current ones. Keys are written
// "key" for the top level and "project.key" for a [[project]] entry.
var legacyKeys = map[string]string{
	"katalog_dir": "catalog_dir", "katalog_modus": "catalog_mode", "fremd_modus": "foreign_mode",
	"zustand_ordner": "state_dir", "statusdatei": "status_file", "pruefzeit": "check_time",
	"stabil": "stable", "abstand": "interval", "behalten_tage": "keep_days", "projekt": "project",
	"project.ordner": "folder", "project.dateien": "files", "project.env_datei": "env_file",
	"project.modus": "mode", "project.daten": "data", "project.ohne_daten": "exclude_data",
	"project.pruefzeit": "check_time",
}

// upgradeKeys renames old keys in the decoded TOML tree, one warning per old key.
func upgradeKeys(tree map[string]any) (warnings []string) {
	warned := map[string]bool{}
	warn := func(old, now string) {
		if !warned[old] {
			warned[old] = true
			warnings = append(warnings, fmt.Sprintf("configuration key %q is deprecated, use %q", old, now))
		}
	}
	rename := func(m map[string]any, prefix string) {
		for old := range m {
			now, ok := legacyKeys[prefix+old]
			if !ok {
				continue
			}
			warn(prefix+old, prefix+now)
			if _, exists := m[now]; !exists { // the new name wins when both are given
				m[now] = m[old]
			}
			delete(m, old)
		}
	}
	rename(tree, "")
	if list, ok := tree["project"].([]map[string]any); ok {
		for _, p := range list {
			rename(p, "project.")
		}
	}
	sort.Strings(warnings)
	return warnings
}

// LoadConfig reads path; a missing file means defaults. Unknown keys are an
// error: a misspelt "exclude_data" must not silently widen a rollback. Old
// German key names are still read (Config.Warnings lists them).
func LoadConfig(path string) (Config, error) {
	c := Defaults()
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	return c, c.decode(path, b)
}

func (c *Config) decode(path string, b []byte) error {
	var tree map[string]any
	if _, err := toml.Decode(string(b), &tree); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	warnings := upgradeKeys(tree)
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(tree); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	md, err := toml.Decode(buf.String(), c)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if u := md.Undecoded(); len(u) > 0 {
		return fmt.Errorf("%s: unknown keys %v", path, u)
	}
	c.Warnings = warnings
	c.CatalogMode, c.ForeignMode = normalizeMode(c.CatalogMode), normalizeMode(c.ForeignMode)
	for i := range c.Projects {
		c.Projects[i].Mode = normalizeMode(c.Projects[i].Mode)
	}
	return c.check()
}

func (c *Config) check() error {
	var errs []string
	bad := func(f string, a ...any) { errs = append(errs, fmt.Sprintf(f, a...)) }
	if !validMode(c.CatalogMode) || !validMode(c.ForeignMode) {
		bad("catalog_mode/foreign_mode: auto, notify or off")
	}
	for _, p := range []string{c.AppsDir, c.StateDir, c.StatusFile} {
		if !filepath.IsAbs(p) {
			bad("%q must be an absolute path", p)
		}
	}
	if c.Interval <= 0 {
		bad("interval must be greater than 0")
	}
	seen := map[string]bool{}
	for _, p := range c.Projects {
		if !nameRe.MatchString(p.Name) || seen[p.Name] {
			bad("project %q: invalid or duplicate name", p.Name)
		}
		seen[p.Name] = true
		if p.Mode != "" && !validMode(p.Mode) {
			bad("project %s: mode %q (auto, notify or off)", p.Name, p.Mode)
		}
		paths := append(append([]string{}, p.Data...), p.NoData...)
		if p.Folder != "" {
			paths = append(paths, p.Folder)
		}
		for _, d := range paths {
			if !filepath.IsAbs(d) || filepath.Clean(d) == "/" {
				bad("project %s: %q must be an absolute path below /", p.Name, d)
			}
		}
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

// ModesFile holds the update mode per project that the user set in the web interface
// (<state_dir>/modes.json, {"project": "auto|notify|off"}). It wins over the configuration file.
const ModesFile = "modes.json"

// LoadModes reads the per-project modes; a missing or broken file gives none.
func LoadModes(stateDir string) map[string]string {
	b, err := os.ReadFile(filepath.Join(stateDir, ModesFile))
	if err != nil {
		return nil
	}
	var raw map[string]string
	if json.Unmarshal(b, &raw) != nil {
		return nil
	}
	out := map[string]string{}
	for k, v := range raw {
		if v = normalizeMode(v); validMode(v) && k != "" {
			out[k] = v
		}
	}
	return out
}
