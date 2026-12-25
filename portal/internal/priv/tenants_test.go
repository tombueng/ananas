package priv

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"nasportal/internal/audit"
	"nasportal/internal/auth"
	"nasportal/internal/config"
	"nasportal/internal/files"
	"nasportal/internal/fsx"
	"nasportal/internal/model"
	"nasportal/internal/tenant"
)

// tenantDirect is a Direct with fake passwd/group files and a recording command runner.
func tenantDirect(t *testing.T) (*Direct, *audit.Log, *[]string) {
	cfg := config.Defaults()
	dir := t.TempDir()
	cfg.Tenants.Enabled = true
	cfg.Tenants.Base = filepath.Join(dir, "tenants")
	cfg.Helper.StateDir = filepath.Join(dir, "state")
	cfg.Admin.JobsDir = filepath.Join(dir, "jobs")
	cfg.Networks.LoginOriginFile = filepath.Join(dir, "origin.json")
	d := NewDirect(cfg)
	files := auth.MapFiles{
		"passwd": []byte("root:x:0:0::/root:/bin/bash\nalice:x:1026:100::/home/alice:/bin/bash\n"),
		"group":  []byte("root:x:0:\nsudo:x:27:alice\nusers:x:100:\nadministrators:x:101:alice\n"),
		"shadow": []byte("alice:$y$abc:20000:0:99999:7:::\n"),
	}
	d.files = files
	d.chownDir = func(*fsx.Dir, int, int) error { return nil } // not running as root
	var mu sync.Mutex
	var calls []string
	d.run = func(_ context.Context, stdin, name string, args ...string) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, name+" "+strings.Join(args, " "))
		switch name {
		case "groupadd":
			files["group"] = append(files["group"], []byte(fmt.Sprintf("%s:x:%d:\n", args[len(args)-1], 2000+len(calls)))...)
		case "useradd":
			g := ""
			for i, a := range args {
				if a == "-g" {
					g = args[i+1]
				}
			}
			gid := "100"
			for _, l := range strings.Split(string(files["group"]), "\n") {
				if p := strings.Split(l, ":"); p[0] == g && len(p) > 2 {
					gid = p[2]
				}
			}
			files["passwd"] = append(files["passwd"], []byte(fmt.Sprintf("%s:x:%s:%s::/x:/usr/sbin/nologin\n", args[len(args)-1], args[1], gid))...)
		}
		return "", nil
	}
	return d, &audit.Log{}, &calls
}

