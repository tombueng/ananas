package source

import (
	"context"

	"nasportal/internal/model"
	"nasportal/internal/priv"
)

var _ priv.ClientBackupBackend = (*Live)(nil)

func (l *Live) clientBackup() (priv.ClientBackupBackend, error) {
	if b, ok := l.priv.(priv.ClientBackupBackend); ok {
		return b, nil
	}
	return nil, model.Errorf(model.KindUnavailable, "the PC backup is not available in this setup")
}

func (l *Live) ClientBackupOverview(ctx context.Context, refresh bool) (model.ClientBackupOverview, error) {
	b, err := l.clientBackup()
	if err != nil {
		return model.ClientBackupOverview{}, err
	}
	return b.ClientBackupOverview(ctx, refresh)
}

func (l *Live) ClientBackupInit(ctx context.Context) error {
	b, err := l.clientBackup()
	if err != nil {
		return err
	}
	return b.ClientBackupInit(ctx)
}

func (l *Live) ClientBackupServer(ctx context.Context, action string) error {
	b, err := l.clientBackup()
	if err != nil {
		return err
	}
	return b.ClientBackupServer(ctx, action)
}

func (l *Live) ClientBackupCreate(ctx context.Context, name, osName string) (model.ClientBackupCreated, error) {
	b, err := l.clientBackup()
	if err != nil {
		return model.ClientBackupCreated{}, err
	}
	return b.ClientBackupCreate(ctx, name, osName)
}

func (l *Live) ClientBackupPassword(ctx context.Context, name string) (model.ClientBackupCreated, error) {
	b, err := l.clientBackup()
	if err != nil {
		return model.ClientBackupCreated{}, err
	}
	return b.ClientBackupPassword(ctx, name)
}

func (l *Live) ClientBackupLock(ctx context.Context, name string) error {
	b, err := l.clientBackup()
	if err != nil {
		return err
	}
	return b.ClientBackupLock(ctx, name)
}

func (l *Live) ClientBackupDelete(ctx context.Context, name string, deleteSnapshots bool, confirm string) error {
	b, err := l.clientBackup()
	if err != nil {
		return err
	}
	return b.ClientBackupDelete(ctx, name, deleteSnapshots, confirm)
}

func (l *Live) ClientBackupRetention(ctx context.Context, r model.ClientRetention) error {
	b, err := l.clientBackup()
	if err != nil {
		return err
	}
	return b.ClientBackupRetention(ctx, r)
}

func (l *Live) ClientBackupSetup(ctx context.Context, name, osName string) (model.ClientBackupSetup, error) {
	b, err := l.clientBackup()
	if err != nil {
		return model.ClientBackupSetup{}, err
	}
	return b.ClientBackupSetup(ctx, name, osName)
}
