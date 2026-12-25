package priv

// Multi-tenancy (internal/tenant, docs/admin/tenants.md). The helper owns
// tenants.json in its state dir and creates the tenant groups, folders and
// accounts. Two operations only:
//
//	tenant.state   the state (read only)
//	tenant.apply   one change (tenant.Request); audited, with the tenant of the actor
//
// tenant.Service checks the rights of the acting account again, so a tenant
// admin can only touch users of the own tenant even if the web process is
// tricked. Without [tenants] enabled both operations answer "unavailable".

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"nasportal/internal/fsx"
	"nasportal/internal/model"
	"nasportal/internal/storage"
	"nasportal/internal/tenant"
)

// TenantBackend is implemented by the helper client, the root helper and the demo source.
type TenantBackend interface {
	TenantState(ctx context.Context) (tenant.State, error)
	TenantApply(ctx context.Context, r tenant.Request) (tenant.Result, error)
}

var (
	_ TenantBackend = (*Direct)(nil)
	_ TenantBackend = Client{}
)

type tenantState struct {
	once sync.Once
	svc  *tenant.Service
}

func (d *Direct) tenantService() (*tenant.Service, error) {
	if !d.cfg.Tenants.Enabled {
		return nil, model.Errorf(model.KindUnavailable, "tenants are switched off ([tenants] enabled)")
	}
	st := &d.tenants
	st.once.Do(func() {
		if st.svc != nil { // tests
			return
		}
		st.svc = &tenant.Service{
			Store:       &tenant.Store{Path: filepath.Join(d.cfg.Helper.StateDir, "tenants.json")},
			Host:        tenantHost{d},
			Base:        d.cfg.Tenants.Base,
			MinPassword: d.cfg.Accounts.MinPassword,
		}
		if state, err := st.svc.State(); err == nil {
			d.secureTenantFolders(state)
		}
	})
	return st.svc, nil
}

func (d *Direct) TenantState(context.Context) (tenant.State, error) {
	svc, err := d.tenantService()
	if err != nil {
		return tenant.State{}, err
	}
	return svc.State()
}

func (d *Direct) TenantApply(ctx context.Context, r tenant.Request) (tenant.Result, error) {
	svc, err := d.tenantService()
	if err != nil {
		return tenant.Result{}, err
	}
	res, err := svc.Apply(ctx, actorOf(ctx), r)
	if err == nil {
		if st, serr := svc.State(); serr == nil {
			d.secureTenantFolders(st)
		}
	}
	return res, err
}

// tenantHost implements tenant.Host with the accounts package.
type tenantHost struct{ d *Direct }

func (h tenantHost) IsSysadmin(user string) bool {
	_, admin, exists := h.d.accountsMgr().Lookup(user)
	return exists && admin
}

func (h tenantHost) UserInfo(user string) (string, bool) {
	pg, _, exists := h.d.accountsMgr().Lookup(user)
	return pg, exists
}

func (h tenantHost) GroupExists(group string) bool { return h.d.accountsMgr().GroupExists(group) }

func (h tenantHost) CreateGroup(ctx context.Context, group string) error {
	return h.d.accountsMgr().CreateTenantGroup(ctx, group)
}

func (h tenantHost) DeleteGroup(ctx context.Context, group string) error {
	return h.d.accountsMgr().DeleteTenantGroup(ctx, group)
}

