package cloudbackup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"nasportal/internal/config"
	"nasportal/internal/model"
)

const secret = "SECRETKEY-abcdef0123456789"

type fake struct {
	mu    sync.Mutex
	calls []string
	envs  [][]string
	out   map[string]string // verb -> stdout
	fail  map[string]error  // verb -> error
}

func (f *fake) run(_ context.Context, env []string, name string, args ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, name+" "+strings.Join(args, " "))
	f.envs = append(f.envs, env)
	verb := ""
	if len(args) > 0 {
		verb = args[0]
	}
	if e := f.fail[verb]; e != nil {
		return "", e
	}
	return f.out[verb], nil
}

func setup(t *testing.T) (*Manager, *fake, string) {
	dir := t.TempDir()
	cfg := config.Defaults().Backup.Cloud
	cfg.Enabled = true
	cfg.Script = filepath.Join(dir, "ananas-cloud-backup")
	cfg.EnvFile = filepath.Join(dir, "cloud-backup.env")
	cfg.KopiaDir, cfg.LibDir, cfg.UnitDir = filepath.Join(dir, "kopia"), filepath.Join(dir, "lib"), filepath.Join(dir, "units")
	cfg.SourceRoots = []string{filepath.Join(dir, "volume1")}
	for _, d := range []string{"lib", "units", "kopia/cloud", "volume1/docs", "volume1/photos", "volume1/Backup-Remote", "volume1/.hidden", "volume1/clients-backup"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(cfg.Script, []byte("#!/bin/sh\n"), 0o755)
	f := &fake{out: map[string]string{}, fail: map[string]error{}}
	return &Manager{Cfg: cfg, Run: f.run, LookPath: func(string) (string, error) { return "/usr/bin/kopia", nil }}, f, dir
}

func b2(dir string) model.CloudBackupSettings {
	return model.CloudBackupSettings{Provider: "b2", Region: "us-west-004", Bucket: "nas-backup", Prefix: "ananas",
		Sources: []string{filepath.Join(dir, "volume1/docs")}}
}

var creds = model.CloudBackupCredentials{AccessKey: "KEYID0001", SecretKey: secret}

func TestNormalize(t *testing.T) {
	m, _, dir := setup(t)
	s, err := m.Normalize(b2(dir), true)
	if err != nil {
		t.Fatal(err)
	}
	if s.Endpoint != "s3.us-west-004.backblazeb2.com" || s.Prefix != "ananas/" || s.Day != "sun" || s.Time != "03:00" || s.ThrottleMbit != 20 || s.Label != "Backblaze B2 nas-backup" {
		t.Fatalf("%+v", s)
	}
	w := model.CloudBackupSettings{Provider: "wasabi", Region: "eu-central-1", Bucket: "bkt-1"}
	if s, err = m.Normalize(w, false); err != nil || s.Endpoint != "s3.eu-central-1.wasabisys.com" {
		t.Fatalf("wasabi %+v %v", s, err)
	}
	bad := map[string]func(*model.CloudBackupSettings){
		"http endpoint":          func(s *model.CloudBackupSettings) { s.Endpoint = "http://s3.example.org" },
		"http endpoint (upper)":  func(s *model.CloudBackupSettings) { s.Endpoint = "HTTP://s3.example.org" },
		"endpoint with a path":   func(s *model.CloudBackupSettings) { s.Endpoint = "https://s3.example.org/x" },
		"endpoint with a space":  func(s *model.CloudBackupSettings) { s.Endpoint = "s3.example.org evil" },
		"endpoint with an @":     func(s *model.CloudBackupSettings) { s.Endpoint = "user@s3.example.org" },
		"bucket upper case":      func(s *model.CloudBackupSettings) { s.Bucket = "MyBucket" },
		"bucket slash":           func(s *model.CloudBackupSettings) { s.Bucket = "a/b" },
		"bucket too short":       func(s *model.CloudBackupSettings) { s.Bucket = "ab" },
		"bucket dots":            func(s *model.CloudBackupSettings) { s.Bucket = "a..b" },
		"prefix ..":              func(s *model.CloudBackupSettings) { s.Prefix = "../x" },
		"prefix //":              func(s *model.CloudBackupSettings) { s.Prefix = "a//b" },
		"prefix quote":           func(s *model.CloudBackupSettings) { s.Prefix = "a'b" },
		"prefix newline":         func(s *model.CloudBackupSettings) { s.Prefix = "a\nb" },
		"prefix leading slash":   func(s *model.CloudBackupSettings) { s.Prefix = "/a" },
		"region":                 func(s *model.CloudBackupSettings) { s.Region = "us.west" },
		"unknown provider":       func(s *model.CloudBackupSettings) { s.Provider = "ftp" },
		"no sources":             func(s *model.CloudBackupSettings) { s.Sources = nil },
		"source outside roots":   func(s *model.CloudBackupSettings) { s.Sources = []string{"/etc"} },
		"source with ..":         func(s *model.CloudBackupSettings) { s.Sources = []string{dir + "/volume1/../kopia"} },
		"source missing":         func(s *model.CloudBackupSettings) { s.Sources = []string{dir + "/volume1/nothing"} },
		"source twice":           func(s *model.CloudBackupSettings) { s.Sources = append(s.Sources, s.Sources[0]) },
		"weekday":                func(s *model.CloudBackupSettings) { s.Day = "someday" },
		"time":                   func(s *model.CloudBackupSettings) { s.Time = "25:00" },
		"throttle too high":      func(s *model.CloudBackupSettings) { s.ThrottleMbit = 100000 },
		"throttle negative":      func(s *model.CloudBackupSettings) { s.ThrottleMbit = -1 },
		"b2 without region":      func(s *model.CloudBackupSettings) { s.Region = "" },
		"minio without endpoint": func(s *model.CloudBackupSettings) { s.Provider, s.Region = "minio", "" },
	}
	for name, mut := range bad {
		s := b2(dir)
		mut(&s)
		if _, err := m.Normalize(s, true); err == nil || model.KindOf(err) != model.KindInvalid {
			t.Errorf("%s: accepted (err=%v)", name, err)
		}
	}
	for _, s := range []model.CloudBackupSettings{
		{Provider: "sftp", Endpoint: "backup.example.org:2222", User: "u1", Path: "/kopia"},
		{Provider: "rclone", Remote: "gdrive:ananas"},
	} {
		if _, err := m.Normalize(s, false); err != nil {
			t.Errorf("%+v: %v", s, err)
		}
	}
	for _, s := range []model.CloudBackupSettings{
		{Provider: "sftp", Endpoint: "h.example.org", User: "root;x", Path: "/k"},
		{Provider: "sftp", Endpoint: "h.example.org", User: "u", Path: "/k/../.."},
		{Provider: "rclone", Remote: "x;rm -rf /"},
		{Provider: "rclone", Remote: "nocolon"},
	} {
		if _, err := m.Normalize(s, false); err == nil {
			t.Errorf("%+v accepted", s)
		}
	}
}

func TestCheckCreds(t *testing.T) {
	s := model.CloudBackupSettings{Provider: "b2"}
	if _, err := checkCreds(s, model.CloudBackupCredentials{AccessKey: "KEYID0001"}); err == nil {
		t.Error("missing secret accepted")
	}
	if _, err := checkCreds(s, model.CloudBackupCredentials{AccessKey: "KEY ID", SecretKey: secret}); err == nil {
		t.Error("space in key accepted")
	}
	if _, err := checkCreds(s, model.CloudBackupCredentials{AccessKey: "KEYID0001", SecretKey: secret, RepoPassword: "a\nb"}); err == nil {
		t.Error("newline in password accepted")
	}
	if _, err := checkCreds(model.CloudBackupSettings{Provider: "sftp"}, model.CloudBackupCredentials{}); err == nil {
		t.Error("sftp without host key accepted")
	}
	c, err := checkCreds(model.CloudBackupSettings{Provider: "sftp"}, model.CloudBackupCredentials{AccessKey: "x", HostKey: "ssh-ed25519 AAAAC3Nz\n\nssh-rsa AAAAB3"})
	if err != nil || c.AccessKey != "" || strings.Count(c.HostKey, "\n") != 1 {
		t.Errorf("sftp: %+v %v", c, err)
	}
	if _, err := checkCreds(model.CloudBackupSettings{Provider: "sftp"}, model.CloudBackupCredentials{HostKey: "ssh-ed25519 AAAA;rm"}); err == nil {
		t.Error("bad host key accepted")
	}
}

func TestDisabledRefuses(t *testing.T) {
	m, f, dir := setup(t)
	m.Cfg.Enabled = false
	if _, err := m.Test(context.Background(), b2(dir), creds); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("test: %v", err)
	}
	if _, err := m.Setup(context.Background(), b2(dir), creds, ""); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("setup: %v", err)
	}
	if err := m.Disable(context.Background(), false); err == nil {
		t.Error("disable ran")
	}
	if err := m.RunNow(context.Background()); err == nil {
		t.Error("run ran")
	}
	if _, err := m.Sizes(context.Background(), []string{dir + "/volume1/docs"}); err == nil {
		t.Error("sizes ran")
	}
	if len(f.calls) != 0 {
		t.Errorf("program started while off: %v", f.calls)
	}
	if o := m.Overview(context.Background()); o.Enabled || o.Configured || len(o.Candidates) != 0 {
		t.Errorf("overview while off: %+v", o)
	}
}

