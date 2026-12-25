package catalog

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"nasportal/catalog"
	"nasportal/internal/jobs"
	"nasportal/internal/model"
)

func TestEmbeddedTemplates(t *testing.T) {
	ts, errs := Load(catalog.Files)
	for _, e := range errs {
		t.Error(e)
	}
	if len(ts) < 77 {
		t.Fatalf("%d templates", len(ts))
	}
	webPorts := map[int]string{}
	reserved := map[int]bool{22: true, 80: true, 139: true, 443: true, 445: true, 2200: true, 2283: true, 3000: true,
		5000: true, 5001: true, 5002: true, 5003: true, 8443: true, 8777: true, 9090: true,
		5020: true, 8099: true, 8124: true, 8778: true, 51820: true}
	for _, tp := range ts {
		m := tp.Meta
		if m.Service == nil {
			if other, dup := webPorts[m.WebPort]; dup {
				t.Errorf("%s and %s share web port %d", m.ID, other, m.WebPort)
			}
			webPorts[m.WebPort] = m.ID
		}
		for _, p := range m.PortList() {
			if reserved[p.Number] {
				t.Errorf("%s uses reserved port %d", m.ID, p.Number)
			}
		}
		if m.DescriptionEN == "" || m.License == "" || m.Homepage == "" || m.MemoryMB == 0 {
			t.Errorf("%s: incomplete meta", m.ID)
		}
		if !strings.Contains(string(tp.Compose), "restart: unless-stopped") || !strings.Contains(string(tp.Compose), "mem_limit:") {
			t.Errorf("%s: compose without restart policy or memory limit", m.ID)
		}
		if strings.Contains(string(tp.Compose), "privileged") || strings.Contains(string(tp.Compose), "network_mode: host") ||
			strings.Contains(string(tp.Compose), "docker.sock") {
			t.Errorf("%s: compose asks for too many rights", m.ID)
		}
	}
	// AdGuard needs the explicit acknowledgement because of port 53
	for _, tp := range ts {
		if tp.Meta.ID == "adguard-home" && !tp.Meta.NeedsAck {
			t.Error("adguard-home must need an acknowledgement")
		}
	}
}

