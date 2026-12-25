package mock

// Simulated administration (users, shares, snapshots, jobs, tasks), all in memory.
// Validation uses the same packages as the real helper; nothing here executes
// programs or touches files.

import (
	"context"
	"fmt"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"nasportal/internal/accounts"
	"nasportal/internal/audit"
	"nasportal/internal/auth"
	"nasportal/internal/jobs"
	"nasportal/internal/model"
	"nasportal/internal/priv"
	"nasportal/internal/samba"
	"nasportal/internal/snapshots"
	"nasportal/internal/stacks"
)

type adminState struct {
	once       sync.Once
	jobs       *jobs.Manager
	audit      *audit.Log
	users      []model.User
	groups     []model.Group
	migrated   bool
	global     string
	sections   []samba.RawSection
	acl        map[string][]model.ACLEntry
	nfs        map[string]model.ShareNFS
	extraSnaps []string
	rebootTime string
	tasks      []model.Task
	scrubStart time.Time
	smartUntil time.Time
	smartKind  string
}

func (s *Source) admin() *adminState {
	a := &s.adminData
	a.once.Do(func() {
		a.jobs = jobs.NewManager("")
		a.audit = &audit.Log{}
		a.acl = map[string][]model.ACLEntry{
			"share":                {{Type: "group", Name: "users", Perm: "rw"}, {Type: "group", Name: "administrators", Perm: "rw"}},
			"photo":                {{Type: "group", Name: "administrators", Perm: "rw"}, {Type: "user", Name: "svetlana", Perm: "r"}},
			"homeassistant-backup": {{Type: "user", Name: "homeassistant", Perm: "rw"}, {Type: "user", Name: "alice", Perm: "rw"}},
		}
		a.rebootTime = "04:30"
		a.global, a.sections, _ = samba.Split(smbConf)
		u := func(name string, uid int, full string, groups []string, ssh, locked bool) model.User {
			shell := "/usr/sbin/nologin"
			if ssh {
				shell = "/bin/bash"
			}
			return model.User{Name: name, UID: uid, GID: 100, FullName: full, Home: "/volume1/homes/" + name, Shell: shell,
				SSH: ssh, Groups: append([]string{"users"}, groups...), Locked: locked, Samba: true}
		}
		a.users = []model.User{
			u("admin", 1024, "Demo-Administrator", []string{"administrators"}, false, false),
			u("alice", 1026, "Alice", []string{"administrators", "sudo", "docker"}, true, false),
			u("svetlana", 1027, "Svetlana", []string{"familie"}, false, false),
			u("a300", 1028, "Scanner A300", nil, false, false),
			u("remote-backup", 1030, "Sicherung Remote", nil, false, false),
			u("homeassistant", 1031, "Home Assistant", nil, false, false),
			u("wartung", 1032, "Wartung", []string{"administrators"}, true, false),
		}
		a.users[3].Locked, a.users[3].SambaOff = true, true // a300: Scanner, gesperrt
		a.groups = []model.Group{
			{Name: "administrators", GID: 101, Members: []string{"admin", "alice", "wartung"}, Protected: true},
			{Name: "docker", GID: 990, Members: []string{"alice"}, System: true, Protected: true},
			{Name: "familie", GID: 1100, Members: []string{"svetlana", "alice"}},
			{Name: "libvirt", GID: 991, Members: []string{}, System: true, Protected: true},
			{Name: "sudo", GID: 27, Members: []string{"alice"}, System: true, Protected: true},
			{Name: "users", GID: 100, Members: []string{}, System: true, Protected: true, Primary: 7},
		}
		now := time.Now()
		h := now.Truncate(time.Hour)
		for _, t := range s.cfg.Tasks.Timers {
			svc := strings.TrimSuffix(t, ".timer") + ".service"
			task := model.Task{Timer: t, Unit: svc, Found: true, Enabled: "enabled", Active: "active", Result: "success",
				Last: h.Add(-24 * time.Hour).Add(6*time.Hour + 30*time.Minute).Unix(), Next: h.Add(18 * time.Hour).Unix()}
			switch t {
			case "btrbk.timer":
				task.Description, task.Last, task.Next = "btrbk snapshots (hourly)", h.Unix()+7, h.Add(time.Hour).Unix()
			case "fstrim.timer":
				task.Description = "Discard unused filesystem blocks once a week"
				task.Last, task.Next = now.Add(-4*24*time.Hour).Unix(), now.Add(3*24*time.Hour).Unix()
			case "apt-daily-upgrade.timer":
				task.Description = "Daily apt upgrade and clean activities"
			case "ladebericht.timer":
				task.Description = "Ladebericht der Wallbox per E-Mail"
				task.Result, task.ExitStatus = "exit-code", 1
			case "paperless-ai-waechter.timer":
				task.Description = "Wächter für paperless-ai"
				task.Last, task.Next = now.Add(-9*time.Minute).Unix(), now.Add(6*time.Minute).Unix()
			}
			a.tasks = append(a.tasks, task)
		}
	})
	return a
}

func (s *Source) audit(ctx context.Context, action string, params map[string]any, err error, job string) {
	a, _ := priv.ActorFrom(ctx)
	s.admin().audit.Write(a, action, params, err, job)
}

// fake job: emits lines with small pauses
func fakeJob(lines []string, delay time.Duration, fail string) jobs.Runner {
	return func(ctx context.Context, emit func(string)) error {
		for _, l := range lines {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(delay):
			}
			emit(l)
		}
		if fail != "" {
			return fmt.Errorf("%s", fail)
		}
		return nil
	}
}

