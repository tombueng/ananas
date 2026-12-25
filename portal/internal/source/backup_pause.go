package source

import (
	"context"

	"nasportal/internal/model"
	"nasportal/internal/priv"
)

var _ priv.BackupBackend = (*Live)(nil)

// SicherungPausieren pauses or resumes a backup job through the root helper.
func (l *Live) BackupPause(ctx context.Context, job, action string) error {
	if b, ok := l.priv.(priv.BackupBackend); ok {
		return b.BackupPause(ctx, job, action)
	}
	return model.Errorf(model.KindUnavailable, "backups cannot be paused in this setup")
}
