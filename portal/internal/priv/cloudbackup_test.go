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

type cloudFake struct {
	mu    sync.Mutex
	calls []string
	envs  [][]string
}

func (f *cloudFake) run(_ context.Context, env []string, name string, args ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, name+" "+strings.Join(args, " "))
	f.envs = append(f.envs, env)
	if len(args) > 0 && args[0] == "test" {
		return "RESULT=new\nDETAIL=\n", nil
	}
	if len(args) > 0 && args[0] == "setup" {
		return "STATE=created\nREPO_PASSWORD=generated-password-123\n", nil
	}
	return "", nil
}

func TestCloudBackupOverHelper(t *testing.T) {
	for op, mut := range map[string]bool{"cloud_backup.status": false, "cloud_backup.test": false, "cloud_backup.sizes": false,
		"cloud_backup.setup": true, "cloud_backup.run": true, "cloud_backup.disable": true} {
		if def, ok := adminOps[op]; !ok || def.mutating != mut {
			t.Fatalf("%s: registered=%v mutating=%v", op, ok, def.mutating)
		}
	}
	dir := t.TempDir()
	cfg := config.Defaults()
	cfg.Admin.AuditLog = filepath.Join(dir, "audit.log")
	cl := &cfg.Backup.Cloud
	cl.Script = filepath.Join(dir, "ananas-cloud-backup")
	cl.EnvFile, cl.KopiaDir, cl.LibDir, cl.UnitDir = filepath.Join(dir, "c.env"), filepath.Join(dir, "k"), filepath.Join(dir, "lib"), filepath.Join(dir, "u")
	cl.SourceRoots = []string{filepath.Join(dir, "v1")}
	docs := filepath.Join(dir, "v1", "docs")
	for _, d := range []string{cl.LibDir, cl.UnitDir, docs} {
		_ = os.MkdirAll(d, 0o755)
	}
	_ = os.WriteFile(cl.Script, []byte("#!/bin/sh\n"), 0o755)

	d := NewDirect(cfg)
	f := &cloudFake{}
	d.cloud.run = f.run
	sock := filepath.Join(dir, "h.sock")
	ln, _, err := Listen(sock, "")
	if err != nil {
		t.Fatal(err)
	}
	go (&Server{Backend: d, AllowGID: os.Getgid(), Audit: &audit.Log{Path: cfg.Admin.AuditLog}}).Serve(ln)
	defer ln.Close()
	c := Client{Socket: sock}
	ctx := WithActor(context.Background(), model.Actor{User: "alice", IP: "192.168.1.30"})
	set := model.CloudBackupSettings{Provider: "wasabi", Region: "eu-central-1", Bucket: "nas-backup", Sources: []string{docs}}
	const secret = "SECRETKEY-abcdef0123456789"
	cr := model.CloudBackupCredentials{AccessKey: "KEYID0001", SecretKey: secret, RepoPassword: "my-repo-password"}

	// default: off, nothing is called
	if o, err := c.CloudBackupOverview(ctx); err != nil || o.Enabled || o.Configured {
		t.Fatalf("%+v %v", o, err)
	}
	if _, err := c.CloudBackupTest(ctx, set, cr); model.KindOf(err) != model.KindUnavailable {
		t.Fatalf("test while off: %v", err)
	}
	if _, err := c.CloudBackupSetup(ctx, set, cr, ""); model.KindOf(err) != model.KindUnavailable {
		t.Fatalf("setup while off: %v", err)
	}
	if len(f.calls) != 0 {
		t.Fatalf("calls while off: %v", f.calls)
	}

	// switched on (the manager is built on first use)
	d.cfg.Backup.Cloud.Enabled = true
	d.cloud.once, d.cloud.m = sync.Once{}, nil
	tr, err := c.CloudBackupTest(ctx, set, cr)
	if err != nil || tr.Result != "new" || tr.Endpoint != "s3.eu-central-1.wasabisys.com" {
		t.Fatalf("%+v %v", tr, err)
	}
	sr, err := c.CloudBackupSetup(ctx, set, cr, "")
	if err != nil || sr.State != "created" || sr.RepoPassword != "generated-password-123" {
		t.Fatalf("%+v %v", sr, err)
	}
	hostile := set
	hostile.Bucket = "x;rm -rf /"
	if _, err := c.CloudBackupSetup(ctx, hostile, cr, ""); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("hostile bucket: %v", err)
	}
	if _, err := c.CloudBackupSizes(ctx, []string{"/etc"}); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("size outside the roots: %v", err)
	}
	if err := c.CloudBackupRun(ctx); model.KindOf(err) != model.KindNotFound {
		t.Fatalf("run before setup: %v", err)
	}
	if err := c.CloudBackupDisable(ctx, true); err != nil {
		t.Fatal(err)
	}
	// only the fixed script was started, never with a secret in the arguments
	for _, call := range f.calls {
		if !strings.HasPrefix(call, cl.Script+" ") || strings.Contains(call, secret) {
			t.Errorf("unexpected program: %s", call)
		}
	}
	// the audit log names the actions, never a credential or password
	b, _ := os.ReadFile(cfg.Admin.AuditLog)
	log := string(b)
	if !strings.Contains(log, "cloud_backup.setup") || !strings.Contains(log, "cloud_backup.disable") {
		t.Fatalf("audit log lacks the actions: %s", log)
	}
	for _, leak := range []string{secret, "KEYID0001", "my-repo-password", "generated-password-123"} {
		if strings.Contains(log, leak) {
			t.Fatalf("audit log leaks %q: %s", leak, log)
		}
	}
	// the connection test is not audited at all (it changes nothing)
	if strings.Contains(log, "cloud_backup.test") {
		t.Errorf("test was audited: %s", log)
	}
}
