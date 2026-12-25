package cloudsync

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

var update = flag.Bool("update", false, "rewrite the golden files")

// Secrets that must never show up anywhere but in rclone.conf.
const (
	secS3Key    = "AKIAIOSFODNN7EXAMPLE"
	secS3Secret = "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"
	secB2Key    = "K001abcdefSECRETapplicationkey0123456789"
	secDavPass  = "correct horse battery staple"
	secTokenAT  = "ya29.a0AfH6SMBsecretaccesstoken0123456789"
	secTokenRT  = "1//0gSECRETrefreshtoken0123456789abcdef"
	secPEMBody  = "b3BlbnNzaC1rZXktdjEAAAAABG5vbmUAAAAEbm9uZQAAAAAAAAABAAAAMwAAAAtzc2gtZWQyNTUxOQAAACDsecretkeybody"
)

var allSecrets = []string{secS3Key, secS3Secret, secB2Key, secDavPass, secTokenAT, secTokenRT, secPEMBody}

const secToken = `{"access_token":"` + secTokenAT + `","token_type":"Bearer","refresh_token":"` + secTokenRT + `","expiry":"2026-12-03T12:00:00.123456789+01:00"}`
const secPEM = "-----BEGIN OPENSSH PRIVATE KEY-----\n" + secPEMBody + "\n-----END OPENSSH PRIVATE KEY-----\n"

type call struct {
	Name  string
	Args  []string
	Stdin string
}

type fixture struct {
	t     *testing.T
	root  string
	svc   *Service
	mu    sync.Mutex
	calls []call
	// lsd: the answer of `rclone lsd`
	lsdOut string
	lsdErr error
	now    time.Time
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	root := t.TempDir()
	for _, d := range []string{"volume1/Fotos/2024", "volume1/Fotos/Urlaub", "volume1/Dokumente/Rechnungen", "volume1/_vm", "volume1/docker", "volume1/homes/anna",
		"volume1/.ananas", "volume1/Meine Musik", "etc/ananas", "etc/systemd/system", "usr/bin", "state", "outside", "proc"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(filepath.Join(root, "usr/bin/rclone"), []byte("#!/bin/sh\n"), 0o755)
	f := &fixture{t: t, root: root, now: time.Date(2026, 12, 3, 14, 0, 0, 0, time.Local)}
	f.svc = &Service{Root: root, StateDir: filepath.Join(root, "state"), Volume: "/volume1", RAMMB: func() int { return 4096 },
		StatusFile: filepath.Join(root, "run-status.json"), ConfigPath: "/etc/nasportal/config.toml", Now: func() time.Time { return f.now },
		Shares: func() ([]ShareDef, error) {
			return []ShareDef{{Name: "Fotos", Path: "/volume1/Fotos"}, {Name: "Dokumente", Path: "/volume1/Dokumente"}, {Name: "Musik", Path: "/volume1/Meine Musik"},
				{Name: "VMs", Path: "/volume1/_vm"}, {Name: "docker", Path: "/volume1/docker"}, {Name: "Privat", Path: "/volume1/.ananas"},
				{Name: "homes", Path: "/volume1/homes"}, {Name: "Raus", Path: "/volume1/Fotos/escape"}, {Name: "Volume", Path: "/volume1"}}, nil
		}}
	f.svc.Run = f.run
	return f
}

func (f *fixture) run(_ context.Context, stdin, name string, args ...string) (string, error) {
	f.mu.Lock()
	f.calls = append(f.calls, call{name, append([]string{}, args...), stdin})
	f.mu.Unlock()
	if name == RcloneBin && len(args) > 0 {
		switch args[0] {
		case "obscure":
			h := sha256.Sum256([]byte(stdin))
			return "OBS" + hex.EncodeToString(h[:6]), nil
		case "lsd":
			return f.lsdOut, f.lsdErr
		case "version":
			return "rclone v1.60.1\n- os/version: debian 13", nil
		}
	}
	return "", nil
}

func (f *fixture) called(name string, argPrefix ...string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if c.Name == name && len(c.Args) >= len(argPrefix) && reflect.DeepEqual(c.Args[:len(argPrefix)], argPrefix) {
			return true
		}
	}
	return false
}

// do plans a request, confirms it with its own title and runs it. It returns the emitted lines.
func (f *fixture) do(r Request) ([]string, error) {
	f.t.Helper()
	p := f.svc.Plan(context.Background(), r)
	if !p.OK {
		return nil, fmt.Errorf("blocked: %+v", p.Blockers)
	}
	_, run, err := f.svc.Prepare(context.Background(), r, p.Confirm, "tester")
	if err != nil {
		return nil, err
	}
	var out []string
	err = run(context.Background(), func(s string) { out = append(out, s) })
	return out, err
}

func (f *fixture) must(r Request) []string {
	f.t.Helper()
	out, err := f.do(r)
	if err != nil {
		f.t.Fatalf("%s: %v", r.Action, err)
	}
	return out
}

func (f *fixture) blockers(r Request) []string {
	p := f.svc.Plan(context.Background(), r)
	var out []string
	for _, b := range p.Blockers {
		out = append(out, b.Code)
	}
	return out
}

func (f *fixture) confText() string {
	b, _ := os.ReadFile(filepath.Join(f.root, ConfPath))
	return string(b)
}

func s3Input() RemoteInput {
	return RemoteInput{Name: "wasabi", Type: "s3", Create: true,
		Options:     map[string]string{"provider": "Wasabi", "endpoint": "s3.eu-central-1.wasabisys.com", "region": "eu-central-1", "bucket": "mein-bucket"},
		Credentials: map[string]string{"access_key_id": secS3Key, "secret_access_key": secS3Secret}}
}

func b2Input() RemoteInput {
	return RemoteInput{Name: "b2", Type: "b2", Create: true, Options: map[string]string{"bucket": "nas-backup"}, Credentials: map[string]string{"account": "0012345abcdef", "key": secB2Key}}
}

func davInput() RemoteInput {
	return RemoteInput{Name: "cloud", Type: "webdav", Create: true,
		Options:     map[string]string{"url": "https://cloud.example.org/remote.php/dav/files/alice/", "vendor": "nextcloud", "user": "alice"},
		Credentials: map[string]string{"pass": secDavPass}}
}

func sftpInput() RemoteInput {
	return RemoteInput{Name: "vps", Type: "sftp", Create: true,
		Options:     map[string]string{"host": "backup.example.org", "port": "2222", "user": "nas", "host_key": "backup.example.org ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIEhvc3RLZXlPZkRlbW9OQVNmb3JUaGVQb3J0YWw"},
		Credentials: map[string]string{"key_pem": secPEM}}
}

func driveInput() RemoteInput {
	return RemoteInput{Name: "gdrive", Type: "drive", Create: true, Options: map[string]string{"scope": "drive", "client_id": "123-abc.apps.googleusercontent.com"},
		Credentials: map[string]string{"token": secToken, "client_secret": "GOCSPX-clientsecret0123456789"}}
}

func saveRemote(in RemoteInput) Request { return Request{Action: ActRemoteSave, Remote: &in} }

// ---------------------------------------------------------------- tokens

func TestValidateToken(t *testing.T) {
	tests := []struct {
		name, in string
		refresh  bool
		ok       bool
	}{
		{"full", secToken, true, true},
		{"with text around", "Paste the following into your remote machine --->\n" + secToken + "\n<---End paste", true, true},
		{"pretty printed", "{\n \"access_token\": \"a\",\n \"refresh_token\": \"b\",\n \"expiry\": \"2026-12-03T12:00:00Z\"\n}", true, true},
		{"dropbox without refresh", `{"access_token":"sl.abc","token_type":"bearer","expiry":"0001-01-01T00:00:00Z"}`, false, true},
		{"no refresh for drive", `{"access_token":"a","expiry":"2026-12-03T12:00:00Z"}`, true, false},
		{"no access token", `{"refresh_token":"b"}`, false, false},
		{"empty access token", `{"access_token":"","refresh_token":"b"}`, true, false},
		{"bad expiry", `{"access_token":"a","refresh_token":"b","expiry":"tomorrow"}`, true, false},
		{"expiry not a string", `{"access_token":"a","refresh_token":"b","expiry":5}`, true, false},
		{"not json", "ya29.just-a-string", true, false},
		{"broken json", `{"access_token":"a",`, true, false},
		{"nested object", `{"access_token":"a","refresh_token":{"x":1}}`, true, false},
		{"empty", "", false, false},
	}
	for _, tt := range tests {
		got, err := ValidateToken(tt.in, tt.refresh)
		if (err == nil) != tt.ok {
			t.Errorf("%s: err=%v want ok=%v", tt.name, err, tt.ok)
		}
		if err == nil && (strings.ContainsAny(got, "\r\n") || !json_(got)) {
			t.Errorf("%s: result %q is not one compact JSON line", tt.name, got)
		}
	}
}

func json_(s string) bool { var m map[string]any; return json.Unmarshal([]byte(s), &m) == nil }

// ---------------------------------------------------------------- connections

