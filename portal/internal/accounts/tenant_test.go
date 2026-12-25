package accounts

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"nasportal/internal/model"
)

// tenantSetup is the usual fake system plus two tenant groups; useradd records
// the primary group it was given.
func tenantSetup(t *testing.T) (*Manager, *fake, string) {
	m, f := setup(t)
	f.files["group"] += "t-meier:x:2001:\nt-huber:x:2002:\n"
	inner := m.Run
	m.Run = func(ctx context.Context, stdin, name string, args ...string) (string, error) {
		out, err := inner(ctx, stdin, name, args...)
		if name == "useradd" && err == nil {
			user := args[len(args)-1]
			gid := "100"
			for i, a := range args {
				if a == "-g" {
					switch args[i+1] {
					case "t-meier":
						gid = "2001"
					case "t-huber":
						gid = "2002"
					}
				}
			}
			f.files["passwd"] = strings.Replace(f.files["passwd"], user+":x:"+args[1]+":100:", user+":x:"+args[1]+":"+gid+":", 1)
		}
		return out, err
	}
	base := filepath.Join(t.TempDir(), "tenants")
	return m, f, base
}

func TestCreateTenantUser(t *testing.T) {
	m, f, base := tenantSetup(t)
	ctx := context.Background()
	home := filepath.Join(base, "meier", "home", "anna")
	if err := m.CreateTenantUser(ctx, "meier.anna", "Anna M", "lang-genug-123", "t-meier", home, base); err != nil {
		t.Fatal(err)
	}
	av := strings.Join(f.argvs(), "\n")
	if !strings.Contains(av, "useradd -u 1033 -g t-meier -N -M -d "+home+" -s /usr/sbin/nologin -c Anna M -- meier.anna") {
		t.Errorf("useradd:\n%s", av)
	}
	for _, bad := range []string{"smbpasswd", "setfacl", " -G ", "sudo", "usermod"} {
		if strings.Contains(av, bad) {
			t.Errorf("unexpected %q in\n%s", bad, av)
		}
	}
	for _, c := range f.calls {
		if strings.HasPrefix(c.argv, "chpasswd") && c.stdin != "meier.anna:lang-genug-123\n" {
			t.Errorf("chpasswd stdin %q", c.stdin)
		}
	}
	if pg, admin, ok := m.Lookup("meier.anna"); !ok || pg != "t-meier" || admin {
		t.Errorf("lookup: %q %v %v", pg, admin, ok)
	}
	if pg, admin, ok := m.Lookup("alice"); !ok || pg != "users" || !admin {
		t.Errorf("lookup alice: %q %v %v", pg, admin, ok)
	}
	// refused: wrong shape, group not matching the name, home outside the base, weak password, duplicates
	for _, c := range []struct{ name, group, home, pw string }{
		{"anna", "t-meier", home, "lang-genug-123"},
		{"meier.anna", "t-meier", home, "lang-genug-123"},
		{"huber.x1", "t-meier", filepath.Join(base, "meier", "home", "x1"), "lang-genug-123"},
		{"meier.x1", "sudo", filepath.Join(base, "meier", "home", "x1"), "lang-genug-123"},
		{"meier.x1", "administrators", filepath.Join(base, "meier", "home", "x1"), "lang-genug-123"},
		{"meier.x1", "t-meier", "/etc", "lang-genug-123"},
		{"meier.x1", "t-meier", base, "lang-genug-123"},
		{"meier.x1", "t-meier", base + "/../etc/x", "lang-genug-123"},
		{"meier.x1", "t-meier", filepath.Join(base, "meier", "home", "x1"), "kurz"},
		{"meier.x1", "t-gibtsnicht", filepath.Join(base, "meier", "home", "x1"), "lang-genug-123"},
		{"meier.root", "t-meier", filepath.Join(base, "meier", "home", "root"), "lang-genug-123"},
	} {
		err := m.CreateTenantUser(ctx, c.name, "", c.pw, c.group, c.home, base)
		if c.name == "meier.root" {
			if err != nil { // an in-tenant name "meier.root" is a normal tenant account
				t.Errorf("meier.root: %v", err)
			}
			continue
		}
		if err == nil {
			t.Errorf("accepted %+v", c)
		}
	}
	// no useradd call for any of the refused ones (besides anna and meier.root)
	n := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c.argv, "useradd") {
			n++
		}
	}
	if n != 2 {
		t.Errorf("%d useradd calls", n)
	}
}

