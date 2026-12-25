package source

import (
	"context"

	"nasportal/internal/backup"
	"nasportal/internal/model"
)

// V041 groups further Source methods (TOTP comes through
// priv.AdminBackend).
type V041 interface {
	// Backup returns the state of incoming backups including their
	// protecting snapshots, and the (not yet configured) send direction.
	Backup(ctx context.Context) (model.Backup, error)
}

func (l *Live) Backup(ctx context.Context) (model.Backup, error) {
	b, err := l.priv.BackupStatus(ctx)
	if err != nil {
		return b, err
	}
	backup.AddSnapshots(b.Receive, l.cfg.Backup.Incoming, l.Snapshots(ctx))
	return b, nil
}
