package check

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"nasmelder/internal/config"
	"nasmelder/internal/model"
	"nasmelder/internal/sys"
)

// ---- snapshots ----

func TestParseSnapshotName(t *testing.T) {
	loc := time.Local
	cases := []struct {
		name, share string
		t           time.Time
		ok          bool
	}{
		{"homes.20261128T0900", "homes", time.Date(2026, 11, 28, 9, 0, 0, 0, loc), true},
		{"docker.20261128T0800_1", "docker", time.Date(2026, 11, 28, 8, 0, 0, 0, loc), true},
		{"photo.20261128", "photo", time.Date(2026, 11, 28, 0, 0, 0, 0, loc), true},
		{"a.b.20261128T040000+0100", "a.b", time.Date(2026, 11, 28, 4, 0, 0, 0, time.FixedZone("", 3600)), true},
		{"lost+found", "", time.Time{}, false},
		{"homes.2026112", "", time.Time{}, false},
	}
	for _, tc := range cases {
		share, ts, ok := ParseSnapshotName(tc.name, loc)
		if ok != tc.ok || share != tc.share || !ts.Equal(tc.t) {
			t.Errorf("%s: got %q %v %v", tc.name, share, ts, ok)
		}
	}
}

func TestSnapshotsRun(t *testing.T) {
	c := &Snapshots{Cfg: defaults().Snapshots}
	rs := run(t, c, envOf(fake(t)))
	want(t, rs, "snapshots.homes", model.OK, "28.11.2026 09:00")
	want(t, rs, "snapshots.docker", model.OK)
	want(t, rs, "snapshots.Backup-Remote", model.Warn, "vor 35 Std.", "alle 3 Stunden", "ignore")
	if len(rs) != 6 {
		t.Errorf("got %d results (lost+found must be skipped)", len(rs))
	}
	// btrbk snapshot_create onchange: share unchanged since the snapshot -> no alarm
	f := fake(t)
	f.Commands = append(f.Commands,
		sys.FakeCommand{Args: []string{"btrfs", "subvolume", "show", "/volume1/Backup-Remote"},
			Text: "Backup-Remote\n\tName: \t\t\tBackup-Remote\n\tGeneration: \t\t2174\n\tGen at creation: \t12\n"},
		sys.FakeCommand{Args: []string{"btrfs", "subvolume", "show", "/volume1/.snapshots/Backup-Remote.20261126T2300"},
			Text: ".snapshots/Backup-Remote.20261126T2300\n\tGeneration: \t\t2174\n\tGen at creation: \t2174\n"},
	)
	want(t, run(t, c, envOf(f)), "snapshots.Backup-Remote", model.OK, "unverändert seit 26.11.2026 23:00")
	// changed since then -> warning stays
	f.Commands[len(f.Commands)-1].Text = "\tGeneration: \t\t2100\n\tGen at creation: \t2100\n"
	want(t, run(t, c, envOf(f)), "snapshots.Backup-Remote", model.Warn, "vor 35 Std.")
	// generation raised only by a foreign snapshot (Kopia state): find-new finds nothing -> OK
	f.Commands = append(f.Commands, sys.FakeCommand{Args: []string{"btrfs", "subvolume", "find-new", "/volume1/Backup-Remote", "2100"},
		Text: "transid marker was 2174\n"})
	want(t, run(t, c, envOf(f)), "snapshots.Backup-Remote", model.OK, "unverändert seit 26.11.2026 23:00")
	// find-new shows a written file -> warning
	f.Commands[len(f.Commands)-1].Text = "inode 257 file offset 0 len 4096 disk start 0 offset 0 gen 2150 flags NONE kopia-nas2/x\ntransid marker was 2174\n"
	want(t, run(t, c, envOf(f)), "snapshots.Backup-Remote", model.Warn, "vor 35 Std.")
	c.Cfg.Ignore = []string{"Backup-Remote"}
	if _, ok := run(t, c, envOf(fake(t)))["snapshots.Backup-Remote"]; ok {
		t.Error("ignored prefix reported")
	}
	c.Cfg.Dir = "/volume9/.snapshots"
	want(t, run(t, c, envOf(fake(t))), "snapshots", model.Warn, "fehlt")
}

// ---- hardware ----