func TestValidateRejects(t *testing.T) {
	good := `id = "x"
name = "X"
description = "d"
image = "a/b:1.0"
web_port = 8000
web_scheme = "http"
ports = ["8000/tcp"]
`
	compose := "services:\n  x:\n    image: a/b:1.0\n    ports:\n      - \"8000:80\"\n"
	cases := map[string][2]string{
		"latest":      {strings.Replace(good, "a/b:1.0", "a/b:latest", 1), strings.Replace(compose, "1.0", "latest", 1)},
		"wrong image": {good, strings.Replace(compose, "1.0", "2.0", 1)},
		"port":        {good, strings.Replace(compose, "8000:80", "8001:80", 1)},
		"undef var":   {good, compose + "    environment:\n      A: ${SECRET}\n"},
		"bad gen":     {good + "[[env]]\nname = \"A\"\ngenerate = \"shell:rm\"\n", compose},
		"folder":      {strings.Replace(good, `ports`, `folders = ["../etc"]`+"\nports", 1), compose},
		"id":          {strings.Replace(good, `id = "x"`, `id = "y"`, 1), compose},
		"unknown key": {good + "privileged = true\n", compose},
	}
	if ts, errs := Load(fstest.MapFS{"x/meta.toml": {Data: []byte(good)}, "x/compose.yaml": {Data: []byte(compose)}}); len(ts) != 1 || len(errs) != 0 {
		t.Fatalf("good template rejected: %v", errs)
	}
	for name, c := range cases {
		ts, errs := Load(fstest.MapFS{"x/meta.toml": {Data: []byte(c[0])}, "x/compose.yaml": {Data: []byte(c[1])}})
		if len(ts) != 0 || len(errs) == 0 {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestProcNetAndConflicts(t *testing.T) {
	tcp := `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 00000000:1FA0 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 1 1 0000000000000000 100 0 0 10 0
   1: 3500007F:0035 00000000:0000 0A 00000000:00000000 00:00000000 00000000   101        0 2 1 0000000000000000 100 0 0 10 0
   2: 0100007F:0BB9 0100007F:D2F0 01 00000000:00000000 00:00000000 00000000     0        0 3 1 0000000000000000 100 0 0 10 0
`
	l := ParseProcNet([]byte(tcp), "tcp")
	if len(l) != 2 || l[0].Port != 8096 || !l[0].IP.IsUnspecified() || l[1].Port != 53 || l[1].IP.String() != "127.0.0.53" {
		t.Fatalf("listeners: %+v", l)
	}
	tcp6 := "h\n   0: 00000000000000000000000001000000:1F90 00000000000000000000000000000000:0000 0A 0 0 0 0 0 1\n"
	if l6 := ParseProcNet([]byte(tcp6), "tcp"); len(l6) != 1 || l6[0].IP.String() != "::1" || l6[0].Port != 8080 {
		t.Fatalf("tcp6: %+v", l6)
	}
	m := Meta{ID: "adguard-home", Ports: []string{"53/tcp@DNS_BIND", "53/udp@DNS_BIND", "3005/tcp", "8096/tcp"}}
	u := Usage{Reserved: []int{3005}, Listeners: l, Containers: []model.Container{
		{Name: "pihole", Project: "pihole", Ports: []string{"53→53/udp"}},
		{Name: "self", Project: "adguard-home", Ports: []string{"3005→3000/tcp"}}}}
	c := Conflicts(m, map[string]string{"DNS_BIND": "192.168.1.52"}, u)
	want := "3005/tcp (reserved),53/udp (container pihole),8096/tcp (in use by 0.0.0.0)"
	if strings.Join(c, ",") != want {
		t.Fatalf("conflicts: %v", c)
	}
	// bound to 127.0.0.53 itself it would collide
	if c := Conflicts(m, map[string]string{"DNS_BIND": "127.0.0.53"}, Usage{Listeners: l}); len(c) != 2 {
		t.Fatalf("loopback bind: %v", c)
	}
}

func TestEnvRoundTrip(t *testing.T) {
	m := Meta{ID: "x", Owner: "1000:100", Env: []EnvDef{{Name: "A", Generate: "secret"}, {Name: "B", Default: "two words"},
		{Name: "U", Generate: "uid"}, {Name: "G", Generate: "gid"}, {Name: "URL", Generate: "host_url:8096"},
		{Name: "D", Generate: "dir:/nonexistent|./media"}, {Name: "P", Generate: "password"}, {Name: "ID", Generate: "uuid"}}}
	h := Host{Hostname: func() (string, error) { return "nas", nil }, LANIP: func() (string, error) { return "192.168.1.52", nil },
		TZ: func() string { return "Europe/Berlin" }, DirOK: func(string) bool { return false }}
	v, err := h.Values(m, map[string]string{"P": "abcdefghijKLMNOPQRST"})
	if err != nil {
		t.Fatal(err)
	}
	if len(v["A"]) != 43 || v["U"] != "1000" || v["G"] != "100" || v["URL"] != "http://192.168.1.52:8096" || v["D"] != "./media" ||
		v["P"] != "abcdefghijKLMNOPQRST" || len(v["ID"]) != 36 {
		t.Fatalf("values: %v", v)
	}
	text, err := EnvText(m, v)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "B='two words'\n") {
		t.Errorf("quoting: %s", text)
	}
	back := ParseEnv([]byte(text))
	for k, want := range v {
		if back[k] != want {
			t.Errorf("%s: %q != %q", k, back[k], want)
		}
	}
	if _, err := EnvText(m, map[string]string{"A": "x'\ny"}); err == nil {
		t.Error("newline accepted")
	}
}

func runJob(t *testing.T, r jobs.Runner) []string {
	var lines []string
	if err := r(context.Background(), func(s string) { lines = append(lines, s) }); err != nil {
		t.Fatalf("job: %v (%v)", err, lines)
	}
	return lines
}

func TestInstallRemove(t *testing.T) {
	root := t.TempDir()
	apps := filepath.Join(root, "volume1", "docker")
	os.MkdirAll(apps, 0o755)
	os.MkdirAll(filepath.Join(root, "proc", "net"), 0o755)
	os.WriteFile(filepath.Join(root, "proc/net/tcp"), []byte("h\n   0: 00000000:1F90 00000000:0000 0A 0 0 0 0 0 1\n"), 0o644) // 8080
	var chowned []string
	m := &Manager{Templates: catalog.Files, AppsDir: apps, Reserved: []int{22}, Root: root, BackupDir: filepath.Join(root, "backup"),
		Host: Host{Hostname: func() (string, error) { return "nas", nil }, LANIP: func() (string, error) { return "192.168.1.52", nil },
			TZ: func() string { return "Europe/Berlin" }, DirOK: func(string) bool { return false }},
		Compose: []string{"echo", "compose"}, Now: func() time.Time { return time.Unix(1764320000, 0) },
		Chown: func(p string, uid, gid int) error { chowned = append(chowned, filepath.Base(p)); return nil }}

	if _, _, err := m.Install(context.Background(), "../etc", false, "admin"); model.KindOf(err) != model.KindInvalid {
		t.Fatal("path id accepted")
	}
	if _, _, err := m.Install(context.Background(), "adguard-home", false, "admin"); model.KindOf(err) != model.KindInvalid {
		t.Fatal("adguard without acknowledgement")
	}
	// a foreign folder is never taken over
	os.MkdirAll(filepath.Join(apps, "navidrome"), 0o755)
	if _, _, err := m.Install(context.Background(), "navidrome", false, "admin"); model.KindOf(err) != model.KindConflict {
		t.Fatalf("foreign folder: %v", err)
	}
	if _, _, err := m.Remove(context.Background(), "navidrome", true, "navidrome", false); model.KindOf(err) != model.KindDenied {
		t.Fatalf("foreign folder removable: %v", err)
	}
	// a hand-made compose project of the same name blocks too
	m.Containers = func(context.Context) ([]model.Container, error) {
		return []model.Container{{Name: "jellyfin", Project: "jellyfin", State: "running"}}, nil
	}
	if _, _, err := m.Install(context.Background(), "jellyfin", false, "admin"); model.KindOf(err) != model.KindConflict {
		t.Fatalf("foreign project: %v", err)
	}
	for _, a := range m.State(context.Background()).Apps {
		if a.ID == "jellyfin" && len(a.Conflicts) != 1 || a.ID == "navidrome" && len(a.Conflicts) != 1 {
			t.Errorf("%s conflicts: %v", a.ID, a.Conflicts)
		}
	}
	m.Containers = nil

	dir, run, creds, err := m.InstallWithCredentials(context.Background(), "opencloud", false, "admin")
	if err != nil {
		t.Fatal(err)
	}
	lines := runJob(t, run)
	if !strings.Contains(strings.Join(lines, "\n"), "-p opencloud --env-file "+dir+"/.env pull --quiet") ||
		!strings.Contains(strings.Join(lines, "\n"), "-p opencloud --env-file "+dir+"/.env up -d --quiet-pull") {
		t.Fatalf("job output: %v", lines)
	}
	// the initial password is in the answer, never in the job log
	if len(creds) != 1 || creds[0].Name != "ADMIN_PASSWORD" || len(creds[0].Value) != 20 ||
		strings.Contains(strings.Join(lines, "\n"), creds[0].Value) {
		t.Fatalf("credentials %v / log %v", creds, lines)
	}
	env, _ := os.ReadFile(filepath.Join(dir, ".env"))
	st, _ := os.Stat(filepath.Join(dir, ".env"))
	vals := ParseEnv(env)
	if st.Mode().Perm() != 0o600 || len(vals["ADMIN_PASSWORD"]) != 20 || vals["OC_URL"] != "https://192.168.1.52:9200" {
		t.Fatalf(".env: %v %s", st.Mode(), env)
	}
	if strings.Join(chowned, ",") != "config,data" {
		t.Errorf("chowned: %v", chowned)
	}
	k := m.State(context.Background())
	var oc model.CatalogApp
	for _, a := range k.Apps {
		if a.ID == "opencloud" {
			oc = a
		}
	}
	if !oc.Installed || !oc.DataPresent || oc.InstalledAt != 1764320000 {
		t.Fatalf("state: %+v", oc)
	}
	if _, _, err := m.Install(context.Background(), "opencloud", false, "admin"); model.KindOf(err) != model.KindConflict {
		t.Fatal("double install")
	}

	// remove without deleting: data and secrets stay, reinstall reuses them
	_, run, err = m.Remove(context.Background(), "opencloud", false, "", false)
	if err != nil {
		t.Fatal(err)
	}
	runJob(t, run)
	if mk := ReadMarker(dir); mk == nil || !mk.Removed {
		t.Fatal("marker not updated")
	}
	_, run, err = m.Install(context.Background(), "opencloud", false, "admin")
	if err != nil {
		t.Fatal(err)
	}
	runJob(t, run)
	env2, _ := os.ReadFile(filepath.Join(dir, ".env"))
	if ParseEnv(env2)["ADMIN_PASSWORD"] != vals["ADMIN_PASSWORD"] {
		t.Fatal("reinstall generated a new password")
	}
	// the earlier compose.yaml and .env were saved before overwriting
	saved := 0
	filepath.WalkDir(filepath.Join(root, "backup"), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, filepath.Join("opencloud", ".env")) {
			saved++
		}
		return nil
	})
	if saved != 1 {
		t.Fatalf("backup of .env: %d", saved)
	}

	// deleting needs the id typed
	if _, _, err := m.Remove(context.Background(), "opencloud", true, "OpenCloud", false); model.KindOf(err) != model.KindInvalid {
		t.Fatal("delete without exact confirmation")
	}
	var removed []string
	m.RemoveImage = func(_ context.Context, ref string) error {
		removed = append(removed, ref)
		return model.Errorf(model.KindBusy, "conflict: unable to remove repository reference (must force) - container abc is using its referenced image")
	}
	_, run, err = m.Remove(context.Background(), "opencloud", true, "opencloud", true)
	if err != nil {
		t.Fatal(err)
	}
	if out := strings.Join(runJob(t, run), "\n"); !strings.Contains(out, "image kept, still in use: opencloudeu/opencloud:9.1.1") {
		t.Fatalf("image step: %s", out)
	}
	if len(removed) != 1 || removed[0] != "opencloudeu/opencloud:9.1.1" {
		t.Fatalf("removed %v", removed)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("folder not deleted")
	}
	if _, err := os.Stat(filepath.Join(apps, "navidrome")); err != nil {
		t.Fatal("foreign folder touched")
	}
}
