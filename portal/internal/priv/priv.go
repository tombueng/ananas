// Package priv contains every operation that needs root. The web process
// (user nasportal) never does these itself: it asks the root helper
// (`nasportal helper`, unit nasportal-helper.service) over a Unix socket.
// The helper only knows the fixed operations below and validates every
// argument again, so a compromised web process cannot run arbitrary commands.
//
// For a single-process setup (helper.socket = "") the web process uses
// Direct itself and must run as root.
package priv

import (
	"bufio"
	"context"
	"os"
	"strings"
	"sync"
	"time"

	"nasportal/internal/access"
	"nasportal/internal/auth"
	"nasportal/internal/backup"
	"nasportal/internal/config"
	"nasportal/internal/docker"
	"nasportal/internal/fsx"
	"nasportal/internal/hardware"
	"nasportal/internal/jobs"
	"nasportal/internal/journal"
	"nasportal/internal/mailcheck"
	"nasportal/internal/model"
	"nasportal/internal/samba"
	"nasportal/internal/snapshots"
	"nasportal/internal/storage"
	"nasportal/internal/sysexec"
	"nasportal/internal/totp"
	"nasportal/internal/updates"
	"nasportal/internal/vms"
	"nasportal/internal/webauthn"
)

// Backend is the privileged API.
type Backend interface {
	Authenticate(ctx context.Context, user, password string) (model.Account, error)
	HardwareCommand(ctx context.Context, line string) error
	SMART(ctx context.Context, dev string) (model.SMART, error)
	BtrfsUsage(ctx context.Context, mount string) (model.Btrfs, error)
	DockerList(ctx context.Context) ([]model.Container, error)
	DockerAction(ctx context.Context, id, action string) error
	DockerLogs(ctx context.Context, id string, tail int) ([]string, error)
	VMList(ctx context.Context) ([]model.VM, error)
	VMAction(ctx context.Context, name, action string) error
	Updates(ctx context.Context) (model.Updates, error)
	SambaStatus(ctx context.Context) (model.SambaStatus, error)
	SnapshotList(ctx context.Context) ([]string, error)
	Journal(ctx context.Context, unit string, lines int) ([]model.LogLine, error)
	AdminBackend
}

// Operation names on the wire.
const (
	OpAuth         = "auth.verify"
	OpHWCommand    = "hw.command"
	OpSMART        = "storage.smart"
	OpBtrfs        = "storage.btrfs"
	OpDockerList   = "docker.list"
	OpDockerAction = "docker.action"
	OpDockerLogs   = "docker.logs"
	OpVMList       = "vm.list"
	OpVMAction     = "vm.action"
	OpUpdates      = "updates.status"
	OpSambaStatus  = "samba.status"
	OpSnapshotList = "snapshots.list"
	OpJournal      = "journal.read"
)

// Direct executes the operations in-process.
type Direct struct {
	cfg    config.Config
	files  auth.Files
	docker *docker.Client
	jobs   *jobs.Manager
	run    sysexec.Cmd
	// chownDir gives a folder to uid:gid (nil: fchown); tests replace it, they do not run as root
	chownDir func(d *fsx.Dir, uid, gid int) error
	totp     *totp.Store
	backup   *backup.Prober
	// sign-in origin rules (zugang.go), created on first use
	accessOnce sync.Once
	accessSvc  *access.Service
	// short-lived copy of app and VM states for the gateway pages (gateway.go)
	backing backingCache
	// VM snapshots (vmsnap.go)
	vmsnap vmSnapState
	// automatic updates page (autoupdate.go)
	autoUpd autoUpdateState
	// btrfs quotas (quotas.go)
	quota quotaState
	// multi-tenancy (tenants.go)
	tenants tenantState
	// websites (hosting.go)
	hosting hostingState
	// app progress counters (appprogress.go)
	progress appProgressState
	// storage assistant (storageassist.go)
	sassist storageAssistState
	// energy control centre (power.go)
	pwr powerState
	// memory page (memory.go)
	mem memoryState
	// tests: adjust the mail check service
	mailTweak func(*mailcheck.Service)
	// mailChecks are the start times of the mail checks of the last minute (rate limit, see mailAllow).
	mailMu     sync.Mutex
	mailChecks []time.Time
	// snapshot change summaries (snapdiff.go)
	sdiff snapdiffState
	// SFTP access of the device (sftp.go)
	sftpSt sftpState
	// cloud sync (cloudsync.go)
	cloudSyncSt cloudSyncState
	// log centre (logs.go)
	logs logsState
	// PC backup (clientbackup.go)
	cbackup clientBackupState
	// cloud backup (cloudbackup.go)
	cloud cloudBackupState
	// passkeys (passkeys.go), created on first use
	pkOnce  sync.Once
	pkStore *webauthn.Store
	pkSvc   *webauthn.Service
	pkErr   error
	// ConfigPath is passed to programs the helper starts later
	// (`nasportal net-rollback --config …`).
	ConfigPath string
}

