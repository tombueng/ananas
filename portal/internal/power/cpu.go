package power

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Group is one cgroup that is reported as a consumer.
type Group struct {
	ID    string
	Kind  string // docker, vm, service, user
	Name  string
	Group string // compose project
}

// CPUSampler reads the CPU time of the whole machine (/proc/stat) and of the
// cgroups of containers, VMs and services (cgroup v2 cpu.stat usage_usec), and
// returns rates between two calls.
type CPUSampler struct {
	Root string
	// Names maps a container id (64 hex or the short 12 hex) to its name and compose project.
	Names func() map[string][2]string

	prevT     time.Time
	prevBusy  uint64 // jiffies
	prevTotal uint64
	prevUsec  map[string]uint64
}

// CPUReading is the CPU use of one window. Percent values are "100 = one full CPU".
type CPUReading struct {
	Valid   bool
	Seconds float64
	CPUs    int
	BusyPct float64            // of all CPUs together, 0-100
	BusyCPU float64            // 100 = one CPU
	Groups  map[string]float64 // group id -> 100 = one CPU
	Meta    map[string]Group
	NetKBps float64
}

var (
	dockerScopeRe = regexp.MustCompile(`^docker-([0-9a-f]{64})\.scope$`)
	vmScopeRe     = regexp.MustCompile(`^machine-qemu\\x2d[0-9]+\\x2d(.+)\.scope$`)
	hexEscRe      = regexp.MustCompile(`\\x([0-9a-fA-F]{2})`)
	userSliceRe   = regexp.MustCompile(`^user-[0-9]+\.slice$`)
)

// readProcStat returns busy and total jiffies and the CPU count.
func readProcStat(root string) (busy, total uint64, cpus int, err error) {
	b, err := os.ReadFile(filepath.Join(root, "proc/stat"))
	if err != nil {
		return 0, 0, 0, err
	}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		if f[0] == "cpu" {
			var v [10]uint64
			for i := 0; i < len(v) && i+1 < len(f); i++ {
				v[i], _ = strconv.ParseUint(f[i+1], 10, 64)
			}
			// user nice system idle iowait irq softirq steal guest guest_nice (guest is already in user)
			idle := v[3] + v[4]
			total = v[0] + v[1] + v[2] + v[3] + v[4] + v[5] + v[6] + v[7]
			busy = total - idle
		} else if len(f[0]) > 3 && strings.HasPrefix(f[0], "cpu") {
			cpus++
		}
	}
	if total == 0 {
		return 0, 0, 0, fmt.Errorf("%s/proc/stat has no cpu line", root)
	}
	if cpus == 0 {
		cpus = 1
	}
	return busy, total, cpus, nil
}

func usageUsec(dir string) (uint64, bool) {
	b, err := os.ReadFile(filepath.Join(dir, "cpu.stat"))
	if err != nil {
		return 0, false
	}
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(l, "usage_usec "); ok {
			n, err := strconv.ParseUint(strings.TrimSpace(v), 10, 64)
			return n, err == nil
		}
	}
	return 0, false
}

func unescapeUnit(s string) string {
	return hexEscRe.ReplaceAllStringFunc(s, func(m string) string {
		c, _ := strconv.ParseUint(m[2:], 16, 8)
		return string(rune(c))
	})
}

// discover lists the groups with their cumulative CPU time.
func (c *CPUSampler) discover() (map[string]uint64, map[string]Group) {
	use := map[string]uint64{}
	meta := map[string]Group{}
	cg := filepath.Join(c.Root, "sys/fs/cgroup")
	var names map[string][2]string
	if c.Names != nil {
		names = c.Names()
	}
	add := func(g Group, dir string) {
		if v, ok := usageUsec(dir); ok {
			use[g.ID] = v
			meta[g.ID] = g
		}
	}
	if ents, err := os.ReadDir(filepath.Join(cg, "system.slice")); err == nil {
		for _, e := range ents {
			n := e.Name()
			dir := filepath.Join(cg, "system.slice", n)
			if m := dockerScopeRe.FindStringSubmatch(n); m != nil {
				name, project := "docker-"+m[1][:12], ""
				if v, ok := names[m[1]]; ok {
					name, project = v[0], v[1]
				} else if v, ok := names[m[1][:12]]; ok { // the Docker list carries the short id
					name, project = v[0], v[1]
				}
				add(Group{ID: "docker:" + name, Kind: "docker", Name: name, Group: project}, dir)
			} else if strings.HasSuffix(n, ".service") {
				add(Group{ID: "service:" + n, Kind: "service", Name: strings.TrimSuffix(n, ".service")}, dir)
			}
		}
	}
	if ents, err := os.ReadDir(filepath.Join(cg, "machine.slice")); err == nil {
		for _, e := range ents {
			if m := vmScopeRe.FindStringSubmatch(e.Name()); m != nil {
				name := unescapeUnit(m[1])
				add(Group{ID: "vm:" + name, Kind: "vm", Name: name}, filepath.Join(cg, "machine.slice", e.Name()))
			}
		}
	}
	if ents, err := os.ReadDir(filepath.Join(cg, "user.slice")); err == nil {
		for _, e := range ents {
			if userSliceRe.MatchString(e.Name()) {
				add(Group{ID: "user:" + e.Name(), Kind: "user", Name: e.Name()}, filepath.Join(cg, "user.slice", e.Name()))
			}
		}
	}
	return use, meta
}

