package hosting

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, p, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func certbotRig(t *testing.T) (*OSCertbot, string) {
	t.Helper()
	dir := t.TempDir()
	c := &OSCertbot{LEDir: filepath.Join(dir, "le"), NginxDirs: []string{filepath.Join(dir, "nginx")}, CronFiles: []string{filepath.Join(dir, "cron-certbot")},
		Systemctl: func(context.Context, ...string) (string, error) { return "disabled", nil }}
	return c, dir
}

func TestOSCertbotReadsWebrootFromRenewalFile(t *testing.T) {
	c, dir := certbotRig(t)
	web := filepath.Join(dir, "acme")
	_ = os.MkdirAll(web, 0o755)
	write(t, filepath.Join(c.LEDir, "renewal", "disk.home.example.de.conf"),
		"[renewalparams]\nauthenticator = webroot\nwebroot_path = "+web+",\nserver = https://acme-v02.api.letsencrypt.org/directory\n[[webroot_map]]\n", 0o644)
	in := c.Info(context.Background(), false)
	if in.Webroot != web || !in.WebrootOK {
		t.Errorf("%+v", in)
	}
}

func TestOSCertbotWebrootFromNginxThenDefault(t *testing.T) {
	c, dir := certbotRig(t)
	// no renewal file: the location of nginx tells
	web := filepath.Join(dir, "acme-nginx")
	write(t, filepath.Join(dir, "nginx", "nas1.conf"), `
server {
    listen 80 default_server;
    location ^~ /.well-known/acme-challenge/ {
        root `+web+`;
        default_type "text/plain";
    }
    location / { return 301 https://$host$request_uri; }
}`, 0o644)
	if in := c.Info(context.Background(), false); in.Webroot != web || in.WebrootOK {
		t.Errorf("nginx: %+v", in)
	}
	// a renewal file with the dns authenticator does not count
	write(t, filepath.Join(c.LEDir, "renewal", "x.conf"), "[renewalparams]\nauthenticator = dns-cloudflare\n", 0o644)
	if in := c.Info(context.Background(), false); in.Webroot != web {
		t.Errorf("dns lineage: %+v", in)
	}
	// nothing at all: the standard folder
	c.NginxDirs = nil
	if in := c.Info(context.Background(), false); in.Webroot != DefaultWebroot {
		t.Errorf("default: %+v", in)
	}
	// a path with odd characters is not handed to certbot
	write(t, filepath.Join(c.LEDir, "renewal", "y.conf"), "[renewalparams]\nauthenticator = webroot\nwebroot_path = /var/www/a b;rm,\n", 0o644)
	if in := c.Info(context.Background(), false); in.Webroot != DefaultWebroot {
		t.Errorf("odd path: %+v", in)
	}
	for _, bad := range []string{"relative", "/a/../b", "/a b", "/a;b", "", "/a//b"} {
		if ValidWebroot(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestOSCertbotAccountEmail(t *testing.T) {
	c, _ := certbotRig(t)
	regr := func(server, id, contact string) {
		write(t, filepath.Join(c.LEDir, "accounts", server, "directory", id, "regr.json"),
			`{"body":{"contact":[`+contact+`],"status":"valid"},"uri":"https://x"}`, 0o600)
	}
	if in := c.Info(context.Background(), false); in.Account || in.Email != "" {
		t.Errorf("no account: %+v", in)
	}
	regr(prodServerDir, "aaaa", `"mailto:admin@example.org"`)
	in := c.Info(context.Background(), false)
	if !in.Account || in.Email != "admin@example.org" {
		t.Errorf("prod: %+v", in)
	}
	// a test has no staging account yet: no account, but the known address is offered
	in = c.Info(context.Background(), true)
	if in.Account || in.Email != "admin@example.org" {
		t.Errorf("staging without account: %+v", in)
	}
	regr(stageServerDir, "bbbb", `"mailto:stage@example.org"`)
	if in = c.Info(context.Background(), true); !in.Account || in.Email != "stage@example.org" {
		t.Errorf("staging: %+v", in)
	}
	// an account registered without an address (--register-unsafely-without-email) has no email
	c2, _ := certbotRig(t)
	write(t, filepath.Join(c2.LEDir, "accounts", prodServerDir, "directory", "cccc", "regr.json"), `{"body":{"status":"valid"}}`, 0o600)
	if in = c2.Info(context.Background(), false); !in.Account || in.Email != "" {
		t.Errorf("no contact: %+v", in)
	}
	// something that is not an address is ignored
	c3, _ := certbotRig(t)
	write(t, filepath.Join(c3.LEDir, "accounts", prodServerDir, "directory", "dddd", "regr.json"), `{"body":{"contact":["mailto:-oProxyCommand=x"]}}`, 0o600)
	if in = c3.Info(context.Background(), false); in.Email != "" {
		t.Errorf("bad contact accepted: %+v", in)
	}
}

func TestOSCertbotRenewalAndInstall(t *testing.T) {
	c, dir := certbotRig(t)
	if in := c.Info(context.Background(), false); in.Installed || in.Renewal != "" {
		t.Errorf("nothing: %+v", in)
	}
	bin := filepath.Join(dir, "certbot")
	write(t, bin, "#!/bin/sh\necho \"args: $*\"\necho 'some challenges failed' >&2\nexit 1\n", 0o755)
	c.Bin = bin
	if !c.Info(context.Background(), false).Installed {
		t.Error("installed certbot not seen")
	}
	c.Systemctl = func(context.Context, ...string) (string, error) { return "enabled", nil }
	if in := c.Info(context.Background(), false); in.Renewal != "timer" {
		t.Errorf("timer: %+v", in)
	}
	c.Systemctl = func(context.Context, ...string) (string, error) { return "", os.ErrNotExist }
	write(t, c.CronFiles[0], "0 */12 * * * root certbot -q renew\n", 0o644)
	if in := c.Info(context.Background(), false); in.Renewal != "cron" {
		t.Errorf("cron: %+v", in)
	}
}

func TestOSCertbotRunStreamsAndReportsTheEnd(t *testing.T) {
	c, dir := certbotRig(t)
	bin := filepath.Join(dir, "certbot")
	write(t, bin, "#!/bin/sh\necho \"args: $*\"\necho 'Some challenges have failed.' >&2\nexit 1\n", 0o755)
	c.Bin = bin
	var got []string
	err := c.Run(context.Background(), []string{"certonly", "-d", "a.example.org"}, RunOpts{OpenPort80: true}, func(l string) { got = append(got, l) })
	if err == nil || !strings.Contains(err.Error(), "Some challenges have failed.") {
		t.Errorf("error: %v", err)
	}
	if len(got) != 2 || got[0] != "args: certonly -d a.example.org" {
		t.Errorf("output: %q", got)
	}
	c.Bin = filepath.Join(dir, "missing")
	if err := c.Run(context.Background(), nil, RunOpts{}, func(string) {}); err == nil {
		t.Error("a missing program is an error")
	}
}
