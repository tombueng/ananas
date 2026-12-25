// Package sftp gives people outside the home network SFTP access to single shares or folders of this NAS
// (docs/admin/sftp.md).
//
// A second OpenSSH daemon (ananas-sftp.service, own port, host key and configuration below /etc/ananas-sftp)
// accepts only the listed accounts and runs nothing but internal-sftp in a chroot (/srv/ananas-sftp/<account>).
// Offered folders appear there as bind mounts inside the unit's mount namespace; read-only is enforced by the
// mount. The accounts are real Linux accounts, so file rights and ACLs apply unchanged. Off unless [sftp]
// enabled = true. Every change is planned, confirmed with the plan title, runs as a job and can be undone once.
package sftp

import (
	"sync"
	"time"

	"nasportal/internal/sysexec"
)

// Names, paths and limits.
const (
	// DefaultPort is the port of the second sshd.
	DefaultPort = 2023

	// UnitName is the systemd unit of the second sshd.
	UnitName = "ananas-sftp.service"

	// Files and folders the module owns (relative to Service.Root).
	confDir    = "etc/ananas-sftp"
	confFile   = "etc/ananas-sftp/sshd_config"
	keysDir    = "etc/ananas-sftp/keys"
	hostKey    = "etc/ananas-sftp/ssh_host_ed25519_key"
	unitFile   = "etc/systemd/system/" + UnitName
	chrootBase = "srv/ananas-sftp"

	MaxAccounts = 50
	MaxGrants   = 20
	MaxKeys     = 10
	LogKept     = 100
	logScan     = 4000
	commentMax  = 80
)

// Service reads and changes the SFTP access.
type Service struct {
	// Root is "/" (empty means "/"); tests use a directory.
	Root string
	// StateDir is the folder of the root helper; the module uses <StateDir>/sftp.
	StateDir string
	// Run starts programs (sshd -t, ssh-keygen, systemctl, journalctl, ss, setpriv). Never a shell.
	Run sysexec.Cmd
	// Port of the second sshd; 0 = DefaultPort.
	Port int
	// Passwords allows password logins at all ([sftp] passwords). Off: keys only.
	Passwords bool
	// Volume is the data volume (/volume1); everything offered must be below it.
	Volume string
	// Shares lists the Samba shares with a fixed folder.
	Shares func() ([]ShareDef, error)
	// Users lists the Linux accounts of the device.
	Users func() ([]UserDef, error)
	// Exposure reads (never changes) the router's port forwards; nil = unknown.
	Exposure func(port int) Exposure
	// Owner is the uid that must own the chroot tree (0; tests use their own uid).
	Owner int
	Now   func() time.Time

	mu sync.Mutex
}

// ShareDef is a Samba share as far as this module needs it.
type ShareDef struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	ForceUser string `json:"force_user,omitempty"`
	ReadOnly  bool   `json:"read_only,omitempty"`
	// Access rules of the share (smb.conf): lists of "name", "@group", "+group", "&group" entries.
	ValidUsers   []string `json:"valid_users,omitempty"`
	InvalidUsers []string `json:"invalid_users,omitempty"`
	ReadList     []string `json:"read_list,omitempty"`
	WriteList    []string `json:"write_list,omitempty"`
	// Veto patterns ("veto files") and the host rules, which only warn: SFTP does not follow them.
	Veto       []string `json:"veto,omitempty"`
	HostsAllow []string `json:"hosts_allow,omitempty"`
	HostsDeny  []string `json:"hosts_deny,omitempty"`
}

// UserDef is a Linux account.
type UserDef struct {
	Name   string
	UID    int
	GID    int
	Groups []string
	Locked bool
}

// Key is a validated public key; the key itself is not part of any answer, only its fingerprint.
type Key struct {
	Line        string `json:"line"`
	Type        string `json:"type"`
	Bits        int    `json:"bits"`
	Fingerprint string `json:"fingerprint"`
	Comment     string `json:"comment,omitempty"`
}

// Grant is one folder an account may use. Name is how the client sees it (the folder in the chroot).
type Grant struct {
	Share string `json:"share"`
	// Path is a folder below the share, "" = the whole share. For the share "homes" it is below the own home.
	Path string `json:"path,omitempty"`
	Name string `json:"name,omitempty"`
	// Write: read and write; otherwise read only.
	Write bool `json:"write"`
}

// Account is one SFTP account. Name is the Linux account.
type Account struct {
	Name     string  `json:"name"`
	Comment  string  `json:"comment,omitempty"`
	Keys     []Key   `json:"keys"`
	Password bool    `json:"password"`
	Active   bool    `json:"active"`
	Expires  string  `json:"expires,omitempty"` // YYYY-MM-DD, last day
	Grants   []Grant `json:"grants"`
	Created  string  `json:"created"`
}

// State is what the module keeps (<StateDir>/sftp/accounts.json, 0600).
type State struct {
	Version int `json:"version"`
	// ServiceOn: the administrator started the access. It only runs while at least one account can log in.
	ServiceOn bool      `json:"service_on"`
	Accounts  []Account `json:"accounts"`
}

// Exposure says whether the router forwards the port to this device. The portal only reads it and never opens anything.
type Exposure struct {
	// State: unknown, forwarded, not_forwarded, other_device.
	State    string `json:"state"`
	External int    `json:"external,omitempty"`
	Target   string `json:"target,omitempty"`
}

