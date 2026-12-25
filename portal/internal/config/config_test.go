package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExampleParses(t *testing.T) {
	c, err := Parse(Example())
	if err != nil {
		t.Fatalf("example config invalid: %v", err)
	}
	if c.Server.HTTP != ":5000" || c.Server.HTTPS != ":5001" {
		t.Errorf("ports: got %q %q", c.Server.HTTP, c.Server.HTTPS)
	}
	want := []string{"OpenMediaVault", "Dockge", "Cockpit", "Immich", "OpenCloud", "Kopia",
		"Home Assistant", "Paperless", "teddycloud"}
	if len(c.Apps) != len(want) {
		t.Fatalf("apps: got %d, want %d", len(c.Apps), len(want))
	}
	for i, n := range want {
		if c.Apps[i].Name != n {
			t.Errorf("apps[%d] = %q, want %q", i, c.Apps[i].Name, n)
		}
	}
	if c.Apps[6].URL != "http://192.168.1.147:8123/" {
		t.Errorf("home assistant url: %q", c.Apps[6].URL)
	}
	if !strings.Contains(c.Apps[7].URL, ":8777") {
		t.Errorf("paperless url: %q", c.Apps[7].URL)
	}
	if c.Apps[6].ID() != "home-assistant" {
		t.Errorf("slug: %q", c.Apps[6].ID())
	}
}

