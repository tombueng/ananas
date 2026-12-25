package autoupdate

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"nasportal/internal/model"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func put(t *testing.T, root, path string, data []byte) {
	t.Helper()
	p := filepath.Join(root, path)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

type fakeRun struct {
	mu    sync.Mutex
	calls []string
	out   map[string]string // prefix of "name args" -> output
	fail  map[string]bool
}

func (f *fakeRun) run(_ context.Context, _ string, name string, args ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	line := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, line)
	for p := range f.fail {
		if strings.HasPrefix(line, p) {
			return "", model.Errorf(model.KindInternal, "fail")
		}
	}
	for p, o := range f.out {
		if strings.HasPrefix(line, p) {
			return o, nil
		}
	}
	return "", nil
}

func (f *fakeRun) called(prefix string) bool {
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			return true
		}
	}
	return false
}

func TestParseAppStatusRealFile(t *testing.T) {
	a, err := ParseAppStatus(fixture(t, "app-update.json"))
	if err != nil {
		t.Fatal(err)
	}
	if a.AsOf != 1796265056 || a.Running || len(a.Projects) != 7 || !a.Available {
		t.Fatalf("%+v", a)
	}
	by := map[string]AppProject{}
	for _, p := range a.Projects {
		by[p.Name] = p
	}
	pl := by["paperless"]
	if pl.Mode != "notify" || pl.Result != "notify_only" || pl.Source != "config" || len(pl.Services) != 3 || pl.Services[0].Service != "db" {
		t.Errorf("paperless: %+v", pl)
	}
	if d := by["docuseal"]; d.Mode != "auto" || d.Source != "catalog" || d.Result != "current" || len(d.Services) != 0 {
		t.Errorf("docuseal: %+v", d)
	}
	if a.Projects[0].Name != "arcane" {
		t.Errorf("not sorted: %s", a.Projects[0].Name)
	}
	if _, err := ParseAppStatus([]byte("{")); err == nil {
		t.Error("broken json accepted")
	}
}