// Finding is a note or a reason why a change is refused; the page translates Code.
type Finding struct {
	Code string         `json:"code"`
	Args map[string]any `json:"args,omitempty"`
}

// Step is one thing the change does.
type Step struct {
	Code string         `json:"code"`
	Args map[string]any `json:"args,omitempty"`
}

// MountView is what an account sees at one place of its chroot.
type MountView struct {
	// Name is the folder the client sees; Source the folder on the device; Mode "ro" or "rw".
	Name   string `json:"name"`
	Share  string `json:"share"`
	Source string `json:"source,omitempty"`
	Mode   string `json:"mode"`
	// Access is what the account's own file rights allow there: rw, r, none, unknown (not checked).
	Access string `json:"access,omitempty"`
	// Problems: why this folder is not offered (empty = offered).
	Problems []Finding `json:"problems,omitempty"`
}

// Request is one change. Action: account_save, account_delete, service_on, service_off, test.
type Request struct {
	Action  string        `json:"action"`
	Name    string        `json:"name,omitempty"` // account_delete, test
	Account *AccountInput `json:"account,omitempty"`
}

// AccountInput is the form of an account. Keys are never returned; AddKeys are public key lines, RemoveKeys fingerprints.
type AccountInput struct {
	Name       string   `json:"name"`
	Create     bool     `json:"create,omitempty"`
	Comment    string   `json:"comment,omitempty"`
	AddKeys    []string `json:"add_keys,omitempty"`
	RemoveKeys []string `json:"remove_keys,omitempty"`
	Password   bool     `json:"password"`
	Active     bool     `json:"active"`
	Expires    string   `json:"expires,omitempty"`
	Grants     []Grant  `json:"grants"`
}

// Plan is the dry run of a Request. Confirm is the text that Apply wants back.
type Plan struct {
	Title    string      `json:"title"`
	Confirm  string      `json:"confirm"`
	Steps    []Step      `json:"steps"`
	Warnings []Finding   `json:"warnings"`
	Blockers []Finding   `json:"blockers"`
	Mounts   []MountView `json:"mounts,omitempty"`
	OK       bool        `json:"ok"`
}

// RevertInfo describes the change that "undo" would take back.
type RevertInfo struct {
	Title string `json:"title"`
	Time  int64  `json:"time"`
	User  string `json:"user"`
}

// ServiceInfo is the state of the second sshd.
type ServiceInfo struct {
	Installed bool   `json:"installed"` // the unit file exists
	Active    string `json:"active"`    // active, inactive, failed, activating, unknown
	Enabled   bool   `json:"enabled"`
	Desired   bool   `json:"desired"` // the administrator wants it running
}

// AccountView is an account as the page shows it. State: active, disabled, expired, idle (no key), user_missing, user_refused.
type AccountView struct {
	Name      string      `json:"name"`
	Comment   string      `json:"comment,omitempty"`
	Keys      []KeyView   `json:"keys"`
	Password  bool        `json:"password"`
	Active    bool        `json:"active"`
	Expires   string      `json:"expires,omitempty"`
	State     string      `json:"state"`
	Grants    []Grant     `json:"grants"`
	Mounts    []MountView `json:"mounts"`
	LastLogin string      `json:"last_login,omitempty"`
	Created   string      `json:"created"`
}

// KeyView is a key without the key.
type KeyView struct {
	Type        string `json:"type"`
	Bits        int    `json:"bits"`
	Fingerprint string `json:"fingerprint"`
	Comment     string `json:"comment,omitempty"`
}

// ShareInfo is a folder source the page offers.
type ShareInfo struct {
	Name      string `json:"name"`
	Path      string `json:"path,omitempty"`
	ForceUser string `json:"force_user,omitempty"`
	// Offered: false = cannot be offered (system folder, unsupported name, ...); Why is the reason code.
	Offered bool   `json:"offered"`
	Why     string `json:"why,omitempty"`
	Own     bool   `json:"own,omitempty"` // "homes": each account sees only its own home
}

// Status is everything the page shows.
type Status struct {
	Enabled     bool          `json:"enabled"`
	Port        int           `json:"port"`
	Passwords   bool          `json:"passwords"`
	Service     ServiceInfo   `json:"service"`
	HostKey     string        `json:"host_key,omitempty"`
	Connections int           `json:"connections"` // -1 = not known
	Accounts    []AccountView `json:"accounts"`
	Shares      []ShareInfo   `json:"shares"`
	Users       []string      `json:"users"` // accounts that could be given SFTP access
	Exposure    Exposure      `json:"exposure"`
	Findings    []Finding     `json:"findings"`
	Revert      *RevertInfo   `json:"revert,omitempty"`
	Max         Limits        `json:"max"`
	Recent      []LogEntry    `json:"recent"`
}

// Limits tells the page the numbers the helper enforces.
type Limits struct {
	Accounts int `json:"accounts"`
	Grants   int `json:"grants"`
	Keys     int `json:"keys"`
}

// LogEntry is one sign-in event of the second sshd.
type LogEntry struct {
	Time string `json:"time"`
	// Result: accepted, failed, unknown_user, denied.
	Result      string `json:"result"`
	Account     string `json:"account"`
	IP          string `json:"ip"`
	Method      string `json:"method,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) port() int {
	if s.Port > 0 {
		return s.Port
	}
	return DefaultPort
}

func (s *Service) volume() string {
	if s.Volume != "" {
		return s.Volume
	}
	return "/volume1"
}
