package sftp

import (
	"context"
	"fmt"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"

	"nasportal/internal/model"
)

// Actions of a Request.
const (
	ActSave       = "account_save"
	ActDelete     = "account_delete"
	ActServiceOn  = "service_on"
	ActServiceOff = "service_off"
	ActTest       = "test"
)

// env is what the checks need from the device.
type env struct {
	users  map[string]UserDef
	shares map[string]ShareDef
	list   []ShareDef
}

func (s *Service) env() (env, error) {
	e := env{users: map[string]UserDef{}, shares: map[string]ShareDef{}}
	if s.Users != nil {
		us, err := s.Users()
		if err != nil {
			return e, err
		}
		for _, u := range us {
			e.users[u.Name] = u
		}
	}
	if s.Shares != nil {
		sh, err := s.Shares()
		if err != nil {
			return e, err
		}
		for _, x := range sh {
			e.shares[x.Name] = x
		}
		e.list = sh
	}
	return e, nil
}

// accountState is the state of an account: active, disabled, expired, idle (nothing to log in with), no_folders,
// user_missing, user_refused, user_locked.
func (s *Service) accountState(a Account, e env) string {
	if !a.Active {
		return "disabled"
	}
	if s.expired(a) {
		return "expired"
	}
	if st, _ := checkUser(a.Name, e.users); st != "" {
		return st
	}
	if e.users[a.Name].Locked {
		return "user_locked"
	}
	if len(a.Keys) == 0 && !(s.Passwords && a.Password) {
		return "idle"
	}
	return "active"
}

// wanted is the result of a computation of the desired files for a state.
type wanted struct {
	files    map[string]*string // paths of the device (nil = remove)
	eff      []Account
	mounts   []mountSpec
	views    map[string][]MountView
	states   map[string]string
	hasUnit  bool
	dirs     []string // mount points to create (paths of the device)
	chroots  []string
	problems []Finding
}

// compute derives the generated files, the mounts and the views from a state.
func (s *Service) compute(st State, e env) (wanted, error) {
	w := wanted{files: map[string]*string{}, views: map[string][]MountView{}, states: map[string]string{}}
	keep := map[string]bool{}
	for _, a := range st.Accounts {
		state := s.accountState(a, e)
		var ms []mountSpec
		var views []MountView
		taken := map[string]bool{}
		for _, g := range a.Grants {
			r := s.resolveGrant(a.Name, g, e.shares)
			mode := "ro"
			if g.Write {
				mode = "rw"
			}
			v := MountView{Name: r.Name, Share: g.Share, Source: r.Source, Mode: mode, Problems: r.Probs}
			if r.Name != "" && taken[strings.ToLower(r.Name)] {
				v.Problems = append(v.Problems, fnd("name_twice", "name", r.Name))
			}
			taken[strings.ToLower(r.Name)] = true
			views = append(views, v)
			if len(v.Problems) == 0 {
				ms = append(ms, mountSpec{Account: a.Name, Name: r.Name, Source: r.Source, Write: g.Write})
			}
		}
		if state == "active" && len(ms) == 0 {
			state = "no_folders"
		}
		w.views[a.Name], w.states[a.Name] = views, state
		if state != "active" {
			continue
		}
		w.eff = append(w.eff, a)
		w.mounts = append(w.mounts, ms...)
		keep[a.Name] = true
		kf := "/" + keysDir + "/" + a.Name
		c := s.authorizedKeys(a)
		w.files[kf] = &c
		w.chroots = append(w.chroots, s.chrootOf(a.Name))
		for _, m := range ms {
			w.dirs = append(w.dirs, m.target())
		}
	}
	// key files of accounts that cannot log in (any more) go away
	for _, f := range s.keyFiles() {
		if !keep[strings.TrimPrefix(f, "/"+keysDir+"/")] {
			w.files[f] = nil
		}
	}
	if len(w.eff) > 0 {
		p := renderParams{Port: s.port(), Accounts: w.eff, Passwords: s.Passwords, Mounts: w.mounts}
		conf := renderSSHD(p)
		unit, err := renderUnit(p)
		if err != nil {
			return w, err
		}
		mounts := renderMounts(s.volume(), w.mounts)
		w.files["/"+confFile], w.files["/"+unitFile], w.files["/"+mountsFile] = &conf, &unit, &mounts
		w.hasUnit = true
	}
	return w, nil
}

