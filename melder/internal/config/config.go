// Package config loads /etc/nasmelder/config.toml. Unknown keys are an error,
// so typos do not silently disable a check.
package config

import (
	_ "embed"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"nasmelder/internal/model"
)

// DefaultPath is the configuration file used when --config is not given.
const DefaultPath = "/etc/nasmelder/config.toml"

// Example is the commented example configuration (`nasmelder example-config`).
// It must decode to exactly Defaults(); a test enforces this.
//
//go:embed example.toml
var Example string

type Config struct {
	Hostname     string   `toml:"hostname"`
	Interval     Duration `toml:"interval"`
	CheckTimeout Duration `toml:"check_timeout"`
	StateFile    string   `toml:"state_file"`
	StatusFile   string   `toml:"status_file"`
	Isolate      []string `toml:"isolate"`

	Notify Notify `toml:"notify"`
	Ntfy   Ntfy   `toml:"ntfy"`
	Mail   Mail   `toml:"mail"`
	// Webhook posts a JSON document to a URL; Syslog writes to the system log.
	Webhook Webhook `toml:"webhook"`
	Syslog  Syslog  `toml:"syslog"`
	Checks  Checks  `toml:"checks"`
}

type Notify struct {
	MinLevel      model.Level `toml:"min_level"`
	Remind        Duration    `toml:"remind"`
	ResolveDelay  Duration    `toml:"resolve_delay"`
	WarnDelay     Duration    `toml:"warn_delay"`
	CriticalDelay Duration    `toml:"critical_delay"`
	QuietHours    ClockRange  `toml:"quiet_hours"`
	DailyReport   Clock       `toml:"daily_report"`
}

type Ntfy struct {
	Enabled   bool       `toml:"enabled"`
	URL       string     `toml:"url"`
	Topic     string     `toml:"topic"`
	TokenFile string     `toml:"token_file"`
	Tags      []string   `toml:"tags"`
	Click     string     `toml:"click"`
	Timeout   Duration   `toml:"timeout"`
	Priority  Priorities `toml:"priority"`
}

// Priorities maps levels to ntfy priorities (1 = min … 5 = urgent).
type Priorities struct {
	OK       int `toml:"ok"`
	Info     int `toml:"info"`
	Warn     int `toml:"warn"`
	Critical int `toml:"critical"`
}

// For returns the priority for a level.
func (p Priorities) For(l model.Level) int {
	switch l {
	case model.Critical:
		return p.Critical
	case model.Warn:
		return p.Warn
	case model.Info:
		return p.Info
	}
	return p.OK
}

type Mail struct {
	Enabled      bool     `toml:"enabled"`
	Host         string   `toml:"host"`
	Port         int      `toml:"port"`
	Security     string   `toml:"security"` // "" (from port), starttls, tls, none
	Username     string   `toml:"username"`
	PasswordFile string   `toml:"password_file"`
	From         string   `toml:"from"`
	To           []string `toml:"to"`
	Timeout      Duration `toml:"timeout"`
	// Link to the web interface, shown at the end of every mail ("" = none).
	Link string `toml:"link"`
}

// Webhook is the generic JSON notification channel.
type Webhook struct {
	Enabled bool `toml:"enabled"`
	// URL: https anywhere, http only for hosts in the local network
	// (private/loopback addresses, single-label names, .local/.lan/.home.arpa).
	URL string `toml:"url"`
	// TokenFile holds a bearer token (mode 600); empty = no Authorization header.
	TokenFile string   `toml:"token_file"`
	Timeout   Duration `toml:"timeout"`
	// Retries is the number of repeated attempts after a failure (0-5).
	Retries int `toml:"retries"`
}

// Syslog writes messages to the system log (journald reads /dev/log and
// keeps the priority) or to a remote syslog server.
type Syslog struct {
	Enabled bool `toml:"enabled"`
	// Network is "" (local socket), "udp" or "tcp"; Address is host:port then.
	Network  string `toml:"network"`
	Address  string `toml:"address"`
	Tag      string `toml:"tag"`
	Facility string `toml:"facility"`
}

// SyslogFacilities are the accepted facility names.
var SyslogFacilities = []string{"kern", "user", "mail", "daemon", "auth", "syslog", "lpr", "news", "uucp", "cron", "authpriv", "ftp",
	"local0", "local1", "local2", "local3", "local4", "local5", "local6", "local7"}