// Sample reads everything and returns the rates since the previous call.
func (c *CPUSampler) Sample(now time.Time) (CPUReading, error) {
	busy, total, cpus, err := readProcStat(c.Root)
	if err != nil {
		return CPUReading{}, err
	}
	use, meta := c.discover()
	out := CPUReading{CPUs: cpus, Groups: map[string]float64{}, Meta: meta}
	if !c.prevT.IsZero() {
		dt := now.Sub(c.prevT).Seconds()
		if dt >= 1 && dt <= 3600 && total > c.prevTotal && busy >= c.prevBusy {
			out.Valid, out.Seconds = true, dt
			out.BusyPct = float64(busy-c.prevBusy) / float64(total-c.prevTotal) * 100
			out.BusyCPU = out.BusyPct / 100 * float64(cpus) * 100
			for id, u := range use {
				if p, ok := c.prevUsec[id]; ok && u >= p {
					out.Groups[id] = float64(u-p) / (dt * 1e6) * 100
				}
			}
		}
	}
	c.prevT, c.prevBusy, c.prevTotal, c.prevUsec = now, busy, total, use
	return out, nil
}

// NetRate sums the traffic of the given interfaces in KiB/s between calls.
type NetRate struct {
	Root  string
	prevT time.Time
	prev  uint64
}

// ReadNet returns the cumulative rx+tx bytes of the interfaces.
func ReadNet(root string, ifaces []string) uint64 {
	b, err := os.ReadFile(filepath.Join(root, "proc/net/dev"))
	if err != nil {
		return 0
	}
	want := map[string]bool{}
	for _, i := range ifaces {
		want[i] = true
	}
	var sum uint64
	for _, l := range strings.Split(string(b), "\n") {
		name, rest, ok := strings.Cut(l, ":")
		if !ok {
			continue
		}
		if !want[strings.TrimSpace(name)] {
			continue
		}
		f := strings.Fields(rest)
		if len(f) >= 9 {
			rx, _ := strconv.ParseUint(f[0], 10, 64)
			tx, _ := strconv.ParseUint(f[8], 10, 64)
			sum += rx + tx
		}
	}
	return sum
}

// KBps returns the rate since the previous call, -1 for the first.
func (n *NetRate) KBps(now time.Time, ifaces []string) float64 {
	cur := ReadNet(n.Root, ifaces)
	rate := -1.0
	if !n.prevT.IsZero() {
		if dt := now.Sub(n.prevT).Seconds(); dt >= 1 && cur >= n.prev {
			rate = float64(cur-n.prev) / 1024 / dt
		}
	}
	n.prevT, n.prev = now, cur
	return rate
}

// PhysicalPorts returns the interfaces that have a "device" link (real hardware).
func PhysicalPorts(root string) []string {
	ents, _ := os.ReadDir(filepath.Join(root, "sys/class/net"))
	var out []string
	for _, e := range ents {
		if _, err := os.Lstat(filepath.Join(root, "sys/class/net", e.Name(), "device")); err == nil {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out
}

// Attribute splits the SoC power over the groups: idleFloor is the part there without load,
// the dynamic rest goes to the groups by CPU time; what they do not explain (kernel
// threads, interrupts, short-lived processes) is "system".
func Attribute(r CPUReading, socWatts, idleFloor float64) []Consumer {
	if idleFloor > socWatts {
		idleFloor = socWatts
	}
	dyn := socWatts - idleFloor
	var named float64
	for _, v := range r.Groups {
		named += v
	}
	denom := r.BusyCPU
	if denom < named {
		denom = named
	}
	var out []Consumer
	add := func(c Consumer) {
		if socWatts > 0 {
			c.Share = c.Watts / socWatts * 100
		}
		out = append(out, c)
	}
	add(Consumer{ID: "idle", Kind: "idle", Name: "idle", Watts: idleFloor})
	if denom > 0 {
		for id, v := range r.Groups {
			g := r.Meta[id]
			add(Consumer{ID: id, Kind: g.Kind, Name: g.Name, Group: g.Group, CPUPercent: v, Watts: dyn * v / denom})
		}
		if rest := denom - named; rest > 0.01 {
			add(Consumer{ID: "system", Kind: "system", Name: "system", CPUPercent: rest, Watts: dyn * rest / denom})
		}
	} else if dyn > 0 {
		add(Consumer{ID: "system", Kind: "system", Name: "system", Watts: dyn})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Kind == "idle" || out[j].Kind == "idle" {
			return out[j].Kind == "idle" && out[i].Kind != "idle"
		}
		return out[i].Watts > out[j].Watts
	})
	return out
}
