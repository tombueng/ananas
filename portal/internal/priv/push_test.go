package priv

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"nasportal/internal/audit"
	"nasportal/internal/config"
	"nasportal/internal/model"
	"nasportal/internal/webpush"
)

func TestPushInit(t *testing.T) {
	def, ok := adminOps["push.init"]
	if !ok || !def.mutating {
		t.Fatalf("registered=%v", ok)
	}
	dir := t.TempDir()
	cfg := config.Defaults()
	cfg.Admin.AuditLog = filepath.Join(dir, "audit.log")
	cfg.Push.KeyFile = filepath.Join(dir, "etc", "push-vapid.key")
	cfg.Push.HookTokenFile = filepath.Join(dir, "etc", "push-hook-token")
	cfg.Push.Owner = "" // tests run as a normal user
	d := NewDirect(cfg)

	sock := filepath.Join(dir, "h.sock")
	ln, _, err := Listen(sock, "")
	if err != nil {
		t.Fatal(err)
	}
	go (&Server{Backend: d, AllowGID: os.Getgid(), Audit: &audit.Log{Path: cfg.Admin.AuditLog}}).Serve(ln)
	defer ln.Close()
	c := Client{Socket: sock}
	ctx := WithActor(context.Background(), model.Actor{User: "alice"})

	// off by default: nothing is created
	if _, err := c.PushInit(ctx); model.KindOf(err) != model.KindUnavailable {
		t.Fatalf("while off: %v", err)
	}
	if _, err := os.Stat(cfg.Push.KeyFile); err == nil {
		t.Fatal("key created while push is off")
	}

	d.cfg.Push.Enabled = true
	info, err := c.PushInit(ctx)
	if err != nil || !info.Created || len(info.PublicKey) != 87 {
		t.Fatalf("%+v %v", info, err)
	}
	for _, f := range []string{cfg.Push.KeyFile, cfg.Push.HookTokenFile} {
		if st, err := os.Stat(f); err != nil || st.Mode().Perm() != 0o600 {
			t.Fatalf("%s: %v %v", f, st, err)
		}
	}
	b, _ := os.ReadFile(cfg.Push.KeyFile)
	k, err := webpush.ParseKey(b)
	if err != nil || webpush.PublicKey(k) != info.PublicKey {
		t.Fatalf("key file does not match the answer: %v", err)
	}
	tok, _ := os.ReadFile(cfg.Push.HookTokenFile)
	if len(strings.TrimSpace(string(tok))) != 64 {
		t.Fatalf("token %q", tok)
	}

	// second call: nothing new, same key; wrong mode is put right
	os.Chmod(cfg.Push.KeyFile, 0o644)
	again, err := c.PushInit(ctx)
	if err != nil || again.Created || again.PublicKey != info.PublicKey {
		t.Fatalf("%+v %v", again, err)
	}
	if st, _ := os.Stat(cfg.Push.KeyFile); st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", st.Mode())
	}
	// a symlink in the place of the key is refused (never followed)
	os.Remove(cfg.Push.HookTokenFile)
	os.Symlink("/etc/passwd", cfg.Push.HookTokenFile)
	if _, err := c.PushInit(ctx); err == nil {
		t.Fatal("symlink accepted")
	}

	// neither the key nor the token are audited
	al, _ := os.ReadFile(cfg.Admin.AuditLog)
	if !strings.Contains(string(al), `"action":"push.init"`) || strings.Contains(string(al), "BEGIN") || strings.Contains(string(al), strings.TrimSpace(string(tok))) {
		t.Fatalf("audit:\n%s", al)
	}

	// unknown owner
	d.cfg.Push.Owner = "no-such-user-xyz"
	os.Remove(cfg.Push.HookTokenFile)
	if _, err := c.PushInit(ctx); model.KindOf(err) != model.KindUnavailable {
		t.Fatalf("owner: %v", err)
	}
}
