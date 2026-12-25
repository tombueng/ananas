package mock

import (
	"context"
	"math"
	"strings"
	"time"

	"nasportal/internal/model"
	"nasportal/internal/priv"
	"nasportal/internal/processes"
)

var _ priv.ProcessBackend = (*Source)(nil)

func (s *Source) ProcessSignal(_ context.Context, a priv.ProcessArgs) error {
	if a.Signal != "term" && a.Signal != "kill" {
		return model.Errorf(model.KindInvalid, "unknown signal %q", a.Signal)
	}
	if a.PID <= 1 || priv.ProtectedProcesses[a.Name] {
		return model.Errorf(model.KindDenied, "this process is protected")
	}
	return nil
}

// ProzessEinheit in the demo: checks the request, changes nothing.
func (s *Source) ProcessUnit(_ context.Context, a priv.ProcessArgs) error {
	return priv.CheckUnit(a)
}

// ProzessNice in the demo: checks the request, changes nothing.
func (s *Source) ProcessNice(_ context.Context, a priv.ProcessArgs) error {
	if a.Nice < -10 || a.Nice > 19 {
		return model.Errorf(model.KindInvalid, "priority must be between -10 and 19")
	}
	if a.PID <= 1 || priv.ProtectedProcesses[a.Name] {
		return model.Errorf(model.KindDenied, "this process is protected")
	}
	return nil
}

func (s *Source) ProcessIO(context.Context) (map[int]processes.ProcIO, error) { return nil, nil }

// ProzessDetail: believable open files and connections for the demo.
func (s *Source) ProcessDetail(_ context.Context, pid int) (processes.Detail, error) {
	for _, p := range demoProcesses {
		if p.pid != pid {
			continue
		}
		d := processes.Detail{PID: pid, Arguments: strings.Fields(p.cmd), Program: strings.Fields(p.cmd + " x")[0], Workdir: "/",
			Status: map[string]string{"VmRSS": "412 MB", "VmPeak": "1.1 GB", "VmSwap": "0 kB", "Threads": "9",
				"voluntary_ctxt_switches": "104233", "nonvoluntary_ctxt_switches": "5120"}, FilesTotal: 14}
		if p.kern {
			return d, nil
		}
		d.Files = []processes.File{{Fd: 0, Target: "/dev/null", Art: "file"}, {Fd: 1, Target: "socket:[48211]", Art: "socket"},
			{Fd: 3, Target: "/var/lib/" + p.comm + "/data.db", Art: "file"}, {Fd: 4, Target: "pipe:[48230]", Art: "pipe"},
			{Fd: 5, Target: "/var/log/" + p.comm + ".log", Art: "file"}, {Fd: 6, Target: "socket:[48240]", Art: "socket"}}
		d.Connections = []processes.Connection{{Proto: "tcp", Local: "0.0.0.0:" + itoaMock(p.port), State: "LISTEN"},
			{Proto: "tcp", Local: "192.168.1.52:" + itoaMock(p.port), Fern: "192.168.1.31:51822", State: "ESTABLISHED"}}
		if p.port == 0 {
			d.Connections = nil
		}
		return d, nil
	}
	return processes.Detail{}, model.Errorf(model.KindNotFound, "process %d is no longer running", pid)
}

func itoaMock(n int) string {
	if n == 0 {
		return "0"
	}
	s := ""
	for ; n > 0; n /= 10 {
		s = string(rune('0'+n%10)) + s
	}
	return s
}

type demoPercent struct {
	pid, ppid       int
	comm, cmd, user string
	unit, gid       string
	ctr, img, svc   string // container
	cpu, rssMB      float64
	threads         int
	rd, wr          float64 // KiB/s
	kern            bool
	port            int
	name, desc      processes.Text // overrides the curated table
}

