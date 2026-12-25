package updater

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	idOld, idNew, idDB = "sha256:" + "1111111111111111111111111111111111111111111111111111111111111111", "sha256:" + "2222222222222222222222222222222222222222222222222222222222222222", "sha256:" + "3333333333333333333333333333333333333333333333333333333333333333"
	dgOld, dgNew       = "sha256:" + "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "sha256:" + "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

type env struct {
	t       *testing.T
	root    string // "volume1"
	docker  string // "volume1/docker" = the subvolume
	catalog string
	h       *fakeHost
	u       *Updater
	ch      *chronik
	web     *httptest.Server
}

func setup(t *testing.T) *env {
	t.Helper()
	base := t.TempDir()
	e := &env{t: t, root: filepath.Join(base, "volume1")}
	e.docker = filepath.Join(e.root, "docker")
	e.catalog = filepath.Join(base, "katalog")
	for _, d := range []string{e.docker, e.catalog, filepath.Join(base, "state"), filepath.Join(base, "run")} {
		os.MkdirAll(d, 0o755)
	}
	e.h = newFake(t)
	e.web = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(302) }))
	t.Cleanup(e.web.Close)
	var sock string
	e.ch, sock = startChronik(t, filepath.Join(base, "run"))
	cfg := Defaults()
	cfg.AppsDir, cfg.CatalogDir = e.docker, e.catalog
	cfg.StateDir, cfg.StatusFile, cfg.ChronikSocket = filepath.Join(base, "state"), filepath.Join(base, "run", "app-update.json"), sock
	cfg.CheckTime, cfg.Stable, cfg.Interval = Duration(600*time.Millisecond), Duration(30*time.Millisecond), Duration(5*time.Millisecond)
	e.u = &Updater{Config: cfg, Exec: e.h.exec, FS: fakeFS{root: e.docker}, Registry: fakeRegistry{e.h}, Platform: "linux/amd64",
		Log: func(f string, a ...any) { t.Logf(f, a...) }}
	return e
}