func TestDefaultsWhenKeysMissing(t *testing.T) {
	c, err := Parse([]byte("[ui]\ntheme = \"dark\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if c.UI.Theme != "dark" || c.UI.Language != "de" {
		t.Errorf("ui: %+v", c.UI)
	}
	if c.Auth.SessionIdleMinutes != 60 || len(c.Auth.AdminGroups) != 2 {
		t.Errorf("auth defaults lost: %+v", c.Auth)
	}
	if c.Hardware.CmdFile != "/run/ds218plus/cmd" {
		t.Errorf("hardware default: %q", c.Hardware.CmdFile)
	}
}

func TestInvalidValues(t *testing.T) {
	cases := map[string]string{
		"unknown key":    "[server]\nhttp = \":5000\"\nhtps = \":1\"\n",
		"bad port":       "[server]\nhttps = \":99999\"\n",
		"both empty":     "[server]\nhttp = \"\"\nhttps = \"\"\n",
		"half tls":       "[server]\ntls_cert = \"/etc/ssl/a.pem\"\n",
		"theme":          "[ui]\ntheme = \"pink\"\n",
		"language":       "[ui]\nlanguage = \"fr\"\n",
		"idle range":     "[auth]\nsession_idle_minutes = 0\n",
		"group name":     "[auth]\nadmin_groups = [\"bad group\"]\n",
		"unit name":      "[services]\nunits = [\"ssh; rm -rf /\"]\n",
		"relative path":  "[hardware]\ncmd_file = \"run/cmd\"\n",
		"app no name":    "[[apps]]\nurl = \"http://x/\"\n",
		"app bad scheme": "[[apps]]\nname = \"X\"\nurl = \"javascript:alert(1)\"\n",
		"app dup":        "[[apps]]\nname = \"A\"\nurl = \"http://a/\"\n[[apps]]\nname = \"a\"\nurl = \"http://b/\"\n",
		"app icon":       "[[apps]]\nname = \"A\"\nurl = \"http://a/\"\nicon = \"nope\"\n",
		"toml syntax":    "[server\n",
		"trust negative": "[auth]\ntrust_device_days = -1\n",
		"trust too long": "[auth]\ntrust_device_days = 4000\n",
	}
	for name, src := range cases {
		if _, err := Parse([]byte(src)); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

func TestLoadFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(p, Example(), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(p); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(filepath.Join(t.TempDir(), "missing.toml")); err == nil {
		t.Error("missing file: expected error")
	}
}

func TestSlugAndExpand(t *testing.T) {
	for in, want := range map[string]string{"Home Assistant": "home-assistant", "Größe & Co": "groesse-co", "  x ": "x"} {
		if got := Slug(in); got != want {
			t.Errorf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
	if got := ExpandHost("http://{host}:8777/", "nas.local"); got != "http://nas.local:8777/" {
		t.Errorf("ExpandHost: %q", got)
	}
}

func TestBackupAndTOTP(t *testing.T) {
	c, err := Parse([]byte("[sicherung]\n[[sicherung.empfang]]\nname = \"A\"\npfad = \"/volume2/Backups/a\"\nkonto = \"backup-a\"\n" +
		"[auth]\ntotp_required_groups = [\"administrators\"]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Backup.Incoming) != 1 || c.Backup.Incoming[0].Name != "A" || c.Backup.Incoming[0].ProtectingShare() != "Backups" ||
		c.Backup.KeyDir != "/etc/ssh/sicherung" || c.Auth.TOTPRequiredGroups[0] != "administrators" {
		t.Fatalf("parsed: %+v %+v", c.Backup, c.Auth)
	}
	d := Defaults()
	if d.Backup.Incoming[0].ProtectingShare() != "Backup-Remote" || d.Auth.TOTPDir != "/etc/nasportal/totp" {
		t.Fatalf("defaults: %+v", d.Backup)
	}
	for _, bad := range []string{
		"[[sicherung.empfang]]\nname = \"A\"\npfad = \"relativ\"\nkonto = \"x\"\n",
		"[[sicherung.empfang]]\nname = \"A\"\npfad = \"/volume1/x\"\nkonto = \"Root;rm\"\n",
		"[auth]\ntotp_dir = \"/\"\n",
		"[auth]\ntotp_issuer = \"a:b\"\n",
	} {
		if _, err := Parse([]byte(bad)); err == nil {
			t.Errorf("accepted: %q", bad)
		}
	}
}

func TestUPSDefaultsAndValidation(t *testing.T) {
	c, err := Parse(Example())
	if err != nil {
		t.Fatal(err)
	}
	u := c.UPS
	if u.Enabled || u.NutHost != "localhost" || u.NutPort != 3493 || u.UPSName != "ups" ||
		len(u.ShutdownOrder) != 2 || u.ShutdownOrder[0] != "vm:homeassistant" || u.ShutdownOrder[1] != "docker" ||
		u.LowBatteryPercent != 30 || u.RuntimeMinSeconds != 300 || u.StatusFile != "/run/ananas/ups.json" {
		t.Errorf("ups defaults: %+v", u)
	}
	if _, err := Parse([]byte("[ups]\nenabled = true\nnut_host = \"192.168.1.5\"\nups_name = \"apc-1\"\nshutdown_order = [\"vm:ha\", \"container:x\", \"docker\"]\n")); err != nil {
		t.Errorf("valid ups: %v", err)
	}
	for name, body := range map[string]string{
		"port":    "nut_port = 0",
		"name":    "ups_name = \"a b\"",
		"host":    "nut_host = \"\"",
		"order":   "shutdown_order = [\"rm -rf\"]",
		"percent": "low_battery_percent = 100",
		"runtime": "runtime_min_seconds = -1",
		"file":    "status_file = \"ups.json\"",
	} {
		if _, err := Parse([]byte("[ups]\n" + body + "\n")); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestPortForwardsDefaultsAndValidation(t *testing.T) {
	c, err := Parse(Example())
	if err != nil {
		t.Fatal(err)
	}
	p := c.PortForwards
	if p.Enabled || len(p.Forwards) != 0 || p.StatusFile != "/run/ananas/portforwards.json" || p.Interval != 60 || p.DDNSName != "" {
		t.Errorf("defaults: %+v", p)
	}
	ok := "[port_forwards]\nenabled = true\nddns_name = \"home.example.org\"\n" +
		"[[port_forwards.forward]]\nname = \"tunnel\"\nprotocol = \"udp\"\nexternal = 51820\nlease_seconds = 3600\nauto_renew = true\n" +
		"[[port_forwards.forward]]\nname = \"auslosung\"\nprotocol = \"TCP\"\nexternal = 5020\ninternal = 5021\nuntil = \"2026-12-25\"\nenabled = false\n"
	c, err = Parse([]byte(ok))
	if err != nil {
		t.Fatalf("valid: %v", err)
	}
	f := c.PortForwards.Forwards
	if f[0].Protocol != "UDP" || f[0].Internal != 51820 || f[1].Internal != 5021 || f[1].Enabled == nil || *f[1].Enabled {
		t.Errorf("forwards: %+v", f)
	}
	one := "[[port_forwards.forward]]\nname = \"a\"\nprotocol = \"TCP\"\nexternal = 80\n"
	for name, body := range map[string]string{
		"protocol": "[[port_forwards.forward]]\nname = \"a\"\nprotocol = \"ICMP\"\nexternal = 80\n",
		"port":     "[[port_forwards.forward]]\nname = \"a\"\nprotocol = \"TCP\"\nexternal = 0\n",
		"name":     "[[port_forwards.forward]]\nname = \"a b\"\nprotocol = \"TCP\"\nexternal = 80\n",
		"twice":    one + one,
		"lease":    one + "lease_seconds = -5\n",
		"target":   one + "target = \"8.8.8.8\"\n",
		"until":    one + "until = \"25.12.2026\"\n",
		"ddns":     "[port_forwards]\nddns_name = \"not a name\"\n",
		"file":     "[port_forwards]\nstatus_file = \"x.json\"\n",
		"interval": "[port_forwards]\ninterval_seconds = 1\n",
	} {
		if !strings.HasPrefix(body, "[port_forwards]") {
			body = "[port_forwards]\n" + body
		}
		if _, err := Parse([]byte(body)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestClientBackupDefaultsAndValidation(t *testing.T) {
	c := Defaults()
	if c.ClientBackup.Enabled {
		t.Fatal("PC backup must be off by default")
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, mut := range map[string]func(*Config){
		"port":     func(c *Config) { c.ClientBackup.Port = 80 },
		"listen":   func(c *Config) { c.ClientBackup.Listen = "8.8.8.8" },
		"host":     func(c *Config) { c.ClientBackup.ServerHost = "a b;c" },
		"repo_dir": func(c *Config) { c.ClientBackup.RepoDir = "relative" },
		"daily":    func(c *Config) { c.ClientBackup.KeepDaily = 0 },
		"stale":    func(c *Config) { c.ClientBackup.StaleDays = 0 },
	} {
		c := Defaults()
		mut(&c)
		if err := c.Validate(); err == nil {
			t.Errorf("%s: invalid value accepted", name)
		}
	}
}

func TestHostingSecurityKeys(t *testing.T) {
	c, err := Parse([]byte("[hosting]\nenabled = true\ntenant_public = true\nmax_site_ram_mb = 2048\nmax_site_cpus = 2\nsftp = true\nsftp_bind = \"192.168.1.52\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	h := c.Hosting
	if !h.TenantPublic || h.MaxSiteRAMMB != 2048 || h.MaxSiteCPUs != 2 || h.SFTPBind != "192.168.1.52" {
		t.Errorf("%+v", h)
	}
	d := Defaults().Hosting
	if d.TenantPublic || d.SFTPBind != "" || d.MaxSiteRAMMB != 0 {
		t.Errorf("defaults must be closed: %+v", d)
	}
	for _, bad := range []string{"sftp_bind = \"evil\"", "sftp_bind = \"::1\"", "max_site_ram_mb = -5", "max_site_cpus = 1000"} {
		if _, err := Parse([]byte("[hosting]\nenabled = true\n" + bad + "\n")); err == nil {
			t.Errorf("%s must be refused", bad)
		}
	}
	if _, err := Parse([]byte("[hosting]\nenabled = true\nmax_site_ram_mb = -1\nmax_site_cpus = -1\n")); err != nil {
		t.Errorf("-1 means no cap: %v", err)
	}
}