func TestHardware(t *testing.T) {
	c := &Hardware{Cfg: defaults().Hardware}
	rs := run(t, c, envOf(fake(t)))
	want(t, rs, "hardware.service", model.OK, "Lüfter 30 %")
	want(t, rs, "hardware.cpu", model.OK, "52 °C")
	want(t, rs, "hardware.disk.ata1", model.OK, "33 °C")

	cpu, hot := 83.0, 66.0
	st := HWState{Time: time.Date(2026, 11, 28, 9, 59, 50, 0, time.Local).Unix(), CPUTemp: &cpu, DiskTemps: map[string]float64{"ata1": hot, "ata2": 40}, Status: "warn"}
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.Local)
	m := byKey(t, c.Evaluate(st, now))
	want(t, m, "hardware.cpu", model.Warn, "83 °C")
	want(t, m, "hardware.disk.ata1", model.Critical, "66 °C")
	want(t, m, "hardware.disk.ata2", model.OK)
	want(t, m, "hardware.service", model.Info, "orange")

	// Stale: only the service result plus "keep" for the temperatures.
	rsl := c.Evaluate(st, now.Add(5*time.Minute))
	m = byKey(t, rsl)
	want(t, m, "hardware.service", model.Warn, "hängt")
	if r := m["hardware.disk.*"]; !r.Keep {
		t.Errorf("stale data must keep disk entries: %+v", rsl)
	}

	f := emptyFake()
	m = run(t, c, envOf(f))
	want(t, m, "hardware.service", model.Warn, "läuft nicht")
	if !m["hardware.cpu*"].Keep {
		t.Error("missing file must keep cpu entry")
	}
	if _, err := ParseHWState([]byte(`{"cpu_temp": 40}`)); err == nil {
		t.Error("state without time accepted")
	}
}

// ---- VMs ----

func TestVirshParsers(t *testing.T) {
	if n := ParseVirshList([]byte("homeassistant\nwin11\n\n")); len(n) != 2 || n[1] != "win11" {
		t.Errorf("list: %q", n)
	}
	if s, r := ParseDomState([]byte("shut off (destroyed)\n\n")); s != "shut off" || r != "destroyed" {
		t.Errorf("domstate: %q %q", s, r)
	}
	if s, r := ParseDomState([]byte("running\n")); s != "running" || r != "" {
		t.Errorf("domstate plain: %q %q", s, r)
	}
}

func TestVMs(t *testing.T) {
	c := &VMs{Cfg: defaults().VMs}
	want(t, run(t, c, envOf(fake(t))), "vms.homeassistant", model.OK)

	r := EvaluateDomState("homeassistant", "shut off", "destroyed")
	want(t, map[string]model.Result{r.Key: r}, "vms.homeassistant", model.Critical, "ausgeschaltet (destroyed)", "virsh start homeassistant")
	r = EvaluateDomState("homeassistant", "paused", "ioerror")
	want(t, map[string]model.Result{r.Key: r}, "vms.homeassistant", model.Critical, "angehalten", "virsh resume")

	c.Cfg.Expected = []string{"homeassistant", "pihole"}
	want(t, run(t, c, envOf(fake(t))), "vms.pihole", model.Warn, "nicht eingerichtet", "homeassistant")

	f := emptyFake()
	f.Commands = []sys.FakeCommand{{Args: []string{"virsh", "-c", "qemu:///system", "list", "--all", "--name"}, Exit: 1,
		Stderr: "error: failed to connect to the hypervisor"}}
	rs := run(t, c, envOf(f))
	want(t, rs, "vms", model.Warn, "libvirt antwortet nicht", "failed to connect")
	if !rs["vms.*"].Keep {
		t.Error("virsh failure must keep VM entries")
	}
}

// ---- certificates ----

