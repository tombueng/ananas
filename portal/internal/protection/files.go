package protection

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Where the setup scripts put their results.
const (
	ConfigDir      = "/var/backups/ananas-config"
	ConfigStateDir = "/var/lib/ananas-config-backup"
	ConfigConf     = "/etc/ananas/config-backup.conf"
	KopiaLibDir    = "/var/lib/kopia"
	DefaultKeep    = 8 // archives kept by ananas-config-backup without KEEP=
)

// ConfigState is the result of the last run of ananas-config-backup.
type ConfigState struct {
	Installed bool   `json:"installed"`
	End       int64  `json:"end,omitempty"`
	LastOK    int64  `json:"last_ok,omitempty"`
	OK        bool   `json:"ok"`
	SizeB     int64  `json:"size_b,omitempty"`
	Encrypted bool   `json:"encrypted"`
	Kept      int    `json:"kept,omitempty"`
	Keep      int    `json:"keep"` // KEEP= of the configuration
	Error     string `json:"error,omitempty"`
}

// RestoreResult is the result file of ananas-restore-test for one job.
type RestoreResult struct {
	Job      string `json:"job"`
	Time     int64  `json:"time"`
	Result   string `json:"result"`
	Restored int    `json:"restored"`
	Failed   int    `json:"failed"`
	Error    string `json:"error,omitempty"`
}

// Files is what only the root helper can read reliably (the archive folder
// is root only, the state files are normally world readable).
type Files struct {
	Config       *ConfigState    `json:"config,omitempty"`
	RestoreTests []RestoreResult `json:"restore_tests"`
}

// Paths of the files (tests replace them).
type Paths struct {
	ConfigState string // state file
	ConfigConf  string
	ConfigDir   string
	Scripts     []string // where ananas-config-backup may be installed
	KopiaLib    string
}

// DefaultPaths are the real locations.
func DefaultPaths() Paths {
	return Paths{
		ConfigState: filepath.Join(ConfigStateDir, ".config-backup.json"),
		ConfigConf:  ConfigConf,
		ConfigDir:   ConfigDir,
		Scripts:     []string{"/usr/local/sbin/ananas-config-backup", "/usr/sbin/ananas-config-backup", "/usr/lib/ananas/ananas-config-backup"},
		KopiaLib:    KopiaLibDir,
	}
}

// ReadFiles reads the state files; missing files are no error.
func ReadFiles(p Paths) Files {
	f := Files{RestoreTests: []RestoreResult{}}
	c := ConfigState{Keep: DefaultKeep}
	if st, err := os.Stat(p.ConfigState); err == nil && st.Mode().IsRegular() {
		c.Installed = true
		if b, err := os.ReadFile(p.ConfigState); err == nil {
			var j struct {
				End       int64  `json:"end"`
				OK        bool   `json:"ok"`
				SizeB     int64  `json:"size_b"`
				Encrypted bool   `json:"encrypted"`
				Kept      int    `json:"kept"`
				LastOK    int64  `json:"last_ok"`
				Error     string `json:"error"`
			}
			// one JSON line; the last valid one counts
			sc := bufio.NewScanner(strings.NewReader(string(b)))
			for sc.Scan() {
				var x = j
				if json.Unmarshal([]byte(sc.Text()), &x) == nil {
					j = x
				}
			}
			c.End, c.OK, c.SizeB, c.Encrypted, c.Kept, c.LastOK, c.Error = j.End, j.OK, j.SizeB, j.Encrypted, j.Kept, j.LastOK, j.Error
		}
	}
	for _, s := range p.Scripts {
		if st, err := os.Stat(s); err == nil && !st.IsDir() {
			c.Installed = true
		}
	}
	if b, err := os.ReadFile(p.ConfigConf); err == nil {
		c.Keep = ParseKeep(string(b), DefaultKeep)
	}
	f.Config = &c
	names, _ := filepath.Glob(filepath.Join(p.KopiaLib, "*.restore-test.json"))
	sort.Strings(names)
	for _, n := range names {
		b, err := os.ReadFile(n)
		if err != nil {
			continue
		}
		var r RestoreResult
		if json.Unmarshal(b, &r) != nil {
			continue
		}
		if r.Job == "" {
			r.Job = strings.TrimSuffix(filepath.Base(n), ".restore-test.json")
		}
		f.RestoreTests = append(f.RestoreTests, r)
	}
	return f
}

// ParseKeep reads KEEP=n from a shell style configuration file.
func ParseKeep(conf string, def int) int {
	keep := def
	for _, line := range strings.Split(conf, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "KEEP=") {
			continue
		}
		v := strings.Trim(strings.TrimSpace(strings.SplitN(strings.TrimPrefix(line, "KEEP="), "#", 2)[0]), `"'`)
		if n, err := strconv.Atoi(v); err == nil && n >= 1 {
			keep = n
		}
	}
	return keep
}
