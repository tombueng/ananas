// Package config loads and validates /etc/nasportal/config.toml.
package config

import (
	_ "embed"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"nasportal/internal/origin"
)

// DefaultPath is where the packaged service expects its configuration.
const DefaultPath = "/etc/nasportal/config.toml"

// Default paths; Load keeps using an old German-named file or folder when only that one exists (see pathFallbacks).
const (
	DefaultLoginOriginFile = "/etc/nasportal/login-origins.json"
	DefaultHistoryDir      = "/var/lib/nasportal/history"
	DefaultMelderStatus    = "/run/nasmelder/state.json"
)

//go:embed config.example.toml
var exampleTOML []byte

// Example returns the shipped example configuration (also used by --mock).
func Example() []byte { return exampleTOML }

type Config struct {
	Server          Server          `toml:"server" json:"-"`
	Auth            Auth            `toml:"auth" json:"-"`
	Helper          Helper          `toml:"helper" json:"-"`
	Hardware        Hardware        `toml:"hardware" json:"-"`
	UI              UI              `toml:"ui" json:"ui"`
	Services        Services        `toml:"services" json:"-"`
	Docker          Docker          `toml:"docker" json:"-"`
	VMs             VMs             `toml:"vms" json:"-"`
	Updates         Updates         `toml:"updates" json:"-"`
	Network         Network         `toml:"network" json:"-"`
	OMV             OMV             `toml:"omv" json:"-"`
	Samba           Samba           `toml:"samba" json:"-"`
	Quotas          Quotas          `toml:"quotas" json:"-"`
	Tenants         Tenants         `toml:"tenants" json:"-"`
	Hosting         Hosting         `toml:"hosting" json:"-"`
	AppProgress     AppProgress     `toml:"app_progress" json:"-"`
	Push            Push            `toml:"push" json:"-"`
	StorageAssist   StorageAssist   `toml:"storage_assistant" json:"-"`
	Memory          Memory          `toml:"memory" json:"-"`
	SFTP            SFTP            `toml:"sftp" json:"-"`
	CloudSync       CloudSync       `toml:"cloudsync" json:"-"`
	Logs            Logs            `toml:"logs" json:"-"`
	Snapshots       Snapshots       `toml:"snapshots" json:"-"`
	Accounts        Accounts        `toml:"accounts" json:"-"`
	Tasks           Tasks           `toml:"tasks" json:"-"`
	Stacks          Stacks          `toml:"stacks" json:"-"`
	Networks        Networks        `toml:"networks" json:"-"`
	TunnelAccess    TunnelAccess    `toml:"tunnel_access" json:"-"`
	Admin           Admin           `toml:"admin" json:"-"`
	History         History         `toml:"history" json:"-"`
	Events          Events          `toml:"events" json:"-"`
	Melder          Melder          `toml:"melder" json:"-"`
	Catalog         Catalog         `toml:"catalog" json:"-"`
	Gateway         Gateway         `toml:"gateway" json:"-"`
	Backup          Backup          `toml:"backup" json:"-"`
	Chronik         Chronik         `toml:"chronik" json:"-"`
	NetworkSettings NetworkSettings `toml:"network_settings" json:"-"`
	PowerSchedules  PowerSchedules  `toml:"power_schedules" json:"-"`
	UPS             UPS             `toml:"ups" json:"-"`
	Power           Power           `toml:"power" json:"-"`
	PortForwards    PortForwards    `toml:"port_forwards" json:"-"`
	Guard           Guard           `toml:"guard" json:"-"`
	ClientBackup    ClientBackup    `toml:"client_backup" json:"-"`
	GettingStarted  GettingStarted  `toml:"getting_started" json:"-"`
	OIDC            OIDC            `toml:"oidc" json:"-"`
	Apps            []App           `toml:"apps" json:"-"`

	// Warnings are problems Validate fixed by itself (logged at start).
	Warnings []string `toml:"-" json:"-"`
}

// GettingStarted configures the setup checklist.
type GettingStarted struct {
	ImmichURL       string            `toml:"immich_url"`
	DockgeDB        string            `toml:"dockge_db"`
	Arcane          string            `toml:"arcane"` // container name, "" = no check
	Certificate     string            `toml:"certificate"`
	CertificateDays int               `toml:"certificate_days"`
	HABackupDir     string            `toml:"ha_backup_dir"`
	HABackupDays    int               `toml:"ha_backup_days"`
	Links           map[string]string `toml:"links"`  // overrides per point
	Off             []string          `toml:"hidden"` // points not shown at all
}

// NetworkSettings describes the systemd-networkd files the portal may change.
type NetworkSettings struct {
	Interface      string   `toml:"interface"`
	NetworkFile    string   `toml:"network_file"` // "" = editing off
	PortFiles      []string `toml:"port_files"`   // bridge members (get the same MTU)
	ConfirmSeconds int      `toml:"confirm_seconds"`
	Notes          []string `toml:"notes"` // extra notes shown with every change
}

// PowerSchedules configures scheduled reboots/power-offs.
type PowerSchedules struct {
	UnitDir string `toml:"unit_dir"` // where nasportal-energie-*.timer are written
}

// UPS configures the optional UPS display (NUT, read only).
type UPS struct {
	Enabled           bool     `toml:"enabled"`
	NutHost           string   `toml:"nut_host"`
	NutPort           int      `toml:"nut_port"`
	UPSName           string   `toml:"ups_name"`
	ShutdownOrder     []string `toml:"shutdown_order"` // written to the status file for the shutdown automation
	LowBatteryPercent int      `toml:"low_battery_percent"`
	RuntimeMinSeconds int      `toml:"runtime_min_seconds"`
	StatusFile        string   `toml:"status_file"` // "" = do not write
}

// Power configures the energy control centre (docs/admin/power.md): measuring
// and estimating the power draw, energy profiles, sleeping and Wake-on-LAN.
// Reading and measuring always works; every change (profiles, sleep, WoL
// settings) needs enabled = true, which is off by default.
type Power struct {
	Enabled bool `toml:"enabled"`
	// StatusFile for Pulse (nasmelder) and ananas-chronik; "" = do not write.
	StatusFile string `toml:"status_file"`
	Interval   int    `toml:"interval_seconds"` // sampling period of the background loop
	// PriceKWh is the electricity price per kWh in Currency; CO2GramsPerKWh 0 hides the CO2 figures.
	PriceKWh       float64 `toml:"price_per_kwh"`
	Currency       string  `toml:"currency"`
	CO2GramsPerKWh int     `toml:"co2_grams_per_kwh"`
	// DefaultProfile is applied by `nasportal power restore` at boot ("" = none).
	DefaultProfile string `toml:"default_profile"`
	// TrialMinutes: a profile applied from the portal is taken back after this
	// many minutes unless it is confirmed (0 = no automatic roll-back).
	TrialMinutes int `toml:"trial_minutes"`
	// NetInterface is the physical port for EEE and Wake-on-LAN ("" = detect).
	NetInterface string                  `toml:"net_interface"`
	Model        PowerModel              `toml:"model"`
	Sleep        PowerSleep              `toml:"sleep"`
	Peers        []PowerPeer             `toml:"peers"`
	Profiles     map[string]PowerProfile `toml:"profiles"`
}

// PowerModel holds the figures of the estimate for the whole device. 0 = the
// built-in default for the detected device class (datasheet values, not measured).
type PowerModel struct {
	BaseWatts          float64 `toml:"base_watts"`           // board, memory, NIC, controller (DC side)
	CPUIdleWatts       float64 `toml:"cpu_idle_watts"`       // SoC without RAPL: idle
	CPUMaxWatts        float64 `toml:"cpu_max_watts"`        // SoC without RAPL: full load
	HDDActiveWatts     float64 `toml:"hdd_active_watts"`     // spinning disk, active or idle (spinning)
	HDDStandbyWatts    float64 `toml:"hdd_standby_watts"`    // spinning disk in standby
	SSDActiveWatts     float64 `toml:"ssd_active_watts"`     // SSD
	SSDStandbyWatts    float64 `toml:"ssd_standby_watts"`    // SSD in standby (rarely reached)
	FanMaxWatts        float64 `toml:"fan_max_watts"`        // fan at 100 %
	PSUEfficiency      float64 `toml:"psu_efficiency"`       // 0.5 … 1.0, wall power = DC power / efficiency
	WallOffsetWatts    float64 `toml:"wall_offset_watts"`    // fixed correction added to the wall power
	MeasuredIdleWatts  float64 `toml:"measured_idle_watts"`  // informational: reading of a plug meter, shown next to the estimate
	MeasuredIdleNotice string  `toml:"measured_idle_notice"` // free text (when/how it was measured)
}

// PowerSleep configures sleeping (suspend to RAM or power-off with a wake-up time).
// Everything is off by default; a schedule is created in the portal with an explicit confirmation.
type PowerSleep struct {
	Enabled bool `toml:"enabled"`
	// Mode: "suspend" (RAM, the wake-up alarm is the RTC) or "poweroff" (RTC alarm or Wake-on-LAN).
	Mode string `toml:"mode"`
	// DeferMinutes: a prevented sleep is retried every minute for this long, then skipped.
	DeferMinutes int `toml:"defer_minutes"`
	// Checks; all on by default.
	BlockOnSMB     bool `toml:"block_on_smb"`     // open Samba sessions
	BlockOnLogins  bool `toml:"block_on_logins"`  // SSH/console sessions
	BlockOnVMs     bool `toml:"block_on_vms"`     // running virtual machines (they would stop with suspend)
	BlockOnUPS     bool `toml:"block_on_ups"`     // UPS on battery
	BlockOnNetwork bool `toml:"block_on_network"` // busy network
	// BusyNetKBps: LAN traffic (KiB/s, both directions, average of the last sample) that counts as "in use".
	BusyNetKBps int `toml:"busy_net_kbps"`
	// BusyProcesses: program names (comm) that prevent sleep while they run.
	BusyProcesses []string `toml:"busy_processes"`
	// IgnoreVMs: VM names that do not block.
	IgnoreVMs []string `toml:"ignore_vms"`
	// KeepAwakeDir: files here keep the device awake (docs/admin/power.md).
	KeepAwakeDir string `toml:"keep_awake_dir"`
	// PostWakeUnits are restarted after waking (for example the tunnel). Only units.
	PostWakeUnits []string `toml:"post_wake_units"`
	RTC           string   `toml:"rtc"` // "rtc0"
}

// PowerPeer is a device that can be woken by Wake-on-LAN from this portal.
type PowerPeer struct {
	Name      string `toml:"name"`
	MAC       string `toml:"mac"`
	Broadcast string `toml:"broadcast"`  // "" = 255.255.255.255
	Host      string `toml:"host"`       // for the reachability probe ("" = none)
	ProbePort int    `toml:"probe_port"` // TCP port of the probe (default 22)
}

// PowerProfile is one energy profile. Empty/nil fields leave that setting alone.
type PowerProfile struct {
	Label          string `toml:"label"`
	Governor       string `toml:"governor"`
	EPP            string `toml:"epp"`
	MaxFreqPercent int    `toml:"max_freq_percent"` // 10-100, 0 = leave
	NoTurbo        *bool  `toml:"no_turbo"`
	StandbyMinutes *int   `toml:"standby_minutes"` // spinning disks, 0 = standby off
	SataLPM        string `toml:"sata_lpm"`
	USBAutosuspend *bool  `toml:"usb_autosuspend"`
	PCIRuntimePM   *bool  `toml:"pci_runtime_pm"`
	EEE            *bool  `toml:"eee"`
	WOL            string `toml:"wol"` // "g" or "d"
	Fan            *int   `toml:"fan"` // 0 = automatic, 25-99 = fixed percent (DS218+ only)
	LEDsOff        *bool  `toml:"leds_off"`
}

