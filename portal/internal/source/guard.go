package source

import (
	"context"

	"nasportal/internal/guard"
	"nasportal/internal/model"
	"nasportal/internal/priv"
)

var _ priv.GuardBackend = (*Live)(nil)

func (l *Live) guard() (priv.GuardBackend, error) {
	if b, ok := l.priv.(priv.GuardBackend); ok {
		return b, nil
	}
	return nil, model.Errorf(model.KindUnavailable, "the firewall guard is not available in this setup")
}

func (l *Live) GuardStatus(ctx context.Context) (guard.Status, error) {
	b, err := l.guard()
	if err != nil {
		return guard.Status{}, err
	}
	return b.GuardStatus(ctx)
}

func (l *Live) GuardSettings(ctx context.Context, s guard.Settings) (guard.Status, error) {
	b, err := l.guard()
	if err != nil {
		return guard.Status{}, err
	}
	return b.GuardSettings(ctx, s)
}

func (l *Live) GuardAction(ctx context.Context, action string) (guard.Status, error) {
	b, err := l.guard()
	if err != nil {
		return guard.Status{}, err
	}
	return b.GuardAction(ctx, action)
}

func (l *Live) GuardBan(ctx context.Context, addr string, minutes int, reason string) (guard.Status, error) {
	b, err := l.guard()
	if err != nil {
		return guard.Status{}, err
	}
	return b.GuardBan(ctx, addr, minutes, reason)
}

func (l *Live) GuardUnban(ctx context.Context, addr string) (guard.Status, error) {
	b, err := l.guard()
	if err != nil {
		return guard.Status{}, err
	}
	return b.GuardUnban(ctx, addr)
}

func (l *Live) GuardReport(ctx context.Context, source, addr, reason string) error {
	b, err := l.guard()
	if err != nil {
		return err
	}
	return b.GuardReport(ctx, source, addr, reason)
}
