package priv

// SFTP access of the device (package sftp, docs/admin/sftp.md): a second sshd that serves internal-sftp only, in a
// chroot per account, for single shares or folders. Helper operations:
//
//	sftp.status          read: service, accounts, shares that can be offered, recent sign-ins
//	sftp.plan            read: dry run of a change (nothing is changed)
//	sftp.test            read: what an account sees (folders, modes, what its file rights allow); nothing is run
//	sftp.log             read: the last sign-ins from the journal
//	sftp.apply           {request, confirm} as a job (start or stop the service)
//	sftp.account_save    {account, confirm} as a job
//	sftp.account_delete  {name, confirm} as a job
//	sftp.revert          {confirm} as a job; puts back the state before the last change
//
// Without [sftp] enabled = true the helper refuses all of them (status answers enabled=false).
// Keys never appear in an answer or log; the portal never sees a password.

import (
	"context"
	"os"
	"strings"
	"sync"
	"time"

	"nasportal/internal/hosting"
	"nasportal/internal/model"
	"nasportal/internal/samba"
	"nasportal/internal/sftp"
)

// SFTPArgs is the argument object of the SFTP operations.
type SFTPArgs struct {
	Request sftp.Request       `json:"request"`
	Account *sftp.AccountInput `json:"account,omitempty"`
	Name    string             `json:"name,omitempty"`
	Confirm string             `json:"confirm,omitempty"`
}

// SFTPBackend is implemented by the helper client, the root helper and the demo source.
type SFTPBackend interface {
	SFTPStatus(ctx context.Context) (sftp.Status, error)
	SFTPPlan(ctx context.Context, req sftp.Request) (sftp.Plan, error)
	SFTPTest(ctx context.Context, name string) (sftp.Plan, error)
	SFTPLog(ctx context.Context) ([]sftp.LogEntry, error)
	SFTPApply(ctx context.Context, req sftp.Request, confirm string) (model.JobRef, error)
	SFTPAccountSave(ctx context.Context, in sftp.AccountInput, confirm string) (model.JobRef, error)
	SFTPAccountDelete(ctx context.Context, name, confirm string) (model.JobRef, error)
	SFTPRevert(ctx context.Context, confirm string) (model.JobRef, error)
}

var (
	_ SFTPBackend = (*Direct)(nil)
	_ SFTPBackend = Client{}
)

// sftpState lives inside Direct.
type sftpState struct {
	once sync.Once
	svc  *sftp.Service
	// tests: replace the service
	tweak func(*sftp.Service)

	expMu  sync.Mutex
	expVal sftp.Exposure
	expAt  time.Time
}

func (d *Direct) sftpOn() error {
	if !d.cfg.SFTP.Enabled {
		return model.Errorf(model.KindUnavailable, "the SFTP access is switched off ([sftp] enabled)")
	}
	return nil
}

func (d *Direct) sftpService() *sftp.Service {
	st := &d.sftpSt
	st.once.Do(func() {
		vol := d.cfg.Samba.Volume
		if vol == "" {
			vol = "/volume1"
		}
		st.svc = &sftp.Service{Root: "/", StateDir: d.cfg.Helper.StateDir, Run: d.run, Port: d.cfg.SFTP.Port, Passwords: d.cfg.SFTP.Passwords, Volume: vol,
			Shares:   d.sftpShares,
			Users:    d.sftpUsers,
			Exposure: d.sftpExposure}
		if st.tweak != nil {
			st.tweak(st.svc)
		}
	})
	return st.svc
}

// sftpShares lists the shares of smb.conf that have a fixed folder.
func (d *Direct) sftpShares() ([]sftp.ShareDef, error) {
	data, err := os.ReadFile(d.cfg.Samba.Conf)
	if err != nil {
		return nil, model.Errorf(model.KindUnavailable, "cannot read %s: %v", d.cfg.Samba.Conf, err)
	}
	conf, err := samba.Parse(data, os.ReadFile)
	if err != nil {
		return nil, err
	}
	force := map[string]string{}
	rules := map[string]sftp.ShareDef{}
	list := func(v string) []string {
		return strings.FieldsFunc(v, func(r rune) bool { return r == ' ' || r == ',' || r == '\t' })
	}
	for _, s := range conf.Sections {
		if v := s.Params["force user"]; v != "" {
			force[s.Name] = v
		}
		// the share's own value, else the one of [global] (Samba inherits it)
		get := func(key string) string {
			if v, ok := s.Params[key]; ok {
				return v
			}
			return conf.Global[key]
		}
		rules[s.Name] = sftp.ShareDef{ValidUsers: list(get("valid users")), InvalidUsers: list(get("invalid users")),
			ReadList: list(get("read list")), WriteList: list(get("write list")),
			HostsAllow: list(get("hosts allow")), HostsDeny: list(get("hosts deny"))}
		for _, v := range strings.Split(get("veto files"), "/") {
			if v = strings.TrimSpace(v); v != "" && !strings.Contains(v, "%") {
				r := rules[s.Name]
				r.Veto = append(r.Veto, v)
				rules[s.Name] = r
			}
		}
	}
	var out []sftp.ShareDef
	for _, sh := range conf.Shares() {
		if sh.PerUser || sh.Special != "" || sh.Path == "" {
			continue
		}
		def := rules[sh.Name]
		def.Name, def.Path, def.ForceUser, def.ReadOnly = sh.Name, sh.Path, force[sh.Name], sh.ReadOnly
		out = append(out, def)
	}
	return out, nil
}