func write(t *testing.T, p, s string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func compose(image string, extra string) string {
	return "# header\nservices:\n  web:\n    image: " + image + "\n" + extra
}

// catalogApp installs "demo" with the old image and a template with the new one.
func (e *env) catalogApp(oldRef, newRef string) string {
	dir := filepath.Join(e.docker, "demo")
	write(e.t, filepath.Join(dir, markerFile), `{"id":"demo","image":"`+oldRef+`","installed_at":1}`)
	write(e.t, filepath.Join(dir, ".env"), "TZ=Europe/Berlin\n")
	write(e.t, filepath.Join(dir, "compose.yaml"), compose(oldRef, ""))
	write(e.t, filepath.Join(dir, "data", "db.txt"), "alt")
	write(e.t, filepath.Join(e.catalog, "demo", "compose.yaml"), compose(newRef, ""))
	write(e.t, filepath.Join(e.catalog, "demo", "meta.toml"), "image = \""+newRef+"\"\nweb_port = "+fmt.Sprint(e.web.Listener.Addr().(*net.TCPAddr).Port)+"\nweb_scheme = \"http\"\nfolders = [\"data\"]\n")
	e.h.local(oldRef, idOld, dgOld)
	e.h.remote[newRef] = fakeRemote{ID: idNew, Digest: dgNew, Created: time.Unix(1764000000, 0)}
	e.h.addContainer("demo", "web", oldRef, Mount{Type: "bind", Source: filepath.Join(dir, "data"), Destination: "/data", RW: true})
	return dir
}

func (e *env) run(only ...string) Status {
	e.t.Helper()
	st, err := e.u.Run(context.Background(), only...)
	if err != nil {
		e.t.Logf("Run: %v", err)
	}
	return st
}

func (e *env) project(st Status, name string) ProjectStatus {
	for _, p := range st.Projects {
		if p.Name == name {
			return p
		}
	}
	e.t.Fatalf("project %s not in status %+v", name, st)
	return ProjectStatus{}
}

func TestCatalogUpdateOK(t *testing.T) {
	e := setup(t)
	dir := e.catalogApp("demo/web:1.0", "demo/web:1.1")
	e.h.onUp = func(project, service, id string) { // the new version migrates its data
		write(t, filepath.Join(dir, "data", "db.txt"), "neu")
	}
	st := e.run()
	p := e.project(st, "demo")
	if p.Result != ResultUpdated {
		t.Fatalf("%+v", p)
	}
	if got := read(t, filepath.Join(dir, "compose.yaml")); got != compose("demo/web:1.1", "") {
		t.Errorf("compose.yaml: %q", got)
	}
	if c := e.h.container("demo", "web"); c.Image != idNew || c.State.Status != "running" {
		t.Errorf("container %+v", c)
	}
	if read(t, filepath.Join(dir, "data", "db.txt")) != "neu" {
		t.Error("data lost")
	}
	// the recovery point holds the old state, written after stopping
	if len(e.h.snapshots) != 1 || read(t, filepath.Join(e.h.snapshots[0], "demo", "data", "db.txt")) != "alt" {
		t.Errorf("snapshots %v", e.h.snapshots)
	}
	if e.h.called("compose -p demo --project-directory "+dir+" -f "+dir+"/compose.yaml --env-file "+dir+"/.env stop") != 1 {
		t.Errorf("calls: %v", e.h.calls)
	}
	if !strings.Contains(read(t, filepath.Join(dir, markerFile)), "demo/web:1.1") {
		t.Error("marker not updated")
	}
	// event
	if e.ch.results() != "demo/web:ok" {
		t.Fatalf("events %s", e.ch.results())
	}
	ev := e.ch.Events[0]
	if ev.Kind != "update.app" || ev.Data.Old != "1.0" || ev.Data.New != "1.1" || ev.Data.Published != 1764000000 || !ev.Data.Auto || ev.Data.Image != "demo/web:1.1" {
		t.Errorf("event %+v", ev)
	}
	// status file
	var s Status
	if err := json.Unmarshal([]byte(read(t, e.u.Config.StatusFile)), &s); err != nil || len(s.Projects) != 1 || s.Running {
		t.Errorf("status %v %+v", err, s)
	}
	// second run: nothing to do
	e.h.calls = nil
	st = e.run()
	if p := e.project(st, "demo"); p.Result != ResultCurrent {
		t.Errorf("second run %+v", p)
	}
	if e.h.called(" up ") != 0 {
		t.Error("second run started something")
	}
	if _, err := os.Stat(e.u.path(journalFile)); err == nil {
		t.Error("journal left behind")
	}
}

func TestCatalogRollback(t *testing.T) {
	e := setup(t)
	dir := e.catalogApp("demo/web:1.0", "demo/web:1.1")
	e.h.broken[idNew] = true
	e.h.onUp = func(project, service, id string) {
		if id == idNew {
			write(t, filepath.Join(dir, "data", "db.txt"), "kaputt-migriert")
			write(t, filepath.Join(dir, "data", "neu.txt"), "x")
		}
	}
	st := e.run()
	p := e.project(st, "demo")
	if p.Result != ResultRolledBack {
		t.Fatalf("%+v", p)
	}
	if got := read(t, filepath.Join(dir, "compose.yaml")); got != compose("demo/web:1.0", "") {
		t.Errorf("compose.yaml: %q", got)
	}
	if c := e.h.container("demo", "web"); c.Image != idOld || c.Config.Image != "demo/web:1.0" || c.State.Status != "running" {
		t.Errorf("container %+v", c)
	}
	if read(t, filepath.Join(dir, "data", "db.txt")) != "alt" {
		t.Error("data not restored")
	}
	if _, err := os.Stat(filepath.Join(dir, "data", "neu.txt")); err == nil {
		t.Error("file of the failed version still there")
	}
	// the state of the failed version is kept
	var after string
	for _, s := range e.h.snapshots {
		if strings.HasSuffix(s, "-fehlgeschlagen") {
			after = s
		}
	}
	if after == "" || read(t, filepath.Join(after, "demo", "data", "db.txt")) != "kaputt-migriert" {
		t.Errorf("snapshots %v", e.h.snapshots)
	}
	if e.ch.results() != "demo/web:rolled_back" {
		t.Fatalf("events %s", e.ch.results())
	}
	// the failed version is blocked: no second attempt
	e.h.calls = nil
	st = e.run()
	p = e.project(st, "demo")
	if p.Result != ResultReported || !strings.Contains(p.Text, "gesperrt") {
		t.Fatalf("second run %+v", p)
	}
	if e.h.called(" pull ") != 0 {
		t.Error("tried again")
	}
	// unblocking allows it again
	if n, err := e.u.Unblock("demo"); err != nil || n != 1 {
		t.Fatalf("unblock %d %v", n, err)
	}
	e.h.broken[idNew] = false
	if p := e.project(e.run(), "demo"); p.Result != ResultUpdated {
		t.Fatalf("after unblock %+v", p)
	}
}

func TestReportModeChangesNothing(t *testing.T) {
	e := setup(t)
	dir := filepath.Join(e.docker, "fremd")
	write(t, filepath.Join(dir, "compose.yaml"), compose("fremd/app:stable", ""))
	e.h.local("fremd/app:stable", idOld, dgOld)
	e.h.remote["fremd/app:stable"] = fakeRemote{ID: idNew, Digest: dgNew}
	e.h.addContainer("fremd", "web", "fremd/app:stable", Mount{Type: "bind", Source: dir, Destination: "/d", RW: true})
	e.u.Config.Projects = []Project{{Name: "fremd", Folder: dir}}
	e.u.Config.ForeignMode = ModeReport
	st := e.run()
	p := e.project(st, "fremd")
	if p.Result != ResultReported || p.Mode != ModeReport || len(p.Services) != 1 {
		t.Fatalf("%+v", p)
	}
	for _, c := range []string{" pull", " stop", " up ", "snapshot"} {
		if e.h.called(c) != 0 {
			t.Errorf("%q was called: %v", c, e.h.calls)
		}
	}
	if e.ch.results() != "fremd/web:notify_only" || e.ch.Events[0].Data.Auto {
		t.Fatalf("events %s", e.ch.results())
	}
	// reported once, not every night
	e.run()
	e.u.send(context.Background())
	if len(e.ch.Events) != 1 {
		t.Errorf("repeated report: %d", len(e.ch.Events))
	}
}

func TestAutoNeedsRecoveryPoint(t *testing.T) {
	e := setup(t)
	dir := e.catalogApp("demo/web:1.0", "demo/web:1.1")
	e.u.FS = fakeFS{root: e.docker, noBtrf: true} // ext4
	p := e.project(e.run(), "demo")
	if p.Result != ResultReported || !strings.Contains(p.Text, "kein Wiederherstellungspunkt") || !strings.Contains(p.Text, "Btrfs") {
		t.Fatalf("%+v", p)
	}
	if e.h.called(" pull") != 0 || read(t, filepath.Join(dir, "compose.yaml")) != compose("demo/web:1.0", "") {
		t.Error("changed something")
	}
}

func TestSnapshotFailureKeepsOldVersion(t *testing.T) {
	e := setup(t)
	dir := e.catalogApp("demo/web:1.0", "demo/web:1.1")
	e.h.failSnap = true
	p := e.project(e.run(), "demo")
	if p.Result != ResultError || !strings.Contains(p.Text, "Wiederherstellungspunkt fehlgeschlagen") {
		t.Fatalf("%+v", p)
	}
	if c := e.h.container("demo", "web"); c.Image != idOld || c.State.Status != "running" {
		t.Errorf("old version not running: %+v", c)
	}
	if read(t, filepath.Join(dir, "compose.yaml")) != compose("demo/web:1.0", "") {
		t.Error("compose.yaml not restored")
	}
	if _, err := os.Stat(e.u.path(journalFile)); err == nil {
		t.Error("journal left behind")
	}
}

func TestPullFailureChangesNothing(t *testing.T) {
	e := setup(t)
	dir := e.catalogApp("demo/web:1.0", "demo/web:1.1")
	e.h.failPull = true
	p := e.project(e.run(), "demo")
	if p.Result != ResultError || e.h.called(" stop") != 0 || e.h.called("snapshot") != 0 {
		t.Fatalf("%+v %v", p, e.h.calls)
	}
	if read(t, filepath.Join(dir, "compose.yaml")) != compose("demo/web:1.0", "") {
		t.Error("compose.yaml not restored")
	}
	if e.h.tags["demo/web:1.0"] != idOld {
		t.Error("tag moved")
	}
}

func TestNewDigestOfSameTag(t *testing.T) {
	e := setup(t)
	dir := filepath.Join(e.docker, "x")
	write(t, filepath.Join(dir, "compose.yaml"), compose("x/app:1", ""))
	write(t, filepath.Join(dir, "data", "f"), "1")
	e.h.local("x/app:1", idOld, dgOld)
	e.h.remote["x/app:1"] = fakeRemote{ID: idNew, Digest: dgNew}
	e.h.addContainer("x", "web", "x/app:1", Mount{Type: "bind", Source: filepath.Join(dir, "data"), Destination: "/d", RW: true})
	e.u.Config.Projects = []Project{{Name: "x", Folder: dir, Mode: ModeAuto}}
	p := e.project(e.run(), "x")
	if p.Result != ResultUpdated || p.Services[0].Old != short(idOld) && p.Services[0].New != short(dgNew) {
		t.Fatalf("%+v", p)
	}
	if e.h.container("x", "web").Image != idNew {
		t.Error("not updated")
	}
	if e.h.tags["ananas-rueckfall/x-0:"+e.u.now().Format("20060102T150405")] != "" {
		// tag was named with the time of the run; just make sure one exists
	}
	n := 0
	for k := range e.h.tags {
		if strings.HasPrefix(k, "ananas-rueckfall/") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("rollback tags: %d", n)
	}
	// same digest on the platform: an index digest change alone does not restart anything
	e.h.remote["x/app:1"] = fakeRemote{ID: idNew, Digest: "sha256:" + strings.Repeat("c", 64)}
	e.h.calls = nil
	p = e.project(e.run(), "x")
	if p.Result != ResultCurrent || e.h.called(" stop") != 0 {
		t.Fatalf("no-op update: %+v %v", p, e.h.calls)
	}
}

func TestDatabaseMajorNeverAutomatic(t *testing.T) {
	e := setup(t)
	dir := filepath.Join(e.docker, "db")
	write(t, filepath.Join(dir, "compose.yaml"), "services:\n  db:\n    image: postgres:17\n  mdb:\n    image: mariadb:latest\n")
	write(t, filepath.Join(dir, "data", "f"), "1")
	e.h.local("postgres:17", idOld, dgOld, "PG_MAJOR=17")
	e.h.local("mariadb:latest", idDB, dgOld, "MARIADB_VERSION=1:11.8.1+maria")
	e.h.remote["postgres:17"] = fakeRemote{ID: idNew, Digest: dgNew, Env: []string{"PG_MAJOR=18"}} // tag moved to a new major
	e.h.remote["mariadb:latest"] = fakeRemote{ID: "sha256:" + strings.Repeat("4", 64), Digest: dgNew, Env: []string{"MARIADB_VERSION=1:12.0.1+maria"}}
	m := Mount{Type: "bind", Source: filepath.Join(dir, "data"), Destination: "/d", RW: true}
	e.h.addContainer("db", "db", "postgres:17", m)
	e.h.addContainer("db", "mdb", "mariadb:latest", m)
	e.u.Config.Projects = []Project{{Name: "db", Folder: dir, Mode: ModeAuto}}
	p := e.project(e.run(), "db")
	if p.Result != ResultReported || !strings.Contains(p.Text, "mdb: Datenbank ohne feste Hauptversion") {
		t.Fatalf("%+v", p)
	}
	if e.h.called(" pull") != 0 {
		t.Error("pulled")
	}
	// the tag of a pinned major moves to a new major: caught after the pull, nothing started
	e.u.Config.Projects = []Project{{Name: "db", Folder: dir, Mode: ModeAuto, Data: []string{filepath.Join(dir, "data")}}}
	write(t, filepath.Join(dir, "compose.yaml"), "services:\n  db:\n    image: postgres:17\n")
	e.h.containers = e.h.containers[:1]
	p = e.project(e.run(), "db")
	if p.Result != ResultError || !strings.Contains(p.Text, "Hauptversion") || e.h.called(" stop") != 0 {
		t.Fatalf("%+v %v", p, e.h.calls)
	}
	if e.h.tags["postgres:17"] != idOld {
		t.Error("old tag not restored")
	}
	if e.h.container("db", "db").State.Status != "running" {
		t.Error("old database not running")
	}
}

func TestForbidden(t *testing.T) {
	for _, c := range []struct{ old, new, want string }{
		{"postgres:17", "postgres:18", "neue Datenbank-Hauptversion"},
		{"postgres:18.2-alpine", "postgres:18.7-alpine", ""},
		{"ghcr.io/immich-app/postgres:14-vectorchord0.4.3", "ghcr.io/immich-app/postgres:15-vectorchord0.5", "neue Datenbank-Hauptversion"},
		{"mariadb:latest", "mariadb:latest", "ohne feste Hauptversion"},
		{"redis:8", "redis:8", ""},
		{"valkey/valkey:9", "valkey/valkey:10", "neue Datenbank-Hauptversion"},
		{"nextcloud:34.0.1-apache", "nextcloud:36.0.0-apache", "überspringen"},
		{"nextcloud:34.0.1-apache", "nextcloud:35.0.3-apache", ""},
		{"vaultwarden/server:1.37.5", "vaultwarden/server:2.0.0", ""},
		{"ghcr.io/paperless-ngx/paperless-ngx:3.0.5", "ghcr.io/paperless-ngx/paperless-ngx:latest", ""},
	} {
		if got := forbidden(c.old, c.new); !strings.Contains(got, c.want) || (c.want == "") != (got == "") {
			t.Errorf("%s → %s: %q (wanted %q)", c.old, c.new, got, c.want)
		}
	}
}

func TestVersionAndOlder(t *testing.T) {
	for tag, want := range map[string][]int{"v3.31.0": {3, 31, 0}, "version-6.7.14": {6, 7, 14}, "18-alpine": {18}, "latest": nil, "12.4": {12, 4}, "26.11.3": {26, 11, 3}} {
		got := version(tag)
		if len(got) != len(want) {
			t.Errorf("%s: %v", tag, got)
			continue
		}
		for i := range got {
			if got[i] != want[i] {
				t.Errorf("%s: %v", tag, got)
			}
		}
	}
	if !older("1.9.0", "1.10.0") || older("2.0", "1.9") || older("1.0", "1.0") || older("latest", "1.0") {
		t.Error("older")
	}
}

func TestUserEditsAreKept(t *testing.T) {
	e := setup(t)
	dir := e.catalogApp("demo/web:1.0", "demo/web:1.1")
	// the user added a setting to compose.yaml
	edited := compose("demo/web:1.0", "    environment:\n      DOMAIN: https://nas.example\n")
	write(t, filepath.Join(dir, "compose.yaml"), edited)
	e.h.addContainer("demo", "x", "demo/web:1.0") // other container must not matter
	e.h.containers = e.h.containers[:1]
	// the template had the same shape before, only the image changed → first run knows no base
	p := e.project(e.run(), "demo")
	if p.Result != ResultReported {
		t.Fatalf("unknown base and edited file must only report: %+v", p)
	}
	if read(t, filepath.Join(dir, "compose.yaml")) != edited {
		t.Fatal("edited file touched")
	}
	// with the old template recorded as base, the image alone is replaced
	write(t, e.u.path("basis", "demo.yaml"), compose("demo/web:1.0", ""))
	p = e.project(e.run(), "demo")
	if p.Result != ResultUpdated {
		t.Fatalf("%+v", p)
	}
	want := compose("demo/web:1.1", "    environment:\n      DOMAIN: https://nas.example\n")
	if got := read(t, filepath.Join(dir, "compose.yaml")); got != want {
		t.Errorf("compose.yaml: %q", got)
	}
}

func TestTemplateStructureChange(t *testing.T) {
	e := setup(t)
	dir := e.catalogApp("demo/web:1.0", "demo/web:1.1")
	tmpl := compose("demo/web:1.1", "    environment:\n      NEU: ${NEW_VAR}\n")
	write(t, filepath.Join(e.catalog, "demo", "compose.yaml"), tmpl)
	write(t, e.u.path("basis", "demo.yaml"), compose("demo/web:1.0", ""))
	p := e.project(e.run(), "demo")
	if p.Result != ResultReported || !strings.Contains(p.Text, "NEW_VAR") {
		t.Fatalf("%+v", p)
	}
	// without a new variable the new template is taken over
	write(t, filepath.Join(e.catalog, "demo", "compose.yaml"), compose("demo/web:1.1", "    environment:\n      NEU: \"1\"\n"))
	if p := e.project(e.run(), "demo"); p.Result != ResultUpdated {
		t.Fatalf("%+v", p)
	}
	if !strings.Contains(read(t, filepath.Join(dir, "compose.yaml")), `NEU: "1"`) {
		t.Error("template not applied")
	}
}

func TestNoDowngradeFromTemplate(t *testing.T) {
	e := setup(t)
	e.catalogApp("demo/web:2.0", "demo/web:1.5") // the user is already further than the catalogue
	e.h.remote["demo/web:2.0"] = fakeRemote{ID: idOld, Digest: dgOld}
	p := e.project(e.run(), "demo")
	if p.Result != ResultCurrent || e.h.called(" pull") != 0 {
		t.Fatalf("%+v", p)
	}
}

func TestUnhealthyBeforeIsNotUpdated(t *testing.T) {
	e := setup(t)
	e.catalogApp("demo/web:1.0", "demo/web:1.1")
	e.h.containers[0].State.Health.Status = "unhealthy"
	p := e.project(e.run(), "demo")
	if p.Result != ResultReported || !strings.Contains(p.Text, "schon vor dem Update nicht in Ordnung") || e.h.called(" pull") != 0 {
		t.Fatalf("%+v", p)
	}
}

func TestStoppedProjectLeftAlone(t *testing.T) {
	e := setup(t)
	e.catalogApp("demo/web:1.0", "demo/web:1.1")
	e.h.containers[0].State.Status = "exited"
	if p := e.project(e.run(), "demo"); p.Result != ResultIdle || len(e.h.calls) > 6 && e.h.called(" pull") != 0 {
		t.Fatalf("%+v", p)
	}
}

func TestOffMode(t *testing.T) {
	e := setup(t)
	e.catalogApp("demo/web:1.0", "demo/web:1.1")
	e.u.Config.Projects = []Project{{Name: "demo", Mode: ModeOff}}
	if p := e.project(e.run(), "demo"); p.Result != ResultOff || e.h.called(" pull") != 0 {
		t.Fatalf("%+v", p)
	}
}

func TestDryRunChangesNothing(t *testing.T) {
	e := setup(t)
	dir := e.catalogApp("demo/web:1.0", "demo/web:1.1")
	e.u.DryRun = true
	st, err := e.u.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	p := e.project(st, "demo")
	if p.Result != ResultReported || !strings.Contains(p.Text, "würde automatisch aktualisieren") {
		t.Fatalf("%+v", p)
	}
	if e.h.called(" pull") != 0 || e.h.called(" stop") != 0 || e.h.called("btrfs") != 0 || len(e.ch.Events) != 0 {
		t.Errorf("calls %v", e.h.calls)
	}
	if read(t, filepath.Join(dir, "compose.yaml")) != compose("demo/web:1.0", "") {
		t.Error("file changed")
	}
	if _, err := os.Stat(e.u.Config.StatusFile); err == nil {
		t.Error("status file written")
	}
}

func TestResumeAfterCrash(t *testing.T) {
	e := setup(t)
	dir := e.catalogApp("demo/web:1.0", "demo/web:1.1")
	// the power failed while the new version ran: data was changed, compose.yaml replaced
	e.h.broken[idNew] = true
	e.h.failUp = 0
	var crash bool
	e.h.onUp = func(project, service, id string) {
		if id == idNew {
			write(t, filepath.Join(dir, "data", "db.txt"), "halb-migriert")
		}
	}
	// run the update with a context that is cancelled right after the new version started
	ctx, cancel := context.WithCancel(context.Background())
	old := e.h.onUp
	e.h.onUp = func(project, service, id string) {
		old(project, service, id)
		if id == idNew {
			crash = true
			cancel()
		}
	}
	e.u.Run(ctx)
	if !crash {
		t.Fatal("did not reach the new version")
	}
	// A cancelled run rolls back itself (shutdown must not leave the new version behind) …
	if c := e.h.container("demo", "web"); c.Image != idOld {
		t.Fatalf("after cancel: %+v", c)
	}
	// … and a hard crash leaves the journal, which "fortsetzen" works off:
	e.h.broken[idNew] = false
	j := &journal{Spec: ComposeSpec{Name: "demo", Folder: dir, Files: []string{filepath.Join(dir, "compose.yaml")}, EnvFile: filepath.Join(dir, ".env")},
		Candidates: []candidate{{Service: "web", Ref: "demo/web:1.0", NewRef: "demo/web:1.1", OldID: idOld, Digest: dgNew}},
		Refs:       map[string]string{"demo/web:1.0": idOld}, Running: []string{"web"}, CheckTime: Duration(time.Second), Mode: ModeAuto, Source: SourceCatalog}
	snap := filepath.Join(e.root, ".ananas", "appupdate", "demo", "x-1")
	if _, err := e.h.btrfs([]string{"subvolume", "snapshot", "-r", e.docker, snap}); err != nil {
		t.Fatal(err)
	}
	j.Points = []RecoveryPoint{{Subvolume: e.docker, Snapshot: snap, Paths: []string{filepath.Join(dir, "data")}}}
	write(t, filepath.Join(dir, "data", "db.txt"), "halb-migriert")
	write(t, filepath.Join(dir, "compose.yaml"), compose("demo/web:1.1", ""))
	write(t, filepath.Join(e.u.path("backup", "demo"), "x", "compose.yaml"), compose("demo/web:1.0", ""))
	j.Compose, j.Backup = filepath.Join(dir, "compose.yaml"), filepath.Join(e.u.path("backup", "demo"), "x", "compose.yaml")
	e.h.tags["demo/web:1.0"] = idNew // the tag had been moved
	if err := e.u.writeJournal(j, "up"); err != nil {
		t.Fatal(err)
	}
	if err := e.u.Resume(context.Background()); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(dir, "data", "db.txt")) != "alt" || read(t, filepath.Join(dir, "compose.yaml")) != compose("demo/web:1.0", "") || e.h.tags["demo/web:1.0"] != idOld {
		t.Errorf("not restored: %s", read(t, filepath.Join(dir, "data", "db.txt")))
	}
	if _, err := os.Stat(e.u.path(journalFile)); err == nil {
		t.Error("journal left behind")
	}
	if c := e.h.container("demo", "web"); c.Image != idOld || c.State.Status != "running" {
		t.Errorf("%+v", c)
	}
}