func TestTestSendsSecretsOnlyInTheEnvironment(t *testing.T) {
	m, f, dir := setup(t)
	f.out["test"] = "RESULT=new\nDETAIL=repository not initialized " + secret + "\n"
	r, err := m.Test(context.Background(), b2(dir), creds)
	if err != nil {
		t.Fatal(err)
	}
	if r.Result != "new" || strings.Contains(r.Detail, secret) || !strings.Contains(r.Detail, "***") || r.Endpoint != "s3.us-west-004.backblazeb2.com" {
		t.Fatalf("%+v", r)
	}
	if len(f.calls) != 1 || strings.Contains(f.calls[0], secret) || !strings.HasSuffix(f.calls[0], " test") {
		t.Fatalf("calls %v", f.calls)
	}
	env := strings.Join(f.envs[0], "\n")
	for _, want := range []string{"AWS_SECRET_ACCESS_KEY=" + secret, "AWS_ACCESS_KEY_ID=KEYID0001", "CLOUD_BUCKET=nas-backup", "CLOUD_PREFIX=ananas/"} {
		if !strings.Contains(env, want) {
			t.Errorf("env lacks %s", want)
		}
	}
	// an unknown class becomes "other"; the public key of an SFTP target is passed on
	f.out["test"] = "RESULT=banana\nPUBLIC_KEY=ssh-ed25519 AAAA\n"
	r, _ = m.Test(context.Background(), b2(dir), creds)
	if r.Result != "other" || r.PublicKey != "ssh-ed25519 AAAA" {
		t.Fatalf("%+v", r)
	}
	// a script that fails is reported as a result, not as a crash, and without secrets
	f.fail["test"] = &ExitError{Code: 1, Msg: "boom " + secret}
	r, err = m.Test(context.Background(), b2(dir), creds)
	if err != nil || r.Result != "other" || strings.Contains(r.Detail, secret) {
		t.Fatalf("%+v %v", r, err)
	}
	// invalid input never reaches the script
	n := len(f.calls)
	bad := b2(dir)
	bad.Endpoint = "http://x.example.org"
	if _, err := m.Test(context.Background(), bad, creds); model.KindOf(err) != model.KindInvalid || len(f.calls) != n {
		t.Fatalf("http endpoint: %v", err)
	}
}