// ValidateWebhookURL accepts https, or http for hosts in the local network.
// Credentials in the URL are refused (use token_file).
func ValidateWebhookURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Hostname() == "" {
		return errors.New("webhook.url is not a valid URL")
	}
	if u.User != nil {
		return errors.New("webhook.url must not contain credentials (use token_file)")
	}
	switch u.Scheme {
	case "https":
		return nil
	case "http":
		if localHost(u.Hostname()) {
			return nil
		}
		return errors.New("webhook.url: http is only allowed on the local network (private address or name without dot, .local, .lan, .home.arpa), otherwise use https")
	}
	return errors.New("webhook.url must start with https:// (or http:// on the LAN)")
}

func localHost(h string) bool {
	if ip, err := netip.ParseAddr(h); err == nil {
		ip = ip.Unmap()
		return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
	}
	h = strings.ToLower(strings.TrimSuffix(h, "."))
	return !strings.Contains(h, ".") || strings.HasSuffix(h, ".local") || strings.HasSuffix(h, ".lan") ||
		strings.HasSuffix(h, ".home.arpa") || strings.HasSuffix(h, ".localhost")
}

// TLSMode resolves Security: 465 means implicit TLS, everything else STARTTLS.
func (m Mail) TLSMode() string {
	if m.Security != "" {
		return m.Security
	}
	if m.Port == 465 {
		return "tls"
	}
	return "starttls"
}

type Checks struct {
	Smart      Smart      `toml:"smart"`
	Filesystem Filesystem `toml:"filesystem"`
	Btrfs      Btrfs      `toml:"btrfs"`
	Systemd    Systemd    `toml:"systemd"`
	Snapshots  Snapshots  `toml:"snapshots"`
	Hardware   Hardware   `toml:"hardware"`
	Updates    Updates    `toml:"updates"`
	Docker     Docker     `toml:"docker"`
	VMs        VMs        `toml:"vms"`
	Logins     Logins     `toml:"logins"`
	Certs      Certs      `toml:"certificates"`
	Backup     Backup     `toml:"backup"`
	// RestoreTest reads the result of ananas-restore-test.
	RestoreTest RestoreTest `toml:"restore_test"`
	// AppDump reads the result of ananas-app-dump.
	AppDump AppDump `toml:"app_dump"`
	// PortForwards reads the status file of the portal's port forward manager.
	PortForwards PortForwards `toml:"port_forwards"`
	// ClientBackup reads the status file of the portal's PC backup.
	ClientBackup ClientBackup `toml:"client_backup"`
	// HAUpdate reads the result of the nightly Home Assistant update (ananas-ha-update).
	HAUpdate HAUpdate `toml:"ha_update"`
	// Raid reads the status file of the portal's storage assistant.
	Raid Raid `toml:"raid"`
	// Quotas reads the status file of the portal's share quotas.
	Quotas Quotas `toml:"quotas"`
	// Power reads the status file of the portal's energy control centre (hints only).
	Power Power `toml:"power"`
	Start Start `toml:"start"`
}

// AppDump: result file of the app dump step before the Kopia run.
type AppDump struct {
	Enabled bool   `toml:"enabled"`
	File    string `toml:"file"`
	// MaxAge: a result older than this, with apps installed, is a warning.
	MaxAge Duration `toml:"max_age"`
}

// PortForwards: status file written by the portal (port forward manager).
type PortForwards struct {
	Enabled bool   `toml:"enabled"`
	File    string `toml:"file"`
	// MaxAge: an older status file means the portal no longer runs (warning).
	MaxAge Duration `toml:"max_age"`
}

// Raid: status file written by the portal (storage assistant, RAID1 state).
type Raid struct {
	Enabled bool   `toml:"enabled"`
	File    string `toml:"file"`
	// MaxAge: an older status file means the portal no longer runs (warning).
	MaxAge Duration `toml:"max_age"`
}

// Quotas: status file written by the portal (Btrfs quotas per share).
type Quotas struct {
	Enabled bool     `toml:"enabled"`
	File    string   `toml:"file"`
	MaxAge  Duration `toml:"max_age"`
}

// Power: status file written by the portal (energy control centre).
type Power struct {
	Enabled bool     `toml:"enabled"`
	File    string   `toml:"file"`
	MaxAge  Duration `toml:"max_age"`
}

// ClientBackup: status file written by the portal (PC backup, Kopia server).
type ClientBackup struct {
	Enabled bool   `toml:"enabled"`
	File    string `toml:"file"`
	// MaxAge: an older status file means the portal no longer runs (warning).
	MaxAge Duration `toml:"max_age"`
}

