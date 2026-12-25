package priv

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"nasportal/internal/audit"
	"nasportal/internal/config"
	"nasportal/internal/model"
)

func TestBackupPause(t *testing.T) {
	if def, ok := adminOps["backup.pause"]; !ok || !def.mutating {
		t.Fatalf("registered=%v mutating=%v", ok, def.mutating)
	}
	dir := t.TempDir()
	units := filepath.Join(dir, "units")
	os.MkdirAll(units, 0o755)
	for _, n := range []string{"kopia-nach-nas2.service", "kopia-nach-nas2-pruefen.service", "kopia-x-fortsetzen.service"} {
		os.WriteFile(filepath.Join(units, n), nil, 0o644)
	}
	os.Mkdir(filepath.Join(units, "kopia-verzeichnis.service"), 0o755)
	old := backupUnitDir
	backupUnitDir = units
	defer func() { backupUnitDir = old }()

	cfg := config.Defaults()
	cfg.Admin.JobsDir = filepath.Join(dir, "jobs")
	d := NewDirect(cfg)
	rec := &cmdRec{}
	d.run = rec.run
	log := &audit.Log{Path: filepath.Join(dir, "audit.log")}
	sock := filepath.Join(dir, "h.sock")
	ln, _, err := Listen(sock, "")
	if err != nil {
		t.Fatal(err)
	}
	go (&Server{Backend: d, AllowGID: os.Getgid(), Audit: log}).Serve(ln)
	defer ln.Close()
	c := Client{Socket: sock}
	ctx := WithActor(context.Background(), model.Actor{User: "alice", IP: "192.168.1.30"})

	if err := c.BackupPause(ctx, "nach-nas2", "pause"); err != nil {
		t.Fatal(err)
	}
	if err := c.BackupPause(ctx, "nach-nas2", "resume"); err != nil {
		t.Fatal(err)
	}
	want := "/usr/sbin/ananas-backup pause nach-nas2,/usr/sbin/ananas-backup resume nach-nas2"
	if got := strings.Join(rec.calls, ","); got != want {
		t.Fatalf("calls: %s", got)
	}
	for name, c2 := range map[string]struct {
		job, action string
		want        model.Kind
	}{
		"unknown job":  {"gibt-es-nicht", "pause", model.KindNotFound},
		"upper case":   {"Nach-Remote", "pause", model.KindInvalid},
		"traversal":    {"../etc/passwd", "pause", model.KindInvalid},
		"argument":     {"-h", "pause", model.KindNotFound},
		"space":        {"a b", "pause", model.KindInvalid},
		"empty":        {"", "pause", model.KindInvalid},
		"helper unit":  {"nach-nas2-pruefen", "pause", model.KindInvalid},
		"helper unit2": {"x-fortsetzen", "resume", model.KindInvalid},
		"directory":    {"verzeichnis", "pause", model.KindNotFound},
		"verb":         {"nach-nas2", "liste", model.KindInvalid},
		"verb empty":   {"nach-nas2", "", model.KindInvalid},
	} {
		if err := c.BackupPause(ctx, c2.job, c2.action); model.KindOf(err) != c2.want {
			t.Errorf("%s: %v, want %s", name, err, c2.want)
		}
	}
	if len(rec.calls) != 2 {
		t.Fatalf("refused requests started the script: %v", rec.calls)
	}
	entries, err := c.AuditTail(ctx, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) < 2 || entries[0].Action != "backup.pause" || entries[0].User != "alice" || entries[0].Result != "ok" {
		t.Fatalf("audit: %+v", entries)
	}
	if entries[0].Params["name"] != "nach-nas2" || entries[0].Params["action"] != "pause" {
		t.Fatalf("audit params: %+v", entries[0].Params)
	}
}
