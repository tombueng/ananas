package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	_ "time/tzdata"

	"nasmelder/internal/config"
)

func TestMain(m *testing.M) {
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		panic(err)
	}
	time.Local = loc
	os.Exit(m.Run())
}

func runCLI(args ...string) (int, string, string) {
	var out, errb strings.Builder
	code := realMain(args, &out, &errb)
	return code, out.String(), errb.String()
}

func TestCheckWithTestdata(t *testing.T) {
	code, out, errs := runCLI("--config", "../../testdata/config.toml", "check", "--testdata", "../../testdata")
	if code != exitCritical {
		t.Fatalf("exit %d, stderr %s", code, errs)
	}
	for _, s := range []string{"nasmelder " + version + " – nas1, 28.11.2026 10:00:00", "Laufwerke (SMART)", "KRITISCH  Dienst nginx.service läuft nicht",
		"36 Einträge: 25 OK, 3 Info, 7 Warnungen, 1 kritisch"} {
		if !strings.Contains(out, s) {
			t.Errorf("%q missing in output:\n%s", s, out)
		}
	}
	// Flags after the command work too; JSON output.
	code, out, _ = runCLI("check", "--json", "--testdata", "../../testdata", "--config", "../../testdata/config.toml")
	if code != exitCritical {
		t.Fatalf("json exit %d", code)
	}
	var res checkOutput
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatal(err)
	}
	if res.Host != "nas1" || len(res.Results) != 36 || res.Level.String() != "critical" {
		t.Errorf("json: %s %d %v", res.Host, len(res.Results), res.Level)
	}
}

func TestCheckDebug(t *testing.T) {
	_, _, errs := runCLI("--config", "../../testdata/config.toml", "check", "--testdata", "../../testdata", "--debug")
	if !strings.Contains(errs, "debug: SMART: /dev/sdb übersprungen (/dev/sdb: Unknown USB bridge [0xf400:0xf400 (0x100)])") {
		t.Errorf("stderr:\n%s", errs)
	}
	_, _, errs = runCLI("--config", "../../testdata/config.toml", "check", "--testdata", "../../testdata")
	if strings.Contains(errs, "debug:") {
		t.Errorf("debug output without --debug:\n%s", errs)
	}
}

func TestCheckExitCodes(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.toml")
	// Only the certificate check (12 days left → warning).
	os.WriteFile(cfg, []byte(`hostname = "x"
[checks.smart]
enabled = false
[checks.filesystem]
enabled = false
[checks.btrfs]
enabled = false
[checks.systemd]
enabled = false
[checks.snapshots]
enabled = false
[checks.hardware]
enabled = false
[checks.updates]
enabled = false
[checks.docker]
enabled = false
[checks.vms]
enabled = false
[checks.logins]
enabled = false
`), 0o644)
	code, out, _ := runCLI("--config", cfg, "check", "--testdata", "../../testdata", "-v")
	if code != exitWarn || !strings.Contains(out, "Schlüssel: certificates./etc/ssl/ha.example.org/rsa-fullchain.pem") {
		t.Errorf("exit %d:\n%s", code, out)
	}
}

func TestCommands(t *testing.T) {
	code, out, _ := runCLI("example-config")
	if code != 0 || out != config.Example {
		t.Error("example-config")
	}
	code, out, _ = runCLI("version")
	if code != 0 || !strings.HasPrefix(out, "nasmelder "+version+" (go") || !strings.Contains(out, "GPL-3.0-or-later") {
		t.Errorf("version: %q", out)
	}
	if code, _, errs := runCLI("frobnicate"); code != exitError || !strings.Contains(errs, "unknown command") {
		t.Errorf("unknown: %d %q", code, errs)
	}
	if code, _, _ := runCLI(); code != exitError {
		t.Error("no command")
	}
	if code, _, errs := runCLI("--config", "/nonexistent/x.toml", "check"); code != exitError || !strings.Contains(errs, "no such file") {
		t.Errorf("explicit missing config: %d %q", code, errs)
	}
	bad := filepath.Join(t.TempDir(), "bad.toml")
	os.WriteFile(bad, []byte("[checks.smart]\ntemp_warnung = 50\n"), 0o644)
	if code, _, errs := runCLI("-c", bad, "check"); code != exitError || !strings.Contains(errs, "unknown keys: checks.smart.temp_warnung") {
		t.Errorf("bad config: %d %q", code, errs)
	}
	if code, _, errs := runCLI("--config", bad, "test-ntfy"); code != exitError || !strings.Contains(errs, "unknown key") {
		t.Errorf("test-ntfy bad config: %d %q", code, errs)
	}
	empty := filepath.Join(t.TempDir(), "empty.toml")
	os.WriteFile(empty, nil, 0o644)
	if code, _, errs := runCLI("--config", empty, "test-ntfy"); code != exitError || !strings.Contains(errs, "ntfy.topic") {
		t.Errorf("test-ntfy without topic: %d %q", code, errs)
	}
	if code, _, errs := runCLI("--config", empty, "test-mail"); code != exitError || !strings.Contains(errs, "mail.host") {
		t.Errorf("test-mail without host: %d %q", code, errs)
	}
}

func TestRunOnceWithTestdata(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.toml")
	os.WriteFile(cfg, []byte(`hostname = "nas1"
state_file = "`+filepath.Join(dir, "lib", "state.json")+`"
status_file = "`+filepath.Join(dir, "run", "zustand.json")+`"
`), 0o644)
	code, _, errs := runCLI("--config", cfg, "run", "--once", "--testdata", "../../testdata")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errs)
	}
	// One run reports nothing: problems must last (critical_delay 5m,
	// warn_delay 2h) before they are sent.
	if !strings.Contains(errs, "channels: none (log only)") || strings.Contains(errs, "notification") {
		t.Errorf("log:\n%s", errs)
	}
	for _, p := range []string{"lib/state.json", "run/zustand.json"} {
		if _, err := os.Stat(filepath.Join(dir, p)); err != nil {
			t.Error(err)
		}
	}
}

func TestTestChannelWebhook(t *testing.T) {
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
	}))
	defer srv.Close()
	cfgFile := filepath.Join(t.TempDir(), "c.toml")
	os.WriteFile(cfgFile, []byte("hostname = \"testnas\"\n[webhook]\nurl = \""+srv.URL+"/secret-path-1234\"\n"), 0o644)
	code, out, errs := runCLI("--config", cfgFile, "test-channel", "webhook")
	if code != exitOK || !strings.Contains(errs, "enabled = false") {
		t.Fatalf("code %d, stderr %q", code, errs)
	}
	if strings.Contains(out, "secret-path-1234") {
		t.Errorf("output shows the URL path: %q", out)
	}
	if !strings.Contains(string(body), `"host":"testnas"`) || !strings.Contains(string(body), `"severity":"info"`) {
		t.Errorf("body %s", body)
	}
	if code, _, errs := runCLI("--config", cfgFile, "test-channel"); code != exitError || !strings.Contains(errs, "needs one channel") {
		t.Errorf("no name: %d %q", code, errs)
	}
	if code, _, errs := runCLI("--config", cfgFile, "test-channel", "pigeon"); code != exitError || !strings.Contains(errs, "unknown channel") {
		t.Errorf("unknown: %d %q", code, errs)
	}
	empty := filepath.Join(t.TempDir(), "e.toml")
	os.WriteFile(empty, nil, 0o644)
	if code, _, errs := runCLI("--config", empty, "test-channel", "webhook"); code != exitError || !strings.Contains(errs, "webhook.url") {
		t.Errorf("no url: %d %q", code, errs)
	}
}
