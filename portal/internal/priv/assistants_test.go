package priv

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"nasportal/internal/assistants"
	"nasportal/internal/audit"
	"nasportal/internal/config"
	"nasportal/internal/jobs"
	"nasportal/internal/model"
)

type assistRun struct {
	mu    sync.Mutex
	calls []string
	zone  string
	apt   func() string
}

func (f *assistRun) run(_ context.Context, _ string, name string, args ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	line := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, line)
	switch {
	case name == "timedatectl" && args[0] == "set-timezone":
		f.zone = args[1]
	case name == "timedatectl" && args[0] == "show":
		return f.zone, nil
	case name == "apt-config":
		return f.apt(), nil
	case name == "systemctl" && args[0] == "is-active":
		return "active", nil
	}
	return "", nil
}

func (f *assistRun) hat(prefix string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			return true
		}
	}
	return false
}

// testAssist: Direct with paths in the test directory.
func testAssist(t *testing.T) (*Direct, *assistRun, string) {
	t.Helper()
	dir := t.TempDir()
	old := assistPaths
	t.Cleanup(func() { assistPaths = old })
	assistPaths = AssistantPaths{
		Places: assistants.Places{Nginx: filepath.Join(dir, "nginx"), Cockpit: filepath.Join(dir, "cockpit"),
			LetsEncrypt: filepath.Join(dir, "letsencrypt"), LELog: filepath.Join(dir, "le.log"), Certbot: "/bin/true"},
		TLSDir: filepath.Join(dir, "tls"), AptConf: filepath.Join(dir, "apt.conf"), AptConfDir: filepath.Join(dir, "apt.conf.d"),
		Restart: filepath.Join(dir, "apt.conf.d", "53ananas-neustart"), Zoneinfo: filepath.Join(dir, "zoneinfo"),
		KopiaSpur: filepath.Join(dir, "kopia"), PortalUnit: "nasportal.service",
		Exec: func(argv ...string) jobs.Runner {
			return func(ctx context.Context, emit func(string)) error { emit(strings.Join(argv, " ")); return nil }
		},
	}
	os.MkdirAll(assistPaths.AptConfDir, 0o755)
	os.MkdirAll(filepath.Join(dir, "zoneinfo", "Europe"), 0o755)
	os.WriteFile(filepath.Join(dir, "zoneinfo", "Europe", "Berlin"), []byte("TZif"), 0o644)

	cfg := config.Defaults()
	cfg.Admin.BackupDir = filepath.Join(dir, "backup")
	cfg.Admin.JobsDir = filepath.Join(dir, "jobs")
	cfg.Admin.AuditLog = filepath.Join(dir, "audit.log")
	cfg.Helper.AllowedGroup = ""
	cfg.Server.StateDir = filepath.Join(dir, "state")
	cfg.Melder.Config = filepath.Join(dir, "nasmelder", "config.toml")
	conf := filepath.Join(dir, "config.toml")
	os.WriteFile(conf, config.Example(), 0o640)
	c, err := config.Load(conf)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Server = c.Server
	cfg.Server.StateDir = filepath.Join(dir, "state")
	d := NewDirect(cfg)
	d.ConfigPath = conf
	f := &assistRun{zone: "UTC", apt: func() string { return "" }}
	d.run = f.run
	return d, f, dir
}

func TestAssistUISet(t *testing.T) {
	d, f, _ := testAssist(t)
	ctx := WithActor(context.Background(), model.Actor{User: "admin"})
	g, err := d.AssistUISet(ctx, "title", "nas2")
	if err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(d.ConfigPath)
	if err != nil || c.UI.Title != "nas2" || !g.Restart || g.Backup == "" || !f.hat("systemd-run --on-active=3") {
		t.Fatalf("%+v %v %v", g, err, f.calls)
	}
	if _, err := os.Stat(filepath.Join(g.Backup, d.ConfigPath)); err != nil {
		t.Errorf("keine Sicherung: %v", err)
	}
	if _, err := d.AssistUISet(ctx, "language", "en"); err != nil {
		t.Fatal(err)
	}
	if c, _ := config.Load(d.ConfigPath); c.UI.Language != "en" || c.UI.Title != "nas2" {
		t.Fatalf("language: %+v", c.UI)
	}
	for _, bad := range [][2]string{{"title", ""}, {"title", "a\nb"}, {"language", "fr"}, {"theme", "dark"}, {"server", "x"}} {
		if _, err := d.AssistUISet(ctx, bad[0], bad[1]); model.KindOf(err) != model.KindInvalid {
			t.Errorf("%v: %v", bad, err)
		}
	}
	// without a known configuration file
	d.ConfigPath = ""
	if _, err := d.AssistUISet(ctx, "title", "x"); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("ohne datei: %v", err)
	}
}

