package priv

// Administration operations. Every operation below is listed in
// adminOps; anything else is refused. Mutating operations are written to the
// audit log with the acting portal user, parameters (passwords removed) and
// the result.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"nasportal/internal/accounts"
	"nasportal/internal/audit"
	"nasportal/internal/files"
	"nasportal/internal/hosting"
	"nasportal/internal/jobs"
	"nasportal/internal/model"
	"nasportal/internal/samba"
	"nasportal/internal/snapshots"
	"nasportal/internal/stacks"
	"nasportal/internal/storage"
	"nasportal/internal/sysexec"
	"nasportal/internal/system"
	"nasportal/internal/tenant"
	"nasportal/internal/webauthn"
)

// ---------------- actor ----------------

type actorKey struct{}

// WithActor attaches the logged-in user to a context.
func WithActor(ctx context.Context, a model.Actor) context.Context {
	return context.WithValue(ctx, actorKey{}, a)
}

// ActorFrom returns the user attached by WithActor.
func ActorFrom(ctx context.Context) (model.Actor, bool) {
	a, ok := ctx.Value(actorKey{}).(model.Actor)
	return a, ok
}

func actorOf(ctx context.Context) model.Actor {
	a, _ := ActorFrom(ctx)
	return a
}

// ---------------- arguments ----------------

// Args is the argument object of all administration operations.
type Args struct {
	Name       string           `json:"name,omitempty"`
	Password   string           `json:"password,omitempty"`
	Action     string           `json:"action,omitempty"`
	Kind       string           `json:"kind,omitempty"`
	Path       string           `json:"path,omitempty"`
	Snapshot   string           `json:"snapshot,omitempty"`
	Mount      string           `json:"mount,omitempty"`
	Device     string           `json:"device,omitempty"`
	Timer      string           `json:"timer,omitempty"`
	Confirm    string           `json:"confirm,omitempty"`
	Time       string           `json:"time,omitempty"`
	ID         string           `json:"id,omitempty"`
	From       int              `json:"from,omitempty"`
	Lines      int              `json:"lines,omitempty"`
	Lock       bool             `json:"lock,omitempty"`
	SSH        bool             `json:"ssh,omitempty"`
	Recursive  bool             `json:"recursive,omitempty"`
	DeleteHome bool             `json:"delete_home,omitempty"`
	Groups     []string         `json:"groups,omitempty"`
	Spec       *model.ShareSpec `json:"spec,omitempty"`
	ACL        []model.ACLEntry `json:"acl,omitempty"`
	User       *model.NewUser   `json:"user,omitempty"`
	// timeline, nasmelder, catalogue
	Since      int64                 `json:"since,omitempty"`
	Channel    string                `json:"channel,omitempty"`
	Channels   *model.MelderChannels `json:"channels,omitempty"`
	Accept     bool                  `json:"accept,omitempty"`
	DeleteData bool                  `json:"delete_data,omitempty"`
	// two-factor login, backups
	Code        string `json:"code,omitempty"`
	RemoveImage bool   `json:"remove_image,omitempty"`
	// energy schedules, network
	Calendar string             `json:"calendar,omitempty"`
	Label    string             `json:"label,omitempty"`
	Net      *model.NetSettings `json:"net,omitempty"`
	Token    string             `json:"token,omitempty"`
	LocalIP  string             `json:"local_ip,omitempty"`
	// single sign-on audit
	OIDC *model.OIDCEvent `json:"oidc_event,omitempty"`
	// trusted-device audit
	DeviceEv *model.DeviceEvent `json:"device_event,omitempty"`
	// apps of the sign-in service (oidcclients.go)
	OIDCClient *OIDCClientSpec `json:"oidc_client,omitempty"`
	// guided assistants (assistenten.go)
	Assistant *AssistantArgs `json:"assistant,omitempty"`
	// app gateway (gateway.go): the service or defaults as JSON
	Gateway json.RawMessage `json:"gateway,omitempty"`
	// task manager (prozesse.go)
	Process *ProcessArgs `json:"process,omitempty"`
	// VM snapshots and clones (vmsnap.go)
	VMSnap *VMSnapArgs `json:"vm_snap,omitempty"`
	// Home Assistant OS assistant (vmhaos.go)
	HAOS *model.HAOSParams `json:"haos,omitempty"`
	// automatic updates page (autoupdate.go)
	AutoUpdate *AutoUpdateArgs `json:"auto_update,omitempty"`
	// btrfs quotas (quotas.go)
	Quota *QuotaArgs `json:"quota,omitempty"`
	// multi-tenancy (tenants.go)
	Tenant *tenant.Request `json:"tenant,omitempty"`
	// websites (hosting.go)
	Hosting *hosting.Request `json:"hosting,omitempty"`
	// storage assistant (storageassist.go)
	StorageAssist *StorageAssistArgs `json:"storage_assist,omitempty"`
	// mail readiness check (mail.go)
	Mail *MailArgs `json:"mail,omitempty"`
	// memory page (memory.go)
	Memory *MemoryArgs `json:"memory,omitempty"`
	// snapshot change summaries (snapdiff.go)
	Snapdiff *SnapdiffArgs `json:"snapdiff,omitempty"`
	// SFTP access of the device (sftp.go)
	SFTP *SFTPArgs `json:"sftp,omitempty"`
	// cloud sync (cloudsync.go)
	CloudSync *CloudSyncArgs `json:"cloudsync,omitempty"`
	Logs      *LogsArgs      `json:"logs,omitempty"`
	// storage assistant 2: disk manager, new volume, replace, shrink (storagemanager.go)
	StorageManager *StorageOpArgs `json:"storage_manager,omitempty"`
	// PC backup (clientbackup.go)
	ClientBackup *ClientBackupArgs `json:"client_backup,omitempty"`
	// cloud backup (cloudbackup.go)
	CloudBackup *CloudBackupArgs `json:"cloud_backup,omitempty"`
	// file explorer (dateien.go)
	File *files.Job `json:"file,omitempty"`
	// sign-in origin and tunnel exposure (zugang.go)
	Origin      *model.LoginRule   `json:"origin,omitempty"`
	OriginEvent *model.OriginEvent `json:"origin_event,omitempty"`
	Level       string             `json:"level,omitempty"`
	Class       string             `json:"class,omitempty"`
	// firewall guard (guard.go)
	Guard *GuardArgs `json:"guard,omitempty"`
	// energy control centre (power.go)
	Power *PowerArgs `json:"power,omitempty"`
	// passkeys (passkeys.go)
	PasskeyReg    *webauthn.RegistrationResponse `json:"passkey_reg,omitempty"`
	PasskeyAssert *webauthn.AssertionResponse    `json:"passkey_assert,omitempty"`
}

