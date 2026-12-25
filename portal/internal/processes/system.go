package processes

import (
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// System are the figures of the whole machine for the performance view.
type System struct {
	CPU       float64    `json:"cpu"` // percent of all cores
	Cores     []float64  `json:"cores"`
	MHz       []int      `json:"mhz,omitempty"`
	Load      [3]float64 `json:"load"`
	Runtime   float64    `json:"up"`
	Temps     []Temp     `json:"temp,omitempty"`
	Mem       Memory     `json:"mem"`
	Disks     []Platte   `json:"disks,omitempty"`
	Network   []Network  `json:"net,omitempty"`
	Processes int        `json:"np"`
	Threads   int        `json:"nt"`
	Container int        `json:"nc"`
	VMs       int        `json:"nv"`
}

type Temp struct {
	Name  string  `json:"n"`
	Value float64 `json:"v"`
}

// Speicher in KiB.
type Memory struct {
	Total     uint64 `json:"tot"`
	Free      uint64 `json:"free"`
	Available uint64 `json:"avail"`
	Puffer    uint64 `json:"buf"`
	Cache     uint64 `json:"cache"` // Cached + SReclaimable
	Shmem     uint64 `json:"shm"`
	SwapTotal uint64 `json:"st"`
	SwapFree  uint64 `json:"sf"`
}

type Platte struct {
	Name  string  `json:"n"`
	Model string  `json:"m,omitempty"`
	Size  uint64  `json:"gr,omitempty"` // bytes
	Read  float64 `json:"rd"`
	Write float64 `json:"wr"`
	Load  float64 `json:"u"` // percent busy
}

type Network struct {
	Name   string  `json:"n"`
	Art    string  `json:"kind"` // "eth" or "wg"
	RX     float64 `json:"rx"`
	TX     float64 `json:"tx"`
	Mbps   int     `json:"mbps,omitempty"`
	Active bool    `json:"up"`
}

type disksZ struct{ rd, wr, ticks uint64 }

var wholePlatte = regexp.MustCompile(`^(sd[a-z]+|nvme[0-9]+n[0-9]+|vd[a-z]+|mmcblk[0-9]+)$`)

func cpuTimes(b []byte) (total, idle uint64, cores [][2]uint64) {
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) < 5 || !strings.HasPrefix(f[0], "cpu") {
			continue
		}
		var g, i uint64
		for k, v := range f[1:] {
			n, _ := strconv.ParseUint(v, 10, 64)
			if k < 8 {
				g += n
			}
			if k == 3 || k == 4 {
				i += n
			}
		}
		if f[0] == "cpu" {
			total, idle = g, i
		} else {
			cores = append(cores, [2]uint64{g, i})
		}
	}
	return
}

func parseDisks(b []byte) map[string]disksZ {
	out := map[string]disksZ{}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) < 13 || !wholePlatte.MatchString(f[2]) {
			continue
		}
		rd, _ := strconv.ParseUint(f[5], 10, 64)
		wr, _ := strconv.ParseUint(f[9], 10, 64)
		tk, _ := strconv.ParseUint(f[12], 10, 64)
		out[f[2]] = disksZ{rd * 512, wr * 512, tk}
	}
	return out
}

func parseNetwork(b []byte) map[string][2]uint64 {
	out := map[string][2]uint64{}
	for _, line := range strings.Split(string(b), "\n") {
		n, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		f := strings.Fields(rest)
		if len(f) < 9 {
			continue
		}
		rx, _ := strconv.ParseUint(f[0], 10, 64)
		tx, _ := strconv.ParseUint(f[8], 10, 64)
		out[strings.TrimSpace(n)] = [2]uint64{rx, tx}
	}
	return out
}

func kib(m map[string]uint64, k string) uint64 { return m[k] }

func parseMem(b []byte) Memory {
	m := map[string]uint64{}
	for _, line := range strings.Split(string(b), "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		f := strings.Fields(v)
		if len(f) > 0 {
			m[k], _ = strconv.ParseUint(f[0], 10, 64)
		}
	}
	return Memory{Total: m["MemTotal"], Free: m["MemFree"], Available: m["MemAvailable"], Puffer: m["Buffers"],
		Cache: m["Cached"] + m["SReclaimable"], Shmem: m["Shmem"], SwapTotal: m["SwapTotal"], SwapFree: m["SwapFree"]}
}

func round(v float64, s int) float64 {
	p := math.Pow(10, float64(s))
	return math.Round(v*p) / p
}

type sensors struct {
	once sync.Once
	dat  []sensor
}
type sensor struct{ name, path string }