func TestParseAppStatusDropsBadNamesAndMapsLegacyModes(t *testing.T) {
	a, err := ParseAppStatus([]byte(`{"as_of":1,"projects":[{"name":"../x","mode":"auto"},{"name":"alt","mode":"melden","result":"current"},{"name":"x","mode":"weird"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Projects) != 2 || a.Projects[0].Name != "alt" || a.Projects[0].Mode != "notify" || a.Projects[1].Mode != "auto" {
		t.Errorf("%+v", a.Projects)
	}
}

func TestParseHAStatusRealAndSynthetic(t *testing.T) {
	st, err := ParseHAStatus(fixture(t, "ha-status.json"))
	if err != nil {
		t.Fatal(err)
	}
	if st.Result != "check" || !st.CheckOnly || len(st.Pending) != 3 || st.Pending[1].Kind != "core" || st.Pending[1].To != "2026.12.0" || len(st.Steps) != 0 || st.Finished != 1796333193 {
		t.Errorf("%+v", st)
	}
	st, err = ParseHAStatus(fixture(t, "ha-status-updated.json"))
	if err != nil {
		t.Fatal(err)
	}
	if st.Result != "rolled_back" || st.Backup != "ananas-auto-20261202-0340" || len(st.Steps) != 4 || st.Steps[2].OK || st.Steps[2].Error == "" || st.Steps[3].Message != "restored" {
		t.Errorf("%+v", st)
	}
	st, err = ParseHAStatus([]byte(`{"time":1,"result":"current"}`))
	if err != nil || st.Pending == nil || st.Steps == nil {
		t.Errorf("lists must not be null: %+v %v", st, err)
	}
}

func TestParseHASettingsDefaults(t *testing.T) {
	all := HASettings{Apps: true, Supervisor: true, Core: true, OS: true}
	for _, in := range []string{"", "{", "[]", "{}", `{"core":"no"}`} {
		if got := ParseHASettings([]byte(in)); got != all {
			t.Errorf("%q: %+v", in, got)
		}
	}
	got := ParseHASettings([]byte(`{"apps":true,"core":false,"os":false,"time":"02:15"}`))
	if !got.Apps || !got.Supervisor || got.Core || got.OS || got.Time != "02:15" {
		t.Errorf("%+v", got)
	}
	if ParseHASettings([]byte(`{"time":"25:00"}`)).Time != "" {
		t.Error("bad time accepted")
	}
}

func TestParseAptConfig(t *testing.T) {
	s := ParseAptConfig(string(fixture(t, "apt-config-dump.txt")))
	if !s.Security || !s.AutoReboot || !s.RebootWithUser || s.RebootTime != "04:30" || s.Interval != "scheduled" {
		t.Errorf("%+v", s)
	}
	if got := strings.Join(s.Origins, "|"); got != "Debian|Debian security|Debian updates|Docker|AnaNAS" {
		t.Errorf("origins %s", got)
	}
	off := ParseAptConfig("APT::Periodic::Unattended-Upgrade \"0\";\n")
	if off.Interval != "off" || off.AutoReboot {
		t.Errorf("%+v", off)
	}
}

func TestParseTimerShow(t *testing.T) {
	out := "LoadState=loaded\nActiveState=active\nUnitFileState=enabled\nLastTriggerUSec=@1796333162\nNextElapseUSecRealtime=@1796335200\n" +
		"TimersCalendar={ OnCalendar=*-*-* 03:40:00 ; next_elapse=Fri 2026-12-04 03:40:00 CET }\n"
	ti := ParseTimerShow("x.timer", out)
	if !ti.Found || !ti.Enabled || ti.Active != "active" || ti.Last != 1796333162 || ti.Next != 1796335200 || ti.Calendar != "*-*-* 03:40:00" {
		t.Errorf("%+v", ti)
	}
	if ti := ParseTimerShow("x.timer", "LoadState=loaded\nUnitFileState=disabled\n"); ti.Enabled {
		t.Error("disabled timer reported enabled")
	}
}

func appRoot(t *testing.T) (*Service, *fakeRun, string) {
	t.Helper()
	root := t.TempDir()
	put(t, root, AppStatusFile, fixture(t, "app-update.json"))
	f := &fakeRun{out: map[string]string{}}
	return &Service{Root: root, Run: f.run}, f, root
}

func TestSetAppModeWritesAtomicallyAndMerges(t *testing.T) {
	s, _, root := appRoot(t)
	ctx := context.Background()
	if err := s.SetAppMode(ctx, "paperless", "auto"); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, AppStateDir, ModesFile)
	st, err := os.Stat(file)
	if err != nil || st.Mode().Perm() != 0o644 {
		t.Fatalf("file: %v %v", st, err)
	}
	if err := s.SetAppMode(ctx, "immich", "off"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(file)
	var got map[string]string
	if err := json.Unmarshal(b, &got); err != nil || got["paperless"] != "auto" || got["immich"] != "off" || len(got) != 2 {
		t.Fatalf("%s %v", b, err)
	}
	entries, _ := os.ReadDir(filepath.Join(root, AppStateDir))
	if len(entries) != 1 {
		t.Errorf("temporary files left: %v", entries)
	}
	// the page shows the new mode, the last run's mode stays visible
	ap := s.Status(ctx).Apps
	for _, p := range ap.Projects {
		if p.Name == "paperless" && (p.Mode != "auto" || p.LastRunMode != "notify") {
			t.Errorf("paperless: %+v", p)
		}
		if p.Name == "arcane" && (p.Mode != "auto" || p.LastRunMode != "auto") {
			t.Errorf("arcane: %+v", p)
		}
	}
}

func TestSetAppModeRefusesBadInput(t *testing.T) {
	s, _, root := appRoot(t)
	ctx := context.Background()
	cases := []struct{ name, mode string }{
		{"", "auto"}, {"../etc", "auto"}, {"Paperless", "auto"}, {"pa perless", "auto"}, {"-x", "auto"}, {strings.Repeat("a", 65), "auto"},
		{"paperless", ""}, {"paperless", "AUTO"}, {"paperless", "melden"}, {"paperless", "auto\n"},
		{"nonexistent", "auto"}, // valid name, but not a project of the status file
	}
	for _, c := range cases {
		err := s.SetAppMode(ctx, c.name, c.mode)
		if model.KindOf(err) != model.KindInvalid {
			t.Errorf("%q %q: %v", c.name, c.mode, err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, AppStateDir, ModesFile)); err == nil {
		t.Error("a refused request created the mode file")
	}
	// without a status file nothing is known
	empty := &Service{Root: t.TempDir()}
	if err := empty.SetAppMode(ctx, "paperless", "auto"); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("no status: %v", err)
	}
}

func TestAppPathsFromConfig(t *testing.T) {
	root := t.TempDir()
	put(t, root, AppConfigFile, []byte("state_dir = \"/srv/au-state\"\nstatus_file = \"/run/x/status.json\"\n"))
	put(t, root, "/run/x/status.json", []byte(`{"as_of":5,"projects":[{"name":"a","mode":"auto","result":"current"}]}`))
	s := &Service{Root: root, Run: (&fakeRun{}).run}
	if err := s.SetAppMode(context.Background(), "a", "off"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "srv/au-state", ModesFile)); err != nil {
		t.Fatal(err)
	}
	// relative or root paths are ignored
	put(t, root, AppConfigFile, []byte("state_dir = \"relative\"\nstatus_file = \"/\"\n"))
	if st, sd := s.appPaths(); st != AppStatusFile || sd != AppStateDir {
		t.Errorf("%s %s", st, sd)
	}
}

func TestStatusWithoutAnything(t *testing.T) {
	s := &Service{Root: t.TempDir(), Run: (&fakeRun{fail: map[string]bool{"": true}}).run}
	st := s.Status(context.Background())
	if st.Apps.Available || st.HA.Available || st.System.Available || st.Apps.Projects == nil || st.System.Origins == nil {
		t.Errorf("%+v", st)
	}
}

func haRoot(t *testing.T) (*Service, *fakeRun, string) {
	t.Helper()
	root := t.TempDir()
	put(t, root, HAScript, []byte("#!/bin/sh\n"))
	put(t, root, HAStatusFile, fixture(t, "ha-status.json"))
	f := &fakeRun{out: map[string]string{
		"systemctl show":      "LoadState=loaded\nActiveState=active\nUnitFileState=enabled\nTimersCalendar={ OnCalendar=*-*-* 03:40:00 ; next_elapse=@1 }\n",
		"systemctl is-active": "inactive",
	}}
	return &Service{Root: root, Run: f.run}, f, root
}

func TestHAStatusAndSettings(t *testing.T) {
	s, f, root := haRoot(t)
	ctx := context.Background()
	h := s.Status(ctx).HA
	if !h.Available || h.Time != "03:40" || !h.Settings.Enabled || !h.Settings.Core || h.Running || h.Status == nil || h.Status.Result != "check" {
		t.Fatalf("%+v", h)
	}
	err := s.SetHASettings(ctx, HASettings{Apps: true, Supervisor: true, Core: false, OS: false, Time: "02:15", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(root, HASettingsFile))
	var got map[string]any
	if json.Unmarshal(b, &got) != nil || got["core"] != false || got["os"] != false || got["apps"] != true || got["time"] != "02:15" {
		t.Errorf("settings file: %s", b)
	}
	d, _ := os.ReadFile(filepath.Join(root, HATimerDropIn))
	if !strings.Contains(string(d), "OnCalendar=\nOnCalendar=*-*-* 02:15\n") {
		t.Errorf("drop-in: %s", d)
	}
	for _, c := range []string{"systemctl daemon-reload", "systemctl enable --now -- ananas-ha-update.timer", "systemctl restart -- ananas-ha-update.timer"} {
		if !f.called(c) {
			t.Errorf("missing call %q in %v", c, f.calls)
		}
	}
	// the page reads the drop-in back
	if h := s.Status(ctx).HA; h.Time != "02:15" || h.Settings.Core || h.Settings.Time != "02:15" {
		t.Errorf("%+v", h)
	}
	// unchanged time: no reload; switched off: disable
	f.calls = nil
	if err := s.SetHASettings(ctx, HASettings{Apps: true, Supervisor: true, Core: true, OS: true, Time: "02:15", Enabled: false}); err != nil {
		t.Fatal(err)
	}
	if f.called("systemctl daemon-reload") || !f.called("systemctl disable --now -- ananas-ha-update.timer") || f.called("systemctl enable") {
		t.Errorf("calls: %v", f.calls)
	}
}

func TestHASettingsValidation(t *testing.T) {
	s, f, root := haRoot(t)
	for _, tm := range []string{"24:00", "3:40", "03:60", "03:40:00", "*-*-* 03:40", "03:40\nExecStart=/bin/sh", "abc"} {
		if err := s.SetHASettings(context.Background(), HASettings{Time: tm}); model.KindOf(err) != model.KindInvalid {
			t.Errorf("%q: %v", tm, err)
		}
	}
	if len(f.calls) != 0 {
		t.Errorf("a refused request ran %v", f.calls)
	}
	if _, err := os.Stat(filepath.Join(root, HASettingsFile)); err == nil {
		t.Error("settings written for a refused request")
	}
	// no script: not installed
	none := &Service{Root: t.TempDir(), Run: f.run}
	if err := none.SetHASettings(context.Background(), HASettings{Time: "03:40"}); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("%v", err)
	}
	if err := none.StartHAUpdate(context.Background()); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("%v", err)
	}
	// the default time is used when none is given
	if err := s.SetHASettings(context.Background(), HASettings{Apps: true, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if d, _ := os.ReadFile(filepath.Join(root, HATimerDropIn)); !strings.Contains(string(d), "02:30") {
		t.Errorf("%s", d)
	}
}

func TestStartHAUpdate(t *testing.T) {
	s, f, _ := haRoot(t)
	if err := s.StartHAUpdate(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !f.called("systemctl start --no-block -- ananas-ha-update.service") {
		t.Errorf("%v", f.calls)
	}
	f.out["systemctl is-active"] = "active"
	f.calls = nil
	if err := s.StartHAUpdate(context.Background()); model.KindOf(err) != model.KindBusy || f.called("systemctl start") {
		t.Errorf("%v %v", err, f.calls)
	}
	if got := HAUpdateNowArgv(); strings.Join(got, " ") != "/usr/local/sbin/ananas-ha-update --check" {
		t.Errorf("%v", got)
	}
}

func TestSystemStatusUsesAptConfig(t *testing.T) {
	f := &fakeRun{out: map[string]string{
		"apt-config dump": string(fixture(t, "apt-config-dump.txt")),
		"systemctl show":  "LoadState=loaded\nActiveState=active\nUnitFileState=enabled\nTimersCalendar={ OnCalendar=*-*-* *:00:00 ; next_elapse=@1 }\n",
	}}
	s := &Service{Root: t.TempDir(), Run: f.run}
	sys := s.Status(context.Background()).System
	if !sys.Available || sys.Interval != "hourly" || !sys.Security || !sys.AutoReboot || sys.RebootTime != "04:30" || !sys.Upgrade.Found {
		t.Errorf("%+v", sys)
	}
}
