package collector

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"ananas-chronik/internal/store"
)

// Apps measures containers per compose project from the cgroups and a root helper
// table (no Docker socket). Series: app.<project>.cpu (%, 100 = one core), .mem (B,
// without file cache), .net_rx, .net_tx, .io_read, .io_write (B/s), summed per project.
type Apps struct {
	Root string
	// NamesFile: "<id> TAB <name> TAB <project>" (ananas-chronik-container.service, root)
	NamesFile string
	// NetFile: "<id> TAB <rx bytes> TAB <tx bytes>" of the container's network namespace,
	// written by the same helper every minute (this service cannot see /proc/<pid> of others)
	NetFile string
	// MaxApps bounds the number of series groups (0 = 64).
	MaxApps int

	before   map[string]appCounters // per container id
	lastSeen time.Time
}

type appCounters struct{ cpuUs, rx, tx, rd, wr uint64 }

type appSum struct {
	cpu, rx, tx, rd, wr float64
	mem                 uint64
	haveRate, haveNet   bool
}

var (
	projectRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	idRe      = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

func ioStat(path string) (rd, wr uint64) {
	for _, z := range strings.Split(read(path), "\n") {
		for _, f := range strings.Fields(z) {
			if v, ok := strings.CutPrefix(f, "rbytes="); ok {
				n, _ := strconv.ParseUint(v, 10, 64)
				rd += n
			} else if v, ok := strings.CutPrefix(f, "wbytes="); ok {
				n, _ := strconv.ParseUint(v, 10, 64)
				wr += n
			}
		}
	}
	return rd, wr
}

// Measure returns the values at the time now. Rates need two measurements;
// memory is written at once.
func (a *Apps) Measure(now time.Time) []store.Point {
	_, projects := ContainerTable(a.NamesFile)
	net := map[string][2]uint64{}
	for _, z := range strings.Split(read(a.NetFile), "\n") {
		f := strings.Split(z, "\t")
		if len(f) == 3 {
			rx, e1 := strconv.ParseUint(f[1], 10, 64)
			tx, e2 := strconv.ParseUint(f[2], 10, 64)
			if e1 == nil && e2 == nil {
				net[f[0]] = [2]uint64{rx, tx}
			}
		}
	}
	dt := now.Sub(a.lastSeen).Seconds()
	hasBefore := !a.lastSeen.IsZero() && dt > 0 && dt < 3600
	sums := map[string]*appSum{}
	cur := map[string]appCounters{}
	for id, project := range projects {
		if !idRe.MatchString(id) || !projectRe.MatchString(project) {
			continue
		}
		dir := a.Root + "/sys/fs/cgroup/system.slice/docker-" + id + ".scope"
		memCur, ok := readNumber(dir + "/memory.current")
		if !ok {
			continue // not running (or other cgroup driver)
		}
		e := sums[project]
		if e == nil {
			e = &appSum{}
			sums[project] = e
		}
		// without the reclaimable file cache, like docker stats
		e.mem += memCur - min(memCur, field(dir+"/memory.stat", "inactive_file"))
		c := appCounters{cpuUs: field(dir+"/cpu.stat", "usage_usec")}
		c.rd, c.wr = ioStat(dir + "/io.stat")
		if n, ok := net[id]; ok {
			c.rx, c.tx = n[0], n[1]
		}
		cur[id] = c
		if old, ok := a.before[id]; ok && hasBefore {
			if c.cpuUs >= old.cpuUs {
				e.cpu += float64(c.cpuUs-old.cpuUs) / (dt * 1e6) * 100
				e.haveRate = true
			}
			if c.rd >= old.rd && c.wr >= old.wr {
				e.rd += float64(c.rd-old.rd) / dt
				e.wr += float64(c.wr-old.wr) / dt
			}
			if _, ok := net[id]; ok && c.rx >= old.rx && c.tx >= old.tx {
				e.rx += float64(c.rx-old.rx) / dt
				e.tx += float64(c.tx-old.tx) / dt
				e.haveNet = true
			}
		}
	}
	a.before, a.lastSeen = cur, now

	names := make([]string, 0, len(sums))
	for n := range sums {
		names = append(names, n)
	}
	sort.Strings(names)
	limit := a.MaxApps
	if limit <= 0 {
		limit = 64
	}
	if len(names) > limit {
		names = names[:limit]
	}
	var out []store.Point
	add := func(series, unit string, v float64) {
		out = append(out, store.Point{Series: series, Unit: unit, T: now.Unix(), Value: v})
	}
	for _, n := range names {
		e := sums[n]
		p := "app." + n + "."
		add(p+"mem", "B", float64(e.mem))
		if e.haveRate {
			add(p+"cpu", "%", round(e.cpu))
			add(p+"io_read", "B/s", round(e.rd))
			add(p+"io_write", "B/s", round(e.wr))
		}
		if e.haveNet {
			add(p+"net_rx", "B/s", round(e.rx))
			add(p+"net_tx", "B/s", round(e.tx))
		}
	}
	return out
}