func TestAssistTimezoneAndRestart(t *testing.T) {
	d, f, _ := testAssist(t)
	ctx := context.Background()
	if err := d.AssistTimezone(ctx, "Europe/Berlin"); err != nil || f.zone != "Europe/Berlin" {
		t.Fatal(err, f.calls)
	}
	for _, z := range []string{"Europe/Paris", "../../etc/passwd", "Europe", ""} {
		if err := d.AssistTimezone(ctx, z); model.KindOf(err) != model.KindInvalid {
			t.Errorf("%q: %v", z, err)
		}
	}

	// maintenance window: new file, apt-config confirms
	f.apt = func() string {
		b, _ := os.ReadFile(assistPaths.Restart)
		return string(b)
	}
	if err := d.AssistRestartTime(ctx, "03:15"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(assistPaths.Restart)
	if !strings.Contains(string(b), `Automatic-Reboot-Time "03:15";`) || !strings.Contains(string(b), `Automatic-Reboot "true";`) {
		t.Fatalf("datei:\n%s", b)
	}
	if err := d.AssistRestartTime(ctx, "04:45"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(assistPaths.Restart); strings.Count(string(b), "Reboot-Time") != 1 || !strings.Contains(string(b), `"04:45"`) {
		t.Fatalf("ersetzt:\n%s", b)
	}
	// a later file wins: rejected, own state stays
	os.WriteFile(filepath.Join(assistPaths.AptConfDir, "99spaeter"), []byte("Unattended-Upgrade::Automatic-Reboot-Time \"06:00\";\n"), 0o644)
	if err := d.AssistRestartTime(ctx, "02:00"); model.KindOf(err) != model.KindConflict {
		t.Fatalf("spaeter: %v", err)
	}
	if b, _ := os.ReadFile(assistPaths.Restart); !strings.Contains(string(b), `"04:45"`) {
		t.Fatalf("not rolled back:\n%s", b)
	}
	os.Remove(filepath.Join(assistPaths.AptConfDir, "99spaeter"))
	// apt-config rejects: rolled back
	f.apt = func() string { return "E: Syntax error" }
	if err := d.AssistRestartTime(ctx, "01:00"); err == nil {
		t.Fatal("apt-config error ignored")
	}
	if b, _ := os.ReadFile(assistPaths.Restart); !strings.Contains(string(b), `"04:45"`) {
		t.Fatalf("not rolled back:\n%s", b)
	}
	if err := d.AssistRestartTime(ctx, "25:00"); model.KindOf(err) != model.KindInvalid {
		t.Fatal(err)
	}
}

func TestAssistCertificateInstall(t *testing.T) {
	d, f, dir := testAssist(t)
	ctx := context.Background()
	now := time.Now()
	k, _ := assistants.NewTestChain([]string{"nas.example"}, now.Add(-time.Hour), now.Add(90*24*time.Hour))
	text := string(k.CertPEM) + string(k.CAPEM) + string(k.KeyPEM)

	// Beispielkonfiguration: tls_cert leer → Ablage in TLSDir, Konfiguration bekommt tls_cert/tls_key
	res, err := d.AssistCertificateInstall(ctx, text, "", "")
	if err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(d.ConfigPath)
	if err != nil || c.Server.TLSCert != filepath.Join(dir, "tls", "fullchain.pem") || c.Server.TLSKey != filepath.Join(dir, "tls", "privkey.pem") {
		t.Fatalf("konfig: %v %+v", err, c.Server)
	}
	if st, _ := os.Stat(res.Key); st == nil || st.Mode().Perm() != 0o640 {
		t.Fatalf("schluessel: %+v", st)
	}
	if !res.Restart || !f.hat("systemd-run --on-active=3") {
		t.Fatal("kein Neustart")
	}
	// the overview now names this portal certificate
	u, _ := d.AssistCertificates(ctx)
	if len(u.Certificates) == 0 || u.Certificates[0].Source != "portal" || u.Certificates[0].Name != "nas.example" {
		t.Fatalf("uebersicht: %+v", u.Certificates)
	}

	// second time: tls_cert set → files replaced, old ones backed up
	k2, _ := assistants.NewTestChain([]string{"nas2.example"}, now.Add(-time.Hour), now.Add(90*24*time.Hour))
	res2, err := d.AssistCertificateInstall(ctx, string(k2.CertPEM)+string(k2.KeyPEM), "", "")
	if err != nil || res2.File != res.File {
		t.Fatal(err, res2)
	}
	if old, err := os.ReadFile(filepath.Join(res2.Backup, res.File)); err != nil || !strings.Contains(string(old), "CERTIFICATE") {
		t.Fatalf("keine Sicherung: %v", err)
	}
	// wrong key: rejected, nothing changed
	before, _ := os.ReadFile(res.File)
	if _, err := d.AssistCertificateInstall(ctx, string(k.CertPEM)+string(k2.KeyPEM), "", ""); model.KindOf(err) != model.KindInvalid ||
		!strings.Contains(err.Error(), "schluessel_passt_nicht") {
		t.Fatalf("falsch: %v", err)
	}
	if after, _ := os.ReadFile(res.File); string(after) != string(before) {
		t.Fatal("file changed despite rejection")
	}
}

func TestAssistRenewAndWatch(t *testing.T) {
	d, _, dir := testAssist(t)
	ctx := WithActor(context.Background(), model.Actor{User: "admin"})
	if _, err := d.AssistCertificateRenew(ctx, "../x", false); model.KindOf(err) != model.KindInvalid {
		t.Fatal(err)
	}
	if _, err := d.AssistCertificateRenew(ctx, "nas.example", false); model.KindOf(err) != model.KindNotFound {
		t.Fatal(err)
	}
	le := assistPaths.Places.LetsEncrypt
	os.MkdirAll(filepath.Join(le, "renewal"), 0o755)
	os.WriteFile(filepath.Join(le, "renewal", "nas.example.conf"), []byte("[renewalparams]\nauthenticator = webroot\n"), 0o644)
	ref, err := d.AssistCertificateRenew(ctx, "nas.example", true)
	if err != nil || ref.Job == "" {
		t.Fatal(err)
	}
	d.jobs.Wait(ref.Job, 2*time.Second)
	out, _ := d.JobGet(ctx, ref.Job, 0)
	got := strings.Join(out.Lines, "\n")
	if !strings.Contains(got, "systemd-run --unit=nasportal-certbot-") || !strings.Contains(got, "certbot renew --non-interactive --no-random-sleep-on-renew --cert-name nas.example --force-renewal") {
		t.Fatalf("job: %s", got)
	}

	// monitoring: only files from the overview
	now := time.Now()
	k, _ := assistants.NewTestChain([]string{"nas.example"}, now.Add(-time.Hour), now.Add(90*24*time.Hour))
	cert := filepath.Join(dir, "ssl", "nas.pem")
	os.MkdirAll(filepath.Dir(cert), 0o755)
	os.WriteFile(cert, k.CertPEM, 0o644)
	os.MkdirAll(assistPaths.Places.Nginx, 0o755)
	os.WriteFile(filepath.Join(assistPaths.Places.Nginx, "nas.conf"), []byte("server {\n listen 443 ssl;\n ssl_certificate "+cert+";\n}\n"), 0o644)
	os.MkdirAll(filepath.Dir(d.cfg.Melder.Config), 0o755)
	os.WriteFile(d.cfg.Melder.Config, []byte("[checks.certificates]\nenabled = false\nfiles = []\n"), 0o640)
	if err := d.AssistCertificatesWatch(ctx, []string{"/etc/shadow"}); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("fremde Datei: %v", err)
	}
	if err := d.AssistCertificatesWatch(ctx, []string{cert}); err != nil {
		t.Fatal(err)
	}
	u, _ := d.AssistCertificates(ctx)
	var watched bool
	for _, z := range u.Certificates {
		if z.File == cert {
			watched = z.Watched
		}
	}
	if !watched || !u.Pulse.Active {
		t.Fatalf("not monitored: %+v", u.Pulse)
	}
}

func TestAssistPartnerAndWire(t *testing.T) {
	d, _, dir := testAssist(t)
	ctx := WithActor(context.Background(), model.Actor{User: "admin", IP: "192.0.2.1"})
	d.run = func(_ context.Context, _ string, name string, args ...string) (string, error) {
		if name == "wg" {
			return "", errors.New(`wg: exec: "wg": executable file not found in $PATH`)
		}
		return "[]", nil
	}
	p, err := d.AssistPartner(ctx)
	if err != nil || p.WireGuard || len(p.Jobs) != 0 {
		t.Fatalf("%+v %v", p, err)
	}

	// via the helper's protocol: changes into the audit log, key redacted
	log := &audit.Log{Path: filepath.Join(dir, "audit.log")}
	srv := &Server{Backend: d, AllowGID: -1, Audit: log}
	now := time.Now()
	k, _ := assistants.NewTestChain([]string{"nas.example"}, now.Add(-time.Hour), now.Add(90*24*time.Hour))
	args, _ := json.Marshal(Args{Assistant: &AssistantArgs{Secret: string(k.CertPEM) + string(k.KeyPEM), Name: "nas.example"}})
	if _, err := srv.dispatchAudited(ctx, request{Op: "assist.cert_install", Args: args}, 1); err != nil {
		t.Fatal(err)
	}
	args, _ = json.Marshal(Args{Assistant: &AssistantArgs{Key: "title", Value: "nas2"}})
	if _, err := srv.dispatchAudited(ctx, request{Op: "assist.ui_set", Args: args}, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.dispatchAudited(ctx, request{Op: "assist.partner"}, 1); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(log.Path)
	s := string(b)
	if strings.Contains(s, "PRIVATE KEY") || strings.Contains(s, "BEGIN CERTIFICATE") || !strings.Contains(s, `"secret":"***"`) ||
		!strings.Contains(s, `"action":"assist.cert_install"`) || !strings.Contains(s, `"action":"assist.ui_set"`) ||
		strings.Contains(s, "assist.partner") || strings.Count(s, "\n") != 2 {
		t.Fatalf("audit:\n%s", s)
	}
	// unbekannte Operation bleibt verboten
	if _, err := srv.dispatch(ctx, request{Op: "assist.shell"}, 1); model.KindOf(err) != model.KindInvalid {
		t.Fatal(err)
	}
}