func (s *Source) start(ctx context.Context, kind, title, lock string, r jobs.Runner, target string) (model.JobRef, error) {
	a, _ := priv.ActorFrom(ctx)
	info, err := s.admin().jobs.Start(kind, title, lock, a.User, r)
	if err != nil {
		return model.JobRef{}, err
	}
	return model.JobRef{Job: info.ID, Target: target}, nil
}

// ---------------- audit, jobs ----------------

func (s *Source) AuditTail(_ context.Context, n int) ([]model.AuditEntry, error) {
	return s.admin().audit.Tail(n)
}
func (s *Source) JobList(context.Context) ([]model.JobInfo, error) { return s.admin().jobs.List(), nil }
func (s *Source) JobGet(_ context.Context, id string, from int) (model.JobOutput, error) {
	return s.admin().jobs.Get(id, from)
}

// ---------------- accounts ----------------

func (s *Source) Accounts(context.Context) (model.Accounts, error) {
	a := s.admin()
	s.mu.Lock()
	defer s.mu.Unlock()
	out := model.Accounts{Available: true, AdminGroups: s.cfg.Auth.AdminGroups, MinPassword: s.cfg.Accounts.MinPassword,
		HomeBase: s.cfg.Accounts.HomeBase}
	for _, u := range a.users {
		u.Admin = isAdmin(u.Groups, s.cfg.Auth.AdminGroups)
		u.Groups = append([]string(nil), u.Groups...)
		out.Users = append(out.Users, u)
	}
	for _, g := range a.groups {
		g.Members = append([]string{}, g.Members...)
		out.Groups = append(out.Groups, g)
	}
	assign := map[string]bool{}
	for _, g := range s.cfg.Accounts.Assignable {
		assign[g] = true
	}
	for _, g := range a.groups {
		if g.GID >= 1000 {
			assign[g.Name] = true
		}
	}
	for g := range assign {
		out.Assignable = append(out.Assignable, g)
	}
	sort.Strings(out.Assignable)
	uid := s.cfg.Accounts.MinUID
	for {
		used := false
		for _, u := range a.users {
			used = used || u.UID == uid
		}
		if !used {
			break
		}
		uid++
	}
	out.NextUID = uid
	s.accessService().Annotate(&out)
	return out, nil
}

func isAdmin(groups, admins []string) bool {
	for _, g := range groups {
		for _, x := range admins {
			if g == x {
				return true
			}
		}
	}
	return false
}

func (s *Source) findUser(name string) int {
	for i, u := range s.admin().users {
		if u.Name == name {
			return i
		}
	}
	return -1
}

func (s *Source) guard(ctx context.Context, i int, what string) error {
	a, _ := priv.ActorFrom(ctx)
	st := s.admin()
	u := st.users[i]
	if a.User == u.Name {
		return model.Errorf(model.KindDenied, "you cannot %s your own account", what)
	}
	if isAdmin(u.Groups, s.cfg.Auth.AdminGroups) {
		others := 0
		for _, o := range st.users {
			if o.Name != u.Name && !o.Locked && isAdmin(o.Groups, s.cfg.Auth.AdminGroups) {
				others++
			}
		}
		if others == 0 {
			return model.Errorf(model.KindDenied, "%q is the last active administrator", u.Name)
		}
	}
	return nil
}

func (s *Source) checkPassword(pw string) error {
	m := accounts.Manager{Cfg: accounts.Config{MinPassword: s.cfg.Accounts.MinPassword}}
	return m.ValidPassword(pw)
}

func (s *Source) syncMembers() {
	st := s.admin()
	for gi := range st.groups {
		g := &st.groups[gi]
		g.Members = []string{}
		for _, u := range st.users {
			for _, ug := range u.Groups {
				if ug == g.Name && g.Name != "users" {
					g.Members = append(g.Members, u.Name)
				}
			}
		}
	}
}

