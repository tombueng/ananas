package memory

import (
	"bufio"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

func (s *Service) root() string {
	if s.Root == "" {
		return "/"
	}
	return s.Root
}

// p returns the absolute path of a path relative to the root.
func (s *Service) p(rel string) string { return filepath.Join(s.root(), rel) }

func (s *Service) read(rel string) (string, bool) {
	b, err := os.ReadFile(s.p(rel))
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(b)), true
}

func (s *Service) exists(rel string) bool {
	_, err := os.Stat(s.p(rel))
	return err == nil
}

func (s *Service) readInt(rel string) (int64, bool) {
	v, ok := s.read(rel)
	if !ok {
		return 0, false
	}
	n, err := strconv.ParseInt(strings.Fields(v + " ")[0], 10, 64)
	return n, err == nil
}

func (s *Service) meminfo() RAM {
	var r RAM
	f, err := os.Open(s.p("proc/meminfo"))
	if err != nil {
		return r
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}
		fl := strings.Fields(v)
		if len(fl) == 0 {
			continue
		}
		n, _ := strconv.ParseUint(fl[0], 10, 64)
		n *= 1024
		switch k {
		case "MemTotal":
			r.Total = n
		case "MemAvailable":
			r.Available = n
		case "MemFree":
			r.Free = n
		case "Cached":
			r.Cached = n
		case "Buffers":
			r.Buffers = n
		case "SwapTotal":
			r.SwapTotal = n
		case "SwapFree":
			r.SwapFree = n
		}
	}
	return r
}

// swaps reads /proc/swaps.
func (s *Service) swaps() []SwapDev {
	b, err := os.ReadFile(s.p("proc/swaps"))
	if err != nil {
		return nil
	}
	var out []SwapDev
	for i, line := range strings.Split(string(b), "\n") {
		fl := strings.Fields(line)
		if i == 0 || len(fl) < 5 {
			continue
		}
		size, _ := strconv.ParseUint(fl[2], 10, 64)
		used, _ := strconv.ParseUint(fl[3], 10, 64)
		prio, _ := strconv.Atoi(fl[4])
		kind := "partition"
		switch {
		case strings.HasPrefix(fl[0], "/dev/zram"):
			kind = "zram"
		case fl[1] == "file":
			kind = "file"
		}
		out = append(out, SwapDev{Name: fl[0], Kind: kind, Size: size * 1024, Used: used * 1024, Priority: prio})
	}
	return out
}

