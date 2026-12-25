package check

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"nasmelder/internal/model"
	"nasmelder/internal/sys"
)

// ---- updates ----

func TestParseApt(t *testing.T) {
	r := ParseApt(readTestdata(t, "apt-get-s-dist-upgrade.txt"))
	if len(r.Upgrades) != 7 {
		t.Errorf("upgrades %d: %v", len(r.Upgrades), r.Upgrades)
	}
	sec := strings.Join(r.Security, " ")
	if len(r.Security) != 5 || !strings.Contains(sec, "libssl3t64") || strings.Contains(sec, "tzdata") || strings.Contains(sec, "base-files") {
		t.Errorf("security %v", r.Security)
	}
	if n := ParseApt(readTestdata(t, "apt-get-s-none.txt")); len(n.Upgrades) != 0 {
		t.Errorf("none: %v", n)
	}
	ubuntu := "Inst libc6 [2.39-0ubuntu8.5] (2.39-0ubuntu8.6 Ubuntu:24.04/noble-updates, Ubuntu:24.04/noble-security [amd64])\nRemv foo [1.0]\n"
	if u := ParseApt([]byte(ubuntu)); len(u.Security) != 1 || u.Removals != 1 {
		t.Errorf("ubuntu: %+v", u)
	}
}

func TestUpdatesCacheGraceAndReboot(t *testing.T) {
	f := fake(t)
	if f.Texts == nil {
		f.Texts = map[string]string{}
	}
	f.Texts[unattendedLog] = "2026-12-03 00:02:03 INFO Erlaubte Ursprünge sind: x\n2026-12-03 00:02:06 INFO Es wurden keine Pakete gefunden\n"
	c := &Updates{Cfg: defaults().Updates}
	env := envOf(f)
	rs := run(t, c, env)
	want(t, rs, "updates", model.Info, "7 Updates", "5 Sicherheit")
	want(t, rs, "updates.reboot", model.Info, "linux-image-6.12.63+deb13-amd64")
	want(t, rs, "updates.lists", model.OK, "28.11.2026 06:31")
	if n := countCalls(f, "apt-get"); n != 1 {
		t.Fatalf("apt-get called %d times", n)
	}

	// Two hours later: cached result, no new apt run.
	f.Time = f.Time.Add(2 * time.Hour)
	env.Now = f.Time
	run(t, c, env)
	if n := countCalls(f, "apt-get"); n != 1 {
		t.Errorf("apt-get called again within the interval (%d)", n)
	}

	// 25 hours: security updates exceed the grace period; apt runs again
	// (interval 6 h) and keeps the original "since".
	f.Time = f.Time.Add(23 * time.Hour)
	env.Now = f.Time
	rs = run(t, c, env)
	want(t, rs, "updates", model.Warn, "5 Sicherheitsupdates seit 25 Std. nicht eingespielt", "offen seit 28.11.2026 10:00", "Es wurden keine Pakete gefunden")
	if n := countCalls(f, "apt-get"); n != 2 {
		t.Errorf("apt-get calls = %d, want 2", n)
	}
	// reboot-required older than 48 h → warning.
	f.Time = f.Time.Add(24 * time.Hour)
	env.Now = f.Time
	want(t, run(t, c, env), "updates.reboot", model.Warn, "ausstehend")

	// The memory survives a JSON round trip (state.json).
	b, _ := json.Marshal(env.Memory)
	var mem map[string]json.RawMessage
	if err := json.Unmarshal(b, &mem); err != nil || !strings.Contains(string(mem["updates"]), "security_since") {
		t.Errorf("memory: %s", b)
	}
}

func countCalls(f *sys.Fake, prog string) int {
	n := 0
	for _, c := range f.Calls() {
		if strings.HasPrefix(c, prog+" ") {
			n++
		}
	}
	return n
}

func TestUpdatesRerunAfterDpkgChange(t *testing.T) {
	f := fake(t)
	if f.Mtimes == nil {
		f.Mtimes = map[string]time.Time{}
	}
	c := &Updates{Cfg: defaults().Updates}
	env := envOf(f)
	run(t, c, env)
	f.Time = f.Time.Add(10 * time.Minute)
	env.Now = f.Time
	run(t, c, env)
	if n := countCalls(f, "apt-get"); n != 1 {
		t.Fatalf("cached run expected, apt-get calls = %d", n)
	}
	// dpkg installed something after the cached simulation: ask apt again at once
	f.Mtimes["/var/lib/dpkg/status"] = f.Time
	f.Time = f.Time.Add(time.Minute)
	env.Now = f.Time
	run(t, c, env)
	if n := countCalls(f, "apt-get"); n != 2 {
		t.Errorf("apt-get calls after dpkg change = %d, want 2", n)
	}
}

