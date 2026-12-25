// Package sysinfo reads system metrics from /proc and /sys without any
// external command. All readers take a root directory so tests can use
// fixtures.
package sysinfo

import (
	"bufio"
	"bytes"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"nasportal/internal/linkspeed"
	"nasportal/internal/model"
)

// CPUTimes are the aggregated jiffies of the "cpu" line in /proc/stat.
type CPUTimes struct{ Busy, Total uint64 }

// ParseStat reads the aggregate cpu line.
func ParseStat(data []byte) CPUTimes {
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(line)
		if len(f) < 5 || f[0] != "cpu" {
			continue
		}
		var t CPUTimes
		for i, s := range f[1:] {
			v, _ := strconv.ParseUint(s, 10, 64)
			if i >= 8 { // guest and guest_nice are already part of user/nice
				break
			}
			t.Total += v
			if i != 3 && i != 4 { // idle, iowait
				t.Busy += v
			}
		}
		return t
	}
	return CPUTimes{}
}

// ParseMeminfo converts /proc/meminfo (kB) into bytes.
func ParseMeminfo(data []byte) model.Memory {
	kv := map[string]uint64{}
	for _, line := range strings.Split(string(data), "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		f := strings.Fields(v)
		if len(f) == 0 {
			continue
		}
		n, _ := strconv.ParseUint(f[0], 10, 64)
		kv[k] = n * 1024
	}
	m := model.Memory{Total: kv["MemTotal"], Available: kv["MemAvailable"], Buffers: kv["Buffers"],
		Cached: kv["Cached"] + kv["SReclaimable"], SwapTotal: kv["SwapTotal"]}
	if m.Total >= m.Available {
		m.Used = m.Total - m.Available
	}
	if kv["SwapTotal"] >= kv["SwapFree"] {
		m.SwapUsed = kv["SwapTotal"] - kv["SwapFree"]
	}
	return m
}

// NetCounters are cumulative byte counters per interface.
type NetCounters map[string][2]uint64

// ParseNetDev reads /proc/net/dev.
func ParseNetDev(data []byte) NetCounters {
	out := NetCounters{}
	for _, line := range strings.Split(string(data), "\n") {
		name, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		f := strings.Fields(rest)
		if len(f) < 9 {
			continue
		}
		rx, _ := strconv.ParseUint(f[0], 10, 64)
		tx, _ := strconv.ParseUint(f[8], 10, 64)
		out[strings.TrimSpace(name)] = [2]uint64{rx, tx}
	}
	return out
}

// ParseLoadavg reads the first three fields of /proc/loadavg.
func ParseLoadavg(data []byte) [3]float64 {
	var l [3]float64
	f := strings.Fields(string(data))
	for i := 0; i < 3 && i < len(f); i++ {
		l[i], _ = strconv.ParseFloat(f[i], 64)
	}
	return l
}

// ParseUptime returns seconds since boot.
func ParseUptime(data []byte) float64 {
	f := strings.Fields(string(data))
	if len(f) == 0 {
		return 0
	}
	v, _ := strconv.ParseFloat(f[0], 64)
	return v
}

// ParseOSRelease returns PRETTY_NAME.
func ParseOSRelease(data []byte) string {
	for _, line := range strings.Split(string(data), "\n") {
		if v, ok := strings.CutPrefix(line, "PRETTY_NAME="); ok {
			return strings.Trim(v, `"'`)
		}
	}
	return ""
}

// ParseCPUInfo returns the model name and number of logical CPUs.
func ParseCPUInfo(data []byte) (string, int) {
	name, n := "", 0
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}
		switch strings.TrimSpace(k) {
		case "processor":
			n++
		case "model name":
			if name == "" {
				name = strings.Join(strings.Fields(v), " ")
			}
		}
	}
	return name, n
}

// Reader samples the local system. It is safe for concurrent use.
type Reader struct {
	Root string   // "/" normally
	Hide []string // interface name prefixes to hide

	mu      sync.Mutex
	lastAt  time.Time
	lastCPU CPUTimes
	lastNet NetCounters
	cpu     float64
	rates   map[string]model.NetRate
	static  *staticInfo

	lastDisk   DiskCounters
	lastDiskAt time.Time
	hostname   func() (string, error)
}

type staticInfo struct {
	os, kernel, arch, cpu string
	cores                 int
}

func NewReader(root string, hide []string) *Reader {
	return &Reader{Root: root, Hide: hide, rates: map[string]model.NetRate{}, hostname: os.Hostname}
}

