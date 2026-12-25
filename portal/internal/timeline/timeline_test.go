package timeline

import (
	"strings"
	"testing"
	"time"

	"nasportal/internal/model"
)

const aptLog = `
Start-Date: 2026-11-27  06:25:14
Commandline: /usr/bin/unattended-upgrade
Upgrade: libc6:amd64 (2.41-12, 2.41-12+deb13u1), libc-bin:amd64 (2.41-12, 2.41-12+deb13u1), openssl:amd64 (3.5.1-1, 3.5.1-1+deb13u2)
End-Date: 2026-11-27  06:25:40

Start-Date: 2026-11-27  21:02:01
Commandline: apt-get -y install smartmontools
Requested-By: alice (1000)
Install: smartmontools:amd64 (7.4-3), libfoo1:amd64 (1.0, automatic)
Remove: oldtool:amd64 (0.9)
End-Date: 2026-11-27  21:02:09

Start-Date: 2026-11-28  01:00:00
Commandline: apt-get update
End-Date: 2026-11-28  01:00:03

Start-Date: 2026-11-28  02:00:00
Commandline: /usr/bin/unattended-upgrade
Upgrade: tzdata:all (2025b-4, 2025c-1)
Error: Sub-process /usr/bin/dpkg returned an error code (1)
End-Date: 2026-11-28  02:00:30
`

func TestApt(t *testing.T) {
	runs := ParseApt([]byte(aptLog), time.UTC)
	if len(runs) != 4 || len(runs[0].Upgrade) != 3 || runs[0].Upgrade[1] != "libc-bin" || runs[1].User != "alice" ||
		runs[1].Command != "apt-get install" || len(runs[1].Install) != 2 || len(runs[1].Remove) != 1 {
		t.Fatalf("runs: %+v", runs)
	}
	ev := AptEvents([]byte(aptLog), time.UTC)
	if len(ev) != 3 { // "apt-get update" changes nothing
		t.Fatalf("events: %d", len(ev))
	}
	if ev[0].Key != "ev.update" || ev[0].Params["upgraded"] != 3 || ev[0].Time != time.Date(2026, 11, 27, 6, 25, 40, 0, time.UTC).Unix() {
		t.Errorf("first: %+v", ev[0])
	}
	d := ev[0].Params["details"].([]AptPackage)
	if len(d) != 3 || d[2].Name != "openssl" || d[2].From != "3.5.1-1" || d[2].To != "3.5.1-1+deb13u2" || d[2].Action != "upgrade" || d[2].Arch != "amd64" ||
		!strings.Contains(ev[0].Text, "openssl 3.5.1-1 → 3.5.1-1+deb13u2 aktualisiert") {
		t.Errorf("details: %+v / %s", d, ev[0].Text)
	}
	if r := runs[1]; len(r.Packages) != 3 || !strings.Contains(ev[1].Text, "alice") {
		t.Errorf("install run: %+v / %s", r.Packages, ev[1].Text)
	}
	if ev[2].Key != "ev.update_error" || ev[2].Level != "warn" {
		t.Errorf("error run: %+v", ev[2])
	}
}

func TestBoots(t *testing.T) {
	js := `[{"index":-1,"boot_id":"6b1f3c528f7e4c2a9d512f0c7e1a9b33","first_entry":1764200000000000,"last_entry":1764280000000000},
{"index":0,"boot_id":"0c3e9a7751b24f8ea1d47b29c6e8f012","first_entry":1764280300000000,"last_entry":1764300000000000}]`
	b := ParseBoots([]byte(js), time.UTC)
	if len(b) != 2 || b[1].First != 1764280300 || b[0].Last != 1764280000 {
		t.Fatalf("boots: %+v", b)
	}
	ev := BootEvents(b)
	if len(ev) != 2 || ev[1].Params["downtime"] != int64(300) || !strings.Contains(ev[1].Text, "5 min") {
		t.Fatalf("events: %+v", ev)
	}
	txt := "IDX BOOT ID                          FIRST ENTRY                 LAST ENTRY\n" +
		" -1 6b1f3c528f7e4c2a9d512f0c7e1a9b33 Thu 2026-11-27 06:00:01 CET Thu 2026-11-27 18:00:00 CET\n" +
		"  0 0c3e9a7751b24f8ea1d47b29c6e8f012 Thu 2026-11-27 18:02:00 CET—Fri 2026-11-28 09:00:00 CET\n"
	b = ParseBoots([]byte(txt), time.UTC)
	if len(b) != 2 || b[1].Index != 0 || b[1].First-b[0].Last != 120 {
		t.Fatalf("text boots: %+v", b)
	}
}