// Push configures Web Push to phones and browsers (docs/admin/pwa.md). Off by
// default. The key pair (VAPID, P-256) and the token for the Pulse webhook are
// created by the root helper on first use and belong to the web user.
type Push struct {
	Enabled bool `toml:"enabled"`
	// Subject names the sender towards push services (RFC 8292 "sub"):
	// "mailto:you@example.org" or "https://...". Required when enabled.
	Subject string `toml:"subject"`
	// KeyFile: private VAPID key (PEM), mode 0600, owner = Owner.
	KeyFile string `toml:"key_file"`
	// HookTokenFile: bearer token of POST /api/push/hook (Pulse webhook), 0600.
	HookTokenFile string `toml:"hook_token_file"`
	// StoreFile: the subscriptions (one JSON file, 0600, written by the web process).
	StoreFile string `toml:"store_file"`
	// Owner: user that reads the two files ("" = leave them to root).
	Owner string `toml:"owner"`
	// TTLSeconds: how long a push service keeps a message for an offline device.
	TTLSeconds int `toml:"ttl_seconds"`
	// MaxDevicesPerUser limits the subscriptions of one user.
	MaxDevicesPerUser int `toml:"max_devices_per_user"`
}

// AppProgress configures the progress counters of apps (docs/admin/catalog.md,
// "Progress counters"). Enabled only means the portal may ask; an app is
// asked only while it is installed and its container runs.
type AppProgress struct {
	Enabled      bool `toml:"enabled"`
	CacheSeconds int  `toml:"cache_seconds"`
}

// Quotas configures the btrfs quota display and the Pulse status file.
// Quotas themselves are only switched on by an administrator in the portal.
type Quotas struct {
	StatusFile  string `toml:"status_file"` // "" = do not write
	WarnPercent int    `toml:"warn_percent"`
	Interval    int    `toml:"interval_seconds"`
}

// Tenants switches multi-tenancy on (docs/admin/tenants.md). Off by default:
// then no tenant route answers, nobody but administrators can sign in and
// nothing changes for existing accounts.
type Tenants struct {
	Enabled bool `toml:"enabled"`
	// Base is the folder below which every tenant gets /<id>/ (own group
	// t-<id>, mode 0770).
	Base string `toml:"base"`
}

// Hosting switches the "Websites" app on (docs/admin/hosting.md): one small
// container per site with its own Docker network and a vhost in the gateway.
// Off by default: then every hosting route answers 404 and the page is hidden.
type Hosting struct {
	Enabled bool `toml:"enabled"`
	// Base is the folder of sites of the device level (<base>/<id>/{www,data,logs});
	// sites of a tenant live in <tenants.base>/<tenant>/sites/<id>/.
	Base string `toml:"base"`
	// UpdateWindow is the daily window "HH:MM-HH:MM" in which images are pulled and
	// sites are moved to the new version. A site may choose another window, but not
	// switch updates off.
	UpdateWindow string `toml:"update_window"`
	// PortMin and PortMax limit the host ports (127.0.0.1) of the web containers.
	PortMin int `toml:"port_min"`
	PortMax int `toml:"port_max"`
	// HealthTimeoutSeconds is how long a new container may take to become healthy.
	HealthTimeoutSeconds int `toml:"health_timeout_seconds"`
	// DomainSuffixes: when set, tenants may only use names below these domains (the device administrator is not restricted).
	DomainSuffixes []string `toml:"domain_suffixes"`
	// TenantPublic lets tenant accounts make a site public (reachable from the internet). Default false:
	// only the device administrator does.
	TenantPublic bool `toml:"tenant_public"`
	// MaxSiteRAMMB and MaxSiteCPUs cap the limits a tenant account may give one site (0 = 4096 MB and 4 CPUs, -1 = no cap).
	MaxSiteRAMMB int     `toml:"max_site_ram_mb"`
	MaxSiteCPUs  float64 `toml:"max_site_cpus"`
	// Images overrides image references: key "<runtime>" or "<runtime>-<version>"
	// (static, php, python, node, java), value the full reference; "mariadb", "postgres" and
	// "sftp" (base image of the SFTP container) are accepted as well.
	Images map[string]string `toml:"images"`
	// Databases switches the shared database servers on (MariaDB, PostgreSQL; one container per
	// engine for the whole device, one database and user per site). Off by default.
	Databases bool `toml:"databases"`
	// MariaDBRAMMB and PostgresRAMMB are the memory limits of the two database containers.
	MariaDBRAMMB  int `toml:"mariadb_ram_mb"`
	PostgresRAMMB int `toml:"postgres_ram_mb"`
	// SFTP switches the file access (one SFTP container, chrooted accounts per site) on. Off by default.
	SFTP bool `toml:"sftp"`
	// SFTPPort is the host port of the SFTP server (22 is the host's sshd, 2200 and 2222 the emergency accesses).
	SFTPPort int `toml:"sftp_port"`
	// SFTPPasswords allows password logins for SFTP accounts (default: SSH keys only).
	SFTPPasswords bool `toml:"sftp_passwords"`
	// SFTPBind is the IPv4 address the SFTP port is published on (default: the LAN address of the device,
	// 127.0.0.1 when it cannot be found; "0.0.0.0" = all interfaces).
	SFTPBind string `toml:"sftp_bind"`
}

// Memory switches the page Settings > Memory on (docs/admin/memory.md): zram, one swap file and a few
// vm.* kernel values. Off (the default): the helper refuses every change and reads nothing; the
// routes answer "unavailable" and the page shows how to switch it on.
type Memory struct {
	Enabled bool `toml:"enabled"`
}

// SFTP switches the SFTP access for people outside the home network on (docs/admin/sftp.md): a second sshd
// (unit ananas-sftp.service) that only runs internal-sftp in a chroot for listed accounts, with the folders of
// shares mounted into the chroot. The administrator's sshd (port 22) is never touched. Off (the default): the helper
// refuses every plan, apply, undo and test, reads nothing, and nothing is installed.
type SFTP struct {
	Enabled bool `toml:"enabled"`
	// Port of the second sshd (default 2023; not 22, 2022, 2200, 2222). The portal never opens it in a router or a firewall.
	Port int `toml:"port"`
	// Passwords allows the password of the Linux account for SFTP logins (default: SSH keys only).
	Passwords bool `toml:"passwords"`
}

// CloudSync switches the cloud sync on (docs/admin/cloud-sync.md): folders of this NAS are copied or mirrored to
// cloud storage (S3, B2, Google Drive, OneDrive, Dropbox, WebDAV, SFTP) with rclone, which the portal never installs.
// Off (the default): the helper refuses every operation, reads nothing and the units refuse to run. The page is only
// offered on devices with at least 3 GB of RAM.
type CloudSync struct {
	Enabled bool `toml:"enabled"`
	// StatusFile for nasmelder; "" = do not write.
	StatusFile string `toml:"status_file"`
}

// Logs configures the log centre (docs/admin/logs.md). Reading is always on (administrators: the
// system sources; tenants: the logs of their own sites). Manage switches the only change the page
// can make on: the journald limits (SystemMaxUse, MaxRetentionSec) in a drop-in file and the
// "vacuum" of old journal files. Off (the default): the helper refuses plan, apply, undo and vacuum.
type Logs struct {
	Manage bool `toml:"manage"`
	// ExtraUnits are systemd units administrators may read in addition to [services].units and
	// the built-in ones (ssh, docker, nasportal, nasportal-helper, cron).
	ExtraUnits []string `toml:"extra_units"`
	// SambaLog is the Samba log read for the sign-in view ("" = not read). Absolute path below /var/log.
	SambaLog string `toml:"samba_log"`
}

// StorageAssist configures the guided conversion of the data volume to btrfs
// RAID1 after a second disk was put into bay 2 (docs/admin/storage-assistant.md).
// Without enabled = true the helper refuses every operation of the assistant
// and runs no disk command at all; the status page then only reads.
type StorageAssist struct {
	Enabled bool `toml:"enabled"`
	// Mount is the btrfs volume to extend (a symlink such as /volume1 is resolved).
	Mount string `toml:"mount"`
	// KeyFile is the existing key file of the data container; the new container
	// gets the same key (the existing procedure is reused, nothing new is made up).
	KeyFile string `toml:"key_file"`
	// MapperName is the device-mapper name of the new container, Crypttab the file
	// that must name it before the disk is added (the portal never writes it).
	MapperName string `toml:"mapper_name"`
	Crypttab   string `toml:"crypttab"`
	// Transports lists the lsblk transports a new disk may have (never usb).
	Transports []string `toml:"transports"`
	// MaxBackupAgeHours: older (or unknown) backups need a confirmation.
	MaxBackupAgeHours int `toml:"max_backup_age_hours"`
	// BackupTraceDir holds <job>.ok files written by the Kopia jobs; BackupJobs
	// restricts the check to these jobs (empty = the newest of all).
	BackupTraceDir string   `toml:"backup_trace_dir"`
	BackupJobs     []string `toml:"backup_jobs"`
	StatusFile     string   `toml:"status_file"` // for Pulse; "" = do not write
	Interval       int      `toml:"interval_seconds"`
}

// ClientBackup configures the backup of PCs and Macs to a Kopia repository
// server on this machine (docs/admin/client-backup.md). Without enabled = true
// the portal does nothing: no repository, no server, no device accounts.
type ClientBackup struct {
	Enabled bool `toml:"enabled"`
	// RepoDir is the Kopia repository (a folder on the backup volume).
	RepoDir string `toml:"repo_dir"`
	// StateDir holds the device list, the Kopia config, the server certificate
	// and the repository password (root only).
	StateDir string `toml:"state_dir"`
	// EnvFile is read by ananas-client-backup.service (root only).
	EnvFile string `toml:"env_file"`
	Kopia   string `toml:"kopia"`
	// Listen and Port: where the repository server listens when it is started.
	Listen string `toml:"listen"`
	Port   int    `toml:"port"`
	// ServerHost is the name or address the devices use in the server URL.
	ServerHost string `toml:"server_host"`
	// StaleDays: a device without a snapshot for this many days is reported.
	StaleDays int `toml:"stale_days"`
	// Default retention applied to the repository when it is created.
	KeepDaily   int    `toml:"keep_daily"`
	KeepWeekly  int    `toml:"keep_weekly"`
	KeepMonthly int    `toml:"keep_monthly"`
	StatusFile  string `toml:"status_file"` // "" = do not write
	Interval    int    `toml:"interval_seconds"`
}

// PortForwards configures the managed router port forwards (UPnP IGD) and the
// DDNS assistant. Without enabled = true the portal only shows what the router
// has (read only) and never writes to the router.
type PortForwards struct {
	Enabled    bool          `toml:"enabled"`
	StatusFile string        `toml:"status_file"` // "" = do not write
	Interval   int           `toml:"interval_seconds"`
	DDNSName   string        `toml:"ddns_name"` // MyFRITZ / DynDNS name that should point to the WAN address
	Forwards   []PortForward `toml:"forward"`
}

// PortForward is one wanted forward. The portal creates, renews and removes
// only forwards listed here, and only when an administrator switches them
// (or auto_renew / until say so).
type PortForward struct {
	Name        string `toml:"name"`
	Protocol    string `toml:"protocol"` // TCP | UDP
	External    int    `toml:"external"`
	Internal    int    `toml:"internal"` // 0 = same as external
	Description string `toml:"description"`
	Target      string `toml:"target"`        // IPv4 of the device; "" = this device on the gateway interface
	Lease       int    `toml:"lease_seconds"` // 0 = permanent
	Enabled     *bool  `toml:"enabled"`       // default switch position (nil = on)
	Until       string `toml:"until"`         // YYYY-MM-DD: switched off automatically after this day
	AutoRenew   bool   `toml:"auto_renew"`    // the portal renews it itself when it is wanted but missing
}

