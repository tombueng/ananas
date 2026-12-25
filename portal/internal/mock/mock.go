// Package mock simulates a NAS with Debian, Docker and libvirt so the
// portal can be demonstrated on any PC (`nasportal --mock`); it never touches
// the network or system files. Accounts: admin/admin (administrators),
// gast/gast (no admin group, login refused).
package mock

import (
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"nasportal/internal/guard"
	"strings"
	"sync"
	"time"

	"nasportal/internal/apps"
	"nasportal/internal/auth"
	"nasportal/internal/config"
	"nasportal/internal/docker"
	"nasportal/internal/hardware"
	"nasportal/internal/model"
	"nasportal/internal/vms"
	"nasportal/internal/webauthn"
)

const give = 1 << 30

type Source struct {
	chronikOnce sync.Once
	chronik     *chronikState
	started     int64 // start of the demo, for the simulated backup run

	cfg   config.Config
	files *mockFiles
	// tenants (tenants.go)
	tenantData tenantMock
	tenantUIDs []int
	// websites (hosting.go)
	hostingData hostingMock
	// snapshot change summaries (snapdiff.go)
	sdiff mockDiffState
	boot  time.Time

	mu         sync.Mutex
	rnd        *rand.Rand
	cpu        float64
	mem        float64
	rx, tx     float64
	rxTotal    float64
	txTotal    float64
	lastSample time.Time
	fanManual  int
	ledUntil   time.Time
	beepAt     time.Time
	containers []model.Container
	vms        []model.VM
	vmPending  map[string]time.Time
	vmSnaps    mockVMSnaps
	autoUpd    mockAutoUpdate
	quotaDemo  mockQuotas
	powerDemo  mockPower
	memDemo    mockMemory
	sftpMock   mockSFTP
	csMock     mockCloudSync
	logsDemo   mockLogs
	saMock     mockSA
	cbMock     mockClientBackup
	cloudMock  mockCloudBackup
	adminData  adminState
	v04Data    v04State
	gwOnce     sync.Once
	gwData     *gwDemo
	guardOnce  sync.Once
	guardData  *guard.Manager
	v042Data   v042State
	accessData accessState
	pkOnce     sync.Once
	pkSvc      *webauthn.Service
}

func New(cfg config.Config) *Source {
	s := &Source{cfg: cfg, started: time.Now().Unix(), boot: time.Now().Add(-(3*24*time.Hour + 7*time.Hour + 12*time.Minute)),
		rnd: rand.New(rand.NewPCG(uint64(time.Now().UnixNano()), 42)), cpu: 8, mem: 3.4 * give,
		rxTotal: 812 * give, txTotal: 233 * give, vmPending: map[string]time.Time{}}
	salt := auth.RandomToken(9)[:12]
	adminHash, _ := auth.HashSHA512("admin", salt)
	guestHash, _ := auth.HashSHA512("gast", salt)
	s.files = &mockFiles{extra: map[string]*mockLogin{}, base: auth.MapFiles{
		"shadow": []byte("root:!:20400:0:99999:7:::\nadmin:" + adminHash + ":20400:0:99999:7:::\ngast:" + guestHash + ":20400:0:99999:7:::\n"),
		"passwd": []byte("root:x:0:0:root:/root:/bin/bash\nadmin:x:1026:100::/home/admin:/bin/bash\ngast:x:1027:100::/home/gast:/usr/sbin/nologin\n"),
		"group":  []byte("root:x:0:\nusers:x:100:\nsudo:x:27:\nadministrators:x:101:admin\n"),
	}}
	s.containers = initialContainers(time.Now())
	s.vms = []model.VM{
		{Name: "homeassistant", UUID: "6b1f3c52-8f7e-4c2a-9d51-2f0c7e1a9b33", State: "running", VCPUs: 2,
			MemoryKiB: 4194304, MaxMemoryKiB: 4194304, Autostart: true, Persistent: true},
		{Name: "debian-test", UUID: "0c3e9a77-51b2-4f8e-a1d4-7b29c6e8f012", State: "shut off", VCPUs: 1,
			MemoryKiB: 1048576, MaxMemoryKiB: 1048576, Persistent: true},
	}
	if cfg.Tenants.Enabled {
		_, _ = s.tenantService() // creates the demo tenants and their accounts
	}
	return s
}

