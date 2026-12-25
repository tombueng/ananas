package tunnelaccess

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"nasportal/internal/audit"
	"nasportal/internal/auth"
	"nasportal/internal/config"
	"nasportal/internal/fsx"
	"nasportal/internal/model"
	"nasportal/internal/sysexec"
)

var idRe = regexp.MustCompile(`^[a-z0-9]{6,20}$`)

// TimerUnit is the transient rollback unit of a change.
func TimerUnit(id string) string { return "nasportal-tunnel-rollback-" + id }

// Manager runs in the root helper.
type Manager struct {
	Cfg        config.TunnelAccess
	PortalPort int    // HTTPS port of the portal ([server].https)
	StateFile  string // pending change (helper.state_dir)
	Self       string // nasportal binary (for the rollback timer)
	ConfigPath string // passed to `nasportal tunnel-rollback --config`
	AuditLog   string // for the automatic rollback
	Run        sysexec.Cmd
	Now        func() time.Time
}

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Manager) confirm() time.Duration {
	if m.Cfg.ConfirmSeconds > 0 {
		return time.Duration(m.Cfg.ConfirmSeconds) * time.Second
	}
	return 90 * time.Second
}

// Params are the rule parameters from the configuration.
func (m *Manager) Params() Params {
	var portal []int
	if m.PortalPort > 0 {
		portal = []int{m.PortalPort}
	}
	return Params{Table: m.Cfg.Table, Chain: m.Cfg.Chain, Peer: m.Cfg.Peer,
		PortalPorts: portal, AppPorts: m.Cfg.AppPorts, Blocked: m.Cfg.BlockedPorts}
}

func (m *Manager) fresh() string { return m.Cfg.File + ".neu" }

// state is the pending change on disk.
type state struct {
	model.TunnelPending
	TokenHash string `json:"token_hash"`
}

func hashToken(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

func (st *state) check() error {
	if !idRe.MatchString(st.ID) || !ValidLevel(st.Fresh) || !ValidLevel(st.Alt) {
		return errors.New("invalid content")
	}
	return nil
}

// loadState reads the pending change (nil = none). Like the network change
// the file must be a private regular file of root in a directory of root.
func (m *Manager) loadState() (*state, error) {
	path := m.StateFile
	if dir, err := os.Lstat(filepath.Dir(path)); err == nil {
		ds, ok := dir.Sys().(*syscall.Stat_t)
		if !dir.IsDir() || (ok && int(ds.Uid) != os.Geteuid()) || dir.Mode().Perm()&0o022 != 0 {
			return nil, fmt.Errorf("%s: directory not owned by uid %d or writable by others", filepath.Dir(path), os.Geteuid())
		}
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	fs, ok := fi.Sys().(*syscall.Stat_t)
	if !fi.Mode().IsRegular() || (ok && int(fs.Uid) != os.Geteuid()) || fi.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%s: not a private regular file of uid %d – ignored", path, os.Geteuid())
	}
	b, err := io.ReadAll(io.LimitReader(f, 1<<16))
	if err != nil {
		return nil, err
	}
	var st state
	if err := json.Unmarshal(b, &st); err != nil {
		return nil, err
	}
	if err := st.check(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &st, nil
}

func (m *Manager) saveState(st *state) error {
	if err := fsx.SecureDir(filepath.Dir(m.StateFile)); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(st, "", "  ")
	if err := fsx.WriteFileAtomic(m.StateFile, b, 0o600); err != nil {
		return err
	}
	return os.Chmod(m.StateFile, 0o600)
}

func (m *Manager) enabled() error {
	if m.Cfg.File == "" {
		return model.Errorf(model.KindUnavailable, "tunnelzugang.datei is empty – the setting is off")
	}
	return m.Params().Check()
}

// gespeicherteStufe is the level in the file on disk (nur_sicherung without one).
func (m *Manager) storedLevel() string {
	b, err := os.ReadFile(m.Cfg.File)
	if err != nil {
		return model.LevelOnlyBackup
	}
	if s := LevelOff(string(b)); s != "" {
		return s
	}
	return model.LevelOnlyBackup
}

// Status returns the level in force, the ports and a pending change.
func (m *Manager) Status(ctx context.Context) model.TunnelStand {
	p := m.Params()
	st := model.TunnelStand{File: m.Cfg.File, Table: m.Cfg.Table, Chain: m.Cfg.Chain, Peer: m.Cfg.Peer,
		PortalPorts: nz(p.PortalPorts), AppPorts: nz(p.AppPorts), BlockedPorts: nz(p.Blocked),
		Confirm: int(m.confirm().Seconds()), Level: model.LevelOnlyBackup, Rules: map[string]string{}, State: "ok"}
	fail := func(state, technology string) model.TunnelStand {
		st.State, st.Technology, st.Failure = state, technology, technology
		return st
	}
	if m.Cfg.File == "" {
		return fail("off", "tunnel_access.file is empty")
	}
	if err := m.enabled(); err != nil {
		return fail("error", err.Error())
	}
	for _, s := range Levels {
		if l, err := Rules(s, p); err == nil {
			st.Rules[s] = strings.Join(l, "\n")
		}
	}
	// the chain must exist: otherwise the firewall was not prepared for it
	if out, err := m.Run(ctx, "", "nft", "list", "chain", p.Table, p.Chain); err != nil {
		st.Preparable = m.Cfg.PreparationFile != "" && m.Cfg.PreparationChain != ""
		return fail("not_prepared", "nft list chain "+p.Table+" "+p.Chain+": "+strings.TrimSpace(out))
	}
	st.Available = true
	st.Level = m.storedLevel()
	if ps, err := m.loadState(); err != nil {
		st.Failure = err.Error()
		st.State, st.Technology = "error", err.Error()
	} else if ps != nil {
		a := ps.TunnelPending
		st.Pending = &a
		st.Level = ps.Fresh
	}
	return st
}

func nz(l []int) []int {
	if l == nil {
		return []int{}
	}
	return l
}

// Preview shows the rules of a level and the warnings; nothing changes.
func (m *Manager) Preview(level string) (model.TunnelPreview, error) {
	if err := m.enabled(); err != nil {
		return model.TunnelPreview{}, err
	}
	if !ValidLevel(level) {
		return model.TunnelPreview{}, model.Errorf(model.KindInvalid, "unknown level %q", level)
	}
	txt, err := Render(level, m.Params())
	if err != nil {
		return model.TunnelPreview{}, model.Errorf(model.KindInvalid, "%v", err)
	}
	v := model.TunnelPreview{Level: level, Rules: txt, Seconds: int(m.confirm().Seconds()), Warning: []string{}}
	switch level {
	case model.LevelPortalAndApps:
		v.Warning = append(v.Warning, "Wer die andere Station übernimmt, kann dann das Anmeldefenster des Portals und der Apps erreichen (nicht Samba, nicht SSH).")
	case model.LevelEverything:
		v.Warning = append(v.Warning, "Wer die andere Station übernimmt, erreicht dann alle Dienste dieser Station wie ein Gerät im Heimnetz – auch Samba, Home Assistant, Paperless. Nur gesperrte Ports bleiben zu.")
	}
	return v, nil
}

func newID(now time.Time) string {
	id := strconv.FormatInt(now.Unix(), 36) + strings.ToLower(auth.RandomToken(3))
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}
		return 'x'
	}, id)
}

