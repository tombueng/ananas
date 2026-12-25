package accounts

// Accounts of tenants (internal/tenant, docs/admin/tenants.md). They are real
// Linux accounts "<tenant>.<name>" with no shell, no sudo, no supplementary
// group and the tenant group "t-<tenant>" as primary group. Unlike the normal
// functions these never create a Samba account or a link in the [home] share,
// and every function refuses accounts whose primary group is not the given
// tenant group, so a tenant operation can never reach another account.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"nasportal/internal/fsx"
	"nasportal/internal/model"
)

var (
	tenantAccountRe = regexp.MustCompile(`^[a-z][a-z0-9-]{1,23}\.[a-z][a-z0-9_-]{1,23}$`)
	tenantGroupRe   = regexp.MustCompile(`^t-[a-z][a-z0-9-]{1,23}$`)
)

// Lookup describes an account: its primary group, whether it is in an admin
// group, and whether it exists at all.
func (m *Manager) Lookup(name string) (primary string, admin, exists bool) {
	st, err := m.load()
	if err != nil {
		return "", false, false
	}
	u, ok := st.byUser[name]
	if !ok {
		return "", false, false
	}
	for _, g := range st.groups {
		if g.gid == u.gid {
			primary = g.name
		}
	}
	return primary, m.isAdmin(st.groupsOf(u)), true
}

// GroupExists reports whether a group of this name exists.
func (m *Manager) GroupExists(name string) bool {
	st, err := m.load()
	if err != nil {
		return true // unknown: the safe answer for "may I create it"
	}
	_, ok := st.byGroup[name]
	return ok
}

// tenantTarget loads the state and returns the account if it belongs to group.
func (m *Manager) tenantTarget(name, group string) (*state, *passwdEntry, error) {
	if !tenantAccountRe.MatchString(name) || !tenantGroupRe.MatchString(group) {
		return nil, nil, model.Errorf(model.KindInvalid, "not a tenant account or group name")
	}
	if !strings.HasPrefix(name, strings.TrimPrefix(group, "t-")+".") {
		return nil, nil, model.Errorf(model.KindDenied, "account %q is not in the namespace of group %q", name, group)
	}
	st, err := m.load()
	if err != nil {
		return nil, nil, err
	}
	u, err := m.target(st, name)
	if err != nil {
		return nil, nil, err
	}
	g, ok := st.byGroup[group]
	if !ok || g.gid != u.gid {
		return nil, nil, model.Errorf(model.KindDenied, "account %q does not belong to group %q", name, group)
	}
	if m.isAdmin(st.groupsOf(u)) {
		return nil, nil, model.Errorf(model.KindDenied, "account %q has administrator rights", name)
	}
	return st, u, nil
}

// CreateTenantGroup adds the group t-<tenant>.
func (m *Manager) CreateTenantGroup(ctx context.Context, group string) error {
	if !tenantGroupRe.MatchString(group) {
		return model.Errorf(model.KindInvalid, "invalid tenant group %q", group)
	}
	st, err := m.load()
	if err != nil {
		return err
	}
	if _, ok := st.byGroup[group]; ok {
		return model.Errorf(model.KindConflict, "group %q already exists", group)
	}
	_, err = m.Run(ctx, "", "groupadd", "--", group)
	return err
}

// GroupGID is the numeric ID of a group (false: unknown).
func (m *Manager) GroupGID(name string) (int, bool) {
	st, err := m.load()
	if err != nil {
		return 0, false
	}
	g, ok := st.byGroup[name]
	if !ok {
		return 0, false
	}
	return g.gid, true
}

// DeleteTenantGroup removes a tenant group that is nobody's primary group.
func (m *Manager) DeleteTenantGroup(ctx context.Context, group string) error {
	if !tenantGroupRe.MatchString(group) {
		return model.Errorf(model.KindInvalid, "invalid tenant group %q", group)
	}
	return m.DeleteGroup(ctx, group)
}

