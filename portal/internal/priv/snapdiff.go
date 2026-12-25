package priv

// Change summaries of the snapshots (package snapdiff, docs/admin/snapshots.md,
// the "Time travel" page). Helper operations, all read-only for the shares:
//
//	snapdiff.summary   {name: group, "" = all} progress and summaries per group; starts the
//	                   calculation of missing pairs in the background
//	snapdiff.detail    {snapdiff: query} one page of the changed files of a pair
//	snapdiff.compute   {name: group} start or prioritise the calculation of a group and
//	                   try pairs again that failed
//
// The calculation is not a job of the job list: it is a worker inside the
// helper (one btrfs process at a time, nice and ionice, a time limit per pair and
// per run) whose results are kept in <helper.state_dir>/snapdiff. The portal
// polls snapdiff.summary for the progress. No operation changes a share or a
// snapshot, so none of them is written to the audit log.

import (
	"context"
	"path/filepath"
	"sync"

	"nasportal/internal/model"
	"nasportal/internal/snapdiff"
	"nasportal/internal/sysexec"
)

// SnapdiffBackend is implemented by the helper client, the root helper and the demo source.
type SnapdiffBackend interface {
	SnapdiffSummary(ctx context.Context, group string) (snapdiff.Report, error)
	SnapdiffDetail(ctx context.Context, q snapdiff.Query) (snapdiff.Page, error)
	SnapdiffCompute(ctx context.Context, group string) (snapdiff.Report, error)
}

var (
	_ SnapdiffBackend = (*Direct)(nil)
	_ SnapdiffBackend = Client{}
)

// SnapdiffArgs is the argument object of snapdiff.detail.
type SnapdiffArgs struct {
	Query snapdiff.Query `json:"query"`
}

type snapdiffState struct {
	once sync.Once
	svc  *snapdiff.Service
	// tests: replace parts of the service
	tweak func(*snapdiff.Service)
}

func (d *Direct) snapdiffService() (*snapdiff.Service, error) {
	if d.cfg.Snapshots.Dir == "" {
		return nil, model.Errorf(model.KindUnavailable, "snapshots are not configured")
	}
	st := &d.sdiff
	st.once.Do(func() {
		dir := d.cfg.Snapshots.Dir
		st.svc = &snapdiff.Service{Dir: dir, Cache: snapdiff.Cache{Dir: filepath.Join(d.cfg.Helper.StateDir, "snapdiff")},
			Dump: snapdiff.BtrfsDumper(dir, sysexec.Pipe)}
		if st.tweak != nil {
			st.tweak(st.svc)
		}
	})
	return st.svc, nil
}

func (d *Direct) SnapdiffSummary(ctx context.Context, group string) (snapdiff.Report, error) {
	s, err := d.snapdiffService()
	if err != nil {
		return snapdiff.Report{}, err
	}
	return s.Summary(ctx, group)
}

func (d *Direct) SnapdiffDetail(ctx context.Context, q snapdiff.Query) (snapdiff.Page, error) {
	s, err := d.snapdiffService()
	if err != nil {
		return snapdiff.Page{}, err
	}
	return s.Detail(ctx, q)
}

func (d *Direct) SnapdiffCompute(ctx context.Context, group string) (snapdiff.Report, error) {
	s, err := d.snapdiffService()
	if err != nil {
		return snapdiff.Report{}, err
	}
	return s.Compute(ctx, group)
}

func init() {
	need := func(b Backend) (SnapdiffBackend, error) {
		sb, ok := b.(SnapdiffBackend)
		if !ok {
			return nil, model.Errorf(model.KindUnavailable, "the helper cannot summarise snapshot changes")
		}
		return sb, nil
	}
	adminOps["snapdiff.summary"] = opDef{false, func(ctx context.Context, b Backend, a Args) (any, error) {
		sb, err := need(b)
		if err != nil {
			return nil, err
		}
		return sb.SnapdiffSummary(ctx, a.Name)
	}}
	adminOps["snapdiff.detail"] = opDef{false, func(ctx context.Context, b Backend, a Args) (any, error) {
		sb, err := need(b)
		if err != nil {
			return nil, err
		}
		if a.Snapdiff == nil {
			return nil, model.Errorf(model.KindInvalid, "missing query")
		}
		return sb.SnapdiffDetail(ctx, a.Snapdiff.Query)
	}}
	adminOps["snapdiff.compute"] = opDef{false, func(ctx context.Context, b Backend, a Args) (any, error) {
		sb, err := need(b)
		if err != nil {
			return nil, err
		}
		return sb.SnapdiffCompute(ctx, a.Name)
	}}
}

func (c Client) SnapdiffSummary(ctx context.Context, group string) (snapdiff.Report, error) {
	return callT[snapdiff.Report](c, ctx, "snapdiff.summary", Args{Name: group})
}

func (c Client) SnapdiffDetail(ctx context.Context, q snapdiff.Query) (snapdiff.Page, error) {
	return callT[snapdiff.Page](c, ctx, "snapdiff.detail", Args{Snapdiff: &SnapdiffArgs{Query: q}})
}

func (c Client) SnapdiffCompute(ctx context.Context, group string) (snapdiff.Report, error) {
	return callT[snapdiff.Report](c, ctx, "snapdiff.compute", Args{Name: group})
}
