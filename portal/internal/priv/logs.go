package priv

// Log centre (package logs, docs/admin/logs.md). Helper operations:
//
//	logs.sources       read: the sources the acting account may select
//	logs.query         read: entries of the selected sources (filters, cursors)
//	logs.overview      read: errors and warnings of the last 24 hours per service (administrators)
//	logs.health        read: journal size, biggest files, logrotate, Docker log driver, journald limits
//	logs.plan          read: dry run of a change of the journald limits
//	logs.apply         {request, confirm} as a job; the confirmation is the title of the plan
//	logs.revert        {confirm} as a job; puts back the drop-in as it was before the last change
//	logs.vacuum_plan   read: how much "vacuum" would free
//	logs.vacuum        {vacuum, confirm} as a job (cannot be undone)
//
// Reading needs no switch; the four operations that change something are refused while
// [logs] manage = false. Rights are decided here from the acting account: system sources
// are for device administrators, a tenant account reads only the logs of its own sites.

import (
	"context"
	"sync"
	"time"

	"nasportal/internal/audit"
	"nasportal/internal/logs"
	"nasportal/internal/model"
)

// LogsArgs is the argument object of the log operations.
type LogsArgs struct {
	Query   logs.Query         `json:"query"`
	Request logs.Request       `json:"request"`
	Vacuum  logs.VacuumRequest `json:"vacuum"`
	Confirm string             `json:"confirm,omitempty"`
}

// LogsBackend is implemented by the helper client, the root helper and the demo source.
type LogsBackend interface {
	LogsSources(ctx context.Context) (logs.Sources, error)
	LogsQuery(ctx context.Context, q logs.Query) (logs.Result, error)
	LogsOverview(ctx context.Context) (logs.Overview, error)
	LogsHealth(ctx context.Context) (logs.Health, error)
	LogsPlan(ctx context.Context, req logs.Request) (logs.Plan, error)
	LogsApply(ctx context.Context, req logs.Request, confirm string) (model.JobRef, error)
	LogsRevert(ctx context.Context, confirm string) (model.JobRef, error)
	LogsVacuumPlan(ctx context.Context, req logs.VacuumRequest) (logs.VacuumPlan, error)
	LogsVacuum(ctx context.Context, req logs.VacuumRequest, confirm string) (model.JobRef, error)
}

var (
	_ LogsBackend = (*Direct)(nil)
	_ LogsBackend = Client{}
)

// logsState lives inside Direct.
type logsState struct {
	once sync.Once
	svc  *logs.Service
	mgr  *logs.Manager
	// tests: replace the pieces
	tweak func(*logs.Service, *logs.Manager)
}

func (d *Direct) logsParts() (*logs.Service, *logs.Manager) {
	st := &d.logs
	st.once.Do(func() {
		cfg := d.cfg
		st.svc = &logs.Service{
			Units:    logs.MergeUnits(logs.BuiltinUnits, cfg.Services.Units, cfg.Logs.ExtraUnits),
			Sysadmin: tenantHost{d}.IsSysadmin,
			Containers: func(ctx context.Context) ([]string, error) {
				cs, err := d.docker.List(ctx)
				if err != nil {
					return nil, err
				}
				names := make([]string, 0, len(cs))
				for _, c := range cs {
					names = append(names, c.Name)
				}
				return names, nil
			},
			DockerLogs: d.docker.Logs,
			Sites: func(ctx context.Context, actor model.Actor) ([]logs.SiteRef, error) {
				if !cfg.Hosting.Enabled {
					return nil, nil
				}
				svc, err := d.hostingService()
				if err != nil {
					return nil, err
				}
				sites, err := svc.LogSites(ctx, actor)
				if err != nil {
					return nil, err
				}
				out := make([]logs.SiteRef, 0, len(sites))
				for _, s := range sites {
					out = append(out, logs.SiteRef{ID: s.ID, Name: s.Name, Dir: s.Dir, Containers: s.Containers})
				}
				return out, nil
			},
			CronRuns: func(ctx context.Context, actor model.Actor, id string) ([]logs.CronRun, error) {
				svc, err := d.hostingService()
				if err != nil {
					return nil, err
				}
				runs, err := svc.CronRuns(ctx, actor, id)
				if err != nil {
					return nil, err
				}
				out := make([]logs.CronRun, 0, len(runs))
				for _, r := range runs {
					out = append(out, logs.CronRun{Job: r.Job, Started: r.Started, Seconds: r.Seconds, Status: r.Status,
						ExitCode: r.ExitCode, Trigger: r.Trigger, Output: r.Output, Error: r.Error})
				}
				return out, nil
			},
			Audit: func(n int) ([]model.AuditEntry, error) { return (&audit.Log{Path: cfg.Admin.AuditLog}).Tail(n) },
			Loc:   time.Local,
		}
		if f := cfg.Logs.SambaLog; f != "" {
			st.svc.SambaLog = func(n int64) (logs.Tail, error) { return logs.OpenPlainFile(f, n) }
		}
		st.mgr = &logs.Manager{Manage: cfg.Logs.Manage, Root: "/", StateDir: cfg.Helper.StateDir, Run: d.run}
		if st.tweak != nil {
			st.tweak(st.svc, st.mgr)
		}
	})
	return st.svc, st.mgr
}

