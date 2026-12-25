package priv

// Pause and resume a backup job (Kopia, package nasmelder). The helper only
// calls /usr/sbin/ananas-sicherung with a fixed verb and a job name that
// matches [a-z0-9-]+ and belongs to an existing kopia-<name>.service; the
// script keeps the marker /var/lib/kopia/<name>.pausiert and the systemd
// drop-in. Both verbs are audited (Args.Name = job, Args.Action = verb).

import (
	"context"
	"os"
	"regexp"
	"strings"

	"nasportal/internal/model"
)

// BackupPause is the pause/resume script of nasmelder; BackupPauseOld is its legacy
// name (verbs pausieren|fortsetzen), used when the new one is missing.
const (
	BackupPause    = "/usr/sbin/ananas-backup"
	BackupPauseOld = "/usr/sbin/ananas-sicherung"
)

// sicherungUnitDir is where the kopia-<name>.service units live (tests replace it).
var backupUnitDir = "/etc/systemd/system"

var backupNameRe = regexp.MustCompile(`^[a-z0-9-]{1,64}$`)

// BackupBackend is the privileged operation of the backup view.
type BackupBackend interface {
	// SicherungPausieren runs "pausieren" or "fortsetzen" for one job.
	BackupPause(ctx context.Context, job, action string) error
}

var (
	_ BackupBackend = (*Direct)(nil)
	_ BackupBackend = Client{}
)

// PruefeSicherungsauftrag checks verb and job name; the job must exist as
// kopia-<name>.service in dir (helper units "-pruefen"/"-fortsetzen" do not count).
func CheckBackupJob(dir, job, action string) error {
	if err := CheckBackupName(job, action); err != nil {
		return err
	}
	if st, err := os.Stat(dir + "/kopia-" + job + ".service"); err != nil || !st.Mode().IsRegular() {
		return model.Errorf(model.KindNotFound, "backup job %q does not exist", job)
	}
	return nil
}

// PruefeSicherungsname checks verb and name only (the demo has no units).
func CheckBackupName(job, action string) error {
	if action != "pause" && action != "resume" {
		return model.Errorf(model.KindInvalid, "unknown action %q", action)
	}
	if !backupNameRe.MatchString(job) || strings.HasSuffix(job, "-pruefen") || strings.HasSuffix(job, "-fortsetzen") || strings.HasSuffix(job, "-resume") || strings.HasSuffix(job, "-check") {
		return model.Errorf(model.KindInvalid, "invalid backup job name")
	}
	return nil
}

func init() {
	adminOps["backup.pause"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		sb, ok := b.(BackupBackend)
		if !ok {
			return nil, model.Errorf(model.KindUnavailable, "the helper cannot pause backups")
		}
		return none(sb.BackupPause(ctx, a.Name, a.Action))
	}}
}

func (c Client) BackupPause(ctx context.Context, job, action string) error {
	return c.call(ctx, "backup.pause", Args{Name: job, Action: action}, nil)
}

// SicherungPausieren runs the script with fixed arguments.
func (d *Direct) BackupPause(ctx context.Context, job, action string) error {
	if err := CheckBackupJob(backupUnitDir, job, action); err != nil {
		return err
	}
	_, err := d.run(ctx, "", BackupPause, action, job)
	if err != nil {
		// nasmelder with the legacy script name (unknown program, or exit 2 for an unknown verb)
		old := map[string]string{"pause": "pausieren", "resume": "fortsetzen"}[action]
		if _, err2 := d.run(ctx, "", BackupPauseOld, old, job); err2 == nil {
			return nil
		}
		return model.Errorf(model.KindUnavailable, "%s %s failed: %v", action, job, err)
	}
	return nil
}
