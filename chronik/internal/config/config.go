// Package config reads /etc/ananas-chronik/config.toml.
package config

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// Example is the example configuration.
//
//go:embed example.toml
var Example string

// Dur is a time span in the notation "5m".
type Dur struct{ time.Duration }

// UnmarshalText reads e.g. "30s" or "5m".
func (d *Dur) UnmarshalText(b []byte) error {
	v, err := time.ParseDuration(string(b))
	d.Duration = v
	return err
}

// Config is the whole configuration file.
type Config struct {
	Data          string   `toml:"data"`
	Socket        string   `toml:"socket"`
	TCP           []string `toml:"tcp"`
	Interval      Dur      `toml:"interval"`
	WriteInterval Dur      `toml:"write_interval"`

	Limits struct {
		PointsPerRequest  int `toml:"points_per_request"`
		RequestsPerMinute int `toml:"requests_per_minute"`
		PointsPerMinute   int `toml:"points_per_minute"`
		SeriesPerApp      int `toml:"series_per_app"`
		EventsPerDay      int `toml:"events_per_day"`
	} `toml:"limits"`

	Processes struct {
		Enabled bool    `toml:"enabled"`
		MinCPU  float64 `toml:"min_cpu"`
		// 0 = 1.5 % of the memory, at least 8 MiB
		MinMemMB float64 `toml:"min_mem_mb"`
		MaxCount int     `toml:"max_count"`
	} `toml:"processes"`

	// Apps: processor, memory, network and block I/O per compose project (series app.<project>.*)
	Apps struct {
		Enabled bool `toml:"enabled"`
		// MaxCount bounds the number of projects measured
		MaxCount int `toml:"max_count"`
	} `toml:"apps"`

	// VMs: memory of libvirt VMs from the balloon statistics (series vm.<name>.mem_*), read from the
	// root helper's file; without libvirt nothing is measured
	VMs struct {
		Enabled  bool `toml:"enabled"`
		MaxCount int  `toml:"max_count"`
	} `toml:"vms"`

	// Power: series power.* read from the portal's status file; nothing is measured here
	Power struct {
		Enabled  bool   `toml:"enabled"`
		File     string `toml:"file"`
		MaxCount int    `toml:"max_count"`
	} `toml:"power"`

	// display names of the backup targets: address -> name
	Targets map[string]string `toml:"targets"`
	// additions per backup job
	Job []Job `toml:"job"`
	// tunnel interface per backup target (address -> name), overrides the default
	Ifaces map[string]string `toml:"interfaces"`

	// Warnings are the deprecation notes of Load (old keys), logged once at start.
	Warnings []string `toml:"-"`
}

// Job adds what does not follow from the files.
type Job struct {
	Name    string   `toml:"name"`
	Folders []string `toml:"folders"`
	// interface the job sends over (rate and throttle); empty = derive from the target
	Iface string `toml:"interface"`
}

// Standard returns the defaults.
func Standard() *Config {
	c := &Config{
		Data:   "/volume1/.ananas/chronik",
		Socket: "/run/ananas-chronik/api.sock",
		TCP:    []string{"127.0.0.1:8790"},
	}
	c.Interval.Duration = time.Minute
	c.WriteInterval.Duration = 5 * time.Minute
	c.Limits.PointsPerRequest = 1000
	c.Limits.RequestsPerMinute = 120
	c.Limits.PointsPerMinute = 3000
	c.Limits.SeriesPerApp = 200
	c.Limits.EventsPerDay = 5000
	c.Processes.Enabled = true
	c.Processes.MinCPU = 1
	c.Processes.MaxCount = 10
	c.Apps.Enabled = true
	c.Apps.MaxCount = 64
	c.VMs.Enabled = true
	c.VMs.MaxCount = 16
	c.Power.Enabled = true
	c.Power.File = "/run/ananas/power.json"
	c.Power.MaxCount = 40
	c.Targets = map[string]string{}
	return c
}

