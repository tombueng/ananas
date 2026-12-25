package guard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"nasportal/internal/config"
	"nasportal/internal/fsx"
	"nasportal/internal/model"
)

// TimerUnit is the transient unit that reverts an unconfirmed activation.
const TimerUnit = "nasportal-guard-rollback"

const (
	maxEvents     = 200
	offenceMemory = 7 * 24 * time.Hour
	statusEvents  = 50
)

// Runner runs a program (nft, systemd-run, systemctl, journalctl).
type Runner func(ctx context.Context, name string, args ...string) (string, error)

// FS is where state and rules are kept (the helper's state directory).
type FS interface {
	Read(name string) ([]byte, error)
	Write(name string, data []byte) error
	Remove(name string) error
	Path(name string) string
}

// OSFS keeps the files in a directory.
type OSFS struct{ Dir string }

func (f OSFS) Path(n string) string          { return filepath.Join(f.Dir, n) }
func (f OSFS) Read(n string) ([]byte, error) { return os.ReadFile(f.Path(n)) }
func (f OSFS) Remove(n string) error {
	if err := os.Remove(f.Path(n)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
func (f OSFS) Write(n string, b []byte) error {
	if err := os.MkdirAll(f.Dir, 0o700); err != nil {
		return err
	}
	return fsx.WriteFileAtomic(f.Path(n), b, 0o600)
}

// MemFS keeps the files in memory (tests, demo mode).
type MemFS struct {
	mu sync.Mutex
	m  map[string][]byte
}

func (f *MemFS) Path(n string) string { return "/mem/" + n }
func (f *MemFS) Read(n string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if b, ok := f.m[n]; ok {
		return append([]byte(nil), b...), nil
	}
	return nil, os.ErrNotExist
}
func (f *MemFS) Write(n string, b []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.m == nil {
		f.m = map[string][]byte{}
	}
	f.m[n] = append([]byte(nil), b...)
	return nil
}
func (f *MemFS) Remove(n string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.m, n)
	return nil
}

const (
	fileState   = "guard.json"
	filePending = "guard-pending.json"
	fileRules   = "guard.nft"
	fileRemove  = "guard-remove.nft"
)

// opMu serialises all changes (a Manager is built per request).
var opMu sync.Mutex

type offence struct {
	N    int       `json:"n"`
	Last time.Time `json:"last"`
}

type state struct {
	Decided  bool                   `json:"decided,omitempty"` // an administrator switched it on or off (overrides [guard].enabled)
	Enabled  bool                   `json:"enabled"`           // confirmed on
	Settings *Settings              `json:"settings,omitempty"`
	Bans     []Ban                  `json:"bans"`
	Strikes  map[string][]time.Time `json:"strikes,omitempty"` // "<source>|<target>" -> attempt times
	Offences map[string]offence     `json:"offences,omitempty"`
	Events   []Event                `json:"events"`
	SSHSince time.Time              `json:"ssh_since,omitempty"`
}

type pending struct {
	Deadline time.Time `json:"deadline"`
}

// Manager changes the table. Build one per request (state is in FS).
type Manager struct {
	Cfg config.Guard
	// Never: networks that are never banned (NeverList of the built-ins, the
	// configuration, [networks] and this machine's addresses).
	Never []netip.Prefix
	FS    FS
	Run   Runner
	// Self and ConfigPath start the fall-back timer (`<self> guard revert --config <cfg>`);
	// Self == "" arms no timer (tests).
	Self, ConfigPath string
	StatusFile       string // "" = do not write
	Now              func() time.Time
}

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now().UTC().Truncate(time.Second)
	}
	return time.Now().UTC().Truncate(time.Second)
}

// Defaults are the settings of the configuration.
func (m *Manager) Defaults() Settings {
	c := m.Cfg
	s := Settings{Login: c.Login, SSH: c.SSH, Threshold: c.Threshold, SSHThreshold: c.SSHThreshold, WindowMinutes: c.WindowMinutes,
		BanMinutes: c.BanMinutes, MaxBanHours: c.MaxBanHours}
	if s.SSHThreshold == 0 {
		s.SSHThreshold = DefaultSSHThreshold
	}
	return s
}

