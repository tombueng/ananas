// Package accounts lists and changes Linux users and groups together with
// their Samba passwords and home folders. Every change goes through useradd,
// usermod, chpasswd, smbpasswd … with argument lists, never a shell.
//
// Safety rules enforced here (not only in the browser):
//   - only regular accounts (UID 1000–65533) can be changed
//   - nobody can lock, delete or demote their own account
//   - the last unlocked administrator cannot be locked, deleted or demoted
package accounts

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"nasportal/internal/fsx"
	"nasportal/internal/model"
	"nasportal/internal/sysexec"
)

// Files reads passwd, group and shadow (names without /etc).
type Files interface {
	ReadFile(name string) ([]byte, error)
}

// Cmd runs a program with an argument list and optional stdin.
type Cmd = sysexec.Cmd

// ExecCmd is the real Cmd.
var ExecCmd = sysexec.Run

type Config struct {
	MinUID       int
	HomeBase     string // /volume1/homes
	SambaHome    string // /srv/samba-home (target of the [home] share)
	AdminGroups  []string
	Assignable   []string
	MinPassword  int
	PrimaryGroup string
	LoginShell   string // shell with SSH allowed
	NoLogin      string
}

func DefaultConfig() Config {
	return Config{MinUID: 1033, HomeBase: "/volume1/homes", SambaHome: "/srv/samba-home",
		AdminGroups: []string{"administrators", "sudo"}, Assignable: []string{"administrators", "sudo", "docker", "libvirt", "users"},
		MinPassword: 10, PrimaryGroup: "users", LoginShell: "/bin/bash", NoLogin: "/usr/sbin/nologin"}
}

type Manager struct {
	Cfg   Config
	Files Files
	Run   Cmd
	Now   func() time.Time
	// ChownDir gives a folder to uid:gid (nil: fchown). Tests replace it, they do not run as root.
	ChownDir func(d *fsx.Dir, uid, gid int) error
}

var (
	nameRe     = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)
	fullNameRe = regexp.MustCompile(`^[^:,\x00-\x1f\x7f]{0,64}$`)
)

// Names that must never be created as users or groups.
var reserved = map[string]bool{"root": true, "daemon": true, "bin": true, "sys": true, "sync": true, "games": true,
	"man": true, "lp": true, "mail": true, "news": true, "uucp": true, "proxy": true, "www-data": true, "backup": true,
	"list": true, "irc": true, "gnats": true, "nobody": true, "nogroup": true, "_apt": true, "messagebus": true, "sshd": true,
	"nasportal": true, "admin": true, "administrator": true, "guest": true, "gast": true, "shadow": true, "adm": true,
	"staff": true, "operator": true, "disk": true, "kmem": true, "tty": true, "wheel": true}

// Groups that may never be deleted.
var protectedGroups = map[string]bool{"administrators": true, "users": true, "sudo": true, "docker": true,
	"libvirt": true, "libvirt-qemu": true, "nasportal": true, "systemd-journal": true, "adm": true, "shadow": true, "kvm": true}

// ValidName checks a new user or group name.
func ValidName(n string) error {
	if !nameRe.MatchString(n) {
		return model.Errorf(model.KindInvalid, "name must start with a lowercase letter and contain only a-z, 0-9, _ and - (max. 32)")
	}
	if reserved[n] || strings.HasPrefix(n, "systemd-") {
		return model.Errorf(model.KindInvalid, "name %q is reserved", n)
	}
	return nil
}

// ValidPassword checks length and characters the tools cannot take.
func (m *Manager) ValidPassword(pw string) error {
	if utf8.RuneCountInString(pw) < m.Cfg.MinPassword {
		return model.Errorf(model.KindInvalid, "password must have at least %d characters", m.Cfg.MinPassword)
	}
	if len(pw) > 256 || strings.ContainsAny(pw, "\n\r\x00") {
		return model.Errorf(model.KindInvalid, "password is too long or contains line breaks")
	}
	return nil
}

// ---------------- reading ----------------

type passwdEntry struct {
	name, gecos, home, shell string
	uid, gid                 int
}

type groupEntry struct {
	name    string
	gid     int
	members []string
}

type state struct {
	users   []passwdEntry
	groups  []groupEntry
	shadow  map[string][]string
	byUser  map[string]*passwdEntry
	byGroup map[string]*groupEntry
}

