package model

// Types for resource history, event timeline, messages (nasmelder), app
// catalogue and system information.

// HistoryPoint is [unix seconds, value]; value null = no data.
type HistoryPoint [2]*float64

// History is the answer of /api/history.
type History struct {
	Metric     string                    `json:"metric"`
	Range      string                    `json:"range"`
	Resolution int                       `json:"resolution"` // seconds per point
	From       int64                     `json:"from"`
	To         int64                     `json:"to"`
	Series     map[string][]HistoryPoint `json:"series"`
	Units      map[string]string         `json:"units"`
}

// Event is one entry of the timeline (/api/events?range=…).
type Event struct {
	Time   int64          `json:"time"`
	Kind   string         `json:"kind"`  // neustart, update, snapshot, sicherung, aenderung, anmeldung, warnung, container
	Level  string         `json:"level"` // ok, info, warn, critical
	Key    string         `json:"key"`   // i18n key, e.g. "ev.boot"
	Params map[string]any `json:"params,omitempty"`
	Text   string         `json:"text"` // German fallback text
	Source string         `json:"source"`
}

type Timeline struct {
	Range  string   `json:"range"`
	From   int64    `json:"from"`
	To     int64    `json:"to"`
	Events []Event  `json:"events"`
	Errors []string `json:"errors,omitempty"` // sources that could not be read
}

// BootEntry is one line of journalctl --list-boots.
type BootEntry struct {
	Index int    `json:"index"`
	ID    string `json:"boot_id"`
	First int64  `json:"first"`
	Last  int64  `json:"last"`
}

// DockerEvent is a container start/die/restart/oom event.
type DockerEvent struct {
	Time     int64  `json:"time"`
	Action   string `json:"action"`
	Name     string `json:"name"`
	ExitCode string `json:"exit_code,omitempty"`
}

// SystemEvents are the events only root can read.
type SystemEvents struct {
	Boots  []BootEntry   `json:"boots"`
	Docker []DockerEvent `json:"docker"`
	Errors []string      `json:"errors,omitempty"`
}

// ---- nasmelder ----

type MelderCheck struct {
	Key        string `json:"key"`
	Check      string `json:"check"`
	CheckLabel string `json:"check_label"`
	Level      string `json:"level"`
	Title      string `json:"title"`
	Text       string `json:"text,omitempty"`
	Action     string `json:"action,omitempty"`
	Log        string `json:"log,omitempty"` // log excerpt nasmelder fetched itself
	Since      string `json:"since"`
	LastCheck  string `json:"last_check"`
	Notified   string `json:"notified"`
}

type MelderStatus struct {
	Available bool           `json:"available"`
	Error     string         `json:"error,omitempty"`
	File      string         `json:"file"`
	Age       float64        `json:"age"` // seconds since "generated"
	Generated string         `json:"generated,omitempty"`
	NextCheck string         `json:"next_check,omitempty"`
	Level     string         `json:"level,omitempty"`
	Counts    map[string]int `json:"counts,omitempty"`
	Notify    map[string]any `json:"notify,omitempty"`
	Checks    []MelderCheck  `json:"checks"`
}

// MelderChannels is the editable part of /etc/nasmelder/config.toml.
// Secrets are write-only: TokenSet/PasswordSet say whether one exists.
type MelderChannels struct {
	Ntfy MelderNtfy `json:"ntfy"`
	Mail MelderMail `json:"mail"`
}

type MelderNtfy struct {
	Enabled  bool     `json:"enabled"`
	URL      string   `json:"url"`
	Topic    string   `json:"topic"`
	Tags     []string `json:"tags"`
	Click    string   `json:"click"`
	Token    string   `json:"token,omitempty"` // only for writing; "" = keep
	TokenSet bool     `json:"token_set"`
	ClearTok bool     `json:"clear_token,omitempty"`
}

type MelderMail struct {
	Enabled     bool     `json:"enabled"`
	Host        string   `json:"host"`
	Port        int      `json:"port"`
	Security    string   `json:"security"` // "", starttls, tls, none
	Username    string   `json:"username"`
	From        string   `json:"from"`
	To          []string `json:"to"`
	Password    string   `json:"password,omitempty"` // only for writing; "" = keep
	PasswordSet bool     `json:"password_set"`
	ClearPass   bool     `json:"clear_password,omitempty"`
}

