package priv

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"nasportal/internal/audit"
	"nasportal/internal/config"
	"nasportal/internal/model"
)

type cbFake struct {
	mu    sync.Mutex
	calls []string
}

func (f *cbFake) run(_ context.Context, _ []string, name string, args ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	call := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, call)
	if strings.Contains(call, "repository create") {
		for _, a := range args {
			if p, ok := strings.CutPrefix(a, "--path="); ok {
				_ = os.WriteFile(filepath.Join(p, "kopia.repository.f"), nil, 0o600)
			}
			if p, ok := strings.CutPrefix(a, "--config-file="); ok {
				_ = os.WriteFile(p, []byte("{}"), 0o600)
			}
		}
	}
	if name == "systemctl" && args[0] == "is-active" {
		return "inactive", os.ErrInvalid
	}
	if strings.Contains(call, "snapshot list") {
		return "[]", nil
	}
	return "", nil
}

func TestClientBackupOverHelper(t *testing.T) {
	for op, mut := range map[string]bool{"client_backup.status": false, "client_backup.setup": false, "client_backup.init": true,
		"client_backup.server": true, "client_backup.create": true, "client_backup.password": true, "client_backup.lock": true,
		"client_backup.delete": true, "client_backup.retention": true} {
		if def, ok := adminOps[op]; !ok || def.mutating != mut {
			t.Fatalf("%s: registered=%v mutating=%v", op, ok, def.mutating)
		}
	}
	dir := t.TempDir()
	cfg := config.Defaults()
	cfg.Admin.AuditLog = filepath.Join(dir, "audit.log")
	cfg.Chronik.Socket = filepath.Join(dir, "none.sock")
	kopia := filepath.Join(dir, "kopia")
	_ = os.WriteFile(kopia, []byte("x"), 0o755)
	cb := &cfg.ClientBackup
	cb.RepoDir, cb.StateDir, cb.EnvFile, cb.Kopia = filepath.Join(dir, "repo"), filepath.Join(dir, "state"), filepath.Join(dir, "cb.env"), kopia
	cb.StatusFile = filepath.Join(dir, "cb.json")

	d := NewDirect(cfg)
	f := &cbFake{}
	d.cbackup.run = f.run
	sock := filepath.Join(dir, "h.sock")
	ln, _, err := Listen(sock, "")
	if err != nil {
		t.Fatal(err)
	}
	go (&Server{Backend: d, AllowGID: os.Getgid(), Audit: &audit.Log{Path: cfg.Admin.AuditLog}}).Serve(ln)
	defer ln.Close()
	c := Client{Socket: sock}
	ctx := WithActor(context.Background(), model.Actor{User: "alice", IP: "192.168.1.30"})

	// default: off, nothing is called
	if o, err := c.ClientBackupOverview(ctx, false); err != nil || o.Enabled {
		t.Fatalf("%+v %v", o, err)
	}
	if err := c.ClientBackupInit(ctx); err == nil || model.KindOf(err) != model.KindUnavailable {
		t.Fatalf("init while off: %v", err)
	}
	if len(f.calls) != 0 {
		t.Fatalf("calls while off: %v", f.calls)
	}

	// switched on (the manager is built on first use)
	d.cfg.ClientBackup.Enabled = true
	d.cbackup.once, d.cbackup.m = sync.Once{}, nil
	if err := c.ClientBackupInit(ctx); err != nil {
		t.Fatal(err)
	}
	cr, err := c.ClientBackupCreate(ctx, "pc1", "linux")
	if err != nil || cr.Password == "" || cr.Device.User != "pc1@clients" {
		t.Fatalf("%+v %v", cr, err)
	}
	if _, err := c.ClientBackupCreate(ctx, "bad name;rm", ""); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("hostile name: %v", err)
	}
	if err := c.ClientBackupServer(ctx, "restart"); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("verb: %v", err)
	}
	if err := c.ClientBackupServer(ctx, "start"); err != nil {
		t.Fatal(err)
	}
	if err := c.ClientBackupLock(ctx, "pc1"); err != nil {
		t.Fatal(err)
	}
	if err := c.ClientBackupDelete(ctx, "pc1", false, "x"); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("confirm: %v", err)
	}
	if err := c.ClientBackupRetention(ctx, model.ClientRetention{Daily: 7, Weekly: 4, Monthly: 3}); err != nil {
		t.Fatal(err)
	}
	// only fixed programs were started
	for _, call := range f.calls {
		if !strings.HasPrefix(call, "systemctl ") && !strings.HasPrefix(call, kopia+" --config-file=") {
			t.Errorf("unexpected program: %s", call)
		}
	}
	// the audit log names the actions, never the password
	b, _ := os.ReadFile(cfg.Admin.AuditLog)
	if !strings.Contains(string(b), "client_backup.create") || strings.Contains(string(b), cr.Password) {
		t.Fatalf("audit log: %s", b)
	}
}