func TestDataPaths(t *testing.T) {
	root := t.TempDir()
	apps := filepath.Join(root, "docker")
	proj := filepath.Join(apps, "p")
	for _, d := range []string{"data", "consume", "cache"} {
		os.MkdirAll(filepath.Join(proj, d), 0o755)
	}
	media := filepath.Join(root, "photo")
	os.MkdirAll(media, 0o755)
	mk := func(src string, rw bool) Container {
		c := Container{Name: "/p-web-1"}
		c.Config.Labels = map[string]string{"com.docker.compose.project": "p", "com.docker.compose.service": "web"}
		c.Mounts = []Mount{{Type: "bind", Source: src, Destination: "/x", RW: rw}}
		return c
	}
	spec := ComposeSpec{Name: "p", Folder: proj}
	own := []Container{mk(filepath.Join(proj, "data"), true), mk(media, false), {Mounts: []Mount{{Type: "bind", Source: "/var/run/docker.sock", RW: true}}}}
	got, err := dataPaths(Project{}, spec, true, apps, own, own)
	if err != nil || len(got) != 1 || got[0] != filepath.Join(proj, "data") {
		t.Fatalf("%v %v", got, err)
	}
	// writable folder outside the project: refuse
	out := []Container{mk(media, true)}
	if _, err := dataPaths(Project{}, spec, false, apps, out, out); err == nil || !strings.Contains(err.Error(), "außerhalb") {
		t.Fatalf("outside: %v", err)
	}
	// … unless it is named explicitly
	if got, err := dataPaths(Project{Data: []string{media}}, spec, false, apps, out, out); err != nil || len(got) != 1 {
		t.Fatalf("explicit: %v %v", got, err)
	}
	// explicit list, but a writable folder is not covered
	two := []Container{mk(filepath.Join(proj, "data"), true), mk(filepath.Join(proj, "consume"), true)}
	if _, err := dataPaths(Project{Data: []string{filepath.Join(proj, "data")}}, spec, false, apps, two, two); err == nil || !strings.Contains(err.Error(), "weder in data noch in exclude_data") {
		t.Fatalf("uncovered: %v", err)
	}
	if got, err := dataPaths(Project{Data: []string{filepath.Join(proj, "data")}, NoData: []string{filepath.Join(proj, "consume")}}, spec, false, apps, two, two); err != nil || len(got) != 1 {
		t.Fatalf("ohne_daten: %v %v", got, err)
	}
	// the whole app folder is never a data folder (a file manager mounting /volume1/docker)
	whole := []Container{mk(apps, true)}
	if _, err := dataPaths(Project{Data: []string{apps}}, spec, false, apps, whole, whole); err == nil || !strings.Contains(err.Error(), "ganzen App-Ordner") {
		t.Fatalf("whole: %v", err)
	}
	// another container writes into our data
	other := mk(filepath.Join(proj, "data", "sub"), true)
	other.Name = "/fremd"
	other.Config.Labels = map[string]string{"com.docker.compose.project": "fremd", "com.docker.compose.service": "w"}
	if _, err := dataPaths(Project{}, spec, true, apps, own, append(append([]Container{}, own...), other)); err == nil || !strings.Contains(err.Error(), "auch von fremd") {
		t.Fatalf("shared: %v", err)
	}
	// … but one that mounts a parent (file manager) is not a problem
	parent := mk(apps, true)
	parent.Name = "/dateimanager"
	parent.Config.Labels = map[string]string{"com.docker.compose.project": "dm", "com.docker.compose.service": "dm"}
	if _, err := dataPaths(Project{}, spec, true, apps, own, append(append([]Container{}, own...), parent)); err != nil {
		t.Fatalf("parent mount: %v", err)
	}
}

