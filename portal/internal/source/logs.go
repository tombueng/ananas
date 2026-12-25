package source

import (
	"context"

	"nasportal/internal/logs"
	"nasportal/internal/model"
	"nasportal/internal/priv"
)

var _ priv.LogsBackend = (*Live)(nil)

func (l *Live) logsBackend() (priv.LogsBackend, error) {
	if b, ok := l.priv.(priv.LogsBackend); ok {
		return b, nil
	}
	return nil, model.Errorf(model.KindUnavailable, "the log centre is not available in this setup")
}

func (l *Live) LogsSources(ctx context.Context) (logs.Sources, error) {
	b, err := l.logsBackend()
	if err != nil {
		return logs.Sources{}, err
	}
	return b.LogsSources(ctx)
}

func (l *Live) LogsQuery(ctx context.Context, q logs.Query) (logs.Result, error) {
	b, err := l.logsBackend()
	if err != nil {
		return logs.Result{}, err
	}
	return b.LogsQuery(ctx, q)
}

func (l *Live) LogsOverview(ctx context.Context) (logs.Overview, error) {
	b, err := l.logsBackend()
	if err != nil {
		return logs.Overview{}, err
	}
	return b.LogsOverview(ctx)
}

func (l *Live) LogsHealth(ctx context.Context) (logs.Health, error) {
	b, err := l.logsBackend()
	if err != nil {
		return logs.Health{}, err
	}
	return b.LogsHealth(ctx)
}

func (l *Live) LogsPlan(ctx context.Context, req logs.Request) (logs.Plan, error) {
	b, err := l.logsBackend()
	if err != nil {
		return logs.Plan{}, err
	}
	return b.LogsPlan(ctx, req)
}

func (l *Live) LogsApply(ctx context.Context, req logs.Request, confirm string) (model.JobRef, error) {
	b, err := l.logsBackend()
	if err != nil {
		return model.JobRef{}, err
	}
	return b.LogsApply(ctx, req, confirm)
}

func (l *Live) LogsRevert(ctx context.Context, confirm string) (model.JobRef, error) {
	b, err := l.logsBackend()
	if err != nil {
		return model.JobRef{}, err
	}
	return b.LogsRevert(ctx, confirm)
}

func (l *Live) LogsVacuumPlan(ctx context.Context, req logs.VacuumRequest) (logs.VacuumPlan, error) {
	b, err := l.logsBackend()
	if err != nil {
		return logs.VacuumPlan{}, err
	}
	return b.LogsVacuumPlan(ctx, req)
}

func (l *Live) LogsVacuum(ctx context.Context, req logs.VacuumRequest, confirm string) (model.JobRef, error) {
	b, err := l.logsBackend()
	if err != nil {
		return model.JobRef{}, err
	}
	return b.LogsVacuum(ctx, req, confirm)
}
