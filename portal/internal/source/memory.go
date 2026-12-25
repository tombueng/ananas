package source

import (
	"context"

	"nasportal/internal/memory"
	"nasportal/internal/model"
	"nasportal/internal/priv"
)

var _ priv.MemoryBackend = (*Live)(nil)

func (l *Live) memory() (priv.MemoryBackend, error) {
	if b, ok := l.priv.(priv.MemoryBackend); ok {
		return b, nil
	}
	return nil, model.Errorf(model.KindUnavailable, "the memory page is not available in this setup")
}

func (l *Live) MemoryStatus(ctx context.Context) (memory.Status, error) {
	b, err := l.memory()
	if err != nil {
		return memory.Status{}, err
	}
	return b.MemoryStatus(ctx)
}

func (l *Live) MemoryPlan(ctx context.Context, req memory.Request) (memory.Plan, error) {
	b, err := l.memory()
	if err != nil {
		return memory.Plan{}, err
	}
	return b.MemoryPlan(ctx, req)
}

func (l *Live) MemoryApply(ctx context.Context, req memory.Request, confirm string) (model.JobRef, error) {
	b, err := l.memory()
	if err != nil {
		return model.JobRef{}, err
	}
	return b.MemoryApply(ctx, req, confirm)
}

func (l *Live) MemoryRevert(ctx context.Context, confirm string) (model.JobRef, error) {
	b, err := l.memory()
	if err != nil {
		return model.JobRef{}, err
	}
	return b.MemoryRevert(ctx, confirm)
}