func TestCertificates(t *testing.T) {
	cert, err := ParseFirstCert(readTestdata(t, "rsa-fullchain.pem"))
	if err != nil {
		t.Fatal(err)
	}
	if cert.Subject.CommonName != "ha.example.org" {
		t.Errorf("first cert is %q, want the leaf", cert.Subject.CommonName)
	}
	c := &Certs{Cfg: defaults().Certs}
	rs := run(t, c, envOf(fake(t)))
	want(t, rs, "certificates./etc/ssl/ha.example.org/rsa-fullchain.pem", model.Warn, "in 12 Tagen", "10.12.2026")

	at := func(d string) model.Result {
		now, _ := time.Parse(time.RFC3339, d)
		return c.Evaluate("x.pem", cert, now)
	}
	cases := map[string]model.Level{
		"2026-11-01T00:00:00Z": model.OK,       // 39 days
		"2026-12-04T00:00:00Z": model.Critical, // 6 days
		"2026-12-11T00:00:00Z": model.Critical, // expired
	}
	for d, lvl := range cases {
		if r := at(d); r.Level != lvl {
			t.Errorf("%s: %v (%s)", d, r.Level, r.Title)
		}
	}
	if !strings.Contains(at("2026-12-11T00:00:00Z").Title, "abgelaufen") {
		t.Error("expired title")
	}
	if _, err := ParseFirstCert([]byte("-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n")); err == nil {
		t.Error("key-only file accepted")
	}
	c.Cfg.Files = []string{"/etc/ssl/missing.pem"}
	want(t, run(t, c, envOf(fake(t))), "certificates./etc/ssl/missing.pem", model.Warn, "gibt es nicht")
}

// ---- backup ----

func TestBackup(t *testing.T) {
	c := &Backup{Cfg: config.Backup{Enabled: true, Paths: []config.BackupPath{
		{Name: "Kopia Remote", Path: "/var/lib/kopia/letzte-sicherung", MaxAge: config.Duration(26 * time.Hour), Level: model.Warn},
		{Name: "HA", Path: "/volume1/homeassistant-backup", MaxAge: config.Duration(24 * time.Hour), Newest: true, Level: model.Critical},
		{Name: "Fehlt", Path: "/volume1/nichtda", MaxAge: config.Duration(time.Hour), Level: model.Warn},
	}}}
	rs := run(t, c, envOf(fake(t)))
	want(t, rs, "backup.Kopia_Remote", model.OK, "28.11.2026 03:12")
	want(t, rs, "backup.HA", model.Critical, "Home_Assistant_2026.11.26.tar", "vor 2 Tagen")
	want(t, rs, "backup.Fehlt", model.Warn, "gibt es nicht")
}

func TestBackupRunning(t *testing.T) {
	c := &Backup{Cfg: config.Backup{Enabled: true, Paths: []config.BackupPath{
		{Name: "Erst", Path: "/var/lib/kopia/nach-x.ok", MaxAge: config.Duration(26 * time.Hour), Level: model.Warn, Unit: "kopia-nach-x.service"},
		{Name: "Steht", Path: "/var/lib/kopia/nach-y.ok", MaxAge: config.Duration(26 * time.Hour), Level: model.Warn, Unit: "kopia-nach-y.service"},
	}}}
	f := fake(t)
	f.Commands = append(f.Commands,
		sys.FakeCommand{Args: []string{"systemctl", "show", "--property=ActiveState,ExecMainStartTimestamp", "--no-pager", "kopia-nach-x.service"},
			Text: "ActiveState=activating\nExecMainStartTimestamp=Mon 2026-11-30 04:12:01 CET\n"},
		sys.FakeCommand{Args: []string{"systemctl", "show", "--property=ActiveState,ExecMainStartTimestamp", "--no-pager", "kopia-nach-y.service"},
			Text: "ActiveState=inactive\nExecMainStartTimestamp=\n"})
	rs := run(t, c, envOf(f))
	want(t, rs, "backup.Erst", model.Info, "erster Lauf läuft", "seit Mon 2026-11-30 04:12:01 CET", "meldet der Auftrag noch nicht")
	want(t, rs, "backup.Steht", model.Warn, "gibt es nicht")

	// with Kopia's progress line (written by the job into /run/kopia/): started 2 h before,
	// 7.2 GB new data in that time (1 MB/s), 100 GB already saved, 180 GB in all -> 72.8 GB open
	f.Texts[ProgressFile("kopia-nach-x.service")] = " / 2 hashing, 1234 hashed (7.2 GB), 12 cached (100 GB), uploaded 6.1 GB, estimated 180 GB (59.6%) 3m12s left\r"
	f.Mtimes[ProgressFile("kopia-nach-x.service")] = f.Time
	f.Commands = append(f.Commands, sys.FakeCommand{Args: []string{"systemctl", "show", "--property=ExecMainStartTimestamp", "--timestamp=unix", "--no-pager", "kopia-nach-x.service"},
		Text: fmt.Sprintf("ExecMainStartTimestamp=@%d\n", f.Time.Add(-2*time.Hour).Unix())})
	rs = run(t, c, envOf(f))
	want(t, rs, "backup.Erst", model.Info, "erster Lauf läuft, 59 %, noch etwa 20 Std.",
		"Durchgesehen 107,2 GB von geschätzt 180,0 GB", "davon 100,0 GB schon gesichert", "übertragen 6,1 GB", "1,0 MB/s neue Daten", "fertig voraussichtlich")
}