func (m *Manager) load() (*state, error) {
	pw, err := m.Files.ReadFile("passwd")
	if err != nil {
		return nil, model.Errorf(model.KindUnavailable, "cannot read passwd: %v", err)
	}
	gr, err := m.Files.ReadFile("group")
	if err != nil {
		return nil, model.Errorf(model.KindUnavailable, "cannot read group: %v", err)
	}
	sh, _ := m.Files.ReadFile("shadow")
	st := &state{shadow: map[string][]string{}, byUser: map[string]*passwdEntry{}, byGroup: map[string]*groupEntry{}}
	for _, l := range strings.Split(string(pw), "\n") {
		f := strings.Split(l, ":")
		if len(f) < 7 {
			continue
		}
		uid, e1 := strconv.Atoi(f[2])
		gid, e2 := strconv.Atoi(f[3])
		if e1 != nil || e2 != nil {
			continue
		}
		st.users = append(st.users, passwdEntry{name: f[0], uid: uid, gid: gid, gecos: f[4], home: f[5], shell: f[6]})
	}
	for _, l := range strings.Split(string(gr), "\n") {
		f := strings.Split(l, ":")
		if len(f) < 4 {
			continue
		}
		gid, err := strconv.Atoi(f[2])
		if err != nil {
			continue
		}
		var mem []string
		for _, x := range strings.Split(f[3], ",") {
			if x = strings.TrimSpace(x); x != "" {
				mem = append(mem, x)
			}
		}
		st.groups = append(st.groups, groupEntry{name: f[0], gid: gid, members: mem})
	}
	for _, l := range strings.Split(string(sh), "\n") {
		f := strings.Split(l, ":")
		if len(f) >= 8 {
			st.shadow[f[0]] = f
		}
	}
	for i := range st.users {
		st.byUser[st.users[i].name] = &st.users[i]
	}
	for i := range st.groups {
		st.byGroup[st.groups[i].name] = &st.groups[i]
	}
	return st, nil
}

// regular reports normal user accounts; Debian uses 60000–64999 for system accounts.
func regular(uid int) bool { return uid >= 1000 && uid < 60000 }

func (st *state) groupsOf(u *passwdEntry) []string {
	var out []string
	for _, g := range st.groups {
		if g.gid == u.gid {
			out = append(out, g.name)
			continue
		}
		for _, mem := range g.members {
			if mem == u.name {
				out = append(out, g.name)
				break
			}
		}
	}
	return out
}

func (m *Manager) locked(st *state, name string, now time.Time) bool {
	f, ok := st.shadow[name]
	if !ok {
		return false
	}
	if strings.HasPrefix(f[1], "!") {
		return true
	}
	if exp, err := strconv.Atoi(f[7]); err == nil && f[7] != "" {
		return int64(exp) <= now.Unix()/86400
	}
	return false
}

func (m *Manager) isAdmin(groups []string) bool {
	for _, g := range groups {
		for _, a := range m.Cfg.AdminGroups {
			if g == a {
				return true
			}
		}
	}
	return false
}

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

// sambaUsers parses `pdbedit -L -w`: name:uid:lm:nt:[flags]:...
func parsePdbedit(out string) map[string]bool {
	res := map[string]bool{} // name -> disabled
	for _, l := range strings.Split(out, "\n") {
		f := strings.Split(l, ":")
		if len(f) < 5 || f[0] == "" {
			continue
		}
		res[f[0]] = strings.Contains(strings.Trim(f[4], "[]"), "D")
	}
	return res
}

func (m *Manager) nextUID(st *state) int {
	used := map[int]bool{}
	for _, u := range st.users {
		used[u.uid] = true
	}
	for uid := m.Cfg.MinUID; uid < 60000; uid++ {
		if !used[uid] {
			return uid
		}
	}
	return 0
}