// Chronik points to the history database ananas-chronik (backup status,
// update history, performance over time).
type Chronik struct {
	Socket string `toml:"socket"` // "" = off
}

// Backup describes backups (status of incoming backups).
type Backup struct {
	KeyDir   string      `toml:"key_dir"` // <dir>/<konto>.keys
	Incoming []Incoming  `toml:"incoming"`
	Cloud    CloudBackup `toml:"cloud"`
}

// CloudBackup configures the optional second Kopia target in the cloud
// (docs/admin/cloud-backup.md). Without enabled = true the portal does nothing:
// no connection test, no repository, no job. Provider … Region only pre-fill the
// wizard. Credentials are NEVER part of this file: the helper writes them to
// env_file (root, 0600); a key like access_key here is refused as unknown.
type CloudBackup struct {
	Enabled  bool   `toml:"enabled"`
	Provider string `toml:"provider"` // "" | s3 | b2 | wasabi | minio | sftp | rclone
	Endpoint string `toml:"endpoint"` // host[:port], https only
	Bucket   string `toml:"bucket"`
	Prefix   string `toml:"prefix"`
	Region   string `toml:"region"`
	// Script is the root script (hw/sicherung/ananas-cloud-backup), EnvFile the credentials file it writes.
	Script  string `toml:"script"`
	EnvFile string `toml:"env_file"`
	// KopiaDir (/etc/kopia), LibDir (/var/lib/kopia, status files) and UnitDir (systemd) of the job "cloud".
	KopiaDir string `toml:"kopia_dir"`
	LibDir   string `toml:"lib_dir"`
	UnitDir  string `toml:"unit_dir"`
	// SourceRoots: only folders below these can be chosen as sources.
	SourceRoots []string `toml:"source_roots"`
	// DefaultSources are pre-selected in the wizard ("only what matters"); empty = nothing pre-selected.
	DefaultSources []string `toml:"default_sources"`
	// Exclude: folder names below a source root that are not offered (other sites' repositories …).
	Exclude             []string `toml:"exclude"`
	DefaultDay          string   `toml:"default_day"`  // daily | mon … sun
	DefaultTime         string   `toml:"default_time"` // HH:MM
	DefaultThrottleMbit int      `toml:"default_throttle_mbit"`
	TestSeconds         int      `toml:"test_seconds"` // time limit of the connection test
}

// Incoming is a folder another site backs up into (via SFTP).
type Incoming struct {
	Name    string `toml:"name"`
	Path    string `toml:"path"`
	Account string `toml:"account"`
	Share   string `toml:"share"` // share whose btrbk snapshots protect the folder; "" = first folder below /volumeN
}

// ProtectingShare returns the protecting share of an incoming backup.
func (e Incoming) ProtectingShare() string {
	if e.Share != "" {
		return e.Share
	}
	parts := strings.Split(strings.Trim(filepath.Clean(e.Path), "/"), "/")
	if len(parts) >= 2 && strings.HasPrefix(parts[0], "volume") {
		return parts[1]
	}
	return ""
}

// History configures the resource history.
type History struct {
	Dir string `toml:"dir"` // "" = keep only in RAM (lost on restart)
}

// Events configures the event timeline.
type Events struct {
	AptHistory  string `toml:"apt_history"`  // /var/log/apt/history.log
	BootAttempt string `toml:"boot_attempt"` // /run/ds218plus/startversuch
	Docker      bool   `toml:"docker"`       // container restarts from the Docker event log
}

// Melder points to nasmelder.
type Melder struct {
	Status string `toml:"status"` // zustand.json
	Config string `toml:"config"` // "" = settings page off
	Unit   string `toml:"unit"`
	Binary string `toml:"binary"`
}

// Gateway configures the app gateway (nginx in front of apps and VMs, package
// gateway). It is only active where nginx and a valid certificate exist.
type Gateway struct {
	State          string `toml:"state"`           // services and defaults (JSON)
	SitesAvailable string `toml:"sites_available"` // "" = off
	SitesEnabled   string `toml:"sites_enabled"`
	CertDir        string `toml:"cert_dir"`  // <cert_dir>/<name>/fullchain.pem (Let's Encrypt layout)
	PagesDir       string `toml:"pages_dir"` // error pages, served by nginx below /_gw/
	LogDir         string `toml:"log_dir"`
	NginxBinary    string `toml:"nginx_binary"`
	// Host is the name of the HTTPS addresses ("" = host of oidc.issuer)
	Host string `toml:"host"`
	// PortOffset: an app's internal port is its web port plus this (the next free one)
	PortOffset int `toml:"port_offset"`
	// DirectFile: nft rules of "block direct access" (see gateway.directblock);
	// DirectFamily/DirectTable: the nft table (inet|bridge, name); DirectAllow:
	// sources that keep direct access besides this machine's own addresses.
	DirectFile   string   `toml:"direct_file"`
	DirectFamily string   `toml:"direct_family"`
	DirectTable  string   `toml:"direct_table"`
	DirectAllow  []string `toml:"direct_allow"`
}

// Guard configures the firewall with automatic ban after failed attempts
// (package guard, nft table inet <table>). Off by default: with Enabled=false
// nothing is loaded at boot and no ban is made; the admin page can still
// switch it on (with automatic fall-back) and the choice is remembered in the
// helper's state directory. The thresholds here are the defaults; the page
// stores its own values.
type Guard struct {
	Enabled bool `toml:"enabled"`
	// Table is the nft table name (family inet).
	Table string `toml:"table"`
	// NeverBan: sources that are never banned (addresses or networks); the
	// networks of [networks] and the addresses of this machine are added.
	NeverBan []string `toml:"never_ban"`
	// Sources of bans.
	Login bool `toml:"login"` // portal login lockouts
	SSH   bool `toml:"ssh"`   // failed sshd logins from the journal
	// Threshold lockouts within WindowMinutes lead to a ban of BanMinutes;
	// repeated offences double the time up to MaxBanHours.
	Threshold     int `toml:"threshold"`
	SSHThreshold  int `toml:"ssh_threshold"` // failed sshd logins within WindowMinutes
	WindowMinutes int `toml:"window_minutes"`
	BanMinutes    int `toml:"ban_minutes"`
	MaxBanHours   int `toml:"max_ban_hours"`
	// ConfirmSeconds: time to confirm an activation before it is reverted.
	ConfirmSeconds int `toml:"confirm_seconds"`
	// StatusFile for Pulse; "" = do not write.
	StatusFile string `toml:"status_file"`
}

// Catalog configures the app catalogue.
type Catalog struct {
	Dir           string `toml:"dir"`      // templates; "" = built-in templates
	AppsDir       string `toml:"apps_dir"` // installed apps: <apps_dir>/<app>/
	ReservedPorts []int  `toml:"reserved_ports"`
}

type Accounts struct {
	MinUID      int      `toml:"min_uid"`
	HomeBase    string   `toml:"home_base"`
	SambaHome   string   `toml:"samba_home"`
	Assignable  []string `toml:"assignable_groups"`
	MinPassword int      `toml:"min_password"`
}

type Tasks struct {
	Timers []string `toml:"timers"`
}

// Networks defines where a connection comes from: empty lists
// mean the defaults (private ranges = lan, the tunnel subnet = tunnel); the global
// IPv6 prefixes of the machine's own interfaces are added to lan automatically.
type Networks struct {
	LAN    []string `toml:"lan"`
	Tunnel []string `toml:"tunnel"`
	// LoginOriginFile holds the sign-in origin rules per user; written by the root helper only.
	LoginOriginFile string `toml:"login_origin_file"`
}

// TunnelAccess configures how far the other site (backup partner) reaches
// into this station through the tunnel. File = "" switches the setting off.
type TunnelAccess struct {
	// File is the nft file the portal writes (included into the existing
	// table by the firewall; loaded again at boot by ananas-tunnel-zugang.service).
	File string `toml:"file"`
	// Table and Chain name the chain in the existing firewall that only gets
	// the packets of the tunnel (after the fixed rules, before the final drop).
	Table string `toml:"table"`
	Chain string `toml:"chain"`
	// Peer is the tunnel address of the other station; the generated rules
	// only match packets from it.
	Peer string `toml:"peer"`
	// AppPorts are the HTTPS ports of the apps/gateway opened by the level
	// portal_und_apps (besides the portal port from [server]).
	AppPorts []int `toml:"app_ports"`
	// BlockedPorts stay closed even in the level "all".
	BlockedPorts []int `toml:"blocked_ports"`
	// ConfirmSeconds: time to confirm a change before it is rolled back.
	ConfirmSeconds int `toml:"confirm_seconds"`
	// PreparationFile is the firewall file of an existing installation that the
	// "prepare firewall" action patches (adds the empty chain and the jump);
	// PreparationChain is the chain of that file that gets the jump.
	// Empty = no preparation offered.
	PreparationFile  string `toml:"prepare_file"`
	PreparationChain string `toml:"prepare_chain"`
}

type Stacks struct {
	Roots []string `toml:"roots"`
}

type Admin struct {
	AuditLog  string `toml:"audit_log"`
	JobsDir   string `toml:"jobs_dir"`
	BackupDir string `toml:"backup_dir"`
	// retention of backup sets
	BackupKeepDays int `toml:"backup_keep_days"`
	BackupKeepSets int `toml:"backup_keep_sets"`
}

type Server struct {
	HTTP         string `toml:"http"`
	HTTPS        string `toml:"https"`
	RedirectHTTP bool   `toml:"redirect_http"`
	TLSCert      string `toml:"tls_cert"`
	TLSKey       string `toml:"tls_key"`
	StateDir     string `toml:"state_dir"`
	HSTS         bool   `toml:"hsts"`
	// CookieSuffix is appended to the names of the portal cookies. Browsers share cookies
	// between all ports of a host name, so a second portal reached under the same name
	// (forwarded to another port) needs its own names.
	CookieSuffix string `toml:"cookie_suffix"`
}

type Auth struct {
	AdminGroups        []string `toml:"admin_groups"`
	SessionIdleMinutes int      `toml:"session_idle_minutes"`
	SessionMaxHours    int      `toml:"session_max_hours"`
	MaxFailures        int      `toml:"max_failures"`
	LockoutMinutes     int      `toml:"lockout_minutes"`
	// two-factor login
	TOTPRequiredGroups []string `toml:"totp_required_groups"`
	TOTPDir            string   `toml:"totp_dir"`
	TOTPIssuer         string   `toml:"totp_issuer"`
	// key for the signed token /api/auth/verify gives nginx for the file
	// manager; "" = no token
	JWTKey string `toml:"jwt_key"`
	// TrustDeviceDays: after a successful TOTP check a browser may be
	// trusted for this many days and then skips the code; 0 = off.
	TrustDeviceDays int `toml:"trust_device_days"`
	// "Stay signed in": such a session ends after RememberDays
	// without use and at the latest after RememberMaxDays; 0 = off.
	RememberDays    int `toml:"remember_days"`
	RememberMaxDays int `toml:"remember_max_days"`
	// Passkeys (WebAuthn) as second factor and for login without a password.
	// Off by default; see PasskeyRP for how the relying party is derived.
	Passkeys bool `toml:"passkeys"`
	// PasskeyUserVerification: "preferred" (default) or "required" (PIN or
	// biometrics on every use).
	PasskeyUserVerification string `toml:"passkey_user_verification"`
	// PasskeyRPName is the name the authenticator shows ("" = ui.title or host name).
	PasskeyRPName string `toml:"passkey_rp_name"`
	// PasskeyRPID overrides the relying party ID (a host name; "" = host of
	// oidc.issuer, else gateway.host). PasskeyOrigins overrides the allowed
	// origins ("" = the issuer and https://<rp id>[:port of server.https]).
	PasskeyRPID    string   `toml:"passkey_rp_id"`
	PasskeyOrigins []string `toml:"passkey_origins"`
}