func (s *Source) Mock() bool                  { return true }
func (s *Source) Start(context.Context)       {}
func (s *Source) OMVAvailable() bool          { return true }
func (s *Source) uptime() float64             { return time.Since(s.boot).Seconds() }
func clamp(v, lo, hi float64) float64         { return math.Max(lo, math.Min(hi, v)) }
func (s *Source) noise(scale float64) float64 { return (s.rnd.Float64()*2 - 1) * scale }

func (s *Source) Sample(context.Context) model.Sample {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	dt := 2.0
	if !s.lastSample.IsZero() {
		dt = clamp(now.Sub(s.lastSample).Seconds(), 0.1, 30)
	}
	s.lastSample = now
	// CPU: calm baseline with occasional bursts (Immich thumbnails, Paperless OCR)
	target := 6.0
	if s.rnd.Float64() < 0.06 {
		target = 55 + s.rnd.Float64()*35
	}
	s.cpu = clamp(s.cpu+(target-s.cpu)*0.35+s.noise(3), 1, 99)
	s.mem = clamp(s.mem+s.noise(0.02*give), 3.0*give, 4.2*give)
	// network: idle chatter, sometimes a phone uploads photos
	rxT, txT := 40e3+s.rnd.Float64()*120e3, 20e3+s.rnd.Float64()*60e3
	if s.rnd.Float64() < 0.08 {
		rxT = 20e6 + s.rnd.Float64()*60e6
	}
	if s.rnd.Float64() < 0.04 {
		txT = 10e6 + s.rnd.Float64()*40e6
	}
	s.rx += (rxT - s.rx) * 0.5
	s.tx += (txT - s.tx) * 0.5
	s.rxTotal += s.rx * dt
	s.txTotal += s.tx * dt
	return model.Sample{T: now.Unix(), CPU: math.Round(s.cpu*10) / 10, MemUsed: uint64(s.mem), MemTotal: 10 * give,
		Load: [3]float64{round2(s.cpu / 50), round2(0.31 + s.cpu/200), 0.24}, Uptime: s.uptime(),
		Net: map[string]model.NetRate{"eth0": {RX: math.Round(s.rx), TX: math.Round(s.tx)}}}
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }

func (s *Source) Info(ctx context.Context) model.SystemInfo {
	s.mu.Lock()
	cpu, mem, rx, tx, rxT, txT := s.cpu, s.mem, s.rx, s.tx, s.rxTotal, s.txTotal
	s.mu.Unlock()
	up := s.uptime()
	return model.SystemInfo{
		Hostname: "nas1", OS: "Debian GNU/Linux 13 (trixie)", Kernel: "6.12.57+deb13-amd64", Arch: "amd64",
		CPUModel: "Intel(R) Celeron(R) CPU J3355 @ 2.00GHz", Cores: 2, Uptime: up, BootTime: s.boot.Unix(),
		Load: [3]float64{round2(cpu / 50), round2(0.31 + cpu/200), 0.24}, CPU: math.Round(cpu*10) / 10,
		Mem: model.Memory{Total: 10 * give, Used: uint64(mem), Available: uint64(10*give - mem), Buffers: 210 << 20,
			Cached: uint64(41 * give / 10), SwapTotal: 2 * give, SwapUsed: 12 << 20},
		Interfaces: []model.Interface{{Name: "eth0", Up: true, SpeedMbps: 1000, MAC: "00:11:32:aa:bb:cc",
			Addrs:   []string{"192.168.1.52/24", "fe80::211:32ff:feaa:bbcc/64"},
			RXBytes: uint64(rxT), TXBytes: uint64(txT), RX: rx, TX: tx},
			{Name: "eth1", Up: false, MAC: "00:11:32:aa:bb:cd"}},
	}
}