type MelderSettings struct {
	Available bool           `json:"available"`
	Error     string         `json:"error,omitempty"`
	File      string         `json:"file"`
	Unit      string         `json:"unit"`
	Channels  MelderChannels `json:"channels"`
}

type MelderTest struct {
	OK     bool   `json:"ok"`
	Output string `json:"output"`
}

// ---- app catalogue ----

type CatalogEnv struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Generated   bool   `json:"generated"` // secret created at install time
	Default     string `json:"default,omitempty"`
}

type CatalogApp struct {
	ID                string       `json:"id"`
	Name              string       `json:"name"`
	Description       string       `json:"description"`
	DescriptionEN     string       `json:"description_en"`
	LongDescription   string       `json:"long_description,omitempty"`
	LongDescriptionEN string       `json:"long_description_en,omitempty"`
	Category          string       `json:"category"`
	Synology          string       `json:"synology,omitempty"` // products this app replaces, comma separated
	Image             string       `json:"image"`
	WebPort           int          `json:"web_port"`
	WebPath           string       `json:"web_path,omitempty"`
	WebScheme         string       `json:"web_scheme"`
	MemoryMB          int          `json:"memory_mb"`
	License           string       `json:"license"`
	Homepage          string       `json:"homepage"`
	Ports             []string     `json:"ports"` // "8096/tcp"
	Folders           []string     `json:"folders"`
	Env               []CatalogEnv `json:"env"`
	Notice            string       `json:"notice,omitempty"`
	NoticeEN          string       `json:"notice_en,omitempty"`
	NeedsAck          bool         `json:"needs_ack"` // install only with accept_notice
	// TenantOK: the template is on the allow-list for tenants (docs/admin/tenants.md)
	TenantOK bool `json:"tenant_ok,omitempty"`
	// Arch: architectures the image exists for ("amd64", "arm64", "armv7"); empty = unknown.
	// RunsHere is false when Arch is known and does not contain the device architecture.
	Arch        []string       `json:"arch"`
	RunsHere    bool           `json:"runs_here"`
	Backup      *CatalogBackup `json:"backup,omitempty"` // nil = nothing special (the files are copied as they are)
	Installed   bool           `json:"installed"`
	DataPresent bool           `json:"data_present"` // app folder exists (also after removal without deletion)
	Dir         string         `json:"dir,omitempty"`
	InstalledAt int64          `json:"installed_at,omitempty"`
	Running     int            `json:"running"`
	Containers  int            `json:"containers"`
	Conflicts   []string       `json:"conflicts"` // ports in use
	// Customisation (single sign-on etc.): what the template promises and,
	// for installed apps, the result of the last run.
	// Gateway: nginx with HTTPS is in front of the app (HTTPSURL is its address)
	Gateway       bool                  `json:"gateway,omitempty"`
	HTTPSURL      string                `json:"https_url,omitempty"`
	SSOSupport    string                `json:"sso_support,omitempty"` // "yes", "manual" or "no"; "" = no information
	NoSSO         string                `json:"no_sso,omitempty"`
	NoSSOEN       string                `json:"no_sso_en,omitempty"`
	NoticeSSO     string                `json:"notice_sso,omitempty"`
	NoticeSSOEN   string                `json:"notice_sso_en,omitempty"`
	Customization *CatalogCustomization `json:"customization,omitempty"`
	// Service: the app has no web interface (game server); the ports are what players connect to
	Service *CatalogService `json:"service,omitempty"`
}

// CatalogService describes an app that is not reached by a web link.
type CatalogService struct {
	Kind  string               `json:"kind"` // "game", "service"
	Ports []CatalogServicePort `json:"ports"`
}

type CatalogServicePort struct {
	Proto  string `json:"proto"`
	Port   int    `json:"port"`
	Hint   string `json:"hint,omitempty"`
	HintEN string `json:"hint_en,omitempty"`
}

