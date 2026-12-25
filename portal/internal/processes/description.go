package processes

import (
	"context"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"nasportal/internal/linkspeed"
	"nasportal/internal/model"
	"nasportal/internal/sysexec"
)

func linkMbps(root, n string) int { return linkspeed.Mbps(root, n) }

// ---- systemd unit descriptions (one `systemctl list-units` for all) ----

type unitsCache struct {
	m        map[string]string
	lastSeen time.Time
	missing  bool // a unit was asked for that is not known
}

func (c *unitsCache) laden(ctx context.Context, l *Reader) {
	alt := time.Since(c.lastSeen)
	if c.m != nil && alt < 10*time.Minute && !(c.missing && alt > 20*time.Second) {
		return
	}
	run := l.Units
	if run == nil {
		run = func(ctx context.Context) (string, error) {
			ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			out, _, err := sysexec.Stdout(ctx, "systemctl", "list-units", "--type=service", "--all", "--plain", "--no-legend", "--no-pager", "--full")
			return out, err
		}
	}
	out, err := run(ctx)
	c.lastSeen = time.Now()
	c.missing = false
	if err != nil && out == "" {
		if c.m == nil {
			c.m = map[string]string{}
		}
		return
	}
	m := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) >= 5 {
			m[f[0]] = strings.Join(f[4:], " ")
		}
	}
	c.m = m
}

// ---- package descriptions (dpkg, looked up once per program, in the background) ----

type packageInfo struct{ pkg, short string }

type packageCache struct {
	mu      sync.Mutex
	m       map[string]packageInfo
	running map[string]bool
	wait    chan string
	worker  sync.Once
}

func (c *packageCache) fetch(exe string) (packageInfo, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	i, ok := c.m[exe]
	return i, ok
}

func (l *Reader) packageAsk(exe string) {
	c := l.packages
	c.mu.Lock()
	if c.running == nil {
		c.running = map[string]bool{}
		c.wait = make(chan string, 64)
	}
	if c.running[exe] {
		c.mu.Unlock()
		return
	}
	c.running[exe] = true
	c.mu.Unlock()
	fn := l.Package
	if fn == nil {
		fn = dpkgLookup
	}
	c.worker.Do(func() {
		go func() {
			for e := range c.wait {
				p, k := fn(e)
				c.mu.Lock()
				c.m[e] = packageInfo{p, k}
				c.mu.Unlock()
			}
		}()
	})
	select {
	case c.wait <- exe:
	default:
		c.mu.Lock()
		delete(c.running, exe)
		c.mu.Unlock()
	}
}

// dpkgLookup finds the package of a file and its short description.
func dpkgLookup(exe string) (string, string) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	for _, p := range []string{exe, evalLink(exe)} {
		out, _, err := sysexec.Stdout(ctx, "dpkg-query", "-S", p)
		if err != nil || out == "" {
			continue
		}
		pkg, _, _ := strings.Cut(out, ":")
		pkg = strings.TrimSpace(pkg)
		if pkg == "" {
			continue
		}
		d, _, err := sysexec.Stdout(ctx, "dpkg-query", "-W", "-f=${binary:Summary}", pkg)
		if err != nil {
			return pkg, ""
		}
		return pkg, strings.TrimSpace(d)
	}
	return "", ""
}

