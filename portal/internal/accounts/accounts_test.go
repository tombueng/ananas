package accounts

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nasportal/internal/fsx"
	"nasportal/internal/model"
)

type fakeFiles map[string]string

func (f fakeFiles) ReadFile(name string) ([]byte, error) {
	if v, ok := f[name]; ok {
		return []byte(v), nil
	}
	return nil, os.ErrNotExist
}

type call struct {
	stdin string
	argv  string
}

type fake struct {
	files fakeFiles
	calls []call
	fail  map[string]error // program -> error
}

func (f *fake) run(_ context.Context, stdin string, name string, args ...string) (string, error) {
	f.calls = append(f.calls, call{stdin, name + " " + strings.Join(args, " ")})
	if err := f.fail[name]; err != nil {
		return "", err
	}
	switch name {
	case "useradd":
		user := args[len(args)-1]
		uid := args[1]
		f.files["passwd"] += fmt.Sprintf("%s:x:%s:100::/x:/usr/sbin/nologin\n", user, uid)
	case "userdel":
		user := args[len(args)-1]
		var keep []string
		for _, l := range strings.Split(f.files["passwd"], "\n") {
			if !strings.HasPrefix(l, user+":") {
				keep = append(keep, l)
			}
		}
		f.files["passwd"] = strings.Join(keep, "\n")
	case "pdbedit":
		return "alice:1026:X:Y:[U          ]:LCT-1:\nsvetlana:1027:X:Y:[DU         ]:LCT-1:\n", nil
	}
	return "", nil
}

func (f *fake) argvs() []string {
	var out []string
	for _, c := range f.calls {
		if !strings.HasPrefix(c.argv, "pdbedit") {
			out = append(out, c.argv)
		}
	}
	return out
}

func setup(t *testing.T) (*Manager, *fake) {
	t.Helper()
	f := &fake{fail: map[string]error{}, files: fakeFiles{
		"passwd": "root:x:0:0:root:/root:/bin/bash\n" +
			"alice:x:1026:100:Alice:/home/alice:/bin/bash\n" +
			"svetlana:x:1027:100::/home/svetlana:/usr/sbin/nologin\n" +
			"a300:x:1028:100::/home/a300:/usr/sbin/nologin\n" +
			"nas2-backup:x:1030:100::/home/ib:/usr/sbin/nologin\n" +
			"homeassistant:x:1031:100::/home/ha:/usr/sbin/nologin\n" +
			"carol:x:1032:100::/home/carol:/bin/bash\n" +
			"nobody:x:65534:65534::/nonexistent:/usr/sbin/nologin\n",
		"group": "root:x:0:\nsudo:x:27:alice\nusers:x:100:\ndocker:x:990:\nlibvirt:x:991:\naudio:x:29:\n" +
			"administrators:x:101:alice,carol\nfamilie:x:1100:svetlana,alice\n",
		"shadow": "alice:$y$abc:20000:0:99999:7:::\nsvetlana:$y$abc:20000:0:99999:7:::\na300:!$y$abc:20000::::::\n" +
			"nas2-backup:$y$abc:20000:0:99999:7::1:\nhomeassistant:*:20000::::::\ncarol:$y$abc:20000::::::\n",
	}}
	dir := t.TempDir()
	cfg := DefaultConfig()
	cfg.HomeBase = filepath.Join(dir, "volume1", "homes")
	cfg.SambaHome = filepath.Join(dir, "srv", "samba-home")
	m := &Manager{Cfg: cfg, Files: f.files, Run: f.run, Now: func() time.Time { return time.Unix(1795824000, 0) },
		ChownDir: func(*fsx.Dir, int, int) error { return nil }}
	return m, f
}

