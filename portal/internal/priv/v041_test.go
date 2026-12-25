package priv

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nasportal/internal/auth"
	"nasportal/internal/config"
	"nasportal/internal/model"
	"nasportal/internal/totp"
)

func TestTOTPThroughHelper(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Defaults()
	cfg.Admin.JobsDir = filepath.Join(dir, "jobs")
	cfg.Auth.TOTPDir = filepath.Join(dir, "totp")
	cfg.Auth.TOTPIssuer = "nas1"
	d := NewDirect(cfg)
	h, _ := auth.HashSHA512("richtig-geheim", "abcdefgh")
	d.files = auth.MapFiles{
		"shadow": []byte("alice:" + h + ":20400:0:99999:7:::\n"),
		"passwd": []byte("alice:x:1026:100::/home/alice:/bin/bash\n"),
		"group":  []byte("users:x:100:\nadministrators:x:101:alice\n"),
	}
	c, log, path := startHelper04(t, d)
	ctx := WithActor(context.Background(), model.Actor{User: "alice", IP: "192.168.1.30"})

	if _, err := c.TOTPStart(ctx, "nobody"); model.KindOf(err) != model.KindNotFound {
		t.Fatalf("unknown user: %v", err)
	}
	st, err := c.TOTPStart(ctx, "alice")
	if err != nil || !strings.HasPrefix(st.URI, "otpauth://totp/nas1:alice?") {
		t.Fatalf("start: %+v %v", st, err)
	}
	secret, _ := totp.DecodeSecret(st.Secret)
	now := time.Now().Unix()
	conf, err := c.TOTPConfirm(ctx, "alice", totp.Code(secret, totp.Step(now)))
	if err != nil || len(conf.RecoveryCodes) != 10 {
		t.Fatalf("confirm: %v", err)
	}
	fi, err := os.Stat(filepath.Join(cfg.Auth.TOTPDir, "alice.json"))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("record: %v %v", fi, err)
	}
	// the login now reports the second factor; the password step is audited as such
	acc, err := c.Authenticate(ctx, "alice", "richtig-geheim")
	if err != nil || !acc.TOTP {
		t.Fatalf("auth: %+v %v", acc, err)
	}
	if _, err := c.TOTPVerify(ctx, "alice", "000000"); model.KindOf(err) != model.KindDenied {
		t.Fatalf("wrong code: %v", err)
	}
	res, err := c.TOTPVerify(ctx, "alice", totp.Code(secret, totp.Step(now)+1))
	if err != nil || res.Factor != "totp" {
		t.Fatalf("verify: %+v %v", res, err)
	}
	if err := c.TOTPDisable(ctx, "alice", "falsch", conf.RecoveryCodes[0]); model.KindOf(err) != model.KindDenied {
		t.Fatalf("disable with wrong password: %v", err)
	}
	if err := c.TOTPDisable(ctx, "alice", "richtig-geheim", conf.RecoveryCodes[0]); err != nil {
		t.Fatal(err)
	}
	if st, _ := c.TOTPStatus(ctx, "alice"); st.Enabled {
		t.Fatal("still enabled")
	}
	entries, _ := log.Tail(20)
	var acts []string
	for _, e := range entries {
		acts = append(acts, e.Action+":"+e.Result)
	}
	want := "totp.start:error,totp.start:ok,totp.confirm:ok,login.password:ok,login:error,login:ok,totp.disable:error,totp.disable:ok"
	if strings.Join(acts, ",") != want {
		t.Fatalf("audit:\n%s\nwant\n%s", strings.Join(acts, ","), want)
	}
	raw, _ := os.ReadFile(path)
	if strings.Contains(string(raw), "richtig-geheim") || strings.Contains(string(raw), conf.RecoveryCodes[0]) || strings.Contains(string(raw), st.Secret) {
		t.Fatalf("audit leaks secrets: %s", raw)
	}
}

func TestBackupThroughHelper(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Defaults()
	cfg.Admin.JobsDir = filepath.Join(dir, "jobs")
	repo := filepath.Join(dir, "Backup-Remote", "kopia-nas2")
	os.MkdirAll(repo, 0o755)
	os.WriteFile(filepath.Join(repo, "kopia.repository"), []byte("{}"), 0o644)
	cfg.Backup = config.Backup{KeyDir: dir, Incoming: []config.Incoming{{Name: "Remote", Path: repo, Account: "nas2-backup"}}}
	os.WriteFile(filepath.Join(dir, "nas2-backup.keys"), []byte("ssh-ed25519 AAAA kopia@nas2\n"), 0o600)
	d := NewDirect(cfg)
	d.backup.Login = func(context.Context, string) (*model.BackupLogin, error) { return nil, nil }
	c, _, _ := startHelper04(t, d)
	b, err := c.BackupStatus(context.Background())
	if err != nil || len(b.Receive) != 1 || b.Send.Configured || b.Send.Note == "" {
		t.Fatalf("status: %+v %v", b, err)
	}
	r := b.Receive[0]
	if !r.Present || r.Keys != 1 || r.Size == nil || r.Files != 1 || r.LastChange == 0 || len(r.Errors) != 0 {
		t.Fatalf("receive: %+v", r)
	}
}
