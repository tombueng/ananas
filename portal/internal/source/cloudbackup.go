package source

import (
	"context"

	"nasportal/internal/model"
	"nasportal/internal/priv"
)

var _ priv.CloudBackupBackend = (*Live)(nil)

func (l *Live) cloudBackup() (priv.CloudBackupBackend, error) {
	if b, ok := l.priv.(priv.CloudBackupBackend); ok {
		return b, nil
	}
	return nil, model.Errorf(model.KindUnavailable, "the cloud backup is not available in this setup")
}

func (l *Live) CloudBackupOverview(ctx context.Context) (model.CloudBackupOverview, error) {
	b, err := l.cloudBackup()
	if err != nil {
		return model.CloudBackupOverview{}, err
	}
	return b.CloudBackupOverview(ctx)
}

func (l *Live) CloudBackupTest(ctx context.Context, s model.CloudBackupSettings, c model.CloudBackupCredentials) (model.CloudBackupTest, error) {
	b, err := l.cloudBackup()
	if err != nil {
		return model.CloudBackupTest{}, err
	}
	return b.CloudBackupTest(ctx, s, c)
}

func (l *Live) CloudBackupSizes(ctx context.Context, paths []string) ([]model.CloudBackupSize, error) {
	b, err := l.cloudBackup()
	if err != nil {
		return nil, err
	}
	return b.CloudBackupSizes(ctx, paths)
}

func (l *Live) CloudBackupSetup(ctx context.Context, s model.CloudBackupSettings, c model.CloudBackupCredentials, mode string) (model.CloudBackupSetupResult, error) {
	b, err := l.cloudBackup()
	if err != nil {
		return model.CloudBackupSetupResult{}, err
	}
	return b.CloudBackupSetup(ctx, s, c, mode)
}

func (l *Live) CloudBackupRun(ctx context.Context) error {
	b, err := l.cloudBackup()
	if err != nil {
		return err
	}
	return b.CloudBackupRun(ctx)
}

func (l *Live) CloudBackupDisable(ctx context.Context, forget bool) error {
	b, err := l.cloudBackup()
	if err != nil {
		return err
	}
	return b.CloudBackupDisable(ctx, forget)
}