func (s *Source) Hardware(context.Context) model.Hardware {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	cpuT := round1(38.5 + s.cpu/12 + s.noise(0.4))
	diskT := round1(33 + s.noise(0.3))
	fan := 20
	if cpuT > 44 {
		fan = 25
	}
	mode := "auto"
	if s.fanManual > 0 {
		fan, mode = s.fanManual, "manuell"
	}
	bay1 := "green"
	if s.rnd.Float64() < 0.3 {
		bay1 = "dark" // flickers on disk activity
	}
	bays := map[string]string{"1": bay1, "2": "off"}
	if now.Before(s.ledUntil) {
		step := int(time.Until(s.ledUntil)/(400*time.Millisecond)) % 4
		seq := []string{"green", "orange", "green", "orange"}
		bays = map[string]string{"1": seq[step], "2": seq[(step+1)%4]}
	}
	st := &model.HWState{Time: now.Unix() - int64(now.Unix()%10), CPUTemp: &cpuT,
		DiskTemps: map[string]float64{"ata1": diskT}, FanPercent: &fan, FanMode: mode,
		Bays: bays, Disks: map[string]string{"ata1": "sda"}, Status: "ok"}
	return model.Hardware{Available: true, Model: s.cfg.Hardware.Model, Age: float64(now.Unix() - st.Time),
		FanManual: s.fanManual > 0, State: st}
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }

func (s *Source) HardwareCommand(_ context.Context, line string) error {
	line, err := hardware.ParseLine(line)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case line == "auto":
		s.fanManual = 0
	case strings.HasPrefix(line, "fan "):
		fmt.Sscanf(line, "fan %d", &s.fanManual)
	case line == "led-test":
		s.ledUntil = time.Now().Add(4 * time.Second)
	case line == "beep":
		s.beepAt = time.Now()
	}
	return nil
}

func (s *Source) Storage(ctx context.Context) model.Storage {
	selfTest := s.smartSelfTest()
	scrub, _ := s.ScrubStatus(ctx, "/srv/dev-disk-by-uuid-7d1e4f2a-data")
	hw := s.Hardware(ctx)
	temp := hw.State.DiskTemps["ata1"]
	passed := true
	wear := 3
	poh := int64(8421) + int64(s.uptime()/3600)
	return model.Storage{
		Filesystems: []model.Filesystem{
			{Mount: "/", Device: "/dev/mapper/system", FSType: "ext4", Size: 64 * give, Used: uint64(98 * give / 10), Avail: uint64(51 * give)},
			{Mount: "/boot/efi", Device: "/dev/sda1", FSType: "vfat", Size: 512 << 20, Used: 6 << 20, Avail: 506 << 20},
			{Mount: "/srv/dev-disk-by-uuid-7d1e4f2a-data", Device: "/dev/mapper/data", FSType: "btrfs",
				Size: 3_930_000_000_000, Used: 1_331_000_000_000, Avail: 2_590_000_000_000,
				Btrfs: &model.Btrfs{DeviceSize: 3_930_000_000_000, Allocated: 1_410_000_000_000, Unallocated: 2_520_000_000_000,
					Used: 1_331_000_000_000, FreeEstimated: 2_595_000_000_000, DataRatio: 1, MetadataRatio: 2},
				Scrub: &scrub},
		},
		Disks: []model.Disk{{Name: "sda", Path: "/dev/sda", Model: "Samsung SSD 870 EVO 4TB", Serial: "S6BCNX0T812345K",
			Firmware: "SVT02B6Q", Size: 4_000_787_030_016, Bay: 1, Temp: &temp,
			SMART: &model.SMART{Available: true, Passed: &passed, PowerOnHours: poh, PowerCycles: 57,
				WearUsedPercent: &wear, Temp: &temp, Model: "Samsung SSD 870 EVO 4TB", Serial: "S6BCNX0T812345K",
				Firmware: "SVT02B6Q", Checked: time.Now().Unix(), SelfTest: selfTest}}},
	}
}

