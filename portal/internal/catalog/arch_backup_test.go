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
	"nasportal/internal/model"
)

func TestArchNames(t *testing.T) {
	for in, want := range map[string]string{"amd64": "amd64", "arm64": "arm64", "arm": "armv7"} {
		if got := archName(in); got != want {
			t.Errorf("archName(%s) = %s", in, got)
		}
	}
	m := Meta{Arch: []string{"amd64", "arm64"}}
	if !m.RunsOn("arm64") || m.RunsOn("armv7") || !(Meta{}).RunsOn("armv7") {
		t.Error("RunsOn")
	}
}

// every embedded template names its architectures, and "not on 32-bit ARM" in the
// notice agrees with the list
func TestEmbeddedArch(t *testing.T) {
	ts, errs := Load(catalog.Files)
	for _, e := range errs {
		t.Error(e)
	}
	for _, tp := range ts {
		m := tp.Meta
		if len(m.Arch) == 0 {
			t.Errorf("%s: arch missing", m.ID)
			continue
		}
		notARM := strings.Contains(m.Notice, "nicht auf 32-Bit-ARM") || strings.Contains(m.NoticeEN, "not run on 32-bit ARM")
		if notARM && m.RunsOn("armv7") {
			t.Errorf("%s: notice says no 32-bit ARM, arch lists armv7", m.ID)
		}
		if !m.RunsOn("amd64") {
			t.Errorf("%s: the DS218+ (amd64) must be supported", m.ID)
		}
	}
}

const archGood = `id = "x"
name = "X"
description = "d"
image = "a/b:1.0"
web_port = 8000
web_scheme = "http"
ports = ["8000/tcp"]
`
const archCompose = "services:\n  x:\n    image: a/b:1.0\n    ports:\n      - \"8000:80\"\n  db:\n    image: postgres:1\n"

func loadOne(meta string) ([]Template, []error) {
	return Load(fstest.MapFS{"x/meta.toml": {Data: []byte(meta)}, "x/compose.yaml": {Data: []byte(archCompose)}})
}

