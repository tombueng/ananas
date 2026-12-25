// Package quotas reads and changes btrfs quotas (qgroups) of shares and home
// folders. Only subvolumes can carry a limit; folders are never converted.
// Qgroups count by subvolume, not file owner, so per-user quotas exist only
// for a home folder that is its own subvolume (kind "home").
package quotas

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"nasportal/internal/fsx"
	"nasportal/internal/model"
	"nasportal/internal/sysexec"
)

// Limits of a quota the portal accepts.
const (
	MinLimit = 1 << 30 // 1 GiB
	MaxLimit = 1 << 50 // 1 PiB
	// DefaultWarn is the warning threshold in percent.
	DefaultWarn = 90
)

var (
	idRe = regexp.MustCompile(`^(share|home|tenant):([A-Za-z0-9][A-Za-z0-9_. -]{0,63})$`)
	// same shape as tenant.ValidID
	tenantIDRe = regexp.MustCompile(`^[a-z][a-z0-9-]{1,23}$`)
	userRe     = regexp.MustCompile(`^[a-z_][a-z0-9_.-]{0,31}$`)
	sizeRe     = regexp.MustCompile(`^(\d+(?:[.,]\d{1,3})?)\s*(GB|GIB|G|TB|TIB|T)?$`)
	qidRe      = regexp.MustCompile(`^\d+/(\d+)$`)
)

// ParseSize reads "500", "500 GB", "1.5 TB" (also GiB/TiB, G/T). GB and TB
// are binary (1024-based), like btrfs itself; a bare number means GB.
func ParseSize(s string) (uint64, error) {
	m := sizeRe.FindStringSubmatch(strings.ToUpper(strings.TrimSpace(s)))
	if m == nil {
		return 0, model.Errorf(model.KindInvalid, "invalid size %q: use for example 500 GB or 1.5 TB", s)
	}
	f, err := strconv.ParseFloat(strings.Replace(m[1], ",", ".", 1), 64)
	if err != nil {
		return 0, model.Errorf(model.KindInvalid, "invalid size %q", s)
	}
	unit := float64(1 << 30)
	if strings.HasPrefix(m[2], "T") {
		unit = float64(1 << 40)
	}
	v := f * unit
	if v < MinLimit || v > MaxLimit {
		return 0, model.Errorf(model.KindInvalid, "size out of range: between 1 GB and 1 PB")
	}
	return uint64(v), nil
}

// ParseQuotaStatus reads `btrfs quota status`: enabled, plus the text.
func ParseQuotaStatus(out string) bool {
	for _, l := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(l, ":")
		if ok && strings.EqualFold(strings.TrimSpace(k), "Quota status") {
			return strings.EqualFold(strings.TrimSpace(v), "enabled")
		}
	}
	return false
}

// Qgroup is one line of `btrfs qgroup show -re --raw`.
type Qgroup struct {
	ID         uint64 // subvolume id (level 0 only)
	Rfer, Excl uint64
	MaxRfer    uint64 // 0 = none
}

// ParseQgroups reads `btrfs qgroup show -re --raw` (level 0 groups only).
func ParseQgroups(out string) map[uint64]Qgroup {
	res := map[uint64]Qgroup{}
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) < 5 {
			continue
		}
		m := qidRe.FindStringSubmatch(f[0])
		if m == nil || !strings.HasPrefix(f[0], "0/") {
			continue
		}
		id, _ := strconv.ParseUint(m[1], 10, 64)
		g := Qgroup{ID: id}
		g.Rfer, _ = strconv.ParseUint(f[1], 10, 64)
		g.Excl, _ = strconv.ParseUint(f[2], 10, 64)
		if v, err := strconv.ParseUint(f[3], 10, 64); err == nil {
			g.MaxRfer = v
		}
		res[id] = g
	}
	return res
}

// ParseRescan reads `btrfs quota rescan -s`.
func ParseRescan(out string) bool {
	return strings.Contains(out, "rescan operation running")
}

