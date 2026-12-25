package priv

// Memory page (package memory, docs/admin/memory.md): zram, one swap file, selected vm.* values
// and the I/O scheduler of the disks. Helper operations:
//
//	memory.status   read: RAM, swap, zram, swap file, kernel values, schedulers, swap per process
//	memory.plan     read: dry run of a change (nothing is changed)
//	memory.apply    {request, confirm} as a job; the confirmation is the title of the plan
//	memory.revert   {confirm} as a job; puts back the state before the last change
//
// Without [memory] enabled = true the helper refuses plan, apply and revert. The helper's
// sandbox keeps /proc/sys and /sys read-only, so programs that write there (sysctl, tee,
// swapon, swapoff) run in a transient unit (systemd-run).

import (
	"context"
	"sync"

	"nasportal/internal/memory"
	"nasportal/internal/model"
)

// MemoryArgs is the argument object of the memory operations.
type MemoryArgs struct {
	Request memory.Request `json:"request"`
	Confirm string         `json:"confirm,omitempty"`
}

// MemoryBackend is implemented by the helper client, the root helper and the demo source.
type MemoryBackend interface {
	MemoryStatus(ctx context.Context) (memory.Status, error)
	MemoryPlan(ctx context.Context, req memory.Request) (memory.Plan, error)
	MemoryApply(ctx context.Context, req memory.Request, confirm string) (model.JobRef, error)
	MemoryRevert(ctx context.Context, confirm string) (model.JobRef, error)
}

var (
	_ MemoryBackend = (*Direct)(nil)
	_ MemoryBackend = Client{}
)

// memoryState lives inside Direct.
type memoryState struct {
	once sync.Once
	svc  *memory.Service
	// tests: replace the service
	tweak func(*memory.Service)
}

func (d *Direct) memoryService() *memory.Service {
	st := &d.mem
	st.once.Do(func() {
		st.svc = &memory.Service{Root: "/", StateDir: d.cfg.Helper.StateDir, Run: d.run,
			Priv: func(ctx context.Context, stdin, name string, args ...string) (string, error) {
				a := append([]string{"--quiet", "--collect", "--wait", "--pipe", "--description=nasportal memory", name}, args...)
				return d.run(ctx, stdin, "systemd-run", a...)
			},
			Names: func() map[string]string {
				out := map[string]string{}
				for id, v := range d.powerNames() {
					out[id] = v[0]
				}
				return out
			}}
		if st.tweak != nil {
			st.tweak(st.svc)
		}
	})
	return st.svc
}

func (d *Direct) memoryOn() error {
	if !d.cfg.Memory.Enabled {
		return model.Errorf(model.KindUnavailable, "the memory page is switched off ([memory] enabled)")
	}
	return nil
}

func (d *Direct) MemoryStatus(ctx context.Context) (memory.Status, error) {
	if d.memoryOn() != nil {
		return memory.Status{Enabled: false, Swaps: []memory.SwapDev{}, Sysctl: []memory.Sysctl{}, Schedulers: []memory.Scheduler{}, Top: []memory.SwapProc{}}, nil
	}
	return d.memoryService().Status(ctx), nil
}

func (d *Direct) MemoryPlan(ctx context.Context, req memory.Request) (memory.Plan, error) {
	if err := d.memoryOn(); err != nil {
		return memory.Plan{}, err
	}
	return d.memoryService().Plan(ctx, req), nil
}

func (d *Direct) MemoryApply(ctx context.Context, req memory.Request, confirm string) (model.JobRef, error) {
	if err := d.memoryOn(); err != nil {
		return model.JobRef{}, err
	}
	p, run, err := d.memoryService().Prepare(ctx, req, confirm, actorOf(ctx).User)
	if err != nil {
		return model.JobRef{}, err
	}
	return d.startJob(ctx, "memory", p.Title, "memory", run, "")
}

func (d *Direct) MemoryRevert(ctx context.Context, confirm string) (model.JobRef, error) {
	if err := d.memoryOn(); err != nil {
		return model.JobRef{}, err
	}
	title, run, err := d.memoryService().PrepareRevert(confirm)
	if err != nil {
		return model.JobRef{}, err
	}
	return d.startJob(ctx, "memory", "undo: "+title, "memory", run, "")
}

func init() {
	need := func(b Backend) (MemoryBackend, error) {
		mb, ok := b.(MemoryBackend)
		if !ok {
			return nil, model.Errorf(model.KindUnavailable, "the helper cannot manage memory settings")
		}
		return mb, nil
	}
	args := func(a Args) MemoryArgs {
		if a.Memory == nil {
			return MemoryArgs{}
		}
		return *a.Memory
	}
	adminOps["memory.status"] = opDef{false, func(ctx context.Context, b Backend, a Args) (any, error) {
		mb, err := need(b)
		if err != nil {
			return nil, err
		}
		return mb.MemoryStatus(ctx)
	}}
	adminOps["memory.plan"] = opDef{false, func(ctx context.Context, b Backend, a Args) (any, error) {
		mb, err := need(b)
		if err != nil {
			return nil, err
		}
		return mb.MemoryPlan(ctx, args(a).Request)
	}}
	adminOps["memory.apply"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		mb, err := need(b)
		if err != nil {
			return nil, err
		}
		v := args(a)
		return mb.MemoryApply(ctx, v.Request, v.Confirm)
	}}
	adminOps["memory.revert"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		mb, err := need(b)
		if err != nil {
			return nil, err
		}
		return mb.MemoryRevert(ctx, args(a).Confirm)
	}}
}

func (c Client) MemoryStatus(ctx context.Context) (memory.Status, error) {
	return callT[memory.Status](c, ctx, "memory.status", nil)
}

func (c Client) MemoryPlan(ctx context.Context, req memory.Request) (memory.Plan, error) {
	return callT[memory.Plan](c, ctx, "memory.plan", Args{Memory: &MemoryArgs{Request: req}})
}

func (c Client) MemoryApply(ctx context.Context, req memory.Request, confirm string) (model.JobRef, error) {
	return callT[model.JobRef](c, ctx, "memory.apply", Args{Memory: &MemoryArgs{Request: req, Confirm: confirm}})
}

func (c Client) MemoryRevert(ctx context.Context, confirm string) (model.JobRef, error) {
	return callT[model.JobRef](c, ctx, "memory.revert", Args{Memory: &MemoryArgs{Confirm: confirm}})
}