func TestExpireOnlyOwnSnapshots(t *testing.T) {
	e := setup(t)
	now := time.Now()
	e.u.Now = func() time.Time { return now }
	mp := filepath.Join(e.root, ".ananas", "appupdate", "demo")
	old, failed, foreign := filepath.Join(mp, "old-1"), filepath.Join(mp, "old-1-fehlgeschlagen"), filepath.Join(e.root, "meins")
	for _, d := range []string{old, failed, foreign} {
		os.MkdirAll(d, 0o755)
	}
	e.u.persist = persisted{Kept: []kept{
		{Project: "demo", Time: now.Add(-15 * 24 * time.Hour).Unix(), Snapshots: []string{old, failed, foreign}, Tags: []string{"ananas-rueckfall/demo-0:x"}},
		{Project: "demo", Time: now.Add(-1 * time.Hour).Unix(), Snapshots: []string{filepath.Join(mp, "neu-1")}}}}
	e.h.tags["ananas-rueckfall/demo-0:x"] = idOld
	e.u.expire(context.Background())
	if _, err := os.Stat(old); err == nil {
		t.Error("old recovery point kept")
	}
	if _, err := os.Stat(failed); err != nil {
		t.Error("failed state deleted")
	}
	if _, err := os.Stat(foreign); err != nil {
		t.Error("foreign folder deleted")
	}
	if len(e.u.persist.Kept) != 1 || e.h.tags["ananas-rueckfall/demo-0:x"] != "" {
		t.Errorf("kept %+v tags %v", e.u.persist.Kept, e.h.tags)
	}
}