func evalLink(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

// ---- classification of a process ----

type mapping struct {
	art string // docker, vm, user, unit, ""
	id  string // container id, VM name, uid, unit name
}

func entescape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) && s[i+1] == 'x' {
			if v, err := url.PathUnescape("%" + s[i+2:i+4]); err == nil {
				b.WriteString(v)
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func isHex(s string) bool {
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return s != ""
}

// ordneZu reads the cgroup of a process (v2: "0::/path", v1: several lines).
func orderZu(cg string) mapping {
	path := ""
	for _, line := range strings.Split(strings.TrimSpace(cg), "\n") {
		parts := strings.SplitN(line, ":", 3)
		if len(parts) == 3 && (parts[0] == "0" || parts[1] == "name=systemd" || path == "") {
			path = parts[2]
		}
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	for _, t := range parts {
		if strings.HasPrefix(t, "docker-") && strings.HasSuffix(t, ".scope") {
			id := strings.TrimSuffix(strings.TrimPrefix(t, "docker-"), ".scope")
			if len(id) > 12 {
				id = id[:12]
			}
			return mapping{"docker", id}
		}
	}
	for i, t := range parts {
		if t == "docker" && i+1 < len(parts) && len(parts[i+1]) >= 12 && isHex(parts[i+1][:12]) {
			return mapping{"docker", parts[i+1][:12]}
		}
		if strings.HasPrefix(t, "machine-qemu") {
			n := entescape(strings.TrimSuffix(t, ".scope"))
			n = strings.TrimPrefix(n, "machine-qemu-")
			if _, rest, ok := strings.Cut(n, "-"); ok {
				n = rest
			}
			return mapping{"vm", n}
		}
		if strings.HasPrefix(t, "libpod-") {
			return mapping{"docker", strings.TrimSuffix(strings.TrimPrefix(t, "libpod-"), ".scope")[:12]}
		}
	}
	if len(parts) > 1 && parts[0] == "user.slice" {
		uid := strings.TrimSuffix(strings.TrimPrefix(parts[1], "user-"), ".slice")
		return mapping{"user", uid}
	}
	for i := len(parts) - 1; i >= 0; i-- {
		if strings.HasSuffix(parts[i], ".service") {
			return mapping{"unit", parts[i]}
		}
	}
	return mapping{}
}

func find(unit, comm string) *KnownEntry {
	if unit != "" {
		if k, ok := indexKey["u:"+unit]; ok {
			return k
		}
	}
	return indexKey["c:"+comm]
}

var interpreter = map[string]bool{"python3": true, "python": true, "node": true, "bash": true, "sh": true, "perl": true, "ruby": true, "php": true}

// skript: the script or module an interpreter runs ("" if none).
func script(comm string, argv []string) string {
	if !interpreter[comm] && !strings.HasPrefix(comm, "python3.") {
		return ""
	}
	for i := 1; i < len(argv); i++ {
		a := argv[i]
		if a == "-m" && i+1 < len(argv) {
			return argv[i+1]
		}
		if strings.HasPrefix(a, "-") {
			continue
		}
		return path.Base(a)
	}
	return ""
}

func vmNameOffCommand(argv []string) string {
	for i, a := range argv {
		if a == "-name" && i+1 < len(argv) {
			for _, kv := range strings.Split(argv[i+1], ",") {
				if v, ok := strings.CutPrefix(kv, "guest="); ok {
					return v
				}
			}
			return argv[i+1]
		}
	}
	return ""
}

func (l *Reader) containerIndex() map[string]model.Container {
	m := map[string]model.Container{}
	if l.Container != nil {
		for _, c := range l.Container() {
			m[c.ID] = c
		}
	}
	return m
}

func (l *Reader) group(id, cat string, nd, ne, bd, be, icon string) {
	g := l.groups[id]
	if g != nil && g.nd == nd && g.ne == ne && g.bd == bd && g.be == be {
		return
	}
	l.gen++
	l.groups[id] = &groupEntry{gen: l.gen, cat: cat, nd: nd, ne: ne, bd: bd, be: be, icon: icon}
}

func (l *Reader) newEntry(p proc, boot int64) *entry {
	dir := filepath.Join(l.Proc, itoa(p.pid))
	cmdRaw, _ := os.ReadFile(filepath.Join(dir, "cmdline"))
	var argv []string
	if len(cmdRaw) > 0 {
		argv = strings.Split(strings.TrimRight(string(cmdRaw), "\x00"), "\x00")
	}
	command := strings.Join(argv, " ")
	if len(command) > 300 {
		command = command[:300] + "…"
	}
	uid := ""
	if st, err := os.ReadFile(filepath.Join(dir, "status")); err == nil {
		for _, line := range strings.Split(string(st), "\n") {
			if v, ok := strings.CutPrefix(line, "Uid:"); ok {
				if u := strings.Fields(v); len(u) > 0 {
					uid = u[0]
				}
				break
			}
		}
	}
	cgRaw, _ := os.ReadFile(filepath.Join(dir, "cgroup"))
	cg := strings.TrimSpace(string(cgRaw))
	z := orderZu(cg)
	kern := len(argv) == 0 && (p.ppid == 2 || p.pid == 2)
	e := &entry{start: p.start}
	e.st = Static{PID: p.pid, PPID: p.ppid, Comm: p.comm, Command: command, Start: boot + int64(float64(p.start)/hz), Kernel: kern}
	if uid != "" {
		e.st.User = l.userName(uid)
	}
	if i := strings.LastIndex(cg, "::"); i >= 0 {
		e.st.Cgroup = strings.TrimSpace(cg[i+2:])
	} else if i := strings.LastIndex(cg, ":"); i >= 0 {
		e.st.Cgroup = strings.TrimSpace(cg[i+1:])
	}
	if z.art == "unit" {
		e.st.Unit = z.id
	}
	ctrs := l.ctrIdx
	var ctr model.Container
	if z.art == "docker" {
		e.st.Container = z.id
		ctr = ctrs[z.id]
		e.st.CName, e.st.Image, e.st.Service = ctr.Name, ctr.Image, ctr.Service
	}
	switch {
	case kern:
		e.gid = "k:kernel"
		l.group(e.gid, "k", "Kernel-Threads", "Kernel threads", "Arbeitsfäden des Betriebssystems selbst. Sie sind Teil des Kernels, nicht eigene Programme.", "Worker threads of the operating system itself. They are part of the kernel, not programs of their own.", "cpu")
	case z.art == "docker":
		l.dockerGroup(e, ctr, z.id)
	case z.art == "vm":
		e.gid = "a:v:" + z.id
		bd, be := "Virtuelle Maschine unter libvirt/QEMU.", "Virtual machine under libvirt/QEMU."
		if t, ok := knownVMs[z.id]; ok {
			bd, be = t.DE, t.EN
		}
		l.group(e.gid, "a", "VM „"+z.id+"“", "VM “"+z.id+"”", bd, be, "vms")
	case z.art == "user":
		name := l.userName(z.id)
		e.gid = "u:" + name
		l.group(e.gid, "u", name, name, "Programme von "+name+" aus SSH- und Konsolensitzungen.", "Programs of "+name+" from SSH and console sessions.", "user")
	case z.art == "unit":
		e.gid = "s:" + z.id
		k := find(z.id, "")
		nd, ne, bd, be := beautify(z.id), beautify(z.id), l.units.m[z.id], l.units.m[z.id]
		if _, ok := l.units.m[z.id]; !ok {
			l.units.missing = true
		}
		if k != nil {
			nd, ne, bd, be = k.Name.DE, k.Name.EN, k.Desc.DE, k.Desc.EN
		}
		l.group(e.gid, "s", nd, ne, bd, be, "server")
	default:
		e.gid = "s:system"
		l.group(e.gid, "s", "Systembasis", "System core", "Prozesse ohne eigenen Dienst: der Systemstart und was er direkt hält.", "Processes without a service of their own: the init system and what it holds directly.", "server")
	}
	e.st.Group = e.gid
	l.describe(e, p, argv, z, ctr)
	l.gen++
	e.gen = l.gen
	return e
}

func itoa(i int) string { return strconv.Itoa(i) }

func (l *Reader) dockerGroup(e *entry, c model.Container, id string) {
	switch {
	case c.ID == "":
		e.gid = "a:c:?" + id
		l.group(e.gid, "a", "Container "+id, "Container "+id, "Ein Docker-Container, der nicht in der Liste steht.", "A Docker container that is not in the list.", "containers")
	case c.Project != "":
		e.gid = "a:c:" + c.Project
		nd, ne, bd, be := beautify(c.Project), beautify(c.Project), "Docker-Compose-Anwendung „"+c.Project+"“.", "Docker Compose application “"+c.Project+"”."
		if k, ok := knownProjects[strings.ToLower(c.Project)]; ok {
			nd, ne, bd, be = k.Name.DE, k.Name.EN, k.Desc.DE, k.Desc.EN
		}
		l.group(e.gid, "a", nd, ne, bd, be, "containers")
	default:
		e.gid = "a:c:" + c.Name
		nd, ne, bd, be := beautify(c.Name), beautify(c.Name), "Docker-Container mit dem Image "+c.Image+".", "Docker container with the image "+c.Image+"."
		if k := imageKnown(c.Image); k != nil {
			nd, ne, bd, be = k.Name.DE, k.Name.EN, k.Desc.DE, k.Desc.EN
		}
		l.group(e.gid, "a", nd, ne, bd, be, "containers")
	}
}

func imageKnown(img string) *KnownEntry {
	img = strings.ToLower(img)
	for i := range knownImages {
		if strings.Contains(img, knownImages[i].Keys[0]) {
			return &knownImages[i]
		}
	}
	return nil
}

// beschreiben picks name and description: curated table, systemd unit,
// container, kernel pattern, Debian package, program name.
func (l *Reader) describe(e *entry, p proc, argv []string, z mapping, c model.Container) {
	comm := p.comm
	set := func(nd, ne, bd, be, q string) { e.nd, e.ne, e.bd, e.be, e.st.Source = nd, ne, bd, be, q }
	if e.st.Kernel {
		if n, b, ok := kernelDescription(comm); ok {
			set(n.DE, n.EN, b.DE, b.EN, "t")
		} else {
			set(comm, comm, "Arbeitsfaden des Kernels.", "Worker thread of the kernel.", "t")
		}
		return
	}
	sk := script(comm, argv)
	switch {
	case strings.HasPrefix(comm, "qemu-system"):
		vm := z.id
		if z.art != "vm" {
			vm = vmNameOffCommand(argv)
		}
		bd, be := qemuDesc.DE, qemuDesc.EN
		if t, ok := knownVMs[vm]; ok {
			bd, be = t.DE+" "+bd, t.EN+" "+be
		}
		if vm == "" {
			set("Virtuelle Maschine", "Virtual machine", bd, be, "k")
		} else {
			set("VM „"+vm+"“", "VM “"+vm+"”", bd, be, "k")
		}
		return
	case comm == "sshd" && strings.HasPrefix(e.st.Command, "sshd: "):
		rest := strings.TrimPrefix(e.st.Command, "sshd: ")
		set("SSH-Sitzung "+rest, "SSH session "+rest, "Eine angemeldete SSH-Verbindung (Kommandozeile oder Dateikopie).", "A signed-in SSH connection (command line or file copy).", "k")
		return
	case comm == "nasportal" && strings.Contains(e.st.Command, " helper"):
		k := indexKey["u:nasportal-helper.service"]
		set(k.Name.DE, k.Name.EN, k.Desc.DE, k.Desc.EN, "k")
		return
	}
	if comm == "systemd" && p.pid != 1 {
		set("Systemverwalter der Sitzung", "Session manager", "Der systemd-Prozess einer Benutzeranmeldung: startet und überwacht deren Hintergrunddienste.", "The systemd process of a user sign-in: starts and watches its background services.", "k")
		return
	}
	if k := find(e.st.Unit, comm); k != nil {
		nd, ne := k.Name.DE, k.Name.EN
		if sk != "" {
			nd, ne = nd+" · "+sk, ne+" · "+sk
		}
		bd, be := k.Desc.DE, k.Desc.EN
		set(nd, ne, bd, be, "k")
		if z.art == "docker" && c.Name != "" {
			e.bd += " Läuft im Container „" + c.Name + "“."
			e.be += " Runs in the container “" + c.Name + "”."
		}
		return
	}
	if z.art == "docker" {
		nd := comm
		if sk != "" {
			nd += " · " + sk
		}
		bd, be := "Prozess im Container „"+c.Name+"“ ("+c.Image+").", "Process in the container “"+c.Name+"” ("+c.Image+")."
		if c.ID == "" {
			bd, be = "Prozess in einem Docker-Container.", "Process in a Docker container."
		} else if k := imageKnown(c.Image); k != nil {
			bd, be = k.Desc.DE+" "+bd, k.Desc.EN+" "+be
		}
		set(nd, nd, bd, be, "c")
		return
	}
	if d := l.units.m[e.st.Unit]; d != "" {
		n := beautify(e.st.Unit)
		if comm != strings.TrimSuffix(e.st.Unit, ".service") && !strings.HasPrefix(e.st.Unit, comm) {
			n = comm
		}
		set(n, n, d, d, "u")
		return
	}
	exe := ""
	if len(argv) > 0 {
		exe = argv[0]
		if !filepath.IsAbs(exe) {
			exe, _ = exec.LookPath(filepath.Base(strings.Fields(exe + " ")[0]))
		}
	}
	set(comm, comm, "Programm „"+comm+"“.", "Program “"+comm+"”.", "n")
	if exe != "" {
		if pi, ok := l.packages.fetch(exe); ok && pi.pkg != "" {
			set(comm, comm, pi.short, pi.short, "p")
			if pi.short == "" {
				set(comm, comm, "Programm aus dem Paket „"+pi.pkg+"“.", "Program from the package “"+pi.pkg+"”.", "p")
			}
		} else if !ok {
			e.exe = exe
			l.packageAsk(exe)
		}
	}
}

// paketNachtragen applies a finished package lookup to an entry.
func (l *Reader) packageBackfill(e *entry) {
	pi, ok := l.packages.fetch(e.exe)
	if !ok {
		return
	}
	e.exe = ""
	if pi.pkg == "" {
		return
	}
	d := pi.short
	if d == "" {
		e.bd, e.be = "Programm aus dem Paket „"+pi.pkg+"“.", "Program from the package “"+pi.pkg+"”."
	} else {
		e.bd, e.be = d, d
	}
	e.st.Source = "p"
	l.gen++
	e.gen = l.gen
}