func (m *Manager) table() string {
	if m.Cfg.Table == "" {
		return "ananas_guard"
	}
	return m.Cfg.Table
}

func (m *Manager) load() (state, error) {
	var st state
	b, err := m.FS.Read(fileState)
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(b, &st); err != nil {
		return state{}, fmt.Errorf("guard state: %w", err)
	}
	return st, nil
}

func (m *Manager) save(st *state) error {
	if len(st.Events) > maxEvents {
		st.Events = st.Events[len(st.Events)-maxEvents:]
	}
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return m.FS.Write(fileState, b)
}

func (m *Manager) settings(st *state) Settings {
	if st.Settings != nil {
		return *st.Settings
	}
	return m.Defaults()
}

// wantOn: the guard should be loaded (confirmed on, or the configuration says so and nobody decided otherwise).
func (m *Manager) wantOn(st *state) bool {
	if st.Decided {
		return st.Enabled
	}
	return m.Cfg.Enabled
}

func (m *Manager) pend() (pending, bool) {
	var p pending
	b, err := m.FS.Read(filePending)
	if err != nil || json.Unmarshal(b, &p) != nil {
		return p, false
	}
	return p, true
}

func (m *Manager) event(st *state, kind, addr, source, detail string, actor string) {
	st.Events = append(st.Events, Event{Time: m.now(), Kind: kind, Addr: addr, Source: source, Detail: detail, Actor: actor})
}

// prune drops expired bans and old strikes; returns true when something changed.
func (m *Manager) prune(st *state) bool {
	now := m.now()
	changed := false
	keep := st.Bans[:0]
	for _, b := range st.Bans {
		if b.Until.After(now) {
			keep = append(keep, b)
		} else {
			m.event(st, "expire", b.Addr, b.Source, "", "")
			changed = true
		}
	}
	st.Bans = keep
	w := time.Duration(m.settings(st).WindowMinutes) * time.Minute
	for k, ts := range st.Strikes {
		var kept []time.Time
		for _, t := range ts {
			if now.Sub(t) < w {
				kept = append(kept, t)
			}
		}
		if len(kept) == 0 {
			delete(st.Strikes, k)
			changed = true
		} else if len(kept) != len(ts) {
			st.Strikes[k] = kept
			changed = true
		}
	}
	for k, o := range st.Offences {
		if now.Sub(o.Last) > offenceMemory {
			delete(st.Offences, k)
			changed = true
		}
	}
	return changed
}

func (m *Manager) params(st *state) Params {
	return Params{Table: m.table(), Never: m.Never, Bans: st.Bans, Now: m.now()}
}

func (m *Manager) render(st *state) (string, error) { return Rules(m.params(st)) }

