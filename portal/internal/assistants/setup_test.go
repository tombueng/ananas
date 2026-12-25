package assistants

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nasportal/internal/config"
)

func TestSetTOMLValue(t *testing.T) {
	ex := string(config.Example())
	// existing key: only this line changes
	out, err := SetTOMLValue(ex, "ui", "title", TOMLString(`ds-"nas2"`))
	if err != nil {
		t.Fatal(err)
	}
	c, err := config.Parse([]byte(out))
	if err != nil || c.UI.Title != `ds-"nas2"` {
		t.Fatalf("parse: %v %q", err, c.UI.Title)
	}
	a, b := strings.Split(ex, "\n"), strings.Split(out, "\n")
	diff := 0
	for i := range a {
		if a[i] != b[i] {
			diff++
		}
	}
	if len(a) != len(b) || diff > 1 {
		t.Fatalf("%d lines changed (%d → %d lines)", diff, len(a), len(b))
	}

	// missing key in existing table
	text := "[server]\nhttps = \":5001\"\n\n[ui]\ntheme = \"auto\"\n\n[[apps]]\nname = \"x\"\nurl = \"https://x\"\n"
	out, err = SetTOMLValue(text, "ui", "title", `"nas"`)
	if err != nil || !strings.Contains(out, "[ui]\ntheme = \"auto\"\ntitle = \"nas\"\n\n[[apps]]") {
		t.Fatalf("insert: %v\n%s", err, out)
	}
	// missing table: before [[apps]]
	out, err = SetTOMLValue(text, "server", "tls_cert", `"/etc/nasportal/tls/fullchain.pem"`)
	if err != nil || !strings.Contains(out, "[server]\nhttps = \":5001\"\ntls_cert = ") {
		t.Fatalf("server: %v\n%s", err, out)
	}
	out, err = SetTOMLValue("[server]\nx = 1\n[[apps]]\nname = \"a\"\n", "ui", "title", `"nas"`)
	if err != nil || !strings.Contains(out, "x = 1\n\n[ui]\ntitle = \"nas\"\n\n[[apps]]") {
		t.Fatalf("neue Tabelle: %v\n%s", err, out)
	}
	// multi-line values are not touched
	if _, err := SetTOMLValue("[ui]\ntitle = \"\"\"a\nb\"\"\"\n", "ui", "title", `"x"`); err == nil {
		t.Fatal("mehrzeiliger Wert ersetzt")
	}
	// empty file
	out, _ = SetTOMLValue("", "ui", "title", `"nas"`)
	if c, err := config.Parse([]byte(out)); err != nil || c.UI.Title != "nas" {
		t.Fatalf("leer: %v %q", err, out)
	}
}

func TestValidTitle(t *testing.T) {
	for s, ok := range map[string]bool{"nas2": true, "NAS Home": true, "Ünïcødé": true, "": false, " x": false, "a\nb": false,
		strings.Repeat("x", 41): false, strings.Repeat("ä", 40): true} {
		if ValidTitle(s) != ok {
			t.Errorf("%q", s)
		}
	}
}

func TestRestart(t *testing.T) {
	dir := t.TempDir()
	d := filepath.Join(dir, "apt.conf.d")
	os.MkdirAll(d, 0o755)
	os.WriteFile(filepath.Join(d, "50unattended-upgrades"), []byte("//Unattended-Upgrade::Automatic-Reboot-Time \"02:00\";\n"), 0o644)
	os.WriteFile(filepath.Join(d, "52ds218plus-unattended"), []byte("Unattended-Upgrade::Automatic-Reboot \"true\";\nUnattended-Upgrade::Automatic-Reboot-Time \"04:30\";\n"), 0o644)
	n := LiesRestart(filepath.Join(dir, "apt.conf"), d, filepath.Join(d, "53ananas-neustart"))
	if n.At != "04:30" || !n.Automatic || !strings.HasSuffix(n.Source, "52ds218plus-unattended") || !n.Present {
		t.Fatalf("%+v", n)
	}
	fresh := RestartText("", "03:15")
	os.WriteFile(filepath.Join(d, "53ananas-neustart"), []byte(fresh), 0o644)
	os.WriteFile(filepath.Join(d, "53ananas-neustart.dpkg-old"), []byte("Unattended-Upgrade::Automatic-Reboot-Time \"09:00\";\n"), 0o644)
	n = LiesRestart(filepath.Join(dir, "apt.conf"), d, "")
	if n.At != "03:15" || !strings.HasSuffix(n.Source, "53ananas-neustart") {
		t.Fatalf("neu %+v", n)
	}
	// a real-world file: only the time changes
	real := "// Neustart nur wenn nötig, im Wartungsfenster (hw/updates/updates-einrichten.sh)\nUnattended-Upgrade::Automatic-Reboot \"true\";\nUnattended-Upgrade::Automatic-Reboot-WithUsers \"true\";\nUnattended-Upgrade::Automatic-Reboot-Time \"04:30\";\n"
	if got := RestartText(real, "05:05"); got != strings.Replace(real, "04:30", "05:05", 1) {
		t.Fatalf("ersetzen:\n%s", got)
	}
	if got := RestartText("Unattended-Upgrade::Automatic-Reboot \"true\";\n", "01:00"); !strings.HasSuffix(got, "Automatic-Reboot-Time \"01:00\";\n") {
		t.Fatalf("append: %q", got)
	}
	for s, ok := range map[string]bool{"00:00": true, "23:59": true, "24:00": false, "4:30": false, "04:60": false, "04:30\n": false} {
		if ValidAt(s) != ok {
			t.Errorf("zeit %q", s)
		}
	}
	// device without apt.conf.d
	if n := LiesRestart(filepath.Join(dir, "x"), filepath.Join(dir, "y"), ""); n.Present || n.At != "" {
		t.Fatalf("ohne: %+v", n)
	}
}