func TestDocker(t *testing.T) {
	stream := `{"Type":"container","Action":"die","Actor":{"Attributes":{"name":"immich","exitCode":"137"}},"time":1000}
{"Type":"container","Action":"die","Actor":{"Attributes":{"name":"immich","exitCode":"137"}},"time":1300}
{"Type":"container","Action":"die","Actor":{"Attributes":{"name":"paperless","exitCode":"0"}},"time":1400}
{"Type":"container","Action":"start","Actor":{"Attributes":{"name":"immich"}},"time":1301}
{"Type":"container","Action":"oom","Actor":{"Attributes":{"name":"jellyfin"}},"time":5000}
{"Type":"network","Action":"connect","Actor":{"Attributes":{"name":"bridge"}},"time":5001}
{"Type":"container","Action":"die","Actor":{"Attributes":{"name":"immich","exitCode":"1"}},"time":9000}`
	d := ParseDockerEvents([]byte(stream))
	if len(d) != 4 {
		t.Fatalf("parsed %d: %+v", len(d), d)
	}
	ev := DockerEvents(d)
	if len(ev) != 3 || ev[0].Params["count"] != 2 || ev[0].Time != 1300 || ev[1].Key != "ev.container_oom" || ev[2].Params["count"] != 1 {
		t.Fatalf("events: %+v", ev)
	}
}

func TestBuild(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	snaps := model.Snapshots{MaxAgeHours: 3, Groups: []model.SnapshotGroup{
		{Name: "photo", Newest: now.Add(-time.Hour).Unix(), Snapshots: []model.Snapshot{{Time: now.Add(-time.Hour).Unix()}, {Time: now.Add(-2 * time.Hour).Unix()}, {Time: now.Add(-30 * time.Hour).Unix()}}},
		{Name: "video", Stale: true, Newest: now.Add(-10 * time.Hour).Unix(), Snapshots: []model.Snapshot{{Time: now.Add(-10 * time.Hour).Unix()}}},
	}}
	audit := []model.AuditEntry{
		{Time: now.Add(-5 * time.Minute).Format(time.RFC3339), User: "admin", IP: "192.168.1.20", Action: "login", Params: map[string]any{"user": "admin"}, Result: "ok"},
		{Time: now.Add(-6 * time.Minute).Format(time.RFC3339), User: "admin", IP: "192.168.1.66", Action: "login", Params: map[string]any{"user": "admin"}, Result: "error", Error: "denied"},
		{Time: now.Add(-4 * time.Minute).Format(time.RFC3339), User: "admin", IP: "192.168.1.20", Action: "share.create",
			Params: map[string]any{"spec": map[string]any{"name": "scans"}}, Result: "ok"},
		{Time: now.Add(-48 * time.Hour).Format(time.RFC3339), User: "admin", Action: "user.lock", Params: map[string]any{"name": "a300"}, Result: "ok"},
	}
	melder := model.MelderStatus{Available: true, Checks: []model.MelderCheck{
		{Key: "smart.sda", Check: "smart", Level: "warn", Title: "SSD warm", Since: now.Add(-20 * time.Minute).Format(time.RFC3339)},
		{Key: "fs./", Check: "filesystem", Level: "ok", Title: "ok", Since: now.Add(-time.Minute).Format(time.RFC3339)},
	}}
	in := Input{Now: now, Since: now.Add(-24 * time.Hour), Apt: [][]byte{[]byte(aptLog)}, Snapshots: snaps, Audit: audit, Melder: melder,
		BootAttempt: model.BootAttempt{Present: true, Value: "2", Fallback: true, Since: now.Add(-3 * time.Hour).Unix()}}
	ev := Build(in)
	keys := map[string]int{}
	for i, e := range ev {
		keys[e.Key]++
		if i > 0 && ev[i-1].Time < e.Time {
			t.Fatal("not sorted newest first")
		}
		if e.Text == "" || e.Kind == "" || e.Level == "" {
			t.Fatalf("incomplete event %+v", e)
		}
	}
	want := map[string]int{"ev.login": 1, "ev.login_failed": 1, "ev.change": 1, "ev.warning": 1, "ev.boot_fallback": 1,
		"ev.snapshot_stale": 1, "ev.snapshots": 1, "ev.update": 1, "ev.update_error": 1}
	for k, n := range want {
		if keys[k] != n {
			t.Errorf("%s: %d, want %d (all %v)", k, keys[k], n, keys)
		}
	}
	for _, e := range ev {
		if e.Key == "ev.change" && (e.Params["target"] != "scans" || !strings.Contains(e.Text, "Freigabe angelegt – scans")) {
			t.Errorf("change: %+v", e)
		}
	}
}
