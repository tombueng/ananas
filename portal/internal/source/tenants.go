package source

import (
	"context"

	"nasportal/internal/model"
	"nasportal/internal/priv"
	"nasportal/internal/tenant"
)

var _ priv.TenantBackend = (*Live)(nil)

func (l *Live) tenants() (priv.TenantBackend, error) {
	if b, ok := l.priv.(priv.TenantBackend); ok {
		return b, nil
	}
	return nil, model.Errorf(model.KindUnavailable, "tenants are not available in this setup")
}

func (l *Live) TenantState(ctx context.Context) (tenant.State, error) {
	b, err := l.tenants()
	if err != nil {
		return tenant.State{}, err
	}
	return b.TenantState(ctx)
}

func (l *Live) TenantApply(ctx context.Context, r tenant.Request) (tenant.Result, error) {
	b, err := l.tenants()
	if err != nil {
		return tenant.Result{}, err
	}
	return b.TenantApply(ctx, r)
}