var zramAlgoGuess = []string{"lzo-rle", "lzo", "lz4", "zstd"}
var algoRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,15}$`)

// iniValue returns key = value of a section of a small ini file ("" section = any).
func iniValue(content, section, key string) (string, bool) {
	cur := ""
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		if line[0] == '[' && strings.HasSuffix(line, "]") {
			cur = line[1 : len(line)-1]
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if ok && strings.TrimSpace(k) == key && (section == "" || section == cur) {
			return strings.TrimSpace(v), true
		}
	}
	return "", false
}

func (s *Service) zram(swaps []SwapDev, ram RAM) Zram {
	z := Zram{MaxMiB: ZramMaxMiB}
	if m := int(ram.Total / MiB); m < z.MaxMiB && m > 0 {
		z.MaxMiB = m
	}
	conf, ok := s.read(zramConf)
	z.ConfigExists = ok
	if ok {
		z.ConfigSize, _ = iniValue(conf, "zram0", "zram-size")
		z.ConfigAlgorithm, _ = iniValue(conf, "zram0", "compression-algorithm")
		if n, err := strconv.Atoi(z.ConfigSize); err == nil {
			z.ConfigMiB = n
		}
	}
	z.Supported = ok || s.exists("usr/lib/systemd/system-generators/zram-generator") || s.exists("usr/lib/systemd/zram-generator")
	z.Present = s.exists("sys/block/zram0")
	for _, d := range swaps {
		if d.Kind == "zram" {
			z.Active = true
		}
	}
	if n, ok := s.readInt("sys/block/zram0/disksize"); ok {
		z.Disksize = uint64(n)
	}
	if mm, ok := s.read("sys/block/zram0/mm_stat"); ok {
		f := strings.Fields(mm)
		get := func(i int) uint64 {
			if i < len(f) {
				n, _ := strconv.ParseUint(f[i], 10, 64)
				return n
			}
			return 0
		}
		z.Orig, z.Compr, z.MemUsed = get(0), get(1), get(2)
		if z.Compr > 0 {
			z.Ratio = float64(z.Orig) / float64(z.Compr)
		}
	}
	if a, ok := s.read("sys/block/zram0/comp_algorithm"); ok {
		for _, w := range strings.Fields(a) {
			if strings.HasPrefix(w, "[") && strings.HasSuffix(w, "]") {
				w = w[1 : len(w)-1]
				z.Algorithm = w
			}
			if algoRe.MatchString(w) {
				z.Algorithms = append(z.Algorithms, w)
			}
		}
		z.AlgorithmsKnown = len(z.Algorithms) > 0
	}
	if !z.AlgorithmsKnown {
		z.Algorithms = append([]string{}, zramAlgoGuess...)
	}
	return z
}

// ---------------------------------------------------------------- swap file

// fsType asks findmnt which file system holds path ("" when unknown).
func (s *Service) fsType(ctx context.Context, path string) string {
	out, err := s.Run(ctx, "", "findmnt", "-no", "FSTYPE", "-T", path)
	if err != nil {
		return ""
	}
	f := strings.Fields(out)
	if len(f) == 0 {
		return ""
	}
	return f[0]
}

// swapLayout returns the folder to create and the file path (absolute inside the root).
func swapLayout(fs string) (dir, file string) {
	if fs == "btrfs" {
		return "swap", "swap/swapfile"
	}
	return "", "swapfile"
}

// reserve is the free space that must remain: 10 % of the file system, at most 5 GiB.
func reserve(total uint64) uint64 {
	r := total / 10
	if r > spaceReserve {
		r = spaceReserve
	}
	return r
}

func (s *Service) statfs(path string) (uint64, uint64, error) {
	if s.Statfs != nil {
		return s.Statfs(path)
	}
	return osStatfs(path)
}

func (s *Service) swapFile(ctx context.Context, swaps []SwapDev) SwapFile {
	sf := SwapFile{MinMiB: SwapMinMiB, MaxMiB: SwapMaxMiB, Priority: swapPriority}
	sf.FS = s.fsType(ctx, s.p("/"))
	dir, rel := swapLayout(sf.FS)
	sf.Path = "/" + rel
	switch sf.FS {
	case "btrfs", "ext4", "xfs":
		sf.Supported = true
	case "":
		sf.Reason = "fs_unknown"
	default:
		sf.Reason = "fs_unsupported"
	}
	abs := s.p(rel)
	if st, err := os.Stat(abs); err == nil && st.Mode().IsRegular() {
		sf.Exists, sf.Size = true, uint64(st.Size())
	}
	for _, d := range swaps {
		if d.Name == sf.Path {
			sf.Active, sf.Used, sf.Priority = true, d.Used, d.Priority
		}
	}
	if tab, ok := s.read(fstabFile); ok {
		sf.InFstab = fstabHas(tab, sf.Path)
	}
	probe := s.p(dir)
	if dir == "" || !s.exists(dir) {
		probe = s.p("/")
	}
	if free, total, err := s.statfs(probe); err == nil {
		sf.Free, sf.Total, sf.Reserve = free, total, reserve(total)
	}
	return sf
}

// ---------------------------------------------------------------- schedulers

var diskRe = regexp.MustCompile(`^(sd[a-z]+|nvme[0-9]+n[0-9]+|vd[a-z]+)$`)

func (s *Service) schedulers() []Scheduler {
	var out []Scheduler
	ents, _ := os.ReadDir(s.p("sys/block"))
	rules := s.parseRules()
	orig := s.loadOriginals()
	for _, e := range ents {
		n := e.Name()
		if !diskRe.MatchString(n) {
			continue
		}
		raw, ok := s.read("sys/block/" + n + "/queue/scheduler")
		if !ok {
			continue
		}
		sc := Scheduler{Device: n, Persisted: rules[n], Default: orig["sched:"+n]}
		for _, w := range strings.Fields(raw) {
			if strings.HasPrefix(w, "[") && strings.HasSuffix(w, "]") {
				w = w[1 : len(w)-1]
				sc.Current = w
			}
			sc.Options = append(sc.Options, w)
		}
		if r, ok := s.readInt("sys/block/" + n + "/queue/rotational"); ok && r == 1 {
			sc.Rotational = true
		}
		out = append(out, sc)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Device < out[j].Device })
	return out
}

// ---------------------------------------------------------------- processes

var (
	dockerIDRe = regexp.MustCompile(`(?:docker-|/docker/|libpod-)([0-9a-f]{64})`)
	unitRe     = regexp.MustCompile(`([A-Za-z0-9@:_.\\-]+\.service)`)
)

// topSwap lists the processes with the most pages in swap (VmSwap of /proc/<pid>/status).
func (s *Service) topSwap(n int) []SwapProc {
	ents, _ := os.ReadDir(s.p("proc"))
	var names map[string]string
	if s.Names != nil {
		names = s.Names()
	}
	var out []SwapProc
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		st, err := os.ReadFile(s.p("proc/" + e.Name() + "/status"))
		if err != nil {
			continue
		}
		p := SwapProc{PID: pid}
		for _, line := range strings.Split(string(st), "\n") {
			k, v, ok := strings.Cut(line, ":")
			if !ok {
				continue
			}
			switch k {
			case "Name":
				p.Name = strings.TrimSpace(v)
			case "VmSwap":
				if f := strings.Fields(v); len(f) > 0 {
					kb, _ := strconv.ParseUint(f[0], 10, 64)
					p.Swap = kb * 1024
				}
			}
		}
		if p.Swap == 0 {
			continue
		}
		if cg, err := os.ReadFile(s.p("proc/" + e.Name() + "/cgroup")); err == nil {
			if m := dockerIDRe.FindStringSubmatch(string(cg)); m != nil {
				p.Container = names[m[1]]
				if p.Container == "" {
					p.Container = names[m[1][:12]]
				}
				if p.Container == "" {
					p.Container = m[1][:12]
				}
			} else if m := unitRe.FindStringSubmatch(string(cg)); m != nil {
				p.Unit = m[1]
			}
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Swap != out[j].Swap {
			return out[i].Swap > out[j].Swap
		}
		return out[i].PID < out[j].PID
	})
	if len(out) > n {
		out = out[:n]
	}
	return out
}

// Status reads everything the page shows. It never changes anything.
func (s *Service) Status(ctx context.Context) Status {
	st := Status{Enabled: true}
	st.RAM = s.meminfo()
	st.Swaps = s.swaps()
	if st.Swaps == nil {
		st.Swaps = []SwapDev{}
	}
	st.Zram = s.zram(st.Swaps, st.RAM)
	st.SwapFile = s.swapFile(ctx, st.Swaps)
	st.Sysctl = s.sysctls(st.RAM)
	st.Schedulers = s.schedulers()
	if st.Schedulers == nil {
		st.Schedulers = []Scheduler{}
	}
	st.Top = s.topSwap(15)
	if st.Top == nil {
		st.Top = []SwapProc{}
	}
	if sn, ok := s.loadSnapshot(); ok {
		st.Revert = &RevertInfo{Title: sn.Title, Time: sn.Time, User: sn.User}
	}
	return st
}
