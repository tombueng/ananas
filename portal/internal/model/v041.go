package model

// Types for two-factor login (TOTP) and backup status.

// TOTPStatus describes the second factor of the logged-in user.
type TOTPStatus struct {
	Enabled      bool  `json:"enabled"`
	Required     bool  `json:"required"` // a group in auth.totp_required_groups
	Pending      bool  `json:"pending"`  // setup started, not yet confirmed
	ConfirmedAt  int64 `json:"confirmed_at,omitempty"`
	RecoveryLeft int   `json:"recovery_left"` // unused recovery codes
}

// TOTPStart is the answer of the setup start: shown once.
type TOTPStart struct {
	Secret  string `json:"secret"` // base32, for manual entry
	URI     string `json:"uri"`    // otpauth://totp/…
	SVG     string `json:"svg,omitempty"`
	Expires int64  `json:"expires"` // the pending setup is discarded after this time
}

// TOTPConfirm returns the recovery codes – only once, they are stored hashed.
type TOTPConfirm struct {
	RecoveryCodes []string `json:"recovery_codes"`
}

// TOTPResult tells which factor was accepted at login.
type TOTPResult struct {
	Factor       string `json:"factor"` // totp or recovery
	RecoveryLeft int    `json:"recovery_left"`
}

// ---- backup status ----

type BackupLogin struct {
	Time   int64  `json:"time"`
	IP     string `json:"ip,omitempty"`
	Method string `json:"method,omitempty"` // publickey, password …
}

type BackupSnapshots struct {
	Share  string `json:"share"`
	Count  int    `json:"count"`
	Newest int64  `json:"newest,omitempty"`
	Stale  bool   `json:"stale"`
	Error  string `json:"error,omitempty"`
}

// BackupReceive is one incoming backup (another site writes into a folder here).
type BackupReceive struct {
	Name       string           `json:"name"`
	Path       string           `json:"path"`
	Account    string           `json:"account"`
	Present    bool             `json:"present"`
	Size       *int64           `json:"size"`        // bytes on disk (like du -s); null = not yet measured
	LastChange int64            `json:"last_change"` // newest mtime below the folder
	Files      int64            `json:"files"`
	MeasuredAt int64            `json:"measured_at,omitempty"`
	Measuring  bool             `json:"measuring"` // a measurement is running in the background
	Keys       int              `json:"keys"`      // keys in /etc/ssh/sicherung/<account>.keys
	KeysFile   string           `json:"keys_file"`
	LastLogin  *BackupLogin     `json:"last_login"`
	Snapshots  *BackupSnapshots `json:"snapshots,omitempty"`
	Errors     []string         `json:"errors,omitempty"`
}

type BackupSend struct {
	Configured bool     `json:"configured"`
	Note       string   `json:"note"`
	NoteEN     string   `json:"note_en"`
	Targets    []string `json:"targets"`
}

// Backup is the answer of /api/backup.
type Backup struct {
	Receive []BackupReceive `json:"receive"`
	Send    BackupSend      `json:"send"`
}

// ---- energy schedules ----

type EnergySchedule struct {
	ID       string `json:"id"`
	Action   string `json:"action"` // reboot, poweroff or sleep
	Calendar string `json:"calendar"`
	Mode     string `json:"mode,omitempty"` // sleep: suspend or poweroff
	Wake     string `json:"wake,omitempty"` // sleep: wake-up time HH:MM
	Label    string `json:"label"`
	Timer    string `json:"timer"`
	Active   string `json:"active"` // timer state (active, inactive …)
	Next     int64  `json:"next,omitempty"`
	Last     int64  `json:"last,omitempty"`
}

type EnergyNext struct {
	ID     string `json:"id,omitempty"`
	Action string `json:"action"`
	Time   int64  `json:"time"`
	Source string `json:"source"` // schedule, or shutdown (a shutdown scheduled with "shutdown -r <time>")
	Label  string `json:"label,omitempty"`
}

type EnergyWake struct {
	Available  bool   `json:"available"`
	RTCPresent bool   `json:"rtc_present"`
	Reason     string `json:"reason"`
	ReasonEN   string `json:"reason_en"`
}

type Energy struct {
	Schedules []EnergySchedule `json:"schedules"`
	Next      *EnergyNext      `json:"next"`
	Wake      EnergyWake       `json:"wake"`
	Max       int              `json:"max"`
}

