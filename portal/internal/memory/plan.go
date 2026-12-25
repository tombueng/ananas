package memory

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"nasportal/internal/model"
)

// action is one executable part of a change.
type action struct {
	title string
	run   func(ctx context.Context, emit func(string)) error
}

type planner struct {
	s       *Service
	ctx     context.Context
	ram     RAM
	swaps   []SwapDev
	zram    Zram
	sf      SwapFile
	sys     []Sysctl
	scheds  []Scheduler
	defs    []def
	orig    map[string]string
	pers    map[string]int64
	snap    Snapshot
	steps   []Step
	warns   []Finding
	blocks  []Finding
	acts    []action
	title   []string
	zramChg bool
	swapChg bool
	zramMiB uint64 // zram content that moves back into RAM
	swapUse uint64
}

func (pl *planner) block(code string, args map[string]any) {
	pl.blocks = append(pl.blocks, Finding{Code: code, Args: args})
}
func (pl *planner) warn(code string, args map[string]any) {
	pl.warns = append(pl.warns, Finding{Code: code, Args: args})
}
func (pl *planner) step(kind, code string, args map[string]any) {
	pl.steps = append(pl.steps, Step{Kind: kind, Code: code, Args: args})
}

// Plan checks a request and says what Apply would do. It changes nothing.
func (s *Service) Plan(ctx context.Context, req Request) Plan {
	p, _, _ := s.plan(ctx, req)
	return p
}

func (s *Service) plan(ctx context.Context, req Request) (Plan, []action, Snapshot) {
	pl := &planner{s: s, ctx: ctx}
	pl.ram = s.meminfo()
	pl.swaps = s.swaps()
	pl.zram = s.zram(pl.swaps, pl.ram)
	pl.sf = s.swapFile(ctx, pl.swaps)
	pl.sys = s.sysctls(pl.ram)
	pl.scheds = s.schedulers()
	pl.defs = defs(pl.ram.Total)
	pl.orig = s.loadOriginals()
	pl.pers = s.persisted()

	// order: kernel values and schedulers first, the memory-heavy parts last
	pl.planSysctl(req)
	pl.planScheduler(req)
	if req.Swapfile != nil {
		pl.planSwap(req.Swapfile)
	}
	if req.Zram != nil {
		pl.planZram(req.Zram)
	}
	if pl.zramChg && pl.swapChg && pl.zram.Active && pl.sf.Active {
		if need := pl.zramMiB + pl.swapUse + roomReserveMiB*MiB; pl.ram.Available < need {
			pl.block("no_room_both", map[string]any{"need": need, "available": pl.ram.Available})
		}
	}
	if len(pl.steps) == 0 && len(pl.blocks) == 0 {
		pl.block("nothing_to_do", nil)
	}
	title := strings.Join(pl.title, "; ")
	p := Plan{Title: title, Confirm: title, Steps: pl.steps, Warnings: pl.warns, Blockers: pl.blocks}
	if p.Steps == nil {
		p.Steps = []Step{}
	}
	if p.Warnings == nil {
		p.Warnings = []Finding{}
	}
	if p.Blockers == nil {
		p.Blockers = []Finding{}
	}
	p.OK = len(p.Blockers) == 0 && len(p.Steps) > 0
	return p, pl.acts, pl.snap
}

// ---------------------------------------------------------------- sysctl

func (pl *planner) current(key string) (int64, bool) {
	for _, x := range pl.sys {
		if x.Key == key {
			return x.Value, true
		}
	}
	return 0, false
}

