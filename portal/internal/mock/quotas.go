package mock

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"nasportal/internal/model"
	"nasportal/internal/priv"
	"nasportal/internal/quotas"
)

var _ priv.QuotaBackend = (*Source)(nil)

// mockQuotas is the demo: /volume1 is btrfs with quotas still off (the
// default); enabling them in the UI shows the state with limits.
type mockQuotas struct {
	mu      sync.Mutex
	enabled bool
	since   time.Time
	limits  map[string]uint64
	warn    map[string]int
}

type demoTarget struct {
	id, kind, name, path string
	subvol               bool
	used                 uint64
	limit                uint64
}

const gib = uint64(1) << 30

// demoTenantUsed is the demo usage of the seeded tenants (meier sits above the warning threshold).
var demoTenantUsed = map[string]uint64{"meier": 46 * gib, "werkstatt": 2 * gib}

// demoTargets: the shares and homes of the demo plus, with tenants on, one subvolume per tenant.
func (s *Source) demoTargets() []demoTarget {
	out := demoTargets()
	if !s.cfg.Tenants.Enabled {
		return out
	}
	if svc, err := s.tenantService(); err == nil {
		if st, err := svc.State(); err == nil {
			for _, t := range st.Tenants {
				u, ok := demoTenantUsed[t.ID]
				if !ok {
					u = gib
				}
				out = append(out, demoTarget{"tenant:" + t.ID, "tenant", t.ID, strings.TrimRight(s.cfg.Tenants.Base, "/") + "/" + t.ID, true, u, 0})
			}
		}
	}
	return out
}

func demoTargets() []demoTarget {
	return []demoTarget{
		{"share:docker", "share", "docker", "/volume1/docker", false, 0, 0},
		{"share:music", "share", "music", "/volume1/music", true, 212 * gib, 0},
		{"share:photo", "share", "photo", "/volume1/photo", true, 745 * gib, 800 * gib},
		{"share:share", "share", "share", "/volume1/share", true, 388 * gib, 500 * gib},
		{"share:video", "share", "video", "/volume1/video", true, 1_280 * gib, 0},
		{"home:anna", "home", "anna", "/volume1/homes/anna", true, 18 * gib, 0},
		{"home:svetlana", "home", "svetlana", "/volume1/homes/svetlana", true, 64 * gib, 100 * gib},
	}
}

func (s *Source) QuotaOverview(context.Context) (model.QuotaOverview, error) {
	m := &s.quotaDemo
	m.mu.Lock()
	defer m.mu.Unlock()
	o := model.QuotaOverview{Available: true, WarnDefault: 90, Checked: time.Now().Unix(), HomesTotal: 3, HomesSubvol: 2,
		Mounts: []model.QuotaMount{{Mount: "/volume1", Enabled: m.enabled, Rescan: m.enabled && time.Since(m.since) < 20*time.Second}}}
	for _, d := range s.demoTargets() {
		t := model.QuotaTarget{ID: d.id, Kind: d.kind, Name: d.name, Path: d.path, Mount: "/volume1", Subvolume: d.subvol,
			State: "unavailable", WarnPercent: 90}
		if w, ok := m.warn[d.id]; ok {
			t.WarnPercent = w
		}
		switch {
		case !d.subvol:
			t.Reason = "not_subvolume"
		case !m.enabled:
			t.Reason = "quota_disabled"
		default:
			t.Used, t.Exclusive, t.Limit = d.used, d.used, d.limit
			if l, ok := m.limits[d.id]; ok {
				t.Limit = l
			}
			if _, ok := m.limits[d.id]; ok && m.limits[d.id] == 0 {
				t.Limit = 0
			}
			t.State = "nolimit"
			if t.Limit > 0 {
				t.Percent = float64(t.Used) * 100 / float64(t.Limit)
				switch {
				case t.Percent >= 100:
					t.State = "full"
				case t.Percent >= float64(t.WarnPercent):
					t.State = "warn"
				default:
					t.State = "ok"
				}
			}
		}
		o.Targets = append(o.Targets, t)
	}
	sort.SliceStable(o.Targets, func(i, j int) bool {
		a, b := o.Targets[i], o.Targets[j]
		if a.Kind != b.Kind {
			return a.Kind == "share" || (a.Kind == "home" && b.Kind == "tenant")
		}
		return strings.ToLower(a.Name) < strings.ToLower(b.Name)
	})
	return o, nil
}

