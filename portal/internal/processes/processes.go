// Package processes reads the process list and the system load from /proc for
// the task manager. Read-only and unprivileged; per-process I/O and open files
// come from the root helper (see ProcIO). Static data (names, groups) is sent
// once per generation ("gen"): the client receives only what is new.
package processes

import (
	"bufio"
	"bytes"
	"context"
	"os"
	"os/user"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"nasportal/internal/model"
)

// MinIntervall: the process table is read at most this often; faster
// requests (several windows, several users) get the same snapshot.
const MinInterval = 1800 * time.Millisecond

var (
	pageSize = uint64(os.Getpagesize())
	hz       = 100.0 // USER_HZ on Linux
)

// ProcIO is what only root may read per process.
type ProcIO struct {
	Read    uint64 `json:"r"` // read_bytes (really from disk)
	Written uint64 `json:"w"` // write_bytes
	Files   int    `json:"f"` // open file descriptors
}

// Statik is the unchanging description of a process.
type Static struct {
	PID       int    `json:"pid"`
	PPID      int    `json:"pp"`
	Comm      string `json:"n"`            // raw process name
	Command   string `json:"c,omitempty"`  // command line
	User      string `json:"u"`            // user
	Start     int64  `json:"s"`            // unix seconds
	Kernel    bool   `json:"k,omitempty"`  // kernel thread
	Unit      string `json:"e,omitempty"`  // systemd unit
	Container string `json:"ci,omitempty"` // Docker container id (12)
	Cgroup    string `json:"cg,omitempty"`
	Group     string `json:"g"`            // group id
	Name      string `json:"fn"`           // friendly name
	Desc      string `json:"desc"`         // description
	CName     string `json:"cn,omitempty"` // container name
	Image     string `json:"img,omitempty"`
	Service   string `json:"svc,omitempty"` // compose service
	Source    string `json:"q"`             // where the name comes from: k(urated) u(nit) c(ontainer) t(hread kernel) p(aket) n(ame)
}

// Gruppe describes a group of the tree.
type GroupInfo struct {
	Cat  string `json:"k"` // a, s, u, k
	Name string `json:"n"`
	Desc string `json:"desc,omitempty"`
	Icon string `json:"i,omitempty"`
}

// Antwort is what the API returns.
type Response struct {
	At     int64                `json:"t"`
	Gen    uint64               `json:"gen"`
	Sys    System               `json:"sys"`
	P      [][]int64            `json:"p"` // pid, cpu (1/100 %, share of the machine), rss KiB, threads, read B/s, write B/s, state, nice, files
	Fresh  []Static             `json:"new,omitempty"`
	Groups map[string]GroupInfo `json:"groups,omitempty"`
	IO     bool                 `json:"io"` // I/O and file counts are available
}

type entry struct {
	gen            uint64
	start          uint64
	st             Static
	nd, ne, bd, be string
	gid            string
	exe            string // waiting for a package lookup
}

type groupEntry struct {
	gen            uint64
	cat            string
	nd, ne, bd, be string
	icon           string
}

type proc struct {
	pid, ppid  int
	comm       string
	state      byte
	ticks      uint64
	threads    int
	rss        uint64
	start      uint64
	nice       int
	name, kern bool
}

type measurement struct {
	at      time.Time
	total   uint64
	cores   [][2]uint64 // total, idle per core
	idle    uint64
	pids    map[int]uint64
	io      map[int]ProcIO
	disks   map[string]disksZ
	network map[string][2]uint64
}

type snapshot struct {
	at  time.Time
	p   [][]int64
	sys System
	io  bool
}

// Leser holds the previous measurement for rates and the cached descriptions.
type Reader struct {
	Proc string // /proc (tests)
	Sys  string // /sys (tests)
	// Container delivers the Docker containers (cached by the caller).
	Container func() []model.Container
	// IOQuelle delivers per-process I/O when this process may not read it
	// itself (not root): asks the root helper.
	IOSource func(ctx context.Context) (map[int]ProcIO, error)
	// Einheiten delivers `systemctl list-units` output (tests, injection).
	Units func(ctx context.Context) (string, error)
	// Paket resolves the Debian package and short description of a program.
	Package func(exe string) (pkg, short string)

	mu       sync.Mutex
	before   *measurement
	snap     *snapshot
	gen      uint64
	user     map[string]string
	entr     map[int]*entry
	groups   map[string]*groupEntry
	units    *unitsCache
	packages *packageCache
	sensors  *sensors
	ctrIdx   map[string]model.Container
	static   struct {
		disks map[string]string
	}
}