func (pl *planner) planSysctl(req Request) {
	type change struct {
		key      string
		from, to int64
		reset    bool
	}
	var chg []change
	eff := map[string]int64{} // values after the change, for the cross check
	for _, x := range pl.sys {
		eff[x.Key] = x.Value
	}
	keys := make([]string, 0, len(req.Sysctl))
	for k := range req.Sysctl {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		d, ok := findDef(pl.defs, k)
		if !ok {
			pl.block("key_unknown", map[string]any{"key": k})
			continue
		}
		cur, have := pl.current(k)
		if !have {
			pl.block("key_missing", map[string]any{"key": k})
			continue
		}
		v := req.Sysctl[k]
		if v < d.min || v > d.max {
			pl.block("value_range", map[string]any{"key": k, "min": d.min, "max": d.max})
			continue
		}
		if p, has := pl.pers[k]; has && p == v && cur == v {
			continue
		}
		chg = append(chg, change{key: k, from: cur, to: v})
		eff[k] = v
	}
	rk := append([]string{}, req.SysctlReset...)
	sort.Strings(rk)
	for _, k := range rk {
		d, ok := findDef(pl.defs, k)
		if !ok {
			pl.block("key_unknown", map[string]any{"key": k})
			continue
		}
		if _, both := req.Sysctl[k]; both {
			pl.block("key_twice", map[string]any{"key": k})
			continue
		}
		cur, have := pl.current(k)
		if !have {
			pl.block("key_missing", map[string]any{"key": k})
			continue
		}
		target := d.def
		if o, ok := pl.orig[k]; ok {
			if n, err := strconv.ParseInt(o, 10, 64); err == nil {
				target = n
			}
		}
		_, persisted := pl.pers[k]
		if !persisted && cur == target {
			continue
		}
		chg = append(chg, change{key: k, from: cur, to: target, reset: true})
		eff[k] = target
	}
	if len(chg) == 0 {
		return
	}
	if eff["vm.dirty_background_ratio"] > eff["vm.dirty_ratio"] && eff["vm.dirty_ratio"] != 0 {
		pl.block("dirty_order", map[string]any{"background": eff["vm.dirty_background_ratio"], "ratio": eff["vm.dirty_ratio"]})
	}
	var parts []string
	for _, c := range chg {
		code := "sysctl_set"
		if c.reset {
			code = "sysctl_reset"
			parts = append(parts, c.key+" reset")
		} else {
			parts = append(parts, fmt.Sprintf("%s=%d", c.key, c.to))
		}
		pl.step("sysctl", code, map[string]any{"key": c.key, "from": c.from, "to": c.to})
		d, _ := findDef(pl.defs, c.key)
		if !c.reset {
			switch {
			case c.key == "vm.overcommit_memory" && c.to == 2:
				pl.warn("overcommit2", nil)
			case c.key == "vm.dirty_ratio" && d.warnAbove > 0 && c.to > d.warnAbove:
				pl.warn("dirty_high", map[string]any{"key": c.key})
			case c.key == "vm.min_free_kbytes" && d.warnAbove > 0 && c.to > d.warnAbove:
				pl.warn("min_free_high", map[string]any{"key": c.key})
			case c.key == "vm.swappiness" && c.to == 0:
				pl.warn("swappiness_zero", nil)
			}
		}
	}
	pl.title = append(pl.title, strings.Join(parts, ", "))
	changes := chg
	pl.acts = append(pl.acts, action{title: "kernel values", run: func(ctx context.Context, emit func(string)) error {
		return pl.s.applySysctl(ctx, emit, func() []sysChange {
			out := make([]sysChange, len(changes))
			for i, c := range changes {
				out[i] = sysChange{c.key, c.to, c.reset}
			}
			return out
		}())
	}})
	// snapshot: files and runtime values before the change
	for _, c := range chg {
		if pl.snap.Sysctl == nil {
			pl.snap.Sysctl = map[string]int64{}
		}
		pl.snap.Sysctl[c.key] = c.from
	}
	pl.s.capture(&pl.snap, memSysctl)
	pl.s.capture(&pl.snap, swapSysctl)
	for _, c := range chg {
		if _, ok := pl.pers[c.key]; !ok && !c.reset {
			if _, has := pl.orig[c.key]; !has {
				pl.snap.Originals = append(pl.snap.Originals, c.key)
			}
		}
	}
}

// ---------------------------------------------------------------- scheduler

func (pl *planner) sched(dev string) (Scheduler, bool) {
	for _, x := range pl.scheds {
		if x.Device == dev {
			return x, true
		}
	}
	return Scheduler{}, false
}

type schedChange struct {
	dev, to string
	reset   bool
}