// List returns regular users and all groups.
func (m *Manager) List(ctx context.Context) model.Accounts {
	out := model.Accounts{Users: []model.User{}, Groups: []model.Group{}, AdminGroups: m.Cfg.AdminGroups,
		MinPassword: m.Cfg.MinPassword, HomeBase: m.Cfg.HomeBase}
	st, err := m.load()
	if err != nil {
		out.Error = err.Error()
		return out
	}
	out.Available = true
	samba := map[string]bool{}
	sambaKnown := false
	if s, err := m.Run(ctx, "", "pdbedit", "-L", "-w"); err == nil {
		samba, sambaKnown = parsePdbedit(s), true
	}
	now := m.now()
	primary := map[int]int{}
	for _, u := range st.users {
		primary[u.gid]++
		if !regular(u.uid) {
			continue
		}
		groups := st.groupsOf(&u)
		usr := model.User{Name: u.name, UID: u.uid, GID: u.gid, FullName: strings.SplitN(u.gecos, ",", 2)[0], Home: u.home,
			Shell: u.shell, SSH: !strings.HasSuffix(u.shell, "nologin") && !strings.HasSuffix(u.shell, "/false"),
			Groups: groups, Locked: m.locked(st, u.name, now), Admin: m.isAdmin(groups)}
		if f, ok := st.shadow[u.name]; ok && (f[1] == "" || f[1] == "*" || f[1] == "!" || f[1] == "!*") {
			usr.NoPass = true
		}
		if sambaKnown {
			if dis, ok := samba[u.name]; ok {
				usr.Samba, usr.SambaOff = true, dis
			}
		}
		out.Users = append(out.Users, usr)
	}
	assign := map[string]bool{}
	for _, g := range m.Cfg.Assignable {
		if _, ok := st.byGroup[g]; ok {
			assign[g] = true
		}
	}
	for _, g := range st.groups {
		gr := model.Group{Name: g.name, GID: g.gid, Members: g.members, System: g.gid < 1000,
			Protected: protectedGroups[g.name] || g.gid < 1000 || m.isAdmin([]string{g.name}), Primary: primary[g.gid]}
		if gr.Members == nil {
			gr.Members = []string{}
		}
		if g.gid >= 1000 && g.gid < 65534 {
			assign[g.name] = true
		}
		if !gr.System || assign[g.name] {
			out.Groups = append(out.Groups, gr)
		}
	}
	for g := range assign {
		out.Assignable = append(out.Assignable, g)
	}
	sort.Strings(out.Assignable)
	sort.Slice(out.Users, func(i, j int) bool { return out.Users[i].Name < out.Users[j].Name })
	sort.Slice(out.Groups, func(i, j int) bool { return out.Groups[i].Name < out.Groups[j].Name })
	out.NextUID = m.nextUID(st)
	return out
}

// ---------------- checks ----------------

func (m *Manager) target(st *state, name string) (*passwdEntry, error) {
	u, ok := st.byUser[name]
	if !ok {
		return nil, model.Errorf(model.KindNotFound, "user %q does not exist", name)
	}
	if !regular(u.uid) {
		return nil, model.Errorf(model.KindDenied, "%q is a system account and cannot be changed here", name)
	}
	return u, nil
}

// otherActiveAdmins counts unlocked administrators except name.
func (m *Manager) otherActiveAdmins(st *state, name string) int {
	n := 0
	now := m.now()
	for i := range st.users {
		u := &st.users[i]
		if u.name == name || !regular(u.uid) || m.locked(st, u.name, now) {
			continue
		}
		if m.isAdmin(st.groupsOf(u)) {
			n++
		}
	}
	return n
}

// guardDemote refuses actions that would leave no administrator or lock out the actor.
func (m *Manager) guardDemote(st *state, actor model.Actor, u *passwdEntry, what string) error {
	if actor.User != "" && actor.User == u.name {
		return model.Errorf(model.KindDenied, "you cannot %s your own account", what)
	}
	if m.isAdmin(st.groupsOf(u)) && m.otherActiveAdmins(st, u.name) == 0 {
		return model.Errorf(model.KindDenied, "%q is the last active administrator", u.name)
	}
	return nil
}

func (m *Manager) checkGroups(st *state, groups []string) ([]string, error) {
	allowed := map[string]bool{}
	for _, g := range m.Cfg.Assignable {
		allowed[g] = true
	}
	seen := map[string]bool{}
	var out []string
	for _, g := range groups {
		g = strings.TrimSpace(g)
		if g == "" || seen[g] {
			continue
		}
		seen[g] = true
		ge, ok := st.byGroup[g]
		if !ok {
			return nil, model.Errorf(model.KindInvalid, "group %q does not exist", g)
		}
		if !allowed[g] && (ge.gid < 1000 || ge.gid >= 65534) {
			return nil, model.Errorf(model.KindInvalid, "group %q cannot be assigned here", g)
		}
		out = append(out, g)
	}
	sort.Strings(out)
	return out, nil
}

