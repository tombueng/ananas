package source

import (
	"context"

	"nasportal/internal/model"
	"nasportal/internal/priv"
)

var (
	_ priv.AccessBackend = (*Live)(nil)
	_ priv.TunnelBackend = (*Live)(nil)
)

func (l *Live) access() (priv.AccessBackend, error) {
	if b, ok := l.priv.(priv.AccessBackend); ok {
		return b, nil
	}
	return nil, model.Errorf(model.KindUnavailable, "sign-in origins cannot be managed in this setup")
}

func (l *Live) tunnel() (priv.TunnelBackend, error) {
	if b, ok := l.priv.(priv.TunnelBackend); ok {
		return b, nil
	}
	return nil, model.Errorf(model.KindUnavailable, "the tunnel exposure cannot be changed in this setup")
}

func (l *Live) OriginSet(ctx context.Context, user string, r model.LoginRule) error {
	b, err := l.access()
	if err != nil {
		return err
	}
	return b.OriginSet(ctx, user, r)
}

func (l *Live) OriginDefault(ctx context.Context, r model.LoginRule) error {
	b, err := l.access()
	if err != nil {
		return err
	}
	return b.OriginDefault(ctx, r)
}

func (l *Live) OriginAudit(ctx context.Context, ev model.OriginEvent) error {
	b, err := l.access()
	if err != nil {
		return err
	}
	return b.OriginAudit(ctx, ev)
}

func (l *Live) TunnelStatus(ctx context.Context) (model.TunnelStand, error) {
	b, err := l.tunnel()
	if err != nil {
		return model.TunnelStand{}, err
	}
	return b.TunnelStatus(ctx)
}

func (l *Live) TunnelPreview(ctx context.Context, level string) (model.TunnelPreview, error) {
	b, err := l.tunnel()
	if err != nil {
		return model.TunnelPreview{}, err
	}
	return b.TunnelPreview(ctx, level)
}

func (l *Live) TunnelApply(ctx context.Context, level, class string) (model.TunnelApply, error) {
	b, err := l.tunnel()
	if err != nil {
		return model.TunnelApply{}, err
	}
	return b.TunnelApply(ctx, level, class)
}

func (l *Live) TunnelConfirm(ctx context.Context, id, token, class string) error {
	b, err := l.tunnel()
	if err != nil {
		return err
	}
	return b.TunnelConfirm(ctx, id, token, class)
}

func (l *Live) TunnelBack(ctx context.Context, id string) error {
	b, err := l.tunnel()
	if err != nil {
		return err
	}
	return b.TunnelBack(ctx, id)
}

func (l *Live) TunnelPrepare(ctx context.Context) (model.TunnelPrepared, error) {
	b, err := l.tunnel()
	if err != nil {
		return model.TunnelPrepared{}, err
	}
	return b.TunnelPrepare(ctx)
}