func (m *Manager) nft(ctx context.Context, args ...string) (string, error) {
	if m.Run == nil {
		return "", errors.New("nft is not available on this machine")
	}
	out, err := m.Run(ctx, "nft", args...)
	if err != nil {
		return out, fmt.Errorf("nft %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(out))
	}
	return out, nil
}

// loaded asks the kernel whether the table exists.
func (m *Manager) loaded(ctx context.Context) bool {
	if m.Run == nil {
		return false
	}
	_, err := m.Run(ctx, "nft", "list", "table", "inet", m.table())
	return err == nil
}

// Used reports whether the guard has ever been used here: a state file
// exists or the configuration switches it on. A helper loop does nothing otherwise.
func (m *Manager) Used() bool {
	if m.Cfg.Enabled {
		return true
	}
	_, err := m.FS.Read(fileState)
	return err == nil
}

// ---------------- status ----------------

// Source is a ban source as the page shows it.
type SourceInfo struct {
	ID        string `json:"id"`
	On        bool   `json:"on"`
	Available bool   `json:"available"`
	Note      string `json:"note,omitempty"`
}

// Status is what the page shows (and the root of the status file).
type Status struct {
	Enabled     bool         `json:"enabled"` // should be loaded (confirmed)
	Loaded      bool         `json:"loaded"`  // the table exists in the kernel
	Pending     bool         `json:"pending"`
	Deadline    time.Time    `json:"deadline,omitempty"`
	Table       string       `json:"table"`
	Settings    Settings     `json:"settings"`
	Defaults    Settings     `json:"defaults"`
	NeverBan    []string     `json:"never_ban"`
	ExemptPorts []string     `json:"exempt_ports"`
	Sources     []SourceInfo `json:"sources"`
	Bans        []BanView    `json:"bans"`
	Events      []Event      `json:"events"`
	Rules       string       `json:"rules"`
	Confirm     int          `json:"confirm_seconds"`
}

// Status reads the state and the kernel; changes nothing except that expired
// bans are forgotten and the status file is refreshed.
func (m *Manager) Status(ctx context.Context) (Status, error) {
	opMu.Lock()
	defer opMu.Unlock()
	st, err := m.load()
	if err != nil {
		return Status{}, err
	}
	if m.prune(&st) {
		_ = m.save(&st)
	}
	out, err := m.statusOf(ctx, &st)
	if err != nil {
		return out, err
	}
	m.writeStatusFile(out)
	return out, nil
}

func (m *Manager) statusOf(ctx context.Context, st *state) (Status, error) {
	rules, err := m.render(st)
	if err != nil {
		return Status{}, err
	}
	set := m.settings(st)
	out := Status{Enabled: m.wantOn(st), Loaded: m.loaded(ctx), Table: "inet " + m.table(), Settings: set, Defaults: m.Defaults(),
		NeverBan: []string{}, Bans: []BanView{}, Events: []Event{}, Rules: rules, Confirm: m.Cfg.ConfirmSeconds}
	if p, ok := m.pend(); ok {
		out.Pending, out.Deadline = true, p.Deadline
	}
	for _, n := range m.Never {
		out.NeverBan = append(out.NeverBan, n.String())
	}
	for _, p := range ports(BuiltinExemptTCP, nil) {
		out.ExemptPorts = append(out.ExemptPorts, "tcp/"+strconv.Itoa(p))
	}
	for _, p := range ports(BuiltinExemptUDP, nil) {
		out.ExemptPorts = append(out.ExemptPorts, "udp/"+strconv.Itoa(p))
	}
	out.Sources = []SourceInfo{
		{ID: "login", On: set.Login, Available: true},
		{ID: "ssh", On: set.SSH, Available: true},
		{ID: "gateway", Available: false, Note: "not built: nginx auth_request answers 401 for every visitor who is not signed in, which is not a failed attempt"},
	}
	now := m.now()
	for _, b := range st.Bans {
		out.Bans = append(out.Bans, BanView{Ban: b, RemainingSeconds: int(b.Until.Sub(now).Seconds())})
	}
	sort.Slice(out.Bans, func(i, j int) bool { return out.Bans[i].Until.After(out.Bans[j].Until) })
	ev := st.Events
	if len(ev) > statusEvents {
		ev = ev[len(ev)-statusEvents:]
	}
	for i := len(ev) - 1; i >= 0; i-- {
		out.Events = append(out.Events, ev[i])
	}
	return out, nil
}

// FileStatus is the format of the status file for Pulse (documented in docs/admin/firewall-guard.md).
type FileStatus struct {
	Enabled   bool      `json:"enabled"`
	Active    bool      `json:"active"`  // loaded in the kernel
	Pending   bool      `json:"pending"` // loaded, not confirmed yet
	Table     string    `json:"table"`
	Bans      int       `json:"bans"`     // active bans
	Bans24h   int       `json:"bans_24h"` // bans made in the last 24 hours
	Banned    []FileBan `json:"banned"`   // the active bans
	LastBan   *Event    `json:"last_ban,omitempty"`
	LastEvent *Event    `json:"last_event,omitempty"`
	Updated   time.Time `json:"updated"`
}

// FileBan is one active ban in the status file.
type FileBan struct {
	Addr   string    `json:"addr"`
	Source string    `json:"source"`
	Reason string    `json:"reason"`
	Until  time.Time `json:"until"`
}

func fileStatusOf(s Status, st *state, now time.Time) FileStatus {
	f := FileStatus{Enabled: s.Enabled, Active: s.Loaded, Pending: s.Pending, Table: s.Table, Bans: len(s.Bans), Banned: []FileBan{}, Updated: now}
	for _, b := range s.Bans {
		f.Banned = append(f.Banned, FileBan{Addr: b.Addr, Source: b.Source, Reason: b.Reason, Until: b.Until})
	}
	for i := len(st.Events) - 1; i >= 0; i-- {
		e := st.Events[i]
		if f.LastEvent == nil {
			f.LastEvent = &e
		}
		if e.Kind == "ban" {
			if f.LastBan == nil {
				f.LastBan = &e
			}
			if now.Sub(e.Time) <= 24*time.Hour {
				f.Bans24h++
			}
		}
	}
	return f
}

// writeStatusFile publishes the state for Pulse. Nothing is written for a
// guard that was never used (no state file and off).
func (m *Manager) writeStatusFile(s Status) {
	if m.StatusFile == "" {
		return
	}
	st, err := m.load()
	if err != nil {
		return
	}
	if !s.Enabled && !s.Loaded && !st.Decided && len(st.Events) == 0 {
		return
	}
	b, err := json.MarshalIndent(fileStatusOf(s, &st, m.now()), "", "  ")
	if err != nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(m.StatusFile), 0o755)
	_ = fsx.WriteFileAtomic(m.StatusFile, append(b, '\n'), 0o644)
}

