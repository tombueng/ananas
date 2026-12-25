package mock

// Demo of the memory page: 10 GiB RAM, zram, a swap file and the kernel values.
// Plans, limits and the typed confirmation behave like the helper's; nothing is written anywhere.

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"nasportal/internal/memory"
	"nasportal/internal/model"
	"nasportal/internal/priv"
)

var _ priv.MemoryBackend = (*Source)(nil)

type mockMemory struct {
	mu        sync.Mutex
	zramMiB   int // 0 = off
	zramAlgo  string
	swapMiB   int // 0 = none
	sysctl    map[string]int64
	persisted map[string]bool
	sched     string
	schedSet  bool
	last      *mockMemSnap
}

type mockMemSnap struct {
	title   string
	user    string
	at      int64
	zramMiB int
	algo    string
	swapMiB int
	sysctl  map[string]int64
	pers    map[string]bool
	sched   string
	setS    bool
}

type mockKnob struct{ min, max, def, step int64 }

var mockKnobs = map[string]mockKnob{
	"vm.swappiness":             {0, 200, 60, 1},
	"vm.vfs_cache_pressure":     {1, 1000, 100, 1},
	"vm.dirty_ratio":            {1, 60, 20, 1},
	"vm.dirty_background_ratio": {1, 60, 10, 1},
	"vm.page-cluster":           {0, 6, 3, 1},
	"vm.min_free_kbytes":        {128, 524288, 65536, 128},
	"vm.overcommit_memory":      {0, 2, 0, 1},
}

var mockKnobOrder = []string{"vm.swappiness", "vm.vfs_cache_pressure", "vm.dirty_ratio", "vm.dirty_background_ratio", "vm.page-cluster", "vm.min_free_kbytes", "vm.overcommit_memory"}

func (m *mockMemory) init() {
	if m.sysctl != nil {
		return
	}
	m.zramMiB, m.zramAlgo, m.swapMiB, m.sched = 4096, "zstd", 4096, "mq-deadline"
	m.sysctl = map[string]int64{}
	m.persisted = map[string]bool{}
	for k, v := range mockKnobs {
		m.sysctl[k] = v.def
	}
	m.sysctl["vm.swappiness"], m.persisted["vm.swappiness"] = 100, true
}

func (s *Source) memoryOn() error {
	if !s.cfg.Memory.Enabled {
		return model.Errorf(model.KindUnavailable, "the memory page is switched off ([memory] enabled)")
	}
	return nil
}