// ParseRootID reads `btrfs inspect-internal rootid`.
func ParseRootID(out string) (uint64, bool) {
	n, err := strconv.ParseUint(strings.TrimSpace(out), 10, 64)
	return n, err == nil && n > 0
}

// Manager reads and changes quotas. All fields marked "seam" can be replaced
// in tests.
type Manager struct {
	Run         sysexec.Cmd
	Shares      func() ([]model.Share, error)                // smb.conf sections
	FS          func(path string) (*model.Filesystem, error) // seam: file system of a path
	IsSubvolume func(path string) bool                       // seam
	HomeBase    string                                       // e.g. /volume1/homes
	TenantBase  string                                       // e.g. /volume1/tenants ("" = tenants off); targets "tenant:<id>"
	StatePath   string                                       // warn thresholds, "" = not stored
	DefaultWarn int
	Now         func() time.Time

	mu sync.Mutex
}

func (m *Manager) warnDefault() int {
	if m.DefaultWarn >= 1 && m.DefaultWarn <= 99 {
		return m.DefaultWarn
	}
	return DefaultWarn
}

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

type state struct {
	Warn map[string]int `json:"warn"`
}

func (m *Manager) loadState() state {
	st := state{Warn: map[string]int{}}
	if m.StatePath == "" {
		return st
	}
	if b, err := os.ReadFile(m.StatePath); err == nil {
		_ = json.Unmarshal(b, &st)
		if st.Warn == nil {
			st.Warn = map[string]int{}
		}
	}
	return st
}

func (m *Manager) saveState(st state) error {
	if m.StatePath == "" {
		return nil
	}
	b, _ := json.MarshalIndent(st, "", "  ")
	if err := os.MkdirAll(filepath.Dir(m.StatePath), 0o700); err != nil {
		return err
	}
	return fsx.WriteFileAtomic(m.StatePath, append(b, '\n'), 0o600)
}

// candidate is a share or home folder before the btrfs questions.
type candidate struct {
	id, kind, name, path string
}

func (m *Manager) candidates() (cands []candidate, homesTotal int, err error) {
	if m.Shares != nil {
		shares, err := m.Shares()
		if err != nil {
			return nil, 0, err
		}
		for _, s := range shares {
			// per-user paths (%U) and the [homes] section have no single folder
			if s.PerUser || s.Special != "" || s.Path == "" || strings.Contains(s.Path, "%") || !filepath.IsAbs(s.Path) {
				continue
			}
			cands = append(cands, candidate{"share:" + s.Name, "share", s.Name, filepath.Clean(s.Path)})
		}
	}
	if m.HomeBase != "" {
		ents, _ := os.ReadDir(m.HomeBase)
		for _, e := range ents {
			if !e.IsDir() || !userRe.MatchString(e.Name()) {
				continue
			}
			homesTotal++
			p := filepath.Join(m.HomeBase, e.Name())
			if m.isSubvol(p) {
				cands = append(cands, candidate{"home:" + e.Name(), "home", e.Name(), p})
			}
		}
	}
	if m.TenantBase != "" {
		ents, _ := os.ReadDir(m.TenantBase)
		for _, e := range ents {
			if !e.IsDir() || !tenantIDRe.MatchString(e.Name()) {
				continue
			}
			p := filepath.Join(m.TenantBase, e.Name())
			if m.isSubvol(p) {
				cands = append(cands, candidate{"tenant:" + e.Name(), "tenant", e.Name(), p})
			}
		}
	}
	return cands, homesTotal, nil
}

func (m *Manager) isSubvol(p string) bool {
	if m.IsSubvolume != nil {
		return m.IsSubvolume(p)
	}
	return fsx.IsSubvolume(p)
}

func (m *Manager) fsOf(p string) (*model.Filesystem, error) {
	if m.FS == nil {
		return nil, fmt.Errorf("no file system lookup")
	}
	return m.FS(p)
}

