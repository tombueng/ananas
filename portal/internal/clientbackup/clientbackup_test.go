package clientbackup

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"nasportal/internal/config"
	"nasportal/internal/model"
)

type fake struct {
	mu     sync.Mutex
	calls  []string
	envs   [][]string
	active bool
	fail   map[string]string // substring of the call -> error output
	list   string
}

func (f *fake) run(_ context.Context, env []string, name string, args ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	call := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, call)
	f.envs = append(f.envs, env)
	for k, v := range f.fail {
		if strings.Contains(call, k) {
			return v, fmt.Errorf("exit 1")
		}
	}
	switch {
	case name == "systemctl" && args[0] == "is-active":
		if f.active {
			return "active", nil
		}
		return "inactive", fmt.Errorf("exit 3")
	case name == "systemctl" && args[0] == "start":
		f.active = true
	case name == "systemctl" && args[0] == "stop":
		f.active = false
	case strings.Contains(call, "repository create"):
		for i, a := range args {
			if strings.HasPrefix(a, "--path=") {
				_ = os.WriteFile(filepath.Join(strings.TrimPrefix(a, "--path="), "kopia.repository.f"), []byte("x"), 0o600)
			}
			if strings.HasPrefix(a, "--config-file=") {
				_ = os.WriteFile(strings.TrimPrefix(a, "--config-file="), []byte("{}"), 0o600)
			}
			_ = i
		}
	case strings.Contains(call, "snapshot list"):
		return f.list, nil
	}
	return "", nil
}

func (f *fake) has(sub string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if strings.Contains(c, sub) {
			return true
		}
	}
	return false
}

func newMgr(t *testing.T, enabled bool) (*Manager, *fake, *[]string) {
	t.Helper()
	dir := t.TempDir()
	kopia := filepath.Join(dir, "kopia")
	_ = os.WriteFile(kopia, []byte("#!/bin/sh\n"), 0o755)
	f := &fake{fail: map[string]string{}, list: "[]"}
	var events []string
	m := &Manager{Cfg: config.ClientBackup{Enabled: enabled, RepoDir: filepath.Join(dir, "repo"), StateDir: filepath.Join(dir, "state"),
		EnvFile: filepath.Join(dir, "etc", "cb.env"), Kopia: kopia, Listen: "0.0.0.0", Port: 51515, ServerHost: "nas.local",
		StaleDays: 3, KeepDaily: 14, KeepWeekly: 8, KeepMonthly: 12, StatusFile: filepath.Join(dir, "run", "cb.json"), Interval: 60},
		Run: f.run, Now: func() time.Time { return time.Unix(1_800_000_000, 0) },
		Notify: func(kind string, d map[string]any) { events = append(events, kind+":"+fmt.Sprint(d["device"])) }}
	return m, f, &events
}

func snapJSON(user, id string, end int64, size int64, incomplete bool) string {
	inc := ""
	if incomplete {
		inc = `,"incompleteReason":"checkpoint"`
	}
	return fmt.Sprintf(`{"id":%q,"source":{"host":"clients","userName":%q,"path":"/home/x/Documents"},"startTime":%q,"endTime":%q,"rootEntry":{"summ":{"size":%d}}%s}`,
		id, user, time.Unix(end-60, 0).UTC().Format(time.RFC3339Nano), time.Unix(end, 0).UTC().Format(time.RFC3339Nano), size, inc)
}

func TestDisabledRefusesEverything(t *testing.T) {
	m, f, _ := newMgr(t, false)
	ctx := context.Background()
	if err := m.Init(ctx); err == nil {
		t.Fatal("Init")
	}
	if _, err := m.CreateDevice(ctx, "pc1", ""); err == nil {
		t.Fatal("CreateDevice")
	}
	if err := m.ServerStart(ctx); err == nil {
		t.Fatal("ServerStart")
	}
	if err := m.Check(ctx); err != nil {
		t.Fatal(err)
	}
	o := m.Overview(ctx, true)
	if o.Enabled || len(f.calls) != 0 {
		t.Fatalf("enabled=%v calls=%v", o.Enabled, f.calls)
	}
}