func TestUpdatesErrorsAndIsolation(t *testing.T) {
	f := emptyFake()
	f.Commands = []sys.FakeCommand{{Args: []string{"apt-get", "-s", "-q", "-o", "Debug::NoLocking=true", "dist-upgrade"},
		Exit: 100, Stderr: "E: Could not open lock file\nE: Unable to lock directory"}}
	c := &Updates{Cfg: defaults().Updates}
	env := envOf(f)
	rs := run(t, c, env)
	want(t, rs, "updates", model.Warn, "Code 100", "lock file")
	want(t, rs, "updates.reboot", model.OK)
	if _, ok := rs["updates.lists"]; ok {
		t.Error("no apt lists: no lists result expected")
	}
	// Errors are retried after one hour, not after six.
	f.Time = f.Time.Add(61 * time.Minute)
	env.Now = f.Time
	run(t, c, env)
	if n := countCalls(f, "apt-get"); n != 2 {
		t.Errorf("retry: %d calls", n)
	}

	// Package lists not refreshed for 10 days.
	g := fake(t)
	g.Time = g.Time.Add(10 * 24 * time.Hour)
	want(t, run(t, c, envOf(g)), "updates.lists", model.Warn, "apt-daily.timer")
}

// ---- docker ----

func TestDockerParseAndEvaluate(t *testing.T) {
	cs, err := ParseContainers(readTestdata(t, "docker-containers.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 11 || cs[0].Name() != "paperless-webserver-1" || cs[0].HealthStatus() != "healthy" {
		t.Fatalf("parse: %d %q %q", len(cs), cs[0].Name(), cs[0].HealthStatus())
	}
	if code := cs[7].ExitCode(); code != 1 {
		t.Errorf("exit code %d", code)
	}
	c := &Docker{Cfg: defaults().Docker}
	c.Cfg.Expected = []string{"paperless-webserver-1", "paperless-db-1", "homeassistant-matter"}
	rs := run(t, c, envOf(fake(t)))
	want(t, rs, "docker.teddycloud", model.Warn, "funktioniert aber nicht", "Protokollauszug des Containers")
	want(t, rs, "docker.immich_machine_learning", model.Warn, "abgestürzt (Code 1)", "on-failure:5, 5 Versuche")
	want(t, rs, "docker.homeassistant-matter", model.Warn, "fehlt")
	if _, ok := rs["docker.paperless-consume-once"]; ok {
		t.Error("one-shot container with exit 0 and policy no must not be reported")
	}
	if len(rs) != 3 {
		t.Errorf("got %d results", len(rs))
	}
	c.Cfg.Ignore = []string{"teddycloud", "immich_machine_learning", "homeassistant-matter"}
	want(t, run(t, c, envOf(fake(t))), "docker", model.OK, "11 Container", "davon 9 laufend")
}

func TestDockerHealthFieldAndStates(t *testing.T) {
	cs := []Container{
		{ID: "a", Names: []string{"/new-api"}, State: "running", Status: "Up 1 hour", Health: &struct {
			Status string `json:"Status"`
		}{"unhealthy"}},
		{ID: "b", Names: []string{"/loop"}, State: "restarting", Status: "Restarting (1) 5 seconds ago"},
		{ID: "c", Names: []string{"/stopped-by-hand"}, State: "exited", Status: "Exited (137) 4 months ago"},
		{ID: "d", Names: []string{"/paused"}, State: "paused", Status: "Up 2 days (Paused)"},
		{ID: "e", Names: []string{"/starting"}, State: "running", Status: "Up 10 seconds (health: starting)"},
		{ID: "f", Names: []string{"/mountfail"}, State: "exited", Status: "Exited (127) 3 minutes ago"},
		{ID: "g", Names: []string{"/oom"}, State: "exited", Status: "Exited (137) 1 hour ago"},
	}
	inspect := func(id string) (*Inspect, error) {
		in := &Inspect{}
		switch id {
		case "c": // docker stop of an unless-stopped container
			in.HostConfig.RestartPolicy.Name = "unless-stopped"
			in.State.ExitCode = 137
		case "f": // start failed: Docker does not retry
			in.HostConfig.RestartPolicy.Name = "always"
			in.State.ExitCode = 127
			in.State.Error = "error while creating mount source path '/volume1/docker/x':\nmkdir: read-only file system"
		case "g": // on-failure:3 used up
			in.HostConfig.RestartPolicy.Name = "on-failure"
			in.HostConfig.RestartPolicy.MaximumRetryCount = 3
			in.RestartCount = 3
			in.State.ExitCode = 137
			in.State.OOMKilled = true
		}
		return in, nil
	}
	c := &Docker{Cfg: defaults().Docker}
	c.Cfg.Expected = []string{"paused"}
	m := byKey(t, c.Evaluate(cs, inspect, time.Now()))
	want(t, m, "docker.new-api", model.Warn, "funktioniert aber nicht")
	want(t, m, "docker.loop", model.Warn, "immer wieder ab")
	want(t, m, "docker.paused", model.Warn, "„paused“", "docker unpause")
	want(t, m, "docker.mountfail", model.Warn, "Code 127", "read-only file system", "aufgegeben")
	want(t, m, "docker.oom", model.Warn, "on-failure:3, 3 Versuche", "Speichermangels")
	for _, k := range []string{"docker.starting", "docker.stopped-by-hand"} {
		if _, ok := m[k]; ok {
			t.Errorf("%s must not be reported", k)
		}
	}
	if strings.Contains(m["docker.mountfail"].Text, "\n") {
		t.Error("multi-line error not collapsed")
	}
}

func TestDockerUnreachable(t *testing.T) {
	rs := run(t, &Docker{Cfg: defaults().Docker}, envOf(emptyFake()))
	want(t, rs, "docker", model.Warn, "Docker antwortet nicht", "systemctl status docker")
	if !rs["docker.*"].Keep {
		t.Error("API failure must keep container entries")
	}
}

// ---- logins ----

func TestParseJournal(t *testing.T) {
	fails := ParseJournal(readTestdata(t, "journal.json"), []string{"ssh", "nasportal", "samba"})
	by := map[string]int{}
	ips := map[string]int{}
	for _, f := range fails {
		by[f.Source]++
		ips[f.IP]++
	}
	// SSH: 4 invalid-user connections + 3 failed passwords + 1 closed while
	// authenticating; the accepted login of alice does not count.
	if by["ssh"] != 8 || by["nasportal"] != 2 || by["samba"] != 1 {
		t.Errorf("by source: %v", by)
	}
	if ips["203.0.113.45"] != 4 || ips["198.51.100.23"] != 4 || ips["192.168.1.30"] != 2 || ips["192.168.1.41"] != 1 {
		t.Errorf("by ip: %v", ips)
	}
	// Only selected sources are parsed.
	if f := ParseJournal(readTestdata(t, "journal.json"), []string{"nasportal"}); len(f) != 2 || f[0].User != "alice" {
		t.Errorf("nasportal only: %+v", f)
	}
}

func TestParseJournalVariants(t *testing.T) {
	lines := []string{
		// MESSAGE as byte array (journald does this for non-UTF-8 data).
		`{"SYSLOG_IDENTIFIER":"sshd","MESSAGE":[70,97,105,108,101,100,32,112,97,115,115,119,111,114,100,32,102,111,114,32,114,111,111,116,32,102,114,111,109,32,49,46,50,46,51,46,52,32,112,111,114,116,32,53,32,115,115,104,50]}`,
		// Samba JSON audit with IPv6.
		`{"SYSLOG_IDENTIFIER":"smbd","MESSAGE":"JSON Authentication: {\"timestamp\": \"2026-11-28T09:41:12.345678+0100\", \"type\": \"Authentication\", \"Authentication\": {\"version\": {\"major\": 1, \"minor\": 3}, \"status\": \"NT_STATUS_NO_SUCH_USER\", \"remoteAddress\": \"ipv6:fd00::1234:51432\", \"clientAccount\": \"guest\"}}"}`,
		`{"SYSLOG_IDENTIFIER":"smbd","MESSAGE":"JSON Authentication: {\"Authentication\": {\"status\": \"NT_STATUS_OK\", \"remoteAddress\": \"ipv4:10.0.0.1:1\"}}"}`,
		// nasportal with IPv6 and timestamp prefix.
		`{"SYSLOG_IDENTIFIER":"nasportal","MESSAGE":"2026/11/28 09:00:00 login failed user=\"a b\" ip=2001:db8::7: invalid username or password"}`,
		`{"SYSLOG_IDENTIFIER":"cron","MESSAGE":"Failed password for root from 9.9.9.9 port 1 ssh2"}`,
		`not json`,
	}
	fails := ParseJournal([]byte(strings.Join(lines, "\n")), []string{"ssh", "nasportal", "samba"})
	if len(fails) != 3 {
		t.Fatalf("got %+v", fails)
	}
	got := map[string]Failure{}
	for _, f := range fails {
		got[f.Source] = f
	}
	if got["ssh"].IP != "1.2.3.4" || got["ssh"].User != "root" {
		t.Errorf("ssh: %+v", got["ssh"])
	}
	if got["samba"].IP != "fd00::1234" || got["samba"].User != "guest" {
		t.Errorf("samba: %+v", got["samba"])
	}
	if got["nasportal"].IP != "2001:db8::7" || got["nasportal"].User != "a b" {
		t.Errorf("nasportal: %+v", got["nasportal"])
	}
}

// Samba auth_audit as Debian 13 writes it to the journal with
// "logging = systemd file" and "log level = 1 auth_audit:2".
func TestParseJournalSambaDebian(t *testing.T) {
	fails := ParseJournal(readTestdata(t, "journal-samba.json"), []string{"ssh", "nasportal", "samba"})
	if len(fails) != 3 {
		t.Fatalf("want 3 failures, got %+v", fails)
	}
	exp := []Failure{
		{Source: "samba", IP: "192.168.1.30", User: "alice"}, // SYSLOG_IDENTIFIER=smbd, header in a separate entry
		{Source: "samba", IP: "192.168.1.66", User: "admin"}, // only _SYSTEMD_UNIT=smbd.service
		{Source: "samba", IP: "fd00::41", User: "scanner"},   // header and message in one entry, IPv6
	}
	for i := range exp {
		if fails[i] != exp[i] {
			t.Errorf("failure %d: %+v, want %+v", i, fails[i], exp[i])
		}
	}
	// Without the samba source nothing is counted.
	if f := ParseJournal(readTestdata(t, "journal-samba.json"), []string{"ssh"}); len(f) != 0 {
		t.Errorf("samba disabled: %+v", f)
	}
}

func TestLoginsEvaluate(t *testing.T) {
	c := &Logins{Cfg: defaults().Logins}
	rs := run(t, c, envOf(fake(t)))
	want(t, rs, "logins", model.Warn, "11 fehlgeschlagene", "198.51.100.23 (4)", "der letzten Stunde")

	c.Cfg.IgnoreIPs = []string{"192.168.1.30"}
	want(t, run(t, c, envOf(fake(t))), "logins", model.OK, "9 fehlgeschlagene", "Meldeschwelle von 10")

	c.Cfg.IgnoreIPs = nil
	c.Cfg.CriticalThreshold = 11
	want(t, run(t, c, envOf(fake(t))), "logins", model.Critical)

	if windowPhrase(30*time.Minute) != "den letzten 30 Minuten" || windowPhrase(48*time.Hour) != "den letzten 2 Tagen" || windowPhrase(2*time.Hour) != "den letzten 2 Stunden" {
		t.Error("windowPhrase")
	}
	if r := c.Evaluate(nil); r.Level != model.OK || !strings.Contains(r.Title, "Keine") {
		t.Errorf("none: %+v", r)
	}
}

func TestLoginsJournalctlFails(t *testing.T) {
	f := emptyFake()
	c := &Logins{Cfg: defaults().Logins}
	want(t, run(t, c, envOf(f)), "logins", model.Warn, "test data")
}

// ---- full scenario ----

// TestScenario runs every enabled check against testdata/system.toml with
// testdata/config.toml – the same as `nasmelder check --testdata testdata`.
func TestScenario(t *testing.T) {
	cfg := loadScenarioConfig(t)
	f := fake(t)
	env := envOf(f)
	var all []model.Result
	for _, c := range FromConfig(cfg.Checks) {
		rs := c.Run(context.Background(), env)
		for _, r := range rs {
			if strings.Contains(r.Text, "Testdaten: kein Eintrag") {
				t.Errorf("%s: unrecorded command: %s", r.Key, r.Text)
			}
		}
		all = append(all, rs...)
	}
	m := byKey(t, all)
	expect := map[string]model.Level{
		"smart.sdc": model.Warn, "btrfs.stats./mnt/WD Red": model.Warn, "btrfs.scrub./mnt/WD Red": model.Info,
		"systemd.unit.nginx.service": model.Critical, "systemd.failed.certbot.service": model.Warn,
		"updates": model.Info, "updates.reboot": model.Info,
		"docker.teddycloud": model.Warn, "docker.immich_machine_learning": model.Warn,
		"logins": model.Warn, "certificates./etc/ssl/ha.example.org/rsa-fullchain.pem": model.Warn,
	}
	counts := map[model.Level]int{}
	for k, r := range m {
		counts[r.Level]++
		if r.Level >= model.Warn && (r.Impact == "" || r.Action == "") {
			t.Errorf("%s: problem without impact or action", k)
		}
		if lvl, ok := expect[k]; ok {
			if r.Level != lvl {
				t.Errorf("%s: %v, want %v", k, r.Level, lvl)
			}
		} else if r.Level != model.OK {
			t.Errorf("%s: unexpected %v: %s", k, r.Level, r.Title)
		}
	}
	if len(m) != 36 {
		t.Errorf("got %d results, want 36", len(m))
	}
	if model.Worst(all) != model.Critical {
		t.Error("worst level")
	}
}

func TestDockerLogText(t *testing.T) {
	frame := func(stream byte, s string) []byte {
		n := len(s)
		return append([]byte{stream, 0, 0, 0, byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)}, s...)
	}
	b := append(frame(1, "2026-11-30T21:04:05.123456789Z started\n"), frame(2, "2026-11-30T21:04:06.5Z error: no config\n")...)
	if got := DockerLogText(b); got != "2026-11-30 21:04:05 started\n2026-11-30 21:04:06 error: no config" {
		t.Errorf("multiplexed: %q", got)
	}
	if got := DockerLogText([]byte("2026-11-30T21:04:05.1Z tty line\r\n")); got != "2026-11-30 21:04:05 tty line" {
		t.Errorf("tty: %q", got)
	}
}