func TestEventsQueuedWhenChronikDown(t *testing.T) {
	e := setup(t)
	e.catalogApp("demo/web:1.0", "demo/web:1.1")
	e.ch.fail = true
	e.run()
	if len(e.u.persist.Pending) != 1 {
		t.Fatalf("pending %d", len(e.u.persist.Pending))
	}
	var st persisted
	json.Unmarshal([]byte(read(t, e.u.path(stateFile))), &st)
	if len(st.Pending) != 1 {
		t.Error("not saved")
	}
	e.ch.fail = false
	e.run() // next night
	if e.ch.results() != "demo/web:ok" {
		t.Errorf("events %s", e.ch.results())
	}
}

func TestLockPreventsSecondRun(t *testing.T) {
	e := setup(t)
	un, err := e.u.lock()
	if err != nil {
		t.Fatal(err)
	}
	defer un()
	if _, err := e.u.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "already running") {
		t.Fatalf("%v", err)
	}
}

func TestLocateFromLabels(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "docker-compose.yml"), "services: {}\n")
	spec := ComposeSpec{Name: "p", Folder: dir}
	if err := locate(&spec, nil); err != nil || len(spec.Files) != 1 || !strings.HasSuffix(spec.Files[0], "docker-compose.yml") {
		t.Fatalf("%v %+v", err, spec)
	}
	c := Container{}
	c.Config.Labels = map[string]string{"com.docker.compose.project.working_dir": "/a", "com.docker.compose.project.config_files": "/a/x.yaml,/a/y.yaml"}
	spec = ComposeSpec{Name: "p"}
	if err := locate(&spec, []Container{c}); err != nil || spec.Folder != "/a" || len(spec.Files) != 2 {
		t.Fatalf("%v %+v", err, spec)
	}
}

