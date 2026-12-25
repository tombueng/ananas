package mock

import (
	"context"
	"sync"
	"time"

	"nasportal/internal/autoupdate"
	"nasportal/internal/model"
	"nasportal/internal/priv"
)

var _ priv.AutoUpdateBackend = (*Source)(nil)

// mockAutoUpdate keeps the demo state of the automatic updates page: the projects of
// ananas-appupdate with their modes, the Home Assistant settings and the Debian part. The names and
// results follow a real status file; nothing is installed.
type mockAutoUpdate struct {
	mu      sync.Mutex
	loaded  bool
	apps    []autoupdate.AppProject
	asOf    int64
	modes   map[string]string
	ha      autoupdate.HASettings
	haTime  string
	haRun   time.Time // while set and in the future a run is "in progress"
	haState *autoupdate.HAStatus
}

func (m *mockAutoUpdate) load() {
	if m.loaded {
		return
	}
	m.loaded = true
	now := time.Now()
	m.asOf = time.Date(now.Year(), now.Month(), now.Day(), 3, 37, 0, 0, now.Location()).Unix()
	if m.asOf > now.Unix() {
		m.asOf -= 86400
	}
	svc := func(name, image, o, n string) autoupdate.AppService {
		return autoupdate.AppService{Service: name, Image: image, Old: o, New: n}
	}
	p := func(name, mode, source, result, text string, s ...autoupdate.AppService) autoupdate.AppProject {
		return autoupdate.AppProject{Name: name, Mode: mode, LastRunMode: mode, Source: source, Result: result, Text: text, Services: s}
	}
	m.apps = []autoupdate.AppProject{
		p("arcane", "auto", "config", "current", ""),
		p("dateimanager", "auto", "config", "updated", "updated and checked: 1 service(s)",
			svc("dateimanager", "ghcr.io/example/dateimanager:2", "a1b2c3d4e5f6", "0f9e8d7c6b5a")),
		p("docuseal", "auto", "catalog", "current", ""),
		p("frigate", "auto", "catalog", "rolled_back", "the new version did not become healthy; rolled back to the recovery point",
			svc("frigate", "ghcr.io/blakeblackshear/frigate:stable", "123456abcdef", "fedcba654321")),
		p("immich", "notify", "config", "current", ""),
		p("paperless", "notify", "config", "notify_only", "update available",
			svc("db", "postgres:18", "1bf3d6960db4", "64c8b0d31e4a"),
			svc("redis", "redis:8", "da3958f512ee", "56a1737794e3")),
		p("teddycloud", "notify", "config", "notify_only", "update available",
			svc("teddycloud", "ghcr.io/toniebox-reverse-engineering/teddycloud:latest", "2ddf42af03be", "870fd1ab0fc5")),
		p("vikunja", "off", "catalog", "off", ""),
	}
	m.modes = map[string]string{}
	m.ha = autoupdate.HASettings{Apps: true, Supervisor: true, Core: true, OS: true, Enabled: true}
	m.haTime = autoupdate.DefaultHATime
	m.haState = &autoupdate.HAStatus{
		Time: now.Add(-20 * time.Hour).Unix(), Finished: now.Add(-20*time.Hour + 9*time.Minute).Unix(),
		Pending: []autoupdate.HAItem{{Kind: "addon", Name: "core_configurator", From: "6.3.0", To: "6.3.1"},
			{Kind: "core", Name: "core", From: "2026.10.4", To: "2026.12.0"}},
		Backup: "ananas-auto-20261202-0340", BackupSlug: "a1b2c3d4", Result: "updated",
		Steps: []autoupdate.HAStep{{Step: "backup", OK: true},
			{Step: "addon", Name: "core_configurator", From: "6.3.0", To: "6.3.1", OK: true},
			{Step: "core", Name: "core", From: "2026.10.4", To: "2026.12.0", OK: true}},
	}
}

func (s *Source) mockTimer(unit string, h, min int, enabled bool, cal string) autoupdate.Timer {
	now := time.Now()
	next := time.Date(now.Year(), now.Month(), now.Day(), h, min, 0, 0, now.Location())
	if !next.After(now) {
		next = next.Add(24 * time.Hour)
	}
	return autoupdate.Timer{Unit: unit, Found: true, Enabled: enabled, Active: map[bool]string{true: "active", false: "inactive"}[enabled],
		Last: next.Add(-24 * time.Hour).Unix(), Next: map[bool]int64{true: next.Unix(), false: 0}[enabled], Calendar: cal}
}

func (s *Source) AutoUpdateStatus(context.Context) (autoupdate.Status, error) {
	m := &s.autoUpd
	m.mu.Lock()
	defer m.mu.Unlock()
	m.load()
	now := time.Now()
	st := autoupdate.Status{CheckedAt: now.Unix()}
	st.Apps = autoupdate.Apps{Available: true, AsOf: m.asOf, Projects: append([]autoupdate.AppProject{}, m.apps...),
		Timer: s.mockTimer("ananas-appupdate.timer", 3, 37, true, "*-*-* 03:30:00")}
	for i, p := range st.Apps.Projects {
		if mode, ok := m.modes[p.Name]; ok {
			st.Apps.Projects[i].Mode = mode
		}
	}
	h, mi := 3, 40
	if len(m.haTime) == 5 {
		h, mi = int(m.haTime[0]-'0')*10+int(m.haTime[1]-'0'), int(m.haTime[3]-'0')*10+int(m.haTime[4]-'0')
	}
	set := m.ha
	set.Time = m.haTime
	st.HA = autoupdate.HA{Available: true, Settings: set, Time: m.haTime, Timer: s.mockTimer("ananas-ha-update.timer", h, mi, m.ha.Enabled, "*-*-* "+m.haTime+":00"),
		Running: now.Before(m.haRun)}
	cp := *m.haState
	st.HA.Status = &cp
	st.System = autoupdate.System{Available: true, Interval: "hourly", Security: true,
		Origins:    []string{"Debian", "Debian security", "Debian updates", "Docker", "AnaNAS"},
		AutoReboot: true, RebootTime: s.adminRebootTime(), RebootWithUser: true,
		Lists:   s.mockTimer("apt-daily.timer", now.Hour()+1, 7, true, "*-*-* *:00:00"),
		Upgrade: s.mockTimer("apt-daily-upgrade.timer", now.Hour()+1, 9, true, "*-*-* *:00:00")}
	return st, nil
}