func (pl *planner) planScheduler(req Request) {
	var chg []schedChange
	devs := make([]string, 0, len(req.Scheduler))
	for d := range req.Scheduler {
		devs = append(devs, d)
	}
	sort.Strings(devs)
	for _, d := range devs {
		sc, ok := pl.sched(d)
		if !ok {
			pl.block("dev_unknown", map[string]any{"device": d})
			continue
		}
		want := req.Scheduler[d]
		found := false
		for _, o := range sc.Options {
			if o == want {
				found = true
			}
		}
		if !found {
			pl.block("sched_unknown", map[string]any{"device": d, "scheduler": want, "options": sc.Options})
			continue
		}
		if sc.Current == want && sc.Persisted == want {
			continue
		}
		pl.step("scheduler", "sched_set", map[string]any{"device": d, "from": sc.Current, "to": want})
		chg = append(chg, schedChange{dev: d, to: want})
	}
	rd := append([]string{}, req.SchedulerReset...)
	sort.Strings(rd)
	for _, d := range rd {
		sc, ok := pl.sched(d)
		if !ok {
			pl.block("dev_unknown", map[string]any{"device": d})
			continue
		}
		if _, both := req.Scheduler[d]; both {
			pl.block("key_twice", map[string]any{"key": d})
			continue
		}
		o := pl.orig["sched:"+d]
		if sc.Persisted == "" && (o == "" || o == sc.Current) {
			continue
		}
		if o == "" {
			pl.warn("sched_no_original", map[string]any{"device": d})
		}
		pl.step("scheduler", "sched_reset", map[string]any{"device": d, "from": sc.Current, "to": o})
		chg = append(chg, schedChange{dev: d, to: o, reset: true})
	}
	if len(chg) == 0 {
		return
	}
	var parts []string
	for _, c := range chg {
		if c.reset {
			parts = append(parts, c.dev+": reset")
		} else {
			parts = append(parts, c.dev+": "+c.to)
		}
		sc, _ := pl.sched(c.dev)
		if pl.snap.Sched == nil {
			pl.snap.Sched = map[string]string{}
		}
		pl.snap.Sched[c.dev] = sc.Current
		if _, has := pl.orig["sched:"+c.dev]; !has && sc.Persisted == "" && !c.reset {
			pl.snap.Originals = append(pl.snap.Originals, "sched:"+c.dev)
		}
	}
	pl.title = append(pl.title, "I/O scheduler "+strings.Join(parts, ", "))
	pl.s.capture(&pl.snap, udevRules)
	pl.acts = append(pl.acts, action{title: "I/O scheduler", run: func(ctx context.Context, emit func(string)) error {
		return pl.s.applySched(ctx, emit, chg)
	}})
}

// ---------------------------------------------------------------- zram

func (pl *planner) planZram(c *ZramChange) {
	z := pl.zram
	if !z.Supported {
		pl.block("zram_unsupported", nil)
		return
	}
	if c.Algorithm != "" {
		ok := false
		for _, a := range z.Algorithms {
			if a == c.Algorithm {
				ok = true
			}
		}
		if !ok || !algoRe.MatchString(c.Algorithm) {
			pl.block("algo_unknown", map[string]any{"algorithm": c.Algorithm, "offered": z.Algorithms})
			return
		}
		if !z.AlgorithmsKnown {
			pl.warn("algo_unverified", map[string]any{"algorithm": c.Algorithm})
		}
	}
	expr := z.ConfigSize
	var mib int
	off := false
	switch c.Mode {
	case "":
		mib = int(z.Disksize / MiB)
	case "off":
		off = true
	case "mib":
		if c.Value < ZramMinMiB || c.Value > z.MaxMiB {
			pl.block("zram_range", map[string]any{"min": ZramMinMiB, "max": z.MaxMiB})
			return
		}
		expr, mib = strconv.Itoa(c.Value), c.Value
	case "percent":
		if c.Value < 1 || c.Value > 100 {
			pl.block("zram_range", map[string]any{"min": ZramMinMiB, "max": z.MaxMiB})
			return
		}
		mib = int(pl.ram.Total / MiB * uint64(c.Value) / 100)
		if mib > ZramMaxMiB {
			mib = ZramMaxMiB
		}
		if mib < ZramMinMiB {
			pl.block("zram_range", map[string]any{"min": ZramMinMiB, "max": z.MaxMiB})
			return
		}
		expr = fmt.Sprintf("min(ram * %d / 100, %d)", c.Value, ZramMaxMiB)
	default:
		pl.block("zram_mode", map[string]any{"mode": c.Mode})
		return
	}
	algo := c.Algorithm
	if algo == "" {
		algo = z.ConfigAlgorithm
	}
	same := !off && expr == z.ConfigSize && (c.Algorithm == "" || c.Algorithm == z.ConfigAlgorithm) && z.ConfigExists
	if off && !z.ConfigExists && !z.Active && !z.Present {
		return
	}
	if same && c.Mode != "off" {
		return
	}
	pl.zramChg = true
	pl.zramMiB = z.Orig
	if z.Active {
		if need := z.Orig + roomReserveMiB*MiB; pl.ram.Available < need {
			pl.block("zram_no_room", map[string]any{"need": need, "available": pl.ram.Available})
		}
		pl.warn("zram_flush", map[string]any{"used": z.Orig})
	}
	var title string
	switch {
	case off:
		pl.step("zram", "zram_off", nil)
		title = "zram off"
	default:
		pl.step("zram", "zram_set", map[string]any{"mib": mib, "expr": expr, "algorithm": algo})
		title = fmt.Sprintf("zram %d MiB", mib)
		if c.Mode == "" {
			title = "zram"
		}
		if algo != "" {
			title += " " + algo
		}
	}
	pl.title = append(pl.title, title)
	pl.s.capture(&pl.snap, zramConf)
	pl.snap.Zram = &ZramSnap{Active: z.Active}
	chg := *c
	pl.acts = append(pl.acts, action{title: "zram", run: func(ctx context.Context, emit func(string)) error {
		return pl.s.applyZram(ctx, emit, chg, expr, algo, off)
	}})
}

