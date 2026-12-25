// Package cloudsync synchronises folders of this NAS with cloud storage through rclone (docs/admin/cloud-sync.md).
//
// It is NOT the cloud backup (internal/cloudbackup): that one writes Kopia snapshots into a repository, this one
// mirrors plain files.
//
// Design in short:
//   - Connections ("remotes") live only in /etc/ananas/rclone.conf (root, 0600). The portal never returns a
//     secret nor puts one into the audit log, a job output or an error text.
//   - Jobs (folder, direction, filters, limits, schedule) are kept in <StateDir>/cloudsync/jobs.json (no secrets).
//   - Every run is a systemd unit (ananas-cloudsync@<job>.service, optionally timer-started) that runs
//     `nasportal cloudsync run <job>` with low priority, resource limits and a read-only file system. The runner
//     builds the rclone command line from the stored job, so a timer needs nothing but the job name.
//   - Everything is off unless [cloudsync] enabled = true; the helper refuses every operation then.
package cloudsync

import (
	"sync"
	"time"

	"nasportal/internal/sysexec"
)

// Names, paths and limits.
const (
	// ConfPath is the only place connections live.
	ConfPath = "/etc/ananas/rclone.conf"
	// HostsDir holds the known_hosts file of SFTP connections (one file per connection).
	HostsDir = "/etc/ananas/rclone-hosts"
	// RcloneBin is the only rclone that is used. The portal never installs it.
	RcloneBin = "/usr/bin/rclone"
	// SelfBin is the portal binary the units run.
	SelfBin = "/usr/bin/nasportal"
	// DefaultStatusFile is the file for nasmelder.
	DefaultStatusFile = "/run/ananas/cloud-sync.json"
	// MinRAMMB: the function is offered from about 3 GB of RAM (small devices never get it).
	MinRAMMB = 3000
	// InstallHint is what the page shows when rclone is missing.
	InstallHint = "sudo apt install rclone"

	// UnitPrefix names the units: ananas-cloudsync@<job>.service / .timer, ananas-cloudsync-dry-<job>.service.
	UnitPrefix = "ananas-cloudsync"

	MaxRemotes    = 30
	MaxJobs       = 50
	LogLines      = 200
	KeptRuns      = 10
	MaxPatterns   = 20
	DryFilesShown = 50
	// DryRunMaxAge: a dry run older than this does not count for arming a mirror job.
	DryRunMaxAge = 7 * 24 * time.Hour

	DefaultTransfers  = 2
	DefaultCheckers   = 4
	DefaultBwlimit    = "07:00,5M 23:00,off"
	DefaultDeletePct  = 10
	DefaultDeleteFile = 100
)

// Directions of a job.
const (
	DirUpload   = "upload"   // rclone copy NAS -> cloud (never deletes)
	DirMirror   = "mirror"   // rclone sync NAS -> cloud (deletes in the cloud, guarded)
	DirDownload = "download" // rclone copy cloud -> NAS (writes only into the chosen NAS folder)
)

// Service manages connections and jobs.
type Service struct {
	// Root is "/" (empty means "/"); tests use a directory.
	Root string
	// StateDir is the state folder of the root helper; the module uses <StateDir>/cloudsync.
	StateDir string
	// Run starts short programs (rclone obscure, rclone lsd, systemctl, systemd-run). Never a shell.
	Run sysexec.Cmd
	// Volume is the data volume (/volume1); everything offered must be below it.
	Volume string
	// Shares lists the Samba shares with a fixed folder.
	Shares func() ([]ShareDef, error)
	// StatusFile is the file for nasmelder; "" = do not write.
	StatusFile string
	// ConfigPath is the portal's configuration the units pass on (--config).
	ConfigPath string
	// RAMMB returns the physical memory in MB; nil = read /proc/meminfo below Root.
	RAMMB func() int
	// Rclone is the program path; "" = RcloneBin (relative to Root for the existence check).
	Rclone string
	// Stream runs rclone for a job run; nil = the real one (tests replace it).
	Stream StreamFunc
	Now    func() time.Time

	mu sync.Mutex
}

// ShareDef is a Samba share as far as this module needs it.
type ShareDef struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// Finding is a note or a reason why a change is refused; the page translates Code.
type Finding struct {
	Code string         `json:"code"`
	Args map[string]any `json:"args,omitempty"`
}

// Step is one thing a change does.
type Step struct {
	Code string         `json:"code"`
	Args map[string]any `json:"args,omitempty"`
}

// Actions of a Request.
const (
	ActRemoteSave   = "remote_save"
	ActRemoteDelete = "remote_delete"
	ActJobSave      = "job_save"
	ActJobDelete    = "job_delete"
	ActJobArm       = "job_arm"
	ActJobDisarm    = "job_disarm"
	ActJobRun       = "job_run"
	ActJobDryRun    = "job_dryrun"
	ActJobCancel    = "job_cancel"
)

