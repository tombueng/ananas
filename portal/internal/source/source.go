// Package source defines what the HTTP layer needs and implements it for
// the real system (Live). The mock package implements the same interface.
package source

import (
	"context"
	"log"
	"os"
	"strings"
	"sync"
	"time"

	"nasportal/internal/apps"
	"nasportal/internal/assistants"
	"nasportal/internal/config"
	"nasportal/internal/hardware"
	"nasportal/internal/imageupdate"
	"nasportal/internal/journal"
	"nasportal/internal/melder"
	"nasportal/internal/model"
	"nasportal/internal/network"
	"nasportal/internal/omv"
	"nasportal/internal/priv"
	"nasportal/internal/samba"
	"nasportal/internal/services"
	"nasportal/internal/snapshots"
	"nasportal/internal/storage"
	"nasportal/internal/sysinfo"
	"nasportal/internal/ups"
)

// Source provides all data and actions.
type Source interface {
	Mock() bool
	Start(ctx context.Context)
	Sample(ctx context.Context) model.Sample
	Info(ctx context.Context) model.SystemInfo
	Hardware(ctx context.Context) model.Hardware
	HardwareCommand(ctx context.Context, line string) error
	Storage(ctx context.Context) model.Storage
	Services(ctx context.Context) ([]model.Service, error)
	Containers(ctx context.Context) model.Containers
	ContainerAction(ctx context.Context, id, action string) error
	ContainerLogs(ctx context.Context, id string, tail int) ([]string, error)
	VMs(ctx context.Context) model.VMs
	VMAction(ctx context.Context, name, action string) error
	Updates(ctx context.Context, refresh bool) model.Updates
	Apps(ctx context.Context) []model.App
	Authenticate(ctx context.Context, user, password string) (model.Account, error)
	OMVAvailable() bool
	Shares(ctx context.Context) model.Shares
	Snapshots(ctx context.Context) model.Snapshots
	Network(ctx context.Context) model.Network
	LogUnits() []string
	Logs(ctx context.Context, unit string, lines int) ([]model.LogLine, error)

	// HistoryExtra returns additional history series: disk throughput
	// ("disk.sda.read"/"disk.sda.write" in B/s) and, with withFS, the used
	// bytes per file system ("fs./volume1").
	HistoryExtra(ctx context.Context, withFS bool) map[string]float64

	V04
	V041
	V042
	ChronikSource
	UPS(ctx context.Context) model.UPS

	// administration; the context carries the acting user (priv.WithActor)
	priv.AdminBackend
	RebootSettings(ctx context.Context) model.RebootSettings
	Tasks(ctx context.Context) ([]model.Task, error)
	Stacks(ctx context.Context) ([]model.Stack, []model.Container, error)
}

// Live reads the real system; privileged work goes through priv.
type Live struct {
	priv.AdminBackend
	cfg     config.Config
	priv    priv.Backend
	sys     *sysinfo.Reader
	checker *apps.Checker
	omv     omv.Engine

	mu        sync.Mutex
	smart     map[string]model.SMART
	smartAt   map[string]time.Time
	btrfs     map[string]model.Btrfs
	btrfsAt   map[string]time.Time
	ctr       *model.Containers
	ctrAt     time.Time
	updMu     sync.Mutex // one apt simulation at a time
	upd       *model.Updates
	updAt     time.Time
	updForced time.Time
	smb       *model.SambaStatus
	smbAt     time.Time
	snap      *model.Snapshots
	snapAt    time.Time
	dmi       *model.DMI
	images    *imageupdate.Checker
	ups       *ups.Poller
	pfOnce    sync.Once
	pf        *assistants.PortManager
}

func NewLive(cfg config.Config, p priv.Backend) *Live {
	l := newLive(cfg, p)
	if cfg.UPS.Enabled {
		l.ups = ups.NewPoller(cfg.UPS, log.Printf)
	}
	return l
}