func TestParseKopiaProgress(t *testing.T) {
	f, ok := ParseKopiaProgress(" | 0 hashing, 80 hashed (640 MB), 0 cached (0 B), uploaded 637.2 MB, estimated 640 MB (99.9%) 0s left\n")
	if !ok || f.ReadBytes != "640 MB" || f.ReadB != 640e6 || f.Uploaded != "637.2 MB" || f.TotalB != 640e6 || f.Percent != 99.9 {
		t.Errorf("%+v %v", f, ok)
	}
	// before the estimate is done
	f, ok = ParseKopiaProgress("x\n * 3 hashing, 10 hashed (1 GB), 0 cached (0 B), uploaded 900 MB, estimating...\n")
	if !ok || f.WithEstimate || f.Uploaded != "900 MB" {
		t.Errorf("without estimate: %+v %v", f, ok)
	}
	if _, ok := ParseKopiaProgress("Snapshotting root@nas:/volume1\n"); ok {
		t.Error("no progress line")
	}
	// too early for an estimate: 5 minutes after the start
	f, _ = ParseKopiaProgress(" * 0 hashing, 3 hashed (500 MB), 9 cached (100 GB), uploaded 400 MB, estimated 200 GB (50.2%) 1m left")
	nowT := time.Now()
	f.compute(base{nowT.Add(-5 * time.Minute), 0}, nowT)
	if f.HasRemaining || !f.TooEarly || f.title() != ", 50 %" {
		t.Errorf("too early: %+v %q", f, f.title())
	}
	// speed from the samples of the last half hour, not since the start
	start := nowT.Add(-3 * time.Hour)
	rateBase("u", start, nowT.Add(-90*time.Minute), 1e9)
	rateBase("u", start, nowT.Add(-40*time.Minute), 2e9)
	b := rateBase("u", start, nowT, 3.2e9)
	if !b.t.Equal(nowT.Add(-40*time.Minute)) || b.b != 2e9 {
		t.Errorf("basis %+v", b)
	}
	// a new run (later start) forgets the old samples
	if b := rateBase("u", nowT.Add(-time.Minute), nowT, 1e6); !b.t.Equal(nowT.Add(-time.Minute)) || b.b != 0 {
		t.Errorf("new run: %+v", b)
	}
	for d, s := range map[time.Duration]string{
		40 * time.Second: "40 s", 12 * time.Minute: "12 Min.", 3*time.Hour + 10*time.Minute: "3 Std. 10 Min.",
		53 * time.Hour: "2 Tage 5 Std.", 24 * time.Hour: "1 Tag", 200 * time.Hour: "8 Tage",
	} {
		if got := duration(d); got != s {
			t.Errorf("dauer(%v) = %q, want %q", d, got, s)
		}
	}
}

// ---- formatting ----

func TestGermanFormatting(t *testing.T) {
	if num(23985) != "23.985" || num(1234567) != "1.234.567" || num(999) != "999" || num(-1500) != "-1.500" {
		t.Error("num")
	}
	if dec(87.456, 1) != "87,5" {
		t.Error("dec")
	}
	for d, s := range map[time.Duration]string{
		30 * time.Second: "30 s", 5 * time.Minute: "5 Min.", 3*time.Hour + 20*time.Minute: "3 Std. 20 Min.",
		26 * time.Hour: "26 Std.", 119 * 24 * time.Hour: "119 Tagen",
	} {
		if got := age(d); got != s {
			t.Errorf("age(%v) = %q, want %q", d, got, s)
		}
	}
	if span(40*24*time.Hour) != "40 Tage" || span(time.Hour) != "1 Stunde" || span(90*time.Minute) != "90 Minuten" {
		t.Error("span")
	}
	if bytesDE(879120000000) != "818,7 GiB" {
		t.Errorf("bytesDE = %q", bytesDE(879120000000))
	}
}