func NewReader() *Reader {
	return &Reader{Proc: "/proc", Sys: "/sys", user: map[string]string{}, entr: map[int]*entry{},
		groups: map[string]*groupEntry{}, units: &unitsCache{}, packages: &packageCache{m: map[string]packageInfo{}}}
}

func (l *Reader) read(rel string) []byte {
	b, _ := os.ReadFile(filepath.Join(l.Proc, rel))
	return b
}

func (l *Reader) bootAt() int64 {
	f, err := os.Open(filepath.Join(l.Proc, "stat"))
	if err != nil {
		return 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if v, ok := strings.CutPrefix(sc.Text(), "btime "); ok {
			n, _ := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
			return n
		}
	}
	return 0
}

func (l *Reader) userName(uid string) string {
	if n, ok := l.user[uid]; ok {
		return n
	}
	n := uid
	if u, err := user.LookupId(uid); err == nil {
		n = u.Username
	}
	l.user[uid] = n
	return n
}

// LiesIO reads the I/O counters and the number of open files of all
// processes. Only root gets all of them; others get their own.
func LiesIO(procRoot string) map[int]ProcIO {
	out := map[int]ProcIO{}
	es, _ := os.ReadDir(procRoot)
	for _, e := range es {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		dir := filepath.Join(procRoot, e.Name())
		b, err := os.ReadFile(filepath.Join(dir, "io"))
		if err != nil {
			continue
		}
		var io ProcIO
		for _, line := range strings.Split(string(b), "\n") {
			if v, ok := strings.CutPrefix(line, "read_bytes: "); ok {
				io.Read, _ = strconv.ParseUint(strings.TrimSpace(v), 10, 64)
			} else if v, ok := strings.CutPrefix(line, "write_bytes: "); ok {
				io.Written, _ = strconv.ParseUint(strings.TrimSpace(v), 10, 64)
			}
		}
		if fds, err := os.ReadDir(filepath.Join(dir, "fd")); err == nil {
			io.Files = len(fds)
		}
		out[pid] = io
	}
	return out
}

// parseStat splits /proc/<pid>/stat (the name may contain spaces and ')').
func parseStat(stat []byte, pid int) (proc, bool) {
	a := bytes.IndexByte(stat, '(')
	z := bytes.LastIndexByte(stat, ')')
	if a < 0 || z < a {
		return proc{}, false
	}
	f := strings.Fields(string(stat[z+1:]))
	if len(f) < 22 {
		return proc{}, false
	}
	p := proc{pid: pid, comm: string(stat[a+1 : z])}
	if len(f[0]) > 0 {
		p.state = f[0][0]
	}
	p.ppid, _ = strconv.Atoi(f[1])
	ut, _ := strconv.ParseUint(f[11], 10, 64)
	st, _ := strconv.ParseUint(f[12], 10, 64)
	p.ticks = ut + st
	p.nice, _ = strconv.Atoi(f[16])
	p.threads, _ = strconv.Atoi(f[17])
	p.start, _ = strconv.ParseUint(f[19], 10, 64)
	rss, _ := strconv.ParseUint(f[21], 10, 64)
	p.rss = rss * pageSize
	return p, true
}

// messen reads the counters. With full=true also the process table.
func (l *Reader) measure(ctx context.Context) (*measurement, []proc) {
	m := &measurement{at: time.Now(), pids: map[int]uint64{}}
	m.total, m.idle, m.cores = cpuTimes(l.read("stat"))
	m.disks = parseDisks(l.read("diskstats"))
	m.network = parseNetwork(l.read("net/dev"))
	es, _ := os.ReadDir(l.Proc)
	list := make([]proc, 0, len(es))
	for _, e := range es {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		stat, err := os.ReadFile(filepath.Join(l.Proc, e.Name(), "stat"))
		if err != nil {
			continue
		}
		p, ok := parseStat(stat, pid)
		if !ok {
			continue
		}
		m.pids[pid] = p.ticks
		list = append(list, p)
	}
	if l.IOSource != nil && os.Geteuid() != 0 {
		if io, err := l.IOSource(ctx); err == nil {
			m.io = io
		}
	} else {
		m.io = LiesIO(l.Proc)
	}
	return m, list
}