// AdminBackend is the privileged administration API.
type AdminBackend interface {
	AuditTail(ctx context.Context, n int) ([]model.AuditEntry, error)
	JobList(ctx context.Context) ([]model.JobInfo, error)
	JobGet(ctx context.Context, id string, from int) (model.JobOutput, error)

	Accounts(ctx context.Context) (model.Accounts, error)
	UserCreate(ctx context.Context, u model.NewUser) error
	UserPassword(ctx context.Context, name, password string) error
	UserLock(ctx context.Context, name string, lock bool) error
	UserGroups(ctx context.Context, name string, groups []string) error
	UserSSH(ctx context.Context, name string, ssh bool) error
	UserDelete(ctx context.Context, name string, deleteHome bool, confirm string) (model.JobRef, error)
	GroupCreate(ctx context.Context, name string) error
	GroupDelete(ctx context.Context, name string) error

	SambaManageStatus(ctx context.Context) (model.SambaManage, error)
	SambaMigrate(ctx context.Context) error
	ShareCreate(ctx context.Context, spec model.ShareSpec, acl []model.ACLEntry) error
	ShareUpdate(ctx context.Context, spec model.ShareSpec) error
	ShareRemove(ctx context.Context, name string) error
	ShareDeleteData(ctx context.Context, name, confirm string) error
	ShareACL(ctx context.Context, name string) (model.ShareACL, error)
	SharePreview(ctx context.Context, spec model.ShareSpec) (model.SharePreview, error)
	ShareSetACL(ctx context.Context, name string, acl []model.ACLEntry, recursive bool) (model.JobRef, error)

	SnapshotBrowse(ctx context.Context, snap, path string) (model.SnapListing, error)
	SnapshotRestore(ctx context.Context, snap, path string) (model.JobRef, error)
	SnapshotCreate(ctx context.Context, share string) (model.JobRef, error)
	SnapshotBtrbk(ctx context.Context) (model.JobRef, error)

	SystemUpgrade(ctx context.Context) (model.JobRef, error)
	SystemPower(ctx context.Context, action string) error
	RebootTimeSet(ctx context.Context, hhmm string) error
	TaskAction(ctx context.Context, timer, action string) error

	ScrubStatus(ctx context.Context, mount string) (model.ScrubStatus, error)
	ScrubAction(ctx context.Context, mount, action string) error
	SmartTest(ctx context.Context, dev, kind string) error
	Fstrim(ctx context.Context) (model.JobRef, error)

	StackList(ctx context.Context) ([]model.Stack, error)
	StackAction(ctx context.Context, name, action string) (model.JobRef, error)

	V04Backend
	V041Backend
	V042Backend
	V051Backend
	V052Backend
	V060Backend
	V061Backend
	PasskeyBackend
	GatewayBackend
	CatalogCustomizationBackend
	StorageAssistBackend
	StorageManagerBackend
	AppProgressBackend
	PushBackend
	PowerBackend
}