func newLive(cfg config.Config, p priv.Backend) *Live {
	return &Live{AdminBackend: p, cfg: cfg, priv: p, sys: sysinfo.NewReader("/", cfg.Network.Hide),
		checker: apps.NewChecker(cfg.Apps), omv: omv.Stub{Socket: cfg.OMV.Socket},
		smart: map[string]model.SMART{}, smartAt: map[string]time.Time{},
		btrfs: map[string]model.Btrfs{}, btrfsAt: map[string]time.Time{}}
}

const (
	smartTTL      = 10 * time.Minute
	btrfsTTL      = time.Minute
	containersTTL = 3 * time.Second
)

func (l *Live) Mock() bool { return false }

func (l *Live) Start(ctx context.Context) {
	go l.checker.Run(ctx)
	if l.ups != nil {
		go l.ups.Run(ctx)
	}
	go l.runQuotaStatus(ctx)
	go l.runPowerStatus(ctx)
	go l.runStorageAssistStatus(ctx)
	if l.cfg.PortForwards.Enabled {
		go l.portManager().Run(ctx, nil)
	}
	if l.cfg.Updates.Images {
		go l.imageChecker().Run(ctx)
	}
}

// UPS returns the latest NUT reading (Enabled=false when [ups] is off).
func (l *Live) UPS(context.Context) model.UPS {
	if l.ups == nil {
		return model.UPS{}
	}
	return l.ups.Latest()
}

func (l *Live) Sample(context.Context) model.Sample { return l.sys.Sample() }

func (l *Live) Info(context.Context) model.SystemInfo { return l.sys.Info() }

func (l *Live) Hardware(context.Context) model.Hardware {
	return hardware.ReadState(l.cfg.Hardware.StateFile, l.cfg.Hardware.Model, time.Now())
}

func (l *Live) HardwareCommand(ctx context.Context, line string) error {
	if _, err := hardware.ParseLine(line); err != nil {
		return err
	}
	return l.priv.HardwareCommand(ctx, line)
}

func (l *Live) Storage(ctx context.Context) model.Storage {
	st := model.Storage{Filesystems: []model.Filesystem{}, Disks: []model.Disk{}}
	fss, err := storage.Filesystems("/proc/self/mounts")
	if err != nil {
		st.Errors = append(st.Errors, err.Error())
	}
	for i := range fss {
		if fss[i].FSType != "btrfs" {
			continue
		}
		if b, ok := l.cachedBtrfs(ctx, fss[i].Mount); ok {
			fss[i].Btrfs = &b
		}
		if sc, err := l.priv.ScrubStatus(ctx, fss[i].Mount); err == nil {
			fss[i].Scrub = &sc
		}
	}
	if fss != nil {
		st.Filesystems = fss
	}

	hw := l.Hardware(ctx)
	disks := storage.Disks("/")
	for i := range disks {
		d := &disks[i]
		if hw.State != nil {
			for port, dev := range hw.State.Disks {
				if dev == d.Name {
					d.Bay = hardware.BayOfPort(port)
					if t, ok := hw.State.DiskTemps[port]; ok {
						tt := t
						d.Temp = &tt
					}
				}
			}
		}
		s := l.cachedSmart(ctx, d.Path)
		d.SMART = &s
		if s.Serial != "" {
			d.Serial = s.Serial
		}
		if s.Firmware != "" {
			d.Firmware = s.Firmware
		}
		if s.Model != "" {
			d.Model = s.Model
		}
		if d.Temp == nil && s.Temp != nil {
			d.Temp = s.Temp
		}
	}
	st.Disks = disks
	return st
}

func (l *Live) cachedSmart(ctx context.Context, dev string) model.SMART {
	l.mu.Lock()
	s, ok := l.smart[dev]
	fresh := ok && time.Since(l.smartAt[dev]) < smartTTL
	l.mu.Unlock()
	if fresh {
		return s
	}
	s, err := l.priv.SMART(ctx, dev)
	if err != nil {
		s = model.SMART{Error: err.Error(), Checked: time.Now().Unix()}
	}
	l.mu.Lock()
	l.smart[dev], l.smartAt[dev] = s, time.Now()
	l.mu.Unlock()
	return s
}

