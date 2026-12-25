package collector

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"ananas-chronik/internal/store"
)

// Processes measures per systemd unit or container cgroup (cgroup v2).
type Processes struct {
	Root string
	// NamesFile: "<container-id> TAB <name>", written by root
	// (ananas-chronik-container.service).
	NamesFile string
	MinCPU    float64 // percent of the whole machine
	MinMem    uint64  // Byte
	MaxCount  int
	CPUs      int

	before   map[string]uint64
	lastSeen time.Time
}

type unit struct {
	name string
	cpu  float64
	mem  uint64
}

var (
	dockerRe  = regexp.MustCompile(`^docker-([0-9a-f]{64})\.scope$`)
	vmRe      = regexp.MustCompile(`^machine-qemu-\d+-(.+)\.scope$`)
	hexRe     = regexp.MustCompile(`\\x[0-9a-fA-F]{2}`)
	foreignRe = regexp.MustCompile(`[^A-Za-z0-9._@:+-]`)
)

// unitName makes a series name from the cgroup directory; "" = do not measure.
func UnitName(dir string, container map[string]string) string {
	if m := dockerRe.FindStringSubmatch(dir); m != nil {
		if n := container[m[1]]; n != "" {
			return foreignRe.ReplaceAllString(n, "_")
		}
		return "docker-" + m[1][:12]
	}
	n := hexRe.ReplaceAllStringFunc(dir, func(s string) string {
		c, _ := strconv.ParseUint(s[2:], 16, 8)
		return string(rune(c))
	})
	if m := vmRe.FindStringSubmatch(n); m != nil {
		n = "vm-" + m[1]
	}
	n = strings.TrimSuffix(strings.TrimSuffix(n, ".service"), ".scope")
	// short-lived units would create new series all the time
	if strings.HasPrefix(n, "run-") || n == "" {
		return ""
	}
	n = foreignRe.ReplaceAllString(n, "_")
	if len(n) > 100 {
		n = n[:100]
	}
	return n
}

func (p *Processes) containerNames() map[string]string {
	names, _ := ContainerTable(p.NamesFile)
	return names
}

// ContainerTable reads the file of the root helper: "<id> TAB <name> [TAB <compose project>]"
// per line (the two-column form is also accepted). It returns the name and the compose
// project ("" = not part of a project) per container id.
func ContainerTable(path string) (names, projects map[string]string) {
	names, projects = map[string]string{}, map[string]string{}
	for _, z := range strings.Split(read(path), "\n") {
		f := strings.Split(z, "\t")
		if len(f) < 2 || f[0] == "" {
			continue
		}
		names[f[0]] = f[1]
		if len(f) >= 3 && f[2] != "" {
			projects[f[0]] = f[2]
		}
	}
	return names, projects
}

func field(path, key string) uint64 {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	for _, z := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(z, key+" "); ok {
			n, _ := strconv.ParseUint(v, 10, 64)
			return n
		}
	}
	return 0
}

// Measure returns the values of the largest units.
func (p *Processes) Measure(now time.Time) []store.Point {
	cpus := p.CPUs
	if cpus <= 0 {
		cpus = runtime.NumCPU()
	}
	dt := now.Sub(p.lastSeen).Seconds()
	hasBefore := !p.lastSeen.IsZero() && dt > 0 && dt < 3600
	names := p.containerNames()
	new := map[string]uint64{}
	sum := map[string]*unit{}
	for _, slice := range []string{"system.slice", "machine.slice"} {
		basis := p.Root + "/sys/fs/cgroup/" + slice
		_ = filepath.WalkDir(basis, func(path string, d fs.DirEntry, err error) error {
			if err != nil || !d.IsDir() {
				return nil
			}
			n := d.Name()
			if !strings.HasSuffix(n, ".service") && !strings.HasSuffix(n, ".scope") {
				if strings.HasSuffix(n, ".slice") {
					return nil
				}
				return fs.SkipDir
			}
			name := UnitName(n, names)
			if name == "" {
				return fs.SkipDir
			}
			e := sum[name]
			if e == nil {
				e = &unit{name: name}
				sum[name] = e
			}
			mem, _ := readNumber(path + "/memory.current")
			// without the reclaimable file cache, like "docker stats"
			mem -= min(mem, field(path+"/memory.stat", "inactive_file"))
			e.mem += mem
			cpu := field(path+"/cpu.stat", "usage_usec")
			new[path] = cpu
			if old, ok := p.before[path]; ok && hasBefore && cpu >= old {
				e.cpu += float64(cpu-old) / (dt * 1e6 * float64(cpus)) * 100
			}
			return fs.SkipDir
		})
	}
	p.before, p.lastSeen = new, now
	if !hasBefore {
		return nil
	}

	all := make([]*unit, 0, len(sum))
	for _, e := range sum {
		all = append(all, e)
	}
	slices.SortFunc(all, func(a, b *unit) int { return strings.Compare(a.name, b.name) })
	choice := map[*unit]bool{}
	largest := func(value func(*unit) float64, threshold float64) {
		l := slices.Clone(all)
		slices.SortStableFunc(l, func(a, b *unit) int {
			switch {
			case value(a) > value(b):
				return -1
			case value(a) < value(b):
				return 1
			}
			return 0
		})
		for i, e := range l {
			if i >= p.MaxCount || value(e) < threshold || value(e) <= 0 {
				break
			}
			choice[e] = true
		}
	}
	largest(func(e *unit) float64 { return e.cpu }, p.MinCPU)
	largest(func(e *unit) float64 { return float64(e.mem) }, float64(p.MinMem))

	var out []store.Point
	for _, e := range all {
		if !choice[e] {
			continue
		}
		out = append(out,
			store.Point{Series: "proc." + e.name + ".cpu", Unit: "%", T: now.Unix(), Value: round(e.cpu)},
			store.Point{Series: "proc." + e.name + ".mem", Unit: "B", T: now.Unix(), Value: float64(e.mem)})
	}
	return out
}
