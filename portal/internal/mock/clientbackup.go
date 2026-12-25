package mock

import (
	"context"
	"sort"
	"sync"
	"time"

	"nasportal/internal/clientbackup"
	"nasportal/internal/model"
	"nasportal/internal/priv"
)

var _ priv.ClientBackupBackend = (*Source)(nil)

const mockCBFingerprint = "3f9c1a7be0d24c58a6f1b3d9e27c40856a9d1e3f7b2c8a4d5e6f708192a3b4c5"

// mockClientBackup keeps the demo data of the PC backup: the repository
// exists and the server runs, four devices (one stale, one without a
// snapshot yet, one locked).
type mockClientBackup struct {
	mu        sync.Mutex
	init      bool
	repoReady bool
	running   bool
	ret       model.ClientRetention
	devs      []model.ClientBackupDevice
}

func (m *mockClientBackup) load() {
	if m.init {
		return
	}
	m.init = true
	m.repoReady, m.running = true, true
	m.ret = model.ClientRetention{Daily: 14, Weekly: 8, Monthly: 12}
	now := time.Now()
	mk := func(name, os string, createdDays int, lastHours int, size int64, n int) model.ClientBackupDevice {
		d := model.ClientBackupDevice{Name: name, User: name + "@" + clientbackup.Host, OS: os,
			Created: now.Add(-time.Duration(createdDays) * 24 * time.Hour).Unix(), AgeDays: -1, Size: size, Snapshots: n}
		if lastHours >= 0 {
			d.LastSnapshot = now.Add(-time.Duration(lastHours) * time.Hour).Unix()
		}
		return d
	}
	m.devs = []model.ClientBackupDevice{
		mk("laptop-anna", "windows", 120, 5, 84<<30, 41),
		mk("macbook-alice", "macos", 90, 30, 212<<30, 52),
		mk("pc-werkstatt", "linux", 200, 24*9, 40<<30, 30),
		mk("laptop-gast", "windows", 1, -1, 0, 0),
	}
	m.devs = append(m.devs, mk("altes-notebook", "windows", 400, 24*60, 12<<30, 9))
	m.devs[len(m.devs)-1].Locked = true
}

func (m *mockClientBackup) eval(staleDays int) {
	now := time.Now().Unix()
	limit := int64(staleDays) * 86400
	for i := range m.devs {
		d := &m.devs[i]
		d.AgeDays = -1
		switch {
		case d.Locked:
			d.State = "locked"
		case d.LastSnapshot > 0:
			d.AgeDays = int((now - d.LastSnapshot) / 86400)
			d.State = "ok"
			if now-d.LastSnapshot > limit {
				d.State = "stale"
			}
		case now-d.Created > limit:
			d.State = "stale"
		default:
			d.State = "never"
		}
	}
}

func (s *Source) ClientBackupOverview(_ context.Context, _ bool) (model.ClientBackupOverview, error) {
	m := &s.cbMock
	m.mu.Lock()
	defer m.mu.Unlock()
	m.load()
	m.eval(3)
	o := model.ClientBackupOverview{Enabled: true, KopiaFound: true, RepoReady: m.repoReady, RepoDir: "/volume1/clients-backup/kopia-repo",
		Server:    model.ClientBackupServer{Running: m.running, Listen: "0.0.0.0", Port: 51515, URL: "https://nas1.local:51515", Fingerprint: mockCBFingerprint},
		Retention: m.ret, StaleDays: 3, Devices: append([]model.ClientBackupDevice{}, m.devs...), Updated: time.Now().Unix()}
	for _, d := range o.Devices {
		if d.State == "stale" {
			o.Stale++
		}
	}
	sort.Slice(o.Devices, func(i, j int) bool { return o.Devices[i].Name < o.Devices[j].Name })
	return o, nil
}

func (s *Source) ClientBackupInit(context.Context) error {
	m := &s.cbMock
	m.mu.Lock()
	defer m.mu.Unlock()
	m.load()
	return model.Errorf(model.KindConflict, "the repository already exists")
}

