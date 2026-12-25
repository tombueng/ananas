package power

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// RAPL reads the Intel energy counters below /sys/class/powercap/intel-rapl*. The counters
// are cumulative microjoules; power is the difference of two readings over the time between
// them. DRAM is not part of the package figure; core and uncore are. energy_uj is root-only.
type RAPL struct {
	Root string // "/" or a test directory

	zones []raplZone
	prev  map[string]uint64
	prevT time.Time
}

type raplZone struct {
	path string // directory
	kind string // package, core, uncore, dram
	max  uint64
}

// RAPLReading is the power of one window.
type RAPLReading struct {
	Valid                       bool
	Seconds                     float64
	Package, Core, Uncore, DRAM float64 // W
	Zones                       int
}

// Discover lists the zones. It returns an error if there is no RAPL at all
// (other CPU architectures, old kernels, virtual machines).
func (r *RAPL) Discover() error {
	base := filepath.Join(r.Root, "sys/class/powercap")
	dirs, _ := filepath.Glob(filepath.Join(base, "intel-rapl:*"))
	sort.Strings(dirs)
	r.zones = nil
	for _, d := range dirs {
		b, err := os.ReadFile(filepath.Join(d, "name"))
		if err != nil {
			continue
		}
		name := strings.TrimSpace(string(b))
		kind := ""
		switch {
		case strings.HasPrefix(name, "package"):
			kind = "package"
		case name == "core", name == "uncore", name == "dram":
			kind = name
		default:
			continue // psys, pp0/pp1 variants are not used
		}
		z := raplZone{path: d, kind: kind}
		if m, err := readUint(filepath.Join(d, "max_energy_range_uj")); err == nil {
			z.max = m
		}
		if _, err := os.Stat(filepath.Join(d, "energy_uj")); err != nil {
			continue
		}
		r.zones = append(r.zones, z)
	}
	if len(r.zones) == 0 {
		return fmt.Errorf("no RAPL zones below %s", base)
	}
	return nil
}

// Available reports whether Discover found zones.
func (r *RAPL) Available() bool { return len(r.zones) > 0 }

func readUint(path string) (uint64, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	return strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64)
}

// maxPlausibleWatts: a window that yields more per zone is a counter glitch.
const maxPlausibleWatts = 400.0

// Sample reads all counters and returns the power since the previous call.
// The first call (and a call after an error or a long pause) is not Valid.
func (r *RAPL) Sample(now time.Time) (RAPLReading, error) {
	cur := map[string]uint64{}
	for _, z := range r.zones {
		v, err := readUint(filepath.Join(z.path, "energy_uj"))
		if err != nil {
			r.prev = nil
			if os.IsPermission(err) {
				return RAPLReading{}, fmt.Errorf("RAPL counters are readable by root only (%s)", filepath.Base(z.path))
			}
			return RAPLReading{}, err
		}
		cur[z.path] = v
	}
	out := RAPLReading{Zones: len(r.zones)}
	if r.prev != nil {
		dt := now.Sub(r.prevT).Seconds()
		if dt >= 1 && dt <= 3600 {
			ok := true
			for _, z := range r.zones {
				a, b := r.prev[z.path], cur[z.path]
				var d uint64
				switch {
				case b >= a:
					d = b - a
				case z.max > 0 && a <= z.max:
					d = z.max - a + b // the counter wrapped
				default:
					ok = false
				}
				w := float64(d) / 1e6 / dt
				if w > maxPlausibleWatts {
					ok = false
				}
				switch z.kind {
				case "package":
					out.Package += w
				case "core":
					out.Core += w
				case "uncore":
					out.Uncore += w
				case "dram":
					out.DRAM += w
				}
			}
			if ok {
				out.Valid, out.Seconds = true, dt
			} else {
				out = RAPLReading{Zones: len(r.zones)}
			}
		}
	}
	r.prev, r.prevT = cur, now
	return out, nil
}
