package sftp

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"nasportal/internal/model"
)

var update = flag.Bool("update", false, "rewrite the golden files")

func wire(parts ...[]byte) []byte {
	var out []byte
	for _, p := range parts {
		var l [4]byte
		binary.BigEndian.PutUint32(l[:], uint32(len(p)))
		out = append(append(out, l[:]...), p...)
	}
	return out
}

func edFromSeed(b byte, comment string) string {
	seed := make([]byte, 32)
	for i := range seed {
		seed[i] = b
	}
	pub := ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey)
	return "ssh-ed25519 " + base64.StdEncoding.EncodeToString(wire([]byte("ssh-ed25519"), pub)) + " " + comment
}

func edRandom(t *testing.T) string {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return "ssh-ed25519 " + base64.StdEncoding.EncodeToString(wire([]byte("ssh-ed25519"), pub)) + " test"
}

func rsaLine(bits int) string {
	n := make([]byte, (bits+7)/8)
	_, _ = rand.Read(n)
	n[0] |= 0x80
	n[len(n)-1] |= 1
	return "ssh-rsa " + base64.StdEncoding.EncodeToString(wire([]byte("ssh-rsa"), []byte{1, 0, 1}, append([]byte{0}, n...))) + " me"
}

// fakeRun records every call and answers like the programs would.
type fakeRun struct {
	mu        sync.Mutex
	calls     []string
	active    string // ActiveState
	enabled   bool
	sshdFail  bool
	probe     map[string]string // flag -> "ok"/"deny"
	failStart bool
	journal   string
}

func (f *fakeRun) run(_ context.Context, _ string, name string, args ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	line := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, line)
	switch {
	case name == "systemctl" && args[0] == "show":
		us := "disabled"
		if f.enabled {
			us = "enabled"
		}
		st := f.active
		if st == "" {
			st = "inactive"
		}
		return "ActiveState=" + st + "\nUnitFileState=" + us + "\nLoadState=loaded", nil
	case name == "systemctl" && args[0] == "enable":
		if f.failStart {
			return "Job for ananas-sftp.service failed", fmt.Errorf("systemctl: failed")
		}
		f.active, f.enabled = "active", true
	case name == "systemctl" && args[0] == "restart":
		if f.failStart {
			return "failed", fmt.Errorf("systemctl: failed")
		}
		f.active = "active"
	case name == "systemctl" && args[0] == "disable":
		f.active, f.enabled = "inactive", false
	case name == "sshd":
		if f.sshdFail {
			return "/etc/ananas-sftp/sshd_config.new line 3: Bad configuration option: Foo", fmt.Errorf("sshd: bad")
		}
	case name == "ssh-keygen":
		path := args[len(args)-1]
		_ = os.WriteFile(path, []byte("PRIVATE"), 0o600)
		_ = os.WriteFile(path+".pub", []byte(edFromSeed(9, "ananas-sftp")+"\n"), 0o644)
	case name == "setpriv":
		flag := args[len(args)-2]
		if f.probe[flag] == "deny" {
			return "", fmt.Errorf("setpriv: exit status 1")
		}
	case name == "journalctl":
		return f.journal, nil
	case name == "ss":
		return "ESTAB 0 0 10.0.0.2:2023 1.2.3.4:5555\nESTAB 0 0 10.0.0.2:2023 1.2.3.5:5556", nil
	}
	return "", nil
}

func (f *fakeRun) has(sub string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if strings.Contains(c, sub) {
			return true
		}
	}
	return false
}

func (f *fakeRun) reset() { f.mu.Lock(); f.calls = nil; f.mu.Unlock() }

type rig struct {
	t    *testing.T
	s    *Service
	f    *fakeRun
	root string
}