type Helper struct {
	Socket       string `toml:"socket"`
	AllowedGroup string `toml:"allowed_group"`
	// StateDir belongs to root (0700). The helper keeps pending network
	// changes there and never reads from server.state_dir, which belongs to
	// the unprivileged web user.
	StateDir string `toml:"state_dir"`
}

type Hardware struct {
	Model     string `toml:"model"`
	StateFile string `toml:"state_file"`
	CmdFile   string `toml:"cmd_file"`
}

type UI struct {
	Title               string `toml:"title" json:"title"`
	Theme               string `toml:"theme" json:"theme"`
	Language            string `toml:"language" json:"language"`
	ShowHostnameOnLogin bool   `toml:"show_hostname_on_login" json:"-"`
}

type Services struct {
	Units []string `toml:"units"`
}

type Docker struct {
	Socket string `toml:"socket"`
}

type VMs struct {
	URI        string `toml:"uri"`
	CockpitURL string `toml:"cockpit_url"`
	// ImageDir receives the disk of VMs the portal creates (Home Assistant OS assistant).
	ImageDir string `toml:"image_dir"`
}

type Updates struct {
	CacheMinutes   int    `toml:"cache_minutes"`
	UnattendedLog  string `toml:"unattended_log"`
	UnattendedConf string `toml:"unattended_conf"`
	// container image updates
	Images     bool `toml:"images"`
	ImageHours int  `toml:"image_hours"`
	// registries in the LAN that may be contacted although they resolve to
	// private addresses (everything else must be public)
	ImageLocalRegistries []string `toml:"image_local_registries"`
}

type Network struct {
	Hide []string `toml:"hide"`
}

type OMV struct {
	Socket string `toml:"socket"`
}

type Samba struct {
	Conf      string `toml:"conf"`       // "" = shares page off
	Index     string `toml:"index"`      // freigaben.conf (one include line per share)
	SharesDir string `toml:"shares_dir"` // freigaben.d
	Volume    string `toml:"volume"`     // new shares are created here
	// ExportsDir holds one ananas-<share>.exports per NFS-exported share;
	// "" = NFS switch off.
	ExportsDir string `toml:"exports_dir"`
}

type Snapshots struct {
	Dir         string `toml:"dir"` // "" = snapshots page off
	MaxAgeHours int    `toml:"max_age_hours"`
	Retention   string `toml:"retention"` // display only
	Timer       string `toml:"timer"`
}

// App is one tile on the dashboard / apps page.
type App struct {
	Name           string `toml:"name"`
	Description    string `toml:"description"`
	DescriptionEN  string `toml:"description_en"`
	Icon           string `toml:"icon"`
	Category       string `toml:"category"`
	URL            string `toml:"url"`
	HealthURL      string `toml:"health_url"`
	HealthInsecure bool   `toml:"health_insecure"`
	// Embed: the desktop opens the app in a window (iframe) instead of a new
	// tab. Needs https and a proxy that allows framing by the portal.
	Embed bool `toml:"embed"`
}

// ID returns a stable, URL-safe identifier derived from the name.
func (a App) ID() string { return Slug(a.Name) }

// KnownIcons lists icon names the frontend can render.
var KnownIcons = map[string]bool{
	"settings": true, "container": true, "terminal": true, "image": true, "folder": true,
	"archive": true, "home": true, "file-text": true, "radio": true, "server": true,
	"cloud": true, "database": true, "shield": true, "globe": true, "monitor": true,
	"music": true, "video": true, "book": true, "app": true,
}

// Defaults returns the built-in defaults; Load overlays the file on top.
func Defaults() Config {
	return Config{
		Server: Server{HTTP: ":5000", HTTPS: ":5001", RedirectHTTP: true, StateDir: "/var/lib/nasportal"},
		Auth: Auth{AdminGroups: []string{"administrators", "sudo"}, SessionIdleMinutes: 60,
			SessionMaxHours: 12, MaxFailures: 5, LockoutMinutes: 10, TOTPDir: "/etc/nasportal/totp",
			JWTKey: "/etc/nasportal/jwt-dateimanager.key", TrustDeviceDays: 365,
			RememberDays: 30, RememberMaxDays: 365},
		Helper:   Helper{Socket: "/run/nasportal/helper.sock", AllowedGroup: "nasportal", StateDir: "/var/lib/nasportal-helper"},
		Hardware: Hardware{Model: "DS218+", StateFile: "/run/ds218plus/state.json", CmdFile: "/run/ds218plus/cmd"},
		UI:       UI{Theme: "auto", Language: "de", ShowHostnameOnLogin: true},
		Docker:   Docker{Socket: "/var/run/docker.sock"},
		VMs:      VMs{URI: "qemu:///system", CockpitURL: "https://{host}:9090/machines", ImageDir: "/var/lib/libvirt/images"},
		Updates: Updates{CacheMinutes: 30, UnattendedLog: "/var/log/unattended-upgrades/unattended-upgrades.log",
			UnattendedConf: "/etc/apt/apt.conf.d/53ananas-neustart", Images: true, ImageHours: 6},
		Network: Network{Hide: []string{"lo", "veth", "br-", "docker", "virbr", "vnet", "macvtap"}},
		OMV:     OMV{Socket: "/var/run/openmediavault/engined.sock"},
		Samba: Samba{Conf: "/etc/samba/smb.conf", Index: "/etc/samba/freigaben.conf", SharesDir: "/etc/samba/freigaben.d",
			Volume: "/volume1", ExportsDir: "/etc/exports.d"},
		Accounts: Accounts{MinUID: 1033, HomeBase: "/volume1/homes", SambaHome: "/srv/samba-home",
			Assignable: []string{"administrators", "sudo", "docker", "libvirt", "users"}, MinPassword: 10},
		Tasks: Tasks{Timers: []string{"paperless-ai-waechter.timer", "ladebericht.timer", "btrbk.timer",
			"apt-daily-upgrade.timer", "fstrim.timer"}},
		Stacks: Stacks{Roots: []string{"/volume1/docker", "/opt"}},
		Admin: Admin{AuditLog: "/var/log/nasportal/audit.log", JobsDir: "/var/log/nasportal/jobs",
			BackupDir: "/var/lib/nasportal-helper/backup", BackupKeepDays: 90, BackupKeepSets: 200},
		Snapshots: Snapshots{Dir: "/volume1/.snapshots", MaxAgeHours: 3, Retention: "24h 14d 8w 6m",
			Timer: "btrbk.timer"},
		History: History{Dir: DefaultHistoryDir},
		Chronik: Chronik{Socket: "/run/ananas-chronik/api.sock"},
		Events:  Events{AptHistory: "/var/log/apt/history.log", BootAttempt: "/run/ds218plus/startversuch", Docker: true},
		Melder: Melder{Status: DefaultMelderStatus, Config: "/etc/nasmelder/config.toml",
			Unit: "nasmelder.service", Binary: "/usr/bin/nasmelder"},
		Gateway: Gateway{State: "/var/lib/nasportal/gateway.json", SitesAvailable: "/etc/nginx/sites-available",
			SitesEnabled: "/etc/nginx/sites-enabled", CertDir: "/etc/letsencrypt/live", PagesDir: "/var/lib/nasportal/gateway-pages",
			LogDir: "/var/log/nginx", NginxBinary: "nginx", PortOffset: 10000,
			DirectFile: "/var/lib/nasportal/gateway-direct.nft", DirectFamily: "inet", DirectTable: "gw_vm"},
		Catalog: Catalog{Dir: "/usr/share/nasportal/catalog", AppsDir: "/volume1/docker",
			ReservedPorts: []int{22, 80, 139, 443, 445, 2200, 2283, 3000, 5000, 5001, 5002, 5003, 5020, 8099, 8124, 8443, 8777, 8778, 9090, 51820}},
		Backup: Backup{KeyDir: "/etc/ssh/sicherung", Incoming: []Incoming{
			{Name: "Remote", Path: "/volume1/Backup-Remote/kopia-nas2", Account: "nas2-backup"}},
			Cloud: CloudBackup{Script: "/usr/lib/ananas/ananas-cloud-backup", EnvFile: "/etc/ananas/cloud-backup.env",
				KopiaDir: "/etc/kopia", LibDir: "/var/lib/kopia", UnitDir: "/etc/systemd/system",
				SourceRoots: []string{"/volume1"}, Exclude: []string{"Backup-Remote", "clients-backup"},
				DefaultDay: "sun", DefaultTime: "03:00", DefaultThrottleMbit: 20, TestSeconds: 45}},
		Networks: Networks{LoginOriginFile: DefaultLoginOriginFile},
		TunnelAccess: TunnelAccess{File: "/etc/ananas/tunnel-zugang.nft", Table: "inet tunnel_nas2", Chain: "zugang",
			Peer: "10.213.218.2", ConfirmSeconds: 90,
			PreparationFile: "/etc/nftables.d/tunnel-nas2.nft", PreparationChain: "input"},
		NetworkSettings: NetworkSettings{Interface: "br0", NetworkFile: "/etc/systemd/network/22-br0.network",
			PortFiles: []string{"/etc/systemd/network/21-eth0.network"}, ConfirmSeconds: 90,
			Notes: []string{"An br0 hängen die Home-Assistant-VM und teddycloud (macvlan). Beim Umschalten sind sie kurz nicht erreichbar; ihre eigenen Adressen ändern sich nicht."}},
		PowerSchedules: PowerSchedules{UnitDir: "/etc/systemd/system"},
		AppProgress:    AppProgress{Enabled: true, CacheSeconds: 30},
		Push: Push{KeyFile: "/etc/nasportal/push-vapid.key", HookTokenFile: "/etc/nasportal/push-hook-token",
			StoreFile: "/var/lib/nasportal/push-devices.json", Owner: "nasportal", TTLSeconds: 86400, MaxDevicesPerUser: 10},
		Logs:      Logs{SambaLog: "/var/log/samba/log.smbd"},
		Quotas:    Quotas{StatusFile: "/run/ananas/quotas.json", WarnPercent: 90, Interval: 300},
		Tenants:   Tenants{Base: "/volume1/tenants"},
		SFTP:      SFTP{Port: 2023},
		CloudSync: CloudSync{StatusFile: "/run/ananas/cloud-sync.json"},
		Hosting: Hosting{Base: "/volume1/hosting", UpdateWindow: "03:00-05:00", PortMin: 18000, PortMax: 18999, HealthTimeoutSeconds: 300,
			MariaDBRAMMB: 512, PostgresRAMMB: 384, SFTPPort: 2022},
		StorageAssist: StorageAssist{Mount: "/volume1", KeyFile: "/etc/luks-keys/daten.key", MapperName: "daten2",
			Crypttab: "/etc/crypttab", Transports: []string{"sata", "ata", "nvme"}, MaxBackupAgeHours: 24,
			BackupTraceDir: "/var/lib/kopia", StatusFile: "/run/ananas/storage-raid.json", Interval: 300},
		Guard: Guard{Table: "ananas_guard", Login: true, Threshold: 3, SSHThreshold: 5, WindowMinutes: 60, BanMinutes: 60, MaxBanHours: 24,
			ConfirmSeconds: 90, StatusFile: "/run/ananas/guard.json",
			NeverBan: []string{"127.0.0.0/8", "::1/128", "fe80::/10", "192.168.1.0/24", "10.213.218.0/24"}},
		ClientBackup: ClientBackup{RepoDir: "/volume1/clients-backup/kopia-repo", StateDir: "/var/lib/ananas-client-backup",
			EnvFile: "/etc/ananas/client-backup.env", Kopia: "/usr/bin/kopia", Listen: "0.0.0.0", Port: 51515,
			ServerHost: "nas1.local", StaleDays: 3, KeepDaily: 14, KeepWeekly: 8, KeepMonthly: 12,
			StatusFile: "/run/ananas/client-backup.json", Interval: 900},
		PortForwards: PortForwards{StatusFile: "/run/ananas/portforwards.json", Interval: 60},
		Power: Power{StatusFile: "/run/ananas/power.json", Interval: 30, PriceKWh: 0.35, Currency: "EUR", CO2GramsPerKWh: 380,
			TrialMinutes: 5,
			Sleep: PowerSleep{Mode: "suspend", DeferMinutes: 60, BlockOnSMB: true, BlockOnLogins: true, BlockOnVMs: true,
				BlockOnUPS: true, BlockOnNetwork: true, BusyNetKBps: 256, KeepAwakeDir: "/run/ananas/keep-awake", RTC: "rtc0",
				BusyProcesses: []string{"kopia", "rsync", "restic", "borg", "apt", "apt-get", "dpkg", "unattended-upgr", "btrfs", "mdadm", "fsck", "cryptsetup"}}},
		UPS: UPS{NutHost: "localhost", NutPort: 3493, UPSName: "ups", ShutdownOrder: []string{"vm:homeassistant", "docker"},
			LowBatteryPercent: 30, RuntimeMinSeconds: 300, StatusFile: "/run/ananas/ups.json"},
		GettingStarted: GettingStarted{ImmichURL: "http://127.0.0.1:2283/api/server/config", DockgeDB: "/opt/dockge/data/dockge.db",
			Arcane: "arcane", Certificate: "", CertificateDays: 7,
			HABackupDir: "/volume1/homeassistant-backup", HABackupDays: 8},
	}
}