// CreateFolder makes dir (below tenants.base only) as its own btrfs subvolume
// where the file system allows it, so a qgroup quota can limit it. A folder that
// exists already is refused: a new tenant must not see the data of a deleted one.
// The folder is root:<group> with 1770: the sticky bit keeps members from renaming
// or replacing the root-owned "home" and "sites" in it.
func (h tenantHost) CreateFolder(ctx context.Context, dir, group string) error {
	base := h.d.cfg.Tenants.Base
	dir = filepath.Clean(dir)
	if !strings.HasPrefix(dir, filepath.Clean(base)+string(filepath.Separator)) || filepath.Dir(dir) != filepath.Clean(base) ||
		!strings.HasPrefix(group, "t-") {
		return model.Errorf(model.KindInvalid, "tenant folder must be directly below %s", base)
	}
	gid, ok := h.d.accountsMgr().GroupGID(group)
	if !ok {
		return model.Errorf(model.KindUnavailable, "group %q is missing", group)
	}
	if err := os.MkdirAll(base, 0o755); err != nil {
		return err
	}
	if _, err := os.Lstat(dir); err == nil {
		return model.Errorf(model.KindConflict, "folder exists – remove it or choose another ID (%s)", dir)
	}
	subvol := false
	if fs, err := storage.FilesystemOf("/proc/self/mounts", base); err == nil && fs != nil && fs.FSType == "btrfs" {
		if _, err := h.d.run(ctx, "", "btrfs", "subvolume", "create", "--", dir); err == nil {
			subvol = true
		}
	}
	if !subvol {
		if err := os.Mkdir(dir, 0o770); err != nil {
			return err
		}
	}
	undo := func(cause error) error { // nothing of the tenant exists yet: leave no folder behind
		if subvol {
			_, _ = h.d.run(ctx, "", "btrfs", "subvolume", "delete", "--", dir)
		} else {
			_ = os.Remove(dir)
		}
		return cause
	}
	root, err := fsx.OpenRoot(base)
	if err != nil {
		return undo(err)
	}
	defer root.Close()
	fd, err := root.Sub(filepath.Base(dir), false, 0)
	if err != nil {
		return undo(err)
	}
	defer fd.Close()
	if err := h.d.chownTo(fd, 0, gid); err != nil {
		return undo(err)
	}
	if err := fd.Chmod(tenantFolderMode); err != nil {
		return undo(err)
	}
	return nil
}

// tenantFolderMode is 1770: group rwx, sticky.
const tenantFolderMode = 0o1770

func (d *Direct) chownTo(f *fsx.Dir, uid, gid int) error {
	if d.chownDir != nil {
		return d.chownDir(f, uid, gid)
	}
	return f.Chown(uid, gid)
}

// secureTenantFolders adds the sticky bit to the existing tenant folders (idempotent). A folder
// is touched only when it is a plain folder owned by the helper (root) with the group t-<id>; nothing else
// about the mode changes. Errors are not fatal.
func (d *Direct) secureTenantFolders(st tenant.State) {
	base := d.cfg.Tenants.Base
	root, err := fsx.OpenRoot(base)
	if err != nil {
		return
	}
	defer root.Close()
	for _, t := range st.Tenants {
		gid, ok := d.accountsMgr().GroupGID(tenant.GroupName(t.ID))
		if !ok {
			continue
		}
		f, err := root.Sub(t.ID, false, 0) // a link is refused
		if err != nil {
			continue
		}
		if fi, err := f.Stat(); err == nil && fi.Uid == uint32(os.Geteuid()) && int(fi.Gid) == gid && fi.Mode&0o1000 == 0 {
			_ = f.Chmod(uint32(fi.Mode&0o7777) | 0o1000)
		}
		f.Close()
	}
}

func (h tenantHost) CreateUser(ctx context.Context, u tenant.HostUser) error {
	if err := h.d.accountsMgr().CreateTenantUser(ctx, u.Name, u.FullName, u.Password, u.PrimaryGroup, u.Home, h.d.cfg.Tenants.Base); err != nil {
		return err
	}
	// like every new account: the default sign-in origin (home network only unless changed)
	if err := h.d.accessService().NewUser(u.Name); err != nil {
		return model.Errorf(model.KindInternal, "user created, but the sign-in origin could not be saved: %v", err)
	}
	return nil
}

func (h tenantHost) SetPassword(ctx context.Context, user, password string) error {
	return h.d.accountsMgr().SetTenantPassword(ctx, user, tenantGroupOf(user), password)
}

func (h tenantHost) SetLocked(ctx context.Context, user string, lock bool) error {
	return h.d.accountsMgr().SetTenantLocked(ctx, user, tenantGroupOf(user), lock)
}