func TestArchBackupValidation(t *testing.T) {
	ok := []string{
		archGood + "arch = [\"amd64\", \"armv7\"]\n",
		archGood + "[backup]\ndump_service = \"db\"\ndump_command = \"pg_dumpall -U \\\"$POSTGRES_USER\\\"\"\nexclude = [\"cache/\"]\nquiesce = \"snapshot\"\n",
		archGood + "[backup]\ndump_command = \"sqlite3 data/x.db \\\".backup '{out}'\\\"\"\ndump_file = \"x.sqlite3\"\n",
	}
	for i, c := range ok {
		if ts, errs := loadOne(c); len(ts) != 1 {
			t.Errorf("ok[%d] rejected: %v", i, errs)
		}
	}
	bad := map[string]string{
		"arch value":     archGood + "arch = [\"i386\"]\n",
		"arch twice":     archGood + "arch = [\"amd64\", \"amd64\"]\n",
		"quiesce":        archGood + "[backup]\nquiesce = \"freeze\"\n",
		"service":        archGood + "[backup]\ndump_service = \"nope\"\ndump_command = \"true\"\n",
		"service only":   archGood + "[backup]\ndump_service = \"db\"\n",
		"out in service": archGood + "[backup]\ndump_service = \"db\"\ndump_command = \"x {out}\"\n",
		"file":           archGood + "[backup]\ndump_command = \"true\"\ndump_file = \"../x\"\n",
		"newline":        archGood + "[backup]\ndump_command = \"a\\nb\"\n",
		"exclude abs":    archGood + "[backup]\nexclude = [\"/etc\"]\n",
		"exclude dotdot": archGood + "[backup]\nexclude = [\"a/../b\"]\n",
		"exclude negate": archGood + "[backup]\nexclude = [\"!keep\"]\n",
		"needs abs":      archGood + "[backup]\ndump_command = \"true\"\ndump_needs = \"/etc/passwd\"\n",
		"unknown key":    archGood + "[backup]\nrun = \"x\"\n",
	}
	for name, c := range bad {
		if ts, errs := loadOne(c); len(ts) != 0 || len(errs) == 0 {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestBackupSpec(t *testing.T) {
	b := Backup{DumpService: "db", DumpCommand: `pg_dumpall -U "$POSTGRES_USER"`, Exclude: []string{"cache/", "*.tmp"}, Quiesce: "stop"}
	want := "quiesce=stop\nservice=db\nfile=dump.sql\nneeds=\ncommand=pg_dumpall -U \"$POSTGRES_USER\"\nexclude=cache/\nexclude=*.tmp\n"
	if got := b.SpecText(); !strings.HasSuffix(got, want) || !strings.HasPrefix(got, "#") {
		t.Fatalf("spec: %q", got)
	}
	if (Backup{}).SpecText() != "" || (Backup{Quiesce: "none"}).SpecText() != "" {
		t.Error("empty backup writes a spec")
	}
	dir := t.TempDir()
	if c, err := WriteSpec(dir, b); !c || err != nil {
		t.Fatal(c, err)
	}
	if c, _ := WriteSpec(dir, b); c {
		t.Error("second write changed the file")
	}
	if c, _ := WriteSpec(dir, Backup{}); !c {
		t.Error("spec not removed")
	}
	if _, err := os.Stat(filepath.Join(dir, SpecFile)); !os.IsNotExist(err) {
		t.Error("spec still there")
	}
}

func archManager(t *testing.T, arch string) (*Manager, string) {
	root := t.TempDir()
	apps := filepath.Join(root, "docker")
	os.MkdirAll(apps, 0o755)
	os.MkdirAll(filepath.Join(root, "proc", "net"), 0o755)
	return &Manager{Templates: catalog.Files, AppsDir: apps, Root: root, BackupDir: filepath.Join(root, "backup"), Arch: arch,
		Host: Host{Hostname: func() (string, error) { return "nas", nil }, LANIP: func() (string, error) { return "192.168.1.52", nil },
			TZ: func() string { return "Europe/Berlin" }, DirOK: func(string) bool { return false }},
		Compose: []string{"echo", "compose"}, Now: func() time.Time { return time.Unix(1764320000, 0) },
		Chown: func(string, int, int) error { return nil }}, apps
}

func TestInstallRefusesWrongArch(t *testing.T) {
	m, apps := archManager(t, "armv7")
	// paperless-ngx has no 32-bit ARM image
	_, _, err := m.Install(context.Background(), "paperless-ngx", false, "admin")
	if model.KindOf(err) != model.KindInvalid || !strings.Contains(err.Error(), "armv7") {
		t.Fatalf("wrong architecture installed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(apps, "paperless-ngx")); !os.IsNotExist(err) {
		t.Fatal("folder created despite refusal")
	}
	k := m.State(context.Background())
	if k.HostArch != "armv7" {
		t.Errorf("host arch %q", k.HostArch)
	}
	n := 0
	for _, a := range k.Apps {
		if a.ID == "paperless-ngx" && (a.RunsHere || len(a.Arch) == 0) {
			t.Errorf("paperless-ngx: %+v", a.Arch)
		}
		if a.ID == "vaultwarden" && !a.RunsHere {
			t.Error("vaultwarden should run on armv7")
		}
		if a.RunsHere {
			n++
		}
	}
	if n == 0 || n == len(k.Apps) {
		t.Errorf("%d of %d apps run here", n, len(k.Apps))
	}
	// on amd64 it installs
	m2, _ := archManager(t, "amd64")
	if _, _, err := m2.Install(context.Background(), "paperless-ngx", false, "admin"); err != nil {
		t.Fatal(err)
	}
}

func TestInstallWritesSpecAndStateShowsDump(t *testing.T) {
	m, apps := archManager(t, "amd64")
	dir, _, err := m.Install(context.Background(), "miniflux", false, "admin")
	if err != nil {
		t.Fatal(err)
	}
	spec, err := os.ReadFile(filepath.Join(dir, SpecFile))
	if err != nil || !strings.Contains(string(spec), "service=db\n") || !strings.Contains(string(spec), "command=pg_dumpall") {
		t.Fatalf("spec: %v %q", err, spec)
	}
	os.WriteFile(filepath.Join(dir, DumpStateFile), []byte(`{"time":1764320100,"ok":true,"size_b":4096}`), 0o644)
	for _, a := range m.State(context.Background()).Apps {
		if a.ID != "miniflux" {
			continue
		}
		if a.Backup == nil || a.Backup.DumpService != "db" || a.Backup.LastDump == nil || a.Backup.LastDump.Size != 4096 {
			t.Fatalf("backup state: %+v", a.Backup)
		}
	}
	// an older installation gets its spec on sync
	os.Remove(filepath.Join(dir, SpecFile))
	m.RecipeDir = filepath.Join(t.TempDir(), "recipes")
	ch, err := m.SyncBackupSpecs()
	if err != nil || len(ch) != 1 || ch[0] != "miniflux" {
		t.Fatalf("sync: %v %v", ch, err)
	}
	if b, err := os.ReadFile(filepath.Join(m.RecipeDir, "miniflux.recipe")); err != nil || !strings.Contains(string(b), "service=db") {
		t.Fatalf("recipe copy: %q %v", b, err)
	}
	_ = apps
}
