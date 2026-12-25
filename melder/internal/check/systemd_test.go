package check

import (
	"strings"
	"testing"

	"nasmelder/internal/model"
	"nasmelder/internal/sys"
)

func TestParseFailed(t *testing.T) {
	us, err := ParseFailed(readTestdata(t, "systemctl-failed.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(us) != 2 || us[0].Unit != "certbot.service" || us[0].Sub != "failed" || us[0].Description != "Certbot" {
		t.Errorf("%+v", us)
	}
	if us, err := ParseFailed([]byte("[]\n")); err != nil || len(us) != 0 {
		t.Errorf("empty: %v %v", us, err)
	}
	if _, err := ParseFailed([]byte("UNIT LOAD ACTIVE")); err == nil {
		t.Error("text output must be rejected")
	}
}

func TestParseShow(t *testing.T) {
	bs := ParseShow(readTestdata(t, "systemctl-show-must-run.txt"))
	if len(bs) != 6 {
		t.Fatalf("got %d blocks", len(bs))
	}
	if bs[3]["Id"] != "libvirtd.service" || bs[3]["TriggeredBy"] != "libvirtd-admin.socket libvirtd-ro.socket libvirtd.socket" {
		t.Errorf("libvirtd block: %v", bs[3])
	}
}

func TestEvaluateUnit(t *testing.T) {
	act := map[string]bool{"libvirtd.socket": true}
	cases := []struct {
		p   UnitProps
		lvl model.Level
		sub string
	}{
		{UnitProps{"LoadState": "loaded", "ActiveState": "active", "SubState": "running"}, model.OK, "läuft"},
		{UnitProps{"LoadState": "loaded", "ActiveState": "inactive", "SubState": "dead", "TriggeredBy": "libvirtd.socket"}, model.OK, "bei Bedarf"},
		{UnitProps{"LoadState": "loaded", "ActiveState": "inactive", "SubState": "dead", "TriggeredBy": "x.socket"}, model.Critical, "inactive/dead"},
		{UnitProps{"LoadState": "loaded", "ActiveState": "activating", "SubState": "auto-restart", "Result": "exit-code"}, model.Critical, "exit-code"},
		{UnitProps{"LoadState": "not-found", "ActiveState": "inactive", "SubState": "dead"}, model.Warn, "nicht installiert"},
	}
	for _, tc := range cases {
		r := EvaluateUnit("x.service", tc.p, act)
		want(t, map[string]model.Result{r.Key: r}, "systemd.unit.x.service", tc.lvl, tc.sub)
	}
}

func TestSystemdRun(t *testing.T) {
	rs := run(t, &Systemd{Cfg: defaults().Systemd}, envOf(fake(t)))
	want(t, rs, "systemd.unit.smbd.service", model.OK)
	want(t, rs, "systemd.unit.libvirtd.service", model.OK, "libvirtd-admin.socket")
	want(t, rs, "systemd.unit.nginx.service", model.Critical, "failed/failed")
	want(t, rs, "systemd.failed.certbot.service", model.Warn, "Certbot", "reset-failed")
	// nginx is required: reported once (critical), not again as failed unit.
	if _, dup := rs["systemd.failed.nginx.service"]; dup {
		t.Error("nginx reported twice")
	}
	if _, ok := rs["systemd.failed"]; ok {
		t.Error("summary key must be absent while units failed")
	}
}

func TestSystemdNothingFailed(t *testing.T) {
	f := emptyFake()
	f.Commands = []sys.FakeCommand{{Args: []string{"systemctl", "--failed", "--output=json", "--no-pager"}, Text: "[]\n"}}
	c := &Systemd{Cfg: defaults().Systemd}
	c.Cfg.MustRun = nil
	rs := run(t, c, envOf(f))
	want(t, rs, "systemd.failed", model.OK)
	if len(rs) != 1 {
		t.Errorf("got %d results", len(rs))
	}
	if unitName("ssh") != "ssh.service" || unitName("btrbk.timer") != "btrbk.timer" {
		t.Error("unitName")
	}
}

func TestFailedUnitDetails(t *testing.T) {
	f := fake(t)
	f.Commands = append(f.Commands,
		sys.FakeCommand{Args: []string{"systemctl", "show", "--no-pager",
			"--property=Id,Description,Result,ExecMainCode,ExecMainStatus,InactiveEnterTimestamp,Transient", "run-p1-i2.service"},
			Text: "Id=run-p1-i2.service\nDescription=[systemd-run] /usr/bin/setpriv --reuid=1000 /usr/bin/nasportal version\nResult=exit-code\nExecMainCode=1\nExecMainStatus=1\nInactiveEnterTimestamp=Mon 2026-11-30 20:20:01 CET\nTransient=yes\n"},
		sys.FakeCommand{Args: []string{"journalctl", "--no-pager", "--quiet", "-b", "-n", "12", "-o", "short-iso", "-u", "run-p1-i2.service"},
			Text: "2026-11-30T20:20:01+01:00 nas1 setpriv[5]: setpriv: uid 1000 not found\n"},
		sys.FakeCommand{Args: []string{"systemctl", "show", "--no-pager",
			"--property=Id,Description,Result,ExecMainCode,ExecMainStatus,InactiveEnterTimestamp,Transient", "certbot.service"},
			Text: "Id=certbot.service\nDescription=Certbot\nResult=exit-code\nExecMainCode=1\nExecMainStatus=2\nInactiveEnterTimestamp=Mon 2026-11-30 04:00:00 CET\nTransient=no\n"},
		sys.FakeCommand{Args: []string{"journalctl", "--no-pager", "--quiet", "-b", "-n", "12", "-o", "short-iso", "-u", "certbot.service"},
			Text: "2026-11-30T04:00:00+01:00 nas certbot[9]: Challenge failed for domain disk.example\n"},
	)
	env := envOf(f)
	r := failedUnit(t.Context(), env, FailedUnit{Unit: "run-p1-i2.service", Active: "failed", Sub: "failed",
		Description: "[systemd-run] /usr/bin/setpriv --reuid=1000 /usr/bin/nasportal version"})
	if r.Level != model.Info || !strings.Contains(r.Title, "Einmaliger Befehl fehlgeschlagen: setpriv") ||
		!strings.Contains(r.Text, "Fehlercode 1") || r.Log != "2026-11-30 20:20:01 setpriv[5]: setpriv: uid 1000 not found" {
		t.Errorf("transient: %+v", r)
	}
	r = failedUnit(t.Context(), env, FailedUnit{Unit: "certbot.service", Active: "failed", Sub: "failed", Description: "Certbot"})
	if r.Level != model.Warn || r.Title != "Dienst „Certbot“ fehlgeschlagen" || !strings.Contains(r.Text, "Fehlercode 2") ||
		!strings.Contains(r.Text, "am Mon 2026-11-30 04:00:00 CET") || !strings.Contains(r.Log, "Challenge failed") ||
		strings.Contains(r.Action, "journalctl") {
		t.Errorf("certbot: %+v", r)
	}
	// without details (old systemd, no journal): still a sensible message
	r = failedUnit(t.Context(), env, FailedUnit{Unit: "x.service", Active: "failed", Sub: "failed"})
	if r.Level != model.Warn || r.Title != "Dienst „x.service“ fehlgeschlagen" || r.Log != "" {
		t.Errorf("bare: %+v", r)
	}
}