// Apply writes and checks the new file, arms the automatic rollback, loads it
// and waits for the confirmation. klasse is the origin class of the browser
// that applies it ("tunnel": the confirmation must come from the tunnel too).
func (m *Manager) Apply(ctx context.Context, level, actor, class string) (model.TunnelApply, error) {
	var zero model.TunnelApply
	if err := m.enabled(); err != nil {
		return zero, err
	}
	if !ValidLevel(level) {
		return zero, model.Errorf(model.KindInvalid, "unknown level %q", level)
	}
	if _, err := os.Lstat(m.StateFile); err == nil {
		ps, _ := m.loadState()
		if ps == nil {
			return zero, model.Errorf(model.KindConflict, "%s exists but is not valid – remove it by hand after checking", m.StateFile)
		}
		return zero, model.Errorf(model.KindConflict, "a change is waiting for confirmation (until %s)", time.Unix(ps.Deadline, 0).Format("15:04:05"))
	}
	alt := m.storedLevel()
	if level == alt {
		return zero, model.Errorf(model.KindConflict, "the level is already %s", level)
	}
	txt, err := Render(level, m.Params())
	if err != nil {
		return zero, model.Errorf(model.KindInvalid, "%v", err)
	}
	if err := os.MkdirAll(filepath.Dir(m.Cfg.File), 0o755); err != nil {
		return zero, err
	}
	if err := fsx.WriteFileAtomic(m.fresh(), []byte(txt), 0o644); err != nil {
		return zero, err
	}
	// syntax and semantics are checked before anything is loaded
	if out, err := m.Run(ctx, "", "nft", "-c", "-f", m.fresh()); err != nil {
		os.Remove(m.fresh())
		return zero, model.Errorf(model.KindInvalid, "nft refused the rules: %s", out)
	}
	now := m.now()
	id := newID(now)
	token := auth.RandomToken(24)
	st := &state{TokenHash: hashToken(token), TunnelPending: model.TunnelPending{ID: id, Fresh: level, Alt: alt, From: actor,
		Class: class, Created: now.Unix(), Deadline: now.Add(m.confirm()).Unix()}}
	if err := m.saveState(st); err != nil {
		os.Remove(m.fresh())
		return zero, err
	}
	// the rollback is its own transient unit: it fires even if the portal stops
	args := []string{"--unit=" + TimerUnit(id), "--description=nasportal: revert tunnel access",
		"--on-active=" + strconv.Itoa(int(m.confirm().Seconds())), "--timer-property=AccuracySec=1s", "--", m.Self, "tunnel-rollback"}
	if m.ConfigPath != "" {
		args = append(args, "--config", m.ConfigPath)
	}
	if out, err := m.Run(ctx, "", "systemd-run", append(args, id)...); err != nil {
		os.Remove(m.StateFile)
		os.Remove(m.fresh())
		return zero, fmt.Errorf("rollback timer could not be armed, nothing changed: %s", out)
	}
	if out, err := m.Run(ctx, "", "nft", "-f", m.fresh()); err != nil {
		rerr := m.Rollback(ctx, id, "apply failed")
		m.Run(ctx, "", "systemctl", "stop", TimerUnit(id)+".timer")
		if rerr != nil {
			return zero, fmt.Errorf("nft: %s; rollback: %v", out, rerr)
		}
		return zero, fmt.Errorf("nft: %s (previous rules restored)", out)
	}
	return model.TunnelApply{Pending: st.TunnelPending, Token: token, Rules: txt}, nil
}

