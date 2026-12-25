package model

// Types for the administration functions.

// Actor is the logged-in user on whose behalf an action runs.
type Actor struct {
	User string `json:"user"`
	IP   string `json:"ip"`
	// Tenant is the tenant the action happens in ("" = device level, tenants
	// switched off or not entered). ActingAs is set when a sysadmin entered the
	// tenant and acts as its administrator ("admin").
	Tenant   string `json:"tenant,omitempty"`
	ActingAs string `json:"acting_as,omitempty"`
}

// AuditEntry is one line of /var/log/nasportal/audit.log.
type AuditEntry struct {
	Time   string         `json:"time"`
	User   string         `json:"user"`
	IP     string         `json:"ip"`
	Action string         `json:"action"`
	Params map[string]any `json:"params,omitempty"`
	Result string         `json:"result"` // ok, error
	// Tenant and ActingAs: see Actor (tenants.md); both omitted for device-level actions.
	Tenant   string `json:"tenant,omitempty"`
	ActingAs string `json:"acting_as,omitempty"`
	Error    string `json:"error,omitempty"`
	JobID    string `json:"job,omitempty"`
}

// JobInfo describes a background job (apt upgrade, recursive ACLs, ...).
type JobInfo struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Title   string `json:"title"`
	User    string `json:"user,omitempty"`
	State   string `json:"state"` // running, ok, failed
	Started int64  `json:"started"`
	Ended   int64  `json:"ended,omitempty"`
	Exit    int    `json:"exit"`
	Error   string `json:"error,omitempty"`
	Lines   int    `json:"lines"` // total number of output lines so far
	// Progress read from the job output (internal/jobs): compose project, phase
	// (download, install, stop, restart, run), step n of m with its name, seconds the
	// step has taken and overall percent (the running step counts half).
	Project  string  `json:"project,omitempty"`
	Phase    string  `json:"phase,omitempty"`
	Step     int     `json:"step,omitempty"`
	Steps    int     `json:"steps,omitempty"`
	StepName string  `json:"step_name,omitempty"`
	Seconds  int     `json:"seconds,omitempty"`
	Progress float64 `json:"progress,omitempty"`
	// Fixed: the runner reports its own percentage ("##progress N"); the step guess is not used.
	Fixed bool `json:"-"`
}

// JobOutput is a slice of job output starting at line From.
type JobOutput struct {
	Job   JobInfo  `json:"job"`
	From  int      `json:"from"`
	Lines []string `json:"lines"`
}

// JobRef is returned by actions that start a background job.
type JobRef struct {
	Job    string `json:"job"`
	Target string `json:"target,omitempty"`
	// generated initial passwords, shown once (catalogue install)
	Credentials []Credential `json:"credentials,omitempty"`
}

// Credential is a generated value the user has to note down.
type Credential struct {
	Name        string `json:"name"`
	Value       string `json:"value"`
	Description string `json:"description,omitempty"`
}

// ---- accounts ----

type User struct {
	Name     string   `json:"name"`
	UID      int      `json:"uid"`
	GID      int      `json:"gid"`
	FullName string   `json:"full_name,omitempty"`
	Home     string   `json:"home"`
	Shell    string   `json:"shell"`
	SSH      bool     `json:"ssh"`
	Groups   []string `json:"groups"`
	Locked   bool     `json:"locked"`
	NoPass   bool     `json:"no_password"`
	Samba    bool     `json:"samba"`          // has a Samba password
	SambaOff bool     `json:"samba_disabled"` // Samba account disabled
	Admin    bool     `json:"admin"`
	// Herkunft: where the user may sign in from; nil = from everywhere
	Origin *LoginRule `json:"origin,omitempty"`
}

type Group struct {
	Name      string   `json:"name"`
	GID       int      `json:"gid"`
	Members   []string `json:"members"`
	System    bool     `json:"system"`    // gid < 1000
	Protected bool     `json:"protected"` // may not be deleted
	Primary   int      `json:"primary"`   // number of users with this primary group
}

type Accounts struct {
	Available   bool     `json:"available"`
	Error       string   `json:"error,omitempty"`
	Users       []User   `json:"users"`
	Groups      []Group  `json:"groups"`
	AdminGroups []string `json:"admin_groups"`
	Assignable  []string `json:"assignable"` // groups that may be given to users
	NextUID     int      `json:"next_uid"`
	MinPassword int      `json:"min_password"`
	HomeBase    string   `json:"home_base"`
	Me          string   `json:"me"` // the logged-in user (filled by the web layer)
	// HerkunftVorgabe is the rule new users get; Herkunft the class of this request (web layer)
	OriginDefault *LoginRule `json:"origin_default,omitempty"`
}

type NewUser struct {
	Name     string   `json:"name"`
	FullName string   `json:"full_name"`
	Password string   `json:"password"`
	Groups   []string `json:"groups"`
	SSH      bool     `json:"ssh"`
}

// ---- share management ----

// ShareSpec is what the share form edits.
type ShareSpec struct {
	Name       string   `json:"name"`
	Comment    string   `json:"comment"`
	Browseable bool     `json:"browseable"`
	ReadOnly   bool     `json:"read_only"`
	Recycle    bool     `json:"recycle"`
	ShadowCopy bool     `json:"shadow_copy"`
	ValidUsers []string `json:"valid_users"`
	// Time Machine target (SMB, vfs fruit). Off = the parameters are removed
	// again; the vfs modules stay.
	TimeMachine        bool   `json:"time_machine"`
	TimeMachineMaxSize string `json:"time_machine_max_size,omitempty"` // "500G", "2T"; "" = unlimited
	// NFS export (NFSv4, /etc/exports.d). nil = leave the export as it is.
	NFS *NFSSpec `json:"nfs,omitempty"`
}

