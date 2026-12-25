package netedit

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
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

// ApplyDelay lets the HTTP answer reach the browser before networkd
// reconfigures the bridge.
const ApplyDelay = 3 * time.Second

// FileEntry is one changed file and its saved copy.
type FileEntry struct {
	Path    string `json:"path"`
	Existed bool   `json:"existed"`
}

// State is the pending change (root-only file in helper.state_dir). It holds only data
// that is checked again when loaded: backup root, audit log and timer unit come from the
// configuration and the ID, never from the file.
type State struct {
	model.NetPending
	TokenHash   string      `json:"token_hash"`
	BackupSet   string      `json:"backup_set"` // name of the set below the configured backup root
	Files       []FileEntry `json:"files"`
	OldHostname string      `json:"old_hostname"`
	NewHostname string      `json:"new_hostname"`
	Interface   string      `json:"interface"`
}

var stateIDRe = regexp.MustCompile(`^[a-z0-9]{6,20}$`)

// TimerUnit is the transient rollback unit of a change.
func TimerUnit(id string) string { return "nasportal-net-rollback-" + id }

// Env is what a rollback may touch – all from the configuration.
type Env struct {
	StateFile  string
	BackupRoot string
	AuditLog   string
	Allowed    []string // files a rollback may restore: network file, port files, hosts
	Interface  string
}

// EnvFor derives the rollback environment from the configuration.
func EnvFor(cfg config.NetworkSettings, stateFile, backupRoot, auditLog, hosts string) Env {
	if hosts == "" {
		hosts = "/etc/hosts"
	}
	allowed := []string{}
	if cfg.NetworkFile != "" {
		allowed = append(allowed, filepath.Clean(cfg.NetworkFile))
	}
	for _, f := range cfg.PortFiles {
		allowed = append(allowed, filepath.Clean(f))
	}
	allowed = append(allowed, filepath.Clean(hosts))
	return Env{StateFile: stateFile, BackupRoot: backupRoot, AuditLog: auditLog, Allowed: allowed, Interface: cfg.Interface}
}

func (m *Manager) env() Env {
	return EnvFor(m.Cfg, m.StateFile, m.BackupDir, m.AuditLog, m.hostsFile())
}

