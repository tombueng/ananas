package source

import (
	"context"

	"nasportal/internal/model"
	"nasportal/internal/priv"
	"nasportal/internal/snapdiff"
)

var _ priv.SnapdiffBackend = (*Live)(nil)

func (l *Live) snapdiff() (priv.SnapdiffBackend, error) {
	if b, ok := l.priv.(priv.SnapdiffBackend); ok {
		return b, nil
	}
	return nil, model.Errorf(model.KindUnavailable, "the snapshot change summary is not available in this setup")
}

func (l *Live) SnapdiffSummary(ctx context.Context, group string) (snapdiff.Report, error) {
	b, err := l.snapdiff()
	if err != nil {
		return snapdiff.Report{}, err
	}
	return b.SnapdiffSummary(ctx, group)
}

func (l *Live) SnapdiffDetail(ctx context.Context, q snapdiff.Query) (snapdiff.Page, error) {
	b, err := l.snapdiff()
	if err != nil {
		return snapdiff.Page{}, err
	}
	return b.SnapdiffDetail(ctx, q)
}

func (l *Live) SnapdiffCompute(ctx context.Context, group string) (snapdiff.Report, error) {
	b, err := l.snapdiff()
	if err != nil {
		return snapdiff.Report{}, err
	}
	return b.SnapdiffCompute(ctx, group)
}