// ---------------- registry ----------------

type opDef struct {
	mutating bool
	fn       func(ctx context.Context, b Backend, a Args) (any, error) // nil = handled by Server.special
}

func none(err error) (any, error) { return nil, err }

var adminOps = map[string]opDef{
	"audit.read": {false, nil},
	"job.list":   {false, func(ctx context.Context, b Backend, a Args) (any, error) { return b.JobList(ctx) }},
	"job.get":    {false, func(ctx context.Context, b Backend, a Args) (any, error) { return b.JobGet(ctx, a.ID, a.From) }},

	"accounts.list": {false, func(ctx context.Context, b Backend, a Args) (any, error) { return b.Accounts(ctx) }},
	"user.create": {true, func(ctx context.Context, b Backend, a Args) (any, error) {
		if a.User == nil {
			return nil, model.Errorf(model.KindInvalid, "missing user")
		}
		return none(b.UserCreate(ctx, *a.User))
	}},
	"user.password": {true, func(ctx context.Context, b Backend, a Args) (any, error) {
		return none(b.UserPassword(ctx, a.Name, a.Password))
	}},
	"user.lock": {true, func(ctx context.Context, b Backend, a Args) (any, error) {
		return none(b.UserLock(ctx, a.Name, a.Lock))
	}},
	"user.groups": {true, func(ctx context.Context, b Backend, a Args) (any, error) {
		return none(b.UserGroups(ctx, a.Name, a.Groups))
	}},
	"user.ssh": {true, func(ctx context.Context, b Backend, a Args) (any, error) { return none(b.UserSSH(ctx, a.Name, a.SSH)) }},
	"user.delete": {true, func(ctx context.Context, b Backend, a Args) (any, error) {
		return b.UserDelete(ctx, a.Name, a.DeleteHome, a.Confirm)
	}},
	"group.create": {true, func(ctx context.Context, b Backend, a Args) (any, error) { return none(b.GroupCreate(ctx, a.Name)) }},
	"group.delete": {true, func(ctx context.Context, b Backend, a Args) (any, error) { return none(b.GroupDelete(ctx, a.Name)) }},

	"samba.manage_status": {false, func(ctx context.Context, b Backend, a Args) (any, error) { return b.SambaManageStatus(ctx) }},
	"samba.migrate":       {true, func(ctx context.Context, b Backend, a Args) (any, error) { return none(b.SambaMigrate(ctx)) }},
	"share.create": {true, func(ctx context.Context, b Backend, a Args) (any, error) {
		if a.Spec == nil {
			return nil, model.Errorf(model.KindInvalid, "missing share")
		}
		return none(b.ShareCreate(ctx, *a.Spec, a.ACL))
	}},
	"share.update": {true, func(ctx context.Context, b Backend, a Args) (any, error) {
		if a.Spec == nil {
			return nil, model.Errorf(model.KindInvalid, "missing share")
		}
		return none(b.ShareUpdate(ctx, *a.Spec))
	}},
	"share.remove": {true, func(ctx context.Context, b Backend, a Args) (any, error) { return none(b.ShareRemove(ctx, a.Name)) }},
	"share.delete_data": {true, func(ctx context.Context, b Backend, a Args) (any, error) {
		return none(b.ShareDeleteData(ctx, a.Name, a.Confirm))
	}},
	"share.preview": {false, func(ctx context.Context, b Backend, a Args) (any, error) {
		if a.Spec == nil {
			return nil, model.Errorf(model.KindInvalid, "missing share")
		}
		return b.SharePreview(ctx, *a.Spec)
	}},
	"share.acl": {false, func(ctx context.Context, b Backend, a Args) (any, error) { return b.ShareACL(ctx, a.Name) }},
	"share.set_acl": {true, func(ctx context.Context, b Backend, a Args) (any, error) {
		return b.ShareSetACL(ctx, a.Name, a.ACL, a.Recursive)
	}},

	"snapshot.browse": {false, func(ctx context.Context, b Backend, a Args) (any, error) {
		return b.SnapshotBrowse(ctx, a.Snapshot, a.Path)
	}},
	"snapshot.restore": {true, func(ctx context.Context, b Backend, a Args) (any, error) {
		return b.SnapshotRestore(ctx, a.Snapshot, a.Path)
	}},
	"snapshot.create": {true, func(ctx context.Context, b Backend, a Args) (any, error) { return b.SnapshotCreate(ctx, a.Name) }},
	"snapshot.btrbk":  {true, func(ctx context.Context, b Backend, a Args) (any, error) { return b.SnapshotBtrbk(ctx) }},

	"system.upgrade":     {true, func(ctx context.Context, b Backend, a Args) (any, error) { return b.SystemUpgrade(ctx) }},
	"system.power":       {true, func(ctx context.Context, b Backend, a Args) (any, error) { return none(b.SystemPower(ctx, a.Action)) }},
	"system.reboot_time": {true, func(ctx context.Context, b Backend, a Args) (any, error) { return none(b.RebootTimeSet(ctx, a.Time)) }},
	"task.action": {true, func(ctx context.Context, b Backend, a Args) (any, error) {
		return none(b.TaskAction(ctx, a.Timer, a.Action))
	}},

	"storage.scrub_status": {false, func(ctx context.Context, b Backend, a Args) (any, error) { return b.ScrubStatus(ctx, a.Mount) }},
	"storage.scrub": {true, func(ctx context.Context, b Backend, a Args) (any, error) {
		return none(b.ScrubAction(ctx, a.Mount, a.Action))
	}},
	"storage.smart_test": {true, func(ctx context.Context, b Backend, a Args) (any, error) {
		return none(b.SmartTest(ctx, a.Device, a.Kind))
	}},
	"storage.fstrim": {true, func(ctx context.Context, b Backend, a Args) (any, error) { return b.Fstrim(ctx) }},

	"stacks.list":  {false, func(ctx context.Context, b Backend, a Args) (any, error) { return b.StackList(ctx) }},
	"stack.action": {true, func(ctx context.Context, b Backend, a Args) (any, error) { return b.StackAction(ctx, a.Name, a.Action) }},
}