func (d *Direct) sftpUsers() ([]sftp.UserDef, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	acc := d.accountsMgr().List(ctx)
	if !acc.Available {
		return nil, model.Errorf(model.KindUnavailable, "the accounts cannot be read: %s", acc.Error)
	}
	out := make([]sftp.UserDef, 0, len(acc.Users))
	for _, u := range acc.Users {
		out = append(out, sftp.UserDef{Name: u.Name, UID: u.UID, GID: u.GID, Groups: u.Groups, Locked: u.Locked})
	}
	return out, nil
}

// sftpExposure reads the router's port forwards (UPnP, read only) and keeps the answer for a minute.
func (d *Direct) sftpExposure(port int) sftp.Exposure {
	st := &d.sftpSt
	st.expMu.Lock()
	defer st.expMu.Unlock()
	if st.expVal.State != "" && time.Since(st.expAt) < time.Minute {
		return st.expVal
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	ri := hostingNet{d}.Router(ctx)
	e := hosting.CheckExposure(ri, port)
	st.expVal, st.expAt = sftp.Exposure{State: e.State, External: e.External, Target: e.Target}, time.Now()
	return st.expVal
}

func (d *Direct) SFTPStatus(ctx context.Context) (sftp.Status, error) {
	if d.sftpOn() != nil {
		return sftp.Status{Enabled: false, Port: d.cfg.SFTP.Port, Accounts: []sftp.AccountView{}, Shares: []sftp.ShareInfo{}, Users: []string{},
			Findings: []sftp.Finding{}, Recent: []sftp.LogEntry{}, Connections: -1, Exposure: sftp.Exposure{State: "unknown"}}, nil
	}
	return d.sftpService().Status(ctx), nil
}

func (d *Direct) SFTPPlan(ctx context.Context, req sftp.Request) (sftp.Plan, error) {
	if err := d.sftpOn(); err != nil {
		return sftp.Plan{}, err
	}
	return d.sftpService().Plan(ctx, req), nil
}

func (d *Direct) SFTPTest(ctx context.Context, name string) (sftp.Plan, error) {
	return d.SFTPPlan(ctx, sftp.Request{Action: sftp.ActTest, Name: name})
}

func (d *Direct) SFTPLog(ctx context.Context) ([]sftp.LogEntry, error) {
	if err := d.sftpOn(); err != nil {
		return nil, err
	}
	return d.sftpService().Log(ctx)
}

func (d *Direct) sftpJob(ctx context.Context, req sftp.Request, confirm string) (model.JobRef, error) {
	if err := d.sftpOn(); err != nil {
		return model.JobRef{}, err
	}
	p, run, err := d.sftpService().Prepare(ctx, req, confirm, actorOf(ctx).User)
	if err != nil {
		return model.JobRef{}, err
	}
	return d.startJob(ctx, "sftp", p.Title, "sftp", run, "")
}

func (d *Direct) SFTPApply(ctx context.Context, req sftp.Request, confirm string) (model.JobRef, error) {
	return d.sftpJob(ctx, req, confirm)
}

func (d *Direct) SFTPAccountSave(ctx context.Context, in sftp.AccountInput, confirm string) (model.JobRef, error) {
	return d.sftpJob(ctx, sftp.Request{Action: sftp.ActSave, Account: &in}, confirm)
}

func (d *Direct) SFTPAccountDelete(ctx context.Context, name, confirm string) (model.JobRef, error) {
	return d.sftpJob(ctx, sftp.Request{Action: sftp.ActDelete, Name: name}, confirm)
}

func (d *Direct) SFTPRevert(ctx context.Context, confirm string) (model.JobRef, error) {
	if err := d.sftpOn(); err != nil {
		return model.JobRef{}, err
	}
	title, run, err := d.sftpService().PrepareRevert(confirm)
	if err != nil {
		return model.JobRef{}, err
	}
	return d.startJob(ctx, "sftp", "undo: "+title, "sftp", run, "")
}

func init() {
	need := func(b Backend) (SFTPBackend, error) {
		sb, ok := b.(SFTPBackend)
		if !ok {
			return nil, model.Errorf(model.KindUnavailable, "the helper cannot manage the SFTP access")
		}
		return sb, nil
	}
	args := func(a Args) SFTPArgs {
		if a.SFTP == nil {
			return SFTPArgs{}
		}
		return *a.SFTP
	}
	op := func(mut bool, f func(ctx context.Context, sb SFTPBackend, v SFTPArgs) (any, error)) opDef {
		return opDef{mut, func(ctx context.Context, b Backend, a Args) (any, error) {
			sb, err := need(b)
			if err != nil {
				return nil, err
			}
			return f(ctx, sb, args(a))
		}}
	}
	adminOps["sftp.status"] = op(false, func(ctx context.Context, sb SFTPBackend, v SFTPArgs) (any, error) { return sb.SFTPStatus(ctx) })
	adminOps["sftp.plan"] = op(false, func(ctx context.Context, sb SFTPBackend, v SFTPArgs) (any, error) { return sb.SFTPPlan(ctx, v.Request) })
	adminOps["sftp.test"] = op(false, func(ctx context.Context, sb SFTPBackend, v SFTPArgs) (any, error) { return sb.SFTPTest(ctx, v.Name) })
	adminOps["sftp.log"] = op(false, func(ctx context.Context, sb SFTPBackend, v SFTPArgs) (any, error) { return sb.SFTPLog(ctx) })
	adminOps["sftp.apply"] = op(true, func(ctx context.Context, sb SFTPBackend, v SFTPArgs) (any, error) {
		return sb.SFTPApply(ctx, v.Request, v.Confirm)
	})
	adminOps["sftp.account_save"] = op(true, func(ctx context.Context, sb SFTPBackend, v SFTPArgs) (any, error) {
		if v.Account == nil {
			return nil, model.Errorf(model.KindInvalid, "missing account")
		}
		return sb.SFTPAccountSave(ctx, *v.Account, v.Confirm)
	})
	adminOps["sftp.account_delete"] = op(true, func(ctx context.Context, sb SFTPBackend, v SFTPArgs) (any, error) {
		return sb.SFTPAccountDelete(ctx, v.Name, v.Confirm)
	})
	adminOps["sftp.revert"] = op(true, func(ctx context.Context, sb SFTPBackend, v SFTPArgs) (any, error) {
		return sb.SFTPRevert(ctx, v.Confirm)
	})
}

func (c Client) SFTPStatus(ctx context.Context) (sftp.Status, error) {
	return callT[sftp.Status](c, ctx, "sftp.status", nil)
}

func (c Client) SFTPPlan(ctx context.Context, req sftp.Request) (sftp.Plan, error) {
	return callT[sftp.Plan](c, ctx, "sftp.plan", Args{SFTP: &SFTPArgs{Request: req}})
}

func (c Client) SFTPTest(ctx context.Context, name string) (sftp.Plan, error) {
	return callT[sftp.Plan](c, ctx, "sftp.test", Args{SFTP: &SFTPArgs{Name: name}})
}

func (c Client) SFTPLog(ctx context.Context) ([]sftp.LogEntry, error) {
	return callT[[]sftp.LogEntry](c, ctx, "sftp.log", nil)
}

func (c Client) SFTPApply(ctx context.Context, req sftp.Request, confirm string) (model.JobRef, error) {
	return callT[model.JobRef](c, ctx, "sftp.apply", Args{SFTP: &SFTPArgs{Request: req, Confirm: confirm}})
}

func (c Client) SFTPAccountSave(ctx context.Context, in sftp.AccountInput, confirm string) (model.JobRef, error) {
	return callT[model.JobRef](c, ctx, "sftp.account_save", Args{SFTP: &SFTPArgs{Account: &in, Confirm: confirm}})
}

func (c Client) SFTPAccountDelete(ctx context.Context, name, confirm string) (model.JobRef, error) {
	return callT[model.JobRef](c, ctx, "sftp.account_delete", Args{SFTP: &SFTPArgs{Name: name, Confirm: confirm}})
}

func (c Client) SFTPRevert(ctx context.Context, confirm string) (model.JobRef, error) {
	return callT[model.JobRef](c, ctx, "sftp.revert", Args{SFTP: &SFTPArgs{Confirm: confirm}})
}