// legacyKeys maps old German keys to current ones: "section.key" (or "section"
// for a whole section) -> new name; keys inside renamed tables use "old-section.key".
var legacyKeys = map[string]string{
	"daten": "data", "intervall": "interval", "schreibintervall": "write_interval",
	"grenzen": "limits", "grenzen.punkte_je_anfrage": "points_per_request",
	"grenzen.anfragen_je_minute": "requests_per_minute", "grenzen.punkte_je_minute": "points_per_minute",
	"grenzen.serien_je_app": "series_per_app", "grenzen.ereignisse_je_tag": "events_per_day",
	"prozesse": "processes", "prozesse.aktiv": "enabled", "prozesse.hoechstens": "max_count",
	"ziele": "targets", "auftrag": "job", "auftrag.ordner": "folders", "auftrag.schnittstelle": "interface",
	"schnittstellen": "interfaces",
}

// renameLegacy renames old keys in the decoded TOML tree and returns one
// warning per renamed key. When old and new exist together, the new one wins.
func renameLegacy(m map[string]any) []string {
	var warns []string
	var walk func(m map[string]any, oldPath, newPath string)
	walk = func(m map[string]any, oldPath, newPath string) {
		for _, k := range sortedKeys(m) {
			v := m[k]
			full := k
			if oldPath != "" {
				full = oldPath + "." + k
			}
			nk := k
			if n, ok := legacyKeys[full]; ok {
				nk = n
				shown := nk
				if newPath != "" {
					shown = newPath + "." + nk
				}
				warns = append(warns, fmt.Sprintf("config: %q is deprecated, use %q", full, shown))
				if _, exists := m[nk]; exists {
					warns = append(warns, fmt.Sprintf("config: %q and %q are both set, using %q", full, shown, shown))
				} else {
					m[nk] = v
				}
				delete(m, k)
			}
			childNew := nk
			if newPath != "" {
				childNew = newPath + "." + nk
			}
			switch c := v.(type) {
			case map[string]any:
				walk(c, full, childNew)
			case []map[string]any:
				for _, e := range c {
					walk(e, full, childNew)
				}
			}
		}
	}
	walk(m, "", "")
	return warns
}

func sortedKeys(m map[string]any) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

// Load reads the file over the defaults; a missing file is no error.
// Deprecation warnings go to Config.Warnings.
func Load(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Standard(), nil
	}
	if err != nil {
		return nil, err
	}
	return Parse(path, b)
}

// Parse is Load for data already in memory (path only names the file in errors).
func Parse(path string, data []byte) (*Config, error) {
	c := Standard()
	var tree map[string]any
	if _, err := toml.Decode(string(data), &tree); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	warns := renameLegacy(tree)
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(tree); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	md, err := toml.Decode(buf.String(), c)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if u := md.Undecoded(); len(u) > 0 {
		var s []string
		for _, k := range u {
			s = append(s, k.String())
		}
		return nil, fmt.Errorf("%s: unknown setting %s", path, strings.Join(s, ", "))
	}
	if c.Interval.Duration < 10*time.Second {
		return nil, fmt.Errorf("%s: interval must be at least 10s", path)
	}
	if c.WriteInterval.Duration < c.Interval.Duration {
		c.WriteInterval = c.Interval
	}
	if c.Data == "" || c.Socket == "" {
		return nil, fmt.Errorf("%s: data and socket must not be empty", path)
	}
	if c.Targets == nil {
		c.Targets = map[string]string{}
	}
	for _, a := range c.TCP {
		if h, _, err := net.SplitHostPort(a); err != nil {
			return nil, fmt.Errorf("%s: tcp address %q: %w", path, a, err)
		} else if ip := net.ParseIP(h); h == "" || (ip != nil && ip.IsUnspecified()) {
			warns = append(warns, fmt.Sprintf("config: tcp address %q listens on all interfaces; a token is required, but prefer the Docker bridge address", a))
		}
	}
	c.Warnings = warns
	return c, nil
}