// CreateTenantUser adds an account with the tenant group as primary group. home
// must lie below homeBase (checked) and is created with mode 0700.
func (m *Manager) CreateTenantUser(ctx context.Context, name, fullName, password, group, home, homeBase string) error {
	if !tenantAccountRe.MatchString(name) || !tenantGroupRe.MatchString(group) ||
		!strings.HasPrefix(name, strings.TrimPrefix(group, "t-")+".") || len(name) > 32 {
		return model.Errorf(model.KindInvalid, "invalid tenant account %q", name)
	}
	if !fullNameRe.MatchString(fullName) {
		return model.Errorf(model.KindInvalid, "full name must not contain : , or control characters (max. 64)")
	}
	if err := m.ValidPassword(password); err != nil {
		return err
	}
	if !insidePath(homeBase, home) {
		return model.Errorf(model.KindInvalid, "home folder %q is outside %q", home, homeBase)
	}
	st, err := m.load()
	if err != nil {
		return err
	}
	if _, ok := st.byUser[name]; ok {
		return model.Errorf(model.KindConflict, "account %q already exists", name)
	}
	if _, ok := st.byGroup[name]; ok {
		return model.Errorf(model.KindConflict, "%q is the name of a group", name)
	}
	g, ok := st.byGroup[group]
	if !ok || g.gid < 1000 || g.gid >= 60000 {
		return model.Errorf(model.KindUnavailable, "group %q is missing", group)
	}
	uid := m.nextUID(st)
	if uid == 0 {
		return model.Errorf(model.KindUnavailable, "no free UID")
	}
	args := []string{"-u", strconv.Itoa(uid), "-g", group, "-N", "-M", "-d", home, "-s", m.Cfg.NoLogin}
	if fullName != "" {
		args = append(args, "-c", fullName)
	}
	args = append(args, "--", name)
	if _, err := m.Run(ctx, "", "useradd", args...); err != nil {
		return err
	}
	rollback := func(cause error) error {
		if _, err := m.Run(ctx, "", "userdel", "--", name); err != nil {
			return fmt.Errorf("%v; rollback failed too: %v", cause, err)
		}
		return cause
	}
	if _, err := m.Run(ctx, name+":"+password+"\n", "chpasswd"); err != nil {
		return rollback(err)
	}
	// The "home" folder level is shared by the tenant (group may enter), each home is private.
	// Everything below the tenant base is reached without following links: members can replace
	// entries of their tenant folder by links, and this runs as root.
	if err := m.makeTenantHome(homeBase, home, uid, g.gid); err != nil {
		return rollback(err)
	}
	return nil
}

func (m *Manager) chown(d *fsx.Dir, uid, gid int) error {
	if m.ChownDir != nil {
		return m.ChownDir(d, uid, gid)
	}
	return d.Chown(uid, gid)
}

// makeTenantHome creates <base>/<tenant>/home (root:group 0750) and the private home folder
// below it (uid:gid 0700) through descriptors; a link or a foreign file in the way is refused.
func (m *Manager) makeTenantHome(homeBase, home string, uid, gid int) error {
	rel, err := filepath.Rel(filepath.Clean(homeBase), filepath.Clean(home))
	parts := strings.Split(rel, string(filepath.Separator))
	if err != nil || len(parts) != 3 || parts[1] != "home" {
		return model.Errorf(model.KindInvalid, "home folder %q must be <tenant>/home/<name> below %q", home, homeBase)
	}
	if err := os.MkdirAll(homeBase, 0o755); err != nil { // the base itself is the administrator's, not a tenant's
		return err
	}
	root, err := fsx.OpenRoot(homeBase)
	if err != nil {
		return err
	}
	defer root.Close()
	hd, err := root.Walk(parts[0]+"/"+parts[1], true, 0o750)
	if err != nil {
		return err
	}
	defer hd.Close()
	if err := m.chown(hd, 0, gid); err != nil {
		return err
	}
	if err := hd.Chmod(0o750); err != nil {
		return err
	}
	if err := hd.Mkdir(parts[2], 0o700); err != nil {
		return err
	}
	ud, err := hd.Sub(parts[2], false, 0)
	if err != nil {
		return err
	}
	defer ud.Close()
	if err := m.chown(ud, uid, gid); err != nil {
		return err
	}
	return ud.Chmod(0o700)
}

// SetTenantPassword changes the Linux password; a locked account stays locked.
func (m *Manager) SetTenantPassword(ctx context.Context, name, group, pw string) error {
	if err := m.ValidPassword(pw); err != nil {
		return err
	}
	st, _, err := m.tenantTarget(name, group)
	if err != nil {
		return err
	}
	wasLocked := m.locked(st, name, m.now())
	if _, err := m.Run(ctx, name+":"+pw+"\n", "chpasswd"); err != nil {
		return err
	}
	if wasLocked {
		_, err = m.Run(ctx, "", "usermod", "-L", "--", name)
	}
	return err
}

// SetTenantLocked locks or unlocks a tenant account (also stops key logins).
func (m *Manager) SetTenantLocked(ctx context.Context, name, group string, lock bool) error {
	if _, _, err := m.tenantTarget(name, group); err != nil {
		return err
	}
	if lock {
		_, err := m.Run(ctx, "", "usermod", "-L", "-e", "1", "--", name)
		return err
	}
	_, err := m.Run(ctx, "", "usermod", "-U", "-e", "", "--", name)
	return err
}

// DeleteTenantUser removes the account and returns its home folder.
func (m *Manager) DeleteTenantUser(ctx context.Context, name, group string) (string, error) {
	_, u, err := m.tenantTarget(name, group)
	if err != nil {
		return "", err
	}
	home := u.home
	if _, err := m.Run(ctx, "", "userdel", "--", name); err != nil {
		return "", err
	}
	return home, nil
}

func insidePath(root, p string) bool {
	root, p = filepath.Clean(root), filepath.Clean(p)
	return filepath.IsAbs(p) && p != root && strings.HasPrefix(p, root+string(filepath.Separator))
}