func TestBackupLastRun(t *testing.T) {
	c := &Backup{Cfg: config.Backup{Enabled: true, Paths: []config.BackupPath{
		{Name: "Probe", Path: "/var/lib/kopia/nach-x.geprueft", MaxAge: config.Duration(8 * 24 * time.Hour), Level: model.Info, Unit: "kopia-nach-x-pruefen.service"},
		{Name: "Kaputt", Path: "/var/lib/kopia/nach-z.ok", MaxAge: config.Duration(26 * time.Hour), Level: model.Warn, Unit: "kopia-nach-z.service"},
	}}}
	f := fake(t)
	show := func(u string) []string {
		return []string{"systemctl", "show", "--no-pager", "--property=Id,Result,ExecMainCode,ExecMainStatus,ExecMainExitTimestamp,NextElapseUSecRealtime", u + ".service", u + ".timer"}
	}
	f.Commands = append(f.Commands,
		sys.FakeCommand{Args: []string{"systemctl", "show", "--property=ActiveState,ExecMainStartTimestamp", "--no-pager", "kopia-nach-x-pruefen.service"}, Text: "ActiveState=inactive\n"},
		sys.FakeCommand{Args: show("kopia-nach-x-pruefen"), Text: "Id=kopia-nach-x-pruefen.service\nResult=success\nExecMainExitTimestamp=\n\nId=kopia-nach-x-pruefen.timer\nNextElapseUSecRealtime=Sun 2026-12-06 05:29:32 CET\n"},
		sys.FakeCommand{Args: []string{"systemctl", "show", "--property=ActiveState,ExecMainStartTimestamp", "--no-pager", "kopia-nach-z.service"}, Text: "ActiveState=failed\n"},
		sys.FakeCommand{Args: show("kopia-nach-z"), Text: "Id=kopia-nach-z.service\nResult=exit-code\nExecMainCode=1\nExecMainStatus=1\nExecMainExitTimestamp=Mon 2026-11-30 03:00:00 CET\n\nId=kopia-nach-z.timer\nNextElapseUSecRealtime=Tue 2026-12-01 01:43:03 CET\n"},
		sys.FakeCommand{Args: []string{"journalctl", "--no-pager", "--quiet", "-b", "-n", "12", "-o", "short-iso", "-u", "kopia-nach-z.service"},
			Text: "2026-11-30T03:00:00+01:00 nas auftrag[1]: Timeout, server 10.213.218.2 not responding.\n"},
	)
	rs := run(t, c, envOf(f))
	want(t, rs, "backup.Probe", model.Info, "Sicherung „Probe“: noch nicht gelaufen", "bisher nicht erfolgreich gelaufen", "Sun 2026-12-06 05:29:32 CET")
	if rs["backup.Probe"].Action != "" {
		t.Errorf("info without need for action: %q", rs["backup.Probe"].Action)
	}
	want(t, rs, "backup.Kaputt", model.Warn, "endete am Mon 2026-11-30 03:00:00 CET mit Fehler", "Fehlercode 1", "Tue 2026-12-01 01:43:03 CET")
	if !strings.Contains(rs["backup.Kaputt"].Log, "not responding") || strings.Contains(rs["backup.Kaputt"].Action, "Im Protokoll") {
		t.Errorf("Kaputt: %+v", rs["backup.Kaputt"])
	}
}

// A job that is running but whose last finished run is old (first full run after a move): the
// warning says that it is running and never tells the user to start it again.
func TestBackupRunningOverdue(t *testing.T) {
	c := &Backup{Cfg: config.Backup{Enabled: true, Paths: []config.BackupPath{
		{Name: "Alt", Path: "/var/lib/kopia/letzte-sicherung", MaxAge: config.Duration(30 * time.Hour), Level: model.Warn, Unit: "kopia-nach-z.service"},
	}}}
	f := fake(t)
	f.Commands = append(f.Commands,
		sys.FakeCommand{Args: []string{"systemctl", "show", "--property=ActiveState,ExecMainStartTimestamp", "--no-pager", "kopia-nach-z.service"},
			Text: "ActiveState=activating\nExecMainStartTimestamp=Sat 2026-12-05 07:10:54 CET\n"})
	env := envOf(f)
	env.Now = env.Now.Add(10 * 24 * time.Hour)
	rs := run(t, c, env)
	r := want(t, rs, "backup.Alt", model.Warn, "läuft noch", "läuft seit Sat 2026-12-05 07:10:54 CET", "Nichts neu starten")
	if strings.Contains(r.Text+r.Action, "noch nicht gelaufen") || strings.Contains(r.Action, "sudo systemctl start") {
		t.Errorf("misleading text: %s | %s", r.Text, r.Action)
	}
}