func (s *Source) UserCreate(ctx context.Context, nu model.NewUser) (err error) {
	defer func() {
		s.audit(ctx, "user.create", map[string]any{"user": map[string]any{"name": nu.Name, "groups": nu.Groups, "password": "x"}}, err, "")
	}()
	if err := accounts.ValidName(nu.Name); err != nil {
		return err
	}
	if err := s.checkPassword(nu.Password); err != nil {
		return err
	}
	acc, _ := s.Accounts(ctx)
	allowed := map[string]bool{}
	for _, g := range acc.Assignable {
		allowed[g] = true
	}
	for _, g := range nu.Groups {
		if !allowed[g] {
			return model.Errorf(model.KindInvalid, "group %q cannot be assigned here", g)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.findUser(nu.Name) >= 0 {
		return model.Errorf(model.KindInvalid, "user %q already exists", nu.Name)
	}
	shell := "/usr/sbin/nologin"
	if nu.SSH {
		shell = "/bin/bash"
	}
	st := s.admin()
	st.users = append(st.users, model.User{Name: nu.Name, UID: acc.NextUID, GID: 100, FullName: nu.FullName,
		Home: "/volume1/homes/" + nu.Name, Shell: shell, SSH: nu.SSH, Groups: append([]string{"users"}, nu.Groups...), Samba: true})
	sort.Slice(st.users, func(i, j int) bool { return st.users[i].Name < st.users[j].Name })
	s.syncMembers()
	s.files.add(nu.Name, acc.NextUID, nu.Password, append([]string{"users"}, nu.Groups...))
	_ = s.accessService().NewUser(nu.Name) // the default sign-in origin
	return nil
}

func (s *Source) UserPassword(ctx context.Context, name, pw string) (err error) {
	defer func() {
		if err == nil {
			h, _ := auth.HashSHA512(pw, auth.RandomToken(9)[:12])
			s.files.set(name, func(e *mockLogin) { e.hash = h })
		}
	}()
	defer func() { s.audit(ctx, "user.password", map[string]any{"name": name, "password": "x"}, err, "") }()
	if err := s.checkPassword(pw); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.findUser(name) < 0 {
		return model.Errorf(model.KindNotFound, "user %q does not exist", name)
	}
	s.admin().users[s.findUser(name)].NoPass = false
	return nil
}

func (s *Source) UserLock(ctx context.Context, name string, lock bool) (err error) {
	defer func() {
		if err == nil {
			s.files.set(name, func(e *mockLogin) { e.locked = lock })
		}
	}()
	defer func() { s.audit(ctx, "user.lock", map[string]any{"name": name, "lock": lock}, err, "") }()
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.findUser(name)
	if i < 0 {
		return model.Errorf(model.KindNotFound, "user %q does not exist", name)
	}
	if lock {
		if err := s.guard(ctx, i, "lock"); err != nil {
			return err
		}
	}
	s.admin().users[i].Locked, s.admin().users[i].SambaOff = lock, lock
	return nil
}

func (s *Source) UserGroups(ctx context.Context, name string, groups []string) (err error) {
	defer func() {
		if err == nil {
			s.files.set(name, func(e *mockLogin) { e.groups = append([]string{"users"}, groups...) })
		}
	}()
	defer func() { s.audit(ctx, "user.groups", map[string]any{"name": name, "groups": groups}, err, "") }()
	acc, _ := s.Accounts(ctx)
	allowed := map[string]bool{}
	for _, g := range acc.Assignable {
		allowed[g] = true
	}
	for _, g := range groups {
		if !allowed[g] {
			return model.Errorf(model.KindInvalid, "group %q cannot be assigned here", g)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.findUser(name)
	if i < 0 {
		return model.Errorf(model.KindNotFound, "user %q does not exist", name)
	}
	newGroups := append([]string{"users"}, groups...)
	if isAdmin(s.admin().users[i].Groups, s.cfg.Auth.AdminGroups) && !isAdmin(newGroups, s.cfg.Auth.AdminGroups) {
		if err := s.guard(ctx, i, "remove the administrator rights of"); err != nil {
			return err
		}
	}
	s.admin().users[i].Groups = newGroups
	s.syncMembers()
	return nil
}

func (s *Source) UserSSH(ctx context.Context, name string, ssh bool) (err error) {
	defer func() { s.audit(ctx, "user.ssh", map[string]any{"name": name, "ssh": ssh}, err, "") }()
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.findUser(name)
	if i < 0 {
		return model.Errorf(model.KindNotFound, "user %q does not exist", name)
	}
	s.admin().users[i].SSH = ssh
	s.admin().users[i].Shell = map[bool]string{true: "/bin/bash", false: "/usr/sbin/nologin"}[ssh]
	return nil
}

func (s *Source) UserDelete(ctx context.Context, name string, deleteHome bool, confirm string) (ref model.JobRef, err error) {
	defer func() {
		if err == nil {
			s.files.remove(name)
			_ = s.accessService().Store.Remove(name)
		}
	}()
	defer func() {
		s.audit(ctx, "user.delete", map[string]any{"name": name, "delete_home": deleteHome, "confirm": confirm}, err, ref.Job)
	}()
	if confirm != name {
		return ref, model.Errorf(model.KindInvalid, "type the exact user name to confirm")
	}
	s.mu.Lock()
	i := s.findUser(name)
	if i < 0 {
		s.mu.Unlock()
		return ref, model.Errorf(model.KindNotFound, "user %q does not exist", name)
	}
	if err := s.guard(ctx, i, "delete"); err != nil {
		s.mu.Unlock()
		return ref, err
	}
	st := s.admin()
	st.users = append(st.users[:i], st.users[i+1:]...)
	s.syncMembers()
	s.mu.Unlock()
	if !deleteHome {
		return ref, nil
	}
	home := "/volume1/homes/" + name
	return s.start(ctx, "home.delete", "Home-Ordner löschen: "+name, "home:"+name,
		fakeJob([]string{"$ rm -rf --one-file-system -- " + home, "(simuliert)"}, 400*time.Millisecond, ""), home)
}

func (s *Source) GroupCreate(ctx context.Context, name string) (err error) {
	defer func() { s.audit(ctx, "group.create", map[string]any{"name": name}, err, "") }()
	if err := accounts.ValidName(name); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.admin()
	gid := 1100
	for _, g := range st.groups {
		if strings.EqualFold(g.Name, name) {
			return model.Errorf(model.KindInvalid, "group %q already exists", name)
		}
		if g.GID >= gid {
			gid = g.GID + 1
		}
	}
	st.groups = append(st.groups, model.Group{Name: name, GID: gid, Members: []string{}})
	sort.Slice(st.groups, func(i, j int) bool { return st.groups[i].Name < st.groups[j].Name })
	return nil
}

func (s *Source) GroupDelete(ctx context.Context, name string) (err error) {
	defer func() { s.audit(ctx, "group.delete", map[string]any{"name": name}, err, "") }()
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.admin()
	for i, g := range st.groups {
		if g.Name == name {
			if g.Protected || g.GID < 1000 {
				return model.Errorf(model.KindDenied, "group %q is protected", name)
			}
			st.groups = append(st.groups[:i], st.groups[i+1:]...)
			for ui := range st.users {
				var keep []string
				for _, ug := range st.users[ui].Groups {
					if ug != name {
						keep = append(keep, ug)
					}
				}
				st.users[ui].Groups = keep
			}
			return nil
		}
	}
	return model.Errorf(model.KindNotFound, "group %q does not exist", name)
}

// ---------------- shares ----------------

// currentConf renders the simulated smb.conf (all files joined).
func (s *Source) currentConf() []byte {
	st := s.admin()
	var b strings.Builder
	b.WriteString(st.global)
	for _, sec := range st.sections {
		b.WriteString(sec.Text)
	}
	return []byte(b.String())
}

func (s *Source) SambaManageStatus(context.Context) (model.SambaManage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.admin()
	out := model.SambaManage{Migrated: st.migrated, SharesDir: s.cfg.Samba.SharesDir, Volume: s.cfg.Samba.Volume,
		Protected: []string{"home", "homes"}, Managed: []string{}, CanMigrate: !st.migrated}
	if st.migrated {
		for _, sec := range st.sections {
			out.Managed = append(out.Managed, sec.Name)
		}
	}
	return out, nil
}

func (s *Source) SambaMigrate(ctx context.Context) (err error) {
	defer func() { s.audit(ctx, "samba.migrate", nil, err, "") }()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.admin().migrated {
		return model.Errorf(model.KindBusy, "already migrated")
	}
	time.Sleep(700 * time.Millisecond)
	s.admin().migrated = true
	return nil
}

func (s *Source) parsedConf() samba.Conf {
	c, _ := samba.Parse(s.currentConf(), nil)
	return c
}

func (s *Source) checkSpecUsers(spec model.ShareSpec) error {
	if err := samba.ValidValue(spec.Comment); err != nil {
		return err
	}
	if err := samba.ValidUserList(spec.ValidUsers); err != nil {
		return err
	}
	for _, u := range spec.ValidUsers {
		name := strings.TrimLeft(u, "@+&")
		ok := false
		if name != u {
			for _, g := range s.admin().groups {
				ok = ok || g.Name == name
			}
		} else {
			ok = s.findUser(name) >= 0
		}
		if !ok {
			return model.Errorf(model.KindInvalid, "%q does not exist", u)
		}
	}
	return nil
}

func (s *Source) checkACLNames(acl []model.ACLEntry) error {
	if err := samba.ValidACL(acl); err != nil {
		return err
	}
	for _, e := range acl {
		ok := false
		if e.Type == "group" {
			for _, g := range s.admin().groups {
				ok = ok || g.Name == e.Name
			}
		} else {
			ok = s.findUser(e.Name) >= 0
		}
		if !ok {
			return model.Errorf(model.KindInvalid, "%s %q does not exist", e.Type, e.Name)
		}
	}
	return nil
}

func (s *Source) ShareCreate(ctx context.Context, spec model.ShareSpec, acl []model.ACLEntry) (err error) {
	defer func() { s.audit(ctx, "share.create", map[string]any{"spec": spec, "acl": acl}, err, "") }()
	if err := samba.ValidShareName(spec.Name); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.admin()
	if !st.migrated {
		return model.Errorf(model.KindInvalid, "shares are not managed yet – run the migration first")
	}
	if err := s.checkSpecUsers(spec); err != nil {
		return err
	}
	if err := s.checkACLNames(acl); err != nil {
		return err
	}
	c := s.parsedConf()
	for _, sec := range c.Sections {
		if strings.EqualFold(sec.Name, spec.Name) {
			return model.Errorf(model.KindInvalid, "share %q already exists", sec.Name)
		}
	}
	if err := s.checkTMNFS(spec, path.Join(s.cfg.Samba.Volume, spec.Name)); err != nil {
		return err
	}
	text := samba.NewSectionText(spec, path.Join(s.cfg.Samba.Volume, spec.Name), c.Global, samba.ShadowTemplate(c, spec.Name, samba.DefaultLayout()))
	s.setNFS(spec)
	st.sections = append(st.sections, samba.RawSection{Name: spec.Name, File: spec.Name + ".conf", Text: text})
	st.acl[spec.Name] = acl
	return nil
}

func (s *Source) ShareUpdate(ctx context.Context, spec model.ShareSpec) (err error) {
	defer func() { s.audit(ctx, "share.update", map[string]any{"spec": spec}, err, "") }()
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.admin()
	if !st.migrated {
		return model.Errorf(model.KindInvalid, "shares are not managed yet – run the migration first")
	}
	if err := s.checkSpecUsers(spec); err != nil {
		return err
	}
	c := s.parsedConf()
	for i, sec := range st.sections {
		if sec.Name == spec.Name {
			own, _ := samba.Parse([]byte(sec.Text), nil)
			if err := s.checkTMNFS(spec, own.Sections[0].Params["path"]); err != nil {
				return err
			}
			s.setNFS(spec)
			st.sections[i].Text = samba.ApplySpec(sec.Text, spec, own.Sections[0].Params, c.Global, samba.ShadowTemplate(c, spec.Name, samba.DefaultLayout()))
			return nil
		}
	}
	return model.Errorf(model.KindNotFound, "share %q is not managed by the portal", spec.Name)
}

// checkTMNFS validates the Time Machine and NFS part of a spec like the helper does.
func (s *Source) checkTMNFS(spec model.ShareSpec, p string) error {
	if err := samba.ValidTimeMachine(spec); err != nil {
		return err
	}
	if spec.NFS != nil && spec.NFS.Enabled {
		_, err := samba.ExportText(spec.Name, p, *spec.NFS)
		return err
	}
	return nil
}

func (s *Source) setNFS(spec model.ShareSpec) {
	st := s.admin()
	if st.nfs == nil {
		st.nfs = map[string]model.ShareNFS{}
	}
	switch {
	case spec.NFS == nil:
	case spec.NFS.Enabled:
		cl, _ := samba.NormalizeClients(spec.NFS.Clients)
		st.nfs[spec.Name] = model.ShareNFS{Enabled: true, Clients: cl, ReadOnly: spec.NFS.ReadOnly, AllSquash: spec.NFS.AllSquash, AnonUID: spec.NFS.AnonUID, AnonGID: spec.NFS.AnonGID}
	default:
		delete(st.nfs, spec.Name)
	}
}

func (s *Source) SharePreview(_ context.Context, spec model.ShareSpec) (model.SharePreview, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.admin()
	c := s.parsedConf()
	pv := model.SharePreview{Share: spec.Name}
	p := path.Join(s.cfg.Samba.Volume, spec.Name)
	found := false
	for _, sec := range st.sections {
		if sec.Name == spec.Name {
			own, _ := samba.Parse([]byte(sec.Text), nil)
			pv.SMB = samba.ApplySpec(sec.Text, spec, own.Sections[0].Params, c.Global, samba.ShadowTemplate(c, spec.Name, samba.DefaultLayout()))
			p, found = own.Sections[0].Params["path"], true
		}
	}
	if !found {
		pv.SMB = samba.NewSectionText(spec, p, c.Global, samba.ShadowTemplate(c, spec.Name, samba.DefaultLayout()))
	}
	if err := s.checkTMNFS(spec, p); err != nil {
		return pv, err
	}
	if spec.NFS != nil && spec.NFS.Enabled {
		pv.NFSFile = samba.ExportFileName("/etc/exports.d", spec.Name)
		pv.NFS, _ = samba.ExportText(spec.Name, p, *spec.NFS)
	}
	return pv, nil
}

func (s *Source) ShareRemove(ctx context.Context, name string) (err error) {
	defer func() { s.audit(ctx, "share.remove", map[string]any{"name": name}, err, "") }()
	if samba.ProtectedShares[strings.ToLower(name)] {
		return model.Errorf(model.KindDenied, "share %q cannot be removed", name)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.admin()
	if !st.migrated {
		return model.Errorf(model.KindInvalid, "shares are not managed yet – run the migration first")
	}
	for i, sec := range st.sections {
		if sec.Name == name {
			st.sections = append(st.sections[:i], st.sections[i+1:]...)
			delete(st.nfs, name)
			return nil
		}
	}
	return model.Errorf(model.KindNotFound, "share %q is not managed by the portal", name)
}

func (s *Source) ShareDeleteData(ctx context.Context, name, confirm string) (err error) {
	defer func() { s.audit(ctx, "share.delete_data", map[string]any{"name": name, "confirm": confirm}, err, "") }()
	if confirm != name {
		return model.Errorf(model.KindInvalid, "type the exact name to confirm")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sec := range s.parsedConf().Sections {
		if strings.EqualFold(sec.Name, name) {
			return model.Errorf(model.KindInvalid, "share %q still uses this folder – remove it first", sec.Name)
		}
	}
	return nil // simulated: subvolume deleted
}

func (s *Source) ShareACL(_ context.Context, name string) (model.ShareACL, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sec := range s.parsedConf().Sections {
		if sec.Name == name {
			p := sec.Params["path"]
			if p == "" || strings.Contains(p, "%") {
				return model.ShareACL{}, model.Errorf(model.KindInvalid, "share %q has no fixed folder", name)
			}
			e := s.admin().acl[name]
			if e == nil {
				e = []model.ACLEntry{{Type: "group", Name: "users", Perm: "rw"}}
			}
			return model.ShareACL{Path: p, Owner: "0", Group: "100", Mode: "2770", Entries: append([]model.ACLEntry{}, e...), Default: true}, nil
		}
	}
	return model.ShareACL{}, model.Errorf(model.KindNotFound, "share %q does not exist", name)
}

func (s *Source) ShareSetACL(ctx context.Context, name string, acl []model.ACLEntry, recursive bool) (ref model.JobRef, err error) {
	defer func() {
		s.audit(ctx, "share.set_acl", map[string]any{"name": name, "acl": acl, "recursive": recursive}, err, ref.Job)
	}()
	cur, err := s.ShareACL(ctx, name)
	if err != nil {
		return ref, err
	}
	s.mu.Lock()
	if err := s.checkACLNames(acl); err != nil {
		s.mu.Unlock()
		return ref, err
	}
	s.admin().acl[name] = acl
	s.mu.Unlock()
	if !recursive {
		return ref, nil
	}
	lines := []string{"$ setfacl -R -m " + samba.ACLSpec(acl, false) + " -- " + cur.Path}
	for i := 0; i < 12; i++ {
		lines = append(lines, fmt.Sprintf("… %d Dateien bearbeitet", (i+1)*850))
	}
	lines = append(lines, "$ find "+cur.Path+" -xdev -type d -exec setfacl -m "+samba.ACLSpec(acl, true)+" -- {} +")
	return s.start(ctx, "acl", "Rechte übertragen: "+name, "acl:"+name, fakeJob(lines, 300*time.Millisecond, ""), cur.Path)
}

// ---------------- snapshots ----------------

var mockTree = map[string][]model.SnapEntry{
	"": {{Name: "Dokumente", Type: "dir"}, {Name: "Fotos 2025", Type: "dir"}, {Name: "Projekte", Type: "dir"},
		{Name: "Einkaufsliste.txt", Type: "file", Size: 412}, {Name: "Steuer 2025.xlsx", Type: "file", Size: 48213}},
	"Dokumente": {{Name: "Verträge", Type: "dir"}, {Name: "Bericht.pdf", Type: "file", Size: 1_284_112},
		{Name: "Brief an Vermieter.odt", Type: "file", Size: 24_771}},
	"Dokumente/Verträge": {{Name: "Mietvertrag.pdf", Type: "file", Size: 2_402_118}, {Name: "Stromvertrag.pdf", Type: "file", Size: 311_004}},
	"Fotos 2025":         {{Name: "IMG_0001.jpg", Type: "file", Size: 3_912_004}, {Name: "IMG_0002.jpg", Type: "file", Size: 4_120_771}, {Name: "Urlaub", Type: "dir"}},
	"Fotos 2025/Urlaub":  {{Name: "Strand.jpg", Type: "file", Size: 5_011_200}},
	"Projekte":           {{Name: "nasportal", Type: "dir"}, {Name: "notizen.md", Type: "file", Size: 2048}},
	"Projekte/nasportal": {{Name: "README.md", Type: "file", Size: 8192}},
}

func (s *Source) snapExists(snap string) bool {
	for _, n := range s.allSnapNames(time.Now()) {
		if n == snap {
			return true
		}
	}
	return false
}

func (s *Source) allSnapNames(now time.Time) []string {
	return append(mockSnapshotNames(now), s.admin().extraSnaps...)
}

func (s *Source) SnapshotBrowse(_ context.Context, snap, p string) (model.SnapListing, error) {
	if _, _, ok := snapshots.ParseName(snap, time.Local); !ok || strings.Contains(snap, "/") {
		return model.SnapListing{}, model.Errorf(model.KindInvalid, "invalid snapshot name")
	}
	if !s.snapExists(snap) {
		return model.SnapListing{}, model.Errorf(model.KindNotFound, "snapshot %q does not exist", snap)
	}
	rel, err := snapshots.CleanRel(p)
	if err != nil {
		return model.SnapListing{}, err
	}
	entries, ok := mockTree[rel]
	if !ok {
		return model.SnapListing{}, model.Errorf(model.KindNotFound, "%s does not exist", rel)
	}
	_, t, _ := snapshots.ParseName(snap, time.Local)
	out := model.SnapListing{Snapshot: snap, Path: rel, Entries: []model.SnapEntry{}}
	for _, e := range entries {
		e.MTime = t.Add(-time.Duration(len(e.Name)) * 37 * time.Hour).Unix()
		out.Entries = append(out.Entries, e)
	}
	g, _, _ := snapshots.ParseName(snap, time.Local)
	out.LivePath = path.Join(s.cfg.Samba.Volume, g)
	return out, nil
}

func (s *Source) SnapshotRestore(ctx context.Context, snap, p string) (ref model.JobRef, err error) {
	defer func() { s.audit(ctx, "snapshot.restore", map[string]any{"snapshot": snap, "path": p}, err, ref.Job) }()
	rel, err := snapshots.CleanRel(p)
	if err != nil {
		return ref, err
	}
	if rel == "" {
		return ref, model.Errorf(model.KindInvalid, "choose a file or folder inside the snapshot")
	}
	if !s.snapExists(snap) {
		return ref, model.Errorf(model.KindNotFound, "snapshot %q does not exist", snap)
	}
	g, _, _ := snapshots.ParseName(snap, time.Local)
	isDir := false
	for _, e := range mockTree[path.Dir(strings.TrimPrefix("/"+rel, "/"))] {
		if e.Name == path.Base(rel) && e.Type == "dir" {
			isDir = true
		}
	}
	parent := path.Dir(rel)
	if parent == "." {
		parent = ""
	}
	dst := path.Join(s.cfg.Samba.Volume, g, parent, snapshots.RestoreName(path.Base(rel), isDir, time.Now(), 1))
	src := path.Join(s.cfg.Snapshots.Dir, snap, rel)
	return s.start(ctx, "restore", "Wiederherstellen: "+path.Base(rel), "restore:"+dst,
		fakeJob([]string{"$ cp --reflink=auto -a -- " + src + " " + dst, "(simuliert, Btrfs-Reflink: kein zusätzlicher Platz)"}, 600*time.Millisecond, ""), dst)
}

func (s *Source) SnapshotCreate(ctx context.Context, share string) (ref model.JobRef, err error) {
	defer func() { s.audit(ctx, "snapshot.create", map[string]any{"name": share}, err, "") }()
	if err := samba.ValidShareName(share); err != nil {
		return ref, err
	}
	known := false
	for _, n := range mockSnapshotNames(time.Now()) {
		if g, _, _ := snapshots.ParseName(n, time.Local); g == share {
			known = true
		}
	}
	if !known {
		return ref, model.Errorf(model.KindInvalid, "/volume1/%s is not a btrfs subvolume", share)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	name := share + "." + time.Now().Format("20060102T1504")
	for i := 1; ; i++ {
		dup := false
		for _, n := range s.allSnapNames(time.Now()) {
			dup = dup || n == name
		}
		if !dup {
			break
		}
		name = fmt.Sprintf("%s.%s_%d", share, time.Now().Format("20060102T1504"), i)
	}
	s.admin().extraSnaps = append(s.admin().extraSnaps, name)
	return model.JobRef{Target: name}, nil
}

func (s *Source) SnapshotBtrbk(ctx context.Context) (ref model.JobRef, err error) {
	defer func() { s.audit(ctx, "snapshot.btrbk", nil, err, ref.Job) }()
	ts := time.Now().Format("20060102T1504")
	lines := []string{"$ btrbk run", "--------------------------------------------------------------------------------",
		"Backup Summary (btrbk command line client, version 0.32.6)", ""}
	for _, g := range []string{"share", "photo", "music", "video", "homeassistant-backup", "homes"} {
		lines = append(lines, "/volume1/"+g, "+++ /volume1/.snapshots/"+g+"."+ts)
	}
	return s.start(ctx, "btrbk", "btrbk run", "btrbk", fakeJob(lines, 250*time.Millisecond, ""), "")
}

// ---------------- system ----------------

func (s *Source) SystemUpgrade(ctx context.Context) (ref model.JobRef, err error) {
	defer func() { s.audit(ctx, "system.upgrade", nil, err, ref.Job) }()
	lines := []string{"$ apt-get -q -o DPkg::Lock::Timeout=300 update",
		"Hit:1 http://deb.debian.org/debian trixie InRelease",
		"Get:2 http://deb.debian.org/debian trixie-updates InRelease [47.1 kB]",
		"Get:3 http://security.debian.org/debian-security trixie-security InRelease [43.4 kB]",
		"Fetched 90.5 kB in 1s (88.2 kB/s)", "Reading package lists...",
		"$ apt-get -q -y -o DPkg::Lock::Timeout=300 -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold dist-upgrade",
		"Reading package lists...", "Building dependency tree...", "Calculating upgrade...",
		"The following packages will be upgraded:", "  libssl3t64 openssl tzdata",
		"3 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.",
		"Get:1 http://security.debian.org/debian-security trixie-security/main amd64 libssl3t64 amd64 3.5.1-1+deb13u1 [2,288 kB]",
		"Get:2 http://security.debian.org/debian-security trixie-security/main amd64 openssl amd64 3.5.1-1+deb13u1 [1,486 kB]",
		"Preparing to unpack .../libssl3t64_3.5.1-1+deb13u1_amd64.deb ...", "Unpacking libssl3t64:amd64 (3.5.1-1+deb13u1) over (3.5.1-1) ...",
		"Setting up libssl3t64:amd64 (3.5.1-1+deb13u1) ...", "Setting up openssl (3.5.1-1+deb13u1) ...",
		"Setting up tzdata (2025c-0+deb13u1) ...", "Processing triggers for libc-bin (2.41-12) ...", "(simuliert – es wurde nichts installiert)"}
	return s.start(ctx, "upgrade", "Updates installieren", "apt", fakeJob(lines, 220*time.Millisecond, ""), "")
}

func (s *Source) SystemPower(ctx context.Context, action string) (err error) {
	defer func() { s.audit(ctx, "system.power", map[string]any{"action": action}, err, "") }()
	if action != "reboot" && action != "poweroff" {
		return model.Errorf(model.KindInvalid, "unknown action %q", action)
	}
	return nil // simulated: the mock never touches the machine it runs on
}

func (s *Source) RebootSettings(context.Context) model.RebootSettings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return model.RebootSettings{File: s.cfg.Updates.UnattendedConf, AutoReboot: true, AutoRebootSet: true, Time: s.admin().rebootTime}
}

func (s *Source) RebootTimeSet(ctx context.Context, hhmm string) (err error) {
	defer func() { s.audit(ctx, "system.reboot_time", map[string]any{"time": hhmm}, err, "") }()
	if len(hhmm) != 5 || hhmm[2] != ':' || hhmm > "23:59" || hhmm[3] > '5' {
		return model.Errorf(model.KindInvalid, "time must be HH:MM (00:00–23:59)")
	}
	for _, c := range hhmm[:2] + hhmm[3:] {
		if c < '0' || c > '9' {
			return model.Errorf(model.KindInvalid, "time must be HH:MM (00:00–23:59)")
		}
	}
	s.mu.Lock()
	s.admin().rebootTime = hhmm
	s.mu.Unlock()
	return nil
}

func (s *Source) Tasks(context.Context) ([]model.Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]model.Task{}, s.admin().tasks...), nil
}

func (s *Source) TaskAction(ctx context.Context, timer, action string) (err error) {
	defer func() { s.audit(ctx, "task.action", map[string]any{"timer": timer, "action": action}, err, "") }()
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.admin()
	for i, t := range st.tasks {
		if t.Timer != timer {
			continue
		}
		switch action {
		case "run":
			st.tasks[i].Last, st.tasks[i].Result, st.tasks[i].ExitStatus = time.Now().Unix(), "success", 0
		case "enable":
			st.tasks[i].Enabled, st.tasks[i].Active = "enabled", "active"
		case "disable":
			st.tasks[i].Enabled, st.tasks[i].Active, st.tasks[i].Next = "disabled", "inactive", 0
		default:
			return model.Errorf(model.KindInvalid, "unknown action %q", action)
		}
		return nil
	}
	return model.Errorf(model.KindInvalid, "%q is not in [tasks].timers", timer)
}

// ---------------- storage maintenance ----------------

func (s *Source) ScrubStatus(_ context.Context, mount string) (model.ScrubStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.admin()
	out := model.ScrubStatus{Mount: mount, Status: "finished", Started: time.Now().AddDate(0, 0, -12).Format("Mon Jan 2 15:04:05 2006"),
		Duration: "0:41:12", Progress: "1.21TiB", Errors: "no errors found"}
	if !st.scrubStart.IsZero() {
		el := time.Since(st.scrubStart)
		pct := el.Seconds() / 90 * 100 // a "scrub" takes 90 s in the demo
		out.Started = st.scrubStart.Format("Mon Jan 2 15:04:05 2006")
		out.Duration = fmt.Sprintf("0:%02d:%02d", int(el.Minutes()), int(el.Seconds())%60)
		if pct >= 100 {
			out.Status, out.Running = "finished", false
		} else {
			out.Status, out.Running = "running", true
			out.Progress = fmt.Sprintf("%.2fGiB  (%.2f%%)", 1239*pct/100, pct)
		}
	}
	return out, nil
}

func (s *Source) ScrubAction(ctx context.Context, mount, action string) (err error) {
	defer func() { s.audit(ctx, "storage.scrub", map[string]any{"mount": mount, "action": action}, err, "") }()
	if !strings.HasPrefix(mount, "/srv/") {
		return model.Errorf(model.KindInvalid, "%q is not a btrfs mount point", mount)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch action {
	case "start":
		s.admin().scrubStart = time.Now()
	case "cancel":
		s.admin().scrubStart = time.Time{}
	default:
		return model.Errorf(model.KindInvalid, "unknown scrub action %q", action)
	}
	return nil
}

func (s *Source) SmartTest(ctx context.Context, dev, kind string) (err error) {
	defer func() { s.audit(ctx, "storage.smart_test", map[string]any{"device": dev, "kind": kind}, err, "") }()
	if dev != "/dev/sda" {
		return model.Errorf(model.KindInvalid, "invalid device %q", dev)
	}
	if kind != "short" && kind != "long" {
		return model.Errorf(model.KindInvalid, "test must be short or long")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d := 20 * time.Second
	if kind == "long" {
		d = 2 * time.Minute
	}
	s.admin().smartUntil, s.admin().smartKind = time.Now().Add(d), kind
	return nil
}

func (s *Source) Fstrim(ctx context.Context) (ref model.JobRef, err error) {
	defer func() { s.audit(ctx, "storage.fstrim", nil, err, ref.Job) }()
	return s.start(ctx, "fstrim", "fstrim", "fstrim", fakeJob([]string{"$ fstrim -av",
		"/srv/dev-disk-by-uuid-7d1e4f2a-data: 412.3 GiB (442701807616 bytes) trimmed on /dev/mapper/data",
		"/boot/efi: 505.9 MiB (530477056 bytes) trimmed on /dev/sda1",
		"/: 49.8 GiB (53472862208 bytes) trimmed on /dev/mapper/system"}, 700*time.Millisecond, ""), "")
}

func (s *Source) smartSelfTest() *model.SelfTest {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.admin()
	ok := true
	t := &model.SelfTest{LastType: "Short offline", LastState: "Completed without error", LastOK: &ok, LastHours: 8410}
	if time.Now().Before(st.smartUntil) {
		total := 20.0
		if st.smartKind == "long" {
			total = 120
		}
		t.Running = true
		t.Remaining = int(time.Until(st.smartUntil).Seconds()/total*10+1) * 10
		if t.Remaining > 90 {
			t.Remaining = 90
		}
	} else if !st.smartUntil.IsZero() {
		t.LastType = map[string]string{"short": "Short offline", "long": "Extended offline"}[st.smartKind]
		t.LastHours = 8421 + int64(s.uptime()/3600)
	}
	return t
}

// ---------------- stacks ----------------

func (s *Source) StackList(context.Context) ([]model.Stack, error) {
	seen := map[string]bool{}
	var out []model.Stack
	for _, c := range s.Containers(context.Background()).Containers {
		if c.Project != "" && !seen[c.Project] {
			seen[c.Project] = true
			out = append(out, model.Stack{Name: c.Project, Dir: "/volume1/docker/" + c.Project, File: "compose.yaml", Containers: []model.Container{}})
		}
	}
	out = append(out, model.Stack{Name: "nextcloud-test", Dir: "/volume1/docker/nextcloud-test", File: "docker-compose.yml", Containers: []model.Container{}})
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (s *Source) Stacks(ctx context.Context) ([]model.Stack, []model.Container, error) {
	st, _ := s.StackList(ctx)
	st, loose := stacks.Attach(st, s.Containers(ctx).Containers)
	if loose == nil {
		loose = []model.Container{}
	}
	return st, loose, nil
}

func (s *Source) StackAction(ctx context.Context, name, action string) (ref model.JobRef, err error) {
	defer func() { s.audit(ctx, "stack.action", map[string]any{"name": name, "action": action}, err, ref.Job) }()
	if !stacks.Actions[action] {
		return ref, model.Errorf(model.KindInvalid, "unknown stack action %q", action)
	}
	list, _ := s.StackList(ctx)
	var st *model.Stack
	for i := range list {
		if list[i].Name == name {
			st = &list[i]
		}
	}
	if st == nil {
		return ref, model.Errorf(model.KindNotFound, "stack %q not found", name)
	}
	var lines []string
	for _, argv := range stacks.Commands([]string{"docker", "compose"}, *st, action) {
		lines = append(lines, "$ "+strings.Join(argv, " "))
		switch argv[len(argv)-1] {
		case "pull":
			lines = append(lines, " ✔ Pulled", " "+name+" Pulled")
		default:
			lines = append(lines, " Container "+name+"-1  Started")
		}
	}
	newState, newStatus := "running", "Up Less than a second"
	if action == "down" {
		newState, newStatus = "exited", "Exited (0) Less than a second ago"
	}
	run := fakeJob(lines, 350*time.Millisecond, "")
	return s.start(ctx, "stack", "Stapel "+name+": "+action, "stack:"+name, func(c context.Context, emit func(string)) error {
		err := run(c, emit)
		s.mu.Lock()
		for i := range s.containers {
			if s.containers[i].Project == name {
				s.containers[i].State, s.containers[i].Status, s.containers[i].Health = newState, newStatus, ""
			}
		}
		s.mu.Unlock()
		return err
	}, st.Dir)
}