type EnergyCheck struct {
	Calendar   string  `json:"calendar"`
	Normalized string  `json:"normalized"`
	Next       []int64 `json:"next"` // up to 3 coming times; empty = never
}

// ---- container image updates ----

// ImageInfo is what the helper reports about the image of a container.
type ImageInfo struct {
	Container   string   `json:"container"`
	Project     string   `json:"project,omitempty"`
	Service     string   `json:"service,omitempty"`
	State       string   `json:"state"`
	Image       string   `json:"image"` // reference as the container uses it
	ImageID     string   `json:"image_id"`
	RepoDigests []string `json:"repo_digests"`
	OS          string   `json:"os,omitempty"`
	Arch        string   `json:"arch,omitempty"`
	Variant     string   `json:"variant,omitempty"`
}

// ImageUpdate is the result for one container.
type ImageUpdate struct {
	Container    string `json:"container"`
	Project      string `json:"project,omitempty"`
	Service      string `json:"service,omitempty"`
	Image        string `json:"image"`
	Status       string `json:"status"` // current, update, unknown, local, pinned, pending
	Reason       string `json:"reason,omitempty"`
	LocalDigest  string `json:"local_digest,omitempty"`
	Method       string `json:"method,omitempty"` // digest (RepoDigests) or image_id (no RepoDigests, e.g. docker load)
	RemoteDigest string `json:"remote_digest,omitempty"`
	Checked      int64  `json:"checked,omitempty"`
	UpdateSince  int64  `json:"update_since,omitempty"`
}

type ImageStack struct {
	Name       string `json:"name"`
	Containers int    `json:"containers"`
	Updates    int    `json:"updates"`
	Unknown    int    `json:"unknown"`
}

type ImageUpdates struct {
	Available  bool           `json:"available"`
	Error      string         `json:"error,omitempty"`
	Checking   bool           `json:"checking"`
	LastCheck  int64          `json:"last_check,omitempty"`
	NextCheck  int64          `json:"next_check,omitempty"`
	CacheHours int            `json:"cache_hours"`
	Counts     map[string]int `json:"counts"`
	Containers []ImageUpdate  `json:"containers"`
	Stacks     []ImageStack   `json:"stacks"`
}

// ImageDetection is a newly found update (for the timeline).
type ImageDetection struct {
	Time      int64  `json:"time"`
	Image     string `json:"image"`
	Container string `json:"container"`
	Project   string `json:"project,omitempty"`
	Digest    string `json:"digest"`
}

// ---- network settings with rollback ----

// NetSettings are the editable IPv4 settings of the bridge.
type NetSettings struct {
	Mode     string   `json:"mode"`              // static or dhcp
	Address  string   `json:"address,omitempty"` // 192.168.1.52/24 (static)
	Gateway  string   `json:"gateway,omitempty"`
	DNS      []string `json:"dns"`
	Hostname string   `json:"hostname"`
	MTU      int      `json:"mtu,omitempty"` // 0 = not set (1500)
}

type NetAttached struct {
	Kind   string `json:"kind"` // vm or container
	Name   string `json:"name"`
	Detail string `json:"detail,omitempty"`
}

type NetFileDiff struct {
	File    string `json:"file"`
	Changed bool   `json:"changed"`
	Diff    string `json:"diff"` // unified diff, empty if unchanged
	After   string `json:"after"`
}

type NetPending struct {
	ID         string      `json:"id"`
	Created    int64       `json:"created"`
	Deadline   int64       `json:"deadline"` // automatic rollback after this time unless confirmed
	By         string      `json:"by"`
	Settings   NetSettings `json:"settings"`
	Previous   NetSettings `json:"previous"`
	NewAddress string      `json:"new_address,omitempty"` // IP to confirm from; "" with DHCP
}

type NetConfig struct {
	Available      bool          `json:"available"`
	Error          string        `json:"error,omitempty"`
	Interface      string        `json:"interface"`
	Files          []string      `json:"files"`
	Editable       bool          `json:"editable"`
	Reason         string        `json:"reason,omitempty"` // why the files cannot be edited here
	Current        NetSettings   `json:"current"`
	Attached       []NetAttached `json:"attached"`
	Notes          []string      `json:"notes"`
	ConfirmSeconds int           `json:"confirm_seconds"`
	Pending        *NetPending   `json:"pending"`
}

