package melder

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"nasportal/internal/model"
)

type fakeRun struct {
	mu     sync.Mutex
	calls  []string
	active string
}

func (f *fakeRun) run(_ context.Context, _ string, name string, args ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, name+" "+strings.Join(args, " "))
	if name == "systemctl" && args[0] == "is-active" {
		return f.active, nil
	}
	return "", nil
}

func newManager(t *testing.T, active string) (*Manager, *fakeRun, string) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "etc", "config.toml")
	os.MkdirAll(filepath.Dir(cfg), 0o755)
	text := strings.Replace(cfgText, `password_file = "/etc/nasmelder/smtp-passwort"`, `password_file = "`+filepath.Join(filepath.Dir(cfg), "smtp-passwort")+`"`, 1)
	os.WriteFile(cfg, []byte(text), 0o644)
	f := &fakeRun{active: active}
	return &Manager{Config: cfg, Unit: "nasmelder.service", Binary: "/usr/bin/nasmelder", BackupDir: filepath.Join(dir, "backup"),
		Run: f.run, Settle: time.Millisecond}, f, text
}

func TestSaveSecretsAndRestart(t *testing.T) {
	m, f, _ := newManager(t, "active")
	st, _ := m.Settings()
	if !st.Available || st.Channels.Mail.PasswordSet || st.Channels.Ntfy.TokenSet {
		t.Fatalf("settings: %+v", st)
	}
	ch := st.Channels
	ch.Ntfy = model.MelderNtfy{Enabled: true, URL: "https://ntfy.sh", Topic: "nas_test", Token: "tk_secret123", Tags: []string{"nas"}}
	ch.Mail = model.MelderMail{Enabled: true, Host: "smtp.example.org", Port: 587, Username: "nas", Password: "geheim pw",
		From: "nas@example.org", To: []string{"a@example.org"}}
	if err := m.Save(context.Background(), ch); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(m.Config)
	for name, want := range map[string]string{"ntfy-token": "tk_secret123\n", "smtp-passwort": "geheim pw\n"} {
		p := filepath.Join(dir, name)
		b, err := os.ReadFile(p)
		st, _ := os.Stat(p)
		if err != nil || string(b) != want || st.Mode().Perm() != 0o600 {
			t.Fatalf("%s: %q %v %v", name, b, err, st.Mode())
		}
	}
	st, _ = m.Settings()
	if !st.Channels.Ntfy.TokenSet || !st.Channels.Mail.PasswordSet || st.Channels.Ntfy.Token != "" || st.Channels.Mail.Password != "" {
		t.Fatalf("after save: %+v", st.Channels)
	}
	if !strings.Contains(strings.Join(f.calls, ";"), "systemctl restart nasmelder.service") {
		t.Fatalf("no restart: %v", f.calls)
	}
	// unchanged request: no restart
	n := len(f.calls)
	ch2 := st.Channels
	if err := m.Save(context.Background(), ch2); err != nil || len(f.calls) != n {
		t.Fatalf("unchanged save restarted: %v %v", err, f.calls[n:])
	}
	// clearing the token removes the file
	ch2.Ntfy.ClearTok = true
	if err := m.Save(context.Background(), ch2); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "ntfy-token")); !os.IsNotExist(err) {
		t.Fatal("token file not removed")
	}
}

func TestSaveRollback(t *testing.T) {
	m, _, orig := newManager(t, "failed")
	st, _ := m.Settings()
	ch := st.Channels
	ch.Ntfy = model.MelderNtfy{Enabled: true, URL: "https://ntfy.sh", Topic: "x", Token: "tk_new"}
	err := m.Save(context.Background(), ch)
	if err == nil || !strings.Contains(err.Error(), "restored") {
		t.Fatalf("expected rollback error, got %v", err)
	}
	b, _ := os.ReadFile(m.Config)
	if string(b) != orig {
		t.Fatal("config not restored")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(m.Config), "ntfy-token")); !os.IsNotExist(err) {
		t.Fatal("new token file not removed on rollback")
	}
}

func TestSaveInvalidAndTest(t *testing.T) {
	m, f, orig := newManager(t, "active")
	st, _ := m.Settings()
	ch := st.Channels
	ch.Mail = model.MelderMail{Enabled: true, Host: "h", Port: 587, Username: "u", From: "a@b", To: []string{"c@d"}}
	if err := m.Save(context.Background(), ch); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("user without password accepted: %v", err)
	}
	if b, _ := os.ReadFile(m.Config); string(b) != orig {
		t.Fatal("config changed on invalid input")
	}
	if _, err := m.Test(context.Background(), "sms"); model.KindOf(err) != model.KindInvalid {
		t.Fatal("bad channel accepted")
	}
	res, err := m.Test(context.Background(), "mail")
	if err != nil || !res.OK || !strings.Contains(f.calls[len(f.calls)-1], "--config "+m.Config+" test-mail") {
		t.Fatalf("test: %+v %v %v", res, err, f.calls)
	}
	m.Config = filepath.Join(t.TempDir(), "missing.toml")
	if st, err := m.Settings(); err != nil || st.Available {
		t.Fatalf("missing config: %+v %v", st, err)
	}
}