// Request is one change.
type Request struct {
	Action string       `json:"action"`
	Name   string       `json:"name,omitempty"` // remote_delete, job_delete, job_arm, ... : the connection or job
	Remote *RemoteInput `json:"remote,omitempty"`
	Job    *JobInput    `json:"job,omitempty"`
}

// RemoteInput is the form of a connection. Secrets are only in Credentials (an object the audit log always masks);
// an empty secret on a change keeps the stored one. Nothing of it is ever returned.
type RemoteInput struct {
	Name        string            `json:"name"`
	Type        string            `json:"type"`
	Create      bool              `json:"create,omitempty"`
	Options     map[string]string `json:"options,omitempty"`
	Credentials map[string]string `json:"credentials,omitempty"`
}

// JobInput is the form of a job.
type JobInput struct {
	Name      string `json:"name"`
	Create    bool   `json:"create,omitempty"`
	Comment   string `json:"comment,omitempty"`
	Direction string `json:"direction"`
	Share     string `json:"share"`
	Path      string `json:"path,omitempty"`
	Remote    string `json:"remote"`
	// RemotePath is the folder in the cloud ("bucket/folder" for S3 and B2).
	RemotePath       string   `json:"remote_path,omitempty"`
	Include          []string `json:"include,omitempty"`
	Exclude          []string `json:"exclude,omitempty"`
	MaxSize          string   `json:"max_size,omitempty"`
	MinAge           string   `json:"min_age,omitempty"`
	Bwlimit          string   `json:"bwlimit,omitempty"`
	Transfers        int      `json:"transfers,omitempty"`
	Checkers         int      `json:"checkers,omitempty"`
	Schedule         Schedule `json:"schedule"`
	MaxDeletePercent int      `json:"max_delete_percent,omitempty"`
	MaxDeleteFiles   int      `json:"max_delete_files,omitempty"`
	// BackupDir: deleted and overwritten files go to <path>-deleted/<date> instead of being lost (mirror, default on).
	BackupDir *bool `json:"backup_dir,omitempty"`
}

// Schedule: Kind none, daily or weekly. Time is HH:MM, Day mon..sun (weekly).
type Schedule struct {
	Kind string `json:"kind"`
	Time string `json:"time,omitempty"`
	Day  string `json:"day,omitempty"`
}

// Job is a stored job. Local is the folder of the NAS with all links resolved.
type Job struct {
	Name             string   `json:"name"`
	Comment          string   `json:"comment,omitempty"`
	Direction        string   `json:"direction"`
	Share            string   `json:"share"`
	Path             string   `json:"path,omitempty"`
	Local            string   `json:"local"`
	Remote           string   `json:"remote"`
	RemotePath       string   `json:"remote_path,omitempty"`
	Include          []string `json:"include,omitempty"`
	Exclude          []string `json:"exclude,omitempty"`
	MaxSize          string   `json:"max_size,omitempty"`
	MinAge           string   `json:"min_age,omitempty"`
	Bwlimit          string   `json:"bwlimit"`
	Transfers        int      `json:"transfers"`
	Checkers         int      `json:"checkers"`
	Schedule         Schedule `json:"schedule"`
	MaxDeletePercent int      `json:"max_delete_percent"`
	MaxDeleteFiles   int      `json:"max_delete_files"`
	BackupDir        bool     `json:"backup_dir"`
	// Armed: a mirror job was released after a dry run was seen. Only mirror jobs need it.
	Armed    bool  `json:"armed"`
	Created  int64 `json:"created"`
	Modified int64 `json:"modified"`
}

// State is what the module keeps (<StateDir>/cloudsync/jobs.json, 0600). No secrets.
type State struct {
	Version int   `json:"version"`
	Jobs    []Job `json:"jobs"`
}

// RemoteMeta is what the portal remembers about a connection besides rclone.conf (no secrets).
type RemoteMeta struct {
	Bucket   string      `json:"bucket,omitempty"`
	Created  int64       `json:"created,omitempty"`
	LastTest *TestResult `json:"last_test,omitempty"`
}

// TestResult is the answer of a connection test. Message is shortened and cleaned of secrets.
type TestResult struct {
	OK       bool     `json:"ok"`
	Time     int64    `json:"time"`
	Duration float64  `json:"duration"`
	Message  string   `json:"message,omitempty"`
	Entries  []string `json:"entries,omitempty"`
}

// Plan is the dry run of a Request. Confirm is the text that Apply wants back.
type Plan struct {
	Title    string    `json:"title"`
	Confirm  string    `json:"confirm"`
	Steps    []Step    `json:"steps"`
	Warnings []Finding `json:"warnings"`
	Blockers []Finding `json:"blockers"`
	OK       bool      `json:"ok"`
}

