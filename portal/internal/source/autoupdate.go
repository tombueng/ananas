package source

import (
	"context"

	"nasportal/internal/autoupdate"
	"nasportal/internal/model"
	"nasportal/internal/priv"
)

var _ priv.AutoUpdateBackend = (*Live)(nil)

func (l *Live) autoUpdate() (priv.AutoUpdateBackend, error) {
	if b, ok := l.priv.(priv.AutoUpdateBackend); ok {
		return b, nil
	}
	return nil, model.Errorf(model.KindUnavailable, "automatic updates are not available in this setup")
}

func (l *Live) AutoUpdateStatus(ctx context.Context) (autoupdate.Status, error) {
	b, err := l.autoUpdate()
	if err != nil {
		return autoupdate.Status{}, err
	}
	return b.AutoUpdateStatus(ctx)
}

func (l *Live) AutoUpdateAppMode(ctx context.Context, project, mode string) error {
	b, err := l.autoUpdate()
	if err != nil {
		return err
	}
	return b.AutoUpdateAppMode(ctx, project, mode)
}

func (l *Live) AutoUpdateHASettings(ctx context.Context, s autoupdate.HASettings) error {
	b, err := l.autoUpdate()
	if err != nil {
		return err
	}
	return b.AutoUpdateHASettings(ctx, s)
}

func (l *Live) AutoUpdateHACheck(ctx context.Context) (model.JobRef, error) {
	b, err := l.autoUpdate()
	if err != nil {
		return model.JobRef{}, err
	}
	return b.AutoUpdateHACheck(ctx)
}

func (l *Live) AutoUpdateHARun(ctx context.Context) error {
	b, err := l.autoUpdate()
	if err != nil {
		return err
	}
	return b.AutoUpdateHARun(ctx)
}