// finish saves the state and refreshes the status file.
func (m *Manager) finish(ctx context.Context, st *state) (Status, error) {
	if err := m.save(st); err != nil {
		return Status{}, err
	}
	out, err := m.statusOf(ctx, st)
	if err == nil {
		m.writeStatusFile(out)
	}
	return out, err
}

// ---------------- settings ----------------

// SetSettings stores the thresholds and source switches. No nft change.
func (m *Manager) SetSettings(ctx context.Context, s Settings, actor string) (Status, error) {
	opMu.Lock()
	defer opMu.Unlock()
	if err := s.Validate(); err != nil {
		return Status{}, model.Errorf(model.KindInvalid, "%v", err)
	}
	st, err := m.load()
	if err != nil {
		return Status{}, err
	}
	st.Settings = &s
	m.event(&st, "settings", "", "", fmt.Sprintf("login=%v ssh=%v threshold=%d ssh_threshold=%d window=%dm ban=%dm max=%dh",
		s.Login, s.SSH, s.Threshold, s.SSHThreshold, s.WindowMinutes, s.BanMinutes, s.MaxBanHours), actor)
	return m.finish(ctx, &st)
}

// ---------------- activation with fall-back ----------------

// Apply loads the table and arms the fall-back timer; Confirm keeps it. When
// the timer fires (or nobody confirms) Revert runs: the last confirmed state
// is restored, or the table is removed.
func (m *Manager) Apply(ctx context.Context, seconds int, actor string) (Status, error) {
	opMu.Lock()
	defer opMu.Unlock()
	if _, ok := m.pend(); ok {
		return Status{}, model.Errorf(model.KindInvalid, "a change is waiting for confirmation; confirm or revert it first")
	}
	if m.Run == nil {
		return Status{}, model.Errorf(model.KindUnavailable, "nft is not available on this machine")
	}
	st, err := m.load()
	if err != nil {
		return Status{}, err
	}
	m.prune(&st)
	if seconds < 20 || seconds > 600 {
		seconds = 90
	}
	rules, err := m.render(&st)
	if err != nil {
		return Status{}, model.Errorf(model.KindInvalid, "%v", err)
	}
	if err := m.FS.Write(fileRules, []byte(rules)); err != nil {
		return Status{}, err
	}
	if _, err := m.nft(ctx, "-c", "-f", m.FS.Path(fileRules)); err != nil {
		return Status{}, model.Errorf(model.KindInvalid, "rules rejected, nothing loaded: %v", err)
	}
	deadline := m.now().Add(time.Duration(seconds) * time.Second)
	if m.Self != "" {
		args := []string{"--unit=" + TimerUnit, "--on-active=" + strconv.Itoa(seconds), "--timer-property=AccuracySec=1s", "--", m.Self, "guard", "revert"}
		if m.ConfigPath != "" {
			args = append(args, "--config", m.ConfigPath)
		}
		if out, err := m.Run(ctx, "systemd-run", args...); err != nil {
			return Status{}, model.Errorf(model.KindInternal, "fall-back timer could not be armed, nothing loaded: %v: %s", err, strings.TrimSpace(out))
		}
	}
	if _, err := m.nft(ctx, "-f", m.FS.Path(fileRules)); err != nil {
		if m.Self != "" {
			_, _ = m.Run(ctx, "systemctl", "stop", TimerUnit+".timer")
		}
		return Status{}, model.Errorf(model.KindInternal, "%v", err)
	}
	b, _ := json.Marshal(pending{Deadline: deadline})
	if err := m.FS.Write(filePending, b); err != nil {
		return Status{}, err
	}
	m.event(&st, "enable", "", "", fmt.Sprintf("loaded, confirm within %ds", seconds), actor)
	return m.finish(ctx, &st)
}