func TestValidName(t *testing.T) {
	for _, ok := range []string{"anna", "nas2-backup", "a300", "_svc"} {
		if ValidName(ok) != nil {
			t.Errorf("%q rejected", ok)
		}
	}
	for _, bad := range []string{"", "Anna", "1abc", "root", "nobody", "systemd-foo", "a b", "a:b", "-x", "x/../y",
		strings.Repeat("a", 33), "nasportal", "admin"} {
		if ValidName(bad) == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestList(t *testing.T) {
	m, _ := setup(t)
	a := m.List(context.Background())
	if !a.Available || len(a.Users) != 6 {
		t.Fatalf("%+v", a)
	}
	by := map[string]model.User{}
	for _, u := range a.Users {
		by[u.Name] = u
	}
	if !by["alice"].Admin || !by["alice"].SSH || !by["alice"].Samba || by["alice"].Locked {
		t.Errorf("alice: %+v", by["alice"])
	}
	if !by["svetlana"].SambaOff || by["svetlana"].Admin || strings.Join(by["svetlana"].Groups, ",") != "users,familie" {
		t.Errorf("svetlana: %+v", by["svetlana"])
	}
	if !by["a300"].Locked || !by["nas2-backup"].Locked || !by["homeassistant"].NoPass {
		t.Errorf("lock detection: %+v %+v %+v", by["a300"], by["nas2-backup"], by["homeassistant"])
	}
	if a.NextUID != 1033 {
		t.Errorf("next uid %d", a.NextUID)
	}
	if strings.Join(a.Assignable, ",") != "administrators,docker,familie,libvirt,sudo,users" {
		t.Errorf("assignable %v", a.Assignable)
	}
	for _, g := range a.Groups {
		if g.Name == "audio" {
			t.Error("system group audio must not be listed")
		}
		if g.Name == "familie" && g.Protected {
			t.Error("familie is not protected")
		}
	}
}

func TestCreate(t *testing.T) {
	m, f := setup(t)
	actor := model.Actor{User: "alice"}
	err := m.Create(context.Background(), actor, model.NewUser{Name: "anna", FullName: "Anna B", Password: "lang-genug-123",
		Groups: []string{"familie", "docker"}, SSH: false})
	if err != nil {
		t.Fatal(err)
	}
	av := f.argvs()
	home := filepath.Join(m.Cfg.HomeBase, "anna")
	if av[0] != "useradd -u 1033 -g users -N -M -d "+home+" -s /usr/sbin/nologin -c Anna B -G docker,familie -- anna" {
		t.Errorf("useradd: %s", av[0])
	}
	if f.calls[0].stdin != "" || !strings.HasPrefix(av[1], "chpasswd") {
		t.Errorf("chpasswd: %v", av)
	}
	for _, c := range f.calls {
		if strings.HasPrefix(c.argv, "chpasswd") && c.stdin != "anna:lang-genug-123\n" {
			t.Errorf("chpasswd stdin %q", c.stdin)
		}
		if strings.HasPrefix(c.argv, "smbpasswd -s -a anna") && c.stdin != "lang-genug-123\nlang-genug-123\n" {
			t.Errorf("smbpasswd stdin %q", c.stdin)
		}
	}
	joined := strings.Join(av, "\n")
	for _, want := range []string{"chown anna:users " + home, "chmod 0700 " + home,
		"setfacl -P -m u:anna:rwX,g:administrators:rwX,m::rwx -- " + home,
		"setfacl -P -d -m u::rwx,u:anna:rwX,g::---,g:administrators:rwX,m::rwx,o::--- -- " + home} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in\n%s", want, joined)
		}
	}
	if fi, err := os.Stat(home); err != nil || !fi.IsDir() {
		t.Fatal("home not created")
	}
	if l, _ := os.Readlink(filepath.Join(m.Cfg.SambaHome, "anna")); l != home {
		t.Errorf("samba home link %q", l)
	}
	// duplicates and weak passwords
	if err := m.Create(context.Background(), actor, model.NewUser{Name: "anna", Password: "lang-genug-123"}); model.KindOf(err) != model.KindInvalid {
		t.Errorf("duplicate: %v", err)
	}
	if err := m.Create(context.Background(), actor, model.NewUser{Name: "bert", Password: "kurz"}); model.KindOf(err) != model.KindInvalid {
		t.Errorf("short password: %v", err)
	}
	if err := m.Create(context.Background(), actor, model.NewUser{Name: "bert", Password: "lang-genug-123", Groups: []string{"audio"}}); model.KindOf(err) != model.KindInvalid {
		t.Errorf("system group: %v", err)
	}
	if err := m.Create(context.Background(), actor, model.NewUser{Name: "bert", Password: "zeile\nzwei-12345"}); model.KindOf(err) != model.KindInvalid {
		t.Errorf("newline in password: %v", err)
	}
}

