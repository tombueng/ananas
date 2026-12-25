// Package clientbackup manages the backup of PCs and Macs to a Kopia
// repository server on this machine. The repository lives in a folder on the
// backup volume; every device gets its own Kopia account (name@clients) with a
// generated password that is shown once. The server is a systemd unit that
// only runs on request. Every Kopia and systemctl call goes through a Runner
// with a fixed argument list (never a shell), so tests use a fake runner.
package clientbackup

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"nasportal/internal/sysexec"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"nasportal/internal/config"
	"nasportal/internal/fsx"
	"nasportal/internal/model"
)

const (
	// Unit is the repository server (installed from hw/sicherung/systemd).
	Unit = "ananas-client-backup.service"
	// Host is the fixed host part of every Kopia account (name@clients).
	Host = "clients"
	// MaxDevices keeps the list readable and the Kopia user list small.
	MaxDevices = 64

	passwordFile = "repo-password"
	stateFile    = "devices.json"
	configFile   = "kopia.config"
	certFile     = "server.crt"
	keyFile      = "server.key"
)

// Runner starts a program with extra environment variables and returns its
// combined output. It never uses a shell.
type Runner func(ctx context.Context, env []string, name string, args ...string) (string, error)

var (
	deviceRe = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,30}[a-z0-9])?$`)
	idRe     = regexp.MustCompile(`^[0-9a-f]{16,64}$`)
)

// ValidDevice reports whether name is a usable device name.
func ValidDevice(name string) bool { return deviceRe.MatchString(name) }

// ValidOS accepts the three systems of the setup scripts and "" (unknown).
func ValidOS(s string) bool { return s == "" || s == "windows" || s == "macos" || s == "linux" }

// Manager is the PC backup. Without Cfg.Enabled every operation refuses.
type Manager struct {
	Cfg    config.ClientBackup
	Run    Runner
	Now    func() time.Time
	Notify func(kind string, data map[string]any)

	mu    sync.Mutex
	cache *listing
}

type deviceRec struct {
	Name    string `json:"name"`
	OS      string `json:"os,omitempty"`
	Created int64  `json:"created"`
	Locked  bool   `json:"locked,omitempty"`
}

type state struct {
	Devices   []deviceRec            `json:"devices"`
	Retention *model.ClientRetention `json:"retention,omitempty"`
	Notified  map[string]bool        `json:"notified,omitempty"`
}

type snapInfo struct {
	user, path string
	end        int64
	size       int64
	id         string
	complete   bool
}

type listing struct {
	at    time.Time
	snaps []snapInfo
}

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Manager) path(name string) string { return filepath.Join(m.Cfg.StateDir, name) }

func (m *Manager) account(name string) string { return name + "@" + Host }

func (m *Manager) enabled() error {
	if !m.Cfg.Enabled {
		return model.Errorf(model.KindUnavailable, "PC backup is switched off ([client_backup] enabled = false)")
	}
	return nil
}

func (m *Manager) kopiaFound() bool {
	st, err := os.Stat(m.Cfg.Kopia)
	return err == nil && st.Mode().IsRegular()
}

func (m *Manager) repoReady() bool {
	if _, err := os.Stat(filepath.Join(m.Cfg.RepoDir, "kopia.repository.f")); err != nil {
		return false
	}
	_, err := os.Stat(m.path(configFile))
	return err == nil
}

func (m *Manager) loadState() (state, error) {
	var st state
	b, err := os.ReadFile(m.path(stateFile))
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(b, &st); err != nil {
		return st, fmt.Errorf("%s: %w", m.path(stateFile), err)
	}
	return st, nil
}

func (m *Manager) saveState(st state) error {
	if err := os.MkdirAll(m.Cfg.StateDir, 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(st, "", "  ")
	return fsx.WriteFileAtomic(m.path(stateFile), append(b, '\n'), 0o600)
}

func (m *Manager) retention(st state) model.ClientRetention {
	if st.Retention != nil {
		return *st.Retention
	}
	return model.ClientRetention{Daily: m.Cfg.KeepDaily, Weekly: m.Cfg.KeepWeekly, Monthly: m.Cfg.KeepMonthly}
}

func (m *Manager) repoPassword() (string, error) {
	b, err := os.ReadFile(m.path(passwordFile))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

// kopia runs Kopia against the repository with the stored password (in the
// environment, never in the argument list).
func (m *Manager) kopia(ctx context.Context, args ...string) (string, error) {
	pw, err := m.repoPassword()
	if err != nil {
		return "", model.Errorf(model.KindUnavailable, "the repository has not been created yet")
	}
	env := []string{"KOPIA_PASSWORD=" + pw, "KOPIA_CHECK_FOR_UPDATES=false"}
	return m.Run(ctx, env, m.Cfg.Kopia, append([]string{"--config-file=" + m.path(configFile)}, args...)...)
}

func redact(s string, secrets ...string) string {
	for _, x := range secrets {
		if x != "" {
			s = strings.ReplaceAll(s, x, "***")
		}
	}
	return s
}

const alphabet = "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"

// NewPassword returns a random password of n characters without look-alikes.
func NewPassword(n int) string {
	var sb strings.Builder
	for i := 0; i < n; i++ {
		v, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			panic(err) // no randomness, no secrets
		}
		sb.WriteByte(alphabet[v.Int64()])
	}
	return sb.String()
}

func isNotFound(s string) bool {
	s = strings.ToLower(s)
	return strings.Contains(s, "not found") || strings.Contains(s, "no such") || strings.Contains(s, "does not exist")
}

// ---------------- repository ----------------

// writeEnv writes the file ananas-client-backup.service reads (root only).
func (m *Manager) writeEnv() error {
	pw, err := m.repoPassword()
	if err != nil {
		return err
	}
	body := fmt.Sprintf("KOPIA_PASSWORD=%s\nKOPIA_CONFIG_PATH=%s\nKOPIA_CHECK_FOR_UPDATES=false\nCB_ADDRESS=%s\nCB_CERT=%s\nCB_KEY=%s\n",
		pw, m.path(configFile), net.JoinHostPort(m.Cfg.Listen, strconv.Itoa(m.Cfg.Port)), m.path(certFile), m.path(keyFile))
	if err := os.MkdirAll(filepath.Dir(m.Cfg.EnvFile), 0o755); err != nil {
		return err
	}
	return fsx.WriteFileAtomic(m.Cfg.EnvFile, []byte(body), 0o600)
}

func (m *Manager) policyArgs(r model.ClientRetention) []string {
	return []string{"policy", "set", "--global", "--keep-latest=5", "--keep-hourly=0",
		"--keep-daily=" + strconv.Itoa(r.Daily), "--keep-weekly=" + strconv.Itoa(r.Weekly),
		"--keep-monthly=" + strconv.Itoa(r.Monthly), "--keep-annual=3"}
}

// Init creates the repository (once) and applies the default retention.
func (m *Manager) Init(ctx context.Context) error {
	if err := m.enabled(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.kopiaFound() {
		return model.Errorf(model.KindUnavailable, "Kopia is not installed (%s)", m.Cfg.Kopia)
	}
	if m.repoReady() {
		return model.Errorf(model.KindConflict, "the repository already exists")
	}
	if st, err := os.Stat(filepath.Dir(m.Cfg.RepoDir)); err != nil || !st.IsDir() {
		return model.Errorf(model.KindInvalid, "the folder %s does not exist (backup volume not mounted?)", filepath.Dir(m.Cfg.RepoDir))
	}
	if err := os.MkdirAll(m.Cfg.StateDir, 0o700); err != nil {
		return err
	}
	if err := os.MkdirAll(m.Cfg.RepoDir, 0o700); err != nil {
		return err
	}
	if _, err := os.Stat(m.path(passwordFile)); err != nil {
		if err := fsx.WriteFileAtomic(m.path(passwordFile), []byte(NewPassword(40)+"\n"), 0o600); err != nil {
			return err
		}
	}
	if _, err := m.kopia(ctx, "repository", "create", "filesystem", "--path="+m.Cfg.RepoDir,
		"--cache-directory="+m.path("cache"), "--no-persist-credentials", "--description=Client backup (ananas)"); err != nil {
		return model.Errorf(model.KindInternal, "creating the repository failed: %v", err)
	}
	st, err := m.loadState()
	if err != nil {
		return err
	}
	if _, err := m.kopia(ctx, m.policyArgs(m.retention(st))...); err != nil {
		return model.Errorf(model.KindInternal, "setting the retention failed: %v", err)
	}
	m.cache = nil
	return m.writeEnv()
}

// SetRetention applies a new policy to the repository (devices pick it up at their next snapshot).
func (m *Manager) SetRetention(ctx context.Context, r model.ClientRetention) error {
	if err := m.enabled(); err != nil {
		return err
	}
	if r.Daily < 1 || r.Daily > 3650 || r.Weekly < 0 || r.Weekly > 520 || r.Monthly < 0 || r.Monthly > 240 {
		return model.Errorf(model.KindInvalid, "retention out of range (daily 1-3650, weekly 0-520, monthly 0-240)")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.repoReady() {
		return model.Errorf(model.KindUnavailable, "the repository has not been created yet")
	}
	if _, err := m.kopia(ctx, m.policyArgs(r)...); err != nil {
		return model.Errorf(model.KindInternal, "setting the retention failed: %v", err)
	}
	st, err := m.loadState()
	if err != nil {
		return err
	}
	st.Retention = &r
	return m.saveState(st)
}

// ---------------- server ----------------

// Fingerprint returns the SHA-256 of the server certificate (hex), "" before the first start.
func (m *Manager) Fingerprint() string {
	b, err := os.ReadFile(m.path(certFile))
	if err != nil {
		return ""
	}
	blk, _ := pem.Decode(b)
	if blk == nil {
		return ""
	}
	if _, err := x509.ParseCertificate(blk.Bytes); err != nil {
		return ""
	}
	sum := sha256.Sum256(blk.Bytes)
	return hex.EncodeToString(sum[:])
}

func (m *Manager) serverURL() string {
	return "https://" + net.JoinHostPort(m.Cfg.ServerHost, strconv.Itoa(m.Cfg.Port))
}

func (m *Manager) serverRunning(ctx context.Context) bool {
	out, _ := m.Run(ctx, nil, "systemctl", "is-active", Unit)
	return strings.TrimSpace(out) == "active"
}

// ServerStart writes the unit's environment and starts it. The server is
// never enabled at boot: it runs only until it is stopped or the machine restarts.
func (m *Manager) ServerStart(ctx context.Context) error {
	if err := m.enabled(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.repoReady() {
		return model.Errorf(model.KindUnavailable, "create the repository first")
	}
	if err := m.writeEnv(); err != nil {
		return err
	}
	if out, err := m.Run(ctx, nil, "systemctl", "start", Unit); err != nil {
		return model.Errorf(model.KindUnavailable, "starting %s failed: %s", Unit, strings.TrimSpace(out))
	}
	return nil
}

// ServerStop stops the server (running backups on devices fail and retry later).
func (m *Manager) ServerStop(ctx context.Context) error {
	if err := m.enabled(); err != nil {
		return err
	}
	if out, err := m.Run(ctx, nil, "systemctl", "stop", Unit); err != nil {
		return model.Errorf(model.KindUnavailable, "stopping %s failed: %s", Unit, strings.TrimSpace(out))
	}
	return nil
}

// ---------------- snapshots ----------------

type kopiaSnap struct {
	ID     string `json:"id"`
	Source struct {
		Host     string `json:"host"`
		UserName string `json:"userName"`
		Path     string `json:"path"`
	} `json:"source"`
	StartTime        string `json:"startTime"`
	EndTime          string `json:"endTime"`
	IncompleteReason string `json:"incompleteReason"`
	RootEntry        struct {
		Summ struct {
			Size int64 `json:"size"`
		} `json:"summ"`
	} `json:"rootEntry"`
}

// ParseSnapshots reads `kopia snapshot list --all --json` and keeps the
// accounts of this repository (host "clients").
func ParseSnapshots(data string) ([]snapInfo, error) {
	var raw []kopiaSnap
	if strings.TrimSpace(data) == "" {
		return nil, nil
	}
	if err := json.Unmarshal([]byte(data), &raw); err != nil {
		return nil, fmt.Errorf("kopia output: %w", err)
	}
	var out []snapInfo
	for _, r := range raw {
		if r.Source.Host != Host {
			continue
		}
		ts := r.EndTime
		if ts == "" {
			ts = r.StartTime
		}
		t, err := time.Parse(time.RFC3339Nano, ts)
		if err != nil {
			continue
		}
		out = append(out, snapInfo{user: r.Source.UserName, path: r.Source.Path, end: t.Unix(),
			size: r.RootEntry.Summ.Size, id: r.ID, complete: r.IncompleteReason == ""})
	}
	return out, nil
}

func (m *Manager) list(ctx context.Context, force bool) ([]snapInfo, error) {
	if !force && m.cache != nil && m.now().Sub(m.cache.at) < time.Minute {
		return m.cache.snaps, nil
	}
	out, err := m.kopia(ctx, "snapshot", "list", "--all", "--json", "--show-identical")
	if err != nil {
		return nil, err
	}
	snaps, err := ParseSnapshots(out)
	if err != nil {
		return nil, err
	}
	m.cache = &listing{at: m.now(), snaps: snaps}
	return snaps, nil
}

// ---------------- overview ----------------

// Overview is what the page and the status file show. force skips the one-minute cache.
func (m *Manager) Overview(ctx context.Context, force bool) model.ClientBackupOverview {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.overview(ctx, force)
}

func (m *Manager) overview(ctx context.Context, force bool) model.ClientBackupOverview {
	o := model.ClientBackupOverview{Enabled: m.Cfg.Enabled, RepoDir: m.Cfg.RepoDir, StaleDays: m.Cfg.StaleDays,
		Devices: []model.ClientBackupDevice{}, Updated: m.now().Unix()}
	o.Server = model.ClientBackupServer{Listen: m.Cfg.Listen, Port: m.Cfg.Port, URL: m.serverURL(), Fingerprint: m.Fingerprint()}
	if !m.Cfg.Enabled {
		return o
	}
	o.KopiaFound = m.kopiaFound()
	o.RepoReady = m.repoReady()
	o.Server.Running = m.serverRunning(ctx)
	st, err := m.loadState()
	if err != nil {
		o.Error = err.Error()
	}
	o.Retention = m.retention(st)
	var snaps []snapInfo
	if o.RepoReady {
		if snaps, err = m.list(ctx, force); err != nil {
			o.Error = redact(err.Error())
		}
	}
	now := m.now().Unix()
	for _, d := range st.Devices {
		dev := model.ClientBackupDevice{Name: d.Name, User: m.account(d.Name), OS: d.OS, Created: d.Created, Locked: d.Locked, AgeDays: -1}
		newest := map[string]snapInfo{} // newest complete snapshot per source path
		for _, s := range snaps {
			if s.user != d.Name {
				continue
			}
			dev.Snapshots++
			if !s.complete {
				continue
			}
			if s.end > dev.LastSnapshot {
				dev.LastSnapshot = s.end
			}
			if p, ok := newest[s.path]; !ok || s.end > p.end {
				newest[s.path] = s
			}
		}
		for _, s := range newest {
			dev.Size += s.size
		}
		limit := int64(m.Cfg.StaleDays) * 86400
		switch {
		case d.Locked:
			dev.State = "locked"
		case dev.LastSnapshot > 0:
			dev.AgeDays = int((now - dev.LastSnapshot) / 86400)
			dev.State = "ok"
			if now-dev.LastSnapshot > limit {
				dev.State = "stale"
			}
		case now-d.Created > limit:
			dev.State = "stale"
		default:
			dev.State = "never"
		}
		if dev.State == "stale" {
			o.Stale++
		}
		o.Devices = append(o.Devices, dev)
	}
	sort.Slice(o.Devices, func(i, j int) bool { return o.Devices[i].Name < o.Devices[j].Name })
	return o
}

// ---------------- devices ----------------

func (m *Manager) invalidate() { m.cache = nil }

func (m *Manager) find(st *state, name string) *deviceRec {
	for i := range st.Devices {
		if st.Devices[i].Name == name {
			return &st.Devices[i]
		}
	}
	return nil
}

func (m *Manager) deviceView(d deviceRec) model.ClientBackupDevice {
	return model.ClientBackupDevice{Name: d.Name, User: m.account(d.Name), OS: d.OS, Created: d.Created, Locked: d.Locked, AgeDays: -1, State: "never"}
}

func (m *Manager) addUser(ctx context.Context, name, pw string) error {
	out, err := m.kopia(ctx, "server", "user", "add", m.account(name), "--user-password="+pw)
	if err != nil {
		return model.Errorf(model.KindInternal, "creating the account failed: %s", redact(out+" "+err.Error(), pw))
	}
	return nil
}

// CreateDevice makes a device with a new Kopia account. The password is returned once.
func (m *Manager) CreateDevice(ctx context.Context, name, osName string) (model.ClientBackupCreated, error) {
	if err := m.enabled(); err != nil {
		return model.ClientBackupCreated{}, err
	}
	if !ValidDevice(name) {
		return model.ClientBackupCreated{}, model.Errorf(model.KindInvalid, "invalid device name (lower-case letters, digits and -, 1 to 32 characters)")
	}
	if !ValidOS(osName) {
		return model.ClientBackupCreated{}, model.Errorf(model.KindInvalid, "unknown system %q", osName)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.repoReady() {
		return model.ClientBackupCreated{}, model.Errorf(model.KindUnavailable, "create the repository first")
	}
	st, err := m.loadState()
	if err != nil {
		return model.ClientBackupCreated{}, err
	}
	if m.find(&st, name) != nil {
		return model.ClientBackupCreated{}, model.Errorf(model.KindConflict, "a device named %q already exists", name)
	}
	if len(st.Devices) >= MaxDevices {
		return model.ClientBackupCreated{}, model.Errorf(model.KindInvalid, "at most %d devices", MaxDevices)
	}
	pw := NewPassword(24)
	if err := m.addUser(ctx, name, pw); err != nil {
		return model.ClientBackupCreated{}, err
	}
	rec := deviceRec{Name: name, OS: osName, Created: m.now().Unix()}
	st.Devices = append(st.Devices, rec)
	if err := m.saveState(st); err != nil {
		return model.ClientBackupCreated{}, err
	}
	m.invalidate()
	return model.ClientBackupCreated{Device: m.deviceView(rec), Password: pw}, nil
}

// ResetPassword gives a device a new password (and unlocks it). The old one stops working
// when the server has refreshed its user list (at most 30 s).
func (m *Manager) ResetPassword(ctx context.Context, name string) (model.ClientBackupCreated, error) {
	if err := m.enabled(); err != nil {
		return model.ClientBackupCreated{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.loadState()
	if err != nil {
		return model.ClientBackupCreated{}, err
	}
	d := m.find(&st, name)
	if d == nil {
		return model.ClientBackupCreated{}, model.Errorf(model.KindNotFound, "no device %q", name)
	}
	pw := NewPassword(24)
	if d.Locked {
		if err := m.addUser(ctx, name, pw); err != nil {
			return model.ClientBackupCreated{}, err
		}
	} else if out, err := m.kopia(ctx, "server", "user", "set", m.account(name), "--user-password="+pw); err != nil {
		return model.ClientBackupCreated{}, model.Errorf(model.KindInternal, "changing the password failed: %s", redact(out+" "+err.Error(), pw))
	}
	d.Locked = false
	if err := m.saveState(st); err != nil {
		return model.ClientBackupCreated{}, err
	}
	return model.ClientBackupCreated{Device: m.deviceView(*d), Password: pw}, nil
}

func (m *Manager) dropUser(ctx context.Context, name string) error {
	out, err := m.kopia(ctx, "server", "user", "delete", m.account(name))
	if err != nil && !isNotFound(out+err.Error()) {
		return model.Errorf(model.KindInternal, "removing the account failed: %s", strings.TrimSpace(out))
	}
	return nil
}

// Lock removes the Kopia account; the snapshots stay. "Unlock" is ResetPassword.
func (m *Manager) Lock(ctx context.Context, name string) error {
	if err := m.enabled(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.loadState()
	if err != nil {
		return err
	}
	d := m.find(&st, name)
	if d == nil {
		return model.Errorf(model.KindNotFound, "no device %q", name)
	}
	if err := m.dropUser(ctx, name); err != nil {
		return err
	}
	d.Locked = true
	return m.saveState(st)
}

// DeleteDevice removes the account and the device from the list; with
// deleteSnapshots also all its snapshots. confirm must equal the device name.
func (m *Manager) DeleteDevice(ctx context.Context, name string, deleteSnapshots bool, confirm string) error {
	if err := m.enabled(); err != nil {
		return err
	}
	if confirm != name {
		return model.Errorf(model.KindInvalid, "confirmation does not match the device name")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.loadState()
	if err != nil {
		return err
	}
	if m.find(&st, name) == nil {
		return model.Errorf(model.KindNotFound, "no device %q", name)
	}
	if err := m.dropUser(ctx, name); err != nil {
		return err
	}
	if deleteSnapshots {
		snaps, err := m.list(ctx, true)
		if err != nil {
			return err
		}
		for _, s := range snaps {
			if s.user != name {
				continue
			}
			if !idRe.MatchString(s.id) {
				return model.Errorf(model.KindInternal, "unexpected snapshot id %q", s.id)
			}
			if out, err := m.kopia(ctx, "snapshot", "delete", s.id, "--delete"); err != nil {
				return model.Errorf(model.KindInternal, "deleting snapshot %s failed: %s", s.id, strings.TrimSpace(out))
			}
		}
	}
	keep := st.Devices[:0]
	for _, d := range st.Devices {
		if d.Name != name {
			keep = append(keep, d)
		}
	}
	st.Devices = keep
	delete(st.Notified, name)
	m.invalidate()
	return m.saveState(st)
}

// ---------------- check (status file and events) ----------------

// statusDevice is one line of the status file.
type statusDevice struct {
	Name         string `json:"name"`
	State        string `json:"state"`
	LastSnapshot int64  `json:"last_snapshot"`
	AgeDays      int    `json:"age_days"`
}

// Status is the content of /run/ananas/client-backup.json (read by Pulse).
type Status struct {
	Updated       int64          `json:"updated"`
	Enabled       bool           `json:"enabled"`
	RepoReady     bool           `json:"repo_ready"`
	ServerRunning bool           `json:"server_running"`
	StaleDays     int            `json:"stale_days"`
	Devices       []statusDevice `json:"devices"`
	StaleCount    int            `json:"stale_count"`
	StaleNames    []string       `json:"stale_names"`
	Error         string         `json:"error,omitempty"`
}

// BuildStatus condenses an overview for the status file.
func BuildStatus(o model.ClientBackupOverview) Status {
	s := Status{Updated: o.Updated, Enabled: o.Enabled, RepoReady: o.RepoReady, ServerRunning: o.Server.Running,
		StaleDays: o.StaleDays, Devices: []statusDevice{}, StaleNames: []string{}, Error: o.Error}
	for _, d := range o.Devices {
		s.Devices = append(s.Devices, statusDevice{d.Name, d.State, d.LastSnapshot, d.AgeDays})
		if d.State == "stale" {
			s.StaleCount++
			s.StaleNames = append(s.StaleNames, d.Name)
		}
	}
	return s
}

// Check refreshes the status file and writes an event when a device becomes
// stale or recovers. It does nothing while the feature is off or the
// repository does not exist.
func (m *Manager) Check(ctx context.Context) error {
	if !m.Cfg.Enabled {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.repoReady() {
		return nil
	}
	o := m.overview(ctx, true)
	st, err := m.loadState()
	if err != nil {
		return err
	}
	changed := false
	for _, d := range o.Devices {
		was := st.Notified[d.Name]
		switch {
		case d.State == "stale" && !was:
			if st.Notified == nil {
				st.Notified = map[string]bool{}
			}
			st.Notified[d.Name] = true
			changed = true
			m.notify("client_backup.stale", map[string]any{"device": d.Name, "age_days": d.AgeDays, "stale_days": o.StaleDays})
		case d.State != "stale" && was:
			delete(st.Notified, d.Name)
			changed = true
			m.notify("client_backup.recovered", map[string]any{"device": d.Name})
		}
	}
	if changed {
		if err := m.saveState(st); err != nil {
			return err
		}
	}
	if m.Cfg.StatusFile == "" {
		return nil
	}
	b, _ := json.Marshal(BuildStatus(o))
	if err := os.MkdirAll(filepath.Dir(m.Cfg.StatusFile), 0o755); err != nil {
		return err
	}
	return fsx.WriteFileAtomic(m.Cfg.StatusFile, append(b, '\n'), 0o644)
}

func (m *Manager) notify(kind string, data map[string]any) {
	if m.Notify != nil {
		m.Notify(kind, data)
	}
}

// ExecRunner is the real Runner: the program is started directly with a fixed
// environment plus env, with a generous time limit for large repositories.
func ExecRunner(ctx context.Context, env []string, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	c := exec.CommandContext(ctx, name, args...)
	c.Env = append(append([]string{}, sysexec.Env...), env...)
	var out bytes.Buffer
	c.Stdout, c.Stderr = &out, &out
	err := c.Run()
	s := strings.TrimSpace(out.String())
	if err != nil {
		if s == "" {
			s = err.Error()
		}
		return s, fmt.Errorf("%s: %s", filepath.Base(name), s)
	}
	return s, nil
}