func (l *Reader) temperatures() []Temp {
	if l.sensors == nil {
		l.sensors = &sensors{}
	}
	l.sensors.once.Do(func() {
		seen := map[string]bool{}
		add := func(n, p string) {
			for seen[n] {
				n += "'"
			}
			seen[n] = true
			l.sensors.dat = append(l.sensors.dat, sensor{n, p})
		}
		hw, _ := filepath.Glob(filepath.Join(l.Sys, "class/hwmon/hwmon*"))
		for _, d := range hw {
			name := strings.TrimSpace(readStr(filepath.Join(d, "name")))
			ins, _ := filepath.Glob(filepath.Join(d, "temp*_input"))
			for _, in := range ins {
				lab := strings.TrimSpace(readStr(strings.TrimSuffix(in, "_input") + "_label"))
				n := name
				if lab != "" {
					n = name + " " + lab
				}
				add(n, in)
			}
		}
		if len(l.sensors.dat) == 0 {
			zs, _ := filepath.Glob(filepath.Join(l.Sys, "class/thermal/thermal_zone*"))
			for _, d := range zs {
				add(strings.TrimSpace(readStr(filepath.Join(d, "type"))), filepath.Join(d, "temp"))
			}
		}
		if len(l.sensors.dat) > 8 {
			l.sensors.dat = l.sensors.dat[:8]
		}
	})
	var out []Temp
	for _, s := range l.sensors.dat {
		v, err := strconv.ParseFloat(strings.TrimSpace(readStr(s.path)), 64)
		if err != nil || v <= 0 {
			continue
		}
		out = append(out, Temp{s.name, round(v/1000, 1)})
	}
	return out
}

func readStr(p string) string { b, _ := os.ReadFile(p); return string(b) }

func (l *Reader) systemValues(now, before *measurement, dt float64) System {
	var s System
	if d := float64(now.total - before.total); d > 0 {
		s.CPU = round(100*(1-float64(now.idle-before.idle)/d), 1)
	}
	for i, k := range now.cores {
		v := 0.0
		if i < len(before.cores) {
			if d := float64(k[0] - before.cores[i][0]); d > 0 {
				v = round(100*(1-float64(k[1]-before.cores[i][1])/d), 1)
			}
		}
		s.Cores = append(s.Cores, math.Max(0, v))
	}
	s.CPU = math.Max(0, s.CPU)
	for i := range now.cores {
		f, err := strconv.Atoi(strings.TrimSpace(readStr(filepath.Join(l.Sys, "devices/system/cpu", "cpu"+strconv.Itoa(i), "cpufreq/scaling_cur_freq"))))
		if err != nil {
			s.MHz = nil
			break
		}
		s.MHz = append(s.MHz, f/1000)
	}
	if f := strings.Fields(string(l.read("loadavg"))); len(f) >= 3 {
		for i := 0; i < 3; i++ {
			s.Load[i], _ = strconv.ParseFloat(f[i], 64)
		}
	}
	if f := strings.Fields(string(l.read("uptime"))); len(f) > 0 {
		s.Runtime, _ = strconv.ParseFloat(f[0], 64)
	}
	s.Mem = parseMem(l.read("meminfo"))
	s.Temps = l.temperatures()
	if l.static.disks == nil {
		l.static.disks = map[string]string{}
	}
	var names []string
	for n := range now.disks {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		c := now.disks[n]
		p := Platte{Name: n}
		if v, ok := before.disks[n]; ok && c.rd >= v.rd && c.wr >= v.wr {
			p.Read = round(float64(c.rd-v.rd)/dt, 0)
			p.Write = round(float64(c.wr-v.wr)/dt, 0)
			p.Load = math.Min(100, round(float64(c.ticks-v.ticks)/(dt*10), 1))
		}
		p.Model = strings.TrimSpace(readStr(filepath.Join(l.Sys, "block", n, "device/model")))
		if sz, err := strconv.ParseUint(strings.TrimSpace(readStr(filepath.Join(l.Sys, "block", n, "size"))), 10, 64); err == nil {
			p.Size = sz * 512
		}
		s.Disks = append(s.Disks, p)
	}
	root := "/"
	if l.Sys != "/sys" {
		root = filepath.Dir(l.Sys)
	}
	var nn []string
	for n := range now.network {
		nn = append(nn, n)
	}
	sort.Strings(nn)
	for _, n := range nn {
		art := ""
		if strings.HasPrefix(n, "wg") {
			art = "wg"
		} else if _, err := os.Stat(filepath.Join(l.Sys, "class/net", n, "device")); err == nil {
			art = "eth"
		}
		if art == "" {
			continue
		}
		c := now.network[n]
		x := Network{Name: n, Art: art}
		if v, ok := before.network[n]; ok && c[0] >= v[0] && c[1] >= v[1] {
			x.RX, x.TX = round(float64(c[0]-v[0])/dt, 0), round(float64(c[1]-v[1])/dt, 0)
		}
		st := strings.TrimSpace(readStr(filepath.Join(l.Sys, "class/net", n, "operstate")))
		x.Active = st == "up" || st == "unknown"
		x.Mbps = linkMbps(root, n)
		s.Network = append(s.Network, x)
	}
	return s
}