// ---------------- changes ----------------

func (m *Manager) setPasswords(ctx context.Context, name, pw string) error {
	if _, err := m.Run(ctx, name+":"+pw+"\n", "chpasswd"); err != nil {
		return err
	}
	if _, err := m.Run(ctx, pw+"\n"+pw+"\n", "smbpasswd", "-s", "-a", name); err != nil {
		return fmt.Errorf("Linux password set, Samba password failed: %w", err)
	}
	return nil
}

func (m *Manager) homeOf(name string) string { return filepath.Join(m.Cfg.HomeBase, name) }

// prepareHome creates /volume1/homes/<name> with ACLs and the Samba symlink.
func (m *Manager) prepareHome(ctx context.Context, st *state, name string) error {
	home := m.homeOf(name)
	if err := os.MkdirAll(m.Cfg.HomeBase, 0o755); err != nil {
		return err
	}
	if fi, err := os.Lstat(home); err == nil {
		if !fi.IsDir() {
			return model.Errorf(model.KindInvalid, "%s exists and is not a folder", home)
		}
	} else if err := os.Mkdir(home, 0o700); err != nil {
		return err
	}
	if _, err := m.Run(ctx, "", "chown", name+":"+m.Cfg.PrimaryGroup, home); err != nil {
		return err
	}
	if _, err := m.Run(ctx, "", "chmod", "0700", home); err != nil {
		return err
	}
	acl := "u:" + name + ":rwX,m::rwx"
	dacl := "u::rwx,u:" + name + ":rwX,g::---,m::rwx,o::---"
	if _, ok := st.byGroup["administrators"]; ok {
		acl = "u:" + name + ":rwX,g:administrators:rwX,m::rwx"
		dacl = "u::rwx,u:" + name + ":rwX,g::---,g:administrators:rwX,m::rwx,o::---"
	}
	if _, err := m.Run(ctx, "", "setfacl", "-P", "-m", acl, "--", home); err != nil {
		return err
	}
	if _, err := m.Run(ctx, "", "setfacl", "-P", "-d", "-m", dacl, "--", home); err != nil {
		return err
	}
	if m.Cfg.SambaHome != "" {
		if err := os.MkdirAll(m.Cfg.SambaHome, 0o755); err != nil {
			return err
		}
		link := filepath.Join(m.Cfg.SambaHome, name)
		if cur, err := os.Readlink(link); err == nil {
			if cur != home {
				return model.Errorf(model.KindInvalid, "%s already points to %s", link, cur)
			}
		} else if _, err := os.Lstat(link); err == nil {
			return model.Errorf(model.KindInvalid, "%s exists and is not a link", link)
		} else if err := os.Symlink(home, link); err != nil {
			return err
		}
	}
	return nil
}