func TestCreateRollsBack(t *testing.T) {
	m, f := setup(t)
	f.fail["smbpasswd"] = errors.New("smbpasswd: boom")
	err := m.Create(context.Background(), model.Actor{User: "alice"}, model.NewUser{Name: "carl", Password: "lang-genug-123"})
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(strings.Join(f.argvs(), "\n"), "userdel -- carl") || strings.Contains(f.files["passwd"], "carl:") {
		t.Fatalf("no rollback: %v", f.argvs())
	}
}

func TestGuards(t *testing.T) {
	m, f := setup(t)
	ctx := context.Background()
	if err := m.SetLocked(ctx, model.Actor{User: "alice"}, "alice", true); model.KindOf(err) != model.KindDenied {
		t.Errorf("lock self: %v", err)
	}
	if _, err := m.Delete(ctx, model.Actor{User: "alice"}, "alice"); model.KindOf(err) != model.KindDenied {
		t.Errorf("delete self: %v", err)
	}
	if err := m.SetLocked(ctx, model.Actor{User: "alice"}, "root", true); model.KindOf(err) != model.KindNotFound && model.KindOf(err) != model.KindDenied {
		t.Errorf("root: %v", err)
	}
	// carol may be locked by alice (alice stays admin)
	if err := m.SetLocked(ctx, model.Actor{User: "alice"}, "carol", true); err != nil {
		t.Errorf("lock carol: %v", err)
	}
	if !strings.Contains(strings.Join(f.argvs(), "\n"), "usermod -L -e 1 -- carol") {
		t.Errorf("lock argv: %v", f.argvs())
	}
	// once carol is locked, alice is the last admin: svetlana cannot lock or demote him
	f.files["shadow"] = strings.Replace(f.files["shadow"], "carol:$y$", "carol:!$y$", 1)
	if err := m.SetLocked(ctx, model.Actor{User: "svetlana"}, "alice", true); model.KindOf(err) != model.KindDenied {
		t.Errorf("last admin lock: %v", err)
	}
	if err := m.SetGroups(ctx, model.Actor{User: "svetlana"}, "alice", []string{"familie"}); model.KindOf(err) != model.KindDenied {
		t.Errorf("last admin demote: %v", err)
	}
	if err := m.SetGroups(ctx, model.Actor{User: "alice"}, "svetlana", []string{"docker"}); err != nil {
		t.Errorf("set groups: %v", err)
	}
	if last := f.argvs()[len(f.argvs())-1]; last != "usermod -G docker -- svetlana" {
		t.Errorf("usermod -G: %s", last)
	}
	if err := m.DeleteGroup(ctx, "administrators"); model.KindOf(err) != model.KindDenied {
		t.Errorf("delete administrators: %v", err)
	}
	if err := m.DeleteGroup(ctx, "users"); model.KindOf(err) != model.KindDenied {
		t.Errorf("delete users: %v", err)
	}
	if err := m.DeleteGroup(ctx, "familie"); err != nil {
		t.Errorf("delete familie: %v", err)
	}
	if err := m.CreateGroup(ctx, "audio"); model.KindOf(err) != model.KindInvalid {
		t.Errorf("existing group: %v", err)
	}
}

func TestSetPasswordKeepsLock(t *testing.T) {
	m, f := setup(t)
	if err := m.SetPassword(context.Background(), model.Actor{User: "alice"}, "a300", "neues-passwort-1"); err != nil {
		t.Fatal(err)
	}
	j := strings.Join(f.argvs(), "\n")
	if !strings.Contains(j, "chpasswd") || !strings.Contains(j, "smbpasswd -s -a a300") || !strings.Contains(j, "usermod -L -- a300") {
		t.Fatalf("calls: %s", j)
	}
}