// mutating operations that are audited as well
var legacyMutating = map[string]bool{OpHWCommand: true, OpDockerAction: true, OpVMAction: true}

// legacyOps maps the legacy (German) operation names to the current ones; the helper
// accepts both, the audit log gets the new one.
var legacyOps = map[string]string{
	"tunnel.vorschau": "tunnel.preview", "tunnel.anwenden": "tunnel.apply", "tunnel.bestaetigen": "tunnel.confirm",
	"tunnel.zurueck": "tunnel.revert", "tunnel.vorbereiten": "tunnel.prepare",
	"herkunft.setzen": "origin.set", "herkunft.vorgabe": "origin.default", "herkunft.zuruecksetzen": "origin.reset",
	"herkunft.audit": "origin.audit", "geraet.audit": "device.audit",
	"katalog.install": "catalog.install", "katalog.remove": "catalog.remove", "katalog.list": "catalog.list",
	"katalog.nachlauf": "catalog.postrun",
	"datei.loeschen":   "file.delete", "datei.verschieben": "file.move", "datei.umbenennen": "file.rename",
	"datei.schreiben": "file.write", "datei.ordner": "file.folder", "datei.kopieren": "file.copy",
	"sicherung.pause": "backup.pause", "sicherung.status": "backup.status", "sicherung.lauf": "backup.run",
}

// Ops lists all operation names (documentation, tests).
func Ops() []string {
	var out []string
	for k := range adminOps {
		out = append(out, k)
	}
	return out
}

func (s *Server) special(ctx context.Context, op string, a Args) (any, error) {
	switch op {
	case "audit.read":
		if s.Audit == nil {
			return []model.AuditEntry{}, nil
		}
		return s.Audit.Tail(a.Lines)
	}
	return nil, model.Errorf(model.KindInvalid, "unknown operation %q", op)
}

// dispatchAudited runs an operation and writes mutating ones to the audit log.
func (s *Server) dispatchAudited(ctx context.Context, req request, pid int32) (any, error) {
	if n, ok := legacyOps[req.Op]; ok {
		req.Op = n // a portal of the German-named versions talks to this helper
	}
	data, err := s.dispatch(ctx, req, pid)
	if req.Op == OpAuth {
		s.auditLogin(ctx, req.Args, data, err)
		return data, err
	}
	if req.Op == OpTOTPVerify {
		s.auditTOTP(ctx, req.Args, data, err)
		return data, err
	}
	if strings.HasPrefix(req.Op, "passkey.") {
		s.auditPasskey(ctx, req, data, err)
		return data, err
	}
	mut := legacyMutating[req.Op]
	if op, ok := adminOps[req.Op]; ok {
		mut = op.mutating
	}
	if mut && s.Audit != nil {
		var params map[string]any
		_ = json.Unmarshal(req.Args, &params)
		job := ""
		if ref, ok := data.(model.JobRef); ok {
			job = ref.Job
		}
		if aerr := s.Audit.Write(actorOf(ctx), req.Op, params, err, job); aerr != nil {
			s.logf("audit log: %v", aerr)
		}
		s.logf("action %s by %q: err=%v", req.Op, actorOf(ctx).User, err)
	}
	return data, err
}