func (s *Service) title(r Request) string {
	switch r.Action {
	case ActSave:
		if r.Account != nil {
			return "save SFTP account " + r.Account.Name
		}
	case ActDelete:
		return "delete SFTP account " + r.Name
	case ActServiceOn:
		return "start SFTP access"
	case ActServiceOff:
		return "stop SFTP access"
	case ActTest:
		return "check SFTP account " + r.Name
	}
	return "SFTP"
}

// planned is a Plan with everything Apply needs.
type planned struct {
	Plan      Plan
	state     State
	want      wanted
	wantRun   bool
	restart   bool // folders or keys went away: running sessions must end
	changed   bool // some file differs
	confNew   bool
	unitNew   bool
	removed   []string
	stateText string
}

func (p *planned) block(code string, kv ...any) {
	p.Plan.Blockers = append(p.Plan.Blockers, fnd(code, kv...))
}
func (p *planned) warn(code string, kv ...any) {
	p.Plan.Warnings = append(p.Plan.Warnings, fnd(code, kv...))
}
func (p *planned) step(code string, kv ...any) {
	f := fnd(code, kv...)
	p.Plan.Steps = append(p.Plan.Steps, Step{Code: f.Code, Args: f.Args})
}

func findAccount(st State, name string) (int, bool) {
	for i, a := range st.Accounts {
		if a.Name == name {
			return i, true
		}
	}
	return -1, false
}

// plan computes the change without touching anything but reading the device (and, for the access check,
// asking the file system what the account may do).
func (s *Service) plan(ctx context.Context, r Request) planned {
	p := planned{Plan: Plan{Title: s.title(r), Steps: []Step{}, Warnings: []Finding{}, Blockers: []Finding{}}}
	p.Plan.Confirm = p.Plan.Title
	st := s.loadState()
	old := st
	old.Accounts = append([]Account(nil), st.Accounts...)
	st.Accounts = append([]Account(nil), st.Accounts...)
	e, err := s.env()
	if err != nil {
		p.block("device_unreadable", "error", err.Error())
		return p
	}
	switch r.Action {
	case ActSave:
		s.planSave(ctx, &p, &st, e, r)
	case ActDelete:
		i, ok := findAccount(st, r.Name)
		if !ok {
			p.block("account_unknown", "name", r.Name)
			break
		}
		st.Accounts = append(append([]Account{}, st.Accounts[:i]...), st.Accounts[i+1:]...)
		p.removed = append(p.removed, r.Name)
		p.step("account_delete", "name", r.Name)
	case ActServiceOn:
		if st.ServiceOn {
			p.block("nothing_to_do")
		}
		st.ServiceOn = true
		p.step("service_start", "port", s.port())
		p.warn("exposure_note", "port", s.port())
	case ActServiceOff:
		if !st.ServiceOn {
			p.block("nothing_to_do")
		}
		st.ServiceOn = false
		p.step("service_stop")
	case ActTest:
		s.planTest(ctx, &p, st, e, r.Name)
		return p
	default:
		p.block("action_unknown", "action", r.Action)
	}
	if len(p.Plan.Blockers) > 0 {
		return p
	}
	w, err := s.compute(st, e)
	if err != nil {
		p.block("render_failed", "error", err.Error())
		return p
	}
	p.state, p.want = st, w
	p.wantRun = st.ServiceOn && len(w.eff) > 0
	if r.Action == ActServiceOn && len(w.eff) == 0 {
		p.block("no_login_account")
		return p
	}
	// what differs from the device
	for path, c := range w.files {
		if !same(s.readOld(path), c) {
			p.changed = true
			switch path {
			case "/" + confFile:
				p.confNew = true
			case "/" + unitFile:
				p.unitNew = true
			}
		}
	}
	// running sessions end when folders change or a login is withdrawn
	oldW, _ := s.compute(old, e)
	oldKeys := map[string]bool{}
	for _, a := range oldW.eff {
		for _, k := range a.Keys {
			oldKeys[a.Name+" "+k.Fingerprint] = true
		}
	}
	newKeys := map[string]bool{}
	for _, a := range w.eff {
		for _, k := range a.Keys {
			newKeys[a.Name+" "+k.Fingerprint] = true
		}
	}
	for k := range oldKeys {
		if !newKeys[k] {
			p.restart = true
		}
	}
	if p.unitNew {
		p.restart = true
	}
	if string(marshalState(st)) != string(marshalState(old)) {
		p.changed = true
	}
	if !p.changed && r.Action != ActServiceOn && r.Action != ActServiceOff {
		p.block("nothing_to_do")
		return p
	}
	if p.changed && r.Action != ActServiceOn && r.Action != ActServiceOff {
		if len(w.files) > 0 {
			p.step("files", "count", len(w.files))
		}
		if p.confNew {
			p.step("config_check")
		}
		if p.wantRun {
			if p.restart {
				p.step("service_restart")
			} else if p.confNew {
				p.step("service_reload")
			}
		} else if st.ServiceOn {
			p.warn("service_idle")
		}
	}
	if r.Action == ActServiceOn || r.Action == ActServiceOff {
		p.step("config_check")
	}
	p.Plan.OK = true
	return p
}