// Confirm keeps the loaded table and makes it the state restored at boot.
func (m *Manager) Confirm(ctx context.Context, actor string) (Status, error) {
	opMu.Lock()
	defer opMu.Unlock()
	if _, ok := m.pend(); !ok {
		return Status{}, model.Errorf(model.KindInvalid, "nothing is waiting for confirmation")
	}
	if m.Run != nil && m.Self != "" {
		if out, err := m.Run(ctx, "systemctl", "stop", TimerUnit+".timer"); err != nil {
			return Status{}, model.Errorf(model.KindInternal, "could not stop the fall-back timer: %v: %s", err, strings.TrimSpace(out))
		}
	}
	st, err := m.load()
	if err != nil {
		return Status{}, err
	}
	st.Decided, st.Enabled = true, true
	_ = m.FS.Remove(filePending)
	m.event(&st, "confirm", "", "", "", actor)
	return m.finish(ctx, &st)
}

// Revert goes back to the last confirmed state: reloads it when the guard was
// on before, removes the table otherwise. Also what the fall-back timer runs.
func (m *Manager) Revert(ctx context.Context, actor string) (Status, error) {
	opMu.Lock()
	defer opMu.Unlock()
	return m.revertLocked(ctx, actor, "revert")
}

func (m *Manager) revertLocked(ctx context.Context, actor, kind string) (Status, error) {
	if m.Run != nil && m.Self != "" {
		_, _ = m.Run(ctx, "systemctl", "stop", TimerUnit+".timer")
	}
	st, err := m.load()
	if err != nil {
		// unreadable state: the safe direction is "no firewall"
		st = state{}
	}
	m.prune(&st)
	_ = m.FS.Remove(filePending)
	if st.Decided && st.Enabled {
		if err := m.loadRules(ctx, &st); err != nil {
			return Status{}, err
		}
	} else if err := m.removeTable(ctx); err != nil {
		return Status{}, err
	}
	m.event(&st, kind, "", "", "", actor)
	return m.finish(ctx, &st)
}

func (m *Manager) loadRules(ctx context.Context, st *state) error {
	rules, err := m.render(st)
	if err != nil {
		return err
	}
	if err := m.FS.Write(fileRules, []byte(rules)); err != nil {
		return err
	}
	if _, err := m.nft(ctx, "-c", "-f", m.FS.Path(fileRules)); err != nil {
		return err
	}
	_, err = m.nft(ctx, "-f", m.FS.Path(fileRules))
	return err
}