// Load reads and validates a configuration file. Old (German) section and
// key names are accepted; the returned Config.Warnings lists them.
func Load(path string) (Config, error) {
	c := Defaults()
	data, err := os.ReadFile(path)
	if err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	warns, err := decodeConfig(string(data), &c)
	if err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	c.Warnings = append(c.Warnings, warns...)
	c.pathFallbacks()
	return c, c.Validate()
}

// Parse decodes configuration from memory (tests, mock mode).
func Parse(data []byte) (Config, error) {
	c := Defaults()
	warns, err := decodeConfig(string(data), &c)
	if err != nil {
		return c, err
	}
	c.Warnings = append(c.Warnings, warns...)
	return c, c.Validate()
}

func checkUndecoded(md toml.MetaData) error {
	if u := md.Undecoded(); len(u) > 0 {
		keys := make([]string, len(u))
		for i, k := range u {
			keys[i] = k.String()
		}
		return fmt.Errorf("unknown keys: %s", strings.Join(keys, ", "))
	}
	return nil
}

var (
	nftTableRe    = regexp.MustCompile(`^(inet|ip|ip6) [A-Za-z_][A-Za-z0-9_]{0,31}$`)
	nftNameRe     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,31}$`)
	directTableRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,31}$`)
	unitRe        = regexp.MustCompile(`^[A-Za-z0-9@._:\\-]+\.(service|socket|timer|mount|target|path)$`)
	groupRe       = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]{0,31}$`)
	// user names as useradd accepts them (lower case)
	userNameRe = regexp.MustCompile(`^[a-z_][a-z0-9_.-]{0,31}$`)
)

// Validate checks value ranges and formats. All problems are reported at once.
var cookieSuffixRe = regexp.MustCompile(`^[a-z0-9-]{0,16}$`)

func (c *Config) Validate() error {
	var errs []error
	add := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }

	if c.Server.HTTP == "" && c.Server.HTTPS == "" {
		add("server: http and https are both empty")
	}
	if !cookieSuffixRe.MatchString(c.Server.CookieSuffix) {
		add("server.cookie_suffix may only contain a-z, 0-9 and - (up to 16 characters)")
	}
	if _, err := origin.Parse(c.Networks.LAN, c.Networks.Tunnel); err != nil {
		add("networks: %v", err)
	}
	if c.Networks.LoginOriginFile != "" && !filepath.IsAbs(c.Networks.LoginOriginFile) {
		add("networks.login_origin_file must be an absolute path")
	}
	if tz := c.TunnelAccess; tz.File != "" {
		if !filepath.IsAbs(tz.File) || filepath.Clean(tz.File) != tz.File {
			add("tunnel_access.datei must be a clean absolute path")
		}
		if !nftTableRe.MatchString(tz.Table) {
			add("tunnel_access.tabelle must look like \"inet tunnel_nas2\"")
		}
		if !nftNameRe.MatchString(tz.Chain) {
			add("tunnel_access.kette: letters, digits and _ only")
		}
		if tz.Peer != "" {
			if _, err := netip.ParseAddr(tz.Peer); err != nil {
				add("tunnel_access.peer: %v", err)
			}
		}
		for _, l := range [][]int{tz.AppPorts, tz.BlockedPorts} {
			for _, p := range l {
				if p < 1 || p > 65535 {
					add("tunnel_access: port %d out of range", p)
				}
			}
		}
		if tz.PreparationFile != "" {
			if !filepath.IsAbs(tz.PreparationFile) || filepath.Clean(tz.PreparationFile) != tz.PreparationFile {
				add("tunnel_access.vorbereitung_datei must be a clean absolute path")
			}
			if !nftNameRe.MatchString(tz.PreparationChain) {
				add("tunnel_access.vorbereitung_kette: letters, digits and _ only")
			}
		}
		if tz.ConfirmSeconds == 0 {
			c.TunnelAccess.ConfirmSeconds = 90
		} else if tz.ConfirmSeconds < 15 || tz.ConfirmSeconds > 900 {
			add("tunnel_access.confirm_seconds must be between 15 and 900")
		}
	}
	for name, v := range map[string]string{"server.http": c.Server.HTTP, "server.https": c.Server.HTTPS} {
		if v != "" {
			if err := checkListen(v); err != nil {
				add("%s: %v", name, err)
			}
		}
	}
	if (c.Server.TLSCert == "") != (c.Server.TLSKey == "") {
		add("server: tls_cert and tls_key must be set together")
	}
	if c.Server.StateDir == "" {
		add("server.state_dir must not be empty")
	}

	if len(c.Auth.AdminGroups) == 0 {
		add("auth.admin_groups must not be empty")
	}
	for _, g := range c.Auth.AdminGroups {
		if !groupRe.MatchString(g) {
			add("auth.admin_groups: invalid group name %q", g)
		}
	}
	rangeCheck := func(name string, v, lo, hi int) {
		if v < lo || v > hi {
			add("%s must be between %d and %d (is %d)", name, lo, hi, v)
		}
	}
	rangeCheck("auth.session_idle_minutes", c.Auth.SessionIdleMinutes, 1, 10080)
	rangeCheck("auth.session_max_hours", c.Auth.SessionMaxHours, 1, 720)
	rangeCheck("auth.max_failures", c.Auth.MaxFailures, 1, 100)
	rangeCheck("auth.lockout_minutes", c.Auth.LockoutMinutes, 1, 1440)
	rangeCheck("auth.trust_device_days", c.Auth.TrustDeviceDays, 0, 3650)
	rangeCheck("auth.remember_days", c.Auth.RememberDays, 0, 365)
	rangeCheck("auth.remember_max_days", c.Auth.RememberMaxDays, 1, 3650)
	if c.Auth.RememberDays > c.Auth.RememberMaxDays {
		add("auth.remember_days (%d) must not be larger than auth.remember_max_days (%d)", c.Auth.RememberDays, c.Auth.RememberMaxDays)
	}
	rangeCheck("updates.cache_minutes", c.Updates.CacheMinutes, 1, 1440)
	rangeCheck("snapshots.max_age_hours", c.Snapshots.MaxAgeHours, 0, 8760)
	rangeCheck("accounts.min_uid", c.Accounts.MinUID, 1000, 59999)
	rangeCheck("accounts.min_password", c.Accounts.MinPassword, 8, 128)
	for _, g := range c.Accounts.Assignable {
		if !groupRe.MatchString(g) {
			add("accounts.assignable_groups: invalid group name %q", g)
		}
	}
	for _, t := range c.Tasks.Timers {
		if !unitRe.MatchString(t) || !strings.HasSuffix(t, ".timer") {
			add("tasks.timers: %q is not a timer unit", t)
		}
	}
	for _, r := range c.Stacks.Roots {
		if !filepath.IsAbs(r) || filepath.Clean(r) == "/" {
			add("stacks.roots: %q must be an absolute folder (not /)", r)
		}
	}
	rangeCheck("updates.image_hours", c.Updates.ImageHours, 1, 168)
	rangeCheck("network_settings.confirm_seconds", c.NetworkSettings.ConfirmSeconds, 30, 600)
	if c.NetworkSettings.Interface != "" && !regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,15}$`).MatchString(c.NetworkSettings.Interface) {
		add("network_settings.interface: invalid interface name %q", c.NetworkSettings.Interface)
	}
	for _, f := range append([]string{c.NetworkSettings.NetworkFile}, c.NetworkSettings.PortFiles...) {
		if f != "" && (!filepath.IsAbs(f) || !strings.HasSuffix(f, ".network")) {
			add("network_settings: %q must be an absolute path of a .network file", f)
		}
	}
	rangeCheck("getting_started.zertifikat_tage", c.GettingStarted.CertificateDays, 0, 365)
	rangeCheck("getting_started.ha_backup_tage", c.GettingStarted.HABackupDays, 1, 365)
	for name, p := range map[string]string{"getting_started.dockge_db": c.GettingStarted.DockgeDB,
		"getting_started.zertifikat": c.GettingStarted.Certificate, "getting_started.ha_backup_dir": c.GettingStarted.HABackupDir} {
		if p != "" && !filepath.IsAbs(p) {
			add("%s must be an absolute path", name)
		}
	}
	if u := c.GettingStarted.ImmichURL; u != "" {
		if pu, err := url.Parse(u); err != nil || (pu.Scheme != "http" && pu.Scheme != "https") || pu.Host == "" {
			add("getting_started.immich_url must be an http(s) URL")
		}
	}
	if !filepath.IsAbs(c.PowerSchedules.UnitDir) {
		add("power_schedules.unit_dir must be an absolute path")
	}
	c.validateUPS(add, rangeCheck)
	c.validateQuotas(add, rangeCheck)
	if c.Tenants.Enabled && (!filepath.IsAbs(c.Tenants.Base) || filepath.Clean(c.Tenants.Base) == "/") {
		add("tenants.base must be an absolute path below /")
	}
	c.validateHosting(add, rangeCheck)
	c.validateSFTP(add, rangeCheck)
	c.validateCloudSync(add)
	c.validatePower(add, rangeCheck)
	rangeCheck("app_progress.cache_seconds", c.AppProgress.CacheSeconds, 5, 3600)
	c.validatePush(add, rangeCheck)
	c.validateStorageAssist(add, rangeCheck)
	c.validateClientBackup(add, rangeCheck)
	c.validatePortForwards(add, rangeCheck)
	c.validateGuard(add, rangeCheck)
	for _, g := range c.Auth.TOTPRequiredGroups {
		if !groupRe.MatchString(g) {
			add("auth.totp_required_groups: invalid group name %q", g)
		}
	}
	if c.Auth.JWTKey != "" && !filepath.IsAbs(c.Auth.JWTKey) {
		add("auth.jwt_key must be an absolute path")
	}
	if c.Auth.TOTPDir == "" || !filepath.IsAbs(c.Auth.TOTPDir) || filepath.Clean(c.Auth.TOTPDir) == "/" {
		add("auth.totp_dir must be an absolute folder (not /)")
	}
	if len(c.Auth.TOTPIssuer) > 64 || strings.ContainsAny(c.Auth.TOTPIssuer, ":\n") {
		add("auth.totp_issuer: at most 64 characters, no colon")
	}
	c.validatePasskeys(add)
	if c.Backup.KeyDir != "" && !filepath.IsAbs(c.Backup.KeyDir) {
		add("backup.key_dir must be an absolute path")
	}
	c.validateCloudBackup(add, rangeCheck)
	names := map[string]bool{}
	for i, e := range c.Backup.Incoming {
		if e.Name == "" || len(e.Name) > 64 || names[e.Name] {
			add("backup.incoming[%d]: name missing, too long or duplicate", i)
		}
		names[e.Name] = true
		if !filepath.IsAbs(e.Path) || filepath.Clean(e.Path) != e.Path || e.Path == "/" {
			add("backup.incoming[%d]: path must be a clean absolute folder (not /)", i)
		}
		if !userNameRe.MatchString(e.Account) {
			add("backup.incoming[%d]: account %q is not a user name", i, e.Account)
		}
		if e.Share != "" && strings.ContainsAny(e.Share, "/\\") {
			add("backup.incoming[%d]: share must be a share name", i)
		}
	}
	if c.Melder.Unit != "" && !unitRe.MatchString(c.Melder.Unit) {
		add("melder.unit: invalid unit name %q", c.Melder.Unit)
	}
	if c.Catalog.AppsDir != "" && filepath.Clean(c.Catalog.AppsDir) == "/" {
		add("catalog.apps_dir must not be /")
	}
	for _, p := range c.Catalog.ReservedPorts {
		if p < 1 || p > 65535 {
			add("catalog.reserved_ports: %d is not a port", p)
		}
	}
	if c.Gateway.PortOffset < 0 || c.Gateway.PortOffset > 60000 {
		add("gateway.port_offset must be between 0 and 60000")
	}
	if f := c.Gateway.DirectFamily; f != "" && f != "inet" && f != "bridge" {
		add("gateway.direct_family must be inet or bridge")
	}
	if t := c.Gateway.DirectTable; t != "" && !directTableRe.MatchString(t) {
		add("gateway.direct_table: invalid nft table name %q", c.Gateway.DirectTable)
	}
	for _, a := range c.Gateway.DirectAllow {
		if _, err := netip.ParsePrefix(a); err != nil {
			if _, err := netip.ParseAddr(a); err != nil {
				add("gateway.direct_allow: %q is not an address or network", a)
			}
		}
	}
	if c.Snapshots.Timer != "" && !unitRe.MatchString(c.Snapshots.Timer) {
		add("snapshots.timer: invalid unit name %q", c.Snapshots.Timer)
	}
	c.validateOIDC(add)

	// nothing the helper writes may live in the web user's state dir
	if !filepath.IsAbs(c.Helper.StateDir) || filepath.Clean(c.Helper.StateDir) == "/" {
		add("helper.state_dir must be an absolute folder (not /)")
	} else if within(c.Helper.StateDir, c.Server.StateDir) || within(c.Server.StateDir, c.Helper.StateDir) {
		add("helper.state_dir and server.state_dir must be separate folders (the latter belongs to the web user)")
	}
	if c.Admin.BackupDir != "" && within(c.Admin.BackupDir, c.Server.StateDir) {
		old := c.Admin.BackupDir
		c.Admin.BackupDir = filepath.Join(c.Helper.StateDir, "backup")
		c.Warnings = append(c.Warnings, fmt.Sprintf("admin.backup_dir %s lies in server.state_dir (writable by the web user) – using %s instead", old, c.Admin.BackupDir))
	}
	rangeCheck("admin.backup_keep_days", c.Admin.BackupKeepDays, 1, 3650)
	rangeCheck("admin.backup_keep_sets", c.Admin.BackupKeepSets, 10, 100000)
	if c.Helper.Socket != "" && !filepath.IsAbs(c.Helper.Socket) {
		add("helper.socket must be an absolute path")
	}
	if c.Helper.AllowedGroup != "" && !groupRe.MatchString(c.Helper.AllowedGroup) {
		add("helper.allowed_group: invalid group name %q", c.Helper.AllowedGroup)
	}
	for name, p := range map[string]string{
		"hardware.state_file": c.Hardware.StateFile, "hardware.cmd_file": c.Hardware.CmdFile,
		"docker.socket": c.Docker.Socket, "updates.unattended_log": c.Updates.UnattendedLog,
		"omv.socket": c.OMV.Socket, "samba.conf": c.Samba.Conf, "snapshots.dir": c.Snapshots.Dir,
		"samba.index": c.Samba.Index, "samba.shares_dir": c.Samba.SharesDir, "samba.volume": c.Samba.Volume,
		"accounts.home_base": c.Accounts.HomeBase, "accounts.samba_home": c.Accounts.SambaHome,
		"admin.audit_log": c.Admin.AuditLog, "admin.jobs_dir": c.Admin.JobsDir, "admin.backup_dir": c.Admin.BackupDir,
		"updates.unattended_conf": c.Updates.UnattendedConf,
		"history.dir":             c.History.Dir, "events.apt_history": c.Events.AptHistory, "events.boot_attempt": c.Events.BootAttempt,
		"chronik.socket": c.Chronik.Socket,
		"melder.status":  c.Melder.Status, "melder.config": c.Melder.Config, "melder.binary": c.Melder.Binary,
		"catalog.dir": c.Catalog.Dir, "catalog.apps_dir": c.Catalog.AppsDir,
	} {
		if p != "" && !filepath.IsAbs(p) {
			add("%s must be an absolute path", name)
		}
	}

	switch c.UI.Theme {
	case "auto", "light", "dark":
	default:
		add("ui.theme must be auto, light or dark (is %q)", c.UI.Theme)
	}
	switch c.UI.Language {
	case "de", "en":
	default:
		add("ui.language must be de or en (is %q)", c.UI.Language)
	}

	for _, u := range c.Services.Units {
		if !unitRe.MatchString(u) {
			add("services.units: invalid unit name %q", u)
		}
	}
	for _, u := range c.Logs.ExtraUnits {
		if !unitRe.MatchString(u) || strings.HasPrefix(u, "-") {
			add("logs.extra_units: invalid unit name %q", u)
		}
	}
	if f := c.Logs.SambaLog; f != "" && (!strings.HasPrefix(f, "/var/log/") || filepath.Clean(f) != f) {
		add("logs.samba_log must be a clean absolute path below /var/log (is %q)", f)
	}
	if c.VMs.CockpitURL != "" {
		if err := checkURL(c.VMs.CockpitURL); err != nil {
			add("vms.cockpit_url: %v", err)
		}
	}

	seen := map[string]bool{}
	for i, a := range c.Apps {
		where := fmt.Sprintf("apps[%d]", i)
		if strings.TrimSpace(a.Name) == "" {
			add("%s: name is empty", where)
			continue
		}
		where = fmt.Sprintf("apps[%d] (%s)", i, a.Name)
		id := a.ID()
		if id == "" {
			add("%s: name needs at least one letter or digit", where)
		} else if seen[id] {
			add("%s: duplicate name", where)
		}
		seen[id] = true
		if err := checkURL(a.URL); err != nil {
			add("%s: url: %v", where, err)
		}
		if a.HealthURL != "" {
			if err := checkURL(a.HealthURL); err != nil {
				add("%s: health_url: %v", where, err)
			}
		}
		if a.Icon != "" && !KnownIcons[a.Icon] {
			add("%s: unknown icon %q", where, a.Icon)
		}
	}
	return errors.Join(errs...)
}

