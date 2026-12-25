// Package autoupdate collects the state of the three kinds of automatic updates for one page of the
// web interface and changes the few settings the owner may change there (docs/admin/auto-updates.md):
//
//   - container and app updates by ananas-appupdate (status file, per-project mode file),
//   - Home Assistant updates by ananas-ha-update (status file, settings file, timer),
//   - Debian security updates by unattended-upgrades (read only).
//
// Every path is joined below Service.Root ("/" on a real device), so tests run in a temporary tree.
// Nothing in here installs or updates anything itself; "run now" only starts the existing systemd
// service or the existing script in check mode.
package autoupdate

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/BurntSushi/toml"

	"nasportal/internal/model"
	"nasportal/internal/services"
	"nasportal/internal/sysexec"
)

// Fixed locations (below Root).
const (
	AppStatusFile   = "/run/ananas/app-update.json"
	AppConfigFile   = "/etc/ananas-appupdate/config.toml"
	AppStateDir     = "/var/lib/ananas-appupdate"
	AppBinary       = "/usr/bin/ananas-appupdate"
	ModesFile       = "modes.json"
	AppTimer        = "ananas-appupdate.timer"
	HAScript        = "/usr/local/sbin/ananas-ha-update"
	HAStatusFile    = "/var/lib/ananas/ha-update/status.json"
	HASettingsFile  = "/etc/ananas/ha-update.json"
	HATimerDropIn   = "/etc/systemd/system/ananas-ha-update.timer.d/zeit.conf"
	HATimer         = "ananas-ha-update.timer"
	HAService       = "ananas-ha-update.service"
	DefaultHATime   = "02:30"
	maxFile         = 1 << 20
	aptListsTimer   = "apt-daily.timer"
	aptUpgradeTimer = "apt-daily-upgrade.timer"
)

// Project modes of ananas-appupdate.
const (
	ModeAuto   = "auto"
	ModeNotify = "notify"
	ModeOff    = "off"
)

