package priv

// Regression test: files an older release kept in the web user's
// directory are moved aside at helper start and never used.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nasportal/internal/config"
	"nasportal/internal/netedit"
	"nasportal/internal/sysexec"
)

func TestH2PrepareState(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Defaults()
	cfg.Server.StateDir = filepath.Join(dir, "web")
	cfg.Helper.StateDir = filepath.Join(dir, "helper")
	cfg.Admin.BackupDir = filepath.Join(cfg.Helper.StateDir, "backup")
	cfg.Admin.AuditLog = filepath.Join(dir, "audit.log")
	os.MkdirAll(filepath.Join(cfg.Server.StateDir, "backup", "20261101T100000"), 0o755)
	victim := filepath.Join(dir, "victim")
	os.WriteFile(victim, []byte("x"), 0o644)
	st := map[string]any{"id": "abcdef12", "deadline": 1, "backup_dir": cfg.Server.StateDir,
		"files": []map[string]any{{"path": victim, "existed": false}}}
	b, _ := json.Marshal(st)
	old := filepath.Join(cfg.Server.StateDir, "netzwerk-ausstehend.json")
	os.WriteFile(old, b, 0o600)

	log := PrepareState(cfg, time.Date(2026, 11, 28, 12, 0, 0, 0, time.Local))
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("old state left in the web directory: %v", log)
	}
	for _, d := range []string{cfg.Helper.StateDir, cfg.Admin.BackupDir} {
		fi, err := os.Stat(d)
		if err != nil || fi.Mode().Perm() != 0o700 {
			t.Fatalf("%s: %v %v", d, fi, err)
		}
	}
	moved, _ := filepath.Glob(filepath.Join(cfg.Admin.BackupDir, "alt-aus-nasportal-*"))
	if len(moved) != 1 {
		t.Fatalf("old backups not moved: %v", log)
	}
	// the discarded state is never rolled back from
	if did, err := netedit.RecoverOnStart(context.Background(), sysexec.Run, NetEnv(cfg), time.Now()); did || err != nil {
		t.Fatalf("recover: %v %v", did, err)
	}
	if _, err := os.Stat(victim); err != nil {
		t.Fatal("victim deleted")
	}
	a, _ := os.ReadFile(cfg.Admin.AuditLog)
	if !strings.Contains(string(a), "net.state_discarded") {
		t.Fatalf("audit %s", a)
	}
}

func TestH2ConfigSeparation(t *testing.T) {
	c, err := config.Parse([]byte("[server]\nstate_dir = \"/var/lib/nasportal\"\n[admin]\nbackup_dir = \"/var/lib/nasportal/backup\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if c.Admin.BackupDir != "/var/lib/nasportal-helper/backup" || len(c.Warnings) != 1 {
		t.Fatalf("backup_dir in the web directory not moved: %s %v", c.Admin.BackupDir, c.Warnings)
	}
	if _, err := config.Parse([]byte("[helper]\nstate_dir = \"/var/lib/nasportal/helper\"\n")); err == nil {
		t.Fatal("helper.state_dir inside server.state_dir accepted")
	}
}