// Overview reads usage and limits of every share and home subvolume.
func (m *Manager) Overview(ctx context.Context) model.QuotaOverview {
	out := model.QuotaOverview{WarnDefault: m.warnDefault(), Mounts: []model.QuotaMount{}, Targets: []model.QuotaTarget{},
		Checked: m.now().Unix()}
	cands, homes, err := m.candidates()
	if err != nil {
		out.Error = err.Error()
		return out
	}
	out.Available = true
	out.HomesTotal = homes
	for _, c := range cands {
		if c.kind == "home" {
			out.HomesSubvol++
		}
	}
	st := m.loadState()
	type mountInfo struct {
		q   model.QuotaMount
		grp map[uint64]Qgroup
	}
	mounts := map[string]*mountInfo{}
	mount := func(mp string) *mountInfo {
		if mi, ok := mounts[mp]; ok {
			return mi
		}
		mi := &mountInfo{q: model.QuotaMount{Mount: mp}}
		mounts[mp] = mi
		s, err := m.Run(ctx, "", "btrfs", "quota", "status", "--", mp)
		switch {
		case err == nil:
			mi.q.Enabled = ParseQuotaStatus(s)
		case strings.Contains(s, "not enabled") || strings.Contains(s, "disabled"):
		default:
			// older btrfs-progs have no `quota status`: ask the qgroups
			if _, err2 := m.Run(ctx, "", "btrfs", "qgroup", "show", "--", mp); err2 == nil {
				mi.q.Enabled = true
			} else if !strings.Contains(err2.Error(), "not enabled") {
				mi.q.Error = firstLine(s)
			}
		}
		if mi.q.Enabled {
			if r, err := m.Run(ctx, "", "btrfs", "quota", "rescan", "-s", "--", mp); err == nil {
				mi.q.Rescan = ParseRescan(r)
			}
			if g, err := m.Run(ctx, "", "btrfs", "qgroup", "show", "-re", "--raw", "--", mp); err == nil {
				mi.grp = ParseQgroups(g)
			} else {
				mi.q.Error = firstLine(g)
			}
		}
		return mi
	}
	for _, c := range cands {
		t := model.QuotaTarget{ID: c.id, Kind: c.kind, Name: c.name, Path: c.path, State: "unavailable",
			WarnPercent: m.warnFor(st, c.id)}
		fs, err := m.fsOf(c.path)
		switch {
		case err != nil || fs == nil || fs.FSType != "btrfs":
			t.Reason = "not_btrfs"
		case !m.isSubvol(c.path):
			t.Mount, t.Reason = fs.Mount, "not_subvolume"
		default:
			t.Mount, t.Subvolume = fs.Mount, true
			mi := mount(fs.Mount)
			t.Reason = "no_data"
			if !mi.q.Enabled {
				t.Reason = "quota_disabled"
				break
			}
			t.Reason = "no_data"
			if id, ok := m.rootID(ctx, c.path); ok && mi.grp != nil {
				if g, ok := mi.grp[id]; ok {
					t.Used, t.Exclusive, t.Limit = g.Rfer, g.Excl, g.MaxRfer
					t.State, t.Reason = classify(g.Rfer, g.MaxRfer, t.WarnPercent)
					if t.Limit > 0 {
						t.Percent = float64(g.Rfer) * 100 / float64(g.MaxRfer)
					}
				}
			}
		}
		out.Targets = append(out.Targets, t)
	}
	for _, mi := range mounts {
		out.Mounts = append(out.Mounts, mi.q)
	}
	sort.Slice(out.Mounts, func(i, j int) bool { return out.Mounts[i].Mount < out.Mounts[j].Mount })
	sort.SliceStable(out.Targets, func(i, j int) bool {
		a, b := out.Targets[i], out.Targets[j]
		if a.Kind != b.Kind {
			return a.Kind == "share"
		}
		return strings.ToLower(a.Name) < strings.ToLower(b.Name)
	})
	return out
}

func (m *Manager) rootID(ctx context.Context, p string) (uint64, bool) {
	s, err := m.Run(ctx, "", "btrfs", "inspect-internal", "rootid", "--", p)
	if err != nil {
		return 0, false
	}
	return ParseRootID(s)
}

