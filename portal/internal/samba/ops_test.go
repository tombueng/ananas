package samba

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nasportal/internal/model"
)

type opsEnv struct {
	m     *Manager
	calls []string
	bad   bool // testparm fails
	fixed bool // test hook: exportfs works again
}

func newOpsEnv(t *testing.T) *opsEnv {
	t.Helper()
	dir := t.TempDir()
	lay := Layout{Conf: filepath.Join(dir, "etc/samba/smb.conf"), Index: filepath.Join(dir, "etc/samba/freigaben.conf"),
		SharesDir: filepath.Join(dir, "etc/samba/freigaben.d"), Volume: filepath.Join(dir, "volume1"), SnapDir: "/volume1/.snapshots"}
	os.MkdirAll(filepath.Dir(lay.Conf), 0o755)
	os.MkdirAll(lay.Volume, 0o755)
	data, _ := os.ReadFile("../mock/smb.conf")
	os.WriteFile(lay.Conf, data, 0o644)
	e := &opsEnv{}
	e.m = &Manager{Lay: lay, BackupDir: filepath.Join(dir, "backup"), Now: time.Now,
		Exists: func(kind, name string) bool { return name != "ghost" },
		Run: func(_ context.Context, _ string, name string, args ...string) (string, error) {
			e.calls = append(e.calls, name+" "+strings.Join(args, " "))
			if name == "getfacl" {
				return "user::rwx\ngroup::rwx\nuser:svetlana:r-x\nother::---\n", nil
			}
			return "", nil
		},
		Testparm: func(_ context.Context, conf string) (string, error) {
			if e.bad {
				return "", errors.New("Unknown parameter encountered")
			}
			files := map[string]string{}
			filepath.Walk(filepath.Join(dir, "etc"), func(p string, fi os.FileInfo, err error) error {
				if err == nil && !fi.IsDir() {
					b, _ := os.ReadFile(p)
					files[p] = string(b)
				}
				return nil
			})
			return effective(t, files, conf), nil
		}}
	return e
}

func TestOpsMigrateCreateUpdateRemove(t *testing.T) {
	e := newOpsEnv(t)
	ctx := context.Background()
	if st := e.m.Status(); st.Migrated || !st.CanMigrate {
		t.Fatalf("status before: %+v", st)
	}
	if err := e.m.Create(ctx, model.ShareSpec{Name: "fotos"}, nil); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("create before migration must fail: %v", err)
	}
	if err := e.m.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	st := e.m.Status()
	if !st.Migrated || len(st.Managed) != 13 {
		t.Fatalf("status after: %+v", st)
	}
	if err := e.m.Migrate(ctx); model.KindOf(err) != model.KindBusy {
		t.Fatalf("second migration: %v", err)
	}
	// create
	acl := []model.ACLEntry{{Type: "group", Name: "users", Perm: "rw"}}
	if err := e.m.Create(ctx, model.ShareSpec{Name: "fotos", Comment: "Fotos", Browseable: true, ShadowCopy: true}, acl); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(filepath.Join(e.m.Lay.Volume, "fotos")); err != nil || !fi.IsDir() {
		t.Fatal("folder not created")
	}
	idx, _ := os.ReadFile(e.m.Lay.Index)
	if !strings.Contains(string(idx), "fotos.conf") {
		t.Fatalf("index: %s", idx)
	}
	j := strings.Join(e.calls, "\n")
	for _, want := range []string{"setfacl -P -m g:users:rwX,d:g:users:rwX -- ", "smbcontrol all reload-config"} {
		if !strings.Contains(j, want) {
			t.Errorf("missing %q in\n%s", want, j)
		}
	}
	if err := e.m.Create(ctx, model.ShareSpec{Name: "FOTOS"}, nil); model.KindOf(err) != model.KindInvalid {
		t.Errorf("duplicate (case): %v", err)
	}
	if err := e.m.Create(ctx, model.ShareSpec{Name: "x", ValidUsers: []string{"ghost"}}, nil); model.KindOf(err) != model.KindInvalid {
		t.Errorf("unknown user: %v", err)
	}
	// update keeps other parameters
	if err := e.m.Update(ctx, model.ShareSpec{Name: "photo", Comment: "Bilder", Browseable: true, Recycle: true, ValidUsers: []string{"@administrators"}}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(e.m.Lay.SharesDir, "photo.conf"))
	if !strings.Contains(string(b), "hide unreadable = yes") || !strings.Contains(string(b), "comment = Bilder") || !strings.Contains(string(b), "recycle:repository = #recycle") {
		t.Fatalf("photo.conf:\n%s", b)
	}
	// invalid configuration is rolled back
	e.bad = true
	if err := e.m.Update(ctx, model.ShareSpec{Name: "photo", Comment: "Kaputt", Browseable: true}); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("expected rollback error: %v", err)
	}
	if b2, _ := os.ReadFile(filepath.Join(e.m.Lay.SharesDir, "photo.conf")); string(b2) != string(b) {
		t.Fatal("file not restored after failed check")
	}
	e.bad = false
	// remove
	if err := e.m.Remove(ctx, "homes"); model.KindOf(err) != model.KindDenied {
		t.Errorf("homes must be protected: %v", err)
	}
	if err := e.m.Remove(ctx, "fotos"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(e.m.Lay.SharesDir, "fotos.conf")); !os.IsNotExist(err) {
		t.Error("fotos.conf still there")
	}
	if _, err := os.Stat(filepath.Join(e.m.Lay.Volume, "fotos")); err != nil {
		t.Error("data must stay when removing a share")
	}
	// data deletion: name must be typed, folder must not be in use, must be a subvolume
	if _, err := e.m.DataPathForDeletion("fotos", "Fotos"); model.KindOf(err) != model.KindInvalid {
		t.Errorf("wrong confirmation: %v", err)
	}
	os.MkdirAll(filepath.Join(e.m.Lay.Volume, "music"), 0o755)
	if _, err := e.m.DataPathForDeletion("music", "music"); model.KindOf(err) != model.KindInvalid {
		t.Errorf("folder in use: %v", err)
	}
	if _, err := e.m.DataPathForDeletion("fotos", "fotos"); err == nil || !strings.Contains(err.Error(), "subvolume") {
		t.Errorf("plain folder must not be deleted: %v", err)
	}
	if _, err := e.m.DataPathForDeletion("homes", "homes"); model.KindOf(err) != model.KindDenied {
		t.Errorf("homes protected: %v", err)
	}
}