func (s *Source) MemoryStatus(context.Context) (memory.Status, error) {
	if s.memoryOn() != nil {
		return memory.Status{Swaps: []memory.SwapDev{}, Sysctl: []memory.Sysctl{}, Schedulers: []memory.Scheduler{}, Top: []memory.SwapProc{}}, nil
	}
	m := &s.memDemo
	m.mu.Lock()
	defer m.mu.Unlock()
	m.init()
	const total = 10240 * memory.MiB
	wob := uint64(time.Now().Unix()%60) * 1024 * 1024
	st := memory.Status{Enabled: true}
	st.RAM = memory.RAM{Total: total, Available: 5200*memory.MiB - wob, Free: 900 * memory.MiB, Cached: 3300 * memory.MiB, Buffers: 120 * memory.MiB}
	st.Swaps = []memory.SwapDev{}
	z := memory.Zram{Supported: true, Present: true, Active: m.zramMiB > 0, Algorithm: m.zramAlgo, Algorithms: []string{"lzo", "lzo-rle", "lz4", "lz4hc", "zstd"},
		AlgorithmsKnown: true, ConfigExists: true, ConfigSize: fmt.Sprint(m.zramMiB), ConfigAlgorithm: m.zramAlgo, ConfigMiB: m.zramMiB, MaxMiB: 8192}
	if m.zramMiB > 0 {
		z.Disksize = uint64(m.zramMiB) * memory.MiB
		z.Orig, z.Compr = 1300*memory.MiB, 410*memory.MiB
		z.MemUsed = 436 * memory.MiB
		z.Ratio = float64(z.Orig) / float64(z.Compr)
		st.Swaps = append(st.Swaps, memory.SwapDev{Name: "/dev/zram0", Kind: "zram", Size: z.Disksize, Used: z.Orig, Priority: 100})
	}
	st.Zram = z
	sf := memory.SwapFile{Supported: true, FS: "btrfs", Path: "/swap/swapfile", MinMiB: memory.SwapMinMiB, MaxMiB: memory.SwapMaxMiB, Priority: 10,
		Free: 2300 * memory.GiB, Total: 3700 * memory.GiB, Reserve: 5 * memory.GiB}
	if m.swapMiB > 0 {
		sf.Exists, sf.Active, sf.InFstab = true, true, true
		sf.Size, sf.Used = uint64(m.swapMiB)*memory.MiB, 180*memory.MiB
		st.Swaps = append(st.Swaps, memory.SwapDev{Name: sf.Path, Kind: "file", Size: sf.Size, Used: sf.Used, Priority: 10})
	}
	st.SwapFile = sf
	for _, d := range st.Swaps {
		st.RAM.SwapTotal += d.Size
		st.RAM.SwapFree += d.Size - d.Used
	}
	for _, k := range mockKnobOrder {
		kn := mockKnobs[k]
		x := memory.Sysctl{Key: k, Value: m.sysctl[k], Default: kn.def, Min: kn.min, Max: kn.max, Step: kn.step, Enum: k == "vm.overcommit_memory",
			Changed: m.sysctl[k] != kn.def, Warn: k == "vm.overcommit_memory" && m.sysctl[k] == 2}
		switch k {
		case "vm.dirty_ratio", "vm.dirty_background_ratio":
			x.Unit = "%"
		case "vm.min_free_kbytes":
			x.Unit = "KiB"
		}
		if m.persisted[k] {
			v := m.sysctl[k]
			x.Persisted = &v
		}
		st.Sysctl = append(st.Sysctl, x)
	}
	sc := memory.Scheduler{Device: "sda", Current: m.sched, Options: []string{"none", "mq-deadline", "kyber", "bfq"}}
	if m.schedSet {
		sc.Persisted, sc.Default = m.sched, "mq-deadline"
	}
	st.Schedulers = []memory.Scheduler{sc}
	st.Top = []memory.SwapProc{
		{PID: 2210, Name: "python3", Swap: 118 * memory.MiB, Container: "immich-machine-learning"},
		{PID: 3105, Name: "qemu-system-x86", Swap: 64 * memory.MiB, Unit: "libvirt-qemu"},
		{PID: 1984, Name: "gunicorn", Swap: 31 * memory.MiB, Container: "paperless-webserver"},
		{PID: 940, Name: "smbd", Swap: 9 * memory.MiB, Unit: "smbd.service"},
		{PID: 801, Name: "dockerd", Swap: 6 * memory.MiB, Unit: "docker.service"},
	}
	if m.last != nil {
		st.Revert = &memory.RevertInfo{Title: m.last.title, Time: m.last.at, User: m.last.user}
	}
	return st, nil
}

func (s *Source) MemoryPlan(ctx context.Context, req memory.Request) (memory.Plan, error) {
	if err := s.memoryOn(); err != nil {
		return memory.Plan{}, err
	}
	m := &s.memDemo
	m.mu.Lock()
	defer m.mu.Unlock()
	m.init()
	return m.plan(req), nil
}