func TestHAUpdateResults(t *testing.T) {
	f := fake(t)
	if f.Texts == nil {
		f.Texts = map[string]string{}
	}
	c := &HAUpdate{Cfg: defaults().HAUpdate}
	fin := f.Time.Add(-time.Hour).Unix()
	set := func(js string) { f.Texts[c.Cfg.File] = js }
	run := func() map[string]model.Result { return run(t, c, envOf(f)) }

	// no file: nothing reported
	if rs := run(); len(rs) != 0 {
		t.Fatalf("no file: %v", rs)
	}
	set(fmt.Sprintf(`{"finished":%d,"result":"updated","steps":[]}`, fin))
	want(t, run(), "ha_update", model.OK, "Updates eingespielt")
	set(fmt.Sprintf(`{"finished":%d,"result":"failed","backup":"ananas-auto-x","steps":[{"step":"core","name":"core","from":"1","to":"2","ok":false,"error":"boom"}]}`, fin))
	want(t, run(), "ha_update", model.Warn, "fehlgeschlagen", "boom", "ananas-auto-x")
	set(fmt.Sprintf(`{"finished":%d,"result":"rolled_back","steps":[{"step":"addon","name":"a","from":"1","to":"2","ok":false,"error":"x"}]}`, fin))
	want(t, run(), "ha_update", model.Warn, "zurückgerollt")
	set(fmt.Sprintf(`{"finished":%d,"result":"failed_rollback_failed","steps":[]}`, fin))
	want(t, run(), "ha_update", model.Critical, "Zurückrollen")
	// a read-only check keeps the last real result under "previous"
	set(fmt.Sprintf(`{"check_only":true,"result":"check","previous":{"finished":%d,"result":"failed","steps":[],"error":"e"}}`, fin))
	want(t, run(), "ha_update", model.Warn, "fehlgeschlagen")
	// check only, nothing before: nothing
	set(`{"check_only":true,"result":"check"}`)
	if rs := run(); len(rs) != 0 {
		t.Fatalf("check only: %v", rs)
	}
	// stale
	set(fmt.Sprintf(`{"finished":%d,"result":"current","steps":[]}`, f.Time.Add(-10*24*time.Hour).Unix()))
	want(t, run(), "ha_update", model.Warn, "lief seit")
}
