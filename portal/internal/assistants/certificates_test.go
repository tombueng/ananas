package assistants

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func write(t *testing.T, p string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLevel(t *testing.T) {
	for days, want := range map[int]string{-1: LevelExpired, 0: LevelCritical, 7: LevelCritical, 8: LevelWarning, 14: LevelWarning,
		15: LevelNote, 30: LevelNote, 31: LevelOK, 400: LevelOK} {
		if got := Level(days); got != want {
			t.Errorf("Stufe(%d) = %s, want %s", days, got, want)
		}
	}
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	if d := RemainingDays(now.Add(36*time.Hour), now); d != 1 {
		t.Errorf("Resttage 36h = %d", d)
	}
	if d := RemainingDays(now.Add(-time.Hour), now); d != -1 {
		t.Errorf("Resttage -1h = %d", d)
	}
}

// shortened real site files
const siteDS = `# Portal und HA
server {
    listen 80 default_server;
    listen [::]:80 default_server;
    server_name _;
    location /.well-known/acme-challenge/ { root /var/www/acme; }
}
server {
    listen 443 ssl default_server;
    listen [::]:443 ssl default_server;
    server_name _;
    ssl_certificate     /etc/ssl/ha.example.org/ecc-fullchain.pem;
    ssl_certificate_key /etc/ssl/ha.example.org/ecc-key.pem;
    location / { return 444; }
}
server {
    listen 8443 ssl;
    listen [::]:8443 ssl;
    server_name ha.example.org;
    # ssl_certificate /alt/auskommentiert.pem;
    ssl_certificate     /etc/ssl/ha.example.org/rsa-fullchain.pem;
    ssl_certificate_key /etc/ssl/ha.example.org/rsa-key.pem;
    ssl_certificate     /etc/ssl/ha.example.org/ecc-fullchain.pem;
    ssl_certificate_key /etc/ssl/ha.example.org/ecc-key.pem;
    ssl_certificate $ssl_server_name.crt;
    location / {
        proxy_pass http://192.168.1.60:8123;
    }
}
`

func TestNginxSite(t *testing.T) {
	f := NginxSite("nas1.conf", siteDS)
	if len(f) != 3 {
		t.Fatalf("funde: %+v", f)
	}
	if f[0].File != "/etc/ssl/ha.example.org/ecc-fullchain.pem" || len(f[0].Ports) != 1 || f[0].Ports[0] != 443 {
		t.Errorf("443: %+v", f[0])
	}
	if f[1].File != "/etc/ssl/ha.example.org/rsa-fullchain.pem" || f[1].Key != "/etc/ssl/ha.example.org/rsa-key.pem" ||
		len(f[1].Ports) != 1 || f[1].Ports[0] != 8443 || f[2].Key != "/etc/ssl/ha.example.org/ecc-key.pem" {
		t.Errorf("8443: %+v", f[1:])
	}
}

func TestInventory(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	gut, err := NewTestChain([]string{"nas.example.org"}, now.Add(-24*time.Hour), now.Add(80*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	bald, _ := NewTestChain([]string{"ha.example.org"}, now.Add(-300*24*time.Hour), now.Add(10*24*time.Hour+time.Hour))
	le := filepath.Join(dir, "letsencrypt")
	leCert := filepath.Join(le, "live", "nas.example.org", "fullchain.pem")
	write(t, leCert, append(append([]byte{}, gut.CertPEM...), gut.CAPEM...))
	write(t, filepath.Join(le, "renewal", "nas.example.org.conf"), []byte(`# renew_before_expiry = 30 days
version = 4.0.0
archive_dir = /etc/letsencrypt/archive/nas.example.org
cert = `+filepath.Join(le, "live/nas.example.org/cert.pem")+`
fullchain = `+leCert+`

# Options used in the renewal process
[renewalparams]
account = 735995bec9b94e58bd2c795851e0b777
key_type = ecdsa
authenticator = webroot
webroot_path = /var/www/acme,
server = https://acme-v02.api.letsencrypt.org/directory
[[webroot_map]]
nas.example.org = /var/www/acme
`))
	write(t, filepath.Join(le, "renewal", "../evil.conf"), []byte("x"))
	write(t, filepath.Join(le, "renewal-hooks", "pre", "port80.sh"), []byte("#!/bin/sh\n/usr/local/sbin/ds218plus-portfreigabe auf 80 900 || true\n"))
	portal := filepath.Join(dir, "nasportal", "tls", "fullchain.pem")
	write(t, filepath.Join(le, "renewal-hooks", "deploy", "verteilen.sh"), []byte("#!/bin/sh\ninstall -m 644 \"$L/fullchain.pem\" "+portal+"\n"))
	write(t, filepath.Join(dir, "letsencrypt.log"), []byte("2026-11-30 01:39:04,873:DEBUG:certbot._internal.main:Arguments: ['-q']\n"+
		"2026-11-30 01:39:04,958:DEBUG:certbot._internal.renewal:no renewal failures\n"))
	write(t, portal, gut.CertPEM)

	ha := filepath.Join(dir, "ssl", "rsa-fullchain.pem")
	write(t, ha, bald.CertPEM)
	sites := filepath.Join(dir, "sites-enabled")
	write(t, filepath.Join(sites, "ha.conf"), []byte("server {\n listen 8443 ssl;\n ssl_certificate "+ha+";\n ssl_certificate_key /x/key.pem;\n}\n"))
	write(t, filepath.Join(sites, "immich.conf"), []byte("server {\n listen 2283 ssl;\n ssl_certificate "+leCert+";\n}\n"))
	write(t, filepath.Join(sites, "kaputt.conf"), []byte("server {\n listen 1 ssl;\n ssl_certificate "+filepath.Join(dir, "fehlt.pem")+";\n}\n"))
	cockpit := filepath.Join(dir, "ws-certs.d")
	write(t, filepath.Join(cockpit, "0-self-signed.cert"), []byte("kein pem"))
	write(t, filepath.Join(cockpit, "90-letsencrypt.cert"), gut.CertPEM)

	o := Places{PortalCert: portal, PortalKey: portal + ".key", PortalPort: ":5001", Nginx: sites, Cockpit: cockpit,
		LetsEncrypt: le, LELog: filepath.Join(dir, "letsencrypt.log"), Certbot: filepath.Join(dir, "certbot-fehlt")}
	extra := filepath.Join(dir, "nur-pulse.pem")
	write(t, extra, bald.CertPEM)
	u := Inventory(o, Pulse{Present: true, Active: true, Files: []string{ha, extra}}, now)

	by := map[string]Certificate{}
	for _, z := range u.Certificates {
		by[z.File] = z
	}
	if len(u.Certificates) != 7 {
		for _, z := range u.Certificates {
			t.Logf("%s %s %v", z.Source, z.File, z.Usage)
		}
		t.Fatalf("anzahl %d", len(u.Certificates))
	}
	if z := by[portal]; z.Source != "portal" || z.Level != LevelOK || z.Name != "nas.example.org" || z.Usage[0] != "Portal :5001" || z.Watched {
		t.Errorf("portal: %+v", z)
	}
	if z := by[leCert]; z.Source != "nginx" || len(z.Usage) != 2 || z.Chain != 2 || z.Issuer != "AnaNAS Test CA" || !strings.Contains(z.Usage[1], "Let's Encrypt") {
		t.Errorf("le: %+v", z)
	}
	if z := by[ha]; z.Level != LevelWarning || !z.Watched || z.Days != 10 {
		t.Errorf("ha: %+v", z)
	}
	if z := by[filepath.Join(cockpit, "0-self-signed.cert")]; !z.Inactive || z.Level != LevelFailure || z.Present {
		t.Errorf("cockpit alt: %+v", z)
	}
	if z := by[filepath.Join(cockpit, "90-letsencrypt.cert")]; z.Inactive || z.Usage[0] != "Cockpit" {
		t.Errorf("cockpit: %+v", z)
	}
	if z := by[filepath.Join(dir, "fehlt.pem")]; z.Failure != "missing" || z.Level != LevelFailure {
		t.Errorf("fehlt: %+v", z)
	}
	if z := by[extra]; z.Source != "pulse" || !z.Watched {
		t.Errorf("pulse: %+v", z)
	}
	l := u.LetsEncrypt
	if !l.Present || l.Certbot || len(l.Certificates) != 1 || !l.HookPort80 || !u.LEDeployed || l.Run == nil || !l.Run.OK {
		t.Fatalf("le: %+v", l)
	}
	c := l.Certificates[0]
	if c.Authenticator != "webroot" || c.Webroot != "/var/www/acme" || c.Staging || c.Level != LevelOK || c.Domains[0] != "nas.example.org" {
		t.Errorf("linie: %+v", c)
	}
	if !u.Nginx || !u.Cockpit {
		t.Error("nginx/cockpit nicht erkannt")
	}
}

func TestInventoryWithoutServices(t *testing.T) {
	// no nginx, no Cockpit, no Let's Encrypt
	dir := t.TempDir()
	o := Places{Nginx: filepath.Join(dir, "nginx"), Cockpit: filepath.Join(dir, "cockpit"), LetsEncrypt: filepath.Join(dir, "le"),
		LELog: filepath.Join(dir, "le.log")}
	u := Inventory(o, Pulse{}, time.Now())
	if len(u.Certificates) != 0 || u.Nginx || u.Cockpit || u.LetsEncrypt.Present || u.LetsEncrypt.Certificates == nil {
		t.Fatalf("%+v", u)
	}
}

func TestLastRun(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "letsencrypt.log")
	write(t, p, []byte("2026-12-01 03:10:00,1:DEBUG:certbot._internal.main:Arguments: []\n"+
		"2026-12-01 03:10:09,2:ERROR:certbot._internal.renewal:Failed to renew certificate nas.example.org with error: Some challenges have failed.\n"+
		"2026-12-01 03:10:09,3:DEBUG:certbot._internal.renewal:1 renew failure(s), 0 parse failure(s)\n"))
	l := LastRun(p)
	if l == nil || l.OK || !strings.Contains(l.Message, "Some challenges have failed") {
		t.Fatalf("%+v", l)
	}
	if want := time.Date(2026, 12, 1, 3, 10, 9, 0, time.Local).Unix(); l.At != want {
		t.Errorf("zeit %d, want %d", l.At, want)
	}
	if LastRun(filepath.Join(dir, "fehlt")) != nil {
		t.Error("fehlende Datei")
	}
}

func TestValidLEName(t *testing.T) {
	for n, ok := range map[string]bool{"nas.example.org": true, "a": true, "../etc": false, "a/b": false, "-x": false, "a..b": false, "": false} {
		if ValidLEName(n) != ok {
			t.Errorf("%q", n)
		}
	}
}
