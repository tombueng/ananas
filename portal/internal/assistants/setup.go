package assistants

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// ---------------- Portal configuration: targeted line change ----------------

// TOMLString encodes a simple TOML string.
func TOMLString(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
}

var tomlKeyRe = regexp.MustCompile(`^\s*([A-Za-z0-9_-]+)\s*=`)

func tomlHeader(line string) (string, bool) {
	t := strings.TrimSpace(line)
	if i := strings.Index(t, "#"); i >= 0 && !strings.Contains(t[:i], `"`) {
		t = strings.TrimSpace(t[:i])
	}
	if !strings.HasPrefix(t, "[") || !strings.HasSuffix(t, "]") {
		return "", false
	}
	return strings.TrimSpace(strings.Trim(t, "[]")), true
}

// SetTOMLValue replaces `key = …` in the table [table] (single-line
// values only) or appends the line at the end of the table. If the table is missing,
// it is created before the first array table ([[…]]) or at the end. Comments
// and all other lines remain unchanged.
func SetTOMLValue(text, table, key, value string) (string, error) {
	nl := strings.HasSuffix(text, "\n")
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if text == "" {
		lines = nil
	}
	start, end := -1, len(lines)
	for i, l := range lines {
		name, ok := tomlHeader(l)
		if !ok {
			continue
		}
		if start >= 0 {
			end = i
			break
		}
		if name == table && !strings.HasPrefix(strings.TrimSpace(l), "[[") {
			start = i
		}
	}
	line := key + " = " + value
	if start < 0 {
		// insert before the first [[…]] table, otherwise at the end
		at := len(lines)
		for i, l := range lines {
			if strings.HasPrefix(strings.TrimSpace(l), "[[") {
				at = i
				break
			}
		}
		block := []string{"[" + table + "]", line, ""}
		if at > 0 && strings.TrimSpace(lines[at-1]) != "" {
			block = append([]string{""}, block...)
		}
		out := append(append(append([]string{}, lines[:at]...), block...), lines[at:]...)
		return strings.Join(out, "\n") + "\n", nil
	}
	for i := start + 1; i < end; i++ {
		m := tomlKeyRe.FindStringSubmatch(lines[i])
		if m == nil || m[1] != key {
			continue
		}
		rest := lines[i][strings.Index(lines[i], "=")+1:]
		if strings.Contains(rest, `"""`) || strings.Contains(rest, `'''`) || strings.Count(rest, "[") != strings.Count(rest, "]") {
			return "", fmt.Errorf("%s.%s spans several lines – edit the file by hand", table, key)
		}
		lines[i] = line
		out := strings.Join(lines, "\n")
		if nl {
			out += "\n"
		}
		return out, nil
	}
	insert := end
	for insert > start+1 && strings.TrimSpace(lines[insert-1]) == "" {
		insert--
	}
	out := append(append(append([]string{}, lines[:insert]...), line), lines[insert:]...)
	s := strings.Join(out, "\n")
	if nl || text == "" {
		s += "\n"
	}
	return s, nil
}

