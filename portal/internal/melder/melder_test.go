package melder

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nasportal/internal/model"
)

const cfgText = `# nasmelder – Konfiguration
hostname = ""
interval = "5m"

[notify]
min_level = "warn"

[ntfy]
enabled = false
# Server und Thema.
url = "https://ntfy.sh"
topic = ""
token_file = ""
tags = ["nas"]
click = ""
timeout = "20s"

[ntfy.priority]
ok = 2
critical = 5

[mail]
enabled = false
host = ""
port = 587
security = ""
username = ""
password_file = "/etc/nasmelder/smtp-passwort"
from = ""
to = [
  "alt@example.org",
  "zweit@example.org",
]
timeout = "30s"

[checks.smart]
enabled = true
devices = []
`

func TestParseAndApply(t *testing.T) {
	ch, sec, err := ParseChannels([]byte(cfgText))
	if err != nil {
		t.Fatal(err)
	}
	if ch.Ntfy.URL != "https://ntfy.sh" || len(ch.Mail.To) != 2 || sec.PasswordFile != DefaultPasswordFile || sec.TokenFile != "" {
		t.Fatalf("parsed: %+v %+v", ch, sec)
	}
	ch.Ntfy = model.MelderNtfy{Enabled: true, URL: "https://ntfy.example.org", Topic: "nas-nas1_x1", Tags: []string{"nas", "floppy_disk"},
		Click: "https://nas1.local:5001/"}
	ch.Mail = model.MelderMail{Enabled: true, Host: "smtp.example.org", Port: 465, Security: "tls", Username: "nas@example.org",
		From: "NAS <nas@example.org>", To: []string{"alice@example.org"}}
	ch.Mail.From = "nas@example.org"
	if err := Validate(ch, true, true); err != nil {
		t.Fatal(err)
	}
	out, err := Apply([]byte(cfgText), ch, DefaultTokenFile, DefaultPasswordFile)
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	for _, want := range []string{"# Server und Thema.", `timeout = "20s"`, "[ntfy.priority]\nok = 2", `timeout = "30s"`,
		"[checks.smart]\nenabled = true", `topic = "nas-nas1_x1"`, `to = ["alice@example.org"]`, "port = 465",
		`token_file = "/etc/nasmelder/ntfy-token"`} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in\n%s", want, s)
		}
	}
	if strings.Contains(s, "zweit@example.org") {
		t.Error("old multi-line array left over")
	}
	// only the managed lines changed: same number of comment lines
	if strings.Count(s, "#") != strings.Count(cfgText, "#") {
		t.Error("comments changed")
	}
	// idempotent
	out2, err := Apply(out, ch, DefaultTokenFile, DefaultPasswordFile)
	if err != nil || string(out2) != s {
		t.Fatalf("second apply differs: %v", err)
	}
}

func TestApplyMissingSections(t *testing.T) {
	ch := model.MelderChannels{Ntfy: model.MelderNtfy{Enabled: true, URL: "https://ntfy.sh", Topic: "abc"},
		Mail: model.MelderMail{Port: 587}}
	out, err := Apply([]byte("interval = \"5m\"\n\n[ntfy.priority]\nok = 2\n"), ch, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "[ntfy]\nenabled = true") || !strings.Contains(string(out), "[mail]\nenabled = false") {
		t.Fatalf("sections not appended:\n%s", out)
	}
}

func TestValidate(t *testing.T) {
	good := model.MelderChannels{Ntfy: model.MelderNtfy{URL: "https://ntfy.sh"}, Mail: model.MelderMail{Port: 587}}
	if err := Validate(good, false, false); err != nil {
		t.Fatal(err)
	}
	bad := []func(c *model.MelderChannels){
		func(c *model.MelderChannels) { c.Ntfy.Enabled = true },                        // no topic
		func(c *model.MelderChannels) { c.Ntfy.Topic = "a/b" },                         // bad topic
		func(c *model.MelderChannels) { c.Ntfy.URL = "ftp://x" },                       // bad scheme
		func(c *model.MelderChannels) { c.Ntfy.URL = "https://u:p@x" },                 // credentials in URL
		func(c *model.MelderChannels) { c.Ntfy.Tags = []string{"a\nb"} },               // control char
		func(c *model.MelderChannels) { c.Ntfy.Token = "tk_ab cd" },                    // space in token
		func(c *model.MelderChannels) { c.Mail.Port = 0 },                              // port
		func(c *model.MelderChannels) { c.Mail.Security = "ssl" },                      // security
		func(c *model.MelderChannels) { c.Mail.To = []string{"x@y\r\nBcc: z@w"} },      // header injection
		func(c *model.MelderChannels) { c.Mail.Host = "smtp.example.org\"\nevil = 1" }, // TOML injection
		func(c *model.MelderChannels) {
			c.Mail = model.MelderMail{Enabled: true, Host: "h", Port: 587, From: "a@b", To: []string{"c@d"}, Username: "u"}
		}, // user without password
	}
	for i, f := range bad {
		c := good
		f(&c)
		if err := Validate(c, false, false); model.KindOf(err) != model.KindInvalid {
			t.Errorf("case %d accepted", i)
		}
	}
}

func TestReadStatus(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "zustand.json")
	if st := ReadStatus(p, time.Now()); st.Available || st.Error == "" || st.Checks == nil {
		t.Fatalf("missing file: %+v", st)
	}
	os.WriteFile(p, []byte(`{"version":1,"host":"nas1","generated":"2026-11-28T10:00:00+01:00","level":"warn",
"counts":{"ok":9,"warn":1},"notify":{"channels":["ntfy"],"min_level":"warn"},
"checks":[{"key":"smart.sda","check":"smart","check_label":"SMART","level":"warn","title":"SSD 56 °C",
"since":"2026-11-28T09:40:00+01:00","last_check":"2026-11-28T10:00:00+01:00","notified":"warn"}]}`), 0o644)
	now, _ := time.Parse(time.RFC3339, "2026-11-28T10:01:30+01:00")
	st := ReadStatus(p, now)
	if !st.Available || st.Age != 90 || len(st.Checks) != 1 || st.Checks[0].Level != "warn" || st.Counts["warn"] != 1 {
		t.Fatalf("status: %+v", st)
	}
}