func TestTenantOpsThroughHelper(t *testing.T) {
	d, log, calls := tenantDirect(t)
	c := NewLocal(d, log)
	sys := WithActor(context.Background(), model.Actor{User: "alice", IP: "10.0.0.1"})
	if _, err := c.TenantApply(sys, tenant.Request{Action: tenant.ActTenantCreate, Tenant: "meier", Name: "Meier"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.TenantApply(sys, tenant.Request{Action: tenant.ActUserCreate, Tenant: "meier", Name: "anna", Password: "lang-genug-123", Role: tenant.RoleAdmin}); err != nil {
		t.Fatal(err)
	}
	st, err := c.TenantState(sys)
	if err != nil || len(st.Tenants) != 1 || len(st.Members) != 1 {
		t.Fatalf("%+v %v", st, err)
	}
	fi, err := os.Stat(filepath.Join(d.cfg.Helper.StateDir, "tenants.json"))
	if err != nil || fi.Mode().Perm() != 0o640 {
		t.Fatalf("state file: %v %v", fi, err)
	}
	joined := strings.Join(*calls, "\n")
	for _, want := range []string{"groupadd -- t-meier",
		"useradd", "-g t-meier -N -M -d " + filepath.Join(d.cfg.Tenants.Base, "meier", "home", "anna") + " -s /usr/sbin/nologin"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "smbpasswd") || strings.Contains(joined, "sudo") {
		t.Errorf("unexpected command:\n%s", joined)
	}
	// the tenant admin acts in the tenant, but not outside, and not as a sysadmin
	anna := WithActor(context.Background(), model.Actor{User: "meier.anna"})
	if _, err := c.TenantApply(anna, tenant.Request{Action: tenant.ActUserCreate, Tenant: "meier", Name: "ben", Password: "lang-genug-123"}); err != nil {
		t.Fatal(err)
	}
	for _, r := range []tenant.Request{
		{Action: tenant.ActTenantCreate, Tenant: "evil", Name: "x"},
		{Action: tenant.ActTenantEnter, Tenant: "meier"},
		{Action: tenant.ActUserPassword, Tenant: "meier", Name: "alice", Password: "lang-genug-123"},
		{Action: tenant.ActUserDelete, Tenant: "meier", Name: "alice", Confirm: "alice"},
	} {
		if _, err := c.TenantApply(anna, r); err == nil {
			t.Errorf("tenant admin could run %+v", r)
		}
	}
	// the operation name decides: tenant.apply cannot be used to enter
	if _, err := c.call2(sys, "tenant.apply", tenant.Request{Action: tenant.ActTenantEnter, Tenant: "meier"}); err == nil {
		t.Error("enter through tenant.apply")
	}
	if _, err := c.TenantApply(WithActor(context.Background(), model.Actor{User: "alice", Tenant: "meier", ActingAs: "admin"}),
		tenant.Request{Action: tenant.ActTenantEnter, Tenant: "meier"}); err != nil {
		t.Fatal(err)
	}
	ents, _ := log.Tail(50)
	var enter, create bool
	for _, e := range ents {
		raw := fmt.Sprint(e.Params)
		if strings.Contains(raw, "lang-genug-123") {
			t.Errorf("password in audit: %v", e)
		}
		if e.Action == "tenant.enter" && e.Tenant == "meier" && e.ActingAs == "admin" && e.User == "alice" {
			enter = true
		}
		if e.Action == "tenant.apply" && e.User == "meier.anna" && e.Result == "ok" {
			create = true
		}
	}
	if !enter || !create {
		t.Errorf("audit: enter=%v create=%v %+v", enter, create, ents)
	}
}

// call2 runs an operation by name (helper for the test above).
func (c Client) call2(ctx context.Context, op string, r tenant.Request) (tenant.Result, error) {
	return callT[tenant.Result](c, ctx, op, Args{Tenant: &r})
}

func TestTenantsOffInHelper(t *testing.T) {
	cfg := config.Defaults()
	d := NewDirect(cfg)
	c := NewLocal(d, &audit.Log{})
	if _, err := c.TenantState(context.Background()); model.KindOf(err) != model.KindUnavailable {
		t.Fatalf("state: %v", err)
	}
	if _, err := c.TenantApply(WithActor(context.Background(), model.Actor{User: "alice"}), tenant.Request{Action: tenant.ActTenantCreate, Tenant: "x1", Name: "x"}); model.KindOf(err) != model.KindUnavailable {
		t.Fatalf("apply: %v", err)
	}
}

// The file explorer roots of a tenant account: exactly its own folder, nothing else.
func TestTenantFileRoots(t *testing.T) {
	d, log, _ := tenantDirect(t)
	c := NewLocal(d, log)
	sys := WithActor(context.Background(), model.Actor{User: "alice", IP: "10.0.0.1"})
	must := func(r tenant.Request) {
		t.Helper()
		if _, err := c.TenantApply(sys, r); err != nil {
			t.Fatal(err)
		}
	}
	must(tenant.Request{Action: tenant.ActTenantCreate, Tenant: "meier", Name: "Meier"})
	must(tenant.Request{Action: tenant.ActUserCreate, Tenant: "meier", Name: "anna", Password: "lang-genug-123", Role: tenant.RoleAdmin})
	must(tenant.Request{Action: tenant.ActUserCreate, Tenant: "meier", Name: "ben", Password: "lang-genug-123", Role: tenant.RoleUser})
	must(tenant.Request{Action: tenant.ActUserCreate, Tenant: "meier", Name: "cara", Password: "lang-genug-123", Role: tenant.RoleUser,
		Permissions: []tenant.Permission{tenant.PermFiles}})
	dir := filepath.Join(d.cfg.Tenants.Base, "meier")
	if err := os.MkdirAll(dir, 0o770); err != nil {
		t.Fatal(err)
	}
	passwd, _ := d.files.ReadFile("passwd")
	group, _ := d.files.ReadFile("group")
	roots := func(user string, admin bool) (map[string]files.RootInfo, bool, error) {
		k, err := files.AccountOff(passwd, group, user)
		if err != nil {
			t.Fatal(err)
		}
		return d.tenantFileRoots(user, k, group, admin)
	}
	for _, u := range []string{"meier.anna", "meier.cara"} {
		r, handled, err := roots(u, false)
		if err != nil || !handled || len(r) != 1 || r[tenant.FileShare].Path != dir {
			t.Errorf("%s: %v %v %v", u, r, handled, err)
		}
	}
	// no permission "files"
	if _, handled, err := roots("meier.ben", false); !handled || model.KindOf(err) != model.KindDenied {
		t.Errorf("ben: %v %v", handled, err)
	}
	// accounts outside of every tenant, and administrators, are not handled here
	if _, handled, err := roots("alice", false); handled || err != nil {
		t.Errorf("alice: %v %v", handled, err)
	}
	if _, handled, _ := roots("meier.anna", true); handled {
		t.Error("an administrator account must keep the device explorer")
	}
	// the primary group must be the tenant group
	k, _ := files.AccountOff(passwd, group, "meier.cara")
	k.GID = 100
	if _, handled, err := d.tenantFileRoots("meier.cara", k, group, false); !handled || model.KindOf(err) != model.KindDenied {
		t.Errorf("wrong primary group: %v %v", handled, err)
	}
	// the folder must be a real directory: a symbolic link is refused
	os.RemoveAll(dir)
	os.Symlink(t.TempDir(), dir)
	if _, handled, err := roots("meier.anna", false); !handled || err == nil {
		t.Errorf("symbolic link as tenant folder: %v %v", handled, err)
	}
	// a disabled tenant has no files
	os.Remove(dir)
	os.MkdirAll(dir, 0o770)
	off := true
	must(tenant.Request{Action: tenant.ActTenantUpdate, Tenant: "meier", Name: "Meier", Disabled: &off})
	if _, handled, err := roots("meier.anna", false); !handled || model.KindOf(err) != model.KindDenied {
		t.Errorf("disabled tenant: %v %v", handled, err)
	}
	// tenants switched off: nothing is handled
	d.cfg.Tenants.Enabled = false
	if _, handled, err := roots("meier.anna", false); handled || err != nil {
		t.Errorf("tenants off: %v %v", handled, err)
	}
}

// T-1/T-3: the tenant folder is 1770, an existing folder is not taken over, and existing
// folders get the sticky bit afterwards.
func TestTenantFolderStickyAndNoTakeover(t *testing.T) {
	d, log, calls := tenantDirect(t)
	c := NewLocal(d, log)
	sys := WithActor(context.Background(), model.Actor{User: "alice", IP: "10.0.0.1"})
	if _, err := c.TenantApply(sys, tenant.Request{Action: tenant.ActTenantCreate, Tenant: "meier", Name: "Meier"}); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(d.cfg.Tenants.Base, "meier")
	if fi, err := os.Stat(dir); err != nil || fi.Mode()&os.ModeSticky == 0 || fi.Mode().Perm() != 0o770 {
		t.Fatalf("tenant folder: %v %v", fi, err)
	}
	// a folder of a deleted tenant is not taken over by a new one with the same ID
	os.MkdirAll(filepath.Join(d.cfg.Tenants.Base, "alt", "daten"), 0o770)
	_, err := c.TenantApply(sys, tenant.Request{Action: tenant.ActTenantCreate, Tenant: "alt", Name: "Alt"})
	if err == nil || !strings.Contains(err.Error(), "folder exists") {
		t.Fatalf("existing folder accepted: %v", err)
	}
	if _, serr := c.TenantState(sys); serr != nil {
		t.Fatal(serr)
	}
	st, _ := c.TenantState(sys)
	for _, tt := range st.Tenants {
		if tt.ID == "alt" {
			t.Error("tenant registered although its folder was refused")
		}
	}
	if !strings.Contains(strings.Join(*calls, "\n"), "groupdel -- t-alt") {
		t.Error("group stays after the refusal")
	}
	// an existing folder (made before the sticky bit) is brought along; a link is not followed
	os.Chmod(dir, 0o770)
	lnk := filepath.Join(d.cfg.Tenants.Base, "link")
	outside := t.TempDir()
	os.Chmod(outside, 0o770)
	os.Symlink(outside, lnk)
	d.secureTenantFolders(tenant.State{Tenants: []tenant.Tenant{{ID: "link"}}})
	if fi, _ := os.Stat(outside); fi.Mode()&os.ModeSticky != 0 {
		t.Error("followed a link")
	}
	gid := os.Getgid()
	d.files.(auth.MapFiles)["group"] = append(d.files.(auth.MapFiles)["group"], []byte(fmt.Sprintf("t-meier:x:%d:\n", gid))...)
	d.secureTenantFolders(tenant.State{Tenants: []tenant.Tenant{{ID: "meier"}}})
	if fi, _ := os.Stat(dir); fi.Mode()&os.ModeSticky == 0 || fi.Mode().Perm() != 0o770 {
		t.Errorf("sticky bit not added: %v", fi.Mode())
	}
}

// T-1: deleting a home folder never follows a link replacing "home" or the folder itself.
func TestRemoveTenantHomeFollowsNoLinks(t *testing.T) {
	base := t.TempDir()
	outside := filepath.Join(t.TempDir(), "victim")
	os.MkdirAll(filepath.Join(outside, "anna", "x"), 0o755)
	os.MkdirAll(filepath.Join(base, "meier"), 0o755)
	os.Symlink(outside, filepath.Join(base, "meier", "home"))
	if err := removeTenantHome(base, filepath.Join(base, "meier", "home", "anna")); err == nil {
		t.Error("link as home level accepted")
	}
	if _, err := os.Stat(filepath.Join(outside, "anna", "x")); err != nil {
		t.Fatalf("deleted behind the link: %v", err)
	}
	os.Remove(filepath.Join(base, "meier", "home"))
	os.MkdirAll(filepath.Join(base, "meier", "home"), 0o750)
	os.Symlink(outside, filepath.Join(base, "meier", "home", "anna"))
	if err := removeTenantHome(base, filepath.Join(base, "meier", "home", "anna")); err != nil {
		t.Fatal(err) // the link itself goes
	}
	if _, err := os.Stat(filepath.Join(outside, "anna", "x")); err != nil {
		t.Fatalf("followed the home link: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(base, "meier", "home", "anna")); err == nil {
		t.Error("the link stays")
	}
	os.MkdirAll(filepath.Join(base, "meier", "home", "bob", "d"), 0o700)
	if err := removeTenantHome(base, filepath.Join(base, "meier", "home", "bob")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(base, "meier", "home", "bob")); err == nil {
		t.Error("home still there")
	}
}