func checkListen(addr string) error {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	p, err := strconv.Atoi(port)
	if err != nil || p < 1 || p > 65535 {
		return fmt.Errorf("invalid port %q", port)
	}
	return nil
}

func checkURL(raw string) error {
	if raw == "" {
		return errors.New("empty")
	}
	u, err := url.Parse(ExpandHost(raw, "localhost"))
	if err != nil {
		return err
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("scheme must be http or https")
	}
	if u.Host == "" {
		return fmt.Errorf("missing host")
	}
	return nil
}

// ExpandHost replaces the {host} placeholder.
func ExpandHost(raw, host string) string { return strings.ReplaceAll(raw, "{host}", host) }

// Slug turns a display name into a lowercase identifier.
func Slug(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		case r == 'ä':
			b.WriteString("ae")
		case r == 'ö':
			b.WriteString("oe")
		case r == 'ü':
			b.WriteString("ue")
		case r == 'ß':
			b.WriteString("ss")
		default:
			if b.Len() > 0 && !dash {
				b.WriteByte('-')
				dash = true
			}
		}
	}
	return strings.Trim(b.String(), "-")
}

// ListenPort returns the numeric port of a listen address ("" if unset).
func ListenPort(addr string) string {
	if addr == "" {
		return ""
	}
	_, p, err := net.SplitHostPort(addr)
	if err != nil {
		return ""
	}
	return p
}

// within reports whether path is dir or lies below it.
func within(path, dir string) bool {
	if path == "" || dir == "" {
		return false
	}
	rel, err := filepath.Rel(filepath.Clean(dir), filepath.Clean(path))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, "../")
}

var (
	upsNameRe  = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)
	upsHostRe  = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,253}$`)
	upsOrderRe = regexp.MustCompile(`^(docker|(vm|container):[A-Za-z0-9_.-]{1,64})$`)
)

// validateUPS checks [ups] (always, so a typo shows before enabling it).
func (c *Config) validateUPS(add func(string, ...any), rangeCheck func(string, int, int, int)) {
	u := c.UPS
	if !upsHostRe.MatchString(u.NutHost) {
		add("ups.nut_host: invalid host %q", u.NutHost)
	}
	rangeCheck("ups.nut_port", u.NutPort, 1, 65535)
	if !upsNameRe.MatchString(u.UPSName) {
		add("ups.ups_name: invalid UPS name %q", u.UPSName)
	}
	for _, e := range u.ShutdownOrder {
		if !upsOrderRe.MatchString(e) {
			add("ups.shutdown_order: %q must be docker, vm:<name> or container:<name>", e)
		}
	}
	rangeCheck("ups.low_battery_percent", u.LowBatteryPercent, 1, 99)
	rangeCheck("ups.runtime_min_seconds", u.RuntimeMinSeconds, 0, 86400)
	if u.StatusFile != "" && !filepath.IsAbs(u.StatusFile) {
		add("ups.status_file must be an absolute path")
	}
}

// validatePush checks [push]; the file names always, the subject when enabled.
func (c *Config) validatePush(add func(string, ...any), rangeCheck func(string, int, int, int)) {
	p := c.Push
	for name, f := range map[string]string{"key_file": p.KeyFile, "hook_token_file": p.HookTokenFile, "store_file": p.StoreFile} {
		if !plainPathRe.MatchString(f) || strings.Contains(f, "..") {
			add("push.%s must be a plain absolute path", name)
		}
	}
	if p.Owner != "" && !pushOwnerRe.MatchString(p.Owner) {
		add("push.owner must be a user name")
	}
	rangeCheck("push.ttl_seconds", p.TTLSeconds, 60, 2419200)
	rangeCheck("push.max_devices_per_user", p.MaxDevicesPerUser, 1, 100)
	if p.Enabled {
		ok := strings.HasPrefix(p.Subject, "mailto:") && len(p.Subject) > 10 || strings.HasPrefix(p.Subject, "https://") && len(p.Subject) > 12
		if !ok || strings.ContainsAny(p.Subject, " \t\r\n\"") || len(p.Subject) > 200 {
			add("push.subject must be mailto:<address> or an https:// URL when push is enabled")
		}
	}
}

var pushOwnerRe = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)

// validateQuotas checks [quotas].
func (c *Config) validateQuotas(add func(string, ...any), rangeCheck func(string, int, int, int)) {
	q := c.Quotas
	rangeCheck("quotas.warn_percent", q.WarnPercent, 1, 99)
	rangeCheck("quotas.interval_seconds", q.Interval, 30, 86400)
	if q.StatusFile != "" && !filepath.IsAbs(q.StatusFile) {
		add("quotas.status_file must be an absolute path")
	}
}

var (
	mapperNameRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,30}$`)
	plainPathRe  = regexp.MustCompile(`^/[A-Za-z0-9._/@+-]{0,200}$`)
	transportRe  = regexp.MustCompile(`^[a-z]{2,10}$`)
	traceJobRe   = regexp.MustCompile(`^[A-Za-z0-9_.@-]{1,64}$`)
)