// callLocal runs an operation in-process (single-process mode).
func (s *Server) callLocal(ctx context.Context, op string, args, out any) error {
	req := request{Op: op}
	if args != nil {
		b, err := json.Marshal(args)
		if err != nil {
			return err
		}
		req.Args = b
	}
	data, err := s.dispatchAudited(ctx, req, int32(os.Getpid()))
	if err != nil {
		if model.KindOf(err) == model.KindInternal {
			return &model.Error{Kind: model.KindInternal, Msg: err.Error()}
		}
		return err
	}
	if out != nil && data != nil {
		b, err := json.Marshal(data)
		if err != nil {
			return err
		}
		return json.Unmarshal(b, out)
	}
	return nil
}

// NewLocal returns a Client that runs the helper's code in this process
// (helper.socket = ""; the portal must then run as root).
func NewLocal(d *Direct, log *audit.Log) Client {
	return Client{local: &Server{Backend: d, AllowGID: -1, Audit: log}}
}

// ---------------- client ----------------

func callT[T any](c Client, ctx context.Context, op string, args any) (T, error) {
	var out T
	err := c.call(ctx, op, args, &out)
	return out, err
}

func (c Client) AuditTail(ctx context.Context, n int) ([]model.AuditEntry, error) {
	return callT[[]model.AuditEntry](c, ctx, "audit.read", Args{Lines: n})
}
func (c Client) JobList(ctx context.Context) ([]model.JobInfo, error) {
	return callT[[]model.JobInfo](c, ctx, "job.list", nil)
}
func (c Client) JobGet(ctx context.Context, id string, from int) (model.JobOutput, error) {
	return callT[model.JobOutput](c, ctx, "job.get", Args{ID: id, From: from})
}
func (c Client) Accounts(ctx context.Context) (model.Accounts, error) {
	return callT[model.Accounts](c, ctx, "accounts.list", nil)
}
func (c Client) UserCreate(ctx context.Context, u model.NewUser) error {
	return c.call(ctx, "user.create", Args{User: &u}, nil)
}
func (c Client) UserPassword(ctx context.Context, name, pw string) error {
	return c.call(ctx, "user.password", Args{Name: name, Password: pw}, nil)
}
func (c Client) UserLock(ctx context.Context, name string, lock bool) error {
	return c.call(ctx, "user.lock", Args{Name: name, Lock: lock}, nil)
}
func (c Client) UserGroups(ctx context.Context, name string, groups []string) error {
	if groups == nil {
		groups = []string{}
	}
	return c.call(ctx, "user.groups", Args{Name: name, Groups: groups}, nil)
}
func (c Client) UserSSH(ctx context.Context, name string, ssh bool) error {
	return c.call(ctx, "user.ssh", Args{Name: name, SSH: ssh}, nil)
}
func (c Client) UserDelete(ctx context.Context, name string, deleteHome bool, confirm string) (model.JobRef, error) {
	return callT[model.JobRef](c, ctx, "user.delete", Args{Name: name, DeleteHome: deleteHome, Confirm: confirm})
}
func (c Client) GroupCreate(ctx context.Context, name string) error {
	return c.call(ctx, "group.create", Args{Name: name}, nil)
}
func (c Client) GroupDelete(ctx context.Context, name string) error {
	return c.call(ctx, "group.delete", Args{Name: name}, nil)
}
func (c Client) SambaManageStatus(ctx context.Context) (model.SambaManage, error) {
	return callT[model.SambaManage](c, ctx, "samba.manage_status", nil)
}
func (c Client) SambaMigrate(ctx context.Context) error {
	return c.call(ctx, "samba.migrate", nil, nil)
}
func (c Client) ShareCreate(ctx context.Context, spec model.ShareSpec, acl []model.ACLEntry) error {
	return c.call(ctx, "share.create", Args{Spec: &spec, ACL: acl}, nil)
}
func (c Client) ShareUpdate(ctx context.Context, spec model.ShareSpec) error {
	return c.call(ctx, "share.update", Args{Spec: &spec}, nil)
}
func (c Client) ShareRemove(ctx context.Context, name string) error {
	return c.call(ctx, "share.remove", Args{Name: name}, nil)
}
func (c Client) ShareDeleteData(ctx context.Context, name, confirm string) error {
	return c.call(ctx, "share.delete_data", Args{Name: name, Confirm: confirm}, nil)
}
func (c Client) SharePreview(ctx context.Context, spec model.ShareSpec) (model.SharePreview, error) {
	return callT[model.SharePreview](c, ctx, "share.preview", Args{Spec: &spec})
}
func (c Client) ShareACL(ctx context.Context, name string) (model.ShareACL, error) {
	return callT[model.ShareACL](c, ctx, "share.acl", Args{Name: name})
}
func (c Client) ShareSetACL(ctx context.Context, name string, acl []model.ACLEntry, recursive bool) (model.JobRef, error) {
	if acl == nil {
		acl = []model.ACLEntry{}
	}
	return callT[model.JobRef](c, ctx, "share.set_acl", Args{Name: name, ACL: acl, Recursive: recursive})
}
func (c Client) SnapshotBrowse(ctx context.Context, snap, path string) (model.SnapListing, error) {
	return callT[model.SnapListing](c, ctx, "snapshot.browse", Args{Snapshot: snap, Path: path})
}
func (c Client) SnapshotRestore(ctx context.Context, snap, path string) (model.JobRef, error) {
	return callT[model.JobRef](c, ctx, "snapshot.restore", Args{Snapshot: snap, Path: path})
}
func (c Client) SnapshotCreate(ctx context.Context, share string) (model.JobRef, error) {
	return callT[model.JobRef](c, ctx, "snapshot.create", Args{Name: share})
}
func (c Client) SnapshotBtrbk(ctx context.Context) (model.JobRef, error) {
	return callT[model.JobRef](c, ctx, "snapshot.btrbk", nil)
}
func (c Client) SystemUpgrade(ctx context.Context) (model.JobRef, error) {
	return callT[model.JobRef](c, ctx, "system.upgrade", nil)
}
func (c Client) SystemPower(ctx context.Context, action string) error {
	return c.call(ctx, "system.power", Args{Action: action}, nil)
}
func (c Client) RebootTimeSet(ctx context.Context, hhmm string) error {
	return c.call(ctx, "system.reboot_time", Args{Time: hhmm}, nil)
}
func (c Client) TaskAction(ctx context.Context, timer, action string) error {
	return c.call(ctx, "task.action", Args{Timer: timer, Action: action}, nil)
}
func (c Client) ScrubStatus(ctx context.Context, mount string) (model.ScrubStatus, error) {
	return callT[model.ScrubStatus](c, ctx, "storage.scrub_status", Args{Mount: mount})
}
func (c Client) ScrubAction(ctx context.Context, mount, action string) error {
	return c.call(ctx, "storage.scrub", Args{Mount: mount, Action: action}, nil)
}
func (c Client) SmartTest(ctx context.Context, dev, kind string) error {
	return c.call(ctx, "storage.smart_test", Args{Device: dev, Kind: kind}, nil)
}
func (c Client) Fstrim(ctx context.Context) (model.JobRef, error) {
	return callT[model.JobRef](c, ctx, "storage.fstrim", nil)
}
func (c Client) StackList(ctx context.Context) ([]model.Stack, error) {
	return callT[[]model.Stack](c, ctx, "stacks.list", nil)
}
func (c Client) StackAction(ctx context.Context, name, action string) (model.JobRef, error) {
	return callT[model.JobRef](c, ctx, "stack.action", Args{Name: name, Action: action})
}

