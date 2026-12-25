package source

import (
	"context"
	"log"
	"time"

	"nasportal/internal/model"
	"nasportal/internal/priv"
	"nasportal/internal/quotas"
)

var _ priv.QuotaBackend = (*Live)(nil)

func (l *Live) quota() (priv.QuotaBackend, error) {
	if b, ok := l.priv.(priv.QuotaBackend); ok {
		return b, nil
	}
	return nil, model.Errorf(model.KindUnavailable, "quotas are not available in this setup")
}

func (l *Live) QuotaOverview(ctx context.Context) (model.QuotaOverview, error) {
	b, err := l.quota()
	if err != nil {
		return model.QuotaOverview{}, err
	}
	return b.QuotaOverview(ctx)
}

func (l *Live) QuotaEnable(ctx context.Context, mount string, confirm bool) error {
	b, err := l.quota()
	if err != nil {
		return err
	}
	return b.QuotaEnable(ctx, mount, confirm)
}

func (l *Live) QuotaDisable(ctx context.Context, mount string, confirm bool) error {
	b, err := l.quota()
	if err != nil {
		return err
	}
	return b.QuotaDisable(ctx, mount, confirm)
}

func (l *Live) QuotaSetLimit(ctx context.Context, id, size string, warn int) error {
	b, err := l.quota()
	if err != nil {
		return err
	}
	return b.QuotaSetLimit(ctx, id, size, warn)
}

func (l *Live) QuotaRemoveLimit(ctx context.Context, id string) error {
	b, err := l.quota()
	if err != nil {
		return err
	}
	return b.QuotaRemoveLimit(ctx, id)
}

// runQuotaStatus refreshes the Pulse status file until ctx ends. It only
// reads (the helper operation quota.status never changes anything).
func (l *Live) runQuotaStatus(ctx context.Context) {
	b, err := l.quota()
	if err != nil || l.cfg.Quotas.StatusFile == "" {
		return
	}
	iv := time.Duration(l.cfg.Quotas.Interval) * time.Second
	failed := false
	for {
		cctx, cancel := context.WithTimeout(ctx, time.Minute)
		o, err := b.QuotaOverview(cctx)
		cancel()
		if err == nil {
			err = quotas.WriteStatus(l.cfg.Quotas.StatusFile, o)
		}
		if err != nil && !failed {
			failed = true
			log.Printf("quotas: status file %s: %v", l.cfg.Quotas.StatusFile, err)
		} else if err == nil {
			failed = false
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(iv):
		}
	}
}