func (s *Source) Services(context.Context) ([]model.Service, error) {
	desc := map[string]string{
		"openmediavault-engined.service": "The OpenMediaVault engine daemon",
		"smbd.service":                   "Samba SMB Daemon",
		"nfs-server.service":             "NFS server and services",
		"ssh.service":                    "OpenBSD Secure Shell server",
		"docker.service":                 "Docker Application Container Engine",
		"libvirtd.service":               "libvirt legacy monolithic daemon",
		"cockpit.socket":                 "Cockpit Web Service Socket",
		"ds218plus-hw.service":           "DS218+ Hardware (LEDs, Lüfter, Tasten)",
		"unattended-upgrades.service":    "Unattended Upgrades Shutdown",
		"nasportal-helper.service":       "nasportal root helper",
	}
	var out []model.Service
	for i, u := range s.cfg.Services.Units {
		sv := model.Service{Unit: u, Description: desc[u], Load: "loaded", Active: "active", Sub: "running",
			Enabled: "enabled", MainPID: 600 + i*37, Memory: uint64(8+i*13) << 20, Since: s.boot.Add(time.Duration(20+i) * time.Second).Unix()}
		switch {
		case u == "nfs-server.service":
			sv.Active, sv.Sub, sv.Enabled, sv.MainPID, sv.Memory, sv.Since = "inactive", "dead", "disabled", 0, 0, 0
		case strings.HasSuffix(u, ".socket"):
			sv.Sub, sv.MainPID = "listening", 0
		case u == "unattended-upgrades.service":
			sv.Sub = "running"
		}
		if sv.Description == "" {
			sv.Description = u
		}
		out = append(out, sv)
	}
	return out, nil
}

func initialContainers(now time.Time) []model.Container {
	ago := func(d time.Duration) int64 { return now.Add(-d).Unix() }
	c := func(name, image, project, service, status string, created time.Duration, ports ...string) model.Container {
		ct := model.Container{ID: fmt.Sprintf("%012x", uint64(len(name))*0x9e3779b97f4a+uint64(created/time.Hour)),
			Name: name, Image: image, State: "running", Status: status, Created: ago(created),
			Project: project, Service: service, Ports: ports}
		if ct.Ports == nil {
			ct.Ports = []string{}
		}
		if strings.Contains(status, "(healthy)") {
			ct.Health = "healthy"
		}
		if strings.HasPrefix(status, "Exited") {
			ct.State = "exited"
		}
		return ct
	}
	d := 24 * time.Hour
	return []model.Container{
		c("dockge", "louislam/dockge:1", "dockge", "dockge", "Up 3 days", 40*d, "5002→5001/tcp"),
		c("immich_machine_learning", "ghcr.io/immich-app/immich-machine-learning:release", "immich", "immich-machine-learning", "Up 3 days (healthy)", 6*d),
		c("immich_postgres", "ghcr.io/immich-app/postgres:14-vectorchord0.4.3", "immich", "database", "Up 3 days (healthy)", 6*d),
		c("immich_redis", "docker.io/valkey/valkey:8-bookworm", "immich", "redis", "Up 3 days (healthy)", 6*d),
		c("immich_server", "ghcr.io/immich-app/immich-server:release", "immich", "immich-server", "Up 3 days (healthy)", 6*d, "2283→2283/tcp"),
		c("kopia", "kopia/kopia:latest", "kopia", "kopia", "Exited (0) 2 days ago", 12*d),
		c("opencloud", "opencloudeu/opencloud-rolling:latest", "opencloud", "opencloud", "Up 3 days", 9*d, "9200→9200/tcp"),
		c("paperless-ai", "clusterzx/paperless-ai:latest", "paperless", "paperless-ai", "Up 3 days", 30*d, "3000→3000/tcp"),
		c("paperless-broker-1", "docker.io/library/redis:7", "paperless", "broker", "Up 3 days", 90*d),
		c("paperless-db-1", "docker.io/library/postgres:16", "paperless", "db", "Up 3 days", 90*d),
		c("paperless-webserver-1", "ghcr.io/paperless-ngx/paperless-ngx:latest", "paperless", "webserver", "Up 3 days (healthy)", 90*d, "8777→8000/tcp"),
		c("brotherscan", "ghcr.io/philippmundhenk/brotherscanner:latest", "", "", "Up 3 days", 120*d),
		c("teddycloud", "ghcr.io/toniebox-reverse-engineering/teddycloud:latest", "teddycloud", "teddycloud", "Up 3 days", 60*d),
	}
}