// Manager runs in the root helper.
type Manager struct {
	Cfg        config.NetworkSettings
	StateFile  string // /var/lib/nasportal/netzwerk-ausstehend.json
	BackupDir  string
	AuditLog   string
	ConfigPath string // passed to `nasportal net-rollback --config`
	Hosts      string // /etc/hosts
	Self       string // path of the nasportal binary (for the rollback timer)
	Run        sysexec.Cmd
	Now        func() time.Time
	// Hostname and SetHostname are replaceable in tests.
	Hostname    func() (string, error)
	SetHostname func(ctx context.Context, name string) error
	// Attached lists VMs/containers on the bridge (for the notes).
	Attached func(ctx context.Context) []model.NetAttached
	// IfaceAddrs returns the IPs on the interface (DHCP confirmation).
	IfaceAddrs func(name string) []string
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

func (m *Manager) hostname() string {
	f := m.Hostname
	if f == nil {
		f = os.Hostname
	}
	h, _ := f()
	return h
}

func (m *Manager) setHostname(ctx context.Context, name string) error {
	if m.SetHostname != nil {
		return m.SetHostname(ctx, name)
	}
	out, err := m.Run(ctx, "", "hostnamectl", "set-hostname", name)
	if err != nil {
		return fmt.Errorf("hostnamectl: %s", out)
	}
	return nil
}

func (m *Manager) hostsFile() string {
	if m.Hosts != "" {
		return m.Hosts
	}
	return "/etc/hosts"
}

func (m *Manager) attached(ctx context.Context) []model.NetAttached {
	if m.Attached == nil {
		return []model.NetAttached{}
	}
	a := m.Attached(ctx)
	if a == nil {
		a = []model.NetAttached{}
	}
	return a
}

func (m *Manager) notes(att []model.NetAttached) []string {
	n := append([]string{}, m.Cfg.Notes...)
	for _, a := range att {
		kind := "VM"
		if a.Kind == "container" {
			kind = "Container"
		}
		s := fmt.Sprintf("%s %s hängt an %s", kind, a.Name, m.Cfg.Interface)
		if a.Detail != "" {
			s += " (" + a.Detail + ")"
		}
		n = append(n, s)
	}
	return n
}

// LoadState reads the pending change (nil = none). The file must be a regular file owned
// by root with no access for others, in a directory nobody else can write to; its content
// is checked against env.
func LoadState(env Env) (*State, error) {
	path := env.StateFile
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
	b, err := io.ReadAll(io.LimitReader(f, 1<<20))
	if err != nil {
		return nil, err
	}
	var st State
	if err := json.Unmarshal(b, &st); err != nil {
		return nil, err
	}
	if err := st.check(env); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &st, nil
}

// check validates the content of a state file.
func (st *State) check(env Env) error {
	if !stateIDRe.MatchString(st.ID) {
		return errors.New("invalid id")
	}
	if !fsx.SetNameOK(st.BackupSet) {
		return errors.New("invalid backup set")
	}
	for _, f := range st.Files {
		ok := false
		for _, a := range env.Allowed {
			ok = ok || filepath.Clean(f.Path) == a
		}
		if !ok || f.Path != filepath.Clean(f.Path) {
			return fmt.Errorf("file %q is not one the portal manages", f.Path)
		}
	}
	for _, h := range []string{st.OldHostname, st.NewHostname} {
		if h != "" && !hostnameRe.MatchString(h) {
			return errors.New("invalid host name")
		}
	}
	return nil
}

func saveState(path string, st *State) error {
	b, _ := json.MarshalIndent(st, "", "  ")
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	if err := fsx.WriteFileAtomic(path, b, 0o600); err != nil {
		return err
	}
	return os.Chmod(path, 0o600)
}

func (m *Manager) read() (map[string]string, error) {
	files := map[string]string{}
	if m.Cfg.NetworkFile == "" {
		return nil, model.Errorf(model.KindUnavailable, "netzwerk.network_file is empty – editing disabled")
	}
	for _, f := range append([]string{m.Cfg.NetworkFile}, m.Cfg.PortFiles...) {
		b, err := os.ReadFile(f)
		if err != nil {
			if f == m.Cfg.NetworkFile {
				return nil, model.Errorf(model.KindUnavailable, "%s: %v", f, err)
			}
			continue // a missing port file is simply not touched
		}
		files[f] = string(b)
	}
	return files, nil
}

// Status returns the current settings, the notes and a pending change.
func (m *Manager) Status(ctx context.Context) model.NetConfig {
	c := model.NetConfig{Interface: m.Cfg.Interface, Files: []string{}, ConfirmSeconds: int(m.confirm().Seconds()),
		Current: model.NetSettings{DNS: []string{}}}
	c.Attached = m.attached(ctx)
	c.Notes = m.notes(c.Attached)
	files, err := m.read()
	if err != nil {
		c.Error = err.Error()
		return c
	}
	c.Available = true
	for _, f := range append([]string{m.Cfg.NetworkFile}, m.Cfg.PortFiles...) {
		if _, ok := files[f]; ok {
			c.Files = append(c.Files, f)
		}
	}
	s, ok, reason := Read(files[m.Cfg.NetworkFile])
	s.Hostname = m.hostname()
	c.Current, c.Editable, c.Reason = s, ok, reason
	if st, _ := LoadState(m.env()); st != nil {
		p := st.NetPending
		c.Pending = &p
	}
	return c
}

type plan struct {
	settings model.NetSettings
	current  model.NetSettings
	files    map[string]string // path -> new content (changed only)
	before   map[string]string
	hosts    string // new /etc/hosts ("" = unchanged)
}

func (m *Manager) plan(ctx context.Context, req model.NetSettings) (*plan, model.NetPreview, error) {
	var pv model.NetPreview
	files, err := m.read()
	if err != nil {
		return nil, pv, err
	}
	cur, ok, reason := Read(files[m.Cfg.NetworkFile])
	if !ok {
		return nil, pv, model.Errorf(model.KindConflict, "%s: %s", m.Cfg.NetworkFile, reason)
	}
	cur.Hostname = m.hostname()
	s, err := Validate(req)
	if err != nil {
		return nil, pv, err
	}
	p := &plan{settings: s, current: cur, files: map[string]string{}, before: files}
	pv = model.NetPreview{Settings: s, Files: []model.NetFileDiff{}, Warnings: []string{}, ConfirmSeconds: int(m.confirm().Seconds())}
	order := append([]string{m.Cfg.NetworkFile}, m.Cfg.PortFiles...)
	for _, f := range order {
		old, exists := files[f]
		if !exists {
			continue
		}
		var nw string
		if f == m.Cfg.NetworkFile {
			nw = Render(old, s)
		} else {
			nw = RenderMTU(old, s.MTU)
		}
		d := model.NetFileDiff{File: f, Changed: nw != old, Diff: Diff(f, old, nw), After: nw}
		pv.Files = append(pv.Files, d)
		if d.Changed {
			p.files[f] = nw
		}
	}
	if s.Hostname != cur.Hostname {
		pv.HostnameChange = true
		if b, err := os.ReadFile(m.hostsFile()); err == nil {
			if h := RenderHosts(string(b), cur.Hostname, s.Hostname); h != string(b) {
				p.hosts = h
				pv.Files = append(pv.Files, model.NetFileDiff{File: m.hostsFile(), Changed: true, Diff: Diff(m.hostsFile(), string(b), h), After: h})
			}
		}
		pv.Warnings = append(pv.Warnings, "Neuer Rechnername: Samba und mDNS übernehmen ihn nach einem Neustart der Dienste; das selbst signierte Zertifikat nennt noch den alten Namen.")
	}
	pv.AddressChange = AddressIP(s) != AddressIP(cur) || s.Mode != cur.Mode
	if s.Mode == "dhcp" {
		pv.Warnings = append(pv.Warnings, "DHCP: Die neue Adresse ist vorher nicht bekannt. Nur mit fester Zuordnung in der Fritzbox verwenden – sonst ist die Bestätigung kaum rechtzeitig möglich und die Änderung wird zurückgenommen.")
	} else if pv.AddressChange {
		pv.Warnings = append(pv.Warnings, fmt.Sprintf("Die Oberfläche ist danach nur noch unter %s erreichbar; dort muss die Änderung innerhalb von %d s bestätigt werden (Zertifikatswarnung im Browser möglich).", AddressIP(s), int(m.confirm().Seconds())))
	}
	if len(s.DNS) == 0 {
		pv.Warnings = append(pv.Warnings, "Kein DNS-Server eingetragen.")
	}
	if s.MTU > 1500 {
		pv.Warnings = append(pv.Warnings, "MTU über 1500 nur, wenn Switch und alle Geräte im Netz Jumbo-Frames können.")
	}
	pv.Attached = m.attached(ctx)
	pv.Notes = m.notes(pv.Attached)
	if len(p.files) == 0 && p.hosts == "" && !pv.HostnameChange {
		return p, pv, model.Errorf(model.KindConflict, "nothing to change")
	}
	return p, pv, nil
}

// Preview validates and shows the file changes without applying them.
func (m *Manager) Preview(ctx context.Context, req model.NetSettings) (model.NetPreview, error) {
	_, pv, err := m.plan(ctx, req)
	if model.KindOf(err) == model.KindConflict && strings.Contains(err.Error(), "nothing to change") {
		return pv, nil // a preview without changes is fine
	}
	return pv, err
}

func hashToken(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

// Apply writes the change and arms the automatic rollback. Order: pending
// state → rollback timer → files → hostname → delayed networkctl reload.
func (m *Manager) Apply(ctx context.Context, req model.NetSettings, actor string) (model.NetApply, error) {
	if _, err := os.Lstat(m.StateFile); err == nil {
		st, _ := LoadState(m.env())
		if st == nil {
			return model.NetApply{}, model.Errorf(model.KindConflict, "%s exists but is not valid – remove it by hand after checking", m.StateFile)
		}
		return model.NetApply{}, model.Errorf(model.KindConflict, "a network change is waiting for confirmation (until %s)",
			time.Unix(st.Deadline, 0).Format("15:04:05"))
	}
	p, pv, err := m.plan(ctx, req)
	if err != nil {
		return model.NetApply{}, err
	}
	now := m.now()
	id := strconv.FormatInt(now.Unix(), 36) + strings.ToLower(auth.RandomToken(3))
	id = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}
		return 'x'
	}, id)
	token := auth.RandomToken(24)
	bs, err := fsx.NewBackupSet(m.BackupDir, now)
	if err != nil {
		return model.NetApply{}, err
	}
	st := &State{TokenHash: hashToken(token), BackupSet: filepath.Base(bs.Dir), OldHostname: p.current.Hostname,
		NewHostname: p.settings.Hostname, Interface: m.Cfg.Interface}
	st.NetPending = model.NetPending{ID: id, Created: now.Unix(), Deadline: now.Add(ApplyDelay + m.confirm()).Unix(),
		By: actor, Settings: p.settings, Previous: p.current, NewAddress: AddressIP(p.settings)}
	changed := []string{}
	for f := range p.files {
		changed = append(changed, f)
	}
	if p.hosts != "" {
		changed = append(changed, m.hostsFile())
	}
	for _, f := range changed {
		_, err := os.Stat(f)
		e := FileEntry{Path: f, Existed: err == nil}
		if e.Existed {
			if _, err := bs.Save(f); err != nil {
				return model.NetApply{}, err
			}
		}
		st.Files = append(st.Files, e)
	}
	if err := st.check(m.env()); err != nil {
		return model.NetApply{}, err
	}
	if err := fsx.SecureDir(filepath.Dir(m.StateFile)); err != nil {
		return model.NetApply{}, err
	}
	if err := saveState(m.StateFile, st); err != nil {
		return model.NetApply{}, err
	}
	// the rollback runs as its own transient systemd unit: it fires even if
	// the web service or the helper stop
	secs := strconv.Itoa(int((ApplyDelay + m.confirm()).Seconds()))
	args := []string{"--unit=" + TimerUnit(id), "--description=nasportal: revert network change",
		"--on-active=" + secs, "--timer-property=AccuracySec=1s", "--", m.Self, "net-rollback"}
	if m.ConfigPath != "" {
		args = append(args, "--config", m.ConfigPath)
	}
	if out, err := m.Run(ctx, "", "systemd-run", append(args, id)...); err != nil {
		os.Remove(m.StateFile)
		return model.NetApply{}, fmt.Errorf("rollback timer could not be armed, nothing changed: %s", out)
	}
	fail := func(err error) (model.NetApply, error) {
		rerr := Rollback(ctx, m.Run, m.env(), id, m.SetHostname, "apply failed")
		m.Run(ctx, "", "systemctl", "stop", TimerUnit(id)+".timer")
		if rerr != nil {
			return model.NetApply{}, fmt.Errorf("%v; rollback: %v", err, rerr)
		}
		return model.NetApply{}, fmt.Errorf("%v (previous settings restored)", err)
	}
	for f, txt := range p.files {
		if err := fsx.WriteFileAtomic(f, []byte(txt), 0o644); err != nil {
			return fail(err)
		}
	}
	if p.hosts != "" {
		if err := fsx.WriteFileAtomic(m.hostsFile(), []byte(p.hosts), 0o644); err != nil {
			return fail(err)
		}
	}
	if p.settings.Hostname != p.current.Hostname {
		if err := m.setHostname(ctx, p.settings.Hostname); err != nil {
			return fail(err)
		}
	}
	if len(p.files) > 0 {
		if out, err := m.Run(ctx, "", "systemd-run", "--unit=nasportal-net-apply-"+id, "--description=nasportal: Netzwerk neu laden",
			"--on-active="+strconv.Itoa(int(ApplyDelay.Seconds())), "--", "networkctl", "reload"); err != nil {
			return fail(fmt.Errorf("networkctl reload could not be scheduled: %s", out))
		}
	}
	return model.NetApply{Pending: st.NetPending, Token: token, Notes: pv.Notes}, nil
}