func TestInitAndDeviceLifecycle(t *testing.T) {
	m, f, _ := newMgr(t, true)
	ctx := context.Background()
	if _, err := m.CreateDevice(ctx, "pc1", ""); err == nil {
		t.Fatal("device before repository")
	}
	if err := m.Init(ctx); err != nil {
		t.Fatal(err)
	}
	if err := m.Init(ctx); err == nil {
		t.Fatal("second Init")
	}
	if !f.has("repository create filesystem --path="+m.Cfg.RepoDir) || !f.has("policy set --global --keep-latest=5 --keep-hourly=0 --keep-daily=14 --keep-weekly=8 --keep-monthly=12 --keep-annual=3") {
		t.Fatalf("calls %v", f.calls)
	}
	// the repository password is only in the environment, never in an argument list
	pw, _ := m.repoPassword()
	for _, c := range f.calls {
		if strings.Contains(c, pw) {
			t.Fatalf("repository password in arguments: %s", c)
		}
	}
	if st, err := os.Stat(m.Cfg.EnvFile); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("env file %v %v", st, err)
	}
	for _, bad := range []string{"", "A", "-a", "a-", "a b", "a;b", "a/b", "a@b", strings.Repeat("a", 33), "ä"} {
		if _, err := m.CreateDevice(ctx, bad, ""); err == nil {
			t.Errorf("name %q accepted", bad)
		}
	}
	if _, err := m.CreateDevice(ctx, "pc1", "beos"); err == nil {
		t.Error("system accepted")
	}
	c, err := m.CreateDevice(ctx, "pc1", "linux")
	if err != nil || len(c.Password) != 24 || c.Device.User != "pc1@clients" {
		t.Fatalf("%+v %v", c, err)
	}
	if !f.has("server user add pc1@clients --user-password=" + c.Password) {
		t.Fatalf("calls %v", f.calls)
	}
	if _, err := m.CreateDevice(ctx, "pc1", ""); err == nil {
		t.Fatal("duplicate")
	}
	// the password is not stored anywhere
	b, _ := os.ReadFile(m.path(stateFile))
	if strings.Contains(string(b), c.Password) {
		t.Fatal("password in state")
	}
	// lock removes the account, keeps the device
	if err := m.Lock(ctx, "pc1"); err != nil || !f.has("server user delete pc1@clients") {
		t.Fatal(err, f.calls)
	}
	if o := m.Overview(ctx, true); o.Devices[0].State != "locked" {
		t.Fatalf("%+v", o.Devices)
	}
	// unlock = new password via user add
	c2, err := m.ResetPassword(ctx, "pc1")
	if err != nil || c2.Password == c.Password {
		t.Fatal(err)
	}
	// an active device gets "user set"
	if _, err := m.ResetPassword(ctx, "pc1"); err != nil || !f.has("server user set pc1@clients --user-password=") {
		t.Fatal(err, f.calls)
	}
	if _, err := m.ResetPassword(ctx, "nope"); err == nil {
		t.Fatal("unknown device")
	}
	// delete needs the name as confirmation
	if err := m.DeleteDevice(ctx, "pc1", false, "pc2"); err == nil {
		t.Fatal("wrong confirmation")
	}
	if err := m.DeleteDevice(ctx, "pc1", false, "pc1"); err != nil {
		t.Fatal(err)
	}
	if o := m.Overview(ctx, true); len(o.Devices) != 0 {
		t.Fatalf("%+v", o.Devices)
	}
}

func TestErrorsNeverShowThePassword(t *testing.T) {
	m, f, _ := newMgr(t, true)
	ctx := context.Background()
	if err := m.Init(ctx); err != nil {
		t.Fatal(err)
	}
	f.fail["server user add"] = "boom"
	_, err := m.CreateDevice(ctx, "pc1", "")
	if err == nil || strings.Contains(err.Error(), "--user-password") {
		t.Fatal(err)
	}
	if o := m.Overview(ctx, true); len(o.Devices) != 0 {
		t.Fatal("device kept after failure")
	}
}

func TestDeleteWithSnapshots(t *testing.T) {
	m, f, _ := newMgr(t, true)
	ctx := context.Background()
	_ = m.Init(ctx)
	_, _ = m.CreateDevice(ctx, "pc1", "")
	_, _ = m.CreateDevice(ctx, "pc2", "")
	f.list = "[" + snapJSON("pc1", "aaaaaaaaaaaaaaaa", 1_799_900_000, 10, false) + "," + snapJSON("pc2", "bbbbbbbbbbbbbbbb", 1_799_900_000, 10, false) + "]"
	f.mu.Lock()
	f.fail["server user delete"] = "user not found" // already gone: not an error
	f.mu.Unlock()
	if err := m.DeleteDevice(ctx, "pc1", true, "pc1"); err != nil {
		t.Fatal(err)
	}
	if !f.has("snapshot delete aaaaaaaaaaaaaaaa --delete") || f.has("bbbbbbbbbbbbbbbb --delete") {
		t.Fatalf("calls %v", f.calls)
	}
	// without the flag the snapshots stay
	f.calls = nil
	if err := m.DeleteDevice(ctx, "pc2", false, "pc2"); err != nil || f.has("snapshot delete") {
		t.Fatal(err, f.calls)
	}
	// a hostile id from the list is refused before a command is built
	_, _ = m.CreateDevice(ctx, "pc3", "")
	f.list = "[" + snapJSON("pc3", "--all", 1_799_900_000, 1, false) + "]"
	if err := m.DeleteDevice(ctx, "pc3", true, "pc3"); err == nil || f.has("--all --delete") {
		t.Fatal(err, f.calls)
	}
}