// Lies returns the current state. lang is "de" or "en", gen the generation
// the client already knows (0 = everything).
func (l *Reader) Lies(ctx context.Context, lang string, gen uint64) Response {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.snap == nil || time.Since(l.snap.at) > MinInterval {
		l.update(ctx)
	}
	a := Response{At: l.snap.at.Unix(), Gen: l.gen, Sys: l.snap.sys, P: l.snap.p, IO: l.snap.io}
	for pid, e := range l.entr {
		_ = pid
		if e.gen > gen {
			s := e.st
			s.Name, s.Desc = e.nd, e.bd
			if lang == "en" {
				s.Name, s.Desc = e.ne, e.be
			}
			a.Fresh = append(a.Fresh, s)
		}
	}
	sort.Slice(a.Fresh, func(i, j int) bool { return a.Fresh[i].PID < a.Fresh[j].PID })
	for id, g := range l.groups {
		if g.gen > gen {
			if a.Groups == nil {
				a.Groups = map[string]GroupInfo{}
			}
			gi := GroupInfo{Cat: g.cat, Name: g.nd, Desc: g.bd, Icon: g.icon}
			if lang == "en" {
				gi.Name, gi.Desc = g.ne, g.be
			}
			a.Groups[id] = gi
		}
	}
	return a
}

func (l *Reader) update(ctx context.Context) {
	before := l.before
	if before == nil || time.Since(before.at) > 30*time.Second {
		before, _ = l.measure(ctx)
		select {
		case <-time.After(500 * time.Millisecond):
		case <-ctx.Done():
		}
	}
	now, list := l.measure(ctx)
	dt := now.at.Sub(before.at).Seconds()
	if dt <= 0 {
		dt = 1
	}
	dTotal := float64(now.total - before.total)
	boot := l.bootAt()
	l.ctrIdx = l.containerIndex()
	l.units.laden(ctx, l)

	lines := make([][]int64, 0, len(list))
	var threads int64
	seen := map[int]bool{}
	for _, p := range list {
		seen[p.pid] = true
		threads += int64(p.threads)
		e := l.entr[p.pid]
		if e == nil || e.start != p.start {
			e = l.newEntry(p, boot)
			l.entr[p.pid] = e
		} else if e.exe != "" {
			l.packageBackfill(e)
		}
		var cpu int64
		if a, ok := before.pids[p.pid]; ok && dTotal > 0 && p.ticks >= a {
			cpu = int64(float64(p.ticks-a) / dTotal * 10000)
		}
		var rd, wr int64
		var fds int64
		if io, ok := now.io[p.pid]; ok {
			fds = int64(io.Files)
			if v, ok := before.io[p.pid]; ok && io.Read >= v.Read && io.Written >= v.Written {
				rd = int64(float64(io.Read-v.Read) / dt)
				wr = int64(float64(io.Written-v.Written) / dt)
			}
		} else {
			fds = -1
		}
		lines = append(lines, []int64{int64(p.pid), cpu, int64(p.rss / 1024), int64(p.threads), rd, wr, int64(p.state), int64(p.nice), fds})
	}
	for pid := range l.entr {
		if !seen[pid] {
			delete(l.entr, pid)
		}
	}
	sys := l.systemValues(now, before, dt)
	sys.Processes = len(lines)
	sys.Threads = int(threads)
	sys.Container, sys.VMs = l.count()
	l.before = now
	l.snap = &snapshot{at: now.at, p: lines, sys: sys, io: len(now.io) > 0}
}

// zaehle counts running containers and VMs (by the groups of live processes).
func (l *Reader) count() (ctr, vms int) {
	c := map[string]bool{}
	v := map[string]bool{}
	for _, e := range l.entr {
		if e.st.Container != "" {
			c[e.st.Container] = true
		}
		if strings.HasPrefix(e.gid, "a:v:") {
			v[e.gid] = true
		}
	}
	return len(c), len(v)
}