func (r *Reader) read(rel string) []byte {
	b, _ := os.ReadFile(filepath.Join(r.Root, rel))
	return b
}

func (r *Reader) hidden(name string) bool {
	for _, p := range r.Hide {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// Sample advances the CPU and network counters and returns a measurement.
func (r *Reader) Sample() model.Sample {
	now := time.Now()
	cpu := ParseStat(r.read("proc/stat"))
	netc := ParseNetDev(r.read("proc/net/dev"))
	mem := ParseMeminfo(r.read("proc/meminfo"))
	load := ParseLoadavg(r.read("proc/loadavg"))
	up := ParseUptime(r.read("proc/uptime"))

	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.lastAt.IsZero() {
		dt := now.Sub(r.lastAt).Seconds()
		if dTotal := cpu.Total - r.lastCPU.Total; cpu.Total > r.lastCPU.Total && dTotal > 0 {
			r.cpu = 100 * float64(cpu.Busy-r.lastCPU.Busy) / float64(dTotal)
		}
		rates := map[string]model.NetRate{}
		for name, c := range netc {
			if r.hidden(name) {
				continue
			}
			p, ok := r.lastNet[name]
			if !ok || dt <= 0 || c[0] < p[0] || c[1] < p[1] {
				continue // new interface or counter reset
			}
			rates[name] = model.NetRate{RX: float64(c[0]-p[0]) / dt, TX: float64(c[1]-p[1]) / dt}
		}
		r.rates = rates
	}
	r.lastAt, r.lastCPU, r.lastNet = now, cpu, netc
	net := make(map[string]model.NetRate, len(r.rates))
	for k, v := range r.rates {
		net[k] = v
	}
	return model.Sample{T: now.Unix(), CPU: round1(r.cpu), MemUsed: mem.Used, MemTotal: mem.Total,
		Load: load, Uptime: up, Net: net}
}

// Info returns static data plus the most recent measurement.
func (r *Reader) Info() model.SystemInfo {
	r.mu.Lock()
	if r.static == nil {
		s := &staticInfo{arch: runtime.GOARCH}
		s.os = ParseOSRelease(r.read("etc/os-release"))
		if s.os == "" {
			s.os = ParseOSRelease(r.read("usr/lib/os-release"))
		}
		s.cpu, s.cores = ParseCPUInfo(r.read("proc/cpuinfo"))
		s.kernel = strings.TrimSpace(string(r.read("proc/sys/kernel/osrelease")))
		r.static = s
	}
	st := *r.static
	cpu := r.cpu
	rates := r.rates
	counters := r.lastNet
	r.mu.Unlock()

	host, _ := r.hostname()
	up := ParseUptime(r.read("proc/uptime"))
	info := model.SystemInfo{
		Hostname: host, OS: st.os, Kernel: st.kernel, Arch: st.arch, CPUModel: st.cpu, Cores: st.cores,
		Uptime: up, BootTime: time.Now().Add(-time.Duration(up * float64(time.Second))).Unix(),
		Load: ParseLoadavg(r.read("proc/loadavg")), CPU: round1(cpu), Mem: ParseMeminfo(r.read("proc/meminfo")),
	}
	info.Interfaces = r.interfaces(counters, rates)
	return info
}

func (r *Reader) interfaces(counters NetCounters, rates map[string]model.NetRate) []model.Interface {
	var out []model.Interface
	ifs, _ := net.Interfaces()
	for _, ifc := range ifs {
		if r.hidden(ifc.Name) {
			continue
		}
		i := model.Interface{Name: ifc.Name, Up: ifc.Flags&net.FlagUp != 0, MAC: ifc.HardwareAddr.String()}
		if st := strings.TrimSpace(string(r.read("sys/class/net/" + ifc.Name + "/operstate"))); st != "" {
			i.Up = st == "up" || st == "unknown"
		}
		i.SpeedMbps = linkspeed.Mbps(r.Root, ifc.Name)
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			i.Addrs = append(i.Addrs, a.String())
		}
		if c, ok := counters[ifc.Name]; ok {
			i.RXBytes, i.TXBytes = c[0], c[1]
		}
		if rt, ok := rates[ifc.Name]; ok {
			i.RX, i.TX = rt.RX, rt.TX
		}
		out = append(out, i)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Name < out[b].Name })
	return out
}

func round1(v float64) float64 { return float64(int64(v*10+0.5)) / 10 }