func TestSetup(t *testing.T) {
	m, f, dir := setup(t)
	f.out["setup"] = "STATE=created\nREPO_PASSWORD=generated-pass\n"
	r, err := m.Setup(context.Background(), b2(dir), creds, "")
	if err != nil || r.State != "created" || r.RepoPassword != "generated-pass" || r.Job != "cloud" {
		t.Fatalf("%+v %v", r, err)
	}
	env := strings.Join(f.envs[0], "\n")
	for _, want := range []string{"CLOUD_MODE=auto", "CLOUD_DAY=sun", "CLOUD_TIME=03:00", "CLOUD_THROTTLE_MBIT=20", "CLOUD_SOURCES=" + dir + "/volume1/docs"} {
		if !strings.Contains(env, want) {
			t.Errorf("env lacks %s", want)
		}
	}
	if strings.Contains(f.calls[0], secret) {
		t.Error("secret in the arguments")
	}
	if _, err := m.Setup(context.Background(), b2(dir), creds, "bogus"); model.KindOf(err) != model.KindInvalid {
		t.Errorf("mode: %v", err)
	}
	f.out["setup"] = "nothing useful\n"
	if _, err := m.Setup(context.Background(), b2(dir), creds, "connect"); err == nil {
		t.Error("answer without state accepted")
	}
	// exit codes of the script
	for code, kind := range map[int]model.Kind{2: model.KindInvalid, 3: model.KindConflict, 5: model.KindConflict, 6: model.KindConflict, 1: model.KindInternal} {
		f.fail["setup"] = &ExitError{Code: code, Msg: "ananas-cloud-backup: x " + secret}
		_, err := m.Setup(context.Background(), b2(dir), creds, "")
		if model.KindOf(err) != kind || strings.Contains(err.Error(), secret) {
			t.Errorf("exit %d: %v (%s)", code, err, model.KindOf(err))
		}
	}
	f.fail["setup"] = errors.New("fork/exec: permission denied")
	if _, err := m.Setup(context.Background(), b2(dir), creds, ""); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("not executable: %v", err)
	}
}