func TestTimezones(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "Europe"), 0o755)
	os.WriteFile(filepath.Join(dir, "Europe", "Berlin"), []byte("TZif"), 0o644)
	os.WriteFile(filepath.Join(dir, "tzdata.zi"), []byte("Z Europe/Berlin 0:53:28 - LMT 1893 Ap\nZ Asia/Tokyo 9:18:59 - LMT 1887 D 31 15u\nL Europe/Berlin Arctic/Longyearbyen\n"), 0o644)
	for z, ok := range map[string]bool{"Europe/Berlin": true, "Europe": false, "../etc/passwd": false, "Europe/Paris": false, "": false, "Europe/../Europe/Berlin": false} {
		if ValidZone(dir, z) != ok {
			t.Errorf("zone %q", z)
		}
	}
	if z := Timezones("Africa/Abidjan\nEurope/Berlin\n", dir); len(z) != 2 {
		t.Errorf("timedatectl: %v", z)
	}
	if z := Timezones("", dir); strings.Join(z, ",") != "Asia/Tokyo,Europe/Berlin" {
		t.Errorf("tzdata: %v", z)
	}
	lt := filepath.Join(dir, "localtime")
	os.Symlink("/usr/share/zoneinfo/Europe/Berlin", lt)
	if CurrentZone(lt) != "Europe/Berlin" {
		t.Error("localtime")
	}
}

func TestMemory(t *testing.T) {
	now := time.Unix(1796044165, 0)
	for _, path := range []string{"", filepath.Join(t.TempDir(), "sub", "ersteinrichtung.json")} {
		s := &Memory{Path: path}
		f := s.Lies()
		if len(f.Steps) != len(Steps) || f.Steps["name"].Status != "open" || f.Completed != 0 {
			t.Fatalf("leer: %+v", f)
		}
		if _, err := s.Set("name", "done", "admin", now); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Set("mail", "skipped", "admin", now); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Set("../x", "done", "admin", now); err == nil {
			t.Fatal("unbekannter Schritt")
		}
		if _, err := s.Set("name", "fertig", "admin", now); err == nil {
			t.Fatal("unbekannter Status")
		}
		f, _ = s.Set("done", "done", "admin", now)
		if f.Completed != now.Unix() {
			t.Fatal("nicht abgeschlossen")
		}
		f = (&Memory{Path: path, mem: s.mem}).Lies()
		if f.Steps["name"].Status != "done" || f.Steps["name"].User != "admin" || f.Steps["mail"].Status != "skipped" || f.Completed == 0 {
			t.Fatalf("gelesen: %+v", f)
		}
		f, _ = s.Set("name", "open", "admin", now)
		if f.Steps["name"].User != "" {
			t.Fatal("open keeps user")
		}
		s.Cancel(now)
		if s.Lies().Aborted != now.Unix() {
			t.Fatal("abbrechen")
		}
		f, _ = s.Reset()
		if s.Lies().Steps["mail"].Status != "open" || f.Completed != 0 {
			t.Fatal("zuruecksetzen")
		}
	}
}

type fakeResolver struct {
	cname string
	err   error
	txt   []string
}

func (f fakeResolver) LookupCNAME(context.Context, string) (string, error) { return f.cname, f.err }
func (f fakeResolver) LookupTXT(context.Context, string) ([]string, error) { return f.txt, nil }

func TestCheckDNS(t *testing.T) {
	ctx := context.Background()
	target := "f3c1e2d4-7a8b-4c5d-9e0f-1a2b3c4d5e6f.auth.acme-dns.io"
	p := CheckDNS(ctx, fakeResolver{cname: target + ".", txt: []string{"abc"}}, "Nas.Example.Org.", target)
	if !p.Matches || p.Entry != "_acme-challenge.nas.example.org" || p.CNAME != target || len(p.TXT) != 1 {
		t.Fatalf("%+v", p)
	}
	if p = CheckDNS(ctx, fakeResolver{cname: "anders.example."}, "nas.example.org", target); p.Matches || p.CNAME != "anders.example" {
		t.Fatalf("anders: %+v", p)
	}
	// no CNAME: Go returns the name itself
	if p = CheckDNS(ctx, fakeResolver{cname: "_acme-challenge.nas.example.org."}, "nas.example.org", ""); p.Matches || p.CNAME != "" {
		t.Fatalf("ohne: %+v", p)
	}
	p = CheckDNS(ctx, fakeResolver{err: &net.DNSError{Err: "no such host", IsNotFound: true}}, "nas.example.org", "")
	if p.Failure != "not_found" || p.Matches {
		t.Fatalf("nx: %+v", p)
	}
	if p = CheckDNS(ctx, fakeResolver{err: errors.New("timeout")}, "a.example", ""); p.Failure != "timeout" {
		t.Fatalf("timeout: %+v", p)
	}
	for n, ok := range map[string]bool{"nas.example.org": true, "a.example": true, "localhost": false, "-a.example": false, "a b.example": false, "x.example.": true} {
		if ValidName(n) != ok {
			t.Errorf("name %q", n)
		}
	}
}

func TestMemoryLegacyGermanFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "initial-setup.json")
	old := `{"schritte":{"fertig":{"status":"erledigt","zeit":1796065641,"nutzer":"alice"},"mail":{"status":"offen"}},"abgeschlossen":1796065641}`
	if err := os.WriteFile(p, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	m := &Memory{Path: p}
	f := m.Lies()
	if f.Completed != 1796065641 || f.Steps["done"].Status != "done" || f.Steps["done"].User != "alice" {
		t.Fatalf("legacy file not read: %+v", f)
	}
}