// KatalogSchritt is one step of a customisation run.
type CatalogStep struct {
	Name   string `json:"name"`
	Status string `json:"status"` // ok, schon, uebersprungen, fehler
	Text   string `json:"text,omitempty"`
}

// KatalogAnpassung is the state of the customisation of an installed app.
type CatalogCustomization struct {
	Adapter string `json:"adapter,omitempty"`
	// SSO: aktiv (sign-in with the portal account), lokal (local accounts
	// only), unvollstaendig (customisation failed, the app runs on),
	// keine (the app cannot do single sign-on), manuell (possible, not automated)
	SSO             string        `json:"sso"`
	Text            string        `json:"text,omitempty"`
	At              int64         `json:"time,omitempty"`
	RegistrationOff bool          `json:"registration_off,omitempty"`
	LocalOff        bool          `json:"local_off,omitempty"`
	Steps           []CatalogStep `json:"steps,omitempty"`
	Protocol        []string      `json:"protocol,omitempty"`
}

// CatalogBackup is the backup recipe of an app (display only; the work is done
// by ananas-app-dump before the Kopia run).
type CatalogBackup struct {
	DumpCommand string   `json:"dump_command,omitempty"`
	DumpService string   `json:"dump_service,omitempty"`
	DumpFile    string   `json:"dump_file,omitempty"`
	DumpNeeds   string   `json:"dump_needs,omitempty"`
	Exclude     []string `json:"exclude"`
	Quiesce     string   `json:"quiesce"` // none, stop, snapshot
	// Last dump (installed apps): from <app>/.app-dump.json
	LastDump *CatalogDumpState `json:"last_dump,omitempty"`
}

// CatalogDumpState is the result of the last ananas-app-dump run for one app.
type CatalogDumpState struct {
	Time int64 `json:"time"`
	OK   bool  `json:"ok"`
	// Skipped: nothing to dump at the moment (service not running, database file missing)
	Skipped bool   `json:"skipped,omitempty"`
	Size    int64  `json:"size_b"`
	Error   string `json:"error,omitempty"`
}

type Catalog struct {
	// HostArch is the architecture of this device: amd64, arm64 or armv7.
	HostArch  string       `json:"host_arch"`
	Available bool         `json:"available"`
	Error     string       `json:"error,omitempty"`
	AppsDir   string       `json:"apps_dir"`
	Apps      []CatalogApp `json:"apps"`
	// SSOAvailable: the sign-in service of the portal is set up (oidc.issuer)
	SSOAvailable bool   `json:"sso_available"`
	Issuer       string `json:"issuer,omitempty"`
}

// ---- system information ----

type BootAttempt struct {
	Present  bool   `json:"present"`
	Value    string `json:"value,omitempty"`
	Fallback bool   `json:"fallback"`
	Since    int64  `json:"since,omitempty"` // mtime of /run/ds218plus/startversuch
}

type DMI struct {
	Vendor   string `json:"vendor,omitempty"`
	Product  string `json:"product,omitempty"`
	Version  string `json:"version,omitempty"`
	Serial   string `json:"serial,omitempty"`
	Board    string `json:"board,omitempty"`
	BIOS     string `json:"bios,omitempty"`
	BIOSDate string `json:"bios_date,omitempty"`
}

type SystemDetails struct {
	Hostname    string      `json:"hostname"`
	OS          string      `json:"os"`
	Kernel      string      `json:"kernel"`
	Arch        string      `json:"arch"`
	CPUModel    string      `json:"cpu_model"`
	Cores       int         `json:"cores"`
	MemTotal    uint64      `json:"mem_total"`
	Uptime      float64     `json:"uptime"`
	BootTime    int64       `json:"boot_time"`
	Model       string      `json:"model"`
	DMI         DMI         `json:"dmi"`
	BootAttempt BootAttempt `json:"boot_attempt"`
	Version     string      `json:"portal_version"`
}

// VNCTarget is where the VNC server of a domain listens (always loopback).
type VNCTarget struct {
	Host string `json:"host"`
	Port int    `json:"port"`
}
