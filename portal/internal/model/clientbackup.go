package model

// Types of the PC backup (internal/clientbackup, docs/admin/client-backup.md).

// ClientRetention is the Kopia retention policy applied to all devices.
type ClientRetention struct {
	Daily   int `json:"daily"`
	Weekly  int `json:"weekly"`
	Monthly int `json:"monthly"`
}

// ClientBackupDevice is one PC or Mac with its own Kopia account.
// State: ok | stale | never | locked.
type ClientBackupDevice struct {
	Name         string `json:"name"`
	User         string `json:"user"` // name@host of the Kopia account
	OS           string `json:"os,omitempty"`
	Created      int64  `json:"created"`
	Locked       bool   `json:"locked"`
	LastSnapshot int64  `json:"last_snapshot"` // 0 = none yet
	AgeDays      int    `json:"age_days"`      // -1 = none yet
	Size         int64  `json:"size"`          // logical size of the newest snapshots
	Snapshots    int    `json:"snapshots"`
	State        string `json:"state"`
}

// ClientBackupServer is the repository server (a systemd unit, off by default).
type ClientBackupServer struct {
	Running     bool   `json:"running"`
	Listen      string `json:"listen"`
	Port        int    `json:"port"`
	URL         string `json:"url"`
	Fingerprint string `json:"fingerprint"` // SHA-256 of the certificate, "" until the first start
}

// ClientBackupOverview is what the page shows.
type ClientBackupOverview struct {
	Enabled    bool                 `json:"enabled"`
	KopiaFound bool                 `json:"kopia_found"`
	RepoReady  bool                 `json:"repo_ready"`
	RepoDir    string               `json:"repo_dir"`
	Server     ClientBackupServer   `json:"server"`
	Retention  ClientRetention      `json:"retention"`
	StaleDays  int                  `json:"stale_days"`
	Stale      int                  `json:"stale"`
	Devices    []ClientBackupDevice `json:"devices"`
	Error      string               `json:"error,omitempty"`
	Updated    int64                `json:"updated"`
}

// ClientBackupCreated is the answer to "create device" and "new password":
// the password is shown once and stored nowhere (Kopia keeps only a hash).
type ClientBackupCreated struct {
	Device   ClientBackupDevice `json:"device"`
	Password string             `json:"password"`
}

// ClientBackupSetup is a ready-made setup script for one device.
type ClientBackupSetup struct {
	Device      string `json:"device"`
	OS          string `json:"os"` // windows | macos | linux
	Filename    string `json:"filename"`
	Script      string `json:"script"`
	URL         string `json:"url"`
	Fingerprint string `json:"fingerprint"`
}