func (h tenantHost) DeleteUser(ctx context.Context, user string, deleteHome bool) error {
	d := h.d
	home, err := d.accountsMgr().DeleteTenantUser(ctx, user, tenantGroupOf(user))
	if err != nil {
		return err
	}
	_ = d.accessStore().Remove(user) // a later account of the same name must not inherit the rule
	_ = d.passkeyStore().Reset(user)
	if !deleteHome {
		return nil
	}
	t, l, _ := tenant.SplitName(user)
	want := filepath.Join(d.cfg.Tenants.Base, t, "home", l)
	fi, lerr := os.Lstat(home)
	if home != want || lerr != nil || !fi.IsDir() {
		return nil // nothing (or nothing safe) to remove
	}
	// Removed relative to the opened "home" folder of the tenant, without following links: a
	// member can replace "home" or the folder by a link. Nothing outside the tenant
	// folder and no other file system is touched.
	base := d.cfg.Tenants.Base
	run := func(_ context.Context, emit func(string)) error {
		emit("removing " + home)
		return removeTenantHome(base, home)
	}
	_, err = d.startJob(ctx, "home.delete", "Home-Ordner löschen: "+user, "home:"+user, run, home)
	return err
}

// removeTenantHome deletes a home folder below base without following links.
func removeTenantHome(base, home string) error {
	parent, err := fsx.OpenBeneath([]string{base}, filepath.Dir(home), false, 0)
	if err != nil {
		return err
	}
	defer parent.Close()
	return parent.RemoveAll(filepath.Base(home))
}

// ResetSecondFactor removes the one-time-code secret and any passkeys of a tenant account.
func (h tenantHost) ResetSecondFactor(_ context.Context, user string) error {
	d := h.d
	if err := d.totp.Reset(user); err != nil {
		return err
	}
	return d.passkeyStore().Reset(user)
}

func (h tenantHost) SetQuota(ctx context.Context, tenantID string, gb int) error {
	m := h.d.quotaMgr()
	id := "tenant:" + tenantID
	if gb <= 0 {
		return m.RemoveLimit(ctx, id)
	}
	return m.SetLimit(ctx, id, itoa(gb)+" GB", 0)
}

// tenantGroupOf is the tenant group of an account name "<tenant>.<name>" ("" if the shape is wrong).
func tenantGroupOf(user string) string {
	t, _, ok := tenant.SplitName(user)
	if !ok {
		return ""
	}
	return tenant.GroupName(t)
}

func itoa(n int) string { return strconv.Itoa(n) }

func init() {
	need := func(b Backend) (TenantBackend, error) {
		tb, ok := b.(TenantBackend)
		if !ok {
			return nil, model.Errorf(model.KindUnavailable, "the helper cannot manage tenants")
		}
		return tb, nil
	}
	adminOps["tenant.state"] = opDef{false, func(ctx context.Context, b Backend, a Args) (any, error) {
		tb, err := need(b)
		if err != nil {
			return nil, err
		}
		return tb.TenantState(ctx)
	}}
	apply := func(force string) func(ctx context.Context, b Backend, a Args) (any, error) {
		return func(ctx context.Context, b Backend, a Args) (any, error) {
			tb, err := need(b)
			if err != nil {
				return nil, err
			}
			if a.Tenant == nil {
				return nil, model.Errorf(model.KindInvalid, "missing tenant request")
			}
			r := *a.Tenant
			if force != "" {
				r.Action = force // the operation name decides, so the audit entry cannot lie
			} else if r.Action == tenant.ActTenantEnter || r.Action == tenant.ActTenantLeave {
				return nil, model.Errorf(model.KindInvalid, "use the %s operation", r.Action)
			}
			return tb.TenantApply(ctx, r)
		}
	}
	adminOps["tenant.apply"] = opDef{true, apply("")}
	adminOps["tenant.enter"] = opDef{true, apply(tenant.ActTenantEnter)}
	adminOps["tenant.leave"] = opDef{true, apply(tenant.ActTenantLeave)}
}

func (c Client) TenantState(ctx context.Context) (tenant.State, error) {
	return callT[tenant.State](c, ctx, "tenant.state", nil)
}

func (c Client) TenantApply(ctx context.Context, r tenant.Request) (tenant.Result, error) {
	op := "tenant.apply"
	if r.Action == tenant.ActTenantEnter || r.Action == tenant.ActTenantLeave {
		op = r.Action
	}
	return callT[tenant.Result](c, ctx, op, Args{Tenant: &r})
}