func (s *Source) Containers(context.Context) model.Containers {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]model.Container, len(s.containers))
	copy(out, s.containers)
	return model.Containers{Available: true, Containers: out}
}

func (s *Source) find(id string) int {
	for i, c := range s.containers {
		if c.ID == id || c.Name == id {
			return i
		}
	}
	return -1
}

func (s *Source) ContainerAction(_ context.Context, id, action string) error {
	if !docker.ValidID(id) {
		return model.Errorf(model.KindInvalid, "invalid container id")
	}
	if !docker.Actions[action] {
		return model.Errorf(model.KindInvalid, "unknown action %q", action)
	}
	time.Sleep(600 * time.Millisecond) // feel real
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.find(id)
	if i < 0 {
		return model.Errorf(model.KindNotFound, "docker: No such container: %s (HTTP 404)", id)
	}
	c := &s.containers[i]
	switch action {
	case "stop":
		c.State, c.Status, c.Health = "exited", "Exited (0) Less than a second ago", ""
	case "start", "restart":
		c.State, c.Status, c.Health = "running", "Up Less than a second", ""
	}
	return nil
}

func (s *Source) ContainerLogs(_ context.Context, id string, tail int) ([]string, error) {
	if !docker.ValidID(id) {
		return nil, model.Errorf(model.KindInvalid, "invalid container id")
	}
	s.mu.Lock()
	i := s.find(id)
	var name string
	if i >= 0 {
		name = s.containers[i].Name
	}
	s.mu.Unlock()
	if i < 0 {
		return nil, model.Errorf(model.KindNotFound, "docker: No such container: %s (HTTP 404)", id)
	}
	if tail < 1 || tail > 2000 {
		tail = 200
	}
	msgs := []string{
		"[INFO] Starting worker",
		"[INFO] Connected to database",
		"[INFO] GET /api/health 200 3ms",
		"[INFO] Scheduled job finished in 412ms",
		"[WARN] Slow request: GET /api/assets 1834ms",
		"[INFO] GET / 200 12ms",
	}
	switch {
	case strings.HasPrefix(name, "paperless"):
		msgs = append(msgs, "[INFO] [paperless.consumer] Consuming Scan_2026-11-27_0815.pdf", "[INFO] [paperless.tasks] Document 1843 created")
	case strings.HasPrefix(name, "immich"):
		msgs = append(msgs, "[Nest] LOG [MediaService] Generated thumbnail for asset 8d2c…", "[Nest] LOG [JobService] Queue thumbnailGeneration idle")
	case name == "teddycloud":
		msgs = append(msgs, "INFO |server_helpers.c:0412| Box 01:23:45:67:89:ab connected", "INFO |toniebox_state.c:0121| Tag 0x1f2e… placed")
	}
	n := tail
	if n > 60 {
		n = 60
	}
	start := time.Now().Add(-time.Duration(n) * 47 * time.Second)
	lines := make([]string, 0, n)
	for k := 0; k < n; k++ {
		t := start.Add(time.Duration(k) * 47 * time.Second).UTC().Format(time.RFC3339Nano)
		lines = append(lines, t+" "+msgs[(k*7+len(name))%len(msgs)])
	}
	return lines, nil
}

func (s *Source) VMs(context.Context) model.VMs {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.vms {
		if t, ok := s.vmPending[s.vms[i].Name]; ok && time.Now().After(t) {
			s.vms[i].State = "shut off"
			delete(s.vmPending, s.vms[i].Name)
		}
	}
	out := make([]model.VM, len(s.vms))
	copy(out, s.vms)
	return model.VMs{Available: true, VMs: out, CockpitURL: s.cfg.VMs.CockpitURL}
}