// RunRecord is one run of a job (real or dry).
type RunRecord struct {
	ID      string `json:"id"`
	Mode    string `json:"mode"`    // run, dry
	Trigger string `json:"trigger"` // manual, schedule
	Start   int64  `json:"start"`
	End     int64  `json:"end,omitempty"`
	// Result: running, ok, error, aborted, skipped.
	Result         string `json:"result"`
	DurationS      int    `json:"duration_s"`
	Bytes          int64  `json:"bytes"`
	Transfers      int    `json:"transfers"`
	Checks         int    `json:"checks"`
	Deletes        int    `json:"deletes"`
	Errors         int    `json:"errors"`
	ChecksumErrors int    `json:"checksum_errors"`
	LastError      string `json:"last_error,omitempty"`
	ExitCode       int    `json:"exit_code"`
	// MaxDelete is the limit that was passed for this run (mirror), -1 = none.
	MaxDelete int `json:"max_delete"`
}

// DryFile is one line of a dry run.
type DryFile struct {
	Kind string `json:"kind"` // new, changed, delete
	Path string `json:"path"`
	Size int64  `json:"size"`
}

// DryRun is the result of the last dry run of a job.
type DryRun struct {
	Job         string `json:"job"`
	Direction   string `json:"direction"`
	Fingerprint string `json:"fingerprint"`
	Time        int64  `json:"time"`
	DurationS   int    `json:"duration_s"`
	// Result: ok or error.
	Result    string    `json:"result"`
	Error     string    `json:"error,omitempty"`
	New       int       `json:"new"`
	Changed   int       `json:"changed"`
	Delete    int       `json:"delete"`
	Bytes     int64     `json:"bytes"`
	DestFiles int64     `json:"dest_files"`
	MaxDelete int       `json:"max_delete"`
	Exceeds   bool      `json:"exceeds"`
	Files     []DryFile `json:"files"`
}

// RemoteView is a connection as the page shows it: never a secret, only whether one is stored.
type RemoteView struct {
	Name    string            `json:"name"`
	Type    string            `json:"type"`
	Managed bool              `json:"managed"` // a type the form supports; others are listed only
	Options map[string]string `json:"options"`
	// Has says for each secret field whether a value is stored.
	Has      map[string]bool `json:"has"`
	Bucket   string          `json:"bucket,omitempty"`
	UsedBy   []string        `json:"used_by"`
	Created  int64           `json:"created,omitempty"`
	LastTest *TestResult     `json:"last_test,omitempty"`
}

// JobView is a job as the page shows it.
type JobView struct {
	Job
	// State: idle, running, dry_running, disabled (mirror, not armed).
	State   string     `json:"state"`
	CanRun  bool       `json:"can_run"`
	Last    *RunRecord `json:"last,omitempty"`
	Dry     *DryRun    `json:"dry,omitempty"`
	DryFits bool       `json:"dry_fits"` // the stored dry run belongs to the job as it is now and is not too old
	Next    string     `json:"next,omitempty"`
	Problem []Finding  `json:"problems,omitempty"`
	Target  string     `json:"target"`
}

// ShareInfo is a folder source the page offers.
type ShareInfo struct {
	Name    string `json:"name"`
	Path    string `json:"path,omitempty"`
	Offered bool   `json:"offered"`
	Why     string `json:"why,omitempty"`
}

// RcloneInfo tells whether rclone is there.
type RcloneInfo struct {
	Installed bool   `json:"installed"`
	Path      string `json:"path"`
	Version   string `json:"version,omitempty"`
	Hint      string `json:"hint,omitempty"`
}

// Status is everything the page shows.
type Status struct {
	Enabled  bool         `json:"enabled"`
	RAMMB    int          `json:"ram_mb"`
	RAMOK    bool         `json:"ram_ok"`
	Rclone   RcloneInfo   `json:"rclone"`
	Remotes  []RemoteView `json:"remotes"`
	Jobs     []JobView    `json:"jobs"`
	Shares   []ShareInfo  `json:"shares"`
	Types    []TypeSpec   `json:"types"`
	Limits   Limits       `json:"limits"`
	Defaults Defaults     `json:"defaults"`
}

// Limits tells the page the numbers the helper enforces.
type Limits struct {
	Remotes  int `json:"remotes"`
	Jobs     int `json:"jobs"`
	Patterns int `json:"patterns"`
}

// Defaults are the values a new job starts with.
type Defaults struct {
	Bwlimit          string `json:"bwlimit"`
	Transfers        int    `json:"transfers"`
	Checkers         int    `json:"checkers"`
	MaxDeletePercent int    `json:"max_delete_percent"`
	MaxDeleteFiles   int    `json:"max_delete_files"`
}

// LogView is the log of one run of a job.
type LogView struct {
	Job     string      `json:"job"`
	Run     *RunRecord  `json:"run,omitempty"`
	Lines   []string    `json:"lines"`
	Runs    []RunRecord `json:"runs"`
	Running bool        `json:"running"`
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) volume() string {
	if s.Volume != "" {
		return s.Volume
	}
	return "/volume1"
}

func (s *Service) rclone() string {
	if s.Rclone != "" {
		return s.Rclone
	}
	return RcloneBin
}