// ---------------- direct (runs as root) ----------------

func (d *Direct) accountsMgr() *accounts.Manager {
	cfg := accounts.DefaultConfig()
	ac := d.cfg.Accounts
	cfg.MinUID, cfg.HomeBase, cfg.SambaHome, cfg.MinPassword = ac.MinUID, ac.HomeBase, ac.SambaHome, ac.MinPassword
	cfg.Assignable = ac.Assignable
	cfg.AdminGroups = d.cfg.Auth.AdminGroups
	return &accounts.Manager{Cfg: cfg, Files: d.files, Run: d.run, ChownDir: d.chownDir}
}

func (d *Direct) exists(kind, name string) bool {
	file := "passwd"
	if kind == "group" {
		file = "group"
	}
	b, err := d.files.ReadFile(file)
	if err != nil {
		return false
	}
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, name+":") {
			return true
		}
	}
	return false
}

func (d *Direct) sambaMgr() *samba.Manager {
	lay := samba.Layout{Conf: d.cfg.Samba.Conf, Index: d.cfg.Samba.Index, SharesDir: d.cfg.Samba.SharesDir,
		Volume: d.cfg.Samba.Volume, SnapDir: d.cfg.Snapshots.Dir}
	m := samba.NewManager(lay, d.cfg.Admin.BackupDir, d.exists)
	m.Run = d.run
	m.ExportsDir = d.cfg.Samba.ExportsDir
	return m
}

func (d *Direct) startJob(ctx context.Context, kind, title, lock string, r jobs.Runner, target string) (model.JobRef, error) {
	info, err := d.jobs.Start(kind, title, lock, actorOf(ctx).User, r)
	if err != nil {
		return model.JobRef{}, err
	}
	return model.JobRef{Job: info.ID, Target: target}, nil
}