// Confirm stops the rollback. localIP is the server address the browser
// reached; it must be the new address (static) or an address on the
// interface (DHCP), and never loopback (no confirmation through a proxy).
func (m *Manager) Confirm(ctx context.Context, id, token, localIP string) error {
	st, err := LoadState(m.env())
	if err != nil {
		return err
	}
	if st == nil || st.ID != id {
		return model.Errorf(model.KindNotFound, "no network change waiting for confirmation")
	}
	if subtle.ConstantTimeCompare([]byte(hashToken(token)), []byte(st.TokenHash)) != 1 {
		return model.Errorf(model.KindDenied, "wrong confirmation token")
	}
	if m.now().Unix() > st.Deadline {
		return model.Errorf(model.KindConflict, "too late – the change is being rolled back")
	}
	ip, err := netip.ParseAddr(localIP)
	if err != nil || ip.IsLoopback() {
		return model.Errorf(model.KindDenied, "confirm from the new address directly (not through a proxy)")
	}
	ip = ip.Unmap()
	if st.NewAddress != "" {
		if ip.String() != st.NewAddress {
			return model.Errorf(model.KindDenied, "this request reached %s – confirm from the new address %s", ip, st.NewAddress)
		}
	} else {
		found := false
		if m.IfaceAddrs != nil {
			for _, a := range m.IfaceAddrs(st.Interface) {
				found = found || a == ip.String()
			}
		}
		if !found {
			return model.Errorf(model.KindDenied, "%s is not an address of %s", ip, st.Interface)
		}
	}
	if out, err := m.Run(ctx, "", "systemctl", "stop", TimerUnit(st.ID)+".timer"); err != nil {
		return fmt.Errorf("could not stop the rollback timer: %s", out)
	}
	return os.Remove(m.StateFile)
}