func TestTenantFunctionsRefuseForeignAccounts(t *testing.T) {
	m, f, base := tenantSetup(t)
	ctx := context.Background()
	mk := func(name, group, local string) {
		t.Helper()
		if err := m.CreateTenantUser(ctx, name, "", "lang-genug-123", group, filepath.Join(base, strings.TrimPrefix(group, "t-"), "home", local), base); err != nil {
			t.Fatal(err)
		}
	}
	mk("meier.anna", "t-meier", "anna")
	mk("huber.hans", "t-huber", "hans")
	before := len(f.calls)
	for _, c := range []struct{ name, group string }{
		{"alice", "t-meier"},        // system administrator
		{"svetlana", "t-meier"},     // normal system account
		{"root", "t-meier"},         // root
		{"huber.hans", "t-meier"},   // another tenant
		{"meier.anna", "t-huber"},   // wrong group for the name
		{"meier.anna", "users"},     // not a tenant group
		{"meier.anna", "sudo"},      // admin group
		{"meier..anna", "t-meier"},  // malformed
		{"meier.anna/x", "t-meier"}, // malformed
		{"../meier.anna", "t-meier"},
		{"-meier.anna", "t-meier"},
		{"", "t-meier"},
	} {
		if err := m.SetTenantPassword(ctx, c.name, c.group, "neues-passwort-1"); err == nil {
			t.Errorf("SetTenantPassword(%q,%q) accepted", c.name, c.group)
		}
		if err := m.SetTenantLocked(ctx, c.name, c.group, true); err == nil {
			t.Errorf("SetTenantLocked(%q,%q) accepted", c.name, c.group)
		}
		if _, err := m.DeleteTenantUser(ctx, c.name, c.group); err == nil {
			t.Errorf("DeleteTenantUser(%q,%q) accepted", c.name, c.group)
		}
	}
	if len(f.calls) != before {
		t.Fatalf("a command ran for a refused request: %v", f.calls[before:])
	}
	// the legitimate calls work
	if err := m.SetTenantPassword(ctx, "meier.anna", "t-meier", "neues-passwort-1"); err != nil {
		t.Fatal(err)
	}
	if err := m.SetTenantLocked(ctx, "meier.anna", "t-meier", true); err != nil {
		t.Fatal(err)
	}
	if _, err := m.DeleteTenantUser(ctx, "meier.anna", "t-meier"); err != nil {
		t.Fatal(err)
	}
	// an account that got an admin group behind our back is not touched by tenant functions either
	f.files["group"] = strings.Replace(f.files["group"], "administrators:x:101:alice,carol", "administrators:x:101:alice,carol,huber.hans", 1)
	if err := m.SetTenantPassword(ctx, "huber.hans", "t-huber", "neues-passwort-1"); model.KindOf(err) != model.KindDenied {
		t.Errorf("admin member: %v", err)
	}
}

func TestTenantGroups(t *testing.T) {
	m, f, _ := tenantSetup(t)
	ctx := context.Background()
	for _, g := range []string{"sudo", "users", "administrators", "docker", "t-", "t-A", "t-../x", "x-meier", "t-meier"} {
		if err := m.CreateTenantGroup(ctx, g); err == nil {
			t.Errorf("CreateTenantGroup(%q) accepted", g)
		}
	}
	if err := m.CreateTenantGroup(ctx, "t-neu"); err != nil {
		t.Fatal(err)
	}
	for _, g := range []string{"sudo", "users", "administrators", "docker", "familie", "t-"} {
		if err := m.DeleteTenantGroup(ctx, g); err == nil {
			t.Errorf("DeleteTenantGroup(%q) accepted", g)
		}
	}
	for _, c := range f.calls {
		if strings.HasPrefix(c.argv, "groupdel") {
			t.Errorf("groupdel ran: %v", c.argv)
		}
	}
	if !m.GroupExists("t-meier") || m.GroupExists("t-gibtsnicht") {
		t.Error("GroupExists")
	}
}

// A member can replace "home" (or the home folder) of the tenant folder by a link; the
// helper runs as root and must neither follow it nor change what it points to.
func TestCreateTenantUserFollowsNoLinks(t *testing.T) {
	m, f, base := tenantSetup(t)
	ctx := context.Background()
	outside := filepath.Join(t.TempDir(), "victim")
	if err := os.Mkdir(outside, 0o777); err != nil {
		t.Fatal(err)
	}
	os.Chmod(outside, 0o777)
	mode := func() os.FileMode { fi, _ := os.Stat(outside); return fi.Mode().Perm() }
	home := filepath.Join(base, "meier", "home", "anna")

	// 1. "home" is a link
	os.MkdirAll(filepath.Join(base, "meier"), 0o770)
	if err := os.Symlink(outside, filepath.Join(base, "meier", "home")); err != nil {
		t.Fatal(err)
	}
	if err := m.CreateTenantUser(ctx, "meier.anna", "", "lang-genug-123", "t-meier", home, base); err == nil {
		t.Fatal("a link as home level was followed")
	}
	if ents, _ := os.ReadDir(outside); len(ents) != 0 || mode() != 0o777 {
		t.Errorf("the target of the link was changed: %v %v", ents, mode())
	}
	// the account was rolled back
	if _, _, ok := m.Lookup("meier.anna"); ok {
		t.Error("account stays after a failed home")
	}
	_ = f

	// 2. the home folder itself is a link
	os.Remove(filepath.Join(base, "meier", "home"))
	os.Mkdir(filepath.Join(base, "meier", "home"), 0o750)
	if err := os.Symlink(outside, home); err != nil {
		t.Fatal(err)
	}
	if err := m.CreateTenantUser(ctx, "meier.anna", "", "lang-genug-123", "t-meier", home, base); err == nil {
		t.Fatal("a link as home folder was followed")
	}
	if mode() != 0o777 {
		t.Errorf("the target of the link was chmod-ed: %v", mode())
	}

	// 3. the normal case still works
	os.Remove(home)
	if err := m.CreateTenantUser(ctx, "meier.anna", "", "lang-genug-123", "t-meier", home, base); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(home); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("home: %v %v", fi, err)
	}
	if fi, _ := os.Stat(filepath.Dir(home)); fi.Mode().Perm() != 0o750 {
		t.Errorf("home level: %v", fi.Mode())
	}
	// a shape that is not <tenant>/home/<name> is refused
	if err := m.CreateTenantUser(ctx, "meier.bob", "", "lang-genug-123", "t-meier", filepath.Join(base, "meier", "x", "bob"), base); err == nil {
		t.Error("odd home shape accepted")
	}
}