// A crash before the new version ran (pull or stop phase): the data was never touched, only the
// compose file, the image tags and – after "stop" – the running containers need care.
func TestResumeEarlyPhases(t *testing.T) {
	for _, phase := range []string{"pull", "stop"} {
		t.Run(phase, func(t *testing.T) {
			e := setup(t)
			dir := e.catalogApp("demo/web:1.0", "demo/web:1.1")
			write(t, filepath.Join(dir, "compose.yaml"), compose("demo/web:1.1", ""))
			bak := filepath.Join(e.u.path("backup", "demo"), "x", "compose.yaml")
			write(t, bak, compose("demo/web:1.0", ""))
			e.h.tags["demo/web:1.0"] = idNew // pull had moved the tag
			if phase == "stop" {
				e.h.containers[0].State.Status = "exited"
			}
			j := &journal{Spec: ComposeSpec{Name: "demo", Folder: dir, Files: []string{filepath.Join(dir, "compose.yaml")}},
				Candidates: []candidate{{Service: "web", Ref: "demo/web:1.0", NewRef: "demo/web:1.1", OldID: idOld, Digest: dgNew}},
				Refs:       map[string]string{"demo/web:1.0": idOld}, Running: []string{"web"}, Compose: filepath.Join(dir, "compose.yaml"),
				Backup: bak, CheckTime: Duration(time.Second), Source: SourceCatalog}
			if err := e.u.writeJournal(j, phase); err != nil {
				t.Fatal(err)
			}
			if err := e.u.Resume(context.Background()); err != nil {
				t.Fatal(err)
			}
			if read(t, filepath.Join(dir, "compose.yaml")) != compose("demo/web:1.0", "") || e.h.tags["demo/web:1.0"] != idOld {
				t.Error("compose file or tag not restored")
			}
			if c := e.h.container("demo", "web"); c.State.Status != "running" || c.Image != idOld {
				t.Errorf("old version not running: %+v", c)
			}
			if read(t, filepath.Join(dir, "data", "db.txt")) != "alt" {
				t.Error("data touched")
			}
			if e.h.called("subvolume snapshot") != 0 {
				t.Error("restored from a snapshot although the new version never ran")
			}
			if _, err := os.Stat(e.u.path(journalFile)); err == nil {
				t.Error("journal left behind")
			}
		})
	}
}