// HAUpdate: status file of ananas-ha-update; without the file nothing is reported.
type HAUpdate struct {
	Enabled bool   `toml:"enabled"`
	File    string `toml:"file"`
	// MaxAge: no finished run for this long is a warning (the timer runs nightly).
	MaxAge Duration `toml:"max_age"`
}

// RestoreTest: how fresh the weekly restore test of every Kopia job must be.
type RestoreTest struct {
	Enabled bool `toml:"enabled"`
	// MaxAge: no successful test for this long is critical.
	MaxAge Duration `toml:"max_age"`
	// ReportEvery: a successful test is announced (info) at most this often.
	ReportEvery Duration `toml:"report_every"`
}

type Smart struct {
	Enabled           bool     `toml:"enabled"`
	Devices           []string `toml:"devices"`
	Exclude           []string `toml:"exclude"`
	TempWarn          float64  `toml:"temp_warn"`
	TempCrit          float64  `toml:"temp_crit"`
	WearWarn          float64  `toml:"wear_warn"`
	WearCrit          float64  `toml:"wear_crit"`
	ReallocatedWarn   int64    `toml:"reallocated_warn"`
	ReallocatedCrit   int64    `toml:"reallocated_crit"`
	PendingWarn       int64    `toml:"pending_warn"`
	PendingCrit       int64    `toml:"pending_crit"`
	UncorrectableWarn int64    `toml:"uncorrectable_warn"`
	UncorrectableCrit int64    `toml:"uncorrectable_crit"`
}

type Filesystem struct {
	Enabled bool     `toml:"enabled"`
	Mounts  []string `toml:"mounts"`
	Warn    float64  `toml:"warn"`
	Crit    float64  `toml:"crit"`
}

type Btrfs struct {
	Enabled     bool     `toml:"enabled"`
	Mounts      []string `toml:"mounts"`
	ScrubMaxAge Duration `toml:"scrub_max_age"`
}

type Systemd struct {
	Enabled      bool     `toml:"enabled"`
	MustRun      []string `toml:"must_run"`
	IgnoreFailed []string `toml:"ignore_failed"`
}

type Snapshots struct {
	Enabled bool     `toml:"enabled"`
	Dir     string   `toml:"dir"`
	MaxAge  Duration `toml:"max_age"`
	Ignore  []string `toml:"ignore"`
}

type Hardware struct {
	Enabled   bool     `toml:"enabled"`
	StateFile string   `toml:"state_file"`
	MaxAge    Duration `toml:"max_age"`
	CPUWarn   float64  `toml:"cpu_warn"`
	CPUCrit   float64  `toml:"cpu_crit"`
	DiskWarn  float64  `toml:"disk_warn"`
	DiskCrit  float64  `toml:"disk_crit"`
}

type Updates struct {
	Enabled         bool     `toml:"enabled"`
	Interval        Duration `toml:"interval"`
	SecurityGrace   Duration `toml:"security_grace"`
	RebootWarnAfter Duration `toml:"reboot_warn_after"`
	ListsMaxAge     Duration `toml:"lists_max_age"`
}

type Docker struct {
	Enabled  bool     `toml:"enabled"`
	Socket   string   `toml:"socket"`
	Expected []string `toml:"expected"`
	Ignore   []string `toml:"ignore"`
	// RestartStuck lets the service start containers that should run but are
	// stuck (created, crashed): at most three times a day.
	RestartStuck bool `toml:"restart_stuck"`
}

type VMs struct {
	Enabled  bool     `toml:"enabled"`
	URI      string   `toml:"uri"`
	Expected []string `toml:"expected"`
}

type Logins struct {
	Enabled           bool     `toml:"enabled"`
	Window            Duration `toml:"window"`
	Threshold         int      `toml:"threshold"`
	CriticalThreshold int      `toml:"critical_threshold"`
	Sources           []string `toml:"sources"`
	IgnoreIPs         []string `toml:"ignore_ips"`
}

type Certs struct {
	Enabled  bool     `toml:"enabled"`
	Files    []string `toml:"files"`
	WarnDays int      `toml:"warn_days"`
	CritDays int      `toml:"crit_days"`
}

type Backup struct {
	Enabled bool         `toml:"enabled"`
	Paths   []BackupPath `toml:"path"`
}