// Create adds a user with password, groups, home folder and Samba account.
func (m *Manager) Create(ctx context.Context, actor model.Actor, nu model.NewUser) error {
	if err := ValidName(nu.Name); err != nil {
		return err
	}
	if !fullNameRe.MatchString(nu.FullName) {
		return model.Errorf(model.KindInvalid, "full name must not contain : , or control characters (max. 64)")
	}
	if err := m.ValidPassword(nu.Password); err != nil {
		return err
	}
	st, err := m.load()
	if err != nil {
		return err
	}
	if _, ok := st.byUser[nu.Name]; ok {
		return model.Errorf(model.KindInvalid, "user %q already exists", nu.Name)
	}
	if g, ok := st.byGroup[nu.Name]; ok && g.gid < 1000 {
		return model.Errorf(model.KindInvalid, "%q is the name of a system group", nu.Name)
	}
	if _, ok := st.byGroup[m.Cfg.PrimaryGroup]; !ok {
		return model.Errorf(model.KindUnavailable, "group %q is missing", m.Cfg.PrimaryGroup)
	}
	groups, err := m.checkGroups(st, nu.Groups)
	if err != nil {
		return err
	}
	uid := m.nextUID(st)
	if uid == 0 {
		return model.Errorf(model.KindUnavailable, "no free UID")
	}
	shell := m.Cfg.NoLogin
	if nu.SSH {
		shell = m.Cfg.LoginShell
	}
	args := []string{"-u", strconv.Itoa(uid), "-g", m.Cfg.PrimaryGroup, "-N", "-M", "-d", m.homeOf(nu.Name), "-s", shell}
	if nu.FullName != "" {
		args = append(args, "-c", nu.FullName)
	}
	if len(groups) > 0 {
		args = append(args, "-G", strings.Join(groups, ","))
	}
	args = append(args, "--", nu.Name)
	if _, err := m.Run(ctx, "", "useradd", args...); err != nil {
		return err
	}
	rollback := func(cause error) error {
		m.Run(ctx, "", "smbpasswd", "-x", nu.Name)
		if _, err := m.Run(ctx, "", "userdel", "--", nu.Name); err != nil {
			return fmt.Errorf("%v; rollback failed too: %v", cause, err)
		}
		os.Remove(filepath.Join(m.Cfg.SambaHome, nu.Name))
		os.Remove(m.homeOf(nu.Name)) // only if still empty
		return cause
	}
	if err := m.setPasswords(ctx, nu.Name, nu.Password); err != nil {
		return rollback(err)
	}
	st2, err := m.load()
	if err != nil {
		return rollback(err)
	}
	if err := m.prepareHome(ctx, st2, nu.Name); err != nil {
		return rollback(err)
	}
	return nil
}

// SetPassword changes Linux and Samba password; a locked account stays locked.
func (m *Manager) SetPassword(ctx context.Context, actor model.Actor, name, pw string) error {
	if err := m.ValidPassword(pw); err != nil {
		return err
	}
	st, err := m.load()
	if err != nil {
		return err
	}
	if _, err := m.target(st, name); err != nil {
		return err
	}
	wasLocked := m.locked(st, name, m.now())
	if err := m.setPasswords(ctx, name, pw); err != nil {
		return err
	}
	if wasLocked {
		if _, err := m.Run(ctx, "", "usermod", "-L", "--", name); err != nil {
			return err
		}
		m.Run(ctx, "", "smbpasswd", "-d", name)
	}
	return nil
}

// SetLocked locks (password, expiry, Samba) or unlocks an account.
func (m *Manager) SetLocked(ctx context.Context, actor model.Actor, name string, lock bool) error {
	st, err := m.load()
	if err != nil {
		return err
	}
	u, err := m.target(st, name)
	if err != nil {
		return err
	}
	if lock {
		if err := m.guardDemote(st, actor, u, "lock"); err != nil {
			return err
		}
		// -e 1 also stops SSH key logins, which -L alone does not.
		if _, err := m.Run(ctx, "", "usermod", "-L", "-e", "1", "--", name); err != nil {
			return err
		}
		m.Run(ctx, "", "smbpasswd", "-d", name)
		return nil
	}
	if _, err := m.Run(ctx, "", "usermod", "-U", "-e", "", "--", name); err != nil {
		return err
	}
	m.Run(ctx, "", "smbpasswd", "-e", name)
	return nil
}

// SetGroups replaces the supplementary groups.
func (m *Manager) SetGroups(ctx context.Context, actor model.Actor, name string, groups []string) error {
	st, err := m.load()
	if err != nil {
		return err
	}
	u, err := m.target(st, name)
	if err != nil {
		return err
	}
	gs, err := m.checkGroups(st, groups)
	if err != nil {
		return err
	}
	// keep groups this page does not manage (e.g. sudo for an existing admin if not assignable)
	allowed := map[string]bool{}
	for _, g := range m.Cfg.Assignable {
		allowed[g] = true
	}
	primary := ""
	for _, g := range st.groups {
		if g.gid == u.gid {
			primary = g.name
		}
	}
	final := map[string]bool{}
	for _, g := range gs {
		final[g] = true
	}
	for _, g := range st.groupsOf(u) {
		ge := st.byGroup[g]
		if g != primary && !allowed[g] && ge != nil && (ge.gid < 1000 || ge.gid >= 65534) {
			final[g] = true // system group outside our list: leave alone
		}
	}
	delete(final, primary)
	var list []string
	for g := range final {
		list = append(list, g)
	}
	sort.Strings(list)
	newAll := append([]string{primary}, list...)
	if m.isAdmin(st.groupsOf(u)) && !m.isAdmin(newAll) {
		if err := m.guardDemote(st, actor, u, "remove the administrator rights of"); err != nil {
			return err
		}
	}
	_, err = m.Run(ctx, "", "usermod", "-G", strings.Join(list, ","), "--", name)
	return err
}