func (m *mockMemory) plan(req memory.Request) memory.Plan {
	p := memory.Plan{Steps: []memory.Step{}, Warnings: []memory.Finding{}, Blockers: []memory.Finding{}}
	var title []string
	block := func(code string, a map[string]any) {
		p.Blockers = append(p.Blockers, memory.Finding{Code: code, Args: a})
	}
	if z := req.Zram; z != nil {
		switch z.Mode {
		case "off":
			p.Steps = append(p.Steps, memory.Step{Kind: "zram", Code: "zram_off"})
			p.Warnings = append(p.Warnings, memory.Finding{Code: "zram_flush", Args: map[string]any{"used": uint64(1300 * memory.MiB)}})
			title = append(title, "zram off")
		case "mib", "":
			mib := m.zramMiB
			if z.Mode == "mib" {
				mib = z.Value
			}
			if mib < memory.ZramMinMiB || mib > 8192 {
				block("zram_range", map[string]any{"min": memory.ZramMinMiB, "max": 8192})
				break
			}
			algo := z.Algorithm
			if algo == "" {
				algo = m.zramAlgo
			}
			if strings.ContainsAny(algo, " ;") || (algo != "lzo" && algo != "lzo-rle" && algo != "lz4" && algo != "lz4hc" && algo != "zstd") {
				block("algo_unknown", map[string]any{"algorithm": algo, "offered": []string{"lzo", "lzo-rle", "lz4", "lz4hc", "zstd"}})
				break
			}
			if mib != m.zramMiB || algo != m.zramAlgo {
				p.Steps = append(p.Steps, memory.Step{Kind: "zram", Code: "zram_set", Args: map[string]any{"mib": mib, "expr": fmt.Sprint(mib), "algorithm": algo}})
				p.Warnings = append(p.Warnings, memory.Finding{Code: "zram_flush", Args: map[string]any{"used": uint64(1300 * memory.MiB)}})
				title = append(title, fmt.Sprintf("zram %d MiB %s", mib, algo))
			}
		default:
			block("zram_mode", map[string]any{"mode": z.Mode})
		}
	}
	if sw := req.Swapfile; sw != nil {
		switch {
		case sw.SizeMiB != 0 && (sw.SizeMiB < memory.SwapMinMiB || sw.SizeMiB > memory.SwapMaxMiB):
			block("swap_range", map[string]any{"min": memory.SwapMinMiB, "max": memory.SwapMaxMiB})
		case sw.SizeMiB != m.swapMiB:
			code := "swap_resize"
			switch {
			case sw.SizeMiB == 0:
				code = "swap_remove"
				title = append(title, "swap file removed")
			case m.swapMiB == 0:
				code = "swap_create"
				title = append(title, fmt.Sprintf("swap file %d MiB", sw.SizeMiB))
			default:
				title = append(title, fmt.Sprintf("swap file %d MiB", sw.SizeMiB))
			}
			p.Steps = append(p.Steps, memory.Step{Kind: "swapfile", Code: code, Args: map[string]any{"path": "/swap/swapfile", "from": m.swapMiB, "to": sw.SizeMiB}})
		}
	}
	keys := make([]string, 0, len(req.Sysctl))
	for k := range req.Sysctl {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		kn, ok := mockKnobs[k]
		v := req.Sysctl[k]
		switch {
		case !ok:
			block("key_unknown", map[string]any{"key": k})
		case v < kn.min || v > kn.max:
			block("value_range", map[string]any{"key": k, "min": kn.min, "max": kn.max})
		case v != m.sysctl[k] || !m.persisted[k]:
			p.Steps = append(p.Steps, memory.Step{Kind: "sysctl", Code: "sysctl_set", Args: map[string]any{"key": k, "from": m.sysctl[k], "to": v}})
			title = append(title, fmt.Sprintf("%s=%d", k, v))
			if k == "vm.overcommit_memory" && v == 2 {
				p.Warnings = append(p.Warnings, memory.Finding{Code: "overcommit2"})
			}
		}
	}
	for _, k := range req.SysctlReset {
		kn, ok := mockKnobs[k]
		if !ok {
			block("key_unknown", map[string]any{"key": k})
			continue
		}
		if m.sysctl[k] != kn.def || m.persisted[k] {
			p.Steps = append(p.Steps, memory.Step{Kind: "sysctl", Code: "sysctl_reset", Args: map[string]any{"key": k, "from": m.sysctl[k], "to": kn.def}})
			title = append(title, k+" reset")
		}
	}
	if sc, ok := req.Scheduler["sda"]; ok {
		switch sc {
		case "none", "mq-deadline", "kyber", "bfq":
			p.Steps = append(p.Steps, memory.Step{Kind: "scheduler", Code: "sched_set", Args: map[string]any{"device": "sda", "from": m.sched, "to": sc}})
			title = append(title, "I/O scheduler sda: "+sc)
		default:
			block("sched_unknown", map[string]any{"device": "sda", "scheduler": sc, "options": []string{"none", "mq-deadline", "kyber", "bfq"}})
		}
	}
	for d := range req.Scheduler {
		if d != "sda" {
			block("dev_unknown", map[string]any{"device": d})
		}
	}
	for _, d := range req.SchedulerReset {
		if d == "sda" && m.schedSet {
			p.Steps = append(p.Steps, memory.Step{Kind: "scheduler", Code: "sched_reset", Args: map[string]any{"device": "sda", "from": m.sched, "to": "mq-deadline"}})
			title = append(title, "I/O scheduler sda: reset")
		}
	}
	if len(p.Steps) == 0 && len(p.Blockers) == 0 {
		block("nothing_to_do", nil)
	}
	p.Title = strings.Join(title, "; ")
	p.Confirm = p.Title
	p.OK = len(p.Blockers) == 0 && len(p.Steps) > 0
	return p
}

