package source

import (
	"context"

	"nasportal/internal/model"
	"nasportal/internal/priv"
)

var _ priv.VMHAOSBackend = (*Live)(nil)

func (l *Live) vmHAOS() (priv.VMHAOSBackend, error) {
	if b, ok := l.priv.(priv.VMHAOSBackend); ok {
		return b, nil
	}
	return nil, model.Errorf(model.KindUnavailable, "the Home Assistant OS assistant is not available in this setup")
}

func (l *Live) VMHAOSInfo(ctx context.Context) (model.HAOSInfo, error) {
	b, err := l.vmHAOS()
	if err != nil {
		return model.HAOSInfo{}, err
	}
	return b.VMHAOSInfo(ctx)
}

func (l *Live) VMHAOSCreate(ctx context.Context, p model.HAOSParams) (model.JobRef, error) {
	b, err := l.vmHAOS()
	if err != nil {
		return model.JobRef{}, err
	}
	return b.VMHAOSCreate(ctx, p)
}