func (d *Direct) LogsSources(ctx context.Context) (logs.Sources, error) {
	svc, _ := d.logsParts()
	return svc.Sources(ctx, actorOf(ctx))
}

func (d *Direct) LogsQuery(ctx context.Context, q logs.Query) (logs.Result, error) {
	svc, _ := d.logsParts()
	return svc.Query(ctx, actorOf(ctx), q)
}

func (d *Direct) LogsOverview(ctx context.Context) (logs.Overview, error) {
	svc, _ := d.logsParts()
	return svc.Overview(ctx, actorOf(ctx))
}

// adminOnly: the settings and the health of the logs are for device administrators outside of a tenant.
func (d *Direct) logsAdmin(ctx context.Context) error {
	a := actorOf(ctx)
	svc, _ := d.logsParts()
	if a.Tenant != "" || a.User == "" || !svc.Sysadmin(a.User) {
		return model.Errorf(model.KindDenied, "administrators only")
	}
	return nil
}

func (d *Direct) LogsHealth(ctx context.Context) (logs.Health, error) {
	if err := d.logsAdmin(ctx); err != nil {
		return logs.Health{}, err
	}
	_, m := d.logsParts()
	return m.Health(ctx), nil
}

func (d *Direct) LogsPlan(ctx context.Context, req logs.Request) (logs.Plan, error) {
	if err := d.logsAdmin(ctx); err != nil {
		return logs.Plan{}, err
	}
	_, m := d.logsParts()
	return m.Plan(req)
}

func (d *Direct) LogsApply(ctx context.Context, req logs.Request, confirm string) (model.JobRef, error) {
	if err := d.logsAdmin(ctx); err != nil {
		return model.JobRef{}, err
	}
	_, m := d.logsParts()
	p, run, err := m.Prepare(req, confirm, actorOf(ctx).User)
	if err != nil {
		return model.JobRef{}, err
	}
	return d.startJob(ctx, "logs", p.Title, "logs", run, "")
}

func (d *Direct) LogsRevert(ctx context.Context, confirm string) (model.JobRef, error) {
	if err := d.logsAdmin(ctx); err != nil {
		return model.JobRef{}, err
	}
	_, m := d.logsParts()
	title, run, err := m.PrepareRevert(confirm)
	if err != nil {
		return model.JobRef{}, err
	}
	return d.startJob(ctx, "logs", "undo: "+title, "logs", run, "")
}

func (d *Direct) LogsVacuumPlan(ctx context.Context, req logs.VacuumRequest) (logs.VacuumPlan, error) {
	if err := d.logsAdmin(ctx); err != nil {
		return logs.VacuumPlan{}, err
	}
	_, m := d.logsParts()
	return m.VacuumPlan(req)
}

func (d *Direct) LogsVacuum(ctx context.Context, req logs.VacuumRequest, confirm string) (model.JobRef, error) {
	if err := d.logsAdmin(ctx); err != nil {
		return model.JobRef{}, err
	}
	_, m := d.logsParts()
	p, run, err := m.PrepareVacuum(req, confirm)
	if err != nil {
		return model.JobRef{}, err
	}
	return d.startJob(ctx, "logs", p.Title, "logs", run, "")
}