// validateStorageAssist checks [storage_assistant] (always, so a typo shows before enabling it).
func (c *Config) validateStorageAssist(add func(string, ...any), rangeCheck func(string, int, int, int)) {
	a := c.StorageAssist
	for name, p := range map[string]string{"mount": a.Mount, "key_file": a.KeyFile, "crypttab": a.Crypttab, "backup_trace_dir": a.BackupTraceDir} {
		if !plainPathRe.MatchString(p) || strings.Contains(p, "..") {
			add("storage_assistant.%s must be a plain absolute path", name)
		}
	}
	if a.StatusFile != "" && !filepath.IsAbs(a.StatusFile) {
		add("storage_assistant.status_file must be an absolute path")
	}
	if !mapperNameRe.MatchString(a.MapperName) || a.MapperName == "daten" || a.MapperName == "system" {
		add("storage_assistant.mapper_name must be a new lower-case name (a-z, 0-9, _), not daten or system")
	}
	for _, t := range a.Transports {
		if !transportRe.MatchString(t) || t == "usb" {
			add("storage_assistant.transports: %q is not allowed", t)
		}
	}
	for _, j := range a.BackupJobs {
		if !traceJobRe.MatchString(j) {
			add("storage_assistant.backup_jobs: invalid job name %q", j)
		}
	}
	rangeCheck("storage_assistant.max_backup_age_hours", a.MaxBackupAgeHours, 1, 24*30)
	rangeCheck("storage_assistant.interval_seconds", a.Interval, 30, 86400)
}

var (
	cloudHostRe   = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?(:[0-9]{1,5})?$`)
	cloudBucketRe = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
	cloudPrefixRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,198}$`)
	cloudRegionRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,28}[a-z0-9])?$`)
	cloudTimeRe   = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
)

// validateCloudBackup checks [backup.cloud] (always, so a typo shows before enabling it).
func (c *Config) validateCloudBackup(add func(string, ...any), rangeCheck func(string, int, int, int)) {
	b := c.Backup.Cloud
	switch b.Provider {
	case "", "s3", "b2", "wasabi", "minio", "sftp", "rclone":
	default:
		add("backup.cloud.provider must be empty, s3, b2, wasabi, minio, sftp or rclone")
	}
	if strings.HasPrefix(strings.ToLower(b.Endpoint), "http://") {
		add("backup.cloud.endpoint must use https (http is refused)")
	} else if e := strings.TrimSuffix(strings.TrimPrefix(b.Endpoint, "https://"), "/"); e != "" && !cloudHostRe.MatchString(e) {
		add("backup.cloud.endpoint must be a host name with an optional port")
	}
	if b.Bucket != "" && !cloudBucketRe.MatchString(b.Bucket) {
		add("backup.cloud.bucket: 3 to 63 characters a-z 0-9 . -")
	}
	if b.Prefix != "" && (!cloudPrefixRe.MatchString(b.Prefix) || strings.Contains(b.Prefix, "..") || strings.Contains(b.Prefix, "//")) {
		add("backup.cloud.prefix: letters, digits and . _ - /, no ..")
	}
	if b.Region != "" && !cloudRegionRe.MatchString(b.Region) {
		add("backup.cloud.region: lower case letters, digits and -")
	}
	for name, p := range map[string]string{"script": b.Script, "env_file": b.EnvFile, "kopia_dir": b.KopiaDir, "lib_dir": b.LibDir, "unit_dir": b.UnitDir} {
		if p == "" || !filepath.IsAbs(p) || filepath.Clean(p) != p || p == "/" {
			add("backup.cloud.%s must be a clean absolute path", name)
		}
	}
	for _, list := range []struct {
		name string
		v    []string
	}{{"source_roots", b.SourceRoots}, {"default_sources", b.DefaultSources}} {
		for _, p := range list.v {
			if !filepath.IsAbs(p) || filepath.Clean(p) != p || p == "/" || strings.ContainsAny(p, "'\"\n") {
				add("backup.cloud.%s: %q must be a clean absolute folder (not /)", list.name, p)
			}
		}
	}
	if len(b.SourceRoots) == 0 {
		add("backup.cloud.source_roots must not be empty")
	}
	for _, e := range b.Exclude {
		if e == "" || strings.ContainsAny(e, "/\n") {
			add("backup.cloud.exclude: %q must be a folder name", e)
		}
	}
	switch b.DefaultDay {
	case "daily", "mon", "tue", "wed", "thu", "fri", "sat", "sun":
	default:
		add("backup.cloud.default_day must be daily or mon … sun")
	}
	if !cloudTimeRe.MatchString(b.DefaultTime) {
		add("backup.cloud.default_time must be HH:MM")
	}
	rangeCheck("backup.cloud.default_throttle_mbit", b.DefaultThrottleMbit, 1, 10000)
	rangeCheck("backup.cloud.test_seconds", b.TestSeconds, 5, 300)
}

var clientHostRe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)

// validateClientBackup checks [client_backup] (always, so a typo shows before enabling it).
func (c *Config) validateClientBackup(add func(string, ...any), rangeCheck func(string, int, int, int)) {
	b := c.ClientBackup
	for name, p := range map[string]string{"repo_dir": b.RepoDir, "state_dir": b.StateDir, "env_file": b.EnvFile, "kopia": b.Kopia} {
		if p == "" || !filepath.IsAbs(p) || filepath.Clean(p) != p || p == "/" {
			add("client_backup.%s must be a clean absolute path", name)
		}
	}
	if a, err := netip.ParseAddr(b.Listen); err != nil {
		add("client_backup.listen must be an IP address")
	} else if !a.IsUnspecified() && !a.IsPrivate() && !a.IsLoopback() && !a.IsLinkLocalUnicast() {
		add("client_backup.listen must be a private, loopback or unspecified address")
	}
	rangeCheck("client_backup.port", b.Port, 1024, 65535)
	rangeCheck("client_backup.stale_days", b.StaleDays, 1, 365)
	rangeCheck("client_backup.keep_daily", b.KeepDaily, 1, 3650)
	rangeCheck("client_backup.keep_weekly", b.KeepWeekly, 0, 520)
	rangeCheck("client_backup.keep_monthly", b.KeepMonthly, 0, 240)
	rangeCheck("client_backup.interval_seconds", b.Interval, 30, 86400)
	if !clientHostRe.MatchString(b.ServerHost) {
		add("client_backup.server_host must be a host name or IP address")
	}
	if b.StatusFile != "" && !filepath.IsAbs(b.StatusFile) {
		add("client_backup.status_file must be an absolute path")
	}
}

var guardTableRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,31}$`)

// validateGuard checks [guard] (always, so a typo shows before enabling it).
func (c *Config) validateGuard(add func(string, ...any), rangeCheck func(string, int, int, int)) {
	g := c.Guard
	if !guardTableRe.MatchString(g.Table) {
		add("guard.table: invalid nft table name %q", g.Table)
	}
	rangeCheck("guard.threshold", g.Threshold, 1, 100)
	rangeCheck("guard.ssh_threshold", g.SSHThreshold, 1, 1000)
	rangeCheck("guard.window_minutes", g.WindowMinutes, 1, 10080)
	rangeCheck("guard.ban_minutes", g.BanMinutes, 1, 10080)
	rangeCheck("guard.max_ban_hours", g.MaxBanHours, 1, 720)
	rangeCheck("guard.confirm_seconds", g.ConfirmSeconds, 20, 600)
	if g.StatusFile != "" && !filepath.IsAbs(g.StatusFile) {
		add("guard.status_file must be an absolute path")
	}
	for _, a := range g.NeverBan {
		if _, err := netip.ParsePrefix(a); err != nil {
			if _, err := netip.ParseAddr(a); err != nil {
				add("guard.never_ban: %q is not an address or network", a)
			}
		}
	}
}

var pfHostRe = regexp.MustCompile(`^([A-Za-z0-9_]([A-Za-z0-9_-]{0,61}[A-Za-z0-9])?\.)+[A-Za-z]{2,63}$`)
var pfNameRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,40}$`)

// validatePortForwards checks [port_forwards] (always, so a typo shows before enabling it).
func (c *Config) validatePortForwards(add func(string, ...any), rangeCheck func(string, int, int, int)) {
	p := c.PortForwards
	rangeCheck("port_forwards.interval_seconds", p.Interval, 10, 86400)
	if p.StatusFile != "" && !filepath.IsAbs(p.StatusFile) {
		add("port_forwards.status_file must be an absolute path")
	}
	if p.DDNSName != "" && !pfHostRe.MatchString(strings.TrimSuffix(p.DDNSName, ".")) {
		add("port_forwards.ddns_name: invalid DNS name %q", p.DDNSName)
	}
	seen := map[string]bool{}
	for i := range c.PortForwards.Forwards {
		f := &c.PortForwards.Forwards[i]
		f.Protocol = strings.ToUpper(f.Protocol)
		if !pfNameRe.MatchString(f.Name) {
			add("port_forwards.forward: invalid name %q", f.Name)
		}
		if f.Protocol != "TCP" && f.Protocol != "UDP" {
			add("port_forwards.forward %q: protocol must be TCP or UDP", f.Name)
		}
		if f.External < 1 || f.External > 65535 {
			add("port_forwards.forward %q: external port out of range", f.Name)
		}
		if f.Internal == 0 {
			f.Internal = f.External
		} else if f.Internal < 1 || f.Internal > 65535 {
			add("port_forwards.forward %q: internal port out of range", f.Name)
		}
		key := f.Protocol + "/" + strconv.Itoa(f.External)
		if seen[key] || seen["name:"+f.Name] {
			add("port_forwards.forward %q: name or port/protocol used twice", f.Name)
		}
		seen[key], seen["name:"+f.Name] = true, true
		if f.Lease < 0 || f.Lease > 604800 {
			add("port_forwards.forward %q: lease_seconds must be 0 to 604800", f.Name)
		}
		if f.Target != "" {
			if a, err := netip.ParseAddr(f.Target); err != nil || !a.Is4() || !a.IsPrivate() {
				add("port_forwards.forward %q: target must be a private IPv4 address", f.Name)
			}
		}
		if f.Until != "" {
			if _, err := time.Parse("2006-01-02", f.Until); err != nil {
				add("port_forwards.forward %q: until must be YYYY-MM-DD", f.Name)
			}
		}
		if strings.ContainsAny(f.Description, "<>&\"\n") {
			add("port_forwards.forward %q: description contains forbidden characters", f.Name)
		}
	}
}

var (
	powerNameRe  = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
	powerPeerRe  = regexp.MustCompile(`^[A-Za-z0-9_. -]{1,40}$`)
	powerVMRe    = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)
	powerMACRe   = regexp.MustCompile(`^([0-9A-Fa-f]{2}[:-]){5}[0-9A-Fa-f]{2}$`)
	powerProcRe  = regexp.MustCompile(`^[A-Za-z0-9._+-]{1,15}$`)
	powerUnitRe  = regexp.MustCompile(`^[A-Za-z0-9:_.@-]{1,100}\.(service|socket|timer|target)$`)
	powerGovRe   = regexp.MustCompile(`^[a-z_]{1,32}$`)
	powerIfaceRe = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,15}$`)
	powerRTCRe   = regexp.MustCompile(`^rtc[0-9]{1,2}$`)
)