func same(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// planSave checks an account form and changes st.
func (s *Service) planSave(ctx context.Context, p *planned, st *State, e env, r Request) {
	in := r.Account
	if in == nil {
		p.block("account_missing")
		return
	}
	if err := ValidName(in.Name); err != nil {
		p.block("name_invalid", "error", err.Error())
		return
	}
	i, exists := findAccount(*st, in.Name)
	switch {
	case in.Create && exists:
		p.block("account_exists", "name", in.Name)
		return
	case !in.Create && !exists:
		p.block("account_unknown", "name", in.Name)
		return
	}
	if in.Create && len(st.Accounts) >= MaxAccounts {
		p.block("too_many_accounts", "max", MaxAccounts)
		return
	}
	if _, f := checkUser(in.Name, e.users); f != nil {
		p.Plan.Blockers = append(p.Plan.Blockers, *f)
		return
	}
	acc := Account{Name: in.Name, Active: in.Active, Password: in.Password, Comment: cleanComment(in.Comment), Created: s.now().Format("2006-01-02")}
	if exists {
		acc.Created = st.Accounts[i].Created
	}
	// keys: the old ones minus the removed ones plus the new ones
	var keys []Key
	if exists {
		drop := map[string]bool{}
		for _, f := range in.RemoveKeys {
			drop[f] = true
		}
		for _, k := range st.Accounts[i].Keys {
			if !drop[k.Fingerprint] {
				keys = append(keys, k)
			}
		}
	}
	if len(in.AddKeys) > 0 {
		add, err := parseKeys(in.AddKeys)
		if err != nil {
			p.block("key_invalid", "error", err.Error())
			return
		}
		have := map[string]bool{}
		for _, k := range keys {
			have[k.Fingerprint] = true
		}
		for _, k := range add {
			if !have[k.Fingerprint] {
				keys = append(keys, k)
			}
		}
	}
	if len(keys) > MaxKeys {
		p.block("too_many_keys", "max", MaxKeys)
		return
	}
	acc.Keys = append([]Key{}, keys...)
	if in.Password && !s.Passwords {
		p.block("passwords_off")
	}
	if in.Expires != "" {
		t, err := expiryOf(in.Expires)
		if err != nil {
			p.block("expiry_invalid")
		} else if t.AddDate(0, 0, 1).Before(s.now()) {
			p.block("expiry_past")
		}
		if in.Password {
			p.block("password_expiry")
		}
		acc.Expires = in.Expires
	}
	if in.Active && len(acc.Keys) == 0 && !(in.Password && s.Passwords) {
		p.block("no_credentials")
	}
	if len(in.Grants) == 0 {
		p.block("no_grants")
	}
	if len(in.Grants) > MaxGrants {
		p.block("too_many_grants", "max", MaxGrants)
		return
	}
	// every folder is checked and named; the names must differ
	names := map[string]bool{}
	sources := map[string]bool{}
	user := e.users[in.Name]
	for _, g := range in.Grants {
		res := s.resolveGrant(in.Name, g, e.shares)
		res.Grant.Name = res.Name
		label := g.Share
		if g.Path != "" {
			label += "/" + g.Path
		}
		for _, f := range res.Probs {
			f.Args = merge(f.Args, "folder_label", label)
			p.Plan.Blockers = append(p.Plan.Blockers, f)
		}
		acc.Grants = append(acc.Grants, res.Grant)
		mode := "ro"
		if g.Write {
			mode = "rw"
		}
		mv := MountView{Name: res.Name, Share: g.Share, Source: res.Source, Mode: mode, Problems: res.Probs}
		if len(res.Probs) == 0 {
			if names[strings.ToLower(res.Name)] {
				p.block("name_twice", "name", res.Name)
			}
			if sources[res.Source] {
				p.block("folder_twice", "folder", label)
			}
			names[strings.ToLower(res.Name)], sources[res.Source] = true, true
			s.notesFor(ctx, p, &mv, e, user, g)
		}
		p.Plan.Mounts = append(p.Plan.Mounts, mv)
	}
	if exists {
		st.Accounts[i] = acc
	} else {
		st.Accounts = append(st.Accounts, acc)
	}
	if in.Password {
		p.warn("password_on")
	}
	if acc.Active {
		for _, g := range acc.Grants {
			if g.Write {
				p.step("grants_rw", "folder", g.Share)
				break
			}
		}
	}
	p.step("account_save", "name", in.Name, "folders", len(acc.Grants), "keys", len(acc.Keys))
	// a form can leave the account unusable: the plan says so
	if in.Active && len(p.Plan.Blockers) == 0 {
		if sstate := s.accountState(acc, e); sstate != "active" {
			p.warn("account_state", "state", sstate)
		}
	}
}

func merge(m map[string]any, kv ...any) map[string]any {
	if m == nil {
		m = map[string]any{}
	}
	for i := 0; i+1 < len(kv); i += 2 {
		m[fmt.Sprint(kv[i])] = kv[i+1]
	}
	return m
}

// notesFor adds what the Samba rules and the file rights mean for one folder of an account.
func (s *Service) notesFor(ctx context.Context, p *planned, mv *MountView, e env, u UserDef, g Grant) {
	mv.Access = s.probe(ctx, u, mv.Source)
	if sh, ok := e.shares[g.Share]; ok {
		if sh.ForceUser != "" && sh.ForceUser != u.Name {
			p.warn("force_user", "share", g.Share, "user", sh.ForceUser)
		}
		s.sambaRules(p, sh, u, g)
	}
	switch mv.Access {
	case "none":
		p.warn("no_access", "name", mv.Name, "user", u.Name)
	case "r":
		if g.Write {
			p.warn("read_only_by_rights", "name", mv.Name, "user", u.Name)
		}
	}
}

// listMatch tells whether the account is named by a Samba user list: certain = the answer does not depend on the
// primary group (which the list of groups of the account may not contain).
func listMatch(list []string, u UserDef) (match, hasGroups bool) {
	for _, e := range list {
		e = strings.TrimSpace(e)
		if e == "" {
			continue
		}
		if g := strings.TrimLeft(e, "@+&"); g != e {
			hasGroups = true
			for _, ug := range u.Groups {
				if ug == g {
					match = true
				}
			}
			continue
		}
		if strings.EqualFold(e, u.Name) {
			match = true
		}
	}
	return
}

// sambaRules compares the access rules of the Samba share with what the account asks for. A rule that locks the
// account out of the share is a blocker (the grant would give SFTP access Samba refuses); rules that only differ in
// effect are warnings, because SFTP follows the file rights, not smb.conf.
func (s *Service) sambaRules(p *planned, sh ShareDef, u UserDef, g Grant) {
	if m, _ := listMatch(sh.InvalidUsers, u); m {
		p.block("share_invalid_user", "share", g.Share, "user", u.Name)
		return
	}
	if len(sh.ValidUsers) > 0 {
		m, groups := listMatch(sh.ValidUsers, u)
		switch {
		case m:
		case groups:
			// a group rule may match through the primary group, which is not in the list of groups
			p.warn("share_valid_users_group", "share", g.Share, "user", u.Name)
		default:
			p.block("share_valid_users", "share", g.Share, "user", u.Name)
			return
		}
	}
	if g.Write {
		rm, _ := listMatch(sh.ReadList, u)
		wm, _ := listMatch(sh.WriteList, u)
		switch {
		case rm && !wm:
			p.warn("share_read_list", "share", g.Share, "user", u.Name)
		case sh.ReadOnly && !wm:
			p.warn("share_read_only", "share", g.Share)
		}
	}
	for _, v := range sh.Veto {
		for _, c := range strings.Split(g.Path, "/") {
			if ok, _ := path.Match(v, c); ok && c != "" {
				p.warn("share_veto", "share", g.Share, "pattern", v)
				break
			}
		}
	}
	if len(sh.HostsAllow) > 0 || len(sh.HostsDeny) > 0 {
		p.warn("share_hosts", "share", g.Share)
	}
}

// probe asks the file system what the account may do in a folder: rw, r, none, unknown (not checkable).
func (s *Service) probe(ctx context.Context, u UserDef, path string) string {
	if s.Run == nil || u.UID < 1000 {
		return "unknown"
	}
	test := func(flag string) (bool, bool) {
		_, err := s.Run(ctx, "", "setpriv", "--reuid", strconv.Itoa(u.UID), "--regid", strconv.Itoa(u.GID), "--init-groups", "--",
			"test", flag, s.p(path))
		if err == nil {
			return true, true
		}
		return false, strings.Contains(err.Error(), "exit status 1")
	}
	r, ok := test("-r")
	if !ok {
		return "unknown"
	}
	x, _ := test("-x")
	if !r || !x {
		return "none"
	}
	if w, _ := test("-w"); w {
		return "rw"
	}
	return "r"
}

// planTest shows what an account sees; it never changes anything.
func (s *Service) planTest(ctx context.Context, p *planned, st State, e env, name string) {
	i, ok := findAccount(st, name)
	if !ok {
		p.block("account_unknown", "name", name)
		return
	}
	a := st.Accounts[i]
	w, err := s.compute(st, e)
	if err != nil {
		p.block("render_failed", "error", err.Error())
		return
	}
	u := e.users[name]
	for _, v := range w.views[name] {
		if len(v.Problems) == 0 {
			v.Access = s.probe(ctx, u, v.Source)
		}
		p.Plan.Mounts = append(p.Plan.Mounts, v)
	}
	if state := w.states[name]; state != "active" {
		p.warn("account_state", "state", state)
	}
	if !s.Passwords && a.Password {
		p.warn("passwords_off_now")
	}
	p.step("test_view", "account", name, "folders", len(p.Plan.Mounts))
	p.Plan.OK = true
}

// Plan is the dry run of a request.
func (s *Service) Plan(ctx context.Context, r Request) Plan {
	p := s.plan(ctx, r)
	return p.Plan
}

// Err makes a refused plan an error for the caller.
func (p Plan) Err() error {
	if len(p.Blockers) == 0 {
		return nil
	}
	b := p.Blockers[0]
	msg := b.Code
	if len(b.Args) > 0 {
		keys := make([]string, 0, len(b.Args))
		for k := range b.Args {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var kv []string
		for _, k := range keys {
			kv = append(kv, fmt.Sprintf("%s=%v", k, b.Args[k]))
		}
		msg += " (" + strings.Join(kv, ", ") + ")"
	}
	return model.Errorf(model.KindInvalid, "%s", msg)
}

// ownedDir checks that a folder of the chroot tree is a real folder, owned by Owner and not writable by anyone else.
func (s *Service) checkDir(path string) error {
	st, err := os.Lstat(s.p(path))
	if err != nil {
		return err
	}
	if st.Mode()&os.ModeSymlink != 0 || !st.IsDir() {
		return fmt.Errorf("%s is not a plain folder", path)
	}
	if uid, ok := ownerOf(st); ok && uid != s.Owner {
		return fmt.Errorf("%s is not owned by the system (uid %d)", path, uid)
	}
	if st.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("%s is writable by others (%o)", path, st.Mode().Perm())
	}
	return nil
}