func (m *Manager) removeTable(ctx context.Context) error {
	rm, err := Remove(m.table())
	if err != nil {
		return err
	}
	if err := m.FS.Write(fileRemove, []byte(rm)); err != nil {
		return err
	}
	defer m.FS.Remove(fileRemove)
	_, err = m.nft(ctx, "-f", m.FS.Path(fileRemove))
	return err
}

// Off is the emergency switch: stops the timer, deletes the table, forgets
// the confirmation (the guard stays off at boot, whatever [guard].enabled
// says). Works with a broken state file. Bans are forgotten.
func (m *Manager) Off(ctx context.Context, actor string) (Status, error) {
	opMu.Lock()
	defer opMu.Unlock()
	if m.Run != nil && m.Self != "" {
		_, _ = m.Run(ctx, "systemctl", "stop", TimerUnit+".timer")
	}
	st, err := m.load()
	if err != nil {
		st = state{}
	}
	_ = m.FS.Remove(filePending)
	if err := m.removeTable(ctx); err != nil {
		return Status{}, err
	}
	st.Decided, st.Enabled, st.Bans, st.Strikes = true, false, nil, nil
	m.event(&st, "off", "", "", "table removed", actor)
	return m.finish(ctx, &st)
}

// Restore loads the table at boot from the confirmed state; nothing to do
// when the guard is off. No timer: the state was confirmed before.
func (m *Manager) Restore(ctx context.Context) (bool, error) {
	opMu.Lock()
	defer opMu.Unlock()
	st, err := m.load()
	if err != nil {
		return false, err
	}
	if !m.wantOn(&st) {
		return false, nil
	}
	m.prune(&st)
	if err := m.loadRules(ctx, &st); err != nil {
		return false, err
	}
	m.event(&st, "restore", "", "", "loaded at start", "")
	_, err = m.finish(ctx, &st)
	return true, err
}

// RecoverOnStart runs when the helper starts: an unconfirmed activation does
// not survive a restart (the timer may be gone), it is reverted.
func (m *Manager) RecoverOnStart(ctx context.Context) (bool, error) {
	opMu.Lock()
	defer opMu.Unlock()
	if _, ok := m.pend(); !ok {
		return false, nil
	}
	_, err := m.revertLocked(ctx, "", "revert")
	return true, err
}

// ---------------- bans ----------------

// ErrNever marks the refusal to ban a protected source.
var ErrNever = errors.New("this source is protected (never_ban)")

func (m *Manager) active(st *state) bool {
	if _, ok := m.pend(); ok {
		return true
	}
	return m.wantOn(st)
}

func elem(t netip.Prefix, secs int) string {
	if secs > 0 {
		return fmt.Sprintf("{ %s timeout %ds }", elemString(t), secs)
	}
	return fmt.Sprintf("{ %s }", elemString(t))
}

func setOf(t netip.Prefix) string {
	if t.Addr().Is6() {
		return "ban6"
	}
	return "ban4"
}

func isMissing(err error) bool {
	return err != nil && (strings.Contains(err.Error(), "No such file") || strings.Contains(err.Error(), "does not exist"))
}

// banLocked puts a target into the kernel set and the state.
func (m *Manager) banLocked(ctx context.Context, st *state, t netip.Prefix, d time.Duration, source, reason, actor string, manual bool, offence int) error {
	if Never(m.Never, t) {
		m.event(st, "refused", t.String(), source, "never_ban", actor)
		return ErrNever
	}
	if err := CheckBanTarget(t); err != nil {
		return model.Errorf(model.KindInvalid, "%v", err)
	}
	if d < time.Minute {
		d = time.Minute
	}
	now := m.now()
	until := now.Add(d)
	var keep []Ban
	for _, b := range st.Bans {
		bt, err := ParseTarget(b.Addr)
		if err != nil || bt.Addr().Is4() != t.Addr().Is4() || !bt.Overlaps(t) {
			keep = append(keep, b)
			continue
		}
		if bt.Bits() <= t.Bits() && b.Until.After(until) { // already covered for longer
			return nil
		}
		if _, err := m.nft(ctx, "delete", "element", "inet", m.table(), setOf(bt), elem(bt, 0)); err != nil && !isMissing(err) {
			return model.Errorf(model.KindInternal, "%v", err)
		}
	}
	secs := int(d.Seconds())
	if _, err := m.nft(ctx, "add", "element", "inet", m.table(), setOf(t), elem(t, secs)); err != nil {
		return model.Errorf(model.KindInternal, "%v", err)
	}
	st.Bans = append(keep, Ban{Addr: elemString(t), Source: source, Reason: reason, Since: now, Until: until, Manual: manual, Offence: offence})
	m.event(st, "ban", elemString(t), source, fmt.Sprintf("%s for %s", reason, d), actor)
	return nil
}

