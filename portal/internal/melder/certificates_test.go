package melder

import (
	"context"
	"os"
	"strings"
	"testing"
)

// Excerpt of a nasmelder configuration
const certCfg = `[checks.updates]
enabled = true

[checks.certificates]
# Ablaufdatum von PEM-Zertifikaten (erstes Zertifikat der Datei).
enabled = true
files = ["/etc/ssl/ha.example.org/rsa-fullchain.pem", "/etc/ssl/ha.example.org/ecc-fullchain.pem"]
warn_days = 21
crit_days = 7

[checks.backup]
# File or directory must be younger than max_age (e.g. for Kopia).
enabled = true

[[checks.backup.path]]
name = "Kopia nach Remote"
path = "/var/lib/kopia/nach-nas2.ok"
max_age = "30h"
`

func TestAddCertFiles(t *testing.T) {
	c, err := ParseCertCheck([]byte(certCfg))
	if err != nil || !c.Enabled || len(c.Files) != 2 || c.WarnDays != 21 || c.CritDays != 7 {
		t.Fatalf("%+v %v", c, err)
	}
	out, err := AddCertFiles([]byte(certCfg), []string{"/etc/nasportal/tls/fullchain.pem", "/etc/ssl/ha.example.org/rsa-fullchain.pem"})
	if err != nil {
		t.Fatal(err)
	}
	c, _ = ParseCertCheck(out)
	if len(c.Files) != 3 || c.Files[2] != "/etc/nasportal/tls/fullchain.pem" {
		t.Fatalf("files %v", c.Files)
	}
	// comments and the remaining sections stay
	for _, keep := range []string{"# Ablaufdatum von PEM-Zertifikaten", "[[checks.backup.path]]", "max_age = \"30h\"", "warn_days = 21"} {
		if !strings.Contains(string(out), keep) {
			t.Errorf("%q fehlt:\n%s", keep, out)
		}
	}
	if strings.Count(string(out), "\n") != strings.Count(certCfg, "\n") {
		t.Errorf("line count changed:\n%s", out)
	}
	// section missing: is created, check enabled
	out, err = AddCertFiles([]byte("[checks.updates]\nenabled = true\n"), []string{"/etc/a.pem"})
	if c, _ := ParseCertCheck(out); err != nil || !c.Enabled || len(c.Files) != 1 || c.WarnDays != 21 {
		t.Fatalf("neu: %v\n%s", err, out)
	}
	for _, bad := range []string{"relativ.pem", "/a\"b.pem", "/a\nb"} {
		if _, err := AddCertFiles([]byte(certCfg), []string{bad}); err == nil {
			t.Errorf("%q angenommen", bad)
		}
	}
}

func TestWatchCerts(t *testing.T) {
	m, f, _ := newManager(t, "active")
	os.WriteFile(m.Config, []byte(certCfg), 0o640)
	if err := m.WatchCerts(context.Background(), []string{"/etc/nasportal/tls/fullchain.pem"}); err != nil {
		t.Fatal(err)
	}
	c, _ := m.CertCheck()
	if len(c.Files) != 3 || !strings.Contains(strings.Join(f.calls, ";"), "systemctl restart nasmelder.service") {
		t.Fatalf("%+v %v", c, f.calls)
	}
	// nasmelder does not start: old state restored
	m2, _, _ := newManager(t, "failed")
	os.WriteFile(m2.Config, []byte(certCfg), 0o640)
	if err := m2.WatchCerts(context.Background(), []string{"/etc/x.pem"}); err == nil {
		t.Fatal("kein Fehler")
	}
	if b, _ := os.ReadFile(m2.Config); string(b) != certCfg {
		t.Fatalf("not rolled back:\n%s", b)
	}
}