func TestRemoteValidation(t *testing.T) {
	f := newFixture(t)
	mod := func(in RemoteInput, fn func(*RemoteInput)) Request { fn(&in); return saveRemote(in) }
	tests := []struct {
		name string
		req  Request
		want string // first blocker, "" = ok
	}{
		{"s3 ok", saveRemote(s3Input()), ""},
		{"b2 ok", saveRemote(b2Input()), ""},
		{"webdav ok", saveRemote(davInput()), ""},
		{"sftp ok", saveRemote(sftpInput()), ""},
		{"drive ok", saveRemote(driveInput()), ""},
		{"name upper", mod(b2Input(), func(i *RemoteInput) { i.Name = "B2" }), "name_invalid"},
		{"name short", mod(b2Input(), func(i *RemoteInput) { i.Name = "b" }), "name_invalid"},
		{"name with colon", mod(b2Input(), func(i *RemoteInput) { i.Name = "b2:x" }), "name_invalid"},
		{"name 33 chars", mod(b2Input(), func(i *RemoteInput) { i.Name = "a" + strings.Repeat("b", 32) }), "name_invalid"},
		{"name digit first", mod(b2Input(), func(i *RemoteInput) { i.Name = "1abc" }), "name_invalid"},
		{"type unknown", mod(b2Input(), func(i *RemoteInput) { i.Type = "ftp" }), "type_unknown"},
		{"s3 no secret", mod(s3Input(), func(i *RemoteInput) { delete(i.Credentials, "secret_access_key") }), "field_required"},
		{"s3 other without endpoint", mod(s3Input(), func(i *RemoteInput) { i.Options["provider"] = "Minio"; delete(i.Options, "endpoint") }), "endpoint_needed"},
		{"s3 http endpoint", mod(s3Input(), func(i *RemoteInput) { i.Options["endpoint"] = "http://minio.local:9000" }), "field_invalid"},
		{"s3 endpoint with path", mod(s3Input(), func(i *RemoteInput) { i.Options["endpoint"] = "s3.example.org/evil path" }), "field_invalid"},
		{"s3 bad provider", mod(s3Input(), func(i *RemoteInput) { i.Options["provider"] = "Evil" }), "field_invalid"},
		{"s3 key with space", mod(s3Input(), func(i *RemoteInput) { i.Credentials["access_key_id"] = "AK IA" }), "field_invalid"},
		{"s3 bad bucket", mod(s3Input(), func(i *RemoteInput) { i.Options["bucket"] = "../x" }), "field_invalid"},
		{"s3 secret in options", mod(s3Input(), func(i *RemoteInput) { i.Options["secret_access_key"] = "x" }), "field_unknown"},
		{"s3 unknown option", mod(s3Input(), func(i *RemoteInput) { i.Options["foo"] = "x" }), "field_unknown"},
		{"b2 no account", mod(b2Input(), func(i *RemoteInput) { delete(i.Credentials, "account") }), "field_required"},
		{"webdav http", mod(davInput(), func(i *RemoteInput) { i.Options["url"] = "http://cloud.example.org/dav" }), "field_invalid"},
		{"webdav url userinfo", mod(davInput(), func(i *RemoteInput) { i.Options["url"] = "https://u:p@cloud.example.org/dav" }), "field_invalid"},
		{"webdav no user", mod(davInput(), func(i *RemoteInput) { delete(i.Options, "user") }), "field_required"},
		{"webdav no pass", mod(davInput(), func(i *RemoteInput) { delete(i.Credentials, "pass") }), "field_required"},
		{"webdav bad vendor", mod(davInput(), func(i *RemoteInput) { i.Options["vendor"] = "x" }), "field_invalid"},
		{"webdav newline in password", mod(davInput(), func(i *RemoteInput) { i.Credentials["pass"] = "a\nb" }), "field_invalid"},
		{"sftp without auth", mod(sftpInput(), func(i *RemoteInput) { delete(i.Credentials, "key_pem") }), "sftp_auth_needed"},
		{"sftp password only", mod(sftpInput(), func(i *RemoteInput) { delete(i.Credentials, "key_pem"); i.Credentials["pass"] = "pw" }), ""},
		{"sftp port 0", mod(sftpInput(), func(i *RemoteInput) { i.Options["port"] = "0" }), "field_invalid"},
		{"sftp port 70000", mod(sftpInput(), func(i *RemoteInput) { i.Options["port"] = "70000" }), "field_invalid"},
		{"sftp host with slash", mod(sftpInput(), func(i *RemoteInput) { i.Options["host"] = "a/b" }), "field_invalid"},
		{"sftp bad pem", mod(sftpInput(), func(i *RemoteInput) { i.Credentials["key_pem"] = "not a key" }), "field_invalid"},
		{"sftp bad host key", mod(sftpInput(), func(i *RemoteInput) { i.Options["host_key"] = "ssh-rsa AAAA" }), "field_invalid"},
		{"drive no token", mod(driveInput(), func(i *RemoteInput) { delete(i.Credentials, "token") }), "field_required"},
		{"drive token without refresh", mod(driveInput(), func(i *RemoteInput) { i.Credentials["token"] = `{"access_token":"a"}` }), "field_invalid"},
		{"drive bad scope", mod(driveInput(), func(i *RemoteInput) { i.Options["scope"] = "all" }), "field_invalid"},
		{"change of missing", mod(b2Input(), func(i *RemoteInput) { i.Create = false }), "remote_missing"},
	}
	for _, tt := range tests {
		p := f.svc.Plan(context.Background(), tt.req)
		got := ""
		if len(p.Blockers) > 0 {
			got = p.Blockers[0].Code
		}
		if got != tt.want {
			t.Errorf("%s: blocker %q, want %q (%+v)", tt.name, got, tt.want, p.Blockers)
		}
		if tt.want == "" && !p.OK {
			t.Errorf("%s: plan not ok", tt.name)
		}
	}
}

func TestRemoteTypeChangeAndDuplicate(t *testing.T) {
	f := newFixture(t)
	f.must(saveRemote(b2Input()))
	if b := f.blockers(saveRemote(b2Input())); len(b) == 0 || b[0] != "remote_exists" {
		t.Errorf("create twice: %v", b)
	}
	in := s3Input()
	in.Name, in.Create = "b2", false
	if b := f.blockers(saveRemote(in)); len(b) == 0 || b[0] != "type_change" {
		t.Errorf("type change: %v", b)
	}
}