func (d *Direct) AuditTail(_ context.Context, n int) ([]model.AuditEntry, error) {
	return (&audit.Log{Path: d.cfg.Admin.AuditLog}).Tail(n)
}
func (d *Direct) JobList(context.Context) ([]model.JobInfo, error) { return d.jobs.List(), nil }
func (d *Direct) JobGet(_ context.Context, id string, from int) (model.JobOutput, error) {
	return d.jobs.Get(id, from)
}

func (d *Direct) Accounts(ctx context.Context) (model.Accounts, error) {
	a := d.accountsMgr().List(ctx)
	d.accessService().Annotate(&a)
	return a, nil
}
func (d *Direct) UserCreate(ctx context.Context, u model.NewUser) error {
	if err := d.accountsMgr().Create(ctx, actorOf(ctx), u); err != nil {
		return err
	}
	// new users get the default sign-in origin (home network only unless changed)
	if err := d.accessService().NewUser(u.Name); err != nil {
		return model.Errorf(model.KindInternal, "user created, but the sign-in origin could not be saved: %v", err)
	}
	return nil
}
func (d *Direct) UserPassword(ctx context.Context, name, pw string) error {
	return d.accountsMgr().SetPassword(ctx, actorOf(ctx), name, pw)
}
func (d *Direct) UserLock(ctx context.Context, name string, lock bool) error {
	return d.accountsMgr().SetLocked(ctx, actorOf(ctx), name, lock)
}
func (d *Direct) UserGroups(ctx context.Context, name string, groups []string) error {
	return d.accountsMgr().SetGroups(ctx, actorOf(ctx), name, groups)
}
func (d *Direct) UserSSH(ctx context.Context, name string, ssh bool) error {
	return d.accountsMgr().SetSSH(ctx, actorOf(ctx), name, ssh)
}
func (d *Direct) UserDelete(ctx context.Context, name string, deleteHome bool, confirm string) (model.JobRef, error) {
	if confirm != name {
		return model.JobRef{}, model.Errorf(model.KindInvalid, "type the exact user name to confirm")
	}
	m := d.accountsMgr()
	if _, err := m.Delete(ctx, actorOf(ctx), name); err != nil {
		return model.JobRef{}, err
	}
	_ = d.accessStore().Remove(name) // a later account of the same name must not inherit the rule
	_ = d.passkeyStore().Reset(name) // … nor the passkeys
	if !deleteHome {
		return model.JobRef{}, nil
	}
	home, err := m.HomeForDeletion(name)
	if err != nil {
		return model.JobRef{}, err
	}
	return d.startJob(ctx, "home.delete", "Home-Ordner löschen: "+name, "home:"+name,
		jobs.Exec("", sysexec.Env, "rm", "-rf", "--one-file-system", "--", home), home)
}
func (d *Direct) GroupCreate(ctx context.Context, name string) error {
	return d.accountsMgr().CreateGroup(ctx, name)
}
func (d *Direct) GroupDelete(ctx context.Context, name string) error {
	return d.accountsMgr().DeleteGroup(ctx, name)
}

func (d *Direct) SambaManageStatus(context.Context) (model.SambaManage, error) {
	return d.sambaMgr().Status(), nil
}
func (d *Direct) SambaMigrate(ctx context.Context) error { return d.sambaMgr().Migrate(ctx) }
func (d *Direct) ShareCreate(ctx context.Context, spec model.ShareSpec, acl []model.ACLEntry) error {
	return d.sambaMgr().Create(ctx, spec, acl)
}
func (d *Direct) ShareUpdate(ctx context.Context, spec model.ShareSpec) error {
	return d.sambaMgr().Update(ctx, spec)
}
func (d *Direct) ShareRemove(ctx context.Context, name string) error {
	return d.sambaMgr().Remove(ctx, name)
}
func (d *Direct) ShareDeleteData(ctx context.Context, name, confirm string) error {
	return d.sambaMgr().DeleteData(ctx, name, confirm)
}
func (d *Direct) SharePreview(_ context.Context, spec model.ShareSpec) (model.SharePreview, error) {
	return d.sambaMgr().Preview(spec)
}
func (d *Direct) ShareACL(ctx context.Context, name string) (model.ShareACL, error) {
	return d.sambaMgr().GetACL(ctx, name)
}
func (d *Direct) ShareSetACL(ctx context.Context, name string, acl []model.ACLEntry, recursive bool) (model.JobRef, error) {
	m := d.sambaMgr()
	r, err := m.SetACL(ctx, name, acl, recursive)
	if err != nil || r == nil {
		return model.JobRef{}, err
	}
	p, _ := m.SharePath(name)
	return d.startJob(ctx, "acl", "Rechte übertragen: "+name, "acl:"+name, r, p)
}