func TestOverviewStatesAndStatusFile(t *testing.T) {
	m, f, events := newMgr(t, true)
	ctx := context.Background()
	_ = m.Init(ctx)
	now := m.Now().Unix()
	for _, n := range []string{"fresh", "old", "new", "none"} {
		_, _ = m.CreateDevice(ctx, n, "")
	}
	// "none" was created long ago and never saved anything; "new" just now
	st, _ := m.loadState()
	for i := range st.Devices {
		if st.Devices[i].Name == "none" {
			st.Devices[i].Created = now - 10*86400
		}
	}
	_ = m.saveState(st)
	f.list = "[" + strings.Join([]string{
		snapJSON("fresh", "1111111111111111", now-3600, 100, false),
		snapJSON("old", "2222222222222222", now-5*86400, 50, false),
		snapJSON("old", "3333333333333333", now-9*86400, 40, false),
		snapJSON("new", "4444444444444444", now-60, 7, true), // incomplete: does not count
	}, ",") + "]"
	o := m.Overview(ctx, true)
	by := map[string]model.ClientBackupDevice{}
	for _, d := range o.Devices {
		by[d.Name] = d
	}
	if by["fresh"].State != "ok" || by["old"].State != "stale" || by["new"].State != "never" || by["none"].State != "stale" {
		t.Fatalf("%+v", by)
	}
	if by["old"].AgeDays != 5 || by["old"].Snapshots != 2 || by["old"].Size != 50 || by["fresh"].Size != 100 || by["new"].LastSnapshot != 0 {
		t.Fatalf("%+v", by)
	}
	if o.Stale != 2 || !o.RepoReady || o.Retention.Daily != 14 {
		t.Fatalf("%+v", o)
	}
	if err := m.Check(ctx); err != nil {
		t.Fatal(err)
	}
	if len(*events) != 2 {
		t.Fatalf("events %v", *events)
	}
	_ = m.Check(ctx) // no repeated events
	if len(*events) != 2 {
		t.Fatalf("events %v", *events)
	}
	b, err := os.ReadFile(m.Cfg.StatusFile)
	if err != nil {
		t.Fatal(err)
	}
	var s Status
	if json.Unmarshal(b, &s) != nil || s.StaleCount != 2 || len(s.Devices) != 4 || s.StaleDays != 3 {
		t.Fatalf("%s", b)
	}
	// recovery
	f.list = "[" + snapJSON("old", "5555555555555555", now-60, 50, false) + "," + snapJSON("none", "6666666666666666", now-60, 1, false) + "]"
	m.invalidate()
	_ = m.Check(ctx)
	if len(*events) != 4 || !strings.HasPrefix((*events)[2], "client_backup.recovered") {
		t.Fatalf("events %v", *events)
	}
}

func TestServerAndFingerprint(t *testing.T) {
	m, f, _ := newMgr(t, true)
	ctx := context.Background()
	if err := m.ServerStart(ctx); err == nil {
		t.Fatal("start without repository")
	}
	_ = m.Init(ctx)
	if m.Fingerprint() != "" {
		t.Fatal("fingerprint before certificate")
	}
	if err := m.ServerStart(ctx); err != nil || !f.has("systemctl start "+Unit) {
		t.Fatal(err, f.calls)
	}
	env, _ := os.ReadFile(m.Cfg.EnvFile)
	if !strings.Contains(string(env), "CB_ADDRESS=0.0.0.0:51515\n") {
		t.Fatalf("%s", env)
	}
	if o := m.Overview(ctx, true); !o.Server.Running || o.Server.URL != "https://nas.local:51515" {
		t.Fatalf("%+v", o.Server)
	}
	// certificate written by Kopia on its first start
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, _ := x509.CreateCertificate(rand.Reader, &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "kopia"},
		NotBefore: time.Now(), NotAfter: time.Now().Add(time.Hour)}, &x509.Certificate{}, &key.PublicKey, key)
	_ = os.WriteFile(m.path(certFile), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600)
	sum := sha256.Sum256(der)
	if m.Fingerprint() != hex.EncodeToString(sum[:]) {
		t.Fatal("fingerprint")
	}
	if err := m.ServerStop(ctx); err != nil || !f.has("systemctl stop "+Unit) {
		t.Fatal(err)
	}
	f.fail["systemctl start"] = "unit not found"
	if err := m.ServerStart(ctx); err == nil {
		t.Fatal("start failure")
	}
}