// ---------------------------------------------------------------- swap file

func (pl *planner) planSwap(c *SwapChange) {
	sf := pl.sf
	size := c.SizeMiB
	if size != 0 && (size < SwapMinMiB || size > SwapMaxMiB) {
		pl.block("swap_range", map[string]any{"min": SwapMinMiB, "max": SwapMaxMiB})
		return
	}
	if !sf.Supported {
		pl.block("swap_unsupported", map[string]any{"fs": sf.FS, "reason": sf.Reason})
		return
	}
	cur := int(sf.Size / MiB)
	switch {
	case size == 0 && !sf.Exists:
		return
	case size != 0 && sf.Exists && cur == size && sf.Active:
		return
	}
	pl.swapChg = true
	switch {
	case size == 0:
		pl.step("swapfile", "swap_remove", map[string]any{"path": sf.Path, "from": cur})
		pl.title = append(pl.title, "swap file removed")
	case !sf.Exists:
		pl.step("swapfile", "swap_create", map[string]any{"path": sf.Path, "to": size})
		pl.title = append(pl.title, fmt.Sprintf("swap file %d MiB", size))
	default:
		pl.step("swapfile", "swap_resize", map[string]any{"path": sf.Path, "from": cur, "to": size})
		pl.title = append(pl.title, fmt.Sprintf("swap file %d MiB", size))
	}
	if size > 0 {
		need := uint64(size) * MiB
		if sf.Free < need+sf.Reserve {
			pl.block("swap_no_space", map[string]any{"need": need, "free": sf.Free, "reserve": sf.Reserve})
		}
	}
	if sf.Exists && sf.Active {
		var others uint64
		for _, d := range pl.swaps {
			if d.Name != sf.Path && d.Kind != "zram" && d.Size > d.Used {
				others += d.Size - d.Used
			}
		}
		pl.swapUse = sf.Used
		if sf.Used+roomReserveMiB*MiB > pl.ram.Available+others {
			pl.block("swap_in_use", map[string]any{"used": sf.Used, "available": pl.ram.Available, "others": others})
		}
		if sf.Used > 0 {
			pl.warn("swap_busy", map[string]any{"used": sf.Used})
		}
	}
	pl.snap.Swap = &SwapSnap{SizeMiB: cur}
	if !sf.Exists {
		pl.snap.Swap.SizeMiB = 0
	}
	pl.acts = append(pl.acts, action{title: "swap file", run: func(ctx context.Context, emit func(string)) error {
		return pl.s.applySwap(ctx, emit, size, true)
	}})
}

// Err makes a refused plan an error for the caller.
func (p Plan) Err() error {
	if len(p.Blockers) == 0 {
		return nil
	}
	b := p.Blockers[0]
	msg := b.Code
	if len(b.Args) > 0 {
		keys := make([]string, 0, len(b.Args))
		for k := range b.Args {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var kv []string
		for _, k := range keys {
			kv = append(kv, fmt.Sprintf("%s=%v", k, b.Args[k]))
		}
		msg += " (" + strings.Join(kv, ", ") + ")"
	}
	return model.Errorf(model.KindInvalid, "refused: %s", msg)
}