func init() {
	need := func(b Backend) (LogsBackend, error) {
		lb, ok := b.(LogsBackend)
		if !ok {
			return nil, model.Errorf(model.KindUnavailable, "the helper cannot read the log centre")
		}
		return lb, nil
	}
	args := func(a Args) LogsArgs {
		if a.Logs == nil {
			return LogsArgs{}
		}
		return *a.Logs
	}
	read := func(f func(ctx context.Context, lb LogsBackend, a LogsArgs) (any, error)) opDef {
		return opDef{false, func(ctx context.Context, b Backend, a Args) (any, error) {
			lb, err := need(b)
			if err != nil {
				return nil, err
			}
			return f(ctx, lb, args(a))
		}}
	}
	write := func(f func(ctx context.Context, lb LogsBackend, a LogsArgs) (any, error)) opDef {
		o := read(f)
		o.mutating = true
		return o
	}
	adminOps["logs.sources"] = read(func(ctx context.Context, lb LogsBackend, a LogsArgs) (any, error) { return lb.LogsSources(ctx) })
	adminOps["logs.query"] = read(func(ctx context.Context, lb LogsBackend, a LogsArgs) (any, error) { return lb.LogsQuery(ctx, a.Query) })
	adminOps["logs.overview"] = read(func(ctx context.Context, lb LogsBackend, a LogsArgs) (any, error) { return lb.LogsOverview(ctx) })
	adminOps["logs.health"] = read(func(ctx context.Context, lb LogsBackend, a LogsArgs) (any, error) { return lb.LogsHealth(ctx) })
	adminOps["logs.plan"] = read(func(ctx context.Context, lb LogsBackend, a LogsArgs) (any, error) { return lb.LogsPlan(ctx, a.Request) })
	adminOps["logs.vacuum_plan"] = read(func(ctx context.Context, lb LogsBackend, a LogsArgs) (any, error) {
		return lb.LogsVacuumPlan(ctx, a.Vacuum)
	})
	adminOps["logs.apply"] = write(func(ctx context.Context, lb LogsBackend, a LogsArgs) (any, error) {
		return lb.LogsApply(ctx, a.Request, a.Confirm)
	})
	adminOps["logs.revert"] = write(func(ctx context.Context, lb LogsBackend, a LogsArgs) (any, error) {
		return lb.LogsRevert(ctx, a.Confirm)
	})
	adminOps["logs.vacuum"] = write(func(ctx context.Context, lb LogsBackend, a LogsArgs) (any, error) {
		return lb.LogsVacuum(ctx, a.Vacuum, a.Confirm)
	})
}

func (c Client) LogsSources(ctx context.Context) (logs.Sources, error) {
	return callT[logs.Sources](c, ctx, "logs.sources", nil)
}
func (c Client) LogsQuery(ctx context.Context, q logs.Query) (logs.Result, error) {
	return callT[logs.Result](c, ctx, "logs.query", Args{Logs: &LogsArgs{Query: q}})
}
func (c Client) LogsOverview(ctx context.Context) (logs.Overview, error) {
	return callT[logs.Overview](c, ctx, "logs.overview", nil)
}
func (c Client) LogsHealth(ctx context.Context) (logs.Health, error) {
	return callT[logs.Health](c, ctx, "logs.health", nil)
}
func (c Client) LogsPlan(ctx context.Context, req logs.Request) (logs.Plan, error) {
	return callT[logs.Plan](c, ctx, "logs.plan", Args{Logs: &LogsArgs{Request: req}})
}
func (c Client) LogsApply(ctx context.Context, req logs.Request, confirm string) (model.JobRef, error) {
	return callT[model.JobRef](c, ctx, "logs.apply", Args{Logs: &LogsArgs{Request: req, Confirm: confirm}})
}
func (c Client) LogsRevert(ctx context.Context, confirm string) (model.JobRef, error) {
	return callT[model.JobRef](c, ctx, "logs.revert", Args{Logs: &LogsArgs{Confirm: confirm}})
}
func (c Client) LogsVacuumPlan(ctx context.Context, req logs.VacuumRequest) (logs.VacuumPlan, error) {
	return callT[logs.VacuumPlan](c, ctx, "logs.vacuum_plan", Args{Logs: &LogsArgs{Vacuum: req}})
}
func (c Client) LogsVacuum(ctx context.Context, req logs.VacuumRequest, confirm string) (model.JobRef, error) {
	return callT[model.JobRef](c, ctx, "logs.vacuum", Args{Logs: &LogsArgs{Vacuum: req, Confirm: confirm}})
}