// SetSSH switches between a login shell and nologin.
func (m *Manager) SetSSH(ctx context.Context, actor model.Actor, name string, ssh bool) error {
	st, err := m.load()
	if err != nil {
		return err
	}
	if _, err := m.target(st, name); err != nil {
		return err
	}
	shell := m.Cfg.NoLogin
	if ssh {
		shell = m.Cfg.LoginShell
	}
	_, err = m.Run(ctx, "", "usermod", "-s", shell, "--", name)
	return err
}

// Delete removes the account (Linux and Samba) and the Samba home link.
// It returns the home folder that is kept (or that the caller may delete
// afterwards as a job).
func (m *Manager) Delete(ctx context.Context, actor model.Actor, name string) (string, error) {
	st, err := m.load()
	if err != nil {
		return "", err
	}
	u, err := m.target(st, name)
	if err != nil {
		return "", err
	}
	if err := m.guardDemote(st, actor, u, "delete"); err != nil {
		return "", err
	}
	m.Run(ctx, "", "smbpasswd", "-x", name) // not every user has a Samba account
	if _, err := m.Run(ctx, "", "userdel", "--", name); err != nil {
		return "", err
	}
	if m.Cfg.SambaHome != "" {
		link := filepath.Join(m.Cfg.SambaHome, name)
		if fi, err := os.Lstat(link); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			os.Remove(link)
		}
	}
	return m.homeOf(name), nil
}

// HomeForDeletion checks that the home of a deleted user may be removed.
func (m *Manager) HomeForDeletion(name string) (string, error) {
	if err := ValidName(name); err != nil {
		return "", err
	}
	st, err := m.load()
	if err != nil {
		return "", err
	}
	if _, ok := st.byUser[name]; ok {
		return "", model.Errorf(model.KindInvalid, "delete the account first")
	}
	home := m.homeOf(name)
	fi, err := os.Lstat(home)
	if err != nil {
		return "", model.Errorf(model.KindNotFound, "%s does not exist", home)
	}
	if !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
		return "", model.Errorf(model.KindInvalid, "%s is not a folder", home)
	}
	return home, nil
}

// CreateGroup adds a group (GID chosen by groupadd, ≥ 1000).
func (m *Manager) CreateGroup(ctx context.Context, name string) error {
	if err := ValidName(name); err != nil {
		return err
	}
	st, err := m.load()
	if err != nil {
		return err
	}
	if _, ok := st.byGroup[name]; ok {
		return model.Errorf(model.KindInvalid, "group %q already exists", name)
	}
	if _, ok := st.byUser[name]; ok {
		return model.Errorf(model.KindInvalid, "%q is a user name", name)
	}
	_, err = m.Run(ctx, "", "groupadd", "--", name)
	return err
}

// DeleteGroup removes a self-made group that is nobody's primary group.
func (m *Manager) DeleteGroup(ctx context.Context, name string) error {
	st, err := m.load()
	if err != nil {
		return err
	}
	g, ok := st.byGroup[name]
	if !ok {
		return model.Errorf(model.KindNotFound, "group %q does not exist", name)
	}
	if protectedGroups[name] || g.gid < 1000 || g.gid >= 65534 || m.isAdmin([]string{name}) {
		return model.Errorf(model.KindDenied, "group %q is protected", name)
	}
	for _, u := range st.users {
		if u.gid == g.gid {
			return model.Errorf(model.KindDenied, "group %q is the primary group of %s", name, u.name)
		}
	}
	_, err = m.Run(ctx, "", "groupdel", "--", name)
	return err
}

// ErrNoChange is used by callers that want to skip audit entries for no-ops.
var ErrNoChange = errors.New("nothing to change")