// NFSSpec is the NFS export of one share. no_subtree_check is fixed; root_squash
// unless AllSquash is set.
type NFSSpec struct {
	Enabled  bool     `json:"enabled"`
	Clients  []string `json:"clients"` // CIDR list, required when enabled; no "*"
	ReadOnly bool     `json:"read_only"`
	// ConfirmRW must be true to save a read-write export: NFSv4 with sec=sys
	// trusts the user id the client claims, so every device of a listed
	// network can read and change the files of any user.
	ConfirmRW bool `json:"confirm_rw,omitempty"`
	// AllSquash maps every client user to one unprivileged account (all_squash
	// instead of root_squash): a client can no longer pose as another user.
	// AnonUID/AnonGID (1..65534; 0 = server default "nobody") name that account.
	AllSquash bool `json:"all_squash,omitempty"`
	AnonUID   int  `json:"anon_uid,omitempty"`
	AnonGID   int  `json:"anon_gid,omitempty"`
}

// SharePreview is what a save would write, without writing anything.
type SharePreview struct {
	Share      string `json:"share"`
	SMB        string `json:"smb"`                   // share section text
	NFS        string `json:"nfs,omitempty"`         // exports file ("" = no export)
	NFSFile    string `json:"nfs_file,omitempty"`    // path of the exports file
	NFSMissing bool   `json:"nfs_missing,omitempty"` // nfs-kernel-server is not installed
}

// ACLEntry is one permission line for a share root.
type ACLEntry struct {
	Type string `json:"type"` // user, group
	Name string `json:"name"`
	Perm string `json:"perm"` // rw, r, none
}

type ShareACL struct {
	Path    string     `json:"path"`
	Owner   string     `json:"owner"`
	Group   string     `json:"group"`
	Mode    string     `json:"mode"`
	Entries []ACLEntry `json:"entries"`
	Default bool       `json:"default"` // default ACL present
}

type SambaManage struct {
	Migrated   bool     `json:"migrated"`
	Managed    []string `json:"managed"` // shares that live in freigaben.d
	SharesDir  string   `json:"shares_dir"`
	Volume     string   `json:"volume"`
	Protected  []string `json:"protected"`
	CanMigrate bool     `json:"can_migrate"`
	Reason     string   `json:"reason,omitempty"`
}

// ---- snapshots ----

type SnapEntry struct {
	Name  string `json:"name"`
	Type  string `json:"type"` // dir, file, link, other
	Size  int64  `json:"size"`
	MTime int64  `json:"mtime"`
	// Subvolume: a nested btrfs subvolume; its content is not part of the snapshot.
	Subvolume bool `json:"subvolume,omitempty"`
}

type SnapListing struct {
	Snapshot  string      `json:"snapshot"`
	Path      string      `json:"path"`
	Entries   []SnapEntry `json:"entries"`
	Truncated bool        `json:"truncated"`
	LivePath  string      `json:"live_path,omitempty"`
	// Subvolume: this empty folder stands for a nested subvolume (not part of the snapshot).
	Subvolume bool `json:"subvolume,omitempty"`
	// Skipped entries could not be read; Warning says why.
	Skipped int    `json:"skipped,omitempty"`
	Warning string `json:"warning,omitempty"`
}

// ---- system ----

type RebootSettings struct {
	File          string `json:"file"`
	AutoReboot    bool   `json:"auto_reboot"`
	AutoRebootSet bool   `json:"auto_reboot_set"`
	Time          string `json:"time"`
	Error         string `json:"error,omitempty"`
}

type Task struct {
	Timer       string `json:"timer"`
	Unit        string `json:"unit"`
	Description string `json:"description"`
	Found       bool   `json:"found"`
	Enabled     string `json:"enabled"` // UnitFileState of the timer
	Active      string `json:"active"`  // ActiveState of the timer
	Last        int64  `json:"last,omitempty"`
	Next        int64  `json:"next,omitempty"`
	Result      string `json:"result,omitempty"` // Result of the service
	ExitStatus  int    `json:"exit_status"`
	Running     bool   `json:"running"`
}

type ScrubStatus struct {
	Mount    string `json:"mount"`
	Running  bool   `json:"running"`
	Status   string `json:"status,omitempty"`
	Started  string `json:"started,omitempty"`
	Duration string `json:"duration,omitempty"`
	Progress string `json:"progress,omitempty"`
	Errors   string `json:"errors,omitempty"`
	Error    string `json:"error,omitempty"`
}

type SelfTest struct {
	Running   bool   `json:"running"`
	Remaining int    `json:"remaining,omitempty"` // percent
	LastType  string `json:"last_type,omitempty"`
	LastState string `json:"last_status,omitempty"`
	LastOK    *bool  `json:"last_passed,omitempty"`
	LastHours int64  `json:"last_hours,omitempty"`
}

type Stack struct {
	Name       string      `json:"name"`
	Dir        string      `json:"dir"`
	File       string      `json:"file"`
	Containers []Container `json:"containers"`
	Running    int         `json:"running"`
}