// Confirm keeps the new level: stops the timer and makes the file permanent
// (the boot unit loads it from then on). klasse is the origin class of the
// confirming browser.
func (m *Manager) Confirm(ctx context.Context, id, token, class string) error {
	st, err := m.loadState()
	if err != nil {
		return err
	}
	if st == nil || st.ID != id {
		return model.Errorf(model.KindNotFound, "no change waiting for confirmation")
	}
	if subtle.ConstantTimeCompare([]byte(hashToken(token)), []byte(st.TokenHash)) != 1 {
		return model.Errorf(model.KindDenied, "wrong confirmation token")
	}
	if m.now().Unix() > st.Deadline {
		return model.Errorf(model.KindConflict, "too late – the change is being rolled back")
	}
	// whoever applied it through the tunnel proves that the tunnel still reaches the portal
	if st.Class == "tunnel" && class != "tunnel" {
		return model.Errorf(model.KindDenied, "confirm from the tunnel (the change was made through it)")
	}
	if out, err := m.Run(ctx, "", "systemctl", "stop", TimerUnit(st.ID)+".timer"); err != nil {
		return fmt.Errorf("could not stop the rollback timer: %s", out)
	}
	if err := os.Rename(m.fresh(), m.Cfg.File); err != nil {
		return err
	}
	return os.Remove(m.StateFile)
}

// Revert takes a pending change back right away.
func (m *Manager) Revert(ctx context.Context, id string) error {
	st, err := m.loadState()
	if err != nil {
		return err
	}
	if st == nil || st.ID != id {
		return model.Errorf(model.KindNotFound, "no change waiting for confirmation")
	}
	m.Run(ctx, "", "systemctl", "stop", TimerUnit(id)+".timer")
	return m.Rollback(ctx, id, "reverted in the portal")
}

// Rollback loads the previous rules again: the saved file if there is one,
// otherwise the generated rules of the previous level. Used by the timer
// (`nasportal tunnel-rollback`), Revert and a failed Apply.
func (m *Manager) Rollback(ctx context.Context, id, why string) error {
	st, err := m.loadState()
	if err != nil {
		return err
	}
	if st == nil || st.ID != id {
		return model.Errorf(model.KindNotFound, "no pending change %s", id)
	}
	var errs []string
	file := m.Cfg.File
	tmp := ""
	if _, err := os.Stat(file); err != nil {
		txt, rerr := Render(st.Alt, m.Params())
		if rerr == nil {
			tmp = m.Cfg.File + ".zurueck"
			rerr = fsx.WriteFileAtomic(tmp, []byte(txt), 0o644)
			file = tmp
		}
		if rerr != nil {
			errs = append(errs, rerr.Error())
		}
	}
	if len(errs) == 0 {
		if out, err := m.Run(ctx, "", "nft", "-f", file); err != nil {
			errs = append(errs, "nft: "+out)
		}
	}
	if tmp != "" {
		os.Remove(tmp)
	}
	os.Remove(m.fresh())
	var rerr error
	if len(errs) > 0 {
		rerr = errors.New(strings.Join(errs, "; "))
	}
	if m.AuditLog != "" {
		(&audit.Log{Path: m.AuditLog}).Write(model.Actor{User: "system", IP: "timer"}, "tunnel.rollback",
			map[string]any{"id": id, "reason": why, "revert_to": st.Alt}, rerr, "")
	}
	if err := os.Remove(m.StateFile); err != nil && !errors.Is(err, os.ErrNotExist) && rerr == nil {
		rerr = err
	}
	return rerr
}

// RecoverOnStart rolls back a change whose deadline passed while nothing was
// running (the NAS restarted during the confirmation window: the boot unit
// has loaded the saved file by then, so only the leftovers are removed).
func (m *Manager) RecoverOnStart(ctx context.Context) (bool, error) {
	if m.Cfg.File == "" {
		return false, nil
	}
	st, err := m.loadState()
	if err != nil || st == nil {
		return false, err
	}
	if m.now().Unix() <= st.Deadline {
		return false, nil
	}
	return true, m.Rollback(ctx, st.ID, "deadline passed while the portal was not running")
}