func (s *Source) ClientBackupServer(_ context.Context, action string) error {
	m := &s.cbMock
	m.mu.Lock()
	defer m.mu.Unlock()
	m.load()
	switch action {
	case "start":
		m.running = true
	case "stop":
		m.running = false
	default:
		return model.Errorf(model.KindInvalid, "unknown action %q (start or stop)", action)
	}
	return nil
}

func (s *Source) mockCBFind(name string) int {
	for i := range s.cbMock.devs {
		if s.cbMock.devs[i].Name == name {
			return i
		}
	}
	return -1
}

func (s *Source) ClientBackupCreate(_ context.Context, name, osName string) (model.ClientBackupCreated, error) {
	if !clientbackup.ValidDevice(name) {
		return model.ClientBackupCreated{}, model.Errorf(model.KindInvalid, "invalid device name (lower-case letters, digits and -, 1 to 32 characters)")
	}
	if !clientbackup.ValidOS(osName) {
		return model.ClientBackupCreated{}, model.Errorf(model.KindInvalid, "unknown system %q", osName)
	}
	m := &s.cbMock
	m.mu.Lock()
	defer m.mu.Unlock()
	m.load()
	if s.mockCBFind(name) >= 0 {
		return model.ClientBackupCreated{}, model.Errorf(model.KindConflict, "a device named %q already exists", name)
	}
	d := model.ClientBackupDevice{Name: name, User: name + "@" + clientbackup.Host, OS: osName, Created: time.Now().Unix(), AgeDays: -1, State: "never"}
	m.devs = append(m.devs, d)
	return model.ClientBackupCreated{Device: d, Password: clientbackup.NewPassword(24)}, nil
}

func (s *Source) ClientBackupPassword(_ context.Context, name string) (model.ClientBackupCreated, error) {
	m := &s.cbMock
	m.mu.Lock()
	defer m.mu.Unlock()
	m.load()
	i := s.mockCBFind(name)
	if i < 0 {
		return model.ClientBackupCreated{}, model.Errorf(model.KindNotFound, "no device %q", name)
	}
	m.devs[i].Locked = false
	return model.ClientBackupCreated{Device: m.devs[i], Password: clientbackup.NewPassword(24)}, nil
}

func (s *Source) ClientBackupLock(_ context.Context, name string) error {
	m := &s.cbMock
	m.mu.Lock()
	defer m.mu.Unlock()
	m.load()
	i := s.mockCBFind(name)
	if i < 0 {
		return model.Errorf(model.KindNotFound, "no device %q", name)
	}
	m.devs[i].Locked = true
	return nil
}

func (s *Source) ClientBackupDelete(_ context.Context, name string, _ bool, confirm string) error {
	if confirm != name {
		return model.Errorf(model.KindInvalid, "confirmation does not match the device name")
	}
	m := &s.cbMock
	m.mu.Lock()
	defer m.mu.Unlock()
	m.load()
	i := s.mockCBFind(name)
	if i < 0 {
		return model.Errorf(model.KindNotFound, "no device %q", name)
	}
	m.devs = append(m.devs[:i:i], m.devs[i+1:]...)
	return nil
}

func (s *Source) ClientBackupRetention(_ context.Context, r model.ClientRetention) error {
	if r.Daily < 1 || r.Daily > 3650 || r.Weekly < 0 || r.Weekly > 520 || r.Monthly < 0 || r.Monthly > 240 {
		return model.Errorf(model.KindInvalid, "retention out of range (daily 1-3650, weekly 0-520, monthly 0-240)")
	}
	m := &s.cbMock
	m.mu.Lock()
	defer m.mu.Unlock()
	m.load()
	m.ret = r
	return nil
}

func (s *Source) ClientBackupSetup(_ context.Context, name, osName string) (model.ClientBackupSetup, error) {
	if osName != "windows" && osName != "macos" && osName != "linux" {
		return model.ClientBackupSetup{}, model.Errorf(model.KindInvalid, "unknown system %q (windows, macos or linux)", osName)
	}
	m := &s.cbMock
	m.mu.Lock()
	defer m.mu.Unlock()
	m.load()
	if s.mockCBFind(name) < 0 {
		return model.ClientBackupSetup{}, model.Errorf(model.KindNotFound, "no device %q", name)
	}
	return clientbackup.Script(name, osName, "https://nas1.local:51515", mockCBFingerprint), nil
}