// Ban bans an address or network by hand (administrator).
func (m *Manager) Ban(ctx context.Context, target string, minutes int, reason, actor string) (Status, error) {
	opMu.Lock()
	defer opMu.Unlock()
	t, err := ParseTarget(target)
	if err != nil {
		return Status{}, model.Errorf(model.KindInvalid, "%v", err)
	}
	if minutes < 1 || minutes > 60*24*30 {
		return Status{}, model.Errorf(model.KindInvalid, "duration must be between 1 minute and 30 days")
	}
	reason = cleanText(reason, 80)
	if reason == "" {
		reason = "manual"
	}
	st, err := m.load()
	if err != nil {
		return Status{}, err
	}
	m.prune(&st)
	if !m.active(&st) {
		return Status{}, model.Errorf(model.KindInvalid, "the firewall is not active: switch it on first")
	}
	if err := m.banLocked(ctx, &st, t, time.Duration(minutes)*time.Minute, "manual", reason, actor, true, 0); err != nil {
		if errors.Is(err, ErrNever) {
			_ = m.save(&st)
			return Status{}, model.Errorf(model.KindInvalid, "%s is protected by never_ban and is not banned", t)
		}
		return Status{}, err
	}
	return m.finish(ctx, &st)
}

// Unban lifts a ban (by address or by the network as listed).
func (m *Manager) Unban(ctx context.Context, target, actor string) (Status, error) {
	opMu.Lock()
	defer opMu.Unlock()
	t, err := ParseTarget(target)
	if err != nil {
		return Status{}, model.Errorf(model.KindInvalid, "%v", err)
	}
	st, err := m.load()
	if err != nil {
		return Status{}, err
	}
	m.prune(&st)
	found := false
	var keep []Ban
	for _, b := range st.Bans {
		bt, err := ParseTarget(b.Addr)
		if err == nil && bt.Addr().Is4() == t.Addr().Is4() && bt.Overlaps(t) {
			if m.Run != nil {
				if _, err := m.nft(ctx, "delete", "element", "inet", m.table(), setOf(bt), elem(bt, 0)); err != nil && !isMissing(err) {
					return Status{}, model.Errorf(model.KindInternal, "%v", err)
				}
			}
			found = true
			m.event(&st, "unban", b.Addr, b.Source, "", actor)
			continue
		}
		keep = append(keep, b)
	}
	st.Bans = keep
	if !found {
		return Status{}, model.Errorf(model.KindNotFound, "%s is not banned", t)
	}
	// a lifted address starts clean
	delete(st.Offences, elemString(t))
	return m.finish(ctx, &st)
}

// Report counts a failed attempt from a source ("login": a lockout of the
// portal login, "ssh": a failed sshd login). After the threshold within the
// window the address is banned, for longer at each repeat. Returns whether a
// ban was made. Protected sources and an inactive guard are ignored.
func (m *Manager) Report(ctx context.Context, source, target, reason string) (bool, error) {
	opMu.Lock()
	defer opMu.Unlock()
	t, err := ParseTarget(target)
	if err != nil {
		return false, model.Errorf(model.KindInvalid, "%v", err)
	}
	st, err := m.load()
	if err != nil {
		return false, err
	}
	m.prune(&st)
	banned, err := m.reportLocked(ctx, &st, source, t, reason)
	if err != nil {
		_ = m.save(&st)
		return false, err
	}
	if banned || len(st.Strikes) > 0 {
		_, err = m.finish(ctx, &st)
	}
	return banned, err
}