func NewDirect(cfg config.Config) *Direct {
	return &Direct{cfg: cfg, files: auth.OSFiles{}, docker: docker.New(cfg.Docker.Socket),
		jobs: jobs.NewManager(cfg.Admin.JobsDir), run: sysexec.Run,
		totp: &totp.Store{Dir: cfg.Auth.TOTPDir}, backup: &backup.Prober{KeysDir: cfg.Backup.KeyDir}}
}

func (d *Direct) Authenticate(_ context.Context, user, password string) (model.Account, error) {
	acc, err := auth.Authenticate(d.files, user, password)
	if err == nil {
		acc.TOTP = d.totp.Enabled(acc.User)
		acc.Passkeys = d.cfg.Auth.Passkeys && d.passkeyStore().Count(acc.User) > 0
		acc.Origin = d.accessRule(acc.User)
	}
	return acc, err
}

func (d *Direct) HardwareCommand(_ context.Context, line string) error {
	return hardware.WriteCommand(d.cfg.Hardware.CmdFile, line, 3*time.Second)
}

func (d *Direct) SMART(ctx context.Context, dev string) (model.SMART, error) {
	return storage.Smart(ctx, dev)
}

func (d *Direct) BtrfsUsage(ctx context.Context, mount string) (model.Btrfs, error) {
	if !isMountOfType("/proc/self/mounts", mount, "btrfs") {
		return model.Btrfs{}, model.Errorf(model.KindInvalid, "%q is not a btrfs mount point", mount)
	}
	return storage.BtrfsUsage(ctx, mount)
}

func (d *Direct) DockerList(ctx context.Context) ([]model.Container, error) {
	return d.docker.List(ctx)
}

func (d *Direct) DockerAction(ctx context.Context, id, action string) error {
	return d.docker.Action(ctx, id, action)
}

func (d *Direct) DockerLogs(ctx context.Context, id string, tail int) ([]string, error) {
	return d.docker.Logs(ctx, id, tail)
}

func (d *Direct) VMList(ctx context.Context) ([]model.VM, error) {
	d.snapper().ResumePending(ctx) // a reboot cut short must not leave the VM off
	return vms.List(ctx, d.cfg.VMs.URI)
}

func (d *Direct) VMAction(ctx context.Context, name, action string) error {
	// per-VM switch: snapshot before the portal stops the VM (default off)
	if (action == "shutdown" || action == "reboot") && vms.ValidName(name) && d.snapper().AutoOn(name) {
		return d.snapper().StopWithSnapshot(ctx, name, action)
	}
	return vms.Action(ctx, d.cfg.VMs.URI, name, action)
}

func (d *Direct) Updates(ctx context.Context) (model.Updates, error) {
	return updates.Status(ctx, d.cfg.Updates.UnattendedLog), nil
}

// SambaStatus runs smbstatus --json.
func (d *Direct) SambaStatus(ctx context.Context) (model.SambaStatus, error) {
	return samba.Status(ctx)
}

// SnapshotList lists the configured snapshot directory (never a path from the caller).
func (d *Direct) SnapshotList(_ context.Context) ([]string, error) {
	if d.cfg.Snapshots.Dir == "" {
		return nil, model.Errorf(model.KindUnavailable, "snapshots are not configured")
	}
	return snapshots.List(d.cfg.Snapshots.Dir)
}

// Journal reads the journal of a unit from [services].units.
func (d *Direct) Journal(ctx context.Context, unit string, lines int) ([]model.LogLine, error) {
	return journal.Read(ctx, unit, lines, d.cfg.Services.Units)
}

func isMountOfType(mountsFile, point, fstype string) bool {
	f, err := os.Open(mountsFile)
	if err != nil {
		return false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fl := strings.Fields(sc.Text())
		if len(fl) >= 3 && fl[2] == fstype && strings.ReplaceAll(fl[1], `\040`, " ") == point {
			return true
		}
	}
	return false
}
