// Package collector measures the machine and the services, from /proc and /sys only.
package collector

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"ananas-chronik/internal/store"
)

// System measures the machine. Rates need two measurements.
type System struct {
	// Root is put in front of /proc, /sys and the file systems (tests).
	Root string

	cpuSum, cpuEmpty uint64
	counter          map[string]uint64
	lastSeen         time.Time
}

func (s *System) p(path string) string { return s.Root + path }

func read(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func readNumber(path string) (uint64, bool) {
	n, err := strconv.ParseUint(read(path), 10, 64)
	return n, err == nil
}

var disksRe = regexp.MustCompile(`^(sd[a-z]+|vd[a-z]+|hd[a-z]+|nvme\d+n\d+|mmcblk\d+)$`)

// Measure returns the values at the time now.
func (s *System) Measure(now time.Time) []store.Point {
	var out []store.Point
	add := func(series, unit string, v float64) {
		out = append(out, store.Point{Series: series, Unit: unit, T: now.Unix(), Value: v})
	}
	dt := now.Sub(s.lastSeen).Seconds()
	hasBefore := !s.lastSeen.IsZero() && dt > 0 && dt < 3600
	new := map[string]uint64{}
	rate := func(series string, value uint64) {
		new[series] = value
		if old, ok := s.counter[series]; ok && hasBefore && value >= old {
			add(series, "B/s", float64(value-old)/dt)
		}
	}

	// CPU
	if z, _, ok := strings.Cut(read(s.p("/proc/stat")), "\n"); ok || z != "" {
		f := strings.Fields(z)
		if len(f) >= 6 && f[0] == "cpu" {
			var sum, empty uint64
			for i := 1; i < len(f) && i <= 8; i++ { // without guest
				n, _ := strconv.ParseUint(f[i], 10, 64)
				sum += n
				if i == 4 || i == 5 { // idle, iowait
					empty += n
				}
			}
			if s.cpuSum > 0 && sum > s.cpuSum {
				d := float64(sum - s.cpuSum)
				used := d - (float64(empty) - float64(s.cpuEmpty))
				add("sys.cpu", "%", round(min(max(used/d*100, 0), 100)))
			}
			s.cpuSum, s.cpuEmpty = sum, empty
		}
	}
	if f := strings.Fields(read(s.p("/proc/loadavg"))); len(f) > 0 {
		if v, err := strconv.ParseFloat(f[0], 64); err == nil {
			add("sys.load1", "", v)
		}
	}
	if m := Meminfo(s.p("/proc/meminfo")); m["MemTotal"] > 0 {
		add("sys.mem_used", "B", float64(m["MemTotal"]-min(m["MemAvailable"], m["MemTotal"])))
		add("sys.swap", "B", float64(m["SwapTotal"]-min(m["SwapFree"], m["SwapTotal"])))
	}

	// temperatures
	cpuT, disks := s.temperatures()
	if cpuT != 0 {
		add("sys.temp.cpu", "°C", cpuT)
	}
	for dev, t := range disks {
		add("sys.disk."+dev+".temp", "°C", t)
	}

	// network: real interfaces and WireGuard
	ifs, _ := os.ReadDir(s.p("/sys/class/net"))
	for _, e := range ifs {
		n := e.Name()
		basis := s.p("/sys/class/net/" + n)
		if _, err := os.Stat(basis + "/device"); err != nil && !strings.HasPrefix(n, "wg") {
			continue
		}
		for _, r := range []string{"rx", "tx"} {
			if v, ok := readNumber(basis + "/statistics/" + r + "_bytes"); ok {
				rate("net."+n+"."+r, v)
			}
		}
	}

	// disks
	blocks, _ := os.ReadDir(s.p("/sys/block"))
	for _, e := range blocks {
		n := e.Name()
		if !disksRe.MatchString(n) {
			continue
		}
		f := strings.Fields(read(s.p("/sys/block/" + n + "/stat")))
		if len(f) < 7 {
			continue
		}
		r, err1 := strconv.ParseUint(f[2], 10, 64)
		w, err2 := strconv.ParseUint(f[6], 10, 64)
		if err1 == nil && err2 == nil {
			rate("disk."+n+".read", r*512)
			rate("disk."+n+".write", w*512)
		}
	}

	// file systems
	var root syscall.Stat_t
	_ = syscall.Stat(s.p("/"), &root)
	for _, fs := range []struct{ name, path string }{{"root", "/"}, {"volume1", "/volume1"}} {
		var st syscall.Stat_t
		if syscall.Stat(s.p(fs.path), &st) != nil || (fs.name != "root" && st.Dev == root.Dev) {
			continue // not mounted
		}
		var v syscall.Statfs_t
		if syscall.Statfs(s.p(fs.path), &v) != nil || v.Blocks == 0 {
			continue
		}
		bs := float64(v.Bsize)
		add("fs."+fs.name+".used", "B", float64(uint64(v.Blocks)-uint64(v.Bfree))*bs)
		add("fs."+fs.name+".free", "B", float64(uint64(v.Bavail))*bs)
	}

	s.counter, s.lastSeen = new, now
	return out
}

func round(v float64) float64 { return float64(int64(v*100+0.5)) / 100 }

// Meminfo reads /proc/meminfo in bytes.
func Meminfo(path string) map[string]uint64 {
	m := map[string]uint64{}
	for _, z := range strings.Split(read(path), "\n") {
		f := strings.Fields(z)
		if len(f) >= 2 {
			n, _ := strconv.ParseUint(f[1], 10, 64)
			if len(f) == 3 {
				n *= 1024
			}
			m[strings.TrimSuffix(f[0], ":")] = n
		}
	}
	return m
}

func degree(path string) (float64, bool) {
	n, err := strconv.ParseInt(read(path), 10, 64)
	if err != nil || n <= 0 || n > 150000 {
		return 0, false
	}
	return float64(n/100) / 10, true
}

// temperatures returns the CPU temperature and that of the disks (drivetemp, nvme).
func (s *System) temperatures() (float64, map[string]float64) {
	disks := map[string]float64{}
	var cpu float64
	rank := 99
	hw, _ := filepath.Glob(s.p("/sys/class/hwmon/hwmon*"))
	for _, h := range hw {
		name := read(h + "/name")
		t, ok := degree(h + "/temp1_input")
		if !ok {
			continue
		}
		switch {
		case name == "drivetemp":
			if d, _ := filepath.Glob(h + "/device/block/*"); len(d) == 1 {
				disks[filepath.Base(d[0])] = t
			}
		case name == "nvme":
			if d, err := filepath.EvalSymlinks(h + "/device"); err == nil {
				disks[filepath.Base(d)] = t
			}
		default:
			r := 99
			switch {
			case name == "coretemp" || name == "k10temp" || name == "zenpower":
				r = 1
			case name == "cpu_thermal":
				r = 2
			case strings.HasSuffix(name, ".thermal") || strings.HasSuffix(name, "_thermal"):
				r = 3
			}
			if r < rank {
				cpu, rank = t, r
			}
		}
	}
	if rank == 99 {
		if t, ok := degree(s.p("/sys/class/thermal/thermal_zone0/temp")); ok {
			cpu = t
		}
	}
	return cpu, disks
}