func (s *Source) QuotaEnable(ctx context.Context, mount string, confirm bool) (err error) {
	defer func() { s.audit(ctx, "quota.enable", map[string]any{"mount": mount}, err, "") }()
	if !confirm {
		return model.Errorf(model.KindInvalid, "confirmation missing: quotas add I/O load and start a rescan")
	}
	if mount != "/volume1" {
		return model.Errorf(model.KindInvalid, "%q is not a btrfs file system with shares", mount)
	}
	m := &s.quotaDemo
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.enabled {
		return model.Errorf(model.KindConflict, "quotas are already enabled on %s", mount)
	}
	m.enabled, m.since = true, time.Now()
	return nil
}

func (s *Source) QuotaDisable(ctx context.Context, mount string, confirm bool) (err error) {
	defer func() { s.audit(ctx, "quota.disable", map[string]any{"mount": mount}, err, "") }()
	if !confirm {
		return model.Errorf(model.KindInvalid, "confirmation missing: switching quotas off drops all limits of this file system")
	}
	if mount != "/volume1" {
		return model.Errorf(model.KindInvalid, "%q is not a btrfs file system with shares", mount)
	}
	m := &s.quotaDemo
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.enabled {
		return model.Errorf(model.KindConflict, "quotas are not enabled on %s", mount)
	}
	m.enabled, m.limits, m.warn = false, nil, nil
	return nil
}

func (s *Source) demoTarget(id string) (demoTarget, error) {
	for _, d := range s.demoTargets() {
		if d.id == id {
			return d, nil
		}
	}
	return demoTarget{}, model.Errorf(model.KindNotFound, "%s does not exist", id)
}

func (s *Source) QuotaSetLimit(ctx context.Context, id, size string, warn int) (err error) {
	defer func() {
		s.audit(ctx, "quota.limit", map[string]any{"id": id, "size": size, "warn_percent": warn}, err, "")
	}()
	lim, err := quotas.ParseSize(size)
	if err != nil {
		return err
	}
	if warn < 0 || warn > 99 {
		return model.Errorf(model.KindInvalid, "warning threshold must be 1 to 99 percent")
	}
	d, err := s.demoTarget(id)
	if err != nil {
		return err
	}
	if !d.subvol {
		return model.Errorf(model.KindInvalid, "share is not a subvolume: %s", d.path)
	}
	m := &s.quotaDemo
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.enabled {
		return model.Errorf(model.KindConflict, "quotas are not enabled on /volume1")
	}
	if m.limits == nil {
		m.limits, m.warn = map[string]uint64{}, map[string]int{}
	}
	m.limits[id] = lim
	if warn == 0 {
		delete(m.warn, id)
	} else {
		m.warn[id] = warn
	}
	return nil
}

func (s *Source) QuotaRemoveLimit(ctx context.Context, id string) (err error) {
	defer func() { s.audit(ctx, "quota.unlimit", map[string]any{"id": id}, err, "") }()
	d, err := s.demoTarget(id)
	if err != nil {
		return err
	}
	if !d.subvol {
		return model.Errorf(model.KindInvalid, "share is not a subvolume: %s", d.path)
	}
	m := &s.quotaDemo
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.enabled {
		return model.Errorf(model.KindConflict, "quotas are not enabled on /volume1")
	}
	if m.limits == nil {
		m.limits, m.warn = map[string]uint64{}, map[string]int{}
	}
	m.limits[id] = 0
	delete(m.warn, id)
	return nil
}