func TestCheckDefsRefusesOptionLikeNames(t *testing.T) {
	if err := checkDefs(map[string]serviceDef{"web": {Image: "nginx:1"}}); err != nil {
		t.Error(err)
	}
	for _, d := range []map[string]serviceDef{{"--rmi": {Image: "nginx"}}, {"web": {Image: "-x"}}} {
		if checkDefs(d) == nil {
			t.Errorf("%v accepted", d)
		}
	}
}

// compose gives up when a dependency is unhealthy for a moment; the update waits and starts again.
func TestSlowDependencyIsRetried(t *testing.T) {
	e := setup(t)
	e.catalogApp("demo/web:1.0", "demo/web:1.1")
	e.h.failUp = 1
	e.h.upText = "dependency failed to start: container demo-db-1 is unhealthy"
	st, err := e.u.Run(context.Background())
	if err != nil || len(st.Projects) != 1 || st.Projects[0].Result != ResultUpdated {
		t.Fatalf("%v %+v", err, st.Projects)
	}
	if c := e.h.container("demo", "web"); c.Image != idNew {
		t.Fatalf("not updated: %+v", c)
	}
}

// A rollback that is repeated (or an old interrupted update) must not put the data back again:
// everything added since would be lost.
func TestResumeKeepsNewerData(t *testing.T) {
	for name, j0 := range map[string]journal{
		"already restored": {Restored: true},
		"stale":            {},
	} {
		t.Run(name, func(t *testing.T) {
			e := setup(t)
			dir := e.catalogApp("demo/web:1.0", "demo/web:1.1")
			snap := filepath.Join(e.root, ".ananas", "appupdate", "demo", "x-1")
			os.MkdirAll(filepath.Dir(snap), 0o755)
			if _, err := e.h.btrfs([]string{"subvolume", "snapshot", "-r", e.docker, snap}); err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(dir, "data", "db.txt"), "added later")
			j := j0
			j.Spec = ComposeSpec{Name: "demo", Folder: dir, Files: []string{filepath.Join(dir, "compose.yaml")}, EnvFile: filepath.Join(dir, ".env")}
			j.Refs, j.Running, j.CheckTime, j.Mode, j.Source = map[string]string{"demo/web:1.0": idOld}, []string{"web"}, Duration(time.Second), ModeAuto, SourceCatalog
			j.Points = []RecoveryPoint{{Subvolume: e.docker, Snapshot: snap, Paths: []string{filepath.Join(dir, "data")}}}
			if err := e.u.writeJournal(&j, PhaseRollback); err != nil {
				t.Fatal(err)
			}
			if name == "stale" {
				e.u.Now = func() time.Time { return time.Now().Add(24 * time.Hour) }
			}
			if err := e.u.Resume(context.Background()); err != nil {
				t.Fatal(err)
			}
			if b, _ := os.ReadFile(filepath.Join(dir, "data", "db.txt")); string(b) != "added later" {
				t.Fatalf("data was put back: %q", b)
			}
		})
	}
}