func TestConfGoldenAndNoSecretsOutside(t *testing.T) {
	f := newFixture(t)
	var emitted []string
	for _, in := range []RemoteInput{s3Input(), b2Input(), davInput(), sftpInput(), driveInput()} {
		emitted = append(emitted, f.must(saveRemote(in))...)
	}
	conf := f.confText()
	golden := filepath.Join("testdata", "rclone.conf.golden")
	if *update {
		_ = os.MkdirAll("testdata", 0o755)
		if err := os.WriteFile(golden, []byte(conf), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if conf != string(want) {
		t.Errorf("rclone.conf differs from the golden file (run with -update):\n%s", conf)
	}
	st, _ := os.Stat(filepath.Join(f.root, ConfPath))
	if st.Mode().Perm() != 0o600 {
		t.Errorf("rclone.conf mode %v", st.Mode().Perm())
	}
	// passwords go through `rclone obscure -` on stdin, never the command line, and are stored obscured
	if strings.Contains(conf, secDavPass) {
		t.Error("the WebDAV password is stored clear")
	}
	f.mu.Lock()
	obscured := 0
	for _, c := range f.calls {
		for _, a := range c.Args {
			for _, s := range allSecrets {
				if strings.Contains(a, s) {
					t.Errorf("a secret is on the command line of %s %v", c.Name, c.Args)
				}
			}
		}
		if c.Name == RcloneBin && len(c.Args) == 2 && c.Args[0] == "obscure" && c.Args[1] == "-" && c.Stdin == secDavPass {
			obscured++
		}
	}
	f.mu.Unlock()
	if obscured != 1 {
		t.Errorf("obscure calls with stdin: %d", obscured)
	}
	// nothing that leaves the helper contains a secret: status, plans, emitted lines, the status file
	var sb strings.Builder
	st2 := f.svc.Status(context.Background())
	b, _ := json.Marshal(st2)
	sb.Write(b)
	for _, in := range []RemoteInput{s3Input(), driveInput(), sftpInput()} {
		in.Create = false
		b, _ = json.Marshal(f.svc.Plan(context.Background(), saveRemote(in)))
		sb.Write(b)
	}
	sb.WriteString(strings.Join(emitted, "\n"))
	f.svc.WriteStatusFile()
	b, _ = os.ReadFile(f.svc.StatusFile)
	sb.Write(b)
	for _, s := range allSecrets {
		if strings.Contains(sb.String(), s) {
			t.Errorf("secret %q leaked into an answer", s[:6])
		}
	}
	// the view tells only that a secret exists
	for _, r := range st2.Remotes {
		if r.Name == "wasabi" {
			if !r.Has["access_key_id"] || !r.Has["secret_access_key"] || r.Options["region"] != "eu-central-1" || r.Bucket != "mein-bucket" {
				t.Errorf("wasabi view: %+v", r)
			}
			if _, ok := r.Options["access_key_id"]; ok {
				t.Error("access key id in the options")
			}
		}
		if r.Name == "gdrive" && (!r.Has["token"] || !r.Has["client_secret"] || r.Options["client_id"] == "") {
			t.Errorf("gdrive view: %+v", r)
		}
	}
}

func TestRemoteChangeKeepsSecrets(t *testing.T) {
	f := newFixture(t)
	f.must(saveRemote(s3Input()))
	in := s3Input()
	in.Create = false
	in.Credentials = nil // empty = keep
	in.Options["region"] = "eu-west-1"
	f.must(saveRemote(in))
	c := f.confText()
	if !strings.Contains(c, secS3Secret) || !strings.Contains(c, "region = eu-west-1") {
		t.Errorf("change lost a secret or the new region:\n%s", c)
	}
	// a new secret replaces the old one
	in.Credentials = map[string]string{"secret_access_key": "newSecretKey0123456789"}
	f.must(saveRemote(in))
	c = f.confText()
	if strings.Contains(c, secS3Secret) || !strings.Contains(c, "newSecretKey0123456789") {
		t.Errorf("replace:\n%s", c)
	}
}

func TestHandMadeSectionsSurvive(t *testing.T) {
	f := newFixture(t)
	hand := "# my own remotes\n[crypt1]\ntype = crypt\nremote = b2:bucket\npassword = abc\n# keep this comment\n"
	_ = os.WriteFile(filepath.Join(f.root, ConfPath), []byte(hand), 0o600)
	f.must(saveRemote(b2Input()))
	c := f.confText()
	if !strings.Contains(c, "# my own remotes\n[crypt1]\ntype = crypt\nremote = b2:bucket\npassword = abc\n# keep this comment\n") {
		t.Errorf("the hand made section changed:\n%s", c)
	}
	st := f.svc.Status(context.Background())
	var crypt *RemoteView
	for i := range st.Remotes {
		if st.Remotes[i].Name == "crypt1" {
			crypt = &st.Remotes[i]
		}
	}
	if crypt == nil || crypt.Managed || len(crypt.Options) != 0 {
		t.Errorf("crypt1 view: %+v", crypt)
	}
	b, _ := json.Marshal(st)
	if strings.Contains(string(b), "password = abc") || strings.Contains(string(b), `"abc"`) {
		t.Error("a hand made secret in the answer")
	}
}

func TestRemoteDeleteBlockedWhileUsed(t *testing.T) {
	f := newFixture(t)
	f.must(saveRemote(b2Input()))
	f.must(Request{Action: ActJobSave, Job: &JobInput{Name: "fotos", Create: true, Direction: DirUpload, Share: "Fotos", Remote: "b2", RemotePath: "nas-backup/fotos"}})
	if b := f.blockers(Request{Action: ActRemoteDelete, Name: "b2"}); len(b) == 0 || b[0] != "remote_used" {
		t.Errorf("delete of a used connection: %v", b)
	}
	f.must(Request{Action: ActJobDelete, Name: "fotos"})
	f.must(Request{Action: ActRemoteDelete, Name: "b2"})
	if strings.Contains(f.confText(), "[b2]") {
		t.Error("section still there")
	}
}

func TestSFTPHostKeyFile(t *testing.T) {
	f := newFixture(t)
	f.must(saveRemote(sftpInput()))
	b, err := os.ReadFile(filepath.Join(f.root, HostsDir, "vps"))
	if err != nil || !strings.Contains(string(b), "ssh-ed25519") {
		t.Fatalf("hosts file: %v %q", err, b)
	}
	if !strings.Contains(f.confText(), "known_hosts_file = "+HostsDir+"/vps") {
		t.Errorf("known_hosts_file missing:\n%s", f.confText())
	}
	if !strings.Contains(f.confText(), `key_pem = -----BEGIN OPENSSH PRIVATE KEY-----\n`) {
		t.Errorf("key_pem is not a single line with \\n")
	}
	f.must(Request{Action: ActRemoteDelete, Name: "vps"})
	if _, err := os.Stat(filepath.Join(f.root, HostsDir, "vps")); err == nil {
		t.Error("hosts file left behind")
	}
	// no host key: refused (anybody on the way could pose as the server)
	in := sftpInput()
	in.Name = "vps2"
	delete(in.Options, "host_key")
	p := f.svc.Plan(context.Background(), saveRemote(in))
	if p.OK || !hasCode(p.Blockers, "sftp_no_hostkey") {
		t.Errorf("without host key: %+v", p)
	}
}

func hasCode(l []Finding, code string) bool {
	for _, x := range l {
		if x.Code == code {
			return true
		}
	}
	return false
}

func TestRcloneMissing(t *testing.T) {
	f := newFixture(t)
	_ = os.Remove(filepath.Join(f.root, "usr/bin/rclone"))
	if b := f.blockers(saveRemote(davInput())); len(b) == 0 || b[0] != "rclone_missing" {
		t.Errorf("password remote without rclone: %v", b)
	}
	if b := f.blockers(saveRemote(b2Input())); len(b) != 0 {
		t.Errorf("a remote without obscured fields needs no rclone: %v", b)
	}
	st := f.svc.Status(context.Background())
	if st.Rclone.Installed || st.Rclone.Hint != "sudo apt install rclone" {
		t.Errorf("rclone info: %+v", st.Rclone)
	}
	if _, err := f.svc.Test(context.Background(), "x"); err == nil {
		t.Error("test without rclone")
	}
}

func TestTestMasksOutput(t *testing.T) {
	f := newFixture(t)
	f.must(saveRemote(s3Input()))
	f.lsdErr = fmt.Errorf("rclone failed")
	f.lsdOut = "2026/12/03 14:00:01 Failed to create file system for \"wasabi:mein-bucket\": InvalidAccessKeyId: The AWS Access Key Id you provided does not exist: " + secS3Key + "\n\tstatus code: 403\nsecret_access_key=" + secS3Secret + "\nAuthorization: AWS4-HMAC-SHA256 Credential=" + secS3Key + "/20261203/eu-central-1/s3/aws4_request"
	res, err := f.svc.Test(context.Background(), "wasabi")
	if err != nil || res.OK {
		t.Fatalf("test: %v %+v", err, res)
	}
	for _, s := range []string{secS3Key, secS3Secret, "AWS4-HMAC"} {
		if strings.Contains(res.Message, s) {
			t.Errorf("message contains %q: %s", s, res.Message)
		}
	}
	if !strings.Contains(res.Message, "InvalidAccessKeyId") {
		t.Errorf("the useful part is gone: %s", res.Message)
	}
	// the command line: lsd with the bucket from the connection, one level, a timeout
	var lsd *call
	f.mu.Lock()
	for i := range f.calls {
		if len(f.calls[i].Args) > 0 && f.calls[i].Args[0] == "lsd" {
			lsd = &f.calls[i]
		}
	}
	f.mu.Unlock()
	if lsd == nil || lsd.Args[1] != "wasabi:mein-bucket" || !contains(lsd.Args, "--max-depth") || !contains(lsd.Args, "--config") {
		t.Errorf("lsd call: %+v", lsd)
	}
	// success: folder names
	f.lsdErr, f.lsdOut = nil, "          -1 2026-11-02 08:15:22        -1 Fotos\n          -1 2026-10-17 19:03:01        12 Archiv 2024\n"
	res, _ = f.svc.Test(context.Background(), "wasabi")
	if !res.OK || !reflect.DeepEqual(res.Entries, []string{"Fotos", "Archiv 2024"}) {
		t.Errorf("success: %+v", res)
	}
	// the result is kept (without secrets) for the page
	if v := f.svc.Status(context.Background()).Remotes[0]; v.LastTest == nil || !v.LastTest.OK {
		t.Errorf("last test: %+v", v.LastTest)
	}
	if _, err := f.svc.Test(context.Background(), "nope"); err == nil {
		t.Error("unknown connection")
	}
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------- folders

func TestSourcePathRules(t *testing.T) {
	f := newFixture(t)
	f.must(saveRemote(b2Input()))
	// links: one that stays inside the share, one that leaves it, one that leaves the system
	_ = os.Symlink(filepath.Join(f.root, "volume1/Fotos/2024"), filepath.Join(f.root, "volume1/Fotos/innen"))
	_ = os.Symlink(filepath.Join(f.root, "volume1/_vm"), filepath.Join(f.root, "volume1/Fotos/zum-vm"))
	_ = os.Symlink(filepath.Join(f.root, "outside"), filepath.Join(f.root, "volume1/Fotos/draussen"))
	_ = os.Symlink("../../outside", filepath.Join(f.root, "volume1/Fotos/relativ"))
	_ = os.Symlink(filepath.Join(f.root, "volume1/_vm"), filepath.Join(f.root, "volume1/Fotos/escape"))
	_ = os.MkdirAll(filepath.Join(f.root, "volume1/Fotos/.versteckt"), 0o755)
	_ = os.MkdirAll(filepath.Join(f.root, "volume1/Fotos/mit:doppelpunkt"), 0o755)
	_ = os.WriteFile(filepath.Join(f.root, "volume1/Fotos/datei.txt"), []byte("x"), 0o644)
	tests := []struct {
		share, path, want string
	}{
		{"Fotos", "", ""},
		{"Fotos", "2024", ""},
		{"Fotos", "2024/", ""},
		{"Musik", "", ""}, // a share folder with a space
		{"Fotos", "innen", ""},
		{"Fotos", "../_vm", "path_chars"},
		{"Fotos", "2024/../../_vm", "path_chars"},
		{"Fotos", "/etc", "path_invalid"},
		{"Fotos", "a\x00b", "path_invalid"},
		{"Fotos", "2024\nBAD", "path_invalid"},
		{"Fotos", "a\\b", "path_invalid"},
		{"Fotos", "mit:doppelpunkt", "path_chars"},
		{"Fotos", "zum-vm", "link_escapes"},
		{"Fotos", "draussen", "link_escapes"},
		{"Fotos", "relativ", "link_escapes"},
		{"Fotos", "gibt-es-nicht", "folder_missing"},
		{"Fotos", "datei.txt", "not_a_folder"},
		{"Fotos", ".versteckt", "path_chars"},
		{"VMs", "", "system_folder"},
		{"docker", "", "system_folder"},
		{"Privat", "", "system_folder"},
		{"homes", "", "system_folder"},
		{"Raus", "", "system_folder"}, // the share folder is a link to _vm
		{"Volume", "", "whole_volume"},
		{"Unbekannt", "", "share_unknown"},
		{"", "", "share_missing"},
	}
	for _, tt := range tests {
		got := ""
		b := f.blockers(Request{Action: ActJobSave, Job: &JobInput{Name: "t1", Create: true, Direction: DirUpload, Share: tt.share, Path: tt.path, Remote: "b2", RemotePath: "nas-backup/x"}})
		if len(b) > 0 {
			got = b[0]
		}
		if got != tt.want {
			t.Errorf("%q + %q: %q, want %q", tt.share, tt.path, got, tt.want)
		}
	}
}

func TestRunRechecksFolder(t *testing.T) {
	f := newFixture(t)
	f.must(saveRemote(b2Input()))
	f.must(Request{Action: ActJobSave, Job: &JobInput{Name: "fotos", Create: true, Direction: DirUpload, Share: "Fotos", Path: "2024", Remote: "b2", RemotePath: "nas-backup/fotos"}})
	// the folder is replaced by a link to a system folder after the job was saved
	_ = os.RemoveAll(filepath.Join(f.root, "volume1/Fotos/2024"))
	_ = os.Symlink(filepath.Join(f.root, "volume1/_vm"), filepath.Join(f.root, "volume1/Fotos/2024"))
	if b := f.blockers(Request{Action: ActJobRun, Name: "fotos"}); len(b) == 0 {
		t.Error("a run plan for a folder that became a link")
	}
	f.svc.Stream = func(context.Context, io.Writer, string, ...string) (int, error) {
		t.Error("rclone started")
		return 0, nil
	}
	if err := f.svc.Execute(context.Background(), "fotos", "run", io.Discard); err == nil {
		t.Error("Execute ran on a link")
	}
}

// ---------------------------------------------------------------- command lines

func TestArgs(t *testing.T) {
	f := newFixture(t)
	base := Job{Name: "x", Local: "/volume1/Fotos/2024", Remote: "b2", RemotePath: "nas-backup/fotos", Bwlimit: "07:00,5M 23:00,off", Transfers: 2, Checkers: 4}
	common := []string{"--config", "/etc/ananas/rclone.conf", "--use-json-log", "--log-level", "INFO", "--stats", "15s", "--skip-links",
		"--transfers", "2", "--checkers", "4", "--bwlimit", "07:00,5M 23:00,off", "--contimeout", "30s", "--timeout", "5m",
		"--retries", "3", "--low-level-retries", "8", "--cache-dir", filepath.Join(f.svc.StateDir, "cloudsync", "cache")}
	excl := []string{"--filter", "- @eaDir/**", "--filter", "- #recycle/**", "--filter", "- .snapshots/**", "--filter", "- lost+found/**", "--filter", "- .Trash-*/**"}
	cat := func(parts ...[]string) []string {
		var out []string
		for _, p := range parts {
			out = append(out, p...)
		}
		return out
	}
	up := base
	up.Direction = DirUpload
	if got, want := f.svc.Args(up, "b2", RunOpts{}), cat([]string{"copy", "/volume1/Fotos/2024", "b2:nas-backup/fotos"}, common, excl); !reflect.DeepEqual(got, want) {
		t.Errorf("upload:\n got %q\nwant %q", got, want)
	}
	for _, a := range f.svc.Args(up, "b2", RunOpts{}) {
		if a == "--copy-links" || a == "-L" || a == "--links" || a == "--max-delete" || a == "--backup-dir" {
			t.Errorf("upload must not use %s", a)
		}
	}
	// upload with filters and limits, S3 flag
	fl := up
	fl.Include, fl.Exclude, fl.MaxSize, fl.MinAge, fl.Remote = []string{"*.jpg", "*.png"}, []string{"Thumbs.db", "tmp/**"}, "500M", "15m", "wasabi"
	got := f.svc.Args(fl, "s3", RunOpts{})
	tail := cat([]string{"--s3-no-check-bucket", "--max-size", "500M", "--min-age", "15m"}, excl,
		[]string{"--filter", "- Thumbs.db", "--filter", "- tmp/**", "--filter", "+ *.jpg", "--filter", "+ *.png", "--filter", "- **"})
	if !reflect.DeepEqual(got[len(got)-len(tail):], tail) || got[2] != "wasabi:nas-backup/fotos" {
		t.Errorf("filters:\n got %q", got)
	}
	// mirror: sync, guards, backup folder
	mi := base
	mi.Direction, mi.BackupDir = DirMirror, true
	got = f.svc.Args(mi, "b2", RunOpts{MaxDelete: 7, Date: "2026-12-03"})
	want := cat([]string{"sync", "/volume1/Fotos/2024", "b2:nas-backup/fotos"}, common, excl,
		[]string{"--delete-after", "--max-delete", "7", "--backup-dir", "b2:nas-backup/fotos-deleted/2026-12-03"})
	if !reflect.DeepEqual(got, want) {
		t.Errorf("mirror:\n got %q\nwant %q", got, want)
	}
	// mirror without backup folder
	mi.BackupDir = false
	got = f.svc.Args(mi, "b2", RunOpts{MaxDelete: 0})
	if contains(got, "--backup-dir") || !contains(got, "--max-delete") {
		t.Errorf("mirror without backup: %q", got)
	}
	// dry run: no deletes limit and no backup folder (the preview must show everything), --dry-run and DEBUG
	mi.BackupDir = true
	got = f.svc.Args(mi, "b2", RunOpts{DryRun: true, MaxDelete: 7, Date: "2026-12-03"})
	if !contains(got, "--dry-run") || contains(got, "--max-delete") || contains(got, "--backup-dir") || got[indexOf(got, "--log-level")+1] != "DEBUG" {
		t.Errorf("dry run: %q", got)
	}
	// download: cloud -> NAS, never a delete option
	dl := base
	dl.Direction = DirDownload
	got = f.svc.Args(dl, "b2", RunOpts{})
	if !reflect.DeepEqual(got[:3], []string{"copy", "b2:nas-backup/fotos", "/volume1/Fotos/2024"}) {
		t.Errorf("download: %q", got)
	}
	for _, a := range got {
		if a == "sync" || a == "--max-delete" || a == "--backup-dir" || a == "--delete-after" || a == "move" {
			t.Errorf("download must not use %s", a)
		}
	}
	// no secret-looking argument anywhere
	for _, a := range got {
		for _, s := range allSecrets {
			if strings.Contains(a, s) {
				t.Errorf("secret in %q", a)
			}
		}
	}
	// the size call that feeds --max-delete
	if sz := f.svc.SizeArgs(mi); sz[0] != "size" || sz[1] != "--json" || sz[2] != "b2:nas-backup/fotos" {
		t.Errorf("size args: %q", sz)
	}
}

func indexOf(l []string, s string) int {
	for i, x := range l {
		if x == s {
			return i
		}
	}
	return -1
}

func TestMaxDelete(t *testing.T) {
	tests := []struct {
		files    int64
		pct, abs int
		want     int
	}{
		{0, 10, 100, 0},
		{1, 10, 100, 1},
		{9, 10, 100, 1},
		{10, 10, 100, 1},
		{11, 10, 100, 2},
		{1000, 10, 100, 100},
		{1840, 10, 100, 100},
		{1840, 10, 1000, 184},
		{200, 50, 100, 100},
		{200, 5, 100, 10},
		{50, 100, 100, 50},
		{-3, 10, 100, 0},
		{500, 0, 0, 50}, // defaults for the percentage, no absolute cap
	}
	for _, tt := range tests {
		if got := MaxDelete(tt.files, tt.pct, tt.abs); got != tt.want {
			t.Errorf("MaxDelete(%d,%d,%d) = %d, want %d", tt.files, tt.pct, tt.abs, got, tt.want)
		}
	}
}

func TestBackupPath(t *testing.T) {
	tests := []struct {
		typ, path, want string
		ok              bool
	}{
		{"b2", "bucket/folder", "bucket/folder-deleted/2026-12-03", true},
		{"s3", "bucket/a/b/", "bucket/a/b-deleted/2026-12-03", true},
		{"b2", "bucket", "", false}, // would be another bucket
		{"s3", "", "", false},
		{"webdav", "NAS/Dokumente", "NAS/Dokumente-deleted/2026-12-03", true},
		{"webdav", "NAS", "NAS-deleted/2026-12-03", true},
		{"webdav", "", "", false},
		{"sftp", "/srv/backup/nas", "/srv/backup/nas-deleted/2026-12-03", true},
	}
	for _, tt := range tests {
		got, ok := BackupPath(tt.typ, tt.path, "2026-12-03")
		if got != tt.want || ok != tt.ok {
			t.Errorf("BackupPath(%s,%q) = %q,%v want %q,%v", tt.typ, tt.path, got, ok, tt.want, tt.ok)
		}
	}
}

func TestJobInputValidation(t *testing.T) {
	f := newFixture(t)
	f.must(saveRemote(b2Input()))
	f.must(saveRemote(davInput()))
	ok := JobInput{Name: "j1", Create: true, Direction: DirUpload, Share: "Fotos", Remote: "b2", RemotePath: "nas-backup/fotos"}
	mod := func(fn func(*JobInput)) Request { j := ok; fn(&j); return Request{Action: ActJobSave, Job: &j} }
	tests := []struct {
		name string
		req  Request
		want string
	}{
		{"ok", mod(func(*JobInput) {}), ""},
		{"name", mod(func(j *JobInput) { j.Name = "J1" }), "name_invalid"},
		{"direction", mod(func(j *JobInput) { j.Direction = "bisync" }), "direction_invalid"},
		{"remote unknown", mod(func(j *JobInput) { j.Remote = "nirgends" }), "remote_unknown"},
		{"remote with colon", mod(func(j *JobInput) { j.Remote = "b2:evil" }), "remote_unknown"},
		{"b2 without path", mod(func(j *JobInput) { j.RemotePath = "" }), "remote_path_needed"},
		{"path dotdot", mod(func(j *JobInput) { j.RemotePath = "bucket/../x" }), "remote_path_invalid"},
		{"path colon", mod(func(j *JobInput) { j.RemotePath = "bucket/a:b" }), "remote_path_invalid"},
		{"path newline", mod(func(j *JobInput) { j.RemotePath = "bucket/a\nb" }), "remote_path_invalid"},
		{"path backslash", mod(func(j *JobInput) { j.RemotePath = `bucket\a` }), "remote_path_invalid"},
		{"path nul", mod(func(j *JobInput) { j.RemotePath = "bucket/a\x00" }), "remote_path_invalid"},
		{"pattern ok", mod(func(j *JobInput) { j.Include = []string{"*.jpg", "{a,b}/**", "[0-9]*"} }), ""},
		{"pattern shell", mod(func(j *JobInput) { j.Exclude = []string{"$(rm -rf /)"} }), "pattern_invalid"},
		{"pattern semicolon", mod(func(j *JobInput) { j.Exclude = []string{"a;b"} }), "pattern_invalid"},
		{"pattern dotdot", mod(func(j *JobInput) { j.Exclude = []string{"../x"} }), "pattern_invalid"},
		{"pattern newline", mod(func(j *JobInput) { j.Exclude = []string{"a\n+ **"} }), "pattern_invalid"},
		{"pattern backslash", mod(func(j *JobInput) { j.Exclude = []string{`a\b`} }), "pattern_invalid"},
		{"too many patterns", mod(func(j *JobInput) {
			for i := 0; i < 21; i++ {
				j.Exclude = append(j.Exclude, fmt.Sprintf("p%d", i))
			}
		}), "pattern_invalid"},
		{"max size ok", mod(func(j *JobInput) { j.MaxSize = "2G" }), ""},
		{"max size bad", mod(func(j *JobInput) { j.MaxSize = "2 G; ls" }), "max_size_invalid"},
		{"min age ok", mod(func(j *JobInput) { j.MinAge = "15m" }), ""},
		{"min age bad", mod(func(j *JobInput) { j.MinAge = "-1" }), "min_age_invalid"},
		{"bwlimit ok", mod(func(j *JobInput) { j.Bwlimit = "08:00,2M 23:00,off" }), ""},
		{"bwlimit plain", mod(func(j *JobInput) { j.Bwlimit = "5M" }), ""},
		{"bwlimit off", mod(func(j *JobInput) { j.Bwlimit = "off" }), ""},
		{"bwlimit updown", mod(func(j *JobInput) { j.Bwlimit = "1M:500k" }), ""},
		{"bwlimit bad", mod(func(j *JobInput) { j.Bwlimit = "fast" }), "bwlimit_invalid"},
		{"bwlimit injection", mod(func(j *JobInput) { j.Bwlimit = "5M --delete-excluded" }), "bwlimit_invalid"},
		{"bwlimit time", mod(func(j *JobInput) { j.Bwlimit = "25:00,5M" }), "bwlimit_invalid"},
		{"transfers", mod(func(j *JobInput) { j.Transfers = 99 }), "parallel_invalid"},
		{"checkers", mod(func(j *JobInput) { j.Checkers = 99 }), "parallel_invalid"},
		{"schedule daily", mod(func(j *JobInput) { j.Schedule = Schedule{Kind: "daily", Time: "02:30"} }), ""},
		{"schedule weekly", mod(func(j *JobInput) { j.Schedule = Schedule{Kind: "weekly", Time: "02:30", Day: "sun"} }), ""},
		{"schedule time", mod(func(j *JobInput) { j.Schedule = Schedule{Kind: "daily", Time: "25:61"} }), "schedule_invalid"},
		{"schedule day", mod(func(j *JobInput) { j.Schedule = Schedule{Kind: "weekly", Time: "02:30", Day: "xyz"} }), "schedule_invalid"},
		{"schedule kind", mod(func(j *JobInput) { j.Schedule = Schedule{Kind: "hourly"} }), "schedule_invalid"},
		{"delete limit", mod(func(j *JobInput) { j.MaxDeletePercent = 101 }), "delete_limit_invalid"},
		{"mirror ok", mod(func(j *JobInput) { j.Direction = DirMirror }), ""},
		{"mirror into bucket root", mod(func(j *JobInput) { j.Direction, j.RemotePath = DirMirror, "nas-backup" }), "backup_dir_needs_folder"},
		{"mirror into webdav root", mod(func(j *JobInput) { j.Direction, j.Remote, j.RemotePath = DirMirror, "cloud", "" }), "mirror_needs_path"},
		{"download ok", mod(func(j *JobInput) { j.Direction = DirDownload }), ""},
	}
	for _, tt := range tests {
		b := f.blockers(tt.req)
		got := ""
		if len(b) > 0 {
			got = b[0]
		}
		if got != tt.want {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
	}
}

// ---------------------------------------------------------------- dry run duty

// fakeRclone writes believable JSON lines of a dry run.
func fakeDry(deletes int, exit int) StreamFunc {
	return func(ctx context.Context, w io.Writer, name string, args ...string) (int, error) {
		if args[0] == "size" {
			fmt.Fprintln(w, `{"count":1000,"bytes":123456789,"sizeless":0}`)
			return 0, nil
		}
		line := func(level, obj, msg string) {
			b, _ := json.Marshal(map[string]string{"level": level, "msg": msg, "object": obj, "time": "2026-12-03T14:00:01.000000+01:00"})
			fmt.Fprintf(w, "%s\n", b)
		}
		line("debug", "a/new1.jpg", "Need to transfer - File not found at Destination")
		line("notice", "a/new1.jpg", "Skipped copy as --dry-run is set (size 2.500Mi)")
		line("debug", "a/new2.jpg", "Need to transfer - File not found at Destination")
		line("notice", "a/new2.jpg", "Skipped copy as --dry-run is set (size 100)")
		line("debug", "b/changed.txt", "Sizes differ (src 10 vs dst 8)")
		line("notice", "b/changed.txt", "Skipped copy as --dry-run is set (size 10)")
		line("debug", "c/same.txt", "Size and modification time the same (differ by 0s, within tolerance 1s)")
		line("info", "c/same.txt", "Unchanged skipping")
		for i := 0; i < deletes; i++ {
			line("notice", fmt.Sprintf("old/gone%d.txt", i), "Skipped delete as --dry-run is set (size 1.000Ki)")
		}
		if exit != 0 {
			line("error", "", "Failed to sync: directory not found")
		}
		return exit, nil
	}
}

func mirrorFixture(t *testing.T) *fixture {
	f := newFixture(t)
	f.must(saveRemote(b2Input()))
	f.must(Request{Action: ActJobSave, Job: &JobInput{Name: "spiegel", Create: true, Direction: DirMirror, Share: "Fotos", Remote: "b2", RemotePath: "nas-backup/fotos"}})
	return f
}

func TestMirrorNeedsDryRunBeforeArming(t *testing.T) {
	f := mirrorFixture(t)
	// nothing runs while it is not armed
	if b := f.blockers(Request{Action: ActJobRun, Name: "spiegel"}); len(b) == 0 || b[0] != "not_armed" {
		t.Errorf("run of an unarmed mirror job: %v", b)
	}
	// arming without a dry run
	if b := f.blockers(Request{Action: ActJobArm, Name: "spiegel"}); len(b) == 0 || b[0] != "dryrun_missing" {
		t.Errorf("arm without a dry run: %v", b)
	}
	st := f.svc.Status(context.Background())
	if j := st.Jobs[0]; j.State != "disabled" || j.CanRun || j.DryFits || j.Armed {
		t.Errorf("job view: %+v", j)
	}
	// a dry run that failed does not count
	f.svc.Stream = fakeDry(0, 7)
	if err := f.svc.Execute(context.Background(), "spiegel", "dry", io.Discard); err == nil {
		t.Error("failed dry run reported ok")
	}
	if b := f.blockers(Request{Action: ActJobArm, Name: "spiegel"}); len(b) == 0 || b[0] != "dryrun_failed" {
		t.Errorf("arm after a failed dry run: %v", b)
	}
	// a good one
	f.svc.Stream = fakeDry(12, 0)
	var sink bytes.Buffer
	if err := f.svc.Execute(context.Background(), "spiegel", "dry", &sink); err != nil {
		t.Fatal(err)
	}
	d, err := f.svc.DryResult("spiegel")
	if err != nil {
		t.Fatal(err)
	}
	if d.New != 2 || d.Changed != 1 || d.Delete != 12 || d.Result != "ok" || d.DestFiles != 1000 || d.MaxDelete != 100 || d.Exceeds {
		t.Errorf("dry result: %+v", d)
	}
	if want := int64(2.5*1024*1024) + 100 + 10; d.Bytes != want {
		t.Errorf("bytes %d, want %d", d.Bytes, want)
	}
	if len(d.Files) != 15 || d.Files[0].Kind != "new" || d.Files[0].Path != "a/new1.jpg" || d.Files[2].Kind != "changed" || d.Files[3].Kind != "delete" {
		t.Errorf("files: %+v", d.Files)
	}
	// the arming confirmation carries the numbers the user was shown
	p := f.svc.Plan(context.Background(), Request{Action: ActJobArm, Name: "spiegel"})
	if !p.OK || !strings.Contains(p.Confirm, "2 new, 1 changed, 12 to delete") || !hasCode(p.Warnings, "arm_deletes") {
		t.Errorf("arm plan: %+v", p)
	}
	f.must(Request{Action: ActJobArm, Name: "spiegel"})
	if j, _ := f.svc.loadState().find("spiegel"); !j.Armed {
		t.Error("not armed")
	}
	if b := f.blockers(Request{Action: ActJobArm, Name: "spiegel"}); len(b) == 0 || b[0] != "already_armed" {
		t.Errorf("arm twice: %v", b)
	}
	if b := f.blockers(Request{Action: ActJobRun, Name: "spiegel"}); len(b) != 0 {
		t.Errorf("run of an armed job: %v", b)
	}
	// a change that alters what a run does takes the arming away; a change of speed does not
	j := JobInput{Name: "spiegel", Direction: DirMirror, Share: "Fotos", Remote: "b2", RemotePath: "nas-backup/fotos", Transfers: 4, Bwlimit: "2M"}
	f.must(Request{Action: ActJobSave, Job: &j})
	if got, _ := f.svc.loadState().find("spiegel"); !got.Armed {
		t.Error("a change of speed disarmed the job")
	}
	j.Exclude = []string{"*.tmp"}
	p = f.svc.Plan(context.Background(), Request{Action: ActJobSave, Job: &j})
	if !hasCode(p.Warnings, "disarmed_by_change") {
		t.Errorf("no warning: %+v", p.Warnings)
	}
	f.must(Request{Action: ActJobSave, Job: &j})
	if got, _ := f.svc.loadState().find("spiegel"); got.Armed {
		t.Error("still armed after a change of the filters")
	}
	// the old dry run does not fit the new job
	if b := f.blockers(Request{Action: ActJobArm, Name: "spiegel"}); len(b) == 0 || b[0] != "dryrun_stale" {
		t.Errorf("arm with a stale dry run: %v", b)
	}
	// and a dry run that is too old does not count either
	if err := f.svc.Execute(context.Background(), "spiegel", "dry", io.Discard); err != nil {
		t.Fatal(err)
	}
	f.must(Request{Action: ActJobArm, Name: "spiegel"})
	f.must(Request{Action: ActJobDisarm, Name: "spiegel"})
	f.now = f.now.Add(8 * 24 * time.Hour)
	if b := f.blockers(Request{Action: ActJobArm, Name: "spiegel"}); len(b) == 0 || b[0] != "dryrun_old" {
		t.Errorf("arm with an old dry run: %v", b)
	}
}

func TestDryRunExceedsLimitAndFileCap(t *testing.T) {
	f := mirrorFixture(t)
	f.svc.Stream = fakeDry(300, 0)
	if err := f.svc.Execute(context.Background(), "spiegel", "dry", io.Discard); err != nil {
		t.Fatal(err)
	}
	d, _ := f.svc.DryResult("spiegel")
	if d.Delete != 300 || !d.Exceeds || d.MaxDelete != 100 {
		t.Errorf("dry: %+v", d)
	}
	n := 0
	for _, x := range d.Files {
		if x.Kind == "delete" {
			n++
		}
	}
	if n != DryFilesShown {
		t.Errorf("%d delete lines kept, want %d", n, DryFilesShown)
	}
	p := f.svc.Plan(context.Background(), Request{Action: ActJobArm, Name: "spiegel"})
	if !p.OK || !hasCode(p.Warnings, "arm_exceeds") {
		t.Errorf("arm plan: %+v", p)
	}
	// the status view does not carry the file list
	if v := f.svc.Status(context.Background()).Jobs[0]; v.Dry == nil || len(v.Dry.Files) != 0 || v.Dry.Delete != 300 {
		t.Errorf("view: %+v", v.Dry)
	}
}

func TestDryRunJobDoesNotTouchTheLastRun(t *testing.T) {
	f := mirrorFixture(t)
	f.svc.Stream = fakeDry(1, 0)
	if err := f.svc.Execute(context.Background(), "spiegel", "dry", io.Discard); err != nil {
		t.Fatal(err)
	}
	if f.svc.loadLast("spiegel") != nil {
		t.Error("a dry run became the last run")
	}
	if rs := f.svc.runs("spiegel"); len(rs) != 1 || rs[0].Mode != "dry" || !strings.HasSuffix(rs[0].ID, "-dry") {
		t.Errorf("runs: %+v", rs)
	}
}

// ---------------------------------------------------------------- runs

func TestExecuteRealRunRecordsAndMasks(t *testing.T) {
	f := newFixture(t)
	f.must(saveRemote(driveInput()))
	f.must(Request{Action: ActJobSave, Job: &JobInput{Name: "gd", Create: true, Direction: DirUpload, Share: "Dokumente", Remote: "gdrive", RemotePath: "NAS"}})
	var args []string
	f.svc.Stream = func(ctx context.Context, w io.Writer, name string, a ...string) (int, error) {
		args = append([]string{name}, a...)
		line := func(level, obj, msg string) {
			b, _ := json.Marshal(map[string]string{"level": level, "msg": msg, "object": obj, "time": "2026-12-03T14:00:01.000000+01:00"})
			fmt.Fprintf(w, "%s\n", b)
		}
		line("info", "a.pdf", "Copied (new)")
		line("error", "b.pdf", "Failed to copy: corrupted on transfer: md5 hash differ \"aaa\" vs \"bbb\"")
		line("error", "", "Get \"https://www.googleapis.com/drive/v3/files\": oauth2: token expired and refresh token is not set; token: "+secTokenAT)
		fmt.Fprintf(w, "plain text with refresh_token=%s and more\n", secTokenRT)
		fmt.Fprintln(w, `{"level":"info","msg":"\nTransferred: ...","stats":{"bytes":2048,"totalBytes":4096,"transfers":3,"checks":9,"deletes":0,"errors":2,"speed":10,"elapsedTime":12.5},"time":"2026-12-03T14:00:16.000000+01:00"}`)
		return 6, nil
	}
	err := f.svc.Execute(context.Background(), "gd", "run", io.Discard)
	if err == nil {
		t.Fatal("exit 6 is not ok")
	}
	if args[0] != RcloneBin || args[1] != "copy" {
		t.Errorf("rclone call: %q", args)
	}
	last := f.svc.loadLast("gd")
	if last == nil || last.Result != "error" || last.Trigger != "schedule" || last.ExitCode != 6 || last.Bytes != 2048 || last.Transfers != 3 || last.Checks != 9 ||
		last.Errors != 2 || last.ChecksumErrors != 1 || last.MaxDelete != -1 {
		t.Errorf("record: %+v", last)
	}
	lv, err := f.svc.Log("gd", "")
	if err != nil || len(lv.Lines) == 0 || lv.Run == nil || lv.Run.ID != last.ID || len(lv.Runs) != 1 {
		t.Fatalf("log: %v %+v", err, lv)
	}
	all := strings.Join(lv.Lines, "\n") + last.LastError
	b, _ := json.Marshal(lv)
	all += string(b)
	f.svc.WriteStatusFile()
	sb, _ := os.ReadFile(f.svc.StatusFile)
	all += string(sb)
	for _, s := range allSecrets {
		if strings.Contains(all, s) {
			t.Errorf("secret %q in the log, record or status file", s[:6])
		}
	}
	if !strings.Contains(all, "Failed to copy") {
		t.Error("masking removed the useful text")
	}
	// status file for nasmelder
	var doc struct {
		Updated int64 `json:"updated"`
		Jobs    []struct {
			Name       string `json:"name"`
			LastOK     bool   `json:"last_ok"`
			LastResult string `json:"last_result"`
			LastError  string `json:"last_error"`
			Age        int64  `json:"age"`
		} `json:"jobs"`
	}
	if err := json.Unmarshal(sb, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Updated != f.now.Unix() || len(doc.Jobs) != 1 || doc.Jobs[0].Name != "gd" || doc.Jobs[0].LastOK || doc.Jobs[0].LastResult != "error" || doc.Jobs[0].LastError == "" || doc.Jobs[0].Age < 0 {
		t.Errorf("status file: %s", sb)
	}
	var raw map[string]any
	_ = json.Unmarshal(sb, &raw)
	for _, k := range []string{"updated", "jobs"} {
		if _, ok := raw[k]; !ok {
			t.Errorf("status file lacks %q", k)
		}
	}
	for _, k := range []string{"name", "last_ok", "last_result", "last_error", "age"} {
		if _, ok := raw["jobs"].([]any)[0].(map[string]any)[k]; !ok {
			t.Errorf("status file job lacks %q", k)
		}
	}
	// a good run afterwards
	f.now = f.now.Add(time.Hour)
	f.svc.Stream = func(ctx context.Context, w io.Writer, name string, a ...string) (int, error) {
		fmt.Fprintln(w, `{"level":"info","msg":"x","stats":{"bytes":1,"totalBytes":1,"transfers":1,"checks":0,"deletes":0,"errors":0},"time":"2026-12-03T15:00:16.000000+01:00"}`)
		return 0, nil
	}
	if err := f.svc.Execute(context.Background(), "gd", "run", io.Discard); err != nil {
		t.Fatal(err)
	}
	if l := f.svc.loadLast("gd"); l.Result != "ok" || l.LastError != "" {
		t.Errorf("good run: %+v", l)
	}
	sb, _ = os.ReadFile(f.svc.StatusFile)
	if !strings.Contains(string(sb), `"last_ok": true`) {
		t.Errorf("status file after a good run: %s", sb)
	}
}

func TestExecuteMirrorPassesMaxDeleteAndBackupDir(t *testing.T) {
	f := mirrorFixture(t)
	f.svc.Stream = fakeDry(3, 0)
	_ = f.svc.Execute(context.Background(), "spiegel", "dry", io.Discard)
	f.must(Request{Action: ActJobArm, Name: "spiegel"})
	var got []string
	f.svc.Stream = func(ctx context.Context, w io.Writer, name string, a ...string) (int, error) {
		if a[0] == "size" {
			fmt.Fprintln(w, `{"count":250,"bytes":1,"sizeless":0}`)
			return 0, nil
		}
		got = a
		return 0, nil
	}
	if err := f.svc.Execute(context.Background(), "spiegel", "run", io.Discard); err != nil {
		t.Fatal(err)
	}
	i := indexOf(got, "--max-delete")
	if got[0] != "sync" || i < 0 || got[i+1] != "25" {
		t.Errorf("max-delete: %q", got)
	}
	j := indexOf(got, "--backup-dir")
	if j < 0 || got[j+1] != "b2:nas-backup/fotos-deleted/"+f.now.Format("2006-01-02") {
		t.Errorf("backup-dir: %q", got)
	}
	if contains(got, "--dry-run") {
		t.Error("--dry-run in a real run")
	}
	// the folder in the cloud does not exist yet (exit 3): nothing may be deleted
	f.svc.Stream = func(ctx context.Context, w io.Writer, name string, a ...string) (int, error) {
		if a[0] == "size" {
			fmt.Fprintln(w, "Failed to size: directory not found")
			return 3, nil
		}
		got = a
		return 0, nil
	}
	if err := f.svc.Execute(context.Background(), "spiegel", "run", io.Discard); err != nil {
		t.Fatal(err)
	}
	if i := indexOf(got, "--max-delete"); i < 0 || got[i+1] != "0" {
		t.Errorf("max-delete for an empty target: %q", got)
	}
	// counting fails for another reason: the run does not start
	f.svc.Stream = func(ctx context.Context, w io.Writer, name string, a ...string) (int, error) {
		if a[0] == "size" {
			fmt.Fprintln(w, "Failed to size: couldn't login")
			return 1, nil
		}
		t.Error("sync started without a count")
		return 0, nil
	}
	if err := f.svc.Execute(context.Background(), "spiegel", "run", io.Discard); err == nil {
		t.Error("run without a count")
	}
}

func TestExecuteUnarmedMirrorIsSkipped(t *testing.T) {
	f := mirrorFixture(t)
	f.svc.Stream = func(context.Context, io.Writer, string, ...string) (int, error) {
		t.Error("rclone started")
		return 0, nil
	}
	if err := f.svc.Execute(context.Background(), "spiegel", "run", io.Discard); err == nil {
		t.Error("an unarmed mirror job ran")
	}
	if l := f.svc.loadLast("spiegel"); l == nil || l.Result != "skipped" {
		t.Errorf("record: %+v", l)
	}
}

func TestExecuteLockAndCancel(t *testing.T) {
	f := newFixture(t)
	f.must(saveRemote(b2Input()))
	f.must(Request{Action: ActJobSave, Job: &JobInput{Name: "fotos", Create: true, Direction: DirUpload, Share: "Fotos", Remote: "b2", RemotePath: "nas-backup/fotos"}})
	started := make(chan struct{})
	f.svc.Stream = func(ctx context.Context, w io.Writer, name string, a ...string) (int, error) {
		close(started)
		<-ctx.Done()
		return 143, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- f.svc.Execute(ctx, "fotos", "run", io.Discard) }()
	<-started
	if !f.svc.isRunning("fotos") {
		t.Error("not running")
	}
	if v := f.svc.Status(context.Background()).Jobs[0]; v.State != "running" || v.CanRun {
		t.Errorf("view: %+v", v)
	}
	if b := f.blockers(Request{Action: ActJobRun, Name: "fotos"}); len(b) == 0 || b[0] != "already_running" {
		t.Errorf("second run: %v", b)
	}
	if b := f.blockers(Request{Action: ActJobCancel, Name: "fotos"}); len(b) != 0 {
		t.Errorf("cancel plan: %v", b)
	}
	if err := f.svc.Execute(context.Background(), "fotos", "run", io.Discard); err == nil || !strings.Contains(err.Error(), "already running") {
		t.Errorf("second Execute: %v", err)
	}
	f.must(Request{Action: ActJobCancel, Name: "fotos"})
	if !f.called("systemctl", "stop", "ananas-cloudsync@fotos.service") {
		t.Error("cancel did not stop the unit")
	}
	cancel()
	if err := <-done; err == nil {
		t.Error("cancelled run reported ok")
	}
	if l := f.svc.loadLast("fotos"); l.Result != "aborted" {
		t.Errorf("record: %+v", l)
	}
	if f.svc.isRunning("fotos") {
		t.Error("lock not released")
	}
	if b := f.blockers(Request{Action: ActJobCancel, Name: "fotos"}); len(b) == 0 || b[0] != "not_running" {
		t.Errorf("cancel when idle: %v", b)
	}
}

func TestRunNowTriggerAndUnits(t *testing.T) {
	f := newFixture(t)
	f.must(saveRemote(b2Input()))
	f.must(Request{Action: ActJobSave, Job: &JobInput{Name: "fotos", Create: true, Direction: DirUpload, Share: "Fotos", Remote: "b2", RemotePath: "nas-backup/fotos", Schedule: Schedule{Kind: "daily", Time: "02:30"}}})
	f.must(Request{Action: ActJobRun, Name: "fotos"})
	if !f.called("systemctl", "start", "--no-block", "ananas-cloudsync@fotos.service") {
		t.Errorf("calls: %+v", f.calls)
	}
	// the run reads the marker: manual
	f.svc.Stream = func(context.Context, io.Writer, string, ...string) (int, error) { return 0, nil }
	if err := f.svc.Execute(context.Background(), "fotos", "run", io.Discard); err != nil {
		t.Fatal(err)
	}
	if l := f.svc.loadLast("fotos"); l.Trigger != "manual" {
		t.Errorf("trigger %q", l.Trigger)
	}
	f.now = f.now.Add(time.Minute)
	if err := f.svc.Execute(context.Background(), "fotos", "run", io.Discard); err != nil {
		t.Fatal(err)
	}
	if l := f.svc.loadLast("fotos"); l.Trigger != "schedule" {
		t.Errorf("trigger %q", l.Trigger)
	}
}

func TestUnitFiles(t *testing.T) {
	f := newFixture(t)
	f.must(saveRemote(b2Input()))
	f.must(Request{Action: ActJobSave, Job: &JobInput{Name: "fotos", Create: true, Direction: DirUpload, Share: "Musik", Remote: "b2", RemotePath: "nas-backup/musik", Schedule: Schedule{Kind: "weekly", Day: "sun", Time: "03:15"}}})
	unitDir := filepath.Join(f.root, "etc/systemd/system")
	tpl, _ := os.ReadFile(filepath.Join(unitDir, "ananas-cloudsync@.service"))
	for _, want := range []string{"ExecStart=/usr/bin/nasportal cloudsync run %i --config /etc/nasportal/config.toml", "Nice=10", "IOSchedulingClass=idle", "CPUQuota=60%", "MemoryMax=1G",
		"ProtectSystem=strict", "NoNewPrivileges=yes", "ReadWritePaths=" + f.svc.dir() + " /run/ananas /etc/ananas", "Type=oneshot"} {
		if !strings.Contains(string(tpl), want) {
			t.Errorf("template lacks %q:\n%s", want, tpl)
		}
	}
	drop, _ := os.ReadFile(filepath.Join(unitDir, "ananas-cloudsync@fotos.service.d/10-job.conf"))
	if !strings.Contains(string(drop), `ReadOnlyPaths=/volume1/Meine\x20Musik`) || strings.Contains(string(drop), "ReadWritePaths") {
		t.Errorf("drop-in of an upload job:\n%s", drop)
	}
	timer, _ := os.ReadFile(filepath.Join(unitDir, "ananas-cloudsync@fotos.timer"))
	if !strings.Contains(string(timer), "OnCalendar=Sun *-*-* 03:15:00") || !strings.Contains(string(timer), "Persistent=true") {
		t.Errorf("timer:\n%s", timer)
	}
	if !f.called("systemctl", "enable", "--now", "ananas-cloudsync@fotos.timer") || !f.called("systemctl", "daemon-reload") {
		t.Errorf("calls: %+v", f.calls)
	}
	// download: the folder is writable
	f.must(Request{Action: ActJobSave, Job: &JobInput{Name: "holen", Create: true, Direction: DirDownload, Share: "Fotos", Path: "2024", Remote: "b2", RemotePath: "nas-backup/x"}})
	drop, _ = os.ReadFile(filepath.Join(unitDir, "ananas-cloudsync@holen.service.d/10-job.conf"))
	if !strings.Contains(string(drop), "ReadWritePaths=/volume1/Fotos/2024") || strings.Contains(string(drop), "ReadOnlyPaths") {
		t.Errorf("drop-in of a download job:\n%s", drop)
	}
	if _, err := os.Stat(filepath.Join(unitDir, "ananas-cloudsync@holen.timer")); err == nil {
		t.Error("timer for a job without schedule")
	}
	// the timer of a mirror job exists only while it is armed
	f.must(Request{Action: ActJobSave, Job: &JobInput{Name: "spiegel", Create: true, Direction: DirMirror, Share: "Fotos", Remote: "b2", RemotePath: "nas-backup/fotos", Schedule: Schedule{Kind: "daily", Time: "01:00"}}})
	if _, err := os.Stat(filepath.Join(unitDir, "ananas-cloudsync@spiegel.timer")); err == nil {
		t.Error("timer of an unarmed mirror job")
	}
	f.svc.Stream = fakeDry(1, 0)
	_ = f.svc.Execute(context.Background(), "spiegel", "dry", io.Discard)
	f.must(Request{Action: ActJobArm, Name: "spiegel"})
	if _, err := os.Stat(filepath.Join(unitDir, "ananas-cloudsync@spiegel.timer")); err != nil {
		t.Error("no timer after arming")
	}
	f.must(Request{Action: ActJobDisarm, Name: "spiegel"})
	if _, err := os.Stat(filepath.Join(unitDir, "ananas-cloudsync@spiegel.timer")); err == nil {
		t.Error("timer after disarming")
	}
	// delete removes units and state
	f.must(Request{Action: ActJobDelete, Name: "fotos"})
	if _, err := os.Stat(filepath.Join(unitDir, "ananas-cloudsync@fotos.timer")); err == nil {
		t.Error("timer after delete")
	}
	if _, err := os.Stat(filepath.Join(unitDir, "ananas-cloudsync@fotos.service.d")); err == nil {
		t.Error("drop-in after delete")
	}
	// the dry run unit: same limits through systemd-run, nothing from the user in the command line
	f.must(Request{Action: ActJobDryRun, Name: "spiegel"})
	f.mu.Lock()
	var sr *call
	for i := range f.calls {
		if f.calls[i].Name == "systemd-run" {
			sr = &f.calls[i]
		}
	}
	f.mu.Unlock()
	if sr == nil {
		t.Fatal("no systemd-run")
	}
	joined := strings.Join(sr.Args, " ")
	for _, want := range []string{"--unit=ananas-cloudsync-dry-spiegel", "-p MemoryMax=1G", "-p CPUQuota=60%", "-p ProtectSystem=strict", "-p IOSchedulingClass=idle", "-p Nice=10",
		"-p ReadOnlyPaths=/volume1/Fotos", "-- /usr/bin/nasportal cloudsync dry spiegel --config /etc/nasportal/config.toml"} {
		if !strings.Contains(joined, want) {
			t.Errorf("systemd-run lacks %q: %s", want, joined)
		}
	}
}

func TestScheduleNextRun(t *testing.T) {
	now := time.Date(2026, 12, 3, 14, 0, 0, 0, time.UTC) // a Thursday
	tests := []struct {
		sc   Schedule
		want string
	}{
		{Schedule{Kind: "daily", Time: "15:30"}, "2026-12-03 15:30"},
		{Schedule{Kind: "daily", Time: "13:30"}, "2026-12-04 13:30"},
		{Schedule{Kind: "weekly", Day: "sun", Time: "03:00"}, "2026-12-06 03:00"},
		{Schedule{Kind: "weekly", Day: "thu", Time: "13:00"}, "2026-12-10 13:00"},
		{Schedule{Kind: "none"}, ""},
	}
	for _, tt := range tests {
		got := ""
		if n := tt.sc.NextRun(now); !n.IsZero() {
			got = n.Format("2006-01-02 15:04")
		}
		if got != tt.want {
			t.Errorf("%+v: %q, want %q", tt.sc, got, tt.want)
		}
	}
	if (Schedule{Kind: "daily", Time: "02:30"}).OnCalendar() != "*-*-* 02:30:00" || (Schedule{Kind: "weekly", Day: "mon", Time: "01:00"}).OnCalendar() != "Mon *-*-* 01:00:00" {
		t.Error("OnCalendar")
	}
}

func TestRAMGate(t *testing.T) {
	f := newFixture(t)
	f.svc.RAMMB = func() int { return 512 } // a DS213j
	st := f.svc.Status(context.Background())
	if st.RAMOK || st.RAMMB != 512 {
		t.Errorf("status: %+v", st)
	}
	if b := f.blockers(Request{Action: ActJobSave, Job: &JobInput{Name: "x1", Create: true, Direction: DirUpload, Share: "Fotos", Remote: "b2", RemotePath: "a/b"}}); len(b) == 0 || b[0] != "ram_low" {
		t.Errorf("save with 512 MB: %v", b)
	}
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "meminfo"), []byte("MemTotal:       10240000 kB\nMemFree: 1 kB\n"), 0o644)
	if n := ReadRAMMB(filepath.Join(dir, "meminfo")); n != 10000 {
		t.Errorf("ReadRAMMB = %d", n)
	}
	_ = os.WriteFile(filepath.Join(dir, "meminfo2"), []byte("MemTotal:        507904 kB\n"), 0o644)
	if n := ReadRAMMB(filepath.Join(dir, "meminfo2")); n >= MinRAMMB || n == 0 {
		t.Errorf("DS213j RAM = %d", n)
	}
	if ReadRAMMB(filepath.Join(dir, "gibt-es-nicht")) != 0 {
		t.Error("missing file")
	}
}

func TestConfirmationMustMatch(t *testing.T) {
	f := newFixture(t)
	r := saveRemote(b2Input())
	if _, _, err := f.svc.Prepare(context.Background(), r, "wrong", "t"); err == nil {
		t.Error("wrong confirmation accepted")
	}
	if _, _, err := f.svc.Prepare(context.Background(), Request{Action: "format_disk"}, "x", "t"); err == nil {
		t.Error("unknown action accepted")
	}
	if _, _, err := f.svc.Prepare(context.Background(), saveRemote(RemoteInput{Name: "bad name"}), "x", "t"); err == nil {
		t.Error("blocked plan accepted")
	}
	// nothing was written
	if _, err := os.Stat(filepath.Join(f.root, ConfPath)); err == nil {
		t.Error("rclone.conf written without a valid confirmation")
	}
}

// Only the connection types of the forms are run, and none with an option that runs a command: a hand-written
// section of rclone.conf must not turn a job (which runs as root) into a way to reach this device.
func TestHandWrittenRemotesAreNotRun(t *testing.T) {
	f := newFixture(t)
	f.must(saveRemote(b2Input()))
	conf := f.confText() + `
[lokal]
type = local

[alias1]
type = alias
remote = /etc

[verschluesselt]
type = crypt
remote = b2:x

[ssh1]
type = sftp
host = example.org
user = x
ssh = sh -c "id > /tmp/x"
known_hosts_file = /etc/ananas/hosts/x

[ssh2]
type = sftp
host = example.org
user = x
pass_command = cat /etc/shadow
known_hosts_file = /etc/ananas/hosts/x

[ohneschluessel]
type = sftp
host = example.org
user = x
pass = abc
`
	if err := os.WriteFile(filepath.Join(f.root, ConfPath), []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"lokal", "alias1", "verschluesselt", "ssh1", "ssh2", "ohneschluessel"} {
		b := f.blockers(Request{Action: ActJobSave, Job: &JobInput{Name: "j" + name, Create: true, Direction: DirUpload, Share: "Fotos", Remote: name, RemotePath: "x"}})
		if len(b) == 0 || b[0] != "remote_unmanaged" {
			t.Errorf("job on %s: %v", name, b)
		}
		if _, err := f.svc.Test(context.Background(), name); err == nil {
			t.Errorf("test of %s ran", name)
		}
	}
	// a job that was saved earlier on a connection that was edited by hand: never started
	f.must(Request{Action: ActJobSave, Job: &JobInput{Name: "fotos", Create: true, Direction: DirUpload, Share: "Fotos", Remote: "b2", RemotePath: "nas-backup/x"}})
	conf = strings.Replace(f.confText(), "type = b2", "type = b2\nupload_command = sh -c evil", 1)
	if err := os.WriteFile(filepath.Join(f.root, ConfPath), []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}
	f.svc.Stream = func(context.Context, io.Writer, string, ...string) (int, error) {
		t.Error("rclone started on a connection with a command option")
		return 0, nil
	}
	if err := f.svc.Execute(context.Background(), "fotos", "run", io.Discard); err == nil {
		t.Error("Execute ran")
	}
	if b := f.blockers(Request{Action: ActJobRun, Name: "fotos"}); len(b) == 0 {
		t.Error("the run plan accepts it")
	}
	st := f.svc.Status(context.Background())
	for _, r := range st.Remotes {
		if r.Name == "b2" && r.Managed {
			t.Error("a connection with a command option is shown as managed")
		}
	}
	for _, k := range []string{"ssh", "server_command", "password_command", "pass_command", "command", "cmd", "SSH", "md5sum_command"} {
		if !dangerousKey(k) {
			t.Errorf("%s must be dangerous", k)
		}
	}
	for _, k := range []string{"host", "user", "pass", "key_pem", "known_hosts_file", "bucket", "access_key_id"} {
		if dangerousKey(k) {
			t.Errorf("%s must be fine", k)
		}
	}
}