func newRig(t *testing.T) *rig {
	t.Helper()
	root := t.TempDir()
	for _, d := range []string{"volume1/Fotos/2024", "volume1/Fotos/privat", "volume1/Dokumente", "volume1/_vm", "volume1/docker", "volume1/homes/anna",
		"volume1/homes/ben", "volume1/Meine Bilder", "volume1/Scans", "etc", "srv"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	f := &fakeRun{probe: map[string]string{}}
	s := &Service{Root: root, StateDir: t.TempDir(), Run: f.run, Volume: "/volume1", Owner: os.Getuid(),
		Now: func() time.Time { return time.Date(2026, 12, 3, 12, 0, 0, 0, time.Local) },
		Shares: func() ([]ShareDef, error) {
			return []ShareDef{{Name: "Fotos", Path: "/volume1/Fotos"}, {Name: "Dokumente", Path: "/volume1/Dokumente", ForceUser: "paperless"},
				{Name: "vm", Path: "/volume1/_vm"}, {Name: "dockerdata", Path: "/volume1/docker"}, {Name: "alles", Path: "/volume1"},
				{Name: "Bilder", Path: "/volume1/Meine Bilder"}, {Name: "Scans", Path: "/volume1/Scans", ReadOnly: true},
				{Name: "home", Path: "/srv/samba-home/%U"}}, nil
		},
		Users: func() ([]UserDef, error) {
			return []UserDef{{Name: "anna", UID: 1001, GID: 100, Groups: []string{"users"}}, {Name: "ben", UID: 1002, GID: 100, Groups: []string{"users"}},
				{Name: "alice", UID: 1000, GID: 100, Groups: []string{"users", "sudo", "administrators"}},
				{Name: "daemon", UID: 1, GID: 1}, {Name: "lena", UID: 1003, GID: 100, Groups: []string{"users"}, Locked: true}}, nil
		}}
	return &rig{t: t, s: s, f: f, root: root}
}

func (r *rig) apply(req Request) error {
	r.t.Helper()
	p := r.s.Plan(context.Background(), req)
	if err := p.Err(); err != nil {
		return err
	}
	_, run, err := r.s.Prepare(context.Background(), req, p.Confirm, "tester")
	if err != nil {
		return err
	}
	return run(context.Background(), func(string) {})
}

func (r *rig) read(rel string) string {
	b, err := os.ReadFile(filepath.Join(r.root, rel))
	if err != nil {
		return ""
	}
	return string(b)
}

func annaSave(t *testing.T, keys ...string) Request {
	return Request{Action: ActSave, Account: &AccountInput{Name: "anna", Create: true, Active: true, AddKeys: keys,
		Grants: []Grant{{Share: "Fotos", Write: true}, {Share: "Dokumente", Path: "", Write: false}}}}
}

func codes(fs []Finding) string {
	var c []string
	for _, f := range fs {
		c = append(c, f.Code)
	}
	return strings.Join(c, ",")
}

func TestGolden(t *testing.T) {
	r := newRig(t)
	k1, k2 := edFromSeed(1, "anna@phone"), edFromSeed(2, "")
	ks, err := parseKeys([]string{k1, k2})
	if err != nil {
		t.Fatal(err)
	}
	anna := Account{Name: "anna", Active: true, Keys: ks[:1], Expires: "2027-03-31"}
	ben := Account{Name: "ben", Active: true, Keys: ks[1:], Password: true}
	p := renderParams{Port: 2023, Accounts: []Account{anna, ben}, Passwords: true, Mounts: []mountSpec{
		{Account: "anna", Name: "Fotos", Source: "/volume1/Fotos", Write: true},
		{Account: "anna", Name: "Scans", Source: "/volume1/Scans/2024", Write: false},
		{Account: "ben", Name: "home", Source: "/volume1/homes/ben", Write: true}}}
	unit, err := renderUnit(p)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{"sshd_config.golden": renderSSHD(p), "unit.golden": unit, "authorized_keys_anna.golden": r.s.authorizedKeys(anna),
		"authorized_keys_ben.golden": r.s.authorizedKeys(ben)}
	p.Passwords = false
	got["sshd_config_nopw.golden"] = renderSSHD(p)
	for name, content := range got {
		path := filepath.Join("testdata", name)
		if *update {
			_ = os.MkdirAll("testdata", 0o755)
			if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(want) != content {
			t.Errorf("%s differs:\n%s", name, content)
		}
	}
	// the invariants the golden files must keep
	c := got["sshd_config.golden"]
	for _, need := range []string{"AllowUsers anna ben", "ChrootDirectory /srv/ananas-sftp/%u", "ForceCommand internal-sftp -u 0007", "MaxAuthTries 3", "LoginGraceTime 20",
		"PasswordAuthentication no", "PermitTTY no", "AllowTcpForwarding no", "X11Forwarding no", "UsePAM no", "Match User ben\n    PasswordAuthentication yes\n"} {
		if !strings.Contains(c, need) {
			t.Errorf("sshd_config lacks %q", need)
		}
	}
	if strings.Contains(got["sshd_config_nopw.golden"], "Match") {
		t.Error("no password block without [sftp] passwords")
	}
	if !strings.Contains(got["authorized_keys_anna.golden"], `restrict,expiry-time="202704010000" ssh-ed25519 `) || strings.Contains(got["authorized_keys_anna.golden"], "anna@phone") {
		t.Errorf("authorized keys: %q", got["authorized_keys_anna.golden"])
	}
	if !strings.Contains(unit, "BindPaths=-/volume1/Fotos:/srv/ananas-sftp/anna/Fotos\n") || !strings.Contains(unit, "BindReadOnlyPaths=-/volume1/Scans/2024:/srv/ananas-sftp/anna/Scans\n") {
		t.Errorf("unit: %s", unit)
	}
	if strings.Contains(unit, "BindPaths=-/volume1/Scans") {
		t.Error("a read-only folder must not be in BindPaths")
	}
	if _, err := renderUnit(renderParams{Mounts: []mountSpec{{Account: "a", Name: "x", Source: "/volume1/a b"}}}); err == nil {
		t.Error("a path with a space must not reach the unit")
	}
}

func TestSaveCreatesEverything(t *testing.T) {
	r := newRig(t)
	if err := r.apply(annaSave(t, edRandom(t))); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"etc/ananas-sftp/sshd_config", "etc/ananas-sftp/keys/anna", "etc/systemd/system/ananas-sftp.service", "etc/ananas-sftp/ssh_host_ed25519_key.pub"} {
		if r.read(rel) == "" {
			t.Errorf("%s missing", rel)
		}
	}
	if st, err := os.Lstat(filepath.Join(r.root, "srv/ananas-sftp/anna/Fotos")); err != nil || !st.IsDir() || st.Mode().Perm() != 0o755 {
		t.Errorf("mount point: %v %v", st, err)
	}
	if st, _ := os.Stat(filepath.Join(r.root, "srv/ananas-sftp/anna")); st.Mode().Perm() != 0o755 {
		t.Errorf("chroot mode %o", st.Mode().Perm())
	}
	unit := r.read("etc/systemd/system/ananas-sftp.service")
	if !strings.Contains(unit, "BindPaths=-/volume1/Fotos:/srv/ananas-sftp/anna/Fotos") || !strings.Contains(unit, "BindReadOnlyPaths=-/volume1/Dokumente:/srv/ananas-sftp/anna/Dokumente") {
		t.Errorf("mount plan (ro/rw): %s", unit)
	}
	if r.f.has("systemctl enable") || r.f.has("systemctl restart") {
		t.Errorf("the service must not start before the administrator starts it: %v", r.f.calls)
	}
	if !r.f.has("sshd -t -f") || !r.f.has("daemon-reload") {
		t.Errorf("calls: %v", r.f.calls)
	}
	st := r.s.Status(context.Background())
	if len(st.Accounts) != 1 || st.Accounts[0].State != "active" || st.Service.Active != "inactive" || st.HostKey == "" {
		t.Errorf("status: %+v", st)
	}
	// the answer holds fingerprints, never key lines
	b := fmt.Sprintf("%+v", st)
	if strings.Contains(b, "AAAAC3") {
		t.Error("a key is part of the status")
	}
	// start, then a change reloads / restarts
	if err := r.apply(Request{Action: ActServiceOn}); err != nil || !r.f.has("systemctl enable --now") {
		t.Fatalf("start: %v %v", err, r.f.calls)
	}
	r.f.reset()
	// new key only: nothing to restart or reload
	if err := r.apply(Request{Action: ActSave, Account: &AccountInput{Name: "anna", Active: true, AddKeys: []string{edRandom(t)}, Grants: annaSave(t).Account.Grants}}); err != nil {
		t.Fatal(err)
	}
	if r.f.has("systemctl restart") || r.f.has("systemctl reload") {
		t.Errorf("a new key needs no restart: %v", r.f.calls)
	}
	// a folder mode change restarts (the mount changes, open sessions end)
	r.f.reset()
	g := annaSave(t).Account.Grants
	g[1].Write = true
	if err := r.apply(Request{Action: ActSave, Account: &AccountInput{Name: "anna", Active: true, Grants: g}}); err != nil {
		t.Fatal(err)
	}
	if !r.f.has("systemctl restart") {
		t.Errorf("calls: %v", r.f.calls)
	}
	// stop
	if err := r.apply(Request{Action: ActServiceOff}); err != nil || !r.f.has("systemctl disable --now") {
		t.Fatalf("stop: %v %v", err, r.f.calls)
	}
}

func TestSecondAccountReloads(t *testing.T) {
	r := newRig(t)
	if err := r.apply(annaSave(t, edRandom(t))); err != nil {
		t.Fatal(err)
	}
	if err := r.apply(Request{Action: ActServiceOn}); err != nil {
		t.Fatal(err)
	}
	r.f.reset()
	req := Request{Action: ActSave, Account: &AccountInput{Name: "ben", Create: true, Active: true, AddKeys: []string{edRandom(t)}, Grants: []Grant{{Share: "homes", Write: true, Name: "home"}}}}
	if err := r.apply(req); err != nil {
		t.Fatal(err)
	}
	// the unit gets a new mount, so the service restarts
	if !r.f.has("systemctl restart") {
		t.Errorf("calls: %v", r.f.calls)
	}
	if got := r.read("etc/ananas-sftp/sshd_config"); !strings.Contains(got, "AllowUsers anna ben") {
		t.Errorf("config: %s", got)
	}
	if !strings.Contains(r.read("etc/systemd/system/ananas-sftp.service"), "BindPaths=-/volume1/homes/ben:/srv/ananas-sftp/ben/home") {
		t.Error("own home not mounted")
	}
	// delete: key file and folders go
	if err := r.apply(Request{Action: ActDelete, Name: "ben"}); err != nil {
		t.Fatal(err)
	}
	if r.read("etc/ananas-sftp/keys/ben") != "" {
		t.Error("key file of a deleted account stays")
	}
	if _, err := os.Stat(filepath.Join(r.root, "srv/ananas-sftp/ben")); err == nil {
		t.Error("chroot of a deleted account stays")
	}
}

func TestForbiddenPaths(t *testing.T) {
	r := newRig(t)
	key := edRandom(t)
	_ = os.Symlink("../Dokumente", filepath.Join(r.root, "volume1/Fotos/zumDok"))
	_ = os.Symlink("/etc", filepath.Join(r.root, "volume1/Fotos/zumEtc"))
	_ = os.Symlink("../_vm", filepath.Join(r.root, "volume1/Scans/vm"))
	cases := map[string]struct {
		g    Grant
		want string
	}{
		"vm share":         {Grant{Share: "vm"}, "system_folder"},
		"docker share":     {Grant{Share: "dockerdata"}, "system_folder"},
		"whole volume":     {Grant{Share: "alles"}, "whole_volume"},
		"unknown share":    {Grant{Share: "nope"}, "share_unknown"},
		"per user share":   {Grant{Share: "home"}, "share_no_path"},
		"space in folder":  {Grant{Share: "Bilder"}, "path_chars"},
		"dotdot":           {Grant{Share: "Fotos", Path: "../Dokumente"}, "path_chars"},
		"absolute":         {Grant{Share: "Fotos", Path: "/etc"}, "path_invalid"},
		"hidden component": {Grant{Share: "Fotos", Path: ".snapshots"}, "path_chars"},
		"link to share":    {Grant{Share: "Fotos", Path: "zumDok"}, "link_escapes"},
		"link to etc":      {Grant{Share: "Fotos", Path: "zumEtc"}, "link_escapes"},
		"link to _vm":      {Grant{Share: "Scans", Path: "vm"}, "link_escapes"},
		"missing":          {Grant{Share: "Fotos", Path: "gibtsnicht"}, "folder_missing"},
		"bad name":         {Grant{Share: "Fotos", Name: "a/b"}, "name_invalid"},
		"backslash":        {Grant{Share: "Fotos", Path: `a\b`}, "path_invalid"},
	}
	for name, c := range cases {
		p := r.s.Plan(context.Background(), Request{Action: ActSave, Account: &AccountInput{Name: "anna", Create: true, Active: true, AddKeys: []string{key}, Grants: []Grant{c.g}}})
		if p.OK || !strings.Contains(codes(p.Blockers), c.want) {
			t.Errorf("%s: ok=%v blockers=%s want %s", name, p.OK, codes(p.Blockers), c.want)
		}
	}
	// homes: only the own one
	p := r.s.Plan(context.Background(), Request{Action: ActSave, Account: &AccountInput{Name: "anna", Create: true, Active: true, AddKeys: []string{key}, Grants: []Grant{{Share: "homes"}}}})
	if !p.OK || p.Mounts[0].Source != "/volume1/homes/anna" {
		t.Errorf("own home: %+v", p)
	}
	// a link inside homes/anna to homes/ben must not be offered
	_ = os.Symlink("../ben", filepath.Join(r.root, "volume1/homes/anna/zuBen"))
	p = r.s.Plan(context.Background(), Request{Action: ActSave, Account: &AccountInput{Name: "anna", Create: true, Active: true, AddKeys: []string{key}, Grants: []Grant{{Share: "homes", Path: "zuBen"}}}})
	if p.OK {
		t.Errorf("another user's home through a link: %+v", p)
	}
	// the home share itself replaced by a link to somebody else's home
	_ = os.RemoveAll(filepath.Join(r.root, "volume1/homes/lena"))
	_ = os.Symlink("ben", filepath.Join(r.root, "volume1/homes/lena"))
	p = r.s.Plan(context.Background(), Request{Action: ActSave, Account: &AccountInput{Name: "lena", Create: true, Active: true, AddKeys: []string{key}, Grants: []Grant{{Share: "homes"}}}})
	if p.OK {
		t.Errorf("home that is a link to another home: %+v", p)
	}
}

func TestAccountRules(t *testing.T) {
	r := newRig(t)
	key := edRandom(t)
	g := []Grant{{Share: "Fotos"}}
	plan := func(in AccountInput) Plan {
		return r.s.Plan(context.Background(), Request{Action: ActSave, Account: &in})
	}
	for name, in := range map[string]struct {
		in   AccountInput
		want string
	}{
		"bad name":        {AccountInput{Name: "Anna", Create: true, Active: true, AddKeys: []string{key}, Grants: g}, "name_invalid"},
		"short":           {AccountInput{Name: "a", Create: true, Active: true, AddKeys: []string{key}, Grants: g}, "name_invalid"},
		"traversal":       {AccountInput{Name: "../x", Create: true, Active: true, AddKeys: []string{key}, Grants: g}, "name_invalid"},
		"unknown user":    {AccountInput{Name: "zoe", Create: true, Active: true, AddKeys: []string{key}, Grants: g}, "user_unknown"},
		"system user":     {AccountInput{Name: "daemon", Create: true, Active: true, AddKeys: []string{key}, Grants: g}, "user_system"},
		"admin user":      {AccountInput{Name: "alice", Create: true, Active: true, AddKeys: []string{key}, Grants: g}, "user_privileged"},
		"no key":          {AccountInput{Name: "anna", Create: true, Active: true, Grants: g}, "no_credentials"},
		"no grants":       {AccountInput{Name: "anna", Create: true, Active: true, AddKeys: []string{key}}, "no_grants"},
		"password off":    {AccountInput{Name: "anna", Create: true, Active: true, Password: true, Grants: g}, "passwords_off"},
		"options key":     {AccountInput{Name: "anna", Create: true, Active: true, AddKeys: []string{`command="x" ` + key}, Grants: g}, "key_invalid"},
		"rsa 2048":        {AccountInput{Name: "anna", Create: true, Active: true, AddKeys: []string{rsaLine(2048)}, Grants: g}, "key_invalid"},
		"past expiry":     {AccountInput{Name: "anna", Create: true, Active: true, AddKeys: []string{key}, Grants: g, Expires: "2026-12-01"}, "expiry_past"},
		"bad expiry":      {AccountInput{Name: "anna", Create: true, Active: true, AddKeys: []string{key}, Grants: g, Expires: "morgen"}, "expiry_invalid"},
		"same name twice": {AccountInput{Name: "anna", Create: true, Active: true, AddKeys: []string{key}, Grants: []Grant{{Share: "Fotos", Path: "2024", Name: "x"}, {Share: "Fotos", Path: "privat", Name: "X"}}}, "name_twice"},
		"same folder":     {AccountInput{Name: "anna", Create: true, Active: true, AddKeys: []string{key}, Grants: []Grant{{Share: "Fotos", Name: "a"}, {Share: "Fotos", Name: "b"}}}, "folder_twice"},
		"update unknown":  {AccountInput{Name: "ben", Active: true, AddKeys: []string{key}, Grants: g}, "account_unknown"},
	} {
		p := plan(in.in)
		if p.OK || !strings.Contains(codes(p.Blockers), in.want) {
			t.Errorf("%s: ok=%v %s (want %s)", name, p.OK, codes(p.Blockers), in.want)
		}
	}
	if p := plan(AccountInput{Name: "anna", Create: true, Active: true, AddKeys: []string{rsaLine(3072)}, Grants: g, Expires: "2026-12-03"}); !p.OK {
		t.Errorf("RSA 3072 and today as last day: %s", codes(p.Blockers))
	}
	// a disabled account without key may be saved
	if p := plan(AccountInput{Name: "anna", Create: true, Active: false, Grants: g}); !p.OK {
		t.Errorf("disabled: %s", codes(p.Blockers))
	}
	// passwords on: allowed with the switch, not together with an expiry
	r.s.Passwords = true
	if p := plan(AccountInput{Name: "anna", Create: true, Active: true, Password: true, Grants: g}); !p.OK || codes(p.Warnings) != "password_on" {
		t.Errorf("password: %v %s", p.OK, codes(p.Warnings))
	}
	if p := plan(AccountInput{Name: "anna", Create: true, Active: true, Password: true, Grants: g, Expires: "2027-01-01"}); p.OK {
		t.Error("password with expiry accepted")
	}
}

func TestWarnings(t *testing.T) {
	r := newRig(t)
	r.f.probe["-w"] = "deny"
	p := r.s.Plan(context.Background(), Request{Action: ActSave, Account: &AccountInput{Name: "anna", Create: true, Active: true, AddKeys: []string{edRandom(t)},
		Grants: []Grant{{Share: "Dokumente", Write: true}, {Share: "Scans", Write: true}}}})
	if !p.OK {
		t.Fatal(codes(p.Blockers))
	}
	got := codes(p.Warnings)
	for _, w := range []string{"force_user", "share_read_only", "read_only_by_rights"} {
		if !strings.Contains(got, w) {
			t.Errorf("warning %s missing: %s", w, got)
		}
	}
	if p.Mounts[0].Access != "r" {
		t.Errorf("access %q", p.Mounts[0].Access)
	}
}

func TestSshdCheckFailureKeepsOldFiles(t *testing.T) {
	r := newRig(t)
	if err := r.apply(annaSave(t, edRandom(t))); err != nil {
		t.Fatal(err)
	}
	oldConf, oldUnit, oldKeys, oldState := r.read("etc/ananas-sftp/sshd_config"), r.read("etc/systemd/system/ananas-sftp.service"), r.read("etc/ananas-sftp/keys/anna"), r.s.readState()
	r.f.sshdFail = true
	err := r.apply(Request{Action: ActSave, Account: &AccountInput{Name: "ben", Create: true, Active: true, AddKeys: []string{edRandom(t)}, Grants: []Grant{{Share: "Scans"}}}})
	if err == nil || !strings.Contains(err.Error(), "not valid") {
		t.Fatalf("error: %v", err)
	}
	if r.read("etc/ananas-sftp/sshd_config") != oldConf || r.read("etc/systemd/system/ananas-sftp.service") != oldUnit || r.read("etc/ananas-sftp/keys/anna") != oldKeys {
		t.Error("an invalid configuration changed a file")
	}
	if r.read("etc/ananas-sftp/keys/ben") != "" {
		t.Error("key file of the failed change exists")
	}
	if _, e := os.Stat(filepath.Join(r.root, "etc/ananas-sftp/sshd_config.new")); e == nil {
		t.Error("temporary configuration stays")
	}
	if cur := r.s.readState(); cur == nil || *cur != *oldState {
		t.Error("the accounts changed")
	}
	if r.f.has("systemctl restart") || r.f.has("systemctl reload") {
		t.Errorf("the service was touched: %v", r.f.calls)
	}
}

func TestServiceFailureRollsBack(t *testing.T) {
	r := newRig(t)
	if err := r.apply(annaSave(t, edRandom(t))); err != nil {
		t.Fatal(err)
	}
	oldConf, oldUnit := r.read("etc/ananas-sftp/sshd_config"), r.read("etc/systemd/system/ananas-sftp.service")
	r.f.failStart = true
	if err := r.apply(Request{Action: ActServiceOn}); err == nil {
		t.Fatal("start failure not reported")
	}
	if r.read("etc/ananas-sftp/sshd_config") != oldConf || r.read("etc/systemd/system/ananas-sftp.service") != oldUnit {
		t.Error("files differ after rollback")
	}
	if st := r.s.loadState(); st.ServiceOn {
		t.Error("the service is marked as wanted after a failed start")
	}
	if _, ok := r.s.loadSnapshot(); ok {
		// the snapshot of the successful first change may exist; the failed one must not replace it
		if sn, _ := r.s.loadSnapshot(); !strings.Contains(sn.Title, "save SFTP account anna") && sn.Title != "" {
			t.Errorf("snapshot: %q", sn.Title)
		}
	}
}

func TestRevert(t *testing.T) {
	r := newRig(t)
	if err := r.apply(annaSave(t, edRandom(t))); err != nil {
		t.Fatal(err)
	}
	if err := r.apply(Request{Action: ActServiceOn}); err != nil {
		t.Fatal(err)
	}
	conf1, unit1 := r.read("etc/ananas-sftp/sshd_config"), r.read("etc/systemd/system/ananas-sftp.service")
	ben := Request{Action: ActSave, Account: &AccountInput{Name: "ben", Create: true, Active: true, AddKeys: []string{edRandom(t)}, Grants: []Grant{{Share: "Scans"}}}}
	if err := r.apply(ben); err != nil {
		t.Fatal(err)
	}
	if r.read("etc/ananas-sftp/sshd_config") == conf1 {
		t.Fatal("no change")
	}
	if _, _, err := r.s.PrepareRevert("something else"); model.KindOf(err) != model.KindInvalid {
		t.Errorf("wrong confirmation: %v", err)
	}
	title, run, err := r.s.PrepareRevert("save SFTP account ben")
	if err != nil || title != "save SFTP account ben" {
		t.Fatal(err)
	}
	r.f.reset()
	if err := run(context.Background(), func(string) {}); err != nil {
		t.Fatal(err)
	}
	if r.read("etc/ananas-sftp/sshd_config") != conf1 || r.read("etc/systemd/system/ananas-sftp.service") != unit1 || r.read("etc/ananas-sftp/keys/ben") != "" {
		t.Error("files not restored")
	}
	if st := r.s.loadState(); len(st.Accounts) != 1 || !st.ServiceOn {
		t.Errorf("state: %+v", st)
	}
	if !r.f.has("systemctl restart") || !r.f.has("sshd -t -f") {
		t.Errorf("calls: %v", r.f.calls)
	}
	if _, _, err := r.s.PrepareRevert("save SFTP account ben"); model.KindOf(err) != model.KindNotFound {
		t.Errorf("a second undo: %v", err)
	}
}

func TestConfirmation(t *testing.T) {
	r := newRig(t)
	req := annaSave(t, edRandom(t))
	if _, _, err := r.s.Prepare(context.Background(), req, "yes", "t"); model.KindOf(err) != model.KindInvalid {
		t.Errorf("wrong confirmation: %v", err)
	}
	if _, _, err := r.s.Prepare(context.Background(), Request{Action: ActTest, Name: "anna"}, "x", "t"); err == nil {
		t.Error("the test must not be applicable")
	}
	if p := r.s.Plan(context.Background(), Request{Action: ActServiceOn}); p.OK {
		t.Error("starting without any account")
	}
}

func TestTestPlanShowsMounts(t *testing.T) {
	r := newRig(t)
	if err := r.apply(annaSave(t, edRandom(t))); err != nil {
		t.Fatal(err)
	}
	r.f.reset()
	p := r.s.Plan(context.Background(), Request{Action: ActTest, Name: "anna"})
	if !p.OK || len(p.Mounts) != 2 || p.Mounts[0].Mode != "rw" || p.Mounts[1].Mode != "ro" || p.Mounts[0].Access != "rw" {
		t.Fatalf("test plan: %+v", p)
	}
	for _, c := range r.f.calls {
		if strings.HasPrefix(c, "sshd") || strings.HasPrefix(c, "systemctl enable") || strings.HasPrefix(c, "systemctl restart") {
			t.Errorf("the check ran %q", c)
		}
	}
	// a folder that vanished is reported, not mounted
	_ = os.RemoveAll(filepath.Join(r.root, "volume1/Dokumente"))
	p = r.s.Plan(context.Background(), Request{Action: ActTest, Name: "anna"})
	if len(p.Mounts[1].Problems) == 0 {
		t.Errorf("vanished folder: %+v", p.Mounts)
	}
}

func TestChrootTreeChecks(t *testing.T) {
	r := newRig(t)
	if err := r.apply(annaSave(t, edRandom(t))); err != nil {
		t.Fatal(err)
	}
	if got := r.s.Status(context.Background()).Findings; len(got) != 0 {
		t.Errorf("findings: %v", got)
	}
	// somebody opens the chroot for others
	if err := os.Chmod(filepath.Join(r.root, "srv/ananas-sftp/anna"), 0o777); err != nil {
		t.Fatal(err)
	}
	if got := r.s.Status(context.Background()).Findings; len(got) == 0 || got[0].Code != "tree_unsafe" {
		t.Errorf("an open chroot is not reported: %v", got)
	}
	// the next change tightens our own folders again
	if err := r.apply(Request{Action: ActSave, Account: &AccountInput{Name: "anna", Active: true, Comment: "x", Grants: annaSave(t).Account.Grants}}); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(filepath.Join(r.root, "srv/ananas-sftp/anna")); st.Mode().Perm() != 0o755 {
		t.Errorf("mode %o", st.Mode().Perm())
	}
	// a chroot that is a link is refused
	_ = os.RemoveAll(filepath.Join(r.root, "srv/ananas-sftp/anna"))
	_ = os.Symlink("/", filepath.Join(r.root, "srv/ananas-sftp/anna"))
	if err := r.apply(Request{Action: ActSave, Account: &AccountInput{Name: "anna", Active: true, Comment: "y", Grants: annaSave(t).Account.Grants}}); err == nil {
		t.Error("a chroot that is a link was accepted")
	}
}

func TestExpiryAndDisable(t *testing.T) {
	r := newRig(t)
	in := annaSave(t, edRandom(t))
	in.Account.Expires = "2026-12-03"
	if err := r.apply(in); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(r.read("etc/ananas-sftp/keys/anna"), `expiry-time="202612040000"`) {
		t.Errorf("keys: %q", r.read("etc/ananas-sftp/keys/anna"))
	}
	r.s.Now = func() time.Time { return time.Date(2026, 12, 4, 0, 0, 1, 0, time.Local) }
	if st := r.s.Status(context.Background()); st.Accounts[0].State != "expired" {
		t.Errorf("state %s", st.Accounts[0].State)
	}
	// a disabled account loses its key file and its mounts
	r.s.Now = func() time.Time { return time.Date(2026, 12, 3, 12, 0, 0, 0, time.Local) }
	if err := r.apply(Request{Action: ActSave, Account: &AccountInput{Name: "anna", Active: false, Grants: in.Account.Grants}}); err != nil {
		t.Fatal(err)
	}
	if r.read("etc/ananas-sftp/keys/anna") != "" {
		t.Error("key file of a disabled account stays")
	}
	if st := r.s.Status(context.Background()); st.Accounts[0].State != "disabled" || len(st.Accounts[0].Keys) != 1 {
		t.Errorf("%+v", st.Accounts[0])
	}
	// a locked linux account cannot log in either
	r.s.Users = func() ([]UserDef, error) {
		return []UserDef{{Name: "anna", UID: 1001, GID: 100, Locked: true}}, nil
	}
	if err := r.apply(Request{Action: ActSave, Account: &AccountInput{Name: "anna", Active: true, Grants: in.Account.Grants}}); err != nil {
		t.Fatal(err)
	}
	if st := r.s.Status(context.Background()); st.Accounts[0].State != "user_locked" {
		t.Errorf("state %s", st.Accounts[0].State)
	}
}

func TestParseLog(t *testing.T) {
	fixture := `2026-12-03T10:00:01+0100 nas sshd-session[100]: Accepted publickey for anna from 192.0.2.10 port 40000 ssh2: ED25519 SHA256:abcdef
2026-12-03T10:05:00+0100 nas sshd-session[101]: Failed password for anna from 198.51.100.7 port 41000 ssh2
2026-12-03T10:05:05+0100 nas sshd-session[102]: Failed publickey for invalid user admin from 198.51.100.8 port 42000 ssh2: ED25519 SHA256:zzz
2026-12-03T10:05:09+0100 nas sshd-session[103]: Invalid user oracle from 203.0.113.9 port 43000
2026-12-03T10:05:10+0100 nas sshd-session[104]: Invalid user x from 1.1.1.1 port 1 from 203.0.113.50 port 4444
2026-12-03T10:06:00+0100 nas sshd-session[105]: User ben from 203.0.113.12 not allowed because not listed in AllowUsers
2026-12-03T10:07:00+0100 nas sshd-session[106]: Connection closed by 203.0.113.13 port 1 [preauth]
2026-12-03T10:08:00+0100 nas sshd-session[107]: Accepted publickey for ben from 2001:db8::1 port 40001 ssh2: RSA SHA256:rrr
2026-12-03T10:09:00+0100 nas systemd[1]: Started ananas-sftp.service
not a log line
2026-12-03T10:10:00+0100 nas sshd-session[108]: Invalid user a` + "\x1b[31m" + `b from 192.0.2.99 port 5 [preauth]`
	ev := ParseLog(strings.Split(fixture, "\n"))
	type row struct{ res, acct, ip string }
	var got []row
	for _, e := range ev {
		got = append(got, row{e.Result, e.Account, e.IP})
	}
	want := []row{{"accepted", "anna", "192.0.2.10"}, {"failed", "anna", "198.51.100.7"}, {"unknown_user", "admin", "198.51.100.8"}, {"unknown_user", "oracle", "203.0.113.9"},
		{"unknown_user", "x from 1.1.1.1 port 1", "203.0.113.50"}, {"denied", "ben", "203.0.113.12"}, {"accepted", "ben", "2001:db8::1"}, {"unknown_user", "a[31mb", "192.0.2.99"}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
	if ev[0].Fingerprint != "SHA256:abcdef" || ev[0].Method != "publickey" || !strings.HasPrefix(ev[0].Time, "2026-12-03T10:00:01+01:00") {
		t.Errorf("first: %+v", ev[0])
	}
	r := newRig(t)
	r.f.journal = fixture
	log, _ := r.s.Log(context.Background())
	if len(log) != len(want) || log[0].Account != "a[31mb" {
		t.Errorf("log: %d %+v", len(log), log[0])
	}
	for i := 0; i < 150; i++ {
		fixture += "\n2026-12-03T11:00:00+0100 nas sshd-session[1]: Failed password for anna from 192.0.2.1 port 1 ssh2"
	}
	r.f.journal = fixture
	if log, _ := r.s.Log(context.Background()); len(log) != LogKept {
		t.Errorf("kept %d", len(log))
	}
}

func TestStatusShares(t *testing.T) {
	r := newRig(t)
	r.f.active = "active"
	st := r.s.Status(context.Background())
	if st.Connections != 2 || st.Service.Active != "active" {
		t.Errorf("status: %+v", st)
	}
	why := map[string]string{}
	for _, s := range st.Shares {
		why[s.Name] = s.Why
		if s.Offered && s.Why != "" {
			t.Errorf("%s: offered with reason", s.Name)
		}
	}
	for n, w := range map[string]string{"vm": "system_folder", "dockerdata": "system_folder", "alles": "whole_volume", "Bilder": "path_chars", "home": "no_folder", "Fotos": "", "homes": ""} {
		if why[n] != w {
			t.Errorf("share %s: %q want %q", n, why[n], w)
		}
	}
	for _, u := range st.Users {
		if u == "alice" || u == "daemon" {
			t.Errorf("%s offered as SFTP account", u)
		}
	}
}

func TestMountsAreCheckedAgainAtEveryStart(t *testing.T) {
	r := newRig(t)
	req := Request{Action: ActSave, Account: &AccountInput{Name: "anna", Create: true, Active: true, AddKeys: []string{edRandom(t)},
		Grants: []Grant{{Share: "Fotos", Path: "2024", Write: true}, {Share: "Dokumente"}}}}
	if err := r.apply(req); err != nil {
		t.Fatal(err)
	}
	unit := r.read("etc/systemd/system/ananas-sftp.service")
	if !strings.Contains(unit, "ExecStartPre=/usr/bin/nasportal sftp verify /etc/ananas-sftp/mounts\n") {
		t.Errorf("the unit does not check the mounts first:\n%s", unit)
	}
	list := r.read("etc/ananas-sftp/mounts")
	vol, ms, err := parseMounts(strings.NewReader(list))
	if err != nil || vol != "/volume1" || len(ms) != 2 {
		t.Fatalf("list %q: %v %v %v", list, vol, ms, err)
	}
	if bad := r.s.verifyMounts(ms, "/nonexistent"); len(bad) != 0 {
		t.Fatalf("a clean state is refused: %v", bad)
	}
	// the granted folder becomes a link to another folder of the volume: the next start refuses it
	fotos := filepath.Join(r.root, "volume1/Fotos/2024")
	if err := os.Rename(fotos, fotos+".alt"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../privat", fotos); err != nil {
		t.Fatal(err)
	}
	bad := r.s.verifyMounts(ms, "/nonexistent")
	if len(bad) != 1 || !strings.Contains(bad[0], "/volume1/Fotos/2024") || !strings.Contains(bad[0], "symbolic link") {
		t.Errorf("link swap not refused: %v", bad)
	}
	// a link further up the path is refused as well
	os.Remove(fotos)
	os.Rename(fotos+".alt", fotos)
	os.Rename(filepath.Join(r.root, "volume1/Fotos"), filepath.Join(r.root, "volume1/Fotos.alt"))
	os.Symlink("Fotos.alt", filepath.Join(r.root, "volume1/Fotos"))
	if bad := r.s.verifyMounts(ms, "/nonexistent"); len(bad) == 0 {
		t.Error("a link in the path must be refused")
	}
	// a source that is gone is not an error (the unit skips it)
	os.Remove(filepath.Join(r.root, "volume1/Fotos"))
	os.RemoveAll(filepath.Join(r.root, "volume1/Fotos.alt"))
	if bad := r.s.verifyMounts(ms[:1], "/nonexistent"); len(bad) != 0 {
		t.Errorf("missing source: %v", bad)
	}
	// the command line: the mount list written by the helper with the root of the test
	var out, errb strings.Builder
	if code := RunCLI([]string{"verify", "--mountinfo", "/nonexistent", filepath.Join(r.root, "nowhere")}, &out, &errb); code != 1 || !strings.Contains(errb.String(), "refusing to start") {
		t.Errorf("missing list: %d %q", code, errb.String())
	}
	if code := RunCLI([]string{"x"}, &out, &errb); code != 2 {
		t.Errorf("usage: %d", code)
	}
}

func TestRefusedGroupsCoverPrivilegedGroups(t *testing.T) {
	for _, g := range []string{"nasportal", "kvm", "libvirt", "libvirt-qemu", "incus", "incus-admin", "lxd", "systemd-journal", "adm", "shadow", "disk", "sudo", "wheel", "root", "docker", "administrators"} {
		if _, f := checkUser("u", map[string]UserDef{"u": {Name: "u", UID: 1005, Groups: []string{"users", g}}}); f == nil || f.Code != "user_privileged" {
			t.Errorf("a member of %s must be refused", g)
		}
	}
	for _, g := range []string{"users", "video", "audio", "plugdev"} {
		if _, f := checkUser("u", map[string]UserDef{"u": {Name: "u", UID: 1005, Groups: []string{g}}}); f != nil {
			t.Errorf("the group %s is no reason to refuse: %v", g, f)
		}
	}
}

func TestSambaAccessRulesOfTheShare(t *testing.T) {
	r := newRig(t)
	plan := func(share string, write bool) Plan {
		return r.s.Plan(context.Background(), Request{Action: ActSave, Account: &AccountInput{Name: "anna", Create: true, Active: true, AddKeys: []string{edRandom(t)},
			Grants: []Grant{{Share: share, Write: write}}}})
	}
	set := func(f func(*ShareDef)) {
		old := r.s.Shares
		r.s.Shares = func() ([]ShareDef, error) {
			l, err := old()
			for i := range l {
				if l[i].Name == "Fotos" {
					f(&l[i])
				}
			}
			return l, err
		}
	}
	set(func(d *ShareDef) { d.ValidUsers = []string{"ben"} })
	if p := plan("Fotos", false); p.OK || !strings.Contains(codes(p.Blockers), "share_valid_users") {
		t.Errorf("valid users without the account: ok=%v %s", p.OK, codes(p.Blockers))
	}
	r = newRig(t)
	set(func(d *ShareDef) { d.ValidUsers = []string{"@family"} })
	if p := plan("Fotos", false); !p.OK || !strings.Contains(codes(p.Warnings), "share_valid_users_group") {
		t.Errorf("a group rule is a warning: ok=%v %s %s", p.OK, codes(p.Blockers), codes(p.Warnings))
	}
	r = newRig(t)
	set(func(d *ShareDef) { d.ValidUsers = []string{"@users"} })
	if p := plan("Fotos", false); !p.OK || strings.Contains(codes(p.Warnings), "share_valid_users") {
		t.Errorf("a group the account is in: ok=%v %s", p.OK, codes(p.Warnings))
	}
	r = newRig(t)
	set(func(d *ShareDef) { d.InvalidUsers = []string{"root", "@users"} })
	if p := plan("Fotos", false); p.OK || !strings.Contains(codes(p.Blockers), "share_invalid_user") {
		t.Errorf("invalid users: ok=%v %s", p.OK, codes(p.Blockers))
	}
	r = newRig(t)
	set(func(d *ShareDef) {
		d.ReadList = []string{"anna"}
		d.Veto = []string{"Fotos*"}
		d.HostsAllow = []string{"192.168.1."}
	})
	p := plan("Fotos", true)
	if !p.OK || !strings.Contains(codes(p.Warnings), "share_read_list") || !strings.Contains(codes(p.Warnings), "share_hosts") {
		t.Errorf("read list and hosts: ok=%v %s", p.OK, codes(p.Warnings))
	}
}