func TestRetention(t *testing.T) {
	m, f, _ := newMgr(t, true)
	ctx := context.Background()
	_ = m.Init(ctx)
	for _, r := range []model.ClientRetention{{Daily: 0, Weekly: 8, Monthly: 12}, {Daily: 14, Weekly: -1, Monthly: 12}, {Daily: 14, Weekly: 8, Monthly: 241}, {Daily: 3651}} {
		if err := m.SetRetention(ctx, r); err == nil {
			t.Errorf("%+v accepted", r)
		}
	}
	if err := m.SetRetention(ctx, model.ClientRetention{Daily: 30, Weekly: 4, Monthly: 6}); err != nil || !f.has("--keep-daily=30 --keep-weekly=4 --keep-monthly=6") {
		t.Fatal(err, f.calls)
	}
	if o := m.Overview(ctx, true); o.Retention.Daily != 30 {
		t.Fatalf("%+v", o.Retention)
	}
}

func TestSetupScripts(t *testing.T) {
	m, _, _ := newMgr(t, true)
	ctx := context.Background()
	_ = m.Init(ctx)
	_, _ = m.CreateDevice(ctx, "laptop-anna", "windows")
	if _, err := m.Setup(ctx, "laptop-anna", "windows"); err == nil {
		t.Fatal("setup without certificate")
	}
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, _ := x509.CreateCertificate(rand.Reader, &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now(), NotAfter: time.Now().Add(time.Hour)}, &x509.Certificate{}, &key.PublicKey, key)
	_ = os.WriteFile(m.path(certFile), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600)
	fp := m.Fingerprint()
	if _, err := m.Setup(ctx, "nope", "linux"); err == nil {
		t.Fatal("unknown device")
	}
	if _, err := m.Setup(ctx, "laptop-anna", "amiga"); err == nil {
		t.Fatal("unknown system")
	}
	want := map[string][]string{
		"windows": {"Register-ScheduledTask", "-Daily -At", "repository connect server --url $Url --server-cert-fingerprint $Fingerprint", "-AsSecureString"},
		"macos":   {"launchctl bootstrap", "StartCalendarInterval", "repository connect server --url \"$URL\" --server-cert-fingerprint \"$FINGERPRINT\"", "read -r -s"},
		"linux":   {"systemctl --user enable --now ananas-pc-backup.timer", "OnCalendar=", "repository connect server --url \"$URL\" --server-cert-fingerprint \"$FINGERPRINT\"", "read -r -s"},
	}
	for osName, subs := range want {
		s, err := m.Setup(ctx, "laptop-anna", osName)
		if err != nil {
			t.Fatal(err)
		}
		if s.Fingerprint != fp || s.URL != "https://nas.local:51515" || !strings.Contains(s.Script, fp) || !strings.Contains(s.Script, "laptop-anna") {
			t.Fatalf("%s: %+v", osName, s)
		}
		for _, sub := range subs {
			if !strings.Contains(s.Script, sub) {
				t.Errorf("%s: %q missing", osName, sub)
			}
		}
		if strings.Contains(s.Script, "@NAME@") || strings.Contains(s.Script, "@URL@") || strings.Contains(s.Script, "@FP@") || strings.Contains(s.Script, "@HOST@") {
			t.Errorf("%s: placeholder left", osName)
		}
		// the password is never part of the URL, and no password is embedded
		if strings.Contains(s.Script, "https://laptop-anna:") || strings.Contains(strings.ToLower(s.Script), "--password") || strings.Contains(strings.ToLower(s.Script), "--user-password") {
			t.Errorf("%s: password handling", osName)
		}
		if osName != "windows" && !strings.HasPrefix(s.Script, "#!/bin/bash") {
			t.Errorf("%s: shebang", osName)
		}
	}
}

func TestValidators(t *testing.T) {
	for _, ok := range []string{"a", "pc1", "laptop-anna", "a1-b2-c3"} {
		if !ValidDevice(ok) {
			t.Errorf("%q", ok)
		}
	}
	if !ValidOS("") || !ValidOS("macos") || ValidOS("dos") {
		t.Error("ValidOS")
	}
	if p := NewPassword(24); len(p) != 24 || p == NewPassword(24) {
		t.Error("NewPassword")
	}
}