var (
	projectRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,63}$`)
	timeRe    = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
)

// ValidProject reports whether name is a project name the helper writes to the mode file.
func ValidProject(name string) bool { return projectRe.MatchString(name) }

// ValidMode reports whether m is one of auto, notify, off.
func ValidMode(m string) bool { return m == ModeAuto || m == ModeNotify || m == ModeOff }

// ValidTime reports whether t is HH:MM between 00:00 and 23:59.
func ValidTime(t string) bool { return timeRe.MatchString(t) }

// ---------------- result types ----------------

// Timer is a systemd timer as far as the page needs it.
type Timer struct {
	Unit     string `json:"unit"`
	Found    bool   `json:"found"`
	Enabled  bool   `json:"enabled"`
	Active   string `json:"active,omitempty"`
	Last     int64  `json:"last,omitempty"`
	Next     int64  `json:"next,omitempty"`
	Calendar string `json:"calendar,omitempty"`
}

// AppService is one pending or applied image of a project.
type AppService struct {
	Service string `json:"service"`
	Image   string `json:"image"`
	Old     string `json:"old,omitempty"`
	New     string `json:"new,omitempty"`
}

// AppProject is one project of ananas-appupdate. Mode is what applies from the next run (the mode
// file wins over the status of the last run); LastRunMode is what the last run used.
type AppProject struct {
	Name        string       `json:"name"`
	Mode        string       `json:"mode"`
	LastRunMode string       `json:"last_run_mode"`
	Source      string       `json:"source"` // catalog | config
	Result      string       `json:"result"` // current | updated | notify_only | rolled_back | error | off | idle
	Text        string       `json:"text,omitempty"`
	Services    []AppService `json:"services,omitempty"`
}

// Apps is the container and app part.
type Apps struct {
	Available bool         `json:"available"`
	Error     string       `json:"error,omitempty"`
	AsOf      int64        `json:"as_of,omitempty"`
	Running   bool         `json:"running"`
	Projects  []AppProject `json:"projects"`
	Timer     Timer        `json:"timer"`
}

// HASettings are the parts of Home Assistant that may be updated at night.
type HASettings struct {
	Apps       bool   `json:"apps"`
	Supervisor bool   `json:"supervisor"`
	Core       bool   `json:"core"`
	OS         bool   `json:"os"`
	Time       string `json:"time,omitempty"` // HH:MM, only set by the helper
	Enabled    bool   `json:"enabled"`        // the timer is switched on (only used as input of the operation)
}

// HAItem is one outdated component.
type HAItem struct {
	Kind string `json:"kind"` // addon | supervisor | core | os
	Name string `json:"name"`
	From string `json:"from"`
	To   string `json:"to"`
}

// HAStep is one step of a run.
type HAStep struct {
	Step    string `json:"step"`
	Name    string `json:"name,omitempty"`
	From    string `json:"from,omitempty"`
	To      string `json:"to,omitempty"`
	OK      bool   `json:"ok"`
	Error   string `json:"error,omitempty"`
	Message string `json:"message,omitempty"`
}

// HAPrevious is the last real run, kept when a check overwrote the status file.
type HAPrevious struct {
	Time     int64  `json:"time"`
	Finished int64  `json:"finished,omitempty"`
	Result   string `json:"result"`
	Error    string `json:"error,omitempty"`
	Backup   string `json:"backup,omitempty"`
}

// HAStatus is /var/lib/ananas/ha-update/status.json.
type HAStatus struct {
	Time       int64       `json:"time"`
	Finished   int64       `json:"finished,omitempty"`
	CheckOnly  bool        `json:"check_only"`
	Pending    []HAItem    `json:"pending"`
	Skipped    []HAItem    `json:"skipped,omitempty"`
	Backup     string      `json:"backup,omitempty"`
	BackupSlug string      `json:"backup_slug,omitempty"`
	Steps      []HAStep    `json:"steps"`
	Result     string      `json:"result"` // current | updated | failed | rolled_back | failed_rollback_failed | check | running
	Error      string      `json:"error,omitempty"`
	Previous   *HAPrevious `json:"previous,omitempty"`
}

// HA is the Home Assistant part.
type HA struct {
	Available bool       `json:"available"`
	Settings  HASettings `json:"settings"`
	Timer     Timer      `json:"timer"`
	Time      string     `json:"time"` // HH:MM of the nightly run
	Running   bool       `json:"running"`
	Status    *HAStatus  `json:"status,omitempty"`
	Error     string     `json:"error,omitempty"`
}

// System is the read-only view of unattended-upgrades.
type System struct {
	Available      bool     `json:"available"`
	Interval       string   `json:"interval"`    // hourly | scheduled | off
	Security       bool     `json:"security"`    // security origins are allowed
	Origins        []string `json:"origins"`     // allowed origins, short
	AutoReboot     bool     `json:"auto_reboot"` // reboot when needed
	RebootTime     string   `json:"reboot_time"` // HH:MM
	RebootWithUser bool     `json:"reboot_with_users"`
	Lists          Timer    `json:"lists_timer"`
	Upgrade        Timer    `json:"upgrade_timer"`
}

// Status is everything the page shows.
type Status struct {
	CheckedAt int64  `json:"checked_at"`
	Apps      Apps   `json:"apps"`
	HA        HA     `json:"ha"`
	System    System `json:"system"`
}

// ---------------- service ----------------

// Service reads and writes below Root.
type Service struct {
	Root string
	Run  sysexec.Cmd
	Now  func() time.Time

	mu sync.Mutex // serialises writes
}

func (s *Service) path(p string) string {
	root := s.Root
	if root == "" {
		root = "/"
	}
	return filepath.Join(root, p)
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) run(ctx context.Context, name string, args ...string) (string, error) {
	run := s.Run
	if run == nil {
		run = sysexec.Run
	}
	return run(ctx, "", name, args...)
}

func readLimited(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxFile {
		return nil, model.Errorf(model.KindInvalid, "%s is larger than 1 MiB", filepath.Base(path))
	}
	return b, nil
}

// writeAtomic writes data to a temporary file next to path, then renames it over path (mode 0644).
// The owner is the one of the writing process: root in the helper.
func writeAtomic(path string, data []byte, dirMode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".new-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	_, err = f.Write(data)
	if err == nil {
		err = f.Chmod(0o644)
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ---------------- timers ----------------

var calendarRe = regexp.MustCompile(`OnCalendar=([^;}]+?)\s*(?:;|\})`)

// ParseTimerShow turns `systemctl show --timestamp=unix` output of a timer into a Timer.
func ParseTimerShow(unit, out string) Timer {
	ti := services.ParseTimer(unit, out)
	t := Timer{Unit: unit, Found: ti.Found, Active: ti.Active, Last: ti.Last, Next: ti.Next}
	for _, line := range strings.Split(out, "\n") {
		if v, ok := strings.CutPrefix(line, "UnitFileState="); ok {
			t.Enabled = v == "enabled" || v == "enabled-runtime" || v == "static"
		}
		if v, ok := strings.CutPrefix(line, "TimersCalendar="); ok {
			if m := calendarRe.FindStringSubmatch(v); m != nil {
				t.Calendar = strings.TrimSpace(m[1])
			}
		}
	}
	return t
}

func (s *Service) timer(ctx context.Context, unit string) Timer {
	out, err := s.run(ctx, "systemctl", "show", "--no-pager", "--timestamp=unix", "-p",
		"LoadState,ActiveState,UnitFileState,LastTriggerUSec,NextElapseUSecRealtime,TimersCalendar", "--", unit)
	if err != nil {
		return Timer{Unit: unit}
	}
	return ParseTimerShow(unit, out)
}

// ---------------- apps (ananas-appupdate) ----------------

type appStatusFile struct {
	AsOf     int64 `json:"as_of"`
	Running  bool  `json:"running"`
	Projects []struct {
		Name     string       `json:"name"`
		Mode     string       `json:"mode"`
		Source   string       `json:"source"`
		Result   string       `json:"result"`
		Text     string       `json:"text"`
		Services []AppService `json:"services"`
	} `json:"projects"`
}

// ParseAppStatus reads the status file of ananas-appupdate (as_of, running, projects).
func ParseAppStatus(data []byte) (Apps, error) {
	var f appStatusFile
	if err := json.Unmarshal(data, &f); err != nil {
		return Apps{}, err
	}
	a := Apps{Available: true, AsOf: f.AsOf, Running: f.Running, Projects: []AppProject{}}
	for _, p := range f.Projects {
		if !ValidProject(p.Name) {
			continue
		}
		ap := AppProject{Name: p.Name, Mode: p.Mode, LastRunMode: p.Mode, Source: p.Source, Result: p.Result, Text: p.Text, Services: p.Services}
		if !ValidMode(ap.Mode) {
			ap.Mode, ap.LastRunMode = legacyMode(ap.Mode), legacyMode(ap.LastRunMode)
		}
		a.Projects = append(a.Projects, ap)
	}
	sort.SliceStable(a.Projects, func(i, j int) bool { return a.Projects[i].Name < a.Projects[j].Name })
	return a, nil
}

// legacyMode maps the old German values; anything else becomes "auto" (its default).
func legacyMode(m string) string {
	switch m {
	case "melden":
		return ModeNotify
	case "aus":
		return ModeOff
	}
	return ModeAuto
}

type appConfigFile struct {
	StateDir      string `toml:"state_dir"`
	StatusFile    string `toml:"status_file"`
	OldStateDir   string `toml:"zustand_ordner"`
	OldStatusFile string `toml:"statusdatei"`
}

// appPaths returns the status file and the state directory (absolute, from the configuration of
// ananas-appupdate when it names them).
func (s *Service) appPaths() (status, stateDir string) {
	status, stateDir = AppStatusFile, AppStateDir
	b, err := readLimited(s.path(AppConfigFile))
	if err != nil {
		return
	}
	var c appConfigFile
	if _, err := toml.Decode(string(b), &c); err != nil {
		return
	}
	pick := func(cur string, vals ...string) string {
		for _, v := range vals {
			if v != "" && filepath.IsAbs(v) && filepath.Clean(v) != "/" {
				return filepath.Clean(v)
			}
		}
		return cur
	}
	return pick(status, c.StatusFile, c.OldStatusFile), pick(stateDir, c.StateDir, c.OldStateDir)
}

// ReadModes reads <state_dir>/modes.json, the same way ananas-appupdate does: unknown values and
// names are dropped.
func ReadModes(data []byte) map[string]string {
	var raw map[string]string
	if json.Unmarshal(data, &raw) != nil {
		return map[string]string{}
	}
	out := map[string]string{}
	for k, v := range raw {
		if v = normalizeMode(v); ValidMode(v) && ValidProject(k) {
			out[k] = v
		}
	}
	return out
}

func normalizeMode(m string) string {
	switch m {
	case "melden":
		return ModeNotify
	case "aus":
		return ModeOff
	}
	return m
}

func (s *Service) appsStatus(ctx context.Context) Apps {
	statusFile, stateDir := s.appPaths()
	a := Apps{Projects: []AppProject{}}
	_, binErr := os.Stat(s.path(AppBinary))
	data, err := readLimited(s.path(statusFile))
	switch {
	case err == nil:
		if p, perr := ParseAppStatus(data); perr != nil {
			a.Available, a.Error = true, "the status file cannot be read: "+perr.Error()
		} else {
			a = p
		}
	case binErr == nil:
		a.Available = true // installed, no run yet
	default:
		return a
	}
	if mb, err := readLimited(filepath.Join(s.path(stateDir), ModesFile)); err == nil {
		modes := ReadModes(mb)
		for i := range a.Projects {
			if m, ok := modes[a.Projects[i].Name]; ok {
				a.Projects[i].Mode = m
			}
		}
	}
	a.Timer = s.timer(ctx, AppTimer)
	return a
}

// SetAppMode writes the mode of one project into <state_dir>/modes.json (atomically). Only projects
// that appear in the status file of ananas-appupdate are accepted; entries of other projects stay.
func (s *Service) SetAppMode(_ context.Context, name, mode string) error {
	if !ValidProject(name) {
		return model.Errorf(model.KindInvalid, "invalid project name")
	}
	if !ValidMode(mode) {
		return model.Errorf(model.KindInvalid, "mode must be auto, notify or off")
	}
	statusFile, stateDir := s.appPaths()
	data, err := readLimited(s.path(statusFile))
	if err != nil {
		return model.Errorf(model.KindUnavailable, "ananas-appupdate has not written its status yet")
	}
	st, err := ParseAppStatus(data)
	if err != nil {
		return model.Errorf(model.KindUnavailable, "the status file of ananas-appupdate cannot be read")
	}
	known := false
	for _, p := range st.Projects {
		if p.Name == name {
			known = true
		}
	}
	if !known {
		return model.Errorf(model.KindInvalid, "unknown project %q", name)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	file := filepath.Join(s.path(stateDir), ModesFile)
	modes := map[string]string{}
	if b, err := readLimited(file); err == nil {
		modes = ReadModes(b)
	}
	modes[name] = mode
	out, err := json.MarshalIndent(modes, "", "  ") // map keys are sorted
	if err != nil {
		return err
	}
	return writeAtomic(file, append(out, '\n'), 0o700)
}

// ---------------- Home Assistant ----------------

// ParseHAStatus reads status.json of ananas-ha-update. Missing lists become empty ones.
func ParseHAStatus(data []byte) (HAStatus, error) {
	var st HAStatus
	if err := json.Unmarshal(data, &st); err != nil {
		return HAStatus{}, err
	}
	if st.Pending == nil {
		st.Pending = []HAItem{}
	}
	if st.Steps == nil {
		st.Steps = []HAStep{}
	}
	return st, nil
}

// ParseHASettings reads /etc/ananas/ha-update.json. A missing or broken file or key means true (the script does the same).
func ParseHASettings(data []byte) HASettings {
	set := HASettings{Apps: true, Supervisor: true, Core: true, OS: true}
	var raw struct {
		Apps       *bool  `json:"apps"`
		Supervisor *bool  `json:"supervisor"`
		Core       *bool  `json:"core"`
		OS         *bool  `json:"os"`
		Time       string `json:"time"`
	}
	if json.Unmarshal(data, &raw) != nil {
		return set
	}
	for p, v := range map[*bool]*bool{&set.Apps: raw.Apps, &set.Supervisor: raw.Supervisor, &set.Core: raw.Core, &set.OS: raw.OS} {
		if v != nil {
			*p = *v
		}
	}
	if ValidTime(raw.Time) {
		set.Time = raw.Time
	}
	return set
}

var dropInTimeRe = regexp.MustCompile(`(?m)^OnCalendar=\*-\*-\* ([0-9]{2}:[0-9]{2})(?::00)?\s*$`)

func (s *Service) haStatus(ctx context.Context) HA {
	h := HA{Settings: ParseHASettings(nil), Time: DefaultHATime}
	if _, err := os.Stat(s.path(HAScript)); err != nil {
		return h
	}
	h.Available = true
	if b, err := readLimited(s.path(HASettingsFile)); err == nil {
		h.Settings = ParseHASettings(b)
	}
	h.Timer = s.timer(ctx, HATimer)
	h.Settings.Enabled = h.Timer.Enabled
	// time of the run: drop-in, else the calendar of the timer
	if b, err := readLimited(s.path(HATimerDropIn)); err == nil {
		if m := dropInTimeRe.FindSubmatch(b); m != nil {
			h.Time = string(m[1])
		}
	} else if m := regexp.MustCompile(`^\*-\*-\* ([0-9]{2}:[0-9]{2}):00$`).FindStringSubmatch(h.Timer.Calendar); m != nil {
		h.Time = m[1]
	}
	h.Settings.Time = h.Time
	h.Running = s.haRunning(ctx)
	if b, err := readLimited(s.path(HAStatusFile)); err == nil {
		if st, perr := ParseHAStatus(b); perr != nil {
			h.Error = "the status file cannot be read: " + perr.Error()
		} else {
			h.Status = &st
		}
	}
	return h
}

// SetHASettings stores the parts to update (/etc/ananas/ha-update.json, atomic), the time of the
// nightly run (timer drop-in) and switches the timer on or off.
func (s *Service) SetHASettings(ctx context.Context, in HASettings) error {
	if _, err := os.Stat(s.path(HAScript)); err != nil {
		return model.Errorf(model.KindUnavailable, "Home Assistant updates are not installed on this device")
	}
	if in.Time == "" {
		in.Time = DefaultHATime
	}
	if !ValidTime(in.Time) {
		return model.Errorf(model.KindInvalid, "time must be HH:MM from 00:00 to 23:59")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	body, _ := json.MarshalIndent(map[string]any{"apps": in.Apps, "supervisor": in.Supervisor, "core": in.Core, "os": in.OS, "time": in.Time}, "", "  ")
	if err := writeAtomic(s.path(HASettingsFile), append(body, '\n'), 0o755); err != nil {
		return err
	}
	dropIn := "# written by the web interface (automatic updates); remove this file for the default time\n" +
		"[Timer]\nOnCalendar=\nOnCalendar=*-*-* " + in.Time + "\n"
	old, _ := readLimited(s.path(HATimerDropIn))
	changedTime := string(old) != dropIn
	if changedTime {
		if err := writeAtomic(s.path(HATimerDropIn), []byte(dropIn), 0o755); err != nil {
			return err
		}
		if _, err := s.run(ctx, "systemctl", "daemon-reload"); err != nil {
			return err
		}
	}
	if in.Enabled {
		if _, err := s.run(ctx, "systemctl", "enable", "--now", "--", HATimer); err != nil {
			return err
		}
		if changedTime {
			// a running timer keeps its old schedule until it is restarted
			_, _ = s.run(ctx, "systemctl", "restart", "--", HATimer)
		}
	} else if _, err := s.run(ctx, "systemctl", "disable", "--now", "--", HATimer); err != nil {
		return err
	}
	return nil
}

// HAUpdateNowArgv is the command of the "check now" job: the script's own read-only mode.
func HAUpdateNowArgv() []string { return []string{HAScript, "--check"} }

// StartHAUpdate starts the same service as the timer (no waiting). It refuses while a run is active.
func (s *Service) StartHAUpdate(ctx context.Context) error {
	if _, err := os.Stat(s.path(HAScript)); err != nil {
		return model.Errorf(model.KindUnavailable, "Home Assistant updates are not installed on this device")
	}
	if s.haRunning(ctx) {
		return model.Errorf(model.KindBusy, "an update run is already in progress")
	}
	_, err := s.run(ctx, "systemctl", "start", "--no-block", "--", HAService)
	return err
}

// haRunning: is-active exits non-zero for "inactive", the word is on stdout in any case.
func (s *Service) haRunning(ctx context.Context) bool {
	out, _ := s.run(ctx, "systemctl", "is-active", "--", HAService)
	out = strings.TrimSpace(out)
	return out == "active" || out == "activating"
}

// HAAvailable reports whether the script exists.
func (s *Service) HAAvailable() bool {
	_, err := os.Stat(s.path(HAScript))
	return err == nil
}

// ---------------- Debian ----------------

var aptLineRe = regexp.MustCompile(`^(\S+?)(::)?\s+"(.*)";$`)

// ParseAptConfig reads `apt-config dump` for the unattended-upgrades settings.
func ParseAptConfig(out string) System {
	sys := System{Available: true, Interval: "off", Origins: []string{}, RebootTime: "02:00"}
	periodic := ""
	for _, line := range strings.Split(out, "\n") {
		m := aptLineRe.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		key, val := m[1], m[3]
		switch key {
		case "APT::Periodic::Unattended-Upgrade":
			periodic = val
		case "Unattended-Upgrade::Automatic-Reboot":
			sys.AutoReboot = val == "true"
		case "Unattended-Upgrade::Automatic-Reboot-WithUsers":
			sys.RebootWithUser = val == "true"
		case "Unattended-Upgrade::Automatic-Reboot-Time":
			if ValidTime(val) {
				sys.RebootTime = val
			}
		case "Unattended-Upgrade::Origins-Pattern":
			if val == "" {
				continue
			}
			if strings.Contains(strings.ToLower(val), "security") {
				sys.Security = true
			}
			if o := shortOrigin(val); o != "" && !contains(sys.Origins, o) {
				sys.Origins = append(sys.Origins, o)
			}
		}
	}
	if periodic != "" && periodic != "0" {
		sys.Interval = "scheduled" // refined by the timer calendar in systemStatus
	}
	return sys
}

// shortOrigin makes "origin=Debian,codename=${distro_codename}-security,label=Debian-Security" readable
// ("Debian security"); a pattern without origin or site gives "".
func shortOrigin(p string) string {
	kv := map[string]string{}
	for _, part := range strings.Split(p, ",") {
		if k, v, ok := strings.Cut(part, "="); ok {
			kv[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	name := kv["origin"]
	if name == "" {
		name = kv["site"]
	}
	if name == "" {
		return ""
	}
	switch {
	case strings.Contains(strings.ToLower(kv["codename"]+kv["label"]), "security"):
		name += " security"
	case strings.HasSuffix(kv["codename"], "-updates"):
		name += " updates"
	}
	return name
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func (s *Service) systemStatus(ctx context.Context) System {
	out, err := s.run(ctx, "apt-config", "dump")
	if err != nil {
		return System{Origins: []string{}, Interval: "off"}
	}
	sys := ParseAptConfig(out)
	sys.Lists = s.timer(ctx, aptListsTimer)
	sys.Upgrade = s.timer(ctx, aptUpgradeTimer)
	if sys.Interval != "off" {
		sys.Interval = intervalOf(sys.Upgrade.Calendar)
	}
	return sys
}

// intervalOf names the run frequency of apt-daily-upgrade.timer: hourly, or scheduled (see the calendar).
func intervalOf(calendar string) string {
	switch strings.TrimSpace(calendar) {
	case "hourly", "*-*-* *:00:00":
		return "hourly"
	}
	return "scheduled"
}

// ---------------- status ----------------

// Status collects the page.
func (s *Service) Status(ctx context.Context) Status {
	return Status{CheckedAt: s.now().Unix(), Apps: s.appsStatus(ctx), HA: s.haStatus(ctx), System: s.systemStatus(ctx)}
}