func (m *Manager) reportLocked(ctx context.Context, st *state, source string, t netip.Prefix, reason string) (bool, error) {
	set := m.settings(st)
	var threshold int
	switch source {
	case "login":
		if !set.Login {
			return false, nil
		}
		threshold = set.Threshold
	case "ssh":
		if !set.SSH {
			return false, nil
		}
		threshold = set.SSHThreshold
	default:
		return false, model.Errorf(model.KindInvalid, "unknown source %q", source)
	}
	if !m.active(st) {
		return false, nil
	}
	if t.Addr().Is6() && t.Bits() > 64 { // IPv6 sources change addresses inside their /64
		t = netip.PrefixFrom(t.Addr(), 64).Masked()
	}
	if Never(m.Never, t) || CheckBanTarget(t) != nil {
		return false, nil
	}
	key := elemString(t)
	for _, b := range st.Bans { // already banned: not counted again
		if bt, err := ParseTarget(b.Addr); err == nil && bt.Addr().Is4() == t.Addr().Is4() && bt.Overlaps(t) && b.Until.After(m.now()) {
			return false, nil
		}
	}
	if st.Strikes == nil {
		st.Strikes = map[string][]time.Time{}
	}
	sk := source + "|" + key
	st.Strikes[sk] = append(st.Strikes[sk], m.now())
	if len(st.Strikes[sk]) < threshold {
		return false, nil
	}
	delete(st.Strikes, sk)
	if st.Offences == nil {
		st.Offences = map[string]offence{}
	}
	o := st.Offences[key]
	o.N++
	o.Last = m.now()
	st.Offences[key] = o
	d := Duration(time.Duration(set.BanMinutes)*time.Minute, time.Duration(set.MaxBanHours)*time.Hour, o.N)
	if reason = cleanText(reason, 80); reason == "" {
		reason = source + " failures"
	}
	if err := m.banLocked(ctx, st, t, d, source, reason, "", false, o.N); err != nil {
		return false, err
	}
	return true, nil
}

func cleanText(s string, max int) string {
	s = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return ' '
		}
		return r
	}, strings.TrimSpace(s))
	if r := []rune(s); len(r) > max {
		s = string(r[:max])
	}
	return s
}

// ---------------- sshd source ----------------

// ScanSSH reads the failed sshd logins since the last scan from the journal
// and reports them. Does nothing while the guard is inactive or the source is off.
func (m *Manager) ScanSSH(ctx context.Context) (int, error) {
	opMu.Lock()
	defer opMu.Unlock()
	st, err := m.load()
	if err != nil {
		return 0, err
	}
	if !m.settings(&st).SSH || !m.active(&st) || m.Run == nil {
		return 0, nil
	}
	now := m.now()
	since := st.SSHSince
	if since.IsZero() || now.Sub(since) > 10*time.Minute {
		since = now.Add(-time.Minute)
	}
	out, err := m.Run(ctx, "journalctl", "--no-pager", "-q", "-o", "cat", "--since", "@"+strconv.FormatInt(since.Unix(), 10),
		"-u", "ssh.service", "-u", "sshd.service", "-u", "ananas-sftp.service") // the second sshd of the SFTP access
	if err != nil {
		return 0, fmt.Errorf("journalctl: %v", err)
	}
	st.SSHSince = now
	m.prune(&st)
	n := 0
	for _, line := range strings.Split(out, "\n") {
		a, ok := ParseSSHFailure(line)
		if !ok {
			continue
		}
		banned, err := m.reportLocked(ctx, &st, "ssh", netip.PrefixFrom(a, a.BitLen()), "failed ssh logins")
		if err != nil {
			continue
		}
		if banned {
			n++
		}
	}
	_, err = m.finish(ctx, &st)
	return n, err
}