func (l *Live) cachedBtrfs(ctx context.Context, mount string) (model.Btrfs, bool) {
	l.mu.Lock()
	b, ok := l.btrfs[mount]
	fresh := ok && time.Since(l.btrfsAt[mount]) < btrfsTTL
	l.mu.Unlock()
	if fresh {
		return b, true
	}
	b, err := l.priv.BtrfsUsage(ctx, mount)
	if err != nil {
		return b, false
	}
	l.mu.Lock()
	l.btrfs[mount], l.btrfsAt[mount] = b, time.Now()
	l.mu.Unlock()
	return b, true
}

func (l *Live) Services(ctx context.Context) ([]model.Service, error) {
	return services.Show(ctx, l.cfg.Services.Units)
}

func (l *Live) Containers(ctx context.Context) model.Containers {
	l.mu.Lock()
	if l.ctr != nil && time.Since(l.ctrAt) < containersTTL {
		c := *l.ctr
		l.mu.Unlock()
		return c
	}
	l.mu.Unlock()
	list, err := l.priv.DockerList(ctx)
	c := model.Containers{Available: err == nil, Containers: list}
	if err != nil {
		c.Error = err.Error()
	}
	if c.Containers == nil {
		c.Containers = []model.Container{}
	}
	l.mu.Lock()
	l.ctr, l.ctrAt = &c, time.Now()
	l.mu.Unlock()
	return c
}

func (l *Live) ContainerAction(ctx context.Context, id, action string) error {
	err := l.priv.DockerAction(ctx, id, action)
	l.mu.Lock()
	l.ctr = nil
	l.mu.Unlock()
	return err
}

func (l *Live) ContainerLogs(ctx context.Context, id string, tail int) ([]string, error) {
	return l.priv.DockerLogs(ctx, id, tail)
}

func (l *Live) VMs(ctx context.Context) model.VMs {
	list, err := l.priv.VMList(ctx)
	v := model.VMs{Available: err == nil, VMs: list, CockpitURL: l.cfg.VMs.CockpitURL}
	if err != nil {
		v.Error = err.Error()
	}
	if v.VMs == nil {
		v.VMs = []model.VM{}
	}
	return v
}

func (l *Live) VMAction(ctx context.Context, name, action string) error {
	return l.priv.VMAction(ctx, name, action)
}

func (l *Live) Updates(ctx context.Context, refresh bool) model.Updates {
	l.updMu.Lock()
	defer l.updMu.Unlock()
	ttl := time.Duration(l.cfg.Updates.CacheMinutes) * time.Minute
	// a manual refresh is honoured at most once per minute
	if refresh && time.Since(l.updForced) > time.Minute {
		l.updForced = time.Now()
		l.upd = nil
	}
	if l.upd != nil && time.Since(l.updAt) < ttl {
		return *l.upd
	}
	u, err := l.priv.Updates(ctx)
	if err != nil {
		u = model.Updates{Error: err.Error(), CheckedAt: time.Now().Unix(), Packages: []model.Package{}}
	}
	l.upd, l.updAt = &u, time.Now()
	return u
}

func (l *Live) Apps(context.Context) []model.App {
	return l.checker.Apply(apps.FromConfig(l.cfg.Apps))
}

func (l *Live) Authenticate(ctx context.Context, user, password string) (model.Account, error) {
	return l.priv.Authenticate(ctx, user, password)
}

func (l *Live) OMVAvailable() bool { return l.omv.Available() }

const (
	sambaStatusTTL = 5 * time.Second
	snapshotsTTL   = 30 * time.Second
)

