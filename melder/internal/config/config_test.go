package config

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"nasmelder/internal/model"
)

// The example configuration documents the defaults: it must decode to
// exactly Defaults().
func TestExampleEqualsDefaults(t *testing.T) {
	cfg, err := Parse(Example)
	if err != nil {
		t.Fatal(err)
	}
	if def := Defaults(); !reflect.DeepEqual(cfg, def) {
		t.Errorf("example.toml differs from Defaults():\n got  %+v\n want %+v", cfg, def)
	}
	if err := Defaults().Validate(); err != nil {
		t.Errorf("defaults invalid: %v", err)
	}
}

// Every key of the example must be uncommented (no hidden option) except
// the backup example block.
func TestExampleMentionsAllSections(t *testing.T) {
	for _, s := range []string{"[notify]", "[ntfy]", "[ntfy.priority]", "[mail]", "[checks.smart]", "[checks.filesystem]",
		"[checks.btrfs]", "[checks.systemd]", "[checks.snapshots]", "[checks.hardware]", "[checks.updates]",
		"[checks.docker]", "[checks.vms]", "[checks.logins]", "[checks.certificates]", "[checks.backup]", "# [[checks.backup.path]]"} {
		if !strings.Contains(Example, s+"\n") {
			t.Errorf("example lacks %s", s)
		}
	}
}

func TestUnknownKeysRejected(t *testing.T) {
	for _, text := range []string{
		"intervall = \"5m\"\n",
		"[checks.smart]\ntemp_warning = 50\n",
		"[ntfy]\ntopik = \"x\"\n",
	} {
		_, err := Parse(text)
		if err == nil || !strings.Contains(err.Error(), "unknown keys") {
			t.Errorf("%q: err = %v", text, err)
		}
	}
}

func TestParseOverrides(t *testing.T) {
	cfg, err := Parse(`
interval = "10m"
[notify]
min_level = "critical"
quiet_hours = ""
daily_report = "07:30"
[mail]
enabled = true
host = "smtp.strato.de"
port = 465
username = "nas@example.org"
from = "nas@example.org"
to = ["alice@example.org"]
[checks.smart]
enabled = false
[checks.btrfs]
scrub_max_age = "35d"
[[checks.backup.path]]
name = "Kopia"
path = "/var/lib/kopia/stamp"
max_age = "1d12h"
`)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Interval.D() != 10*time.Minute || cfg.Notify.MinLevel != model.Critical || cfg.Notify.QuietHours.Set {
		t.Errorf("global: %+v", cfg.Notify)
	}
	if cfg.Notify.DailyReport.String() != "07:30" || cfg.Mail.TLSMode() != "tls" {
		t.Errorf("report %q mode %q", cfg.Notify.DailyReport, cfg.Mail.TLSMode())
	}
	if cfg.Checks.Smart.Enabled || cfg.Checks.Btrfs.ScrubMaxAge.D() != 35*24*time.Hour {
		t.Error("checks")
	}
	p := cfg.Checks.Backup.Paths
	if len(p) != 1 || p[0].MaxAge.D() != 36*time.Hour || p[0].Level != model.Warn {
		t.Errorf("backup: %+v", p)
	}
	// Untouched sections keep their defaults.
	if cfg.Checks.Filesystem.Warn != 85 || len(cfg.Checks.Systemd.MustRun) != 6 {
		t.Error("defaults lost")
	}
}

func TestValidation(t *testing.T) {
	cases := map[string]string{
		"interval = \"10s\"":                                                     "interval",
		"[notify]\nmin_level = \"ok\"":                                           "min_level",
		"[notify]\ndaily_report = \"07:30\"":                                     "daily_report",
		"[ntfy]\nenabled = true":                                                 "ntfy.topic",
		"[ntfy]\nenabled = true\ntopic = \"a\"\nurl = \"ftp://x\"":               "ntfy.url",
		"[ntfy.priority]\nwarn = 7":                                              "ntfy.priority",
		"[mail]\nenabled = true\nhost = \"h\"\nfrom = \"a@b\"":                   "mail.to",
		"[mail]\nsecurity = \"ssl\"":                                             "mail.security",
		"[checks.filesystem]\nwarn = 96":                                         "checks.filesystem",
		"[checks.smart]\ntemp_warn = 70":                                         "temp_warn",
		"[checks.smart]\npending_warn = 20":                                      "pending",
		"[checks.logins]\nsources = [\"ftp\"]":                                   "sources",
		"[checks.logins]\ncritical_threshold = 5":                                "critical_threshold",
		"[checks.certificates]\ncrit_days = 30":                                  "crit_days",
		"[checks.updates]\ninterval = \"10m\"":                                   "checks.updates",
		"[[checks.backup.path]]\nname = \"x\"\npath = \"rel\"\nmax_age = \"1h\"": "checks.backup",
		"[notify]\nquiet_hours = \"22-7\"":                                       "time of day",
		"[checks.btrfs]\nscrub_max_age = \"vierzig Tage\"":                       "duration",
		"[[checks.backup.path]]\nname = \"x\"\npath = \"/a\"\nmax_age = \"1h\"\n[[checks.backup.path]]\nname = \"x\"\npath = \"/b\"\nmax_age = \"1h\"": "duplicated",
	}
	for text, sub := range cases {
		_, err := Parse(text)
		if err == nil || !strings.Contains(err.Error(), sub) {
			t.Errorf("%q: err = %v, want %q", text, err, sub)
		}
	}
}