var demoGroups = map[string]struct {
	cat, icon string
	n, b      processes.Text
}{
	"a:v:homeassistant": {"a", "vms", processes.Text{DE: "VM „homeassistant“", EN: "VM “homeassistant”"}, processes.Text{DE: "Home Assistant OS: die Hausautomation läuft als eigene virtuelle Maschine.", EN: "Home Assistant OS: the home automation runs as its own virtual machine."}},
	"a:c:immich":        {"a", "containers", processes.Text{DE: "Immich", EN: "Immich"}, processes.Text{DE: "Foto- und Videoarchiv mit Gesichtserkennung und App fürs Handy.", EN: "Photo and video archive with face recognition and a phone app."}},
	"a:c:paperless":     {"a", "containers", processes.Text{DE: "Paperless-ngx", EN: "Paperless-ngx"}, processes.Text{DE: "Dokumentenarchiv: scannt, erkennt Text und ordnet Papiere ein.", EN: "Document archive: scans, recognises text and files papers."}},
	"a:c:teddycloud":    {"a", "containers", processes.Text{DE: "teddyCloud", EN: "teddyCloud"}, processes.Text{DE: "Eigene Cloud für die Toniebox.", EN: "Own cloud for the Toniebox."}},
	"u:alice":           {"u", "user", processes.Text{DE: "alice", EN: "alice"}, processes.Text{DE: "Programme von alice aus SSH- und Konsolensitzungen.", EN: "Programs of alice from SSH and console sessions."}},
	"k:kernel":          {"k", "cpu", processes.Text{DE: "Kernel-Threads", EN: "Kernel threads"}, processes.Text{DE: "Arbeitsfäden des Betriebssystems selbst. Sie sind Teil des Kernels, nicht eigene Programme.", EN: "Worker threads of the operating system itself. They are part of the kernel, not programs of their own."}},
	"s:system":          {"s", "server", processes.Text{DE: "Systembasis", EN: "System core"}, processes.Text{DE: "Prozesse ohne eigenen Dienst: der Systemstart und was er direkt hält.", EN: "Processes without a service of their own: the init system and what it holds directly."}},
}

