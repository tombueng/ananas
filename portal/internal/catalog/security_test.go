package catalog

// Regression test: values from an existing .env must not create folders outside the app
// folder or run the container as root.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nasportal/catalog"
)

func TestN4EnvValuesChecked(t *testing.T) {
	root := t.TempDir()
	apps := filepath.Join(root, "volume1", "docker")
	dir := filepath.Join(apps, "jellyfin")
	os.MkdirAll(dir, 0o777)
	os.MkdirAll(filepath.Join(root, "proc", "net"), 0o755)
	os.WriteFile(filepath.Join(root, "proc/net/tcp"), []byte("h\n"), 0o644)
	os.WriteFile(filepath.Join(dir, MarkerFile), []byte(`{"id":"jellyfin","image":"jellyfin/jellyfin:12.4","removed":true}`), 0o644)
	os.WriteFile(filepath.Join(dir, ".env"), []byte("PUID=0\nPGID=0\nMEDIA_DIR=./../../../ausserhalb-angelegt\nPUBLISHED_URL=http://evil.example\n"), 0o600)

	var chowned []string
	m := &Manager{Templates: catalog.Files, AppsDir: apps, Root: root, BackupDir: filepath.Join(root, "backup"),
		Host: Host{Hostname: func() (string, error) { return "nas", nil }, LANIP: func() (string, error) { return "192.168.1.52", nil },
			TZ: func() string { return "Europe/Berlin" }, DirOK: func(string) bool { return false }},
		Compose: []string{"echo", "compose"}, Now: func() time.Time { return time.Unix(1764320000, 0) },
		Chown: func(p string, uid, gid int) error { chowned = append(chowned, p); return nil }}
	if _, _, err := m.Install(context.Background(), "jellyfin", false, "admin"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "ausserhalb-angelegt")); err == nil {
		t.Fatal("folder created outside the app folder")
	}
	for _, p := range chowned {
		if filepath.Dir(p) != dir {
			t.Fatalf("chown outside the app folder: %s", p)
		}
	}
	env, _ := os.ReadFile(filepath.Join(dir, ".env"))
	vals := ParseEnv(env)
	if vals["PUID"] != "1000" || vals["PGID"] != "1000" || vals["MEDIA_DIR"] != "./media" || vals["PUBLISHED_URL"] != "http://192.168.1.52:8096" {
		t.Fatalf("values from the old .env taken over: %v", vals)
	}
	if fi, _ := os.Stat(dir); fi.Mode().Perm()&0o022 != 0 {
		t.Fatalf("app folder writable by group/others: %v", fi.Mode())
	}
	if !strings.Contains(string(env), "PUID=1000") {
		t.Fatalf(".env: %s", env)
	}
}

func TestN4Reusable(t *testing.T) {
	ok := map[string][2]string{
		"secret": {"secret", "uLxwpL-aQXdfkWzm2tnAFTIWhLj0i92qCSJ9hqyMHSI"}, "password": {"password", "abcdefghijKLMNOPQRST"},
		"hex": {"hex32", "0123456789abcdef0123456789abcdef"}, "uuid": {"uuid", "9230b415-5be0-4c2d-9ae7-858d90aa2735"},
		"plain": {"", "false"},
	}
	for name, c := range ok {
		if !reusable(EnvDef{Name: "X", Generate: c[0]}, c[1]) {
			t.Errorf("%s refused", name)
		}
	}
	bad := map[string][2]string{
		"short secret": {"secret", "abc"}, "uid": {"uid", "0"}, "gid": {"gid", "0"}, "dir": {"dir:/volume1/video|./media", "./../x"},
		"lan_ip": {"lan_ip", "10.0.0.1"}, "plain dots": {"", "../../etc"}, "plain quote": {"", "a'b"},
	}
	for name, c := range bad {
		if reusable(EnvDef{Name: "X", Generate: c[0]}, c[1]) {
			t.Errorf("%s reused", name)
		}
	}
}