func TestDisableRunAndSizes(t *testing.T) {
	m, f, dir := setup(t)
	if err := m.Disable(context.Background(), true); err != nil || f.calls[0] != m.Cfg.Script+" disable forget" {
		t.Fatalf("%v %v", err, f.calls)
	}
	if err := m.RunNow(context.Background()); model.KindOf(err) != model.KindNotFound {
		t.Errorf("run before setup: %v", err)
	}
	_ = os.WriteFile(filepath.Join(m.Cfg.UnitDir, "kopia-cloud.service"), []byte("[Unit]\n"), 0o644)
	if err := m.RunNow(context.Background()); err != nil || f.calls[len(f.calls)-1] != "systemctl start --no-block kopia-cloud.service" {
		t.Errorf("run: %v %v", err, f.calls)
	}
	f.out["-sbx"] = "123456\t" + dir + "/volume1/docs\n"
	sz, err := m.Sizes(context.Background(), []string{dir + "/volume1/docs"})
	if err != nil || len(sz) != 1 || sz[0].Bytes != 123456 || !sz[0].Known {
		t.Fatalf("%+v %v", sz, err)
	}
	if _, err := m.Sizes(context.Background(), []string{"/etc"}); err == nil {
		t.Error("size of a folder outside the roots")
	}
	f.fail["-sbx"] = errors.New("timed out")
	f.out["-sbx"] = ""
	if sz, _ = m.Sizes(context.Background(), []string{dir + "/volume1/docs"}); sz[0].Known {
		t.Errorf("unknown size reported as known: %+v", sz)
	}
}

func TestOverview(t *testing.T) {
	m, _, dir := setup(t)
	o := m.Overview(context.Background())
	if !o.Enabled || !o.ScriptFound || !o.KopiaFound || o.Configured || o.CredentialsStored || o.Settings != nil {
		t.Fatalf("%+v", o)
	}
	want := []string{dir + "/volume1/docs", dir + "/volume1/photos"}
	if strings.Join(o.Candidates, ",") != strings.Join(want, ",") {
		t.Errorf("candidates %v (other sites' repositories and hidden folders must not be offered)", o.Candidates)
	}
	_ = os.WriteFile(filepath.Join(m.Cfg.UnitDir, "kopia-cloud.service"), nil, 0o644)
	_ = os.WriteFile(m.Cfg.EnvFile, []byte("AWS_SECRET_ACCESS_KEY="+secret+"\n"), 0o600)
	_ = os.WriteFile(filepath.Join(m.Cfg.KopiaDir, "cloud", "passwort"), []byte("pw"), 0o600)
	_ = os.WriteFile(filepath.Join(m.Cfg.LibDir, "cloud.target.json"), []byte(`{"provider":"b2","bucket":"nas-backup","sources":["/volume1/docs"],"day":"sun","time":"03:00","throttle_mbit":20}`), 0o644)
	_ = os.WriteFile(filepath.Join(m.Cfg.LibDir, "cloud.sizes"), []byte("/volume1/docs\t5000\t12\t1700000000\n"), 0o644)
	_ = os.WriteFile(filepath.Join(m.Cfg.LibDir, "cloud.runs"), []byte(`{"start":1,"ende":2,"rc":1}`+"\n"+`{"start":10,"ende":20,"rc":0}`+"\n"), 0o644)
	_ = os.WriteFile(filepath.Join(m.Cfg.LibDir, "cloud.paused"), []byte("1"), 0o644)
	o = m.Overview(context.Background())
	if !o.Configured || !o.CredentialsStored || !o.PasswordStored || !o.Paused || o.Settings == nil || o.Settings.Bucket != "nas-backup" ||
		len(o.Sizes) != 1 || o.Sizes[0].Bytes != 5000 || o.Sizes[0].Files != 12 || o.LastRun == nil || !o.LastRun.OK || o.LastRun.End != 20 {
		t.Fatalf("%+v", o)
	}
}
