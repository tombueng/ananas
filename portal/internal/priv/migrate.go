package priv

// Start-up of the root helper: its own state directory, migration of files an older
// release kept in the web user's directory, pruning of old backup sets.

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"nasportal/internal/audit"
	"nasportal/internal/config"
	"nasportal/internal/fsx"
	"nasportal/internal/jwt"
	"nasportal/internal/model"
)

// PrepareState creates helper.state_dir and the backup root (root, 0700),
// moves what an older release kept in server.state_dir out of the web user's reach
// without using it, and prunes old backup sets. It returns log lines.
func PrepareState(cfg config.Config, now time.Time) []string {
	var log []string
	logf := func(f string, a ...any) { log = append(log, fmt.Sprintf(f, a...)) }
	for _, d := range []string{cfg.Helper.StateDir, cfg.Admin.BackupDir} {
		if err := fsx.SecureDir(d); err != nil {
			logf("state directory %s: %v", d, err)
		}
	}
	ts := now.Format("20060102T150405")
	al := &audit.Log{Path: cfg.Admin.AuditLog}
	// a pending network change written by an older release into the web user's
	// directory is not trusted: moved aside, never rolled back from
	old := filepath.Join(cfg.Server.StateDir, "netzwerk-ausstehend.json")
	if st, err := os.Lstat(old); err == nil {
		dst := filepath.Join(cfg.Helper.StateDir, "verworfen-netzwerk-ausstehend-"+ts+".json")
		if !st.Mode().IsRegular() {
			err = os.Remove(old)
			logf("removed %s (not a regular file): %v", old, err)
		} else if err := os.Rename(old, dst); err != nil {
			logf("could not move %s: %v", old, err)
		} else {
			os.Chmod(dst, 0o600)
			logf("moved untrusted %s to %s (not used)", old, dst)
			al.Write(model.Actor{User: "system", IP: "helper"}, "net.state_discarded", map[string]any{"file": old}, nil, "")
		}
	}
	// backup sets an older release wrote below server.state_dir: kept for manual use
	// in the helper's backup root, marked as imported, never used by code
	oldBackup := filepath.Join(cfg.Server.StateDir, "backup")
	if st, err := os.Lstat(oldBackup); err == nil && st.IsDir() && st.Mode()&os.ModeSymlink == 0 &&
		filepath.Clean(oldBackup) != filepath.Clean(cfg.Admin.BackupDir) {
		dst := filepath.Join(cfg.Admin.BackupDir, "alt-aus-nasportal-"+ts)
		if err := os.Rename(oldBackup, dst); err != nil {
			logf("could not move old backups %s: %v (left in place)", oldBackup, err)
		} else {
			os.Chmod(dst, 0o700)
			logf("moved old backups %s to %s", oldBackup, dst)
		}
	}
	// shared secret for the file manager token (root:<allowed group> 0640)
	if cfg.Auth.JWTKey != "" {
		if created, err := jwt.EnsureKey(cfg.Auth.JWTKey, cfg.Helper.AllowedGroup); err != nil {
			logf("jwt key %s: %v", cfg.Auth.JWTKey, err)
		} else if created {
			logf("created jwt key %s", cfg.Auth.JWTKey)
		}
	}
	if n, err := fsx.PruneBackups(cfg.Admin.BackupDir, cfg.Admin.BackupKeepDays, cfg.Admin.BackupKeepSets, now); n > 0 || err != nil {
		logf("pruned %d old backup sets (err=%v)", n, err)
	}
	return log
}