func TestMigrationRollsBackOnDifference(t *testing.T) {
	e := newOpsEnv(t)
	orig, _ := os.ReadFile(e.m.Lay.Conf)
	n := 0
	real := e.m.Testparm
	e.m.Testparm = func(ctx context.Context, conf string) (string, error) {
		n++
		out, err := real(ctx, conf)
		if n == 2 {
			out += "[extra]\n"
		}
		return out, err
	}
	if err := e.m.Migrate(context.Background()); err == nil {
		t.Fatal("expected rollback")
	}
	now, _ := os.ReadFile(e.m.Lay.Conf)
	if string(now) != string(orig) {
		t.Fatal("smb.conf not restored")
	}
	if _, err := os.Stat(e.m.Lay.Index); !os.IsNotExist(err) {
		t.Fatal("index left behind")
	}
	if _, err := os.Stat(e.m.Lay.SharesDir); !os.IsNotExist(err) {
		t.Fatal("shares dir left behind")
	}
}

func TestOpsACL(t *testing.T) {
	e := newOpsEnv(t)
	ctx := context.Background()
	os.MkdirAll(filepath.Join(e.m.Lay.Volume, "share"), 0o755)
	// point [share] to the temp volume
	data, _ := os.ReadFile(e.m.Lay.Conf)
	os.WriteFile(e.m.Lay.Conf, []byte(strings.ReplaceAll(string(data), "/volume1/share", filepath.Join(e.m.Lay.Volume, "share"))), 0o644)
	a, err := e.m.GetACL(ctx, "share")
	if err != nil || len(a.Entries) != 1 || a.Entries[0].Name != "svetlana" {
		t.Fatalf("%+v %v", a, err)
	}
	run, err := e.m.SetACL(ctx, "share", []model.ACLEntry{{Type: "user", Name: "alice", Perm: "rw"}}, true)
	if err != nil || run == nil {
		t.Fatal(err)
	}
	j := strings.Join(e.calls, "\n")
	if !strings.Contains(j, "setfacl -P -x u:svetlana,d:u:svetlana -- ") || !strings.Contains(j, "setfacl -P -m u:alice:rwX,d:u:alice:rwX -- ") {
		t.Fatalf("calls:\n%s", j)
	}
	if _, err := e.m.SetACL(ctx, "share", []model.ACLEntry{{Type: "user", Name: "ghost", Perm: "r"}}, false); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("unknown principal: %v", err)
	}
	if _, err := e.m.GetACL(ctx, "home"); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("per-user path: %v", err)
	}
}