// Shares reads smb.conf (as the web user) and the connections (via helper).
func (l *Live) Shares(ctx context.Context) model.Shares {
	out := model.Shares{ConfigFile: l.cfg.Samba.Conf, Shares: []model.Share{},
		Status: model.SambaStatus{Connections: []model.SMBConnection{}}}
	if l.cfg.Samba.Conf == "" {
		out.Error = "samba.conf is empty in the configuration"
		return out
	}
	data, err := os.ReadFile(l.cfg.Samba.Conf)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	conf, err := samba.Parse(data, os.ReadFile)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	out.Available = true
	out.Global = conf.GlobalInfo()
	out.Shares = conf.Shares()
	out.NFSInstalled = l.cfg.Samba.ExportsDir != "" && samba.NFSInstalled()
	for i := range out.Shares {
		out.Shares[i].NFS = samba.ReadExport(l.cfg.Samba.ExportsDir, out.Shares[i].Name)
		if p := samba.StaticPrefix(out.Shares[i].Path); p != "" {
			if fs, err := storage.FilesystemOf("/proc/self/mounts", p); err == nil {
				out.Shares[i].FS = fs
			}
		}
	}
	l.mu.Lock()
	cached, fresh := l.smb, l.smb != nil && time.Since(l.smbAt) < sambaStatusTTL
	l.mu.Unlock()
	if fresh {
		out.Status = *cached
		return out
	}
	st, err := l.priv.SambaStatus(ctx)
	if err != nil {
		st = model.SambaStatus{Error: err.Error()}
	}
	if st.Connections == nil {
		st.Connections = []model.SMBConnection{}
	}
	l.mu.Lock()
	l.smb, l.smbAt = &st, time.Now()
	l.mu.Unlock()
	out.Status = st
	return out
}

// Snapshots lists btrbk snapshots; the directory is read directly when
// permitted, otherwise through the helper.
func (l *Live) Snapshots(ctx context.Context) model.Snapshots {
	l.mu.Lock()
	if l.snap != nil && time.Since(l.snapAt) < snapshotsTTL {
		s := *l.snap
		l.mu.Unlock()
		return s
	}
	l.mu.Unlock()
	c := l.cfg.Snapshots
	out := model.Snapshots{Dir: c.Dir, Retention: c.Retention, MaxAgeHours: c.MaxAgeHours, Groups: []model.SnapshotGroup{}}
	if c.Dir == "" {
		out.Error = "snapshots.dir is empty in the configuration"
		return out
	}
	names, err := snapshots.List(c.Dir)
	if model.KindOf(err) == model.KindDenied {
		names, err = l.priv.SnapshotList(ctx)
	}
	if err != nil {
		out.Error = err.Error()
	} else {
		out.Available = true
		out.Groups, out.Unknown = snapshots.Group(names, time.Now(), time.Duration(c.MaxAgeHours)*time.Hour, time.Local)
		if l.cfg.Melder.Status != "" {
			if ms := melder.ReadStatus(l.cfg.Melder.Status, time.Now()); ms.Available {
				snapshots.ClearUnchanged(out.Groups, ms.Checks)
			}
		}
		for _, g := range out.Groups {
			out.Total += g.Count
		}
	}
	if c.Timer != "" {
		ti := services.ShowTimer(ctx, c.Timer)
		out.Timer = &ti
	}
	l.mu.Lock()
	l.snap, l.snapAt = &out, time.Now()
	l.mu.Unlock()
	return out
}

func (l *Live) Network(context.Context) model.Network {
	return network.New("/", l.cfg.Network.Hide).Read()
}

func (l *Live) LogUnits() []string { return l.cfg.Services.Units }

func (l *Live) Logs(ctx context.Context, unit string, lines int) ([]model.LogLine, error) {
	if !journal.Allowed(unit, l.cfg.Services.Units) {
		return nil, model.Errorf(model.KindInvalid, "unit %q is not in [services].units", unit)
	}
	return l.priv.Journal(ctx, unit, lines)
}

func (l *Live) HistoryExtra(_ context.Context, withFS bool) map[string]float64 {
	out := map[string]float64{}
	for d, r := range l.sys.DiskRates() {
		out["disk."+d+".read"] = r[0]
		out["disk."+d+".write"] = r[1]
	}
	if withFS {
		fss, _ := storage.Filesystems("/proc/self/mounts")
		for _, f := range fss {
			if f.Mount == "/boot" || strings.HasPrefix(f.Mount, "/boot/") {
				continue
			}
			out["fs."+f.Mount] = float64(f.Used)
		}
	}
	return out
}