var demoProcesses = []demoPercent{
	{pid: 1, comm: "systemd", cmd: "/sbin/init", user: "root", gid: "s:system", cpu: 0.1, rssMB: 13, threads: 1},
	{pid: 2210, ppid: 1, comm: "qemu-system-x86", cmd: "/usr/bin/qemu-system-x86_64 -name guest=homeassistant,debug-threads=on -machine pc-q35-9.2,accel=kvm -m 4096 -smp 2", user: "libvirt-qemu", gid: "a:v:homeassistant", cpu: 6, rssMB: 2100, threads: 9, rd: 40, wr: 120},
	{pid: 812300, ppid: 1, comm: "containerd-shim", cmd: "/usr/bin/containerd-shim-runc-v2 -namespace moby -id 3f2a9c1b7d4e", user: "root", unit: "containerd.service", gid: "s:containerd.service", cpu: 0.05, rssMB: 12, threads: 11},
	{pid: 812345, ppid: 812300, comm: "immich", cmd: "node /usr/src/app/dist/main", user: "root", gid: "a:c:immich", ctr: "immich_server", img: "ghcr.io/immich-app/immich-server:release", svc: "immich-server", cpu: 14, rssMB: 820, threads: 23, rd: 800, wr: 300, port: 2283},
	{pid: 812400, ppid: 812300, comm: "python3", cmd: "python3 -m immich_ml", user: "root", gid: "a:c:immich", ctr: "immich_machine_learning", img: "ghcr.io/immich-app/immich-machine-learning:release", svc: "immich-machine-learning", cpu: 22, rssMB: 900, threads: 31, port: 3003},
	{pid: 812460, ppid: 812300, comm: "postgres", cmd: "postgres: immich immich 172.18.0.4(52344) idle", user: "999", gid: "a:c:immich", ctr: "immich_postgres", img: "tensorchord/pgvecto-rs:pg14", svc: "database", cpu: 1.2, rssMB: 310, threads: 1, rd: 60, wr: 900, port: 5432},
	{pid: 812470, ppid: 812300, comm: "redis-server", cmd: "redis-server *:6379", user: "999", gid: "a:c:immich", ctr: "immich_redis", img: "redis:7", svc: "redis", cpu: 0.2, rssMB: 18, threads: 4, wr: 4, port: 6379},
	{pid: 1700, ppid: 1, comm: "granian", cmd: "/usr/local/bin/python3 /usr/local/bin/granian --interface asginl paperless.asgi:application", user: "paperless", gid: "a:c:paperless", ctr: "paperless-webserver-1", img: "ghcr.io/paperless-ngx/paperless-ngx:latest", svc: "webserver", cpu: 0.8, rssMB: 540, threads: 6, port: 8000},
	{pid: 1702, ppid: 1700, comm: "celery", cmd: "/usr/local/bin/python3 -m celery worker --app paperless", user: "paperless", gid: "a:c:paperless", ctr: "paperless-webserver-1", img: "ghcr.io/paperless-ngx/paperless-ngx:latest", svc: "webserver", cpu: 1.5, rssMB: 380, threads: 1, rd: 20, wr: 40},
	{pid: 1710, ppid: 1, comm: "postgres", cmd: "postgres: paperless paperless 172.19.0.4(48122) idle", user: "999", gid: "a:c:paperless", ctr: "paperless-db-1", img: "postgres:16", svc: "db", cpu: 0.4, rssMB: 96, threads: 1, wr: 80, port: 5432},
	{pid: 1720, ppid: 1, comm: "redis-server", cmd: "redis-server *:6379", user: "100", gid: "a:c:paperless", ctr: "paperless-broker-1", img: "redis:7", svc: "broker", cpu: 0.1, rssMB: 12, threads: 4, port: 6379},
	{pid: 1730, ppid: 1, comm: "teddycloud", cmd: "/teddycloud/teddycloud --config /config", user: "root", gid: "a:c:teddycloud", ctr: "teddycloud", img: "ghcr.io/toniebox-reverse-engineering/teddycloud:latest", svc: "teddycloud", cpu: 0.2, rssMB: 34, threads: 7, port: 8443},
	{pid: 1544, ppid: 1, comm: "smbd", cmd: "/usr/sbin/smbd --foreground --no-process-group", user: "root", unit: "smbd.service", gid: "s:smbd.service", cpu: 1.2, rssMB: 38, threads: 1, rd: 3000, wr: 9000, port: 445},
	{pid: 1560, ppid: 1544, comm: "smbd-notifyd", cmd: "/usr/sbin/smbd --foreground --no-process-group", user: "root", unit: "smbd.service", gid: "s:smbd.service", cpu: 0.0, rssMB: 18, threads: 1},
	{pid: 1561, ppid: 1544, comm: "smbd-cleanupd", cmd: "/usr/sbin/smbd --foreground --no-process-group", user: "root", unit: "smbd.service", gid: "s:smbd.service", cpu: 0.0, rssMB: 17, threads: 1},
	{pid: 1590, ppid: 1, comm: "nmbd", cmd: "/usr/sbin/nmbd --foreground --no-process-group", user: "root", unit: "nmbd.service", gid: "s:nmbd.service", cpu: 0.0, rssMB: 11, threads: 1, port: 139},
	{pid: 1611, ppid: 1, comm: "nginx", cmd: "nginx: master process /usr/sbin/nginx -g daemon on; master_process on;", user: "root", unit: "nginx.service", gid: "s:nginx.service", cpu: 0.0, rssMB: 6, threads: 1, port: 443},
	{pid: 1612, ppid: 1611, comm: "nginx", cmd: "nginx: worker process", user: "www-data", unit: "nginx.service", gid: "s:nginx.service", cpu: 0.3, rssMB: 9, threads: 1},
	{pid: 1613, ppid: 1611, comm: "nginx", cmd: "nginx: worker process", user: "www-data", unit: "nginx.service", gid: "s:nginx.service", cpu: 0.2, rssMB: 9, threads: 1},
	{pid: 1620, ppid: 1, comm: "sshd", cmd: "sshd: /usr/sbin/sshd -D [listener] 0 of 10-100 startups", user: "root", unit: "ssh.service", gid: "s:ssh.service", cpu: 0.0, rssMB: 8, threads: 1, port: 22},
	{pid: 1630, ppid: 1, comm: "dockerd", cmd: "/usr/bin/dockerd -H fd:// --containerd=/run/containerd/containerd.sock", user: "root", unit: "docker.service", gid: "s:docker.service", cpu: 0.9, rssMB: 140, threads: 24, rd: 10, wr: 200},
	{pid: 1632, ppid: 1, comm: "containerd", cmd: "/usr/bin/containerd", user: "root", unit: "containerd.service", gid: "s:containerd.service", cpu: 0.4, rssMB: 75, threads: 20},
	{pid: 1640, ppid: 1, comm: "libvirtd", cmd: "/usr/sbin/libvirtd --timeout 120", user: "root", unit: "libvirtd.service", gid: "s:libvirtd.service", cpu: 0.1, rssMB: 28, threads: 19},
	{pid: 1641, ppid: 1, comm: "virtlogd", cmd: "/usr/sbin/virtlogd", user: "root", unit: "virtlogd.service", gid: "s:virtlogd.service", cpu: 0.0, rssMB: 6, threads: 2},
	{pid: 1650, ppid: 1, comm: "chronyd", cmd: "/usr/sbin/chronyd -F 1", user: "_chrony", unit: "chrony.service", gid: "s:chrony.service", cpu: 0.0, rssMB: 4, threads: 1, port: 323},
	{pid: 1660, ppid: 1, comm: "nasportal", cmd: "/usr/bin/nasportal --config /etc/nasportal/config.toml", user: "nasportal", unit: "nasportal.service", gid: "s:nasportal.service", cpu: 0.6, rssMB: 62, threads: 8, port: 5001},
	{pid: 1661, ppid: 1, comm: "nasportal", cmd: "/usr/bin/nasportal helper --config /etc/nasportal/config.toml", user: "root", unit: "nasportal-helper.service", gid: "s:nasportal-helper.service", cpu: 0.1, rssMB: 24, threads: 6},
	{pid: 1670, ppid: 1, comm: "nasmelder", cmd: "/usr/bin/nasmelder", user: "nasportal", unit: "nasmelder.service", gid: "s:nasmelder.service", cpu: 0.0, rssMB: 15, threads: 4},
	{pid: 1671, ppid: 1, comm: "ananas-chronik", cmd: "/usr/bin/ananas-chronik", user: "nasportal", unit: "ananas-chronik.service", gid: "s:ananas-chronik.service", cpu: 0.3, rssMB: 33, threads: 7, wr: 14},
	{pid: 1672, ppid: 1, comm: "ananas-appupdate", cmd: "/usr/bin/ananas-appupdate", user: "root", unit: "ananas-appupdate.service", gid: "s:ananas-appupdate.service", cpu: 0.0, rssMB: 12, threads: 3},
	{pid: 1680, ppid: 1, comm: "cockpit-ws", cmd: "/usr/lib/cockpit/cockpit-ws --no-tls", user: "cockpit-ws", unit: "cockpit.service", gid: "s:cockpit.service", cpu: 0.0, rssMB: 14, threads: 2, port: 9090},
	{pid: 1690, ppid: 1, comm: "cron", cmd: "/usr/sbin/cron -f", user: "root", unit: "cron.service", gid: "s:cron.service", cpu: 0.0, rssMB: 3, threads: 1},
	{pid: 480, ppid: 1, comm: "systemd-journal", cmd: "/usr/lib/systemd/systemd-journald", user: "root", unit: "systemd-journald.service", gid: "s:systemd-journald.service", cpu: 0.2, rssMB: 48, threads: 1, wr: 90},
	{pid: 510, ppid: 1, comm: "systemd-udevd", cmd: "/usr/lib/systemd/systemd-udevd", user: "root", unit: "systemd-udevd.service", gid: "s:systemd-udevd.service", cpu: 0.0, rssMB: 11, threads: 1},
	{pid: 1010, ppid: 1, comm: "systemd-logind", cmd: "/usr/lib/systemd/systemd-logind", user: "root", unit: "systemd-logind.service", gid: "s:systemd-logind.service", cpu: 0.0, rssMB: 7, threads: 1},
	{pid: 1020, ppid: 1, comm: "dbus-daemon", cmd: "/usr/bin/dbus-daemon --system --address=systemd: --nofork --nopidfile", user: "messagebus", unit: "dbus.service", gid: "s:dbus.service", cpu: 0.0, rssMB: 4, threads: 1},
	{pid: 1030, ppid: 1, comm: "avahi-daemon", cmd: "avahi-daemon: running [nas1.local]", user: "avahi", unit: "avahi-daemon.service", gid: "s:avahi-daemon.service", cpu: 0.0, rssMB: 4, threads: 1, port: 5353},
	{pid: 1040, ppid: 1, comm: "smartd", cmd: "/usr/sbin/smartd -n", user: "root", unit: "smartmontools.service", gid: "s:smartmontools.service", cpu: 0.0, rssMB: 4, threads: 1},
	{pid: 21000, ppid: 1620, comm: "sshd", cmd: "sshd: alice@pts/0", user: "alice", gid: "u:alice", cpu: 0.0, rssMB: 7, threads: 1},
	{pid: 21010, ppid: 21000, comm: "bash", cmd: "-bash", user: "alice", gid: "u:alice", cpu: 0.0, rssMB: 5, threads: 1},
	{pid: 21050, ppid: 21010, comm: "htop", cmd: "htop", user: "alice", gid: "u:alice", cpu: 0.4, rssMB: 6, threads: 1},
	{pid: 2, comm: "kthreadd", user: "root", gid: "k:kernel", cpu: 0, threads: 1, kern: true},
	{pid: 45, ppid: 2, comm: "kswapd0", user: "root", gid: "k:kernel", cpu: 0.05, threads: 1, kern: true},
	{pid: 61, ppid: 2, comm: "ksoftirqd/0", user: "root", gid: "k:kernel", cpu: 0.1, threads: 1, kern: true},
	{pid: 62, ppid: 2, comm: "ksoftirqd/1", user: "root", gid: "k:kernel", cpu: 0.1, threads: 1, kern: true},
	{pid: 230, ppid: 2, comm: "kworker/u8:2-events_unbound", user: "root", gid: "k:kernel", cpu: 0.3, threads: 1, kern: true, wr: 40},
	{pid: 231, ppid: 2, comm: "kworker/0:1H-kblockd", user: "root", gid: "k:kernel", cpu: 0.05, threads: 1, kern: true},
	{pid: 330, ppid: 2, comm: "btrfs-transaction", user: "root", gid: "k:kernel", cpu: 0.05, threads: 1, kern: true, wr: 20},
	{pid: 331, ppid: 2, comm: "btrfs-cleaner", user: "root", gid: "k:kernel", cpu: 0.0, threads: 1, kern: true},
	{pid: 2260, ppid: 2, comm: "vhost-2210", user: "root", gid: "k:kernel", cpu: 0.4, threads: 1, kern: true},
	{pid: 77, ppid: 2, comm: "irq/124-eth0", user: "root", gid: "k:kernel", cpu: 0.1, threads: 1, kern: true},
}