func (s *Source) MemoryApply(ctx context.Context, req memory.Request, confirm string) (model.JobRef, error) {
	if err := s.memoryOn(); err != nil {
		return model.JobRef{}, err
	}
	m := &s.memDemo
	m.mu.Lock()
	m.init()
	p := m.plan(req)
	m.mu.Unlock()
	if err := p.Err(); err != nil {
		return model.JobRef{}, err
	}
	if !p.OK || confirm != p.Confirm {
		return model.JobRef{}, model.Errorf(model.KindInvalid, "the confirmation does not match the change (%q)", p.Confirm)
	}
	user := actorOf(ctx)
	return s.start(ctx, "memory", p.Title, "memory", func(ctx context.Context, emit func(string)) error {
		m.mu.Lock()
		defer m.mu.Unlock()
		snap := &mockMemSnap{title: p.Title, user: user, at: time.Now().Unix(), zramMiB: m.zramMiB, algo: m.zramAlgo, swapMiB: m.swapMiB,
			sysctl: map[string]int64{}, pers: map[string]bool{}, sched: m.sched, setS: m.schedSet}
		for k, v := range m.sysctl {
			snap.sysctl[k] = v
		}
		for k, v := range m.persisted {
			snap.pers[k] = v
		}
		for i, st := range p.Steps {
			emit(fmt.Sprintf("##step %d/%d: %s", i+1, len(p.Steps), st.Code))
			time.Sleep(700 * time.Millisecond)
		}
		if z := req.Zram; z != nil {
			switch z.Mode {
			case "off":
				m.zramMiB = 0
			case "mib":
				m.zramMiB = z.Value
			}
			if z.Algorithm != "" {
				m.zramAlgo = z.Algorithm
			}
		}
		if req.Swapfile != nil {
			m.swapMiB = req.Swapfile.SizeMiB
		}
		for k, v := range req.Sysctl {
			m.sysctl[k], m.persisted[k] = v, true
		}
		for _, k := range req.SysctlReset {
			m.sysctl[k], m.persisted[k] = mockKnobs[k].def, false
		}
		if sc, ok := req.Scheduler["sda"]; ok {
			m.sched, m.schedSet = sc, true
		}
		for _, d := range req.SchedulerReset {
			if d == "sda" {
				m.sched, m.schedSet = "mq-deadline", false
			}
		}
		m.last = snap
		emit("##progress 100")
		return nil
	}, "")
}

func (s *Source) MemoryRevert(ctx context.Context, confirm string) (model.JobRef, error) {
	if err := s.memoryOn(); err != nil {
		return model.JobRef{}, err
	}
	m := &s.memDemo
	m.mu.Lock()
	m.init()
	snap := m.last
	m.mu.Unlock()
	if snap == nil {
		return model.JobRef{}, model.Errorf(model.KindNotFound, "there is no change to undo")
	}
	if confirm != snap.title {
		return model.JobRef{}, model.Errorf(model.KindInvalid, "the confirmation does not match the change (%q)", snap.title)
	}
	return s.start(ctx, "memory", "undo: "+snap.title, "memory", func(ctx context.Context, emit func(string)) error {
		time.Sleep(700 * time.Millisecond)
		m.mu.Lock()
		defer m.mu.Unlock()
		m.zramMiB, m.zramAlgo, m.swapMiB, m.sysctl, m.persisted, m.sched, m.schedSet = snap.zramMiB, snap.algo, snap.swapMiB, snap.sysctl, snap.pers, snap.sched, snap.setS
		m.last = nil
		emit("##progress 100")
		return nil
	}, "")
}

func actorOf(ctx context.Context) string {
	a, _ := priv.ActorFrom(ctx)
	return a.User
}