// Revert rolls a pending change back right away.
func (m *Manager) Revert(ctx context.Context, id string) error {
	st, err := LoadState(m.env())
	if err != nil {
		return err
	}
	if st == nil || st.ID != id {
		return model.Errorf(model.KindNotFound, "no network change waiting for confirmation")
	}
	m.Run(ctx, "", "systemctl", "stop", TimerUnit(id)+".timer")
	return Rollback(ctx, m.Run, m.env(), id, m.SetHostname, "reverted in the portal")
}

// Rollback restores the saved files and the host name and reloads
// networkd. It is used by the timer (`nasportal net-rollback`), by Revert
// and when applying fails.
func Rollback(ctx context.Context, run sysexec.Cmd, env Env, id string, setHostname func(context.Context, string) error, why string) error {
	stateFile := env.StateFile
	st, err := LoadState(env)
	if err != nil {
		return err
	}
	if st == nil || st.ID != id {
		return model.Errorf(model.KindNotFound, "no pending network change %s", id)
	}
	if err := fsx.SecureDir(env.BackupRoot); err != nil {
		return err
	}
	bs := &fsx.BackupSet{Dir: filepath.Join(env.BackupRoot, st.BackupSet)}
	var errs []string
	for _, f := range st.Files {
		if f.Existed {
			if err := bs.Restore(f.Path); err != nil {
				errs = append(errs, err.Error())
			}
		} else {
			os.Remove(f.Path)
		}
	}
	if st.OldHostname != "" && st.OldHostname != st.NewHostname {
		var err error
		if setHostname != nil {
			err = setHostname(ctx, st.OldHostname)
		} else if out, e := run(ctx, "", "hostnamectl", "set-hostname", st.OldHostname); e != nil {
			err = fmt.Errorf("hostnamectl: %s", out)
		}
		if err != nil {
			errs = append(errs, err.Error())
		}
	}
	if out, err := run(ctx, "", "networkctl", "reload"); err != nil {
		errs = append(errs, "networkctl reload: "+out)
	}
	var rerr error
	if len(errs) > 0 {
		rerr = errors.New(strings.Join(errs, "; "))
	}
	if env.AuditLog != "" {
		(&audit.Log{Path: env.AuditLog}).Write(model.Actor{User: "system", IP: "timer"}, "net.rollback",
			map[string]any{"id": id, "reason": why}, rerr, "")
	}
	if err := os.Remove(stateFile); err != nil && !errors.Is(err, os.ErrNotExist) && rerr == nil {
		rerr = err
	}
	return rerr
}

// RecoverOnStart rolls back a change whose deadline passed while nothing
// was running (e.g. the NAS was restarted during the confirmation window
// and the transient timer is gone).
func RecoverOnStart(ctx context.Context, run sysexec.Cmd, env Env, now time.Time) (bool, error) {
	st, err := LoadState(env)
	if err != nil || st == nil || now.Unix() <= st.Deadline {
		return false, err
	}
	return true, Rollback(ctx, run, env, st.ID, nil, "deadline passed while the helper was not running")
}

// InterfaceAddrs lists the IPs on an interface.
func InterfaceAddrs(name string) []string {
	ifc, err := net.InterfaceByName(name)
	if err != nil {
		return nil
	}
	addrs, _ := ifc.Addrs()
	var out []string
	for _, a := range addrs {
		if ipn, ok := a.(*net.IPNet); ok {
			out = append(out, ipn.IP.String())
		}
	}
	return out
}