// ValidTitle: device name for portal and mails (1–40 characters, no
// control characters).
func ValidTitle(t string) bool {
	if t != strings.TrimSpace(t) || t == "" || utf8.RuneCountInString(t) > 40 || !utf8.ValidString(t) {
		return false
	}
	for _, r := range t {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// ---------------- Maintenance window (unattended-upgrades) ----------------

// RestartFile: own apt file for the maintenance window; it sorts late and therefore wins.
const RestartFile = "/etc/apt/apt.conf.d/53ananas-neustart"

var (
	hhmmRe        = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
	rebootTimeRe  = regexp.MustCompile(`(?m)^\s*Unattended-Upgrade::Automatic-Reboot-Time\s+"([^"]*)"\s*;`)
	rebootOnRe    = regexp.MustCompile(`(?m)^\s*Unattended-Upgrade::Automatic-Reboot\s+"([^"]*)"\s*;`)
	rebootTimeSet = regexp.MustCompile(`(?m)^(\s*Unattended-Upgrade::Automatic-Reboot-Time\s+)"([^"]*)"\s*;`)
)

// ValidAt: HH:MM.
func ValidAt(s string) bool { return hhmmRe.MatchString(s) }

// RestartText returns the new content of the own file (alt "" = new).
func RestartText(alt, hhmm string) string {
	if alt == "" {
		return "// Maintenance window for reboots after updates (nasportal, initial setup)\n" +
			"Unattended-Upgrade::Automatic-Reboot \"true\";\n" +
			"Unattended-Upgrade::Automatic-Reboot-WithUsers \"true\";\n" +
			"Unattended-Upgrade::Automatic-Reboot-Time \"" + hhmm + "\";\n"
	}
	if rebootTimeSet.MatchString(alt) {
		return rebootTimeSet.ReplaceAllString(alt, `${1}"`+hhmm+`";`)
	}
	return strings.TrimRight(alt, "\n") + "\nUnattended-Upgrade::Automatic-Reboot-Time \"" + hhmm + "\";\n"
}

// Restart: effective setting across all files in apt.conf.d.
type Restart struct {
	At        string `json:"time"`      // "" = not set (apt default: 02:00 … or immediately)
	Automatic bool   `json:"automatic"` // Automatic-Reboot "true"
	Source    string `json:"source"`    // file that sets the time
	File      string `json:"file"`      // own file
	Present   bool   `json:"present"`   // apt.conf.d present (Debian)
}

// LiesRestart evaluates apt.conf and apt.conf.d (lexically, the last
// entry wins).
func LiesRestart(aptConf, confDir, own string) Restart {
	n := Restart{File: own}
	files := []string{aptConf}
	if ents, err := os.ReadDir(confDir); err == nil {
		n.Present = true
		var names []string
		for _, e := range ents {
			if !e.IsDir() && !strings.HasPrefix(e.Name(), ".") && !strings.HasSuffix(e.Name(), ".dpkg-old") &&
				!strings.HasSuffix(e.Name(), ".dpkg-dist") && !strings.HasSuffix(e.Name(), "~") {
				names = append(names, e.Name())
			}
		}
		sort.Strings(names)
		for _, nm := range names {
			files = append(files, filepath.Join(confDir, nm))
		}
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		s := stripAptComments(string(b))
		if m := rebootTimeRe.FindAllStringSubmatch(s, -1); m != nil {
			n.At, n.Source = m[len(m)-1][1], f
		}
		if m := rebootOnRe.FindAllStringSubmatch(s, -1); m != nil {
			n.Automatic = m[len(m)-1][1] == "true"
		}
	}
	return n
}

func stripAptComments(s string) string {
	var b strings.Builder
	for _, l := range strings.Split(s, "\n") {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "//") || strings.HasPrefix(t, "#") {
			continue
		}
		b.WriteString(l)
		b.WriteByte('\n')
	}
	return b.String()
}

// ---------------- Time zone ----------------

var zoneRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_+-]*(/[A-Za-z0-9_+-]+){0,2}$`)

// ValidZone: name from the tz database that exists as a file under zoneinfo.
func ValidZone(zoneinfo, z string) bool {
	if len(z) > 64 || !zoneRe.MatchString(z) || strings.Contains(z, "..") {
		return false
	}
	st, err := os.Stat(filepath.Join(zoneinfo, z))
	return err == nil && st.Mode().IsRegular()
}

// Timezones: list from `timedatectl list-timezones` or zone1970.tab.
func Timezones(listOut string, zoneinfo string) []string {
	var out []string
	for _, l := range strings.Split(listOut, "\n") {
		l = strings.TrimSpace(l)
		if l != "" && zoneRe.MatchString(l) {
			out = append(out, l)
		}
	}
	if len(out) > 0 {
		return out
	}
	b, err := os.ReadFile(filepath.Join(zoneinfo, "tzdata.zi"))
	if err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			if f := strings.Fields(l); len(f) >= 2 && f[0] == "Z" && strings.Contains(f[1], "/") {
				out = append(out, f[1])
			}
		}
	}
	if len(out) == 0 {
		out = []string{"Europe/Berlin", "Europe/Vienna", "Europe/Zurich", "UTC"}
	}
	sort.Strings(out)
	return out
}

// CurrentZone reads /etc/localtime (symlink to …/zoneinfo/<zone>).
func CurrentZone(localtime string) string {
	t, err := os.Readlink(localtime)
	if err != nil {
		return ""
	}
	if _, z, ok := strings.Cut(t, "zoneinfo/"); ok {
		return z
	}
	return ""
}

// ---------------- Progress of the initial setup ----------------

// Steps of the initial setup in their order.
var Steps = []string{"language", "name", "timezone", "mail", "restart", "certificate", "backup", "done"}

// StepStand: state of a step.
type StepStand struct {
	Status string `json:"status"` // offen, erledigt, uebersprungen
	At     int64  `json:"time,omitempty"`
	User   string `json:"user,omitempty"`
}

// Progress of the initial setup (one file per device).
type Progress struct {
	Steps     map[string]StepStand `json:"steps"`
	Completed int64                `json:"completed,omitempty"`
	Aborted   int64                `json:"aborted,omitempty"`
}

// ValidStep checks the name of a step.
func ValidStep(s string) bool {
	for _, x := range Steps {
		if x == s {
			return true
		}
	}
	return false
}

// Memory keeps the progress in a file (path "" = in memory only).
type Memory struct {
	Path string
	mu   sync.Mutex
	mem  *Progress
}

func leer() Progress {
	f := Progress{Steps: map[string]StepStand{}}
	for _, s := range Steps {
		f.Steps[s] = StepStand{Status: "open"}
	}
	return f
}

// legacySteps and legacyStatus map old German names (stored files, open browser tabs) to current ones.
var legacySteps = map[string]string{"sprache": "language", "zeitzone": "timezone", "neustart": "restart",
	"zertifikat": "certificate", "sicherung": "backup", "fertig": "done"}
var legacyStatus = map[string]string{"offen": "open", "erledigt": "done", "uebersprungen": "skipped"}

// NormStep returns the current name of a step.
func NormStep(s string) string {
	if n, ok := legacySteps[s]; ok {
		return n
	}
	return s
}

// NormStatus returns the current name of a step status.
func NormStatus(s string) string {
	if n, ok := legacyStatus[s]; ok {
		return n
	}
	return s
}

// Lies returns the progress (if the file is missing: everything open).
func (s *Memory) Lies() Progress {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.liesLocked()
}

func (s *Memory) liesLocked() Progress {
	f := leer()
	var stored Progress
	if s.Path == "" {
		if s.mem == nil {
			return f
		}
		stored = *s.mem
	} else {
		b, err := os.ReadFile(s.Path)
		if err != nil || json.Unmarshal(b, &stored) != nil {
			return f
		}
		// file copied from the German-named state of older versions (schritte/abgeschlossen/zeit/nutzer)
		var old struct {
			Steps map[string]struct {
				Status string `json:"status"`
				At     int64  `json:"zeit"`
				User   string `json:"nutzer"`
			} `json:"schritte"`
			Completed int64 `json:"abgeschlossen"`
			Aborted   int64 `json:"abgebrochen"`
		}
		if json.Unmarshal(b, &old) == nil {
			if stored.Steps == nil {
				stored.Steps = map[string]StepStand{}
			}
			for k, v := range old.Steps {
				if _, ok := stored.Steps[k]; !ok {
					stored.Steps[k] = StepStand{Status: v.Status, At: v.At, User: v.User}
				}
			}
			if stored.Completed == 0 {
				stored.Completed = old.Completed
			}
			if stored.Aborted == 0 {
				stored.Aborted = old.Aborted
			}
		}
	}
	for k, v := range stored.Steps {
		k, v.Status = NormStep(k), NormStatus(v.Status)
		if ValidStep(k) && (v.Status == "done" || v.Status == "skipped" || v.Status == "open") {
			f.Steps[k] = v
		}
	}
	f.Completed, f.Aborted = stored.Completed, stored.Aborted
	return f
}

func (s *Memory) writeLocked(f Progress) error {
	if s.Path == "" {
		c := f
		c.Steps = map[string]StepStand{}
		for k, v := range f.Steps {
			c.Steps[k] = v
		}
		s.mem = &c
		return nil
	}
	b, _ := json.MarshalIndent(f, "", "  ")
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o750); err != nil {
		return err
	}
	tmp := s.Path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o640); err != nil {
		return err
	}
	return os.Rename(tmp, s.Path)
}

// Set changes a step. "fertig" (done) completes the setup.
func (s *Memory) Set(step, status, user string, now time.Time) (Progress, error) {
	step, status = NormStep(step), NormStatus(status)
	if !ValidStep(step) {
		return Progress{}, fmt.Errorf("unknown step %q", step)
	}
	switch status {
	case "done", "skipped", "open":
	default:
		return Progress{}, fmt.Errorf("unknown status %q", status)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.liesLocked()
	st := StepStand{Status: status, User: user, At: now.Unix()}
	if status == "open" {
		st = StepStand{Status: "open"}
	}
	f.Steps[step] = st
	if step == "done" {
		if status == "done" {
			f.Completed = now.Unix()
		} else {
			f.Completed = 0
		}
	}
	return f, s.writeLocked(f)
}

// Cancel records that the setup was postponed.
func (s *Memory) Cancel(now time.Time) (Progress, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.liesLocked()
	f.Aborted = now.Unix()
	return f, s.writeLocked(f)
}

// Reset: all steps open again.
func (s *Memory) Reset() (Progress, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := leer()
	return f, s.writeLocked(f)
}