// BackupPath: Path must have been modified within MaxAge.
type BackupPath struct {
	Name   string   `toml:"name"`
	Path   string   `toml:"path"`
	MaxAge Duration `toml:"max_age"`
	Newest bool     `toml:"newest"` // use the newest entry of a directory
	// Unit is the systemd unit of the backup job (e.g. kopia-nach-nas1.service).
	// While it runs, a missing or old stamp is only "info" (first run of a
	// large backup takes days); after MaxAge + 3 days the level applies anyway.
	Unit  string      `toml:"unit"`
	Level model.Level `toml:"level"`
	// Unusual change volume (Kopia jobs only): alarm when the data new or
	// changed (or vanished) in the last 24 h is more than ChangeFactor
	// times what was usual in such a period over the last 30 days and at
	// least ChangeFloorGB. Defaults 3 and 5; ChangeOff turns it off.
	ChangeFactor  float64 `toml:"change_factor"`
	ChangeFloorGB float64 `toml:"change_floor_gb"`
	ChangeOff     bool    `toml:"change_off"`
}

// Start reports a previous run that ended without a clean shutdown (power
// loss, crash, watchdog), recorded by nasmelder-startmarke.service.
type Start struct {
	Enabled bool `toml:"enabled"`
}

// LoginSources are the journal sources the logins check understands.
var LoginSources = []string{"ssh", "nasportal", "samba"}

// Defaults returns the built-in configuration (identical to example.toml).
func Defaults() Config {
	return Config{
		Interval:     Duration(5 * time.Minute),
		CheckTimeout: Duration(2 * time.Minute),
		StateFile:    "/var/lib/nasmelder/state.json",
		StatusFile:   "/run/nasmelder/state.json",
		Isolate:      []string{"apt-get", "journalctl"},
		Notify: Notify{
			MinLevel:      model.Warn,
			Remind:        Duration(24 * time.Hour),
			ResolveDelay:  Duration(10 * time.Minute),
			WarnDelay:     Duration(2 * time.Hour),
			CriticalDelay: Duration(5 * time.Minute),
			QuietHours:    ClockRange{From: 22 * 60, To: 7 * 60, Set: true},
		},
		Ntfy: Ntfy{
			URL:      "https://ntfy.sh",
			Tags:     []string{"nas"},
			Timeout:  Duration(20 * time.Second),
			Priority: Priorities{OK: 2, Info: 3, Warn: 4, Critical: 5},
		},
		Mail: Mail{
			Port:         587,
			PasswordFile: "/etc/nasmelder/smtp-passwort",
			To:           []string{},
			Timeout:      Duration(30 * time.Second),
		},
		Webhook: Webhook{Timeout: Duration(10 * time.Second), Retries: 2},
		Syslog:  Syslog{Tag: "nasmelder", Facility: "daemon"},
		Checks: Checks{
			Smart: Smart{
				Enabled: true, Devices: []string{}, Exclude: []string{},
				TempWarn: 55, TempCrit: 65, WearWarn: 80, WearCrit: 95,
				ReallocatedWarn: 1, ReallocatedCrit: 100,
				PendingWarn: 1, PendingCrit: 10,
				UncorrectableWarn: 1, UncorrectableCrit: 10,
			},
			Filesystem: Filesystem{Enabled: true, Mounts: []string{"/", "/volume1"}, Warn: 85, Crit: 95},
			Btrfs:      Btrfs{Enabled: true, Mounts: []string{}, ScrubMaxAge: Duration(40 * 24 * time.Hour)},
			Systemd: Systemd{
				Enabled:      true,
				MustRun:      []string{"smbd", "ssh", "docker", "libvirtd", "nginx", "ds218plus-hw"},
				IgnoreFailed: []string{},
			},
			Snapshots: Snapshots{Enabled: true, Dir: "/volume1/.snapshots", MaxAge: Duration(3 * time.Hour), Ignore: []string{}},
			Hardware: Hardware{
				Enabled: true, StateFile: "/run/ds218plus/state.json", MaxAge: Duration(60 * time.Second),
				CPUWarn: 80, CPUCrit: 95, DiskWarn: 55, DiskCrit: 65,
			},
			Updates: Updates{
				Enabled: true, Interval: Duration(6 * time.Hour), SecurityGrace: Duration(24 * time.Hour),
				RebootWarnAfter: Duration(48 * time.Hour), ListsMaxAge: Duration(7 * 24 * time.Hour),
			},
			Docker: Docker{Enabled: true, Socket: "/var/run/docker.sock", Expected: []string{}, Ignore: []string{}, RestartStuck: true},
			VMs:    VMs{Enabled: true, URI: "qemu:///system", Expected: []string{"homeassistant"}},
			Logins: Logins{
				Enabled: true, Window: Duration(time.Hour), Threshold: 10,
				Sources: []string{"ssh", "nasportal", "samba"}, IgnoreIPs: []string{},
			},
			Certs:        Certs{Enabled: true, Files: []string{"/etc/ssl/ha.example.org/rsa-fullchain.pem"}, WarnDays: 21, CritDays: 7},
			Backup:       Backup{Enabled: true, Paths: []BackupPath{}},
			RestoreTest:  RestoreTest{Enabled: true, MaxAge: Duration(14 * 24 * time.Hour), ReportEvery: Duration(7 * 24 * time.Hour)},
			AppDump:      AppDump{Enabled: true, File: "/var/lib/ananas-app-dump/.app-dump.json", MaxAge: Duration(3 * 24 * time.Hour)},
			PortForwards: PortForwards{Enabled: true, File: "/run/ananas/portforwards.json", MaxAge: Duration(15 * time.Minute)},
			ClientBackup: ClientBackup{Enabled: true, File: "/run/ananas/client-backup.json", MaxAge: Duration(45 * time.Minute)},
			HAUpdate:     HAUpdate{Enabled: true, File: "/var/lib/ananas/ha-update/status.json", MaxAge: Duration(4 * 24 * time.Hour)},
			Raid:         Raid{Enabled: true, File: "/run/ananas/storage-raid.json", MaxAge: Duration(15 * time.Minute)},
			Quotas:       Quotas{Enabled: true, File: "/run/ananas/quotas.json", MaxAge: Duration(15 * time.Minute)},
			Power:        Power{Enabled: true, File: "/run/ananas/power.json", MaxAge: Duration(15 * time.Minute)},
			Start:        Start{Enabled: true},
		},
	}
}

