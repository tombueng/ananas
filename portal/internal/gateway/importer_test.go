package gateway

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const haSite = `# Home Assistant window
upstream ha { server 192.168.1.147:8123; }
server {
    listen 8124 ssl;
    listen [::]:8124 ssl;
    server_name disk.example.org;
    ssl_certificate /etc/letsencrypt/live/disk.example.org/fullchain.pem;
    location / {
        proxy_pass http://ha;
        proxy_set_header Host $host; # comment { with brace
    }
}
`

const paperlessSite = `server {
    listen 8778;
    server_name paperless;
    location /static/ { alias /srv/static/; }
    location / { proxy_pass http://127.0.0.1:8000; }
}
`

func writeSites(t *testing.T) string {
	dir := t.TempDir()
	avail := filepath.Join(dir, "sites-available")
	en := filepath.Join(dir, "sites-enabled")
	os.MkdirAll(avail, 0o755)
	os.MkdirAll(en, 0o755)
	files := map[string]string{
		"ha.conf":              haSite,
		"paperless.conf":       paperlessSite,
		"static.conf":          "server { listen 8080; root /srv/www; }\n",
		"cockpit.conf":         "server { listen 9091 ssl; location / { proxy_pass https://127.0.0.1:9090/machines; } }\n",
		"var.conf":             "server { listen 8081; location / { proxy_pass http://$backend; } }\n",
		"ananas-gw-other.conf": "server { listen 3456 ssl; location / { proxy_pass http://127.0.0.1:13456; } }\n",
		"broken.conf":          "server { listen 1;\n",
	}
	for n, c := range files {
		os.WriteFile(filepath.Join(avail, n), []byte(c), 0o644)
		os.Symlink(filepath.Join("..", "sites-available", n), filepath.Join(en, n))
	}
	return en
}

func TestParseNginx(t *testing.T) {
	ds, err := ParseNginx(haSite)
	if err != nil || len(ds) != 2 || ds[1].Name != "server" || len(ds[1].Block) < 4 {
		t.Fatalf("%v %+v", err, ds)
	}
	for _, bad := range []string{"server {", "listen 80", "}", "a 'b;"} {
		if _, err := ParseNginx(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestImportScanProposesAndChangesNothing(t *testing.T) {
	en := writeSites(t)
	before := snapshot(t, filepath.Dir(en))
	cs, err := ImportScan(ImportEnv{Dirs: []string{en}, Services: map[string]Service{}, KnownVMs: map[string]string{"192.168.1.147": "homeassistant"},
		Host: "disk.example.org", Certificate: "/etc/letsencrypt/live/x/fullchain.pem"})
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]ImportCandidate{}
	for _, c := range cs {
		by[c.File] = c
	}
	if _, ok := by["ananas-gw-other.conf"]; ok {
		t.Error("own file listed")
	}
	if _, ok := by["broken.conf"]; ok {
		t.Error("unparsable file listed")
	}
	ha := by["ha.conf"]
	if !ha.Importable || ha.Service.ID != "vm-homeassistant" || ha.Service.Kind != "vm" || ha.Service.Target != "192.168.1.147:8123" ||
		ha.Service.Port != 8124 || !ha.SSL || ha.Service.Scheme != "http" || !strings.HasSuffix(ha.Service.Certificate, "fullchain.pem") ||
		ha.Conflict == "" || ha.SuggestedPort == 0 || ha.SuggestedPort == 8124 {
		t.Fatalf("%+v", ha)
	}
	pl := by["paperless.conf"]
	if !pl.Importable || pl.Service.Target != "127.0.0.1:8000" || pl.Service.Port != 8778 || pl.Service.Kind != "url" || len(pl.Notes) == 0 {
		t.Fatalf("%+v", pl)
	}
	ck := by["cockpit.conf"]
	if ck.Importable || !strings.Contains(strings.Join(ck.Notes, " "), "path prefix") {
		t.Fatalf("%+v", ck)
	}
	if by["static.conf"].Importable || by["var.conf"].Importable {
		t.Error("static site or variable target importable")
	}
	for _, c := range cs {
		if c.Importable {
			if err := c.Service.Validate0(); err != nil {
				t.Errorf("%s: proposal invalid: %v", c.File, err)
			}
		}
	}
	if after := snapshot(t, filepath.Dir(en)); after != before {
		t.Fatal("the import changed files")
	}
}

func snapshot(t *testing.T, root string) string {
	var b strings.Builder
	filepath.Walk(root, func(p string, i os.FileInfo, err error) error {
		if err == nil {
			data, _ := os.ReadFile(p)
			b.WriteString(p + "|" + i.ModTime().String() + "|" + string(data) + "\n")
		}
		return nil
	})
	return b.String()
}

func TestApplyRefusesPortOfForeignSite(t *testing.T) {
	m, _ := newMgr(t, &fakeNginx{})
	os.WriteFile(filepath.Join(m.SitesEnabled, "old.conf"), []byte("server { listen 3456 ssl; location / { proxy_pass http://127.0.0.1:1; } }"), 0o644)
	err := m.Apply(context.Background(), svc("auto"))
	if err == nil || !strings.Contains(err.Error(), "old.conf") {
		t.Fatalf("%v", err)
	}
	if _, e := os.Stat(filepath.Join(m.SitesAvailable, FileName("vikunja"))); e == nil {
		t.Fatal("file written despite the conflict")
	}
	os.Remove(filepath.Join(m.SitesEnabled, "old.conf"))
	if err := m.Apply(context.Background(), svc("auto")); err != nil {
		t.Fatal(err)
	}
	// its own file does not count as a conflict
	if err := m.Apply(context.Background(), svc("auto")); err != nil {
		t.Fatal(err)
	}
	cs, err := m.Import(nil, "disk.example.org")
	if err != nil || len(cs) != 0 {
		t.Fatalf("%v %v", cs, err)
	}
}

func TestImportIDsStayValid(t *testing.T) {
	en := writeSites(t)
	long := strings.Repeat("longvmname", 5)
	used := map[string]Service{}
	for _, id := range []string{"vm-" + idFrom(long)[:29]} {
		used[id] = Service{ID: id}
	}
	cs, err := ImportScan(ImportEnv{Dirs: []string{en}, Services: used, KnownVMs: map[string]string{"192.168.1.147": long},
		Host: "disk.example.org", Certificate: "/etc/letsencrypt/live/x/fullchain.pem"})
	if err != nil {
		t.Fatal(err)
	}
	seen := false
	for _, c := range cs {
		if c.Service.Kind == "vm" {
			seen = true
			if !ValidID(c.Service.ID) {
				t.Errorf("invalid id %q (%d)", c.Service.ID, len(c.Service.ID))
			}
		}
	}
	if !seen {
		t.Fatal("no vm candidate")
	}
}