func (s *Source) VMAction(_ context.Context, name, action string) error {
	if !vms.ValidName(name) {
		return model.Errorf(model.KindInvalid, "invalid VM name")
	}
	if !vms.Actions[action] {
		return model.Errorf(model.KindInvalid, "unknown action %q", action)
	}
	time.Sleep(400 * time.Millisecond)
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.vms {
		vm := &s.vms[i]
		if vm.Name != name {
			continue
		}
		switch action {
		case "start":
			if vm.State == "running" {
				return model.Errorf(model.KindBusy, "error: Domain is already active")
			}
			vm.State = "running"
		case "shutdown":
			if vm.State != "running" {
				return model.Errorf(model.KindBusy, "error: domain is not running")
			}
			vm.State = "in shutdown"
			s.vmPending[name] = time.Now().Add(4 * time.Second)
			s.mockAutoSnapshot(name, action)
		case "reboot":
			if vm.State != "running" {
				return model.Errorf(model.KindBusy, "error: domain is not running")
			}
			s.mockAutoSnapshot(name, action)
		}
		return nil
	}
	return model.Errorf(model.KindNotFound, "error: failed to get domain '%s'", name)
}

func (s *Source) Updates(context.Context, bool) model.Updates {
	today := time.Now()
	run := time.Date(today.Year(), today.Month(), today.Day(), 6, 25, 1, 0, time.Local)
	if run.After(today) {
		run = run.Add(-24 * time.Hour)
	}
	ts := func(d time.Duration) string { return run.Add(d).Format("2006-01-02 15:04:05") + ",123" }
	return model.Updates{Available: true, Count: 3, Security: 2, CheckedAt: time.Now().Add(-11 * time.Minute).Unix(),
		Packages: []model.Package{
			{Name: "libssl3t64", From: "3.5.1-1", To: "3.5.1-1+deb13u1", Suite: "Debian-Security:13/stable-security", Security: true},
			{Name: "openssl", From: "3.5.1-1", To: "3.5.1-1+deb13u1", Suite: "Debian-Security:13/stable-security", Security: true},
			{Name: "tzdata", From: "2025b-4", To: "2025c-0+deb13u1", Suite: "Debian:13.3/stable"},
		},
		Unattended: &model.Unattended{LastRun: run.Unix(), Result: "installed", Lines: []string{
			ts(0) + " INFO Starting unattended upgrades script",
			ts(time.Second) + " INFO Allowed origins are: origin=Debian,codename=trixie,label=Debian-Security",
			ts(4*time.Second) + " INFO Packages that will be upgraded: libxml2 libxml2-utils",
			ts(41*time.Second) + " INFO All upgrades installed",
		}},
	}
}

func (s *Source) Apps(context.Context) []model.App {
	list := apps.FromConfig(s.cfg.Apps)
	for i := range list {
		h := &list[i].Health
		h.State, h.Code, h.LatencyMS, h.Checked = "up", 200, int64(3+s.rnd.IntN(40)), time.Now().Add(-20*time.Second).Unix()
		switch list[i].ID {
		case "teddycloud":
			h.State, h.Code, h.Error = "down", 0, "dial tcp 192.168.1.210:80: connect: no route to host"
		case "home-assistant", "openmediavault":
			h.Code = 302
		case "kopia":
			h.State, h.Code, h.Error = "down", 0, "dial tcp 127.0.0.1:51515: connect: connection refused"
		}
	}
	return list
}

func (s *Source) Authenticate(ctx context.Context, user, password string) (model.Account, error) {
	time.Sleep(150 * time.Millisecond)
	acc, err := auth.Authenticate(s.files, user, password)
	// like the root helper: one audit entry per attempt, never the password
	aerr := err
	if err == nil && !auth.InAnyGroup(acc.Groups, s.cfg.Auth.AdminGroups) {
		aerr = model.Errorf(model.KindDenied, "not in an admin group")
	}
	action := "login"
	if err == nil {
		acc.TOTP = s.totpStore().Enabled(acc.User)
		acc.Passkeys = s.cfg.Auth.Passkeys && s.passkeys().Store.Count(acc.User) > 0
		acc.Origin = s.accessRule(acc.User)
		if acc.TOTP && aerr == nil {
			action = "login.password"
		}
	}
	s.audit(ctx, action, map[string]any{"user": user}, aerr, "")
	return acc, err
}