// Load reads a configuration file over the defaults and validates it.
func Load(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	cfg, err := Parse(string(data))
	if err != nil {
		return Config{}, fmt.Errorf("%s: %w", path, err)
	}
	return cfg, nil
}

// Parse decodes TOML text over the defaults and validates the result.
func Parse(text string) (Config, error) {
	cfg := Defaults()
	md, err := toml.Decode(text, &cfg)
	if err != nil {
		return Config{}, err
	}
	if und := md.Undecoded(); len(und) > 0 {
		keys := make([]string, len(und))
		for i, k := range und {
			keys[i] = k.String()
		}
		return Config{}, fmt.Errorf("unknown keys: %s", strings.Join(keys, ", "))
	}
	// Backup entries without a level warn by default.
	for i := range cfg.Checks.Backup.Paths {
		if p := &cfg.Checks.Backup.Paths[i]; p.Level == model.OK {
			p.Level = model.Warn
		}
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// HostName returns the configured host name or the system's.
func (c Config) HostName() string {
	if c.Hostname != "" {
		return c.Hostname
	}
	h, err := os.Hostname()
	if err != nil || h == "" {
		return "nas"
	}
	if i := strings.IndexByte(h, '.'); i > 0 {
		h = h[:i]
	}
	return h
}

// Validate checks value ranges and required fields.
func (c Config) Validate() error {
	var errs []error
	bad := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }

	if c.Interval.D() < 30*time.Second {
		bad("interval must be at least 30s")
	}
	if c.CheckTimeout.D() < 5*time.Second {
		bad("check_timeout must be at least 5s")
	}
	if !filepath.IsAbs(c.StateFile) || !filepath.IsAbs(c.StatusFile) {
		bad("state_file and status_file must be absolute paths")
	}
	for _, p := range c.Isolate {
		if p == "" || strings.ContainsAny(p, "/ \t") {
			bad("isolate: %q is not a program name", p)
		}
	}
	if c.Notify.MinLevel < model.Info {
		bad("notify.min_level must be info, warn or critical")
	}
	if c.Notify.Remind.D() < 0 || c.Notify.ResolveDelay.D() < 0 || c.Notify.WarnDelay.D() < 0 || c.Notify.CriticalDelay.D() < 0 {
		bad("notify.remind, resolve_delay, warn_delay and critical_delay must not be negative")
	}

	if c.Ntfy.Enabled {
		u, err := url.Parse(c.Ntfy.URL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			bad("ntfy.url must be an http(s) URL")
		}
		if c.Ntfy.Topic == "" || strings.ContainsAny(c.Ntfy.Topic, "/ ?#") {
			bad("ntfy.topic is missing or contains invalid characters")
		}
	}
	for _, p := range []int{c.Ntfy.Priority.OK, c.Ntfy.Priority.Info, c.Ntfy.Priority.Warn, c.Ntfy.Priority.Critical} {
		if p < 1 || p > 5 {
			bad("ntfy.priority: values must be between 1 and 5")
			break
		}
	}
	if c.Webhook.Enabled {
		if err := ValidateWebhookURL(c.Webhook.URL); err != nil {
			errs = append(errs, err)
		}
		if c.Webhook.Timeout.D() < time.Second || c.Webhook.Timeout.D() > 2*time.Minute {
			bad("webhook.timeout must be between 1s and 2m")
		}
		if c.Webhook.Retries < 0 || c.Webhook.Retries > 5 {
			bad("webhook.retries must be between 0 and 5")
		}
	}
	if c.Syslog.Enabled {
		switch c.Syslog.Network {
		case "":
		case "udp", "tcp":
			if c.Syslog.Address == "" {
				bad("syslog.address (host:port) is missing")
			}
		default:
			bad("syslog.network must be empty, udp or tcp")
		}
		if !contains(SyslogFacilities, c.Syslog.Facility) {
			bad("syslog.facility %q unknown (allowed: %s)", c.Syslog.Facility, strings.Join(SyslogFacilities, ", "))
		}
		if c.Syslog.Tag == "" || strings.ContainsAny(c.Syslog.Tag, " []:") {
			bad("syslog.tag is missing or contains invalid characters")
		}
	}
	if c.Checks.RestoreTest.Enabled && (c.Checks.RestoreTest.MaxAge.D() < 24*time.Hour || c.Checks.RestoreTest.ReportEvery.D() < 0) {
		bad("checks.restore_test: max_age ≥ 1d, report_every ≥ 0")
	}
	if c.Checks.AppDump.Enabled && (c.Checks.AppDump.File == "" || c.Checks.AppDump.MaxAge.D() < time.Hour) {
		bad("checks.app_dump: file must be set, max_age ≥ 1h")
	}
	if c.Checks.PortForwards.Enabled && (c.Checks.PortForwards.File == "" || c.Checks.PortForwards.MaxAge.D() < 2*time.Minute) {
		bad("checks.port_forwards: file must be set, max_age ≥ 2m")
	}
	if c.Checks.HAUpdate.Enabled && (c.Checks.HAUpdate.File == "" || c.Checks.HAUpdate.MaxAge.D() < time.Hour) {
		bad("checks.ha_update: file must be set, max_age ≥ 1h")
	}
	if c.Checks.ClientBackup.Enabled && (c.Checks.ClientBackup.File == "" || c.Checks.ClientBackup.MaxAge.D() < 2*time.Minute) {
		bad("checks.client_backup: file must be set, max_age ≥ 2m")
	}
	if c.Checks.Raid.Enabled && (c.Checks.Raid.File == "" || c.Checks.Raid.MaxAge.D() < 2*time.Minute) {
		bad("checks.raid: file must be set, max_age ≥ 2m")
	}
	if c.Checks.Quotas.Enabled && (c.Checks.Quotas.File == "" || c.Checks.Quotas.MaxAge.D() < 2*time.Minute) {
		bad("checks.quotas: file must be set, max_age ≥ 2m")
	}
	if c.Checks.Power.Enabled && (c.Checks.Power.File == "" || c.Checks.Power.MaxAge.D() < 2*time.Minute) {
		bad("checks.power: file must be set, max_age ≥ 2m")
	}
	if c.Mail.Enabled {
		if c.Mail.Host == "" {
			bad("mail.host is missing")
		}
		if c.Mail.Port < 1 || c.Mail.Port > 65535 {
			bad("mail.port invalid")
		}
		if c.Mail.From == "" || !strings.Contains(c.Mail.From, "@") {
			bad("mail.from is missing or not an address")
		}
		if len(c.Mail.To) == 0 {
			bad("mail.to: at least one recipient required")
		}
		for _, to := range c.Mail.To {
			if !strings.Contains(to, "@") || strings.ContainsAny(to, "\r\n<>") {
				bad("mail.to: %q is not an address", to)
			}
		}
		if c.Mail.Link != "" && !strings.HasPrefix(c.Mail.Link, "https://") && !strings.HasPrefix(c.Mail.Link, "http://") {
			bad("mail.link must start with http:// or https://")
		}
		if c.Mail.Username != "" && c.Mail.PasswordFile == "" {
			bad("mail.password_file is missing (required when mail.username is set)")
		}
	}
	switch c.Mail.Security {
	case "", "starttls", "tls", "none":
	default:
		bad("mail.security must be starttls, tls or none (empty = by port)")
	}
	if c.Notify.DailyReport.Set && !c.Mail.Enabled {
		bad("notify.daily_report braucht [mail] enabled = true")
	}

	ch := c.Checks
	order := func(name string, warn, crit float64) {
		if warn <= 0 || crit <= 0 || warn > crit {
			bad("%s: warn threshold must be > 0 and ≤ critical threshold", name)
		}
	}
	order("checks.smart temp_warn/temp_crit", ch.Smart.TempWarn, ch.Smart.TempCrit)
	order("checks.smart wear_warn/wear_crit", ch.Smart.WearWarn, ch.Smart.WearCrit)
	for _, p := range [][3]any{
		{"reallocated", ch.Smart.ReallocatedWarn, ch.Smart.ReallocatedCrit},
		{"pending", ch.Smart.PendingWarn, ch.Smart.PendingCrit},
		{"uncorrectable", ch.Smart.UncorrectableWarn, ch.Smart.UncorrectableCrit},
	} {
		w, cr := p[1].(int64), p[2].(int64)
		if w < 0 || cr < 0 || (w > 0 && cr > 0 && w > cr) {
			bad("checks.smart %s_warn/%s_crit: Werte ≥ 0, Warnung ≤ kritisch (0 = aus)", p[0], p[0])
		}
	}
	order("checks.filesystem warn/crit", ch.Filesystem.Warn, ch.Filesystem.Crit)
	if ch.Filesystem.Crit > 100 {
		bad("checks.filesystem crit must be at most 100")
	}
	for _, m := range ch.Filesystem.Mounts {
		if !filepath.IsAbs(m) {
			bad("checks.filesystem mounts: %q is not an absolute path", m)
		}
	}
	for _, m := range ch.Btrfs.Mounts {
		if !filepath.IsAbs(m) {
			bad("checks.btrfs mounts: %q is not an absolute path", m)
		}
	}
	if ch.Btrfs.ScrubMaxAge.D() <= 0 {
		bad("checks.btrfs scrub_max_age must be > 0")
	}
	if ch.Snapshots.MaxAge.D() <= 0 || !filepath.IsAbs(ch.Snapshots.Dir) {
		bad("checks.snapshots: dir must be absolute and max_age > 0")
	}
	order("checks.hardware cpu_warn/cpu_crit", ch.Hardware.CPUWarn, ch.Hardware.CPUCrit)
	order("checks.hardware disk_warn/disk_crit", ch.Hardware.DiskWarn, ch.Hardware.DiskCrit)
	if ch.Hardware.MaxAge.D() <= 0 {
		bad("checks.hardware max_age must be > 0")
	}
	if ch.Updates.Interval.D() < time.Hour {
		bad("checks.updates interval must be at least 1h")
	}
	if ch.Updates.SecurityGrace.D() < 0 || ch.Updates.RebootWarnAfter.D() < 0 || ch.Updates.ListsMaxAge.D() < 0 {
		bad("checks.updates: durations must not be negative")
	}
	if ch.Docker.Enabled && !filepath.IsAbs(ch.Docker.Socket) {
		bad("checks.docker socket must be an absolute path")
	}
	if ch.VMs.Enabled && ch.VMs.URI == "" {
		bad("checks.vms uri is missing")
	}
	if ch.Logins.Window.D() < time.Minute || ch.Logins.Threshold < 1 {
		bad("checks.logins: window ≥ 1m and threshold ≥ 1")
	}
	if ch.Logins.CriticalThreshold != 0 && ch.Logins.CriticalThreshold < ch.Logins.Threshold {
		bad("checks.logins critical_threshold must be 0 (off) or ≥ threshold")
	}
	for _, s := range ch.Logins.Sources {
		if !contains(LoginSources, s) {
			bad("checks.logins sources: %q unknown (allowed: %s)", s, strings.Join(LoginSources, ", "))
		}
	}
	if ch.Certs.WarnDays < 1 || ch.Certs.CritDays < 0 || ch.Certs.CritDays > ch.Certs.WarnDays {
		bad("checks.certificates: warn_days ≥ 1 and 0 ≤ crit_days ≤ warn_days")
	}
	names := map[string]bool{}
	for i, p := range ch.Backup.Paths {
		if p.Name == "" || !filepath.IsAbs(p.Path) || p.MaxAge.D() <= 0 {
			bad("checks.backup path #%d: name, absolute path and max_age > 0 required", i+1)
		}
		if names[p.Name] {
			bad("checks.backup: name %q is duplicated", p.Name)
		}
		names[p.Name] = true
		if p.Level < model.Info {
			bad("checks.backup %q: level must be info, warn or critical", p.Name)
		}
	}
	return errors.Join(errs...)
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// Duration is a time.Duration written as "5m", "6h" or "40d" in TOML.
type Duration time.Duration

func (d Duration) D() time.Duration { return time.Duration(d) }

// ParseDuration extends time.ParseDuration with a "d" (24 h) unit, e.g.
// "40d" or "1d12h". "0" means zero.
func ParseDuration(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, errors.New("leere Zeitangabe")
	}
	var days time.Duration
	if i := strings.IndexByte(s, 'd'); i > 0 {
		n, err := strconv.Atoi(s[:i])
		if err != nil || n < 0 {
			return 0, fmt.Errorf("invalid duration %q", s)
		}
		days = time.Duration(n) * 24 * time.Hour
		s = s[i+1:]
		if s == "" {
			return days, nil
		}
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("invalid duration %q (examples: 90s, 5m, 6h, 40d)", s)
	}
	return days + d, nil
}

func (d *Duration) UnmarshalText(b []byte) error {
	v, err := ParseDuration(string(b))
	if err != nil {
		return err
	}
	*d = Duration(v)
	return nil
}

func (d Duration) MarshalText() ([]byte, error) { return []byte(FormatDuration(d.D())), nil }

// FormatDuration prints whole days as "40d", the rest like time.Duration.
func FormatDuration(d time.Duration) string {
	if d != 0 && d%(24*time.Hour) == 0 {
		return strconv.Itoa(int(d/(24*time.Hour))) + "d"
	}
	if d == 0 {
		return "0"
	}
	s := d.String() // e.g. "6h0m0s", "5m0s", "1m30s"
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

// Clock is a time of day ("07:30"); empty means unset.
type Clock struct {
	Minute int // minutes after midnight
	Set    bool
}

func parseClock(s string) (int, error) {
	t, err := time.Parse("15:04", strings.TrimSpace(s))
	if err != nil {
		return 0, fmt.Errorf("invalid time of day %q (format HH:MM)", s)
	}
	return t.Hour()*60 + t.Minute(), nil
}

func (c *Clock) UnmarshalText(b []byte) error {
	if strings.TrimSpace(string(b)) == "" {
		*c = Clock{}
		return nil
	}
	m, err := parseClock(string(b))
	if err != nil {
		return err
	}
	*c = Clock{Minute: m, Set: true}
	return nil
}

func (c Clock) String() string {
	if !c.Set {
		return ""
	}
	return fmt.Sprintf("%02d:%02d", c.Minute/60, c.Minute%60)
}

func (c Clock) MarshalText() ([]byte, error) { return []byte(c.String()), nil }

// ClockRange is a daily time window such as "22:00-07:00" (may cross
// midnight); empty means unset.
type ClockRange struct {
	From, To int // minutes after midnight
	Set      bool
}

func (r *ClockRange) UnmarshalText(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "" {
		*r = ClockRange{}
		return nil
	}
	a, z, ok := strings.Cut(s, "-")
	if !ok {
		return fmt.Errorf("invalid quiet hours %q (format HH:MM-HH:MM)", s)
	}
	from, err := parseClock(a)
	if err != nil {
		return err
	}
	to, err := parseClock(z)
	if err != nil {
		return err
	}
	if from == to {
		return fmt.Errorf("quiet hours %q: start and end are equal", s)
	}
	*r = ClockRange{From: from, To: to, Set: true}
	return nil
}

func (r ClockRange) String() string {
	if !r.Set {
		return ""
	}
	return fmt.Sprintf("%02d:%02d-%02d:%02d", r.From/60, r.From%60, r.To/60, r.To%60)
}

func (r ClockRange) MarshalText() ([]byte, error) { return []byte(r.String()), nil }

// Contains reports whether t (local time) lies in the window.
func (r ClockRange) Contains(t time.Time) bool {
	if !r.Set {
		return false
	}
	m := t.Hour()*60 + t.Minute()
	if r.From < r.To {
		return m >= r.From && m < r.To
	}
	return m >= r.From || m < r.To
}
