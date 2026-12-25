package assistants

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"nasportal/internal/config"
)

// States of a wanted forward.
const (
	FwOK      = "ok"      // wanted and the router has it, pointing to the right device
	FwMissing = "missing" // wanted, but the router does not have it (lease ran out)
	FwExpired = "expired" // the end date has passed (switched off automatically)
	FwForeign = "foreign" // the router has this port, but for another device or port
	FwOff     = "off"     // switched off by an administrator
	FwUnknown = "unknown" // the router did not answer
)

// Router is the part of the router (IGD) the manager needs. Tests use a fake.
type Router interface {
	Shares(ctx context.Context) ([]Share, error)
	ExternalIP(ctx context.Context) (string, error)
	ExternalIPv6(ctx context.Context) (string, error)
	AddMapping(ctx context.Context, s Share, lease int) error
	DeleteMapping(ctx context.Context, protocol string, external int) error
}

// Managed: one wanted forward with its state.
type Managed struct {
	Name          string `json:"name"`
	Protocol      string `json:"protocol"`
	External      int    `json:"external"`
	Internal      int    `json:"internal"`
	Description   string `json:"description"`
	Target        string `json:"target"`
	Lease         int    `json:"lease_seconds"`
	AutoRenew     bool   `json:"auto_renew"`
	Switch        bool   `json:"switch"`          // position of the switch
	Until         int64  `json:"until,omitempty"` // unix time of the automatic end, 0 = none
	State         string `json:"state"`
	Problem       bool   `json:"problem"`
	Present       bool   `json:"present"`
	RemainingTime int    `json:"remaining_time,omitempty"` // seconds, 0 = permanent or absent
	Other         string `json:"other,omitempty"`          // foreign: what the router has instead
}

// ManagedOverview: wanted forwards against the router, plus the DDNS check.
type ManagedOverview struct {
	Time        int64     `json:"time"`
	Enabled     bool      `json:"enabled"`
	Reachable   bool      `json:"reachable"`
	Failure     string    `json:"error,omitempty"`
	Gateway     string    `json:"gateway,omitempty"`
	ExternalIP  string    `json:"external_ip,omitempty"`
	ExternalIP6 string    `json:"external_ipv6,omitempty"`
	Forwards    []Managed `json:"forwards"`
	Foreign     []Share   `json:"foreign"` // in the router, not in the configuration
	Problems    int       `json:"problems"`
	DDNS        DDNS      `json:"ddns"`
}

// switchState is what an administrator changed in the interface (persistent).
type switchState struct {
	On    *bool  `json:"on,omitempty"`
	Until *int64 `json:"until,omitempty"` // 0 = no end (overrides the configuration)
}

// PortManager compares the wanted forwards with the router. It writes to the
// router only when an administrator switches or renews, when an end date has
// passed, and for forwards with auto_renew.
type PortManager struct {
	Cfg       config.PortForwards
	StatePath string // switches (JSON, 0600); "" = in memory only
	Gateway   string
	Open      func() (Router, error)
	OwnIP     func() string
	Resolver  IPResolver
	Now       func() time.Time
	Logf      func(string, ...any)

	mu       sync.Mutex
	switches map[string]switchState
	loaded   bool
}

func (m *PortManager) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *PortManager) logf(f string, a ...any) {
	if m.Logf != nil {
		m.Logf(f, a...)
	}
}

func (m *PortManager) load() {
	if m.loaded {
		return
	}
	m.loaded = true
	m.switches = map[string]switchState{}
	if m.StatePath == "" {
		return
	}
	if data, err := os.ReadFile(m.StatePath); err == nil {
		_ = json.Unmarshal(data, &m.switches)
		if m.switches == nil {
			m.switches = map[string]switchState{}
		}
	}
}

func (m *PortManager) save() error {
	if m.StatePath == "" {
		return nil
	}
	data, _ := json.MarshalIndent(m.switches, "", "  ")
	return writeAtomic(m.StatePath, append(data, '\n'), 0o600)
}