func TestDurations(t *testing.T) {
	for s, d := range map[string]time.Duration{"90s": 90 * time.Second, "5m": 5 * time.Minute, "40d": 40 * 24 * time.Hour,
		"1d12h": 36 * time.Hour, "0": 0} {
		got, err := ParseDuration(s)
		if err != nil || got != d {
			t.Errorf("%q: %v %v", s, got, err)
		}
	}
	for _, s := range []string{"", "d", "-1d", "5 Minuten"} {
		if _, err := ParseDuration(s); err == nil {
			t.Errorf("%q accepted", s)
		}
	}
	for d, s := range map[time.Duration]string{40 * 24 * time.Hour: "40d", 5 * time.Minute: "5m", 6 * time.Hour: "6h", 90 * time.Second: "1m30s", 0: "0"} {
		if got := FormatDuration(d); got != s {
			t.Errorf("FormatDuration(%v) = %q, want %q", d, got, s)
		}
	}
}

func TestQuietHours(t *testing.T) {
	var r ClockRange
	if err := r.UnmarshalText([]byte("22:00-07:00")); err != nil {
		t.Fatal(err)
	}
	at := func(h, m int) bool { return r.Contains(time.Date(2026, 11, 28, h, m, 0, 0, time.UTC)) }
	if !at(22, 0) || !at(23, 59) || !at(0, 0) || !at(6, 59) || at(7, 0) || at(12, 0) || at(21, 59) {
		t.Error("overnight window")
	}
	if err := r.UnmarshalText([]byte("12:00-13:30")); err != nil {
		t.Fatal(err)
	}
	if !at(12, 0) || !at(13, 29) || at(13, 30) || at(11, 59) {
		t.Error("daytime window")
	}
	if r.String() != "12:00-13:30" {
		t.Error(r.String())
	}
	if err := r.UnmarshalText([]byte("07:00-07:00")); err == nil {
		t.Error("empty window accepted")
	}
	var empty ClockRange
	if empty.Contains(time.Now()) {
		t.Error("unset window contains time")
	}
}

func TestPriorities(t *testing.T) {
	p := Defaults().Ntfy.Priority
	if p.For(model.Critical) != 5 || p.For(model.Warn) != 4 || p.For(model.Info) != 3 || p.For(model.OK) != 2 {
		t.Error(p)
	}
}

func TestWebhookURL(t *testing.T) {
	for url, ok := range map[string]bool{
		"https://example.org/hook?k=v":      true,
		"http://192.168.1.52:8123/api/w":    true,
		"http://10.213.218.1/x":             true,
		"http://127.0.0.1:9/x":              true,
		"http://[::1]:9/x":                  true,
		"http://homeassistant.local:8123/x": true,
		"http://nas/x":                      true,
		"http://example.org/x":              false,
		"http://8.8.8.8/x":                  false,
		"ftp://192.168.1.1/x":               false,
		"https://user:pw@example.org/x":     false,
		"https://":                          false,
		"":                                  false,
	} {
		if err := ValidateWebhookURL(url); (err == nil) != ok {
			t.Errorf("%q: err = %v, want ok=%v", url, err, ok)
		}
	}
}

func TestWebhookSyslogValidation(t *testing.T) {
	for text, frag := range map[string]string{
		"[webhook]\nenabled = true\n":                                        "webhook.url",
		"[webhook]\nenabled = true\nurl = \"http://example.org/\"\n":         "local network",
		"[webhook]\nenabled = true\nurl = \"https://e.org/\"\nretries = 9\n": "retries",
		"[syslog]\nenabled = true\nnetwork = \"udp\"\n":                      "syslog.address",
		"[syslog]\nenabled = true\nfacility = \"foo\"\n":                     "facility",
		"[checks.restore_test]\nmax_age = \"1h\"\n":                          "restore_test",
		"[checks.app_dump]\nmax_age = \"1m\"\n":                              "app_dump",
		"[checks.port_forwards]\nmax_age = \"1m\"\n":                         "port_forwards",
		"[checks.port_forwards]\nfile = \"\"\n":                              "port_forwards",
		"[checks.raid]\nmax_age = \"1m\"\n":                                  "checks.raid",
		"[checks.quotas]\nfile = \"\"\n":                                     "checks.quotas",
		"[checks.power]\nfile = \"\"\n":                                      "checks.power",
		"[checks.power]\nmax_age = \"1m\"\n":                                 "checks.power",
	} {
		if _, err := Parse(text); err == nil || !strings.Contains(err.Error(), frag) {
			t.Errorf("%q: err = %v, want %q", text, err, frag)
		}
	}
	if _, err := Parse("[webhook]\nenabled = true\nurl = \"https://e.org/x\"\n[syslog]\nenabled = true\n"); err != nil {
		t.Error(err)
	}
}