func firstLine(s string) string {
	l, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return l
}

func (m *Manager) warnFor(st state, id string) int {
	if w, ok := st.Warn[id]; ok && w >= 1 && w <= 99 {
		return w
	}
	return m.warnDefault()
}

// classify returns the state and reason for used/limit.
func classify(used, limit uint64, warn int) (string, string) {
	if limit == 0 {
		return "nolimit", ""
	}
	p := float64(used) * 100 / float64(limit)
	switch {
	case p >= 100:
		return "full", ""
	case p >= float64(warn):
		return "warn", ""
	}
	return "ok", ""
}

// resolve finds a quota-capable target by id (never by a caller path).
func (m *Manager) resolve(id string) (candidate, error) {
	mm := idRe.FindStringSubmatch(id)
	if mm == nil {
		return candidate{}, model.Errorf(model.KindInvalid, "invalid target %q", id)
	}
	cands, _, err := m.candidates()
	if err != nil {
		return candidate{}, model.Errorf(model.KindUnavailable, "%v", err)
	}
	for _, c := range cands {
		if c.id == id {
			return c, nil
		}
	}
	return candidate{}, model.Errorf(model.KindNotFound, "%s does not exist", id)
}

// capable returns the btrfs mount of c if it is its own subvolume on btrfs.
func (m *Manager) capable(c candidate) (string, string, error) {
	// the folder must stay where the share or home says it is: no symlink games
	real, err := filepath.EvalSymlinks(c.path)
	if err != nil {
		return "", "", model.Errorf(model.KindNotFound, "folder %s does not exist", c.path)
	}
	// the bases may be symlinks too (/volume1 -> /srv/dev-disk-by-uuid-…): compare real paths
	if c.kind == "home" && !inside(m.HomeBase, real) && !inside(resolved(m.HomeBase), real) {
		return "", "", model.Errorf(model.KindInvalid, "home folder is outside %s", m.HomeBase)
	}
	if c.kind == "tenant" && !inside(m.TenantBase, real) && !inside(resolved(m.TenantBase), real) {
		return "", "", model.Errorf(model.KindInvalid, "tenant folder is outside %s", m.TenantBase)
	}
	fs, err := m.fsOf(real)
	if err != nil || fs == nil || fs.FSType != "btrfs" {
		return "", "", model.Errorf(model.KindInvalid, "%s is not on btrfs: quotas need btrfs", c.path)
	}
	if !m.isSubvol(real) {
		return "", "", model.Errorf(model.KindInvalid, "share is not a subvolume: %s", c.path)
	}
	return real, fs.Mount, nil
}