func (s *Source) adminRebootTime() string {
	a := s.admin()
	s.mu.Lock()
	defer s.mu.Unlock()
	return a.rebootTime
}

func (s *Source) AutoUpdateAppMode(ctx context.Context, project, mode string) (err error) {
	defer func() {
		s.audit(ctx, "updates.app_mode", map[string]any{"project": project, "mode": mode}, err, "")
	}()
	if !autoupdate.ValidProject(project) {
		return model.Errorf(model.KindInvalid, "invalid project name")
	}
	if !autoupdate.ValidMode(mode) {
		return model.Errorf(model.KindInvalid, "mode must be auto, notify or off")
	}
	m := &s.autoUpd
	m.mu.Lock()
	defer m.mu.Unlock()
	m.load()
	for _, p := range m.apps {
		if p.Name == project {
			m.modes[project] = mode
			return nil
		}
	}
	return model.Errorf(model.KindInvalid, "unknown project %q", project)
}

func (s *Source) AutoUpdateHASettings(ctx context.Context, in autoupdate.HASettings) (err error) {
	defer func() {
		s.audit(ctx, "updates.ha_settings", map[string]any{"apps": in.Apps, "supervisor": in.Supervisor, "core": in.Core, "os": in.OS,
			"time": in.Time, "enabled": in.Enabled}, err, "")
	}()
	if in.Time == "" {
		in.Time = autoupdate.DefaultHATime
	}
	if !autoupdate.ValidTime(in.Time) {
		return model.Errorf(model.KindInvalid, "time must be HH:MM from 00:00 to 23:59")
	}
	m := &s.autoUpd
	m.mu.Lock()
	defer m.mu.Unlock()
	m.load()
	m.ha, m.haTime = in, in.Time
	return nil
}

func (s *Source) AutoUpdateHACheck(ctx context.Context) (ref model.JobRef, err error) {
	defer func() { s.audit(ctx, "updates.ha_check", nil, err, ref.Job) }()
	lines := []string{"$ /usr/local/sbin/ananas-ha-update --check",
		"update available: addon core_configurator 6.3.0 -> 6.3.1",
		"update available: core core 2026.10.4 -> 2026.12.0",
		"update available: os os 18.3 -> 18.4", "(simulated – nothing was installed)"}
	return s.start(ctx, "ha-update-check", "Check Home Assistant updates", "ha-update", func(c context.Context, emit func(string)) error {
		if err := fakeJob(lines, 300*time.Millisecond, "")(c, emit); err != nil {
			return err
		}
		m := &s.autoUpd
		m.mu.Lock()
		defer m.mu.Unlock()
		m.load()
		now := time.Now().Unix()
		prev := &autoupdate.HAPrevious{Time: m.haState.Time, Finished: m.haState.Finished, Result: m.haState.Result, Backup: m.haState.Backup}
		if m.haState.CheckOnly {
			prev = m.haState.Previous
		}
		m.haState = &autoupdate.HAStatus{Time: now, Finished: now, CheckOnly: true, Result: "check", Steps: []autoupdate.HAStep{}, Previous: prev,
			Pending: []autoupdate.HAItem{{Kind: "addon", Name: "core_configurator", From: "6.3.0", To: "6.3.1"},
				{Kind: "core", Name: "core", From: "2026.10.4", To: "2026.12.0"}, {Kind: "os", Name: "os", From: "18.3", To: "18.4"}}}
		return nil
	}, "")
}

func (s *Source) AutoUpdateHARun(ctx context.Context) (err error) {
	defer func() { s.audit(ctx, "updates.ha_run", nil, err, "") }()
	m := &s.autoUpd
	m.mu.Lock()
	defer m.mu.Unlock()
	m.load()
	if time.Now().Before(m.haRun) {
		return model.Errorf(model.KindBusy, "an update run is already in progress")
	}
	m.haRun = time.Now().Add(20 * time.Second)
	started := time.Now()
	time.AfterFunc(20*time.Second, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		now := time.Now().Unix()
		pend := m.haState.Pending
		steps := []autoupdate.HAStep{{Step: "backup", OK: true}}
		for _, it := range pend {
			steps = append(steps, autoupdate.HAStep{Step: it.Kind, Name: it.Name, From: it.From, To: it.To, OK: true})
		}
		res := "updated"
		if len(pend) == 0 {
			res, steps = "current", []autoupdate.HAStep{}
		}
		m.haState = &autoupdate.HAStatus{Time: started.Unix(), Finished: now, Result: res, Pending: pend, Steps: steps,
			Backup: "ananas-auto-" + started.Format("20060102-1504"), BackupSlug: "d4c3b2a1"}
	})
	return nil
}