type NetPreview struct {
	Settings       NetSettings   `json:"settings"`
	Files          []NetFileDiff `json:"files"`
	HostnameChange bool          `json:"hostname_change"`
	AddressChange  bool          `json:"address_change"`
	NewURL         string        `json:"new_url,omitempty"`
	Warnings       []string      `json:"warnings"`
	Notes          []string      `json:"notes"`
	Attached       []NetAttached `json:"attached"`
	ConfirmSeconds int           `json:"confirm_seconds"`
}

type NetApply struct {
	Pending    NetPending `json:"pending"`
	Token      string     `json:"token"` // needed for the confirmation from the new address (shown once)
	ConfirmURL string     `json:"confirm_url,omitempty"`
	Notes      []string   `json:"notes"`
}

// ---- setup checklist ----

// SetupCheck is the result of one check.
type SetupCheck struct {
	Done    bool   `json:"done"`
	Unknown bool   `json:"unknown"`          // could not be checked (timeout, tool missing …)
	Absent  bool   `json:"absent,omitempty"` // the app is not installed: the point is left out
	Hint    string `json:"hint,omitempty"`
	HintEN  string `json:"hint_en,omitempty"`
}

// SetupItem is one point of the checklist.
type SetupItem struct {
	ID       string `json:"id"`
	Key      string `json:"key"` // i18n key prefix, e.g. setup.totp (.title/.text)
	Title    string `json:"title"`
	TitleEN  string `json:"title_en"`
	Text     string `json:"text"`
	TextEN   string `json:"text_en"`
	Done     bool   `json:"done"`
	Unknown  bool   `json:"unknown"`
	Link     string `json:"link,omitempty"`
	External bool   `json:"external"`
	Hint     string `json:"hint,omitempty"`
	HintEN   string `json:"hint_en,omitempty"`
	Hidden   bool   `json:"hidden"`
	Checked  int64  `json:"checked"`
}

type Setup struct {
	Items   []SetupItem `json:"items"`
	Done    int         `json:"done"`
	Open    int         `json:"open"` // not done, not unknown, not hidden
	Unknown int         `json:"unknown"`
	Hidden  int         `json:"hidden"`
	Total   int         `json:"total"`
}

// ---- account status ----

// AccountStatus is checked for every session.
type AccountStatus struct {
	User    string   `json:"user"`
	Exists  bool     `json:"exists"`
	Locked  bool     `json:"locked"`
	Expired bool     `json:"expired"`
	Groups  []string `json:"groups"`
	// UID from passwd (0 = unknown or root): regular accounts are 1000-59999.
	UID int `json:"uid,omitempty"`
	// Name is the full name from the GECOS field (OIDC claim "name").
	Name string `json:"name,omitempty"`
	// Herkunft: where the account may sign in from; nil = from everywhere
	Origin *LoginRule `json:"origin,omitempty"`
	// Fingerprints of the password hash and the TOTP secret: a trusted device stays
	// valid only while both are unchanged. Truncated SHA-256 with a fixed prefix;
	// they reveal neither. TOTPFP is "" without TOTP.
	PwFP   string `json:"pw_fp,omitempty"`
	TOTPFP string `json:"totp_fp,omitempty"`
}

// ---- passkeys (WebAuthn) ----

// Passkey is a registered passkey as the account page shows it.
type Passkey struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Created    int64    `json:"created"`
	LastUsed   int64    `json:"last_used,omitempty"`
	Synced     bool     `json:"synced,omitempty"` // may be copied to other devices (backup eligible)
	UV         bool     `json:"uv,omitempty"`     // registered with user verification
	Transports []string `json:"transports,omitempty"`
}

// PasskeyList is the answer of GET /api/account/passkeys.
type PasskeyList struct {
	Enabled  bool      `json:"enabled"` // [auth] passkeys
	Passkeys []Passkey `json:"passkeys"`
	Max      int       `json:"max"`
	// UserVerification is "preferred" or "required".
	UserVerification string `json:"user_verification,omitempty"`
	// PasswordRequired: deleting needs the password (the login is not fresh).
	PasswordRequired bool `json:"password_required,omitempty"`
	// Required: the user's group needs a second factor (totp_required_groups).
	Required bool `json:"required,omitempty"`
}

// PasskeyLogin is the result of a verified assertion.
type PasskeyLogin struct {
	User string `json:"user"`
	// UV: the authenticator verified the user (PIN, biometrics): the passkey
	// then counts as two factors.
	UV     bool   `json:"uv"`
	Name   string `json:"name"`
	CredID string `json:"credential"`
	Synced bool   `json:"synced,omitempty"`
}