// resolved follows symlinks of a base folder; an unresolvable one stays as it is.
func resolved(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

func inside(root, p string) bool {
	root, p = filepath.Clean(root), filepath.Clean(p)
	return p != root && strings.HasPrefix(p, root+string(filepath.Separator))
}

// Enable switches quotas on for the btrfs file system mount. mount must be
// the file system of a share or home subvolume; confirm is the explicit "yes".
func (m *Manager) Enable(ctx context.Context, mount string, confirm bool) error {
	if !confirm {
		return model.Errorf(model.KindInvalid, "confirmation missing: quotas add I/O load and start a rescan")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cands, _, err := m.candidates()
	if err != nil {
		return model.Errorf(model.KindUnavailable, "%v", err)
	}
	ok := false
	for _, c := range cands {
		if fs, err := m.fsOf(c.path); err == nil && fs != nil && fs.FSType == "btrfs" && fs.Mount == mount {
			ok = true
			break
		}
	}
	if !ok {
		return model.Errorf(model.KindInvalid, "%q is not a btrfs file system with shares", mount)
	}
	if s, err := m.Run(ctx, "", "btrfs", "quota", "status", "--", mount); err == nil && ParseQuotaStatus(s) {
		return model.Errorf(model.KindConflict, "quotas are already enabled on %s", mount)
	}
	_, err = m.Run(ctx, "", "btrfs", "quota", "enable", "--", mount)
	return err
}

// Disable switches quotas off again (the undo of Enable); the limits of all
// qgroups are dropped with the quota tree. confirm is the explicit "yes".
func (m *Manager) Disable(ctx context.Context, mount string, confirm bool) error {
	if !confirm {
		return model.Errorf(model.KindInvalid, "confirmation missing: switching quotas off drops all limits of this file system")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cands, _, err := m.candidates()
	if err != nil {
		return model.Errorf(model.KindUnavailable, "%v", err)
	}
	ok := false
	for _, c := range cands {
		if fs, err := m.fsOf(c.path); err == nil && fs != nil && fs.FSType == "btrfs" && fs.Mount == mount {
			ok = true
			break
		}
	}
	if !ok {
		return model.Errorf(model.KindInvalid, "%q is not a btrfs file system with shares", mount)
	}
	if err := m.requireEnabled(ctx, mount); err != nil {
		return err
	}
	_, err = m.Run(ctx, "", "btrfs", "quota", "disable", "--", mount)
	return err
}

// SetLimit sets the limit of the share or home subvolume id. size is "500 GB"
// style; warn 0 keeps the default threshold.
func (m *Manager) SetLimit(ctx context.Context, id, size string, warn int) error {
	limit, err := ParseSize(size)
	if err != nil {
		return err
	}
	if warn < 0 || warn > 99 {
		return model.Errorf(model.KindInvalid, "warning threshold must be 1 to 99 percent")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	c, err := m.resolve(id)
	if err != nil {
		return err
	}
	real, mount, err := m.capable(c)
	if err != nil {
		return err
	}
	if err := m.requireEnabled(ctx, mount); err != nil {
		return err
	}
	if _, err := m.Run(ctx, "", "btrfs", "qgroup", "limit", strconv.FormatUint(limit, 10), real); err != nil {
		return err
	}
	st := m.loadState()
	if warn == 0 {
		delete(st.Warn, id)
	} else {
		st.Warn[id] = warn
	}
	return m.saveState(st)
}

// RemoveLimit removes the limit of id (usage is still counted).
func (m *Manager) RemoveLimit(ctx context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, err := m.resolve(id)
	if err != nil {
		return err
	}
	real, mount, err := m.capable(c)
	if err != nil {
		return err
	}
	if err := m.requireEnabled(ctx, mount); err != nil {
		return err
	}
	if _, err := m.Run(ctx, "", "btrfs", "qgroup", "limit", "none", real); err != nil {
		return err
	}
	st := m.loadState()
	delete(st.Warn, id)
	return m.saveState(st)
}

func (m *Manager) requireEnabled(ctx context.Context, mount string) error {
	s, err := m.Run(ctx, "", "btrfs", "quota", "status", "--", mount)
	if err != nil || !ParseQuotaStatus(s) {
		return model.Errorf(model.KindConflict, "quotas are not enabled on %s", mount)
	}
	return nil
}

// Pulse builds the status file content: only targets with a limit.
func Pulse(o model.QuotaOverview) model.QuotaPulse {
	p := model.QuotaPulse{Version: 1, Updated: o.Checked, WarnDefault: o.WarnDefault, Targets: []model.QuotaPulseTarget{}}
	for _, mt := range o.Mounts {
		if mt.Enabled {
			p.Enabled = true
		}
	}
	for _, t := range o.Targets {
		if t.Limit == 0 {
			continue
		}
		p.Targets = append(p.Targets, model.QuotaPulseTarget{ID: t.ID, Name: t.Name, Kind: t.Kind, Used: t.Used,
			Limit: t.Limit, Percent: float64(int(t.Percent*10)) / 10, WarnPercent: t.WarnPercent, State: t.State})
		switch t.State {
		case "full":
			p.Full++
			p.Warnings++
		case "warn":
			p.Warnings++
		}
	}
	return p
}

// WriteStatus writes the Pulse file atomically (mode 0644).
func WriteStatus(path string, o model.QuotaOverview) error {
	if path == "" {
		return nil
	}
	data, err := json.MarshalIndent(Pulse(o), "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".quotas-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