func writeAtomic(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".pf-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), mode); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// endOfDay turns "2026-12-25" into the start of the next day (local time):
// the forward runs through the whole day it names.
func endOfDay(date string, loc *time.Location) (int64, error) {
	t, err := time.ParseInLocation("2006-01-02", date, loc)
	if err != nil {
		return 0, err
	}
	return t.AddDate(0, 0, 1).Unix(), nil
}

func (m *PortManager) find(name string) (config.PortForward, bool) {
	for _, f := range m.Cfg.Forwards {
		if f.Name == name {
			return f, true
		}
	}
	return config.PortForward{}, false
}

// effective returns the switch position and the end time of a forward.
func (m *PortManager) effective(f config.PortForward) (on bool, until int64) {
	on = f.Enabled == nil || *f.Enabled
	if f.Until != "" {
		until, _ = endOfDay(f.Until, m.now().Location())
	}
	if s, ok := m.switches[f.Name]; ok {
		if s.On != nil {
			on = *s.On
		}
		if s.Until != nil {
			until = *s.Until
		}
	}
	return
}

func (m *PortManager) target(f config.PortForward) string {
	if f.Target != "" {
		return f.Target
	}
	if m.OwnIP != nil {
		return m.OwnIP()
	}
	return ""
}

// leaseFor: the lease of the router entry; never longer than until.
func leaseFor(f config.PortForward, until int64, now time.Time) int {
	l := f.Lease
	if until != 0 {
		rem := int(until - now.Unix())
		if rem < 1 {
			rem = 1
		}
		if l == 0 || l > rem {
			l = rem
		}
	}
	return l
}

func shareOf(f config.PortForward, target string) Share {
	d := f.Description
	if d == "" {
		d = f.Name
	}
	return Share{External: f.External, Protocol: f.Protocol, Intern: f.Internal, Target: target, Active: true, Description: d}
}

// evaluate compares one wanted forward with the router entries.
func (m *PortManager) evaluate(f config.PortForward, shares []Share, reachable bool) Managed {
	now := m.now()
	on, until := m.effective(f)
	d := f.Description
	if d == "" {
		d = f.Name
	}
	mg := Managed{Name: f.Name, Protocol: f.Protocol, External: f.External, Internal: f.Internal, Description: d,
		Target: m.target(f), Lease: f.Lease, AutoRenew: f.AutoRenew, Switch: on, Until: until}
	var have *Share
	for i := range shares {
		if shares[i].Protocol == f.Protocol && shares[i].External == f.External && shares[i].Remote == "" {
			have = &shares[i]
		}
	}
	ours := have != nil && have.Target == mg.Target && have.Intern == f.Internal
	if have != nil {
		mg.Present = true
		mg.RemainingTime = have.RemainingTime
		if !ours {
			mg.Other = fmt.Sprintf("%s:%d", have.Target, have.Intern)
		}
	}
	expired := until != 0 && !now.Before(time.Unix(until, 0))
	switch {
	case !reachable:
		mg.State = FwUnknown
		mg.Problem = true
	case expired:
		mg.State = FwExpired
		mg.Problem = ours // still there although it should be gone
	case !on:
		mg.State = FwOff
		mg.Problem = false
	case have == nil || (ours && !have.Active):
		mg.State = FwMissing
		mg.Problem = true
	case !ours:
		mg.State = FwForeign
		mg.Problem = true
	default:
		mg.State = FwOK
	}
	return mg
}

// Overview reads the router (read only) and evaluates.
func (m *PortManager) Overview(ctx context.Context) ManagedOverview {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.load()
	return m.overview(ctx, nil)
}

func (m *PortManager) overview(ctx context.Context, rt Router) ManagedOverview {
	now := m.now()
	o := ManagedOverview{Time: now.Unix(), Enabled: m.Cfg.Enabled, Gateway: m.Gateway, Forwards: []Managed{}, Foreign: []Share{}}
	var shares []Share
	var wan4, wan6 string
	if rt == nil && m.Open != nil {
		var err error
		if rt, err = m.Open(); err != nil {
			o.Failure = err.Error()
		}
	}
	if rt != nil {
		var err error
		shares, err = rt.Shares(ctx)
		if err != nil && len(shares) == 0 {
			o.Failure = err.Error()
		} else {
			o.Reachable = true
			wan4, _ = rt.ExternalIP(ctx)
			wan6, _ = rt.ExternalIPv6(ctx)
		}
	} else if o.Failure == "" {
		o.Failure = "no_gateway"
	}
	o.ExternalIP, o.ExternalIP6 = wan4, wan6
	used := map[string]bool{}
	for _, f := range m.Cfg.Forwards {
		mg := m.evaluate(f, shares, o.Reachable)
		o.Forwards = append(o.Forwards, mg)
		used[fmt.Sprintf("%s/%d", f.Protocol, f.External)] = true
		if mg.Problem {
			o.Problems++
		}
	}
	for _, s := range shares {
		if !used[fmt.Sprintf("%s/%d", s.Protocol, s.External)] {
			o.Foreign = append(o.Foreign, s)
		}
	}
	o.DDNS = CheckDDNS(ctx, m.Resolver, m.Cfg.DDNSName, wan4, wan6, o.Reachable, now)
	if m.Cfg.DDNSName != "" && o.DDNS.Verdict != DDNSOK {
		o.Problems++
	}
	return o
}

// Errors of Switch and Renew (the server maps them to HTTP codes).
var (
	ErrDisabled  = errors.New("port forward management is not enabled")
	ErrUnknown   = errors.New("no such configured forward")
	ErrConflict  = errors.New("the router has this port for another device or port")
	ErrExpired   = errors.New("the end date has passed")
	ErrNotWanted = errors.New("the forward is switched off")
	ErrBadUntil  = errors.New("until must be YYYY-MM-DD or empty")
	ErrNoOwnIP   = errors.New("no IPv4 address of this device found")
)

// SwitchRequest: On and Until are optional (nil = leave unchanged). Until ""
// removes the end date, otherwise YYYY-MM-DD.
type SwitchRequest struct {
	Name  string  `json:"name"`
	On    *bool   `json:"on"`
	Until *string `json:"until"`
}

func (m *PortManager) guard(name string) (config.PortForward, error) {
	if !m.Cfg.Enabled {
		return config.PortForward{}, ErrDisabled
	}
	f, ok := m.find(name)
	if !ok {
		return f, ErrUnknown
	}
	return f, nil
}

// Switch changes the switch and/or the end date of one configured forward and
// brings the router in line (create when on, remove when off, only when the
// router entry is this forward's).
func (m *PortManager) Switch(ctx context.Context, req SwitchRequest) (ManagedOverview, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.load()
	f, err := m.guard(req.Name)
	if err != nil {
		return ManagedOverview{}, err
	}
	if m.Open == nil {
		return ManagedOverview{}, errors.New("no router")
	}
	next := m.switches[f.Name]
	if req.On != nil {
		v := *req.On
		next.On = &v
	}
	if req.Until != nil {
		var u int64
		if *req.Until != "" {
			if u, err = endOfDay(*req.Until, m.now().Location()); err != nil {
				return ManagedOverview{}, ErrBadUntil
			}
		}
		next.Until = &u
	}
	before := m.switches[f.Name]
	m.switches[f.Name] = next
	rt, err := m.Open()
	if err != nil {
		m.switches[f.Name] = before
		return ManagedOverview{}, err
	}
	on, until := m.effective(f)
	shares, err := rt.Shares(ctx)
	if err != nil && len(shares) == 0 {
		m.switches[f.Name] = before
		return ManagedOverview{}, err
	}
	cur := m.evaluate(f, shares, true)
	target := m.target(f)
	ours := cur.Present && cur.Other == ""
	expired := until != 0 && !m.now().Before(time.Unix(until, 0))
	switch {
	case on && !expired:
		if target == "" {
			m.switches[f.Name] = before
			return ManagedOverview{}, ErrNoOwnIP
		}
		if cur.Present && !ours {
			m.switches[f.Name] = before
			return ManagedOverview{}, ErrConflict
		}
		if req.On != nil {
			if err := rt.AddMapping(ctx, shareOf(f, target), leaseFor(f, until, m.now())); err != nil {
				m.switches[f.Name] = before
				return ManagedOverview{}, err
			}
			m.logf("port forward %s: created %s/%d for %s", f.Name, f.Protocol, f.External, target)
		}
	case on && expired && req.On != nil:
		m.switches[f.Name] = before
		return ManagedOverview{}, ErrExpired
	default: // off or expired
		if ours && (req.On != nil || expired) {
			if err := rt.DeleteMapping(ctx, f.Protocol, f.External); err != nil {
				m.switches[f.Name] = before
				return ManagedOverview{}, err
			}
			m.logf("port forward %s: removed %s/%d", f.Name, f.Protocol, f.External)
		}
	}
	if err := m.save(); err != nil {
		m.logf("port forwards: %s: %v", m.StatePath, err)
	}
	return m.overview(ctx, rt), nil
}

// Renew sets the lease of a wanted forward anew (creates it if it is missing).
func (m *PortManager) Renew(ctx context.Context, name string) (ManagedOverview, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.load()
	f, err := m.guard(name)
	if err != nil {
		return ManagedOverview{}, err
	}
	if m.Open == nil {
		return ManagedOverview{}, errors.New("no router")
	}
	on, until := m.effective(f)
	if !on {
		return ManagedOverview{}, ErrNotWanted
	}
	if until != 0 && !m.now().Before(time.Unix(until, 0)) {
		return ManagedOverview{}, ErrExpired
	}
	target := m.target(f)
	if target == "" {
		return ManagedOverview{}, ErrNoOwnIP
	}
	rt, err := m.Open()
	if err != nil {
		return ManagedOverview{}, err
	}
	shares, err := rt.Shares(ctx)
	if err != nil && len(shares) == 0 {
		return ManagedOverview{}, err
	}
	if cur := m.evaluate(f, shares, true); cur.Present && cur.Other != "" {
		return ManagedOverview{}, ErrConflict
	}
	if err := rt.AddMapping(ctx, shareOf(f, target), leaseFor(f, until, m.now())); err != nil {
		return ManagedOverview{}, err
	}
	m.logf("port forward %s: renewed %s/%d", f.Name, f.Protocol, f.External)
	return m.overview(ctx, rt), nil
}

// Maintain is one round of the background loop: it ends forwards whose end
// date has passed, renews those with auto_renew, and returns the overview for
// the status file. It never touches forwards that are not configured.
func (m *PortManager) Maintain(ctx context.Context) ManagedOverview {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.load()
	if m.Open == nil {
		return m.overview(ctx, nil)
	}
	rt, err := m.Open()
	if err != nil {
		return m.overview(ctx, nil)
	}
	shares, err := rt.Shares(ctx)
	if err != nil && len(shares) == 0 {
		return m.overview(ctx, rt)
	}
	acted := false
	for _, f := range m.Cfg.Forwards {
		cur := m.evaluate(f, shares, true)
		_, until := m.effective(f)
		target := m.target(f)
		ours := cur.Present && cur.Other == ""
		switch {
		case cur.State == FwExpired && ours:
			if err := rt.DeleteMapping(ctx, f.Protocol, f.External); err != nil {
				m.logf("port forward %s: remove after end date: %v", f.Name, err)
			} else {
				m.logf("port forward %s: end date reached, removed %s/%d", f.Name, f.Protocol, f.External)
				acted = true
			}
		case f.AutoRenew && target != "" && (cur.State == FwMissing ||
			(cur.State == FwOK && f.Lease > 0 && cur.RemainingTime > 0 && cur.RemainingTime < maxInt(120, f.Lease/3))):
			if err := rt.AddMapping(ctx, shareOf(f, target), leaseFor(f, until, m.now())); err != nil {
				m.logf("port forward %s: renew: %v", f.Name, err)
			} else {
				acted = true
			}
		}
	}
	_ = acted
	return m.overview(ctx, rt)
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// ---------------- status file for nasmelder ----------------

// PulseForward is one entry of the status file.
type PulseForward struct {
	Name          string `json:"name"`
	Protocol      string `json:"protocol"`
	External      int    `json:"external"`
	State         string `json:"state"`
	Problem       bool   `json:"problem"`
	Until         int64  `json:"until,omitempty"`
	RemainingTime int    `json:"remaining_time,omitempty"`
}

// PulseStatus is the content of /run/ananas/portforwards.json.
type PulseStatus struct {
	Enabled   bool           `json:"enabled"`
	Available bool           `json:"available"` // the router answered
	Time      int64          `json:"time"`
	Error     string         `json:"error,omitempty"`
	Problem   bool           `json:"problem"` // at least one forward or the DDNS name needs attention
	Problems  int            `json:"problems"`
	WANv4     string         `json:"wan_ipv4,omitempty"`
	WANv6     string         `json:"wan_ipv6,omitempty"`
	Forwards  []PulseForward `json:"forwards"`
	Foreign   int            `json:"foreign"` // router entries that are not configured here
	DDNS      *PulseDDNS     `json:"ddns,omitempty"`
}

// PulseDDNS: DDNS result in the status file.
type PulseDDNS struct {
	Name    string `json:"name"`
	Verdict string `json:"verdict"`
}

// ForwardsPulse reduces the overview to the status file.
func ForwardsPulse(o ManagedOverview) PulseStatus {
	p := PulseStatus{Enabled: o.Enabled, Available: o.Reachable, Time: o.Time, Error: o.Failure, Problems: o.Problems,
		Problem: o.Problems > 0, WANv4: o.ExternalIP, WANv6: o.ExternalIP6, Forwards: []PulseForward{}, Foreign: len(o.Foreign)}
	for _, f := range o.Forwards {
		p.Forwards = append(p.Forwards, PulseForward{Name: f.Name, Protocol: f.Protocol, External: f.External, State: f.State,
			Problem: f.Problem, Until: f.Until, RemainingTime: f.RemainingTime})
	}
	if o.DDNS.Name != "" {
		p.DDNS = &PulseDDNS{Name: o.DDNS.Name, Verdict: o.DDNS.Verdict}
	}
	return p
}

// WritePulse writes the status file atomically (0644, folder 0755).
func WritePulse(path string, p PulseStatus) error {
	if path == "" {
		return nil
	}
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(path, append(data, '\n'), 0o644)
}

// Run: Maintain and status file every Cfg.Interval seconds until ctx ends.
// Latest returns the newest overview.
func (m *PortManager) Run(ctx context.Context, publish func(ManagedOverview)) {
	iv := time.Duration(m.Cfg.Interval) * time.Second
	if iv < 10*time.Second {
		iv = 60 * time.Second
	}
	failed := false
	for {
		o := m.Maintain(ctx)
		if publish != nil {
			publish(o)
		}
		if err := WritePulse(m.Cfg.StatusFile, ForwardsPulse(o)); err != nil && !failed {
			failed = true
			m.logf("port forwards: status file %s: %v", m.Cfg.StatusFile, err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(iv):
		}
	}
}