// livePath maps a snapshot group to the share folder.
func (d *Direct) livePath(group string) (string, error) {
	if p, err := d.sambaMgr().SharePath(group); err == nil {
		return p, nil
	}
	if err := samba.ValidShareName(group); err != nil {
		return "", err
	}
	return filepath.Join(d.cfg.Samba.Volume, group), nil
}

func (d *Direct) SnapshotBrowse(_ context.Context, snap, path string) (model.SnapListing, error) {
	l, err := snapshots.Browse(d.cfg.Snapshots.Dir, snap, path)
	if err == nil {
		g, _, _ := snapshots.ParseName(snap, time.Local)
		l.LivePath, _ = d.livePath(g)
	}
	return l, err
}
func (d *Direct) SnapshotRestore(ctx context.Context, snap, path string) (model.JobRef, error) {
	g, _, ok := snapshots.ParseName(snap, time.Local)
	if !ok {
		return model.JobRef{}, model.Errorf(model.KindInvalid, "invalid snapshot name")
	}
	live, err := d.livePath(g)
	if err != nil {
		return model.JobRef{}, err
	}
	src, dst, err := snapshots.RestorePlan(d.cfg.Snapshots.Dir, snap, path, live, time.Now())
	if err != nil {
		return model.JobRef{}, err
	}
	return d.startJob(ctx, "restore", "Wiederherstellen: "+filepath.Base(src), "restore:"+dst, snapshots.RestoreRunner(src, live, dst), dst)
}
func (d *Direct) SnapshotCreate(ctx context.Context, share string) (model.JobRef, error) {
	live, err := d.livePath(share)
	if err != nil {
		return model.JobRef{}, err
	}
	name, err := snapshots.Create(ctx, d.run, d.cfg.Snapshots.Dir, share, live, time.Now())
	return model.JobRef{Target: name}, err
}
func (d *Direct) SnapshotBtrbk(ctx context.Context) (model.JobRef, error) {
	return d.startJob(ctx, "btrbk", "btrbk run", "btrbk", jobs.Exec("", sysexec.Env, "btrbk", "run"), "")
}

func (d *Direct) SystemUpgrade(ctx context.Context) (model.JobRef, error) {
	self, err := os.Executable()
	if err != nil {
		return model.JobRef{}, err
	}
	id := time.Now().Format("20060102-150405")
	return d.startJob(ctx, "upgrade", "Updates installieren", "apt", system.UpgradeRunner(self, d.cfg.Admin.JobsDir, id), "")
}
func (d *Direct) SystemPower(_ context.Context, action string) error {
	return system.Power(action, d.run)
}
func (d *Direct) RebootTimeSet(ctx context.Context, hhmm string) error {
	return system.SetRebootTime(ctx, d.run, d.cfg.Updates.UnattendedConf, d.cfg.Admin.BackupDir, hhmm)
}
func (d *Direct) TaskAction(ctx context.Context, timer, action string) error {
	return system.TaskAction(ctx, d.run, d.cfg.Tasks.Timers, timer, action)
}

func (d *Direct) checkBtrfsMount(mount string) error {
	if !isMountOfType("/proc/self/mounts", mount, "btrfs") {
		return model.Errorf(model.KindInvalid, "%q is not a btrfs mount point", mount)
	}
	return nil
}
func (d *Direct) ScrubStatus(ctx context.Context, mount string) (model.ScrubStatus, error) {
	if err := d.checkBtrfsMount(mount); err != nil {
		return model.ScrubStatus{}, err
	}
	return storage.ScrubStatus(ctx, d.run, mount), nil
}
func (d *Direct) ScrubAction(ctx context.Context, mount, action string) error {
	if err := d.checkBtrfsMount(mount); err != nil {
		return err
	}
	return storage.ScrubAction(ctx, d.run, mount, action)
}
func (d *Direct) SmartTest(ctx context.Context, dev, kind string) error {
	return storage.SmartTest(ctx, d.run, dev, kind)
}
func (d *Direct) Fstrim(ctx context.Context) (model.JobRef, error) {
	return d.startJob(ctx, "fstrim", "fstrim", "fstrim", jobs.Exec("", sysexec.Env, "fstrim", "-av"), "")
}
func (d *Direct) StackList(context.Context) ([]model.Stack, error) {
	return stacks.Discover(d.cfg.Stacks.Roots), nil
}
func (d *Direct) StackAction(ctx context.Context, name, action string) (model.JobRef, error) {
	st, err := stacks.Find(d.cfg.Stacks.Roots, name)
	if err != nil {
		return model.JobRef{}, err
	}
	r, err := stacks.Runner(st, action)
	if err != nil {
		return model.JobRef{}, err
	}
	return d.startJob(ctx, "stack", "Stapel "+name+": "+action, "stack:"+name, r, st.Dir)
}