func wave(t float64, phase, period float64) float64 { return 0.5 + 0.5*math.Sin(t/period+phase) }

// ProzesseDemo builds a believable answer of the task manager.
func (s *Source) ProcessesDemo(lang string, gen uint64) processes.Response {
	now := time.Now()
	t := float64(now.UnixNano()) / 1e9
	start := now.Add(-79 * time.Hour).Unix()
	var a processes.Response
	a.At, a.Gen, a.IO = now.Unix(), 1, true
	var thr int64
	for _, p := range demoProcesses {
		ph := float64(p.pid % 17)
		f := 0.55 + 0.9*wave(t, ph, 4+ph/3)
		if p.cpu >= 8 {
			f = 0.4 + 1.2*wave(t, ph, 7)
		}
		cpu := int64(p.cpu * f / 2 * 100) // demo: 2 cores, share of the machine
		state := int64('S')
		if p.cpu > 5 && f > 1 {
			state = 'R'
		}
		if p.kern {
			state = 'I'
		}
		rss := int64(p.rssMB * 1024 * (1 + 0.02*math.Sin(t/30+ph)))
		a.P = append(a.P, []int64{int64(p.pid), cpu, rss, int64(p.threads), int64(p.rd * 1024 * f), int64(p.wr * 1024 * f), state, 0, int64(8 + p.pid%30)})
		thr += int64(p.threads)
		if gen >= 1 {
			continue
		}
		st := processes.Static{PID: p.pid, PPID: p.ppid, Comm: p.comm, Command: p.cmd, User: p.user, Start: start, Kernel: p.kern, Unit: p.unit,
			Group: p.gid, Source: "k"}
		var n, b processes.Text
		var ok bool
		switch {
		case p.kern:
			n, b, ok = processes.KernelText(p.comm)
			st.Source = "t"
		case strings.HasPrefix(p.comm, "qemu"):
			n = processes.Text{DE: "VM „homeassistant“", EN: "VM “homeassistant”"}
			b = processes.Text{DE: "Home Assistant OS: die Hausautomation läuft als eigene virtuelle Maschine. Die virtuelle Maschine selbst: Der Rechner im Rechner läuft als dieser eine Prozess. Sein Speicher und seine Rechenzeit gehören der VM.", EN: "Home Assistant OS: the home automation runs as its own virtual machine. The virtual machine itself: the computer inside the computer runs as this one process. Its memory and CPU time belong to the VM."}
			ok = true
		case p.comm == "sshd" && p.unit == "":
			n = processes.Text{DE: "SSH-Sitzung alice@pts/0", EN: "SSH session alice@pts/0"}
			b = processes.Text{DE: "Eine angemeldete SSH-Verbindung (Kommandozeile oder Dateikopie).", EN: "A signed-in SSH connection (command line or file copy)."}
			ok = true
		case p.comm == "nasportal" && strings.Contains(p.cmd, "helper"):
			n, b, ok = processes.LookupKnown("nasportal-helper.service", "")
		default:
			n, b, ok = processes.LookupKnown(p.unit, p.comm)
		}
		if !ok {
			n, b = processes.Text{DE: p.comm, EN: p.comm}, processes.Text{DE: "Programm „" + p.comm + "“.", EN: "Program “" + p.comm + "”."}
			st.Source = "n"
		}
		if p.ctr != "" {
			st.Container, st.CName, st.Image, st.Service = p.ctr[:min(12, len(p.ctr))], p.ctr, p.img, p.svc
			st.Cgroup = "/system.slice/docker-" + p.ctr + ".scope"
			b.DE += " Läuft im Container „" + p.ctr + "“."
			b.EN += " Runs in the container “" + p.ctr + "”."
		} else if p.unit != "" {
			st.Cgroup = "/system.slice/" + p.unit
		} else if p.gid == "u:alice" {
			st.Cgroup = "/user.slice/user-1000.slice/session-3.scope"
		} else if strings.HasPrefix(p.gid, "a:v") {
			st.Cgroup = "/machine.slice/machine-qemu\\x2d1\\x2dhomeassistant.scope/libvirt"
		}
		st.Name, st.Desc = n.Selection(lang), b.Selection(lang)
		a.Fresh = append(a.Fresh, st)
	}
	if gen < 1 {
		a.Groups = map[string]processes.GroupInfo{}
		for id, g := range demoGroups {
			a.Groups[id] = processes.GroupInfo{Cat: g.cat, Name: g.n.Selection(lang), Desc: g.b.Selection(lang), Icon: g.icon}
		}
		for _, p := range demoProcesses {
			if _, ok := demoGroups[p.gid]; ok || !strings.HasPrefix(p.gid, "s:") {
				continue
			}
			n, b, ok := processes.LookupKnown(p.unit, p.comm)
			if p.gid == "s:nasportal-helper.service" {
				n, b, ok = processes.LookupKnown("nasportal-helper.service", "")
			}
			if !ok {
				n, b = processes.Text{DE: p.comm, EN: p.comm}, processes.Text{}
			}
			a.Groups[p.gid] = processes.GroupInfo{Cat: "s", Name: n.Selection(lang), Desc: b.Selection(lang), Icon: "server"}
		}
	}
	// system
	var sum float64
	for _, z := range a.P {
		sum += float64(z[1]) / 100
	}
	c0 := math.Min(100, sum*1.4+4*wave(t, 1, 3))
	c1 := math.Min(100, sum*0.7+3*wave(t, 2, 5))
	var m processes.Memory
	m.Total = 10 * 1024 * 1024
	var rssSum uint64
	for _, z := range a.P {
		rssSum += uint64(z[2])
	}
	m.Puffer = 210 * 1024
	m.Cache = uint64(float64(2500*1024) * (1 + 0.03*math.Sin(t/60)))
	m.Shmem = 280 * 1024
	m.Free = m.Total - rssSum - m.Puffer - m.Cache - 500*1024
	m.Available = m.Free + m.Cache + m.Puffer - m.Shmem
	m.SwapTotal, m.SwapFree = 2*1024*1024, 2*1024*1024-96*1024
	a.Sys = processes.System{CPU: math.Round((c0+c1)*5) / 10, Cores: []float64{math.Round(c0*10) / 10, math.Round(c1*10) / 10},
		MHz: []int{1500 + int(700*wave(t, 0, 4)), 1500 + int(700*wave(t, 1, 5))}, Load: [3]float64{math.Round(sum/50*100) / 100, 0.84, 0.77},
		Runtime: s.uptime(), Mem: m, Processes: len(a.P), Threads: int(thr), Container: 7, VMs: 1,
		Temps:   []processes.Temp{{Name: "coretemp Package id 0", Value: math.Round(48 + 10*wave(t, 0, 20))}, {Name: "coretemp Core 0", Value: math.Round(47 + 9*wave(t, 1, 20))}, {Name: "coretemp Core 1", Value: math.Round(46 + 9*wave(t, 2, 20))}, {Name: "drivetemp sda", Value: 37}},
		Disks:   []processes.Platte{{Name: "sda", Model: "Samsung SSD 870 EVO 4TB", Size: 4000787030016, Read: 3e6 * wave(t, 0, 6) * wave(t, 1, 23), Write: 9e6 * wave(t, 2, 9) * wave(t, 0, 31), Load: math.Round(100*18*wave(t, 3, 6)) / 100}},
		Network: []processes.Network{{Name: "enp2s0", Art: "eth", RX: 2.4e6 * wave(t, 0, 7), TX: 9.5e6 * wave(t, 1, 11), Mbps: 1000, Active: true}, {Name: "wg0", Art: "wg", RX: 120e3 * wave(t, 0, 5), TX: 640e3 * wave(t, 2, 13), Active: true}}}
	return a
}

var _ = context.Background