// validatePower checks [power] (always, so a typo shows before enabling it).
func (c *Config) validatePower(add func(string, ...any), rangeCheck func(string, int, int, int)) {
	p := c.Power
	rangeCheck("power.interval_seconds", p.Interval, 10, 3600)
	rangeCheck("power.trial_minutes", p.TrialMinutes, 0, 120)
	rangeCheck("power.co2_grams_per_kwh", p.CO2GramsPerKWh, 0, 2000)
	if p.PriceKWh < 0 || p.PriceKWh > 10 {
		add("power.price_per_kwh must be between 0 and 10")
	}
	if len(p.Currency) < 1 || len(p.Currency) > 8 || strings.ContainsAny(p.Currency, " \t\r\n\"") {
		add("power.currency: 1-8 characters")
	}
	if p.StatusFile != "" && !filepath.IsAbs(p.StatusFile) {
		add("power.status_file must be an absolute path")
	}
	if p.NetInterface != "" && !powerIfaceRe.MatchString(p.NetInterface) {
		add("power.net_interface: invalid interface name %q", p.NetInterface)
	}
	if p.DefaultProfile != "" && !powerNameRe.MatchString(p.DefaultProfile) {
		add("power.default_profile: invalid profile name %q", p.DefaultProfile)
	}
	m := p.Model
	for name, v := range map[string]float64{"base_watts": m.BaseWatts, "cpu_idle_watts": m.CPUIdleWatts, "cpu_max_watts": m.CPUMaxWatts,
		"hdd_active_watts": m.HDDActiveWatts, "hdd_standby_watts": m.HDDStandbyWatts, "ssd_active_watts": m.SSDActiveWatts,
		"ssd_standby_watts": m.SSDStandbyWatts, "fan_max_watts": m.FanMaxWatts, "measured_idle_watts": m.MeasuredIdleWatts} {
		if v < 0 || v > 500 {
			add("power.model.%s must be between 0 and 500 (watts)", name)
		}
	}
	if m.WallOffsetWatts < -200 || m.WallOffsetWatts > 200 {
		add("power.model.wall_offset_watts must be between -200 and 200")
	}
	if m.PSUEfficiency != 0 && (m.PSUEfficiency < 0.5 || m.PSUEfficiency > 1) {
		add("power.model.psu_efficiency must be between 0.5 and 1.0 (0 = default)")
	}
	if len(m.MeasuredIdleNotice) > 200 || strings.ContainsAny(m.MeasuredIdleNotice, "\r\n") {
		add("power.model.measured_idle_notice: one line, at most 200 characters")
	}
	s := p.Sleep
	if s.Mode != "suspend" && s.Mode != "poweroff" {
		add("power.sleep.mode must be suspend or poweroff")
	}
	rangeCheck("power.sleep.defer_minutes", s.DeferMinutes, 0, 720)
	rangeCheck("power.sleep.busy_net_kbps", s.BusyNetKBps, 1, 1000000)
	for _, n := range s.BusyProcesses {
		if !powerProcRe.MatchString(n) {
			add("power.sleep.busy_processes: %q is not a program name (15 characters at most)", n)
		}
	}
	for _, n := range s.IgnoreVMs {
		if !powerVMRe.MatchString(n) {
			add("power.sleep.ignore_vms: invalid VM name %q", n)
		}
	}
	for _, u := range s.PostWakeUnits {
		if !powerUnitRe.MatchString(u) {
			add("power.sleep.post_wake_units: %q is not a unit name", u)
		}
	}
	if s.KeepAwakeDir != "" && (!plainPathRe.MatchString(s.KeepAwakeDir) || strings.Contains(s.KeepAwakeDir, "..")) {
		add("power.sleep.keep_awake_dir must be a plain absolute path")
	}
	if !powerRTCRe.MatchString(s.RTC) {
		add("power.sleep.rtc must look like rtc0")
	}
	seen := map[string]bool{}
	for _, peer := range p.Peers {
		if !powerPeerRe.MatchString(peer.Name) {
			add("power.peers: invalid name %q", peer.Name)
		}
		if seen[peer.Name] {
			add("power.peers: name %q twice", peer.Name)
		}
		seen[peer.Name] = true
		if !powerMACRe.MatchString(peer.MAC) {
			add("power.peers %q: mac must look like aa:bb:cc:dd:ee:ff", peer.Name)
		}
		if peer.Broadcast != "" && net.ParseIP(peer.Broadcast) == nil {
			add("power.peers %q: broadcast is not an IP address", peer.Name)
		}
		if peer.Host != "" && !upsHostRe.MatchString(peer.Host) {
			add("power.peers %q: invalid host", peer.Name)
		}
		if peer.ProbePort != 0 {
			rangeCheck("power.peers.probe_port", peer.ProbePort, 1, 65535)
		}
	}
	for name, pr := range p.Profiles {
		if !powerNameRe.MatchString(name) {
			add("power.profiles: invalid profile name %q (a-z, 0-9, _ -)", name)
		}
		if pr.Governor != "" && !powerGovRe.MatchString(pr.Governor) {
			add("power.profiles.%s.governor: invalid", name)
		}
		if pr.EPP != "" && !powerGovRe.MatchString(pr.EPP) {
			add("power.profiles.%s.epp: invalid", name)
		}
		if pr.MaxFreqPercent != 0 && (pr.MaxFreqPercent < 10 || pr.MaxFreqPercent > 100) {
			add("power.profiles.%s.max_freq_percent must be 10-100 (0 = leave)", name)
		}
		if pr.StandbyMinutes != nil && (*pr.StandbyMinutes < 0 || *pr.StandbyMinutes > 330) {
			add("power.profiles.%s.standby_minutes must be 0-330", name)
		}
		switch pr.SataLPM {
		case "", "max_performance", "medium_power", "med_power_with_dipm", "min_power", "keep_firmware_settings":
		default:
			add("power.profiles.%s.sata_lpm: invalid value %q", name, pr.SataLPM)
		}
		if pr.WOL != "" && pr.WOL != "g" && pr.WOL != "d" {
			add("power.profiles.%s.wol must be g or d", name)
		}
		if pr.Fan != nil && *pr.Fan != 0 && (*pr.Fan < 25 || *pr.Fan > 99) {
			add("power.profiles.%s.fan must be 0 (automatic) or 25-99", name)
		}
		if len(pr.Label) > 40 || strings.ContainsAny(pr.Label, "\r\n") {
			add("power.profiles.%s.label: one line, at most 40 characters", name)
		}
	}
}

var hostingWindowRe = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]-([01][0-9]|2[0-3]):[0-5][0-9]$`)

var hostingImageRe = regexp.MustCompile(`^[a-z0-9][a-z0-9./_-]{0,100}(:[A-Za-z0-9._-]{1,128})?(@sha256:[a-f0-9]{64})?$`)

func (c *Config) validateSFTP(add func(string, ...any), rangeCheck func(string, int, int, int)) {
	f := c.SFTP
	rangeCheck("sftp.port", f.Port, 1024, 65535)
	switch f.Port {
	case 2022, 2200, 2222:
		add("sftp.port must not be %d (website SFTP and emergency accesses)", f.Port)
	}
	if c.Hosting.Enabled && f.Port >= c.Hosting.PortMin && f.Port <= c.Hosting.PortMax {
		add("sftp.port must not be inside the web port range %d-%d", c.Hosting.PortMin, c.Hosting.PortMax)
	}
	if f.Passwords && !f.Enabled {
		add("sftp.passwords needs sftp.enabled = true")
	}
}

func (c *Config) validateCloudSync(add func(string, ...any)) {
	if f := c.CloudSync.StatusFile; f != "" && (!filepath.IsAbs(f) || strings.ContainsAny(f, "\x00\r\n")) {
		add("cloudsync.status_file must be an absolute path or empty")
	}
}

func (c *Config) validateHosting(add func(string, ...any), rangeCheck func(string, int, int, int)) {
	h := c.Hosting
	if !h.Enabled {
		return
	}
	if !filepath.IsAbs(h.Base) || filepath.Clean(h.Base) == "/" {
		add("hosting.base must be an absolute path below /")
	}
	if !hostingWindowRe.MatchString(h.UpdateWindow) {
		add("hosting.update_window must look like 03:00-05:00")
	}
	rangeCheck("hosting.port_min", h.PortMin, 1024, 65000)
	rangeCheck("hosting.port_max", h.PortMax, 1024, 65535)
	if h.PortMax < h.PortMin {
		add("hosting.port_max must not be smaller than hosting.port_min")
	}
	rangeCheck("hosting.health_timeout_seconds", h.HealthTimeoutSeconds, 10, 3600)
	for k, v := range h.Images {
		base, _, _ := strings.Cut(k, "-")
		switch base {
		case "static", "php", "python", "node", "java", "mariadb", "postgres", "sftp":
		default:
			add("hosting.images: unknown key %q", k)
		}
		if !hostingImageRe.MatchString(v) {
			add("hosting.images.%s is not a valid image reference", k)
		}
	}
	rangeCheck("hosting.mariadb_ram_mb", h.MariaDBRAMMB, 128, 16384)
	rangeCheck("hosting.postgres_ram_mb", h.PostgresRAMMB, 128, 16384)
	rangeCheck("hosting.sftp_port", h.SFTPPort, 1024, 65535)
	if h.SFTPPort == 2200 || h.SFTPPort == 2222 {
		add("hosting.sftp_port must not be %d (emergency access)", h.SFTPPort)
	}
	if h.SFTPPort >= h.PortMin && h.SFTPPort <= h.PortMax {
		add("hosting.sftp_port must not be inside the web port range %d-%d", h.PortMin, h.PortMax)
	}
	if h.SFTPBind != "" {
		if ip, err := netip.ParseAddr(h.SFTPBind); err != nil || !ip.Is4() {
			add("hosting.sftp_bind must be an IPv4 address")
		}
	}
	if h.MaxSiteRAMMB < -1 || h.MaxSiteRAMMB > 1<<20 {
		add("hosting.max_site_ram_mb must be -1 (no cap), 0 (default) or up to %d", 1<<20)
	}
	if h.MaxSiteCPUs < -1 || h.MaxSiteCPUs > 256 {
		add("hosting.max_site_cpus must be -1 (no cap), 0 (default) or up to 256")
	}
	if h.SFTPPasswords && !h.SFTP {
		add("hosting.sftp_passwords needs hosting.sftp = true")
	}
}
