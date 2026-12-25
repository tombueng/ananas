package logs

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

	"nasportal/internal/jobs"
	"nasportal/internal/model"
	"nasportal/internal/sysexec"
)

// Manager reads the health of the logs and changes the journald limits. Files below Root
// (a test directory in tests), programs through Run (a fake in tests).
type Manager struct {
	// Manage is [logs] manage: without it plan, apply, undo and vacuum are refused.
	Manage bool
	// Root is "/" (empty means "/").
	Root string
	// StateDir is the folder of the root helper; the module uses <StateDir>/logs.
	StateDir string
	Run      sysexec.Cmd
	Now      func() time.Time

	mu sync.Mutex
}

func (m *Manager) root() string {
	if m.Root == "" {
		return "/"
	}
	return m.Root
}
func (m *Manager) p(rel string) string { return filepath.Join(m.root(), rel) }
func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Manager) refuse() error {
	if !m.Manage {
		return unavailable("changing the log settings is switched off ([logs] manage)")
	}
	return nil
}

// ---------------------------------------------------------------- health

// RevertInfo describes the change that "undo" would take back.
type RevertInfo struct {
	Title string `json:"title"`
	Time  int64  `json:"time"`
	User  string `json:"user"`
}

// BigFile is one of the largest files below /var/log (name and size only, never the content).
type BigFile struct {
	Path  string `json:"path"`
	Size  uint64 `json:"size"`
	MTime int64  `json:"mtime"` // unix seconds
}

// Logrotate is the state of logrotate (read only).
type Logrotate struct {
	Installed   bool   `json:"installed"`
	TimerActive string `json:"timer_active,omitempty"` // active, inactive, ...
	LastRun     int64  `json:"last_run,omitempty"`     // unix seconds (time of /var/lib/logrotate/status)
	LastResult  string `json:"last_result,omitempty"`  // success, exit-code, ...
	Configs     int    `json:"configs"`                // files in /etc/logrotate.d
}

// DockerLog is the log driver configuration of the Docker daemon (read only).
type DockerLog struct {
	Present bool   `json:"present"` // /etc/docker/daemon.json exists
	Driver  string `json:"driver"`
	MaxSize string `json:"max_size,omitempty"`
	MaxFile string `json:"max_file,omitempty"`
	// Unbounded: json-file without a size limit: container logs grow without bound.
	Unbounded bool `json:"unbounded"`
}

// JournalHealth is the journal at a glance.
type JournalHealth struct {
	Bytes    uint64 `json:"bytes"`
	Files    int    `json:"files"`
	Archived int    `json:"archived"`
	Conf     Conf   `json:"conf"`
	Min      int    `json:"min_max_use_mib"`
	Max      int    `json:"max_max_use_mib"`
	MinDays  int    `json:"min_days"`
	MaxDays  int    `json:"max_days"`
}

// Health is everything the "health and settings" tab shows.
type Health struct {
	Manage    bool          `json:"manage"`
	Journal   JournalHealth `json:"journal"`
	Files     []BigFile     `json:"files"`
	Logrotate Logrotate     `json:"logrotate"`
	Docker    DockerLog     `json:"docker"`
	Revert    *RevertInfo   `json:"revert,omitempty"`
}

var diskUsageRe = regexp.MustCompile(`take up ([0-9.]+)\s*([KMGTP]?)`)

// ParseDiskUsage reads the output of journalctl --disk-usage.
func ParseDiskUsage(out string) (uint64, bool) {
	m := diskUsageRe.FindStringSubmatch(out)
	if m == nil {
		return 0, false
	}
	v, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0, false
	}
	mult := map[string]float64{"": 1, "K": 1 << 10, "M": 1 << 20, "G": 1 << 30, "T": 1 << 40, "P": 1 << 50}[m[2]]
	return uint64(v * mult), true
}

// TopFiles returns the n largest regular files below dir (symlinks are not followed, at
// most 100000 entries are visited).
func TopFiles(dir, display string, n int) []BigFile {
	var all []BigFile
	visited := 0
	var walk func(d string, depth int)
	walk = func(d string, depth int) {
		ents, err := os.ReadDir(d)
		if err != nil {
			return
		}
		for _, e := range ents {
			if visited++; visited > 100000 {
				return
			}
			full := filepath.Join(d, e.Name())
			if e.Type()&os.ModeSymlink != 0 {
				continue
			}
			if e.IsDir() {
				if depth < 6 {
					walk(full, depth+1)
				}
				continue
			}
			fi, err := e.Info()
			if err != nil || !fi.Mode().IsRegular() {
				continue
			}
			rel, _ := filepath.Rel(dir, full)
			all = append(all, BigFile{Path: filepath.Join(display, rel), Size: uint64(fi.Size()), MTime: fi.ModTime().Unix()})
		}
	}
	walk(dir, 0)
	sort.Slice(all, func(i, j int) bool {
		if all[i].Size != all[j].Size {
			return all[i].Size > all[j].Size
		}
		return all[i].Path < all[j].Path
	})
	if len(all) > n {
		all = all[:n]
	}
	if all == nil {
		all = []BigFile{}
	}
	return all
}

// ReadDockerLog reads /etc/docker/daemon.json below root.
func ReadDockerLog(root string) DockerLog {
	if root == "" {
		root = "/"
	}
	d := DockerLog{Driver: "json-file"}
	b, err := os.ReadFile(filepath.Join(root, "etc/docker/daemon.json"))
	if err == nil {
		d.Present = true
		var j struct {
			Driver string            `json:"log-driver"`
			Opts   map[string]string `json:"log-opts"`
		}
		if json.Unmarshal(b, &j) == nil {
			if j.Driver != "" {
				d.Driver = j.Driver
			}
			d.MaxSize, d.MaxFile = j.Opts["max-size"], j.Opts["max-file"]
		}
	}
	d.Unbounded = d.Driver == "json-file" && d.MaxSize == "" // "local" rotates by itself (100 MB default)
	return d
}

func (m *Manager) readLogrotate(ctx context.Context) Logrotate {
	l := Logrotate{}
	if ents, err := os.ReadDir(m.p("etc/logrotate.d")); err == nil {
		for _, e := range ents {
			if !e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
				l.Configs++
			}
		}
	}
	_, e1 := os.Stat(m.p("etc/logrotate.conf"))
	l.Installed = e1 == nil
	if fi, err := os.Stat(m.p("var/lib/logrotate/status")); err == nil {
		l.LastRun = fi.ModTime().Unix()
	}
	if m.Run != nil && l.Installed {
		out, _ := m.Run(ctx, "", "systemctl", "is-active", "logrotate.timer")
		l.TimerActive = strings.TrimSpace(strings.Split(out, "\n")[0])
		out, err := m.Run(ctx, "", "systemctl", "show", "logrotate.service", "-p", "Result")
		if err == nil {
			if v, ok := strings.CutPrefix(strings.TrimSpace(out), "Result="); ok {
				l.LastResult = v
			}
		}
	}
	return l
}

// Health reads the state of the logs. It never changes anything.
func (m *Manager) Health(ctx context.Context) Health {
	h := Health{Manage: m.Manage}
	files := ListJournalFiles(m.root())
	h.Journal = JournalHealth{Conf: ReadConf(m.root()), Min: MinMaxUseMiB, Max: MaxMaxUseMiB, MinDays: MinDays, MaxDays: MaxDays}
	for _, f := range files {
		h.Journal.Bytes += f.Size
		h.Journal.Files++
		if !f.Active {
			h.Journal.Archived++
		}
	}
	if m.Run != nil {
		if out, err := m.Run(ctx, "", "journalctl", "--disk-usage"); err == nil {
			if n, ok := ParseDiskUsage(out); ok {
				h.Journal.Bytes = n
			}
		}
	}
	h.Files = TopFiles(m.p("var/log"), "/var/log", 10)
	h.Logrotate = m.readLogrotate(ctx)
	h.Docker = ReadDockerLog(m.root())
	if sn, ok := m.loadSnapshot(); ok {
		h.Revert = &RevertInfo{Title: sn.Title, Time: sn.Time, User: sn.User}
	}
	return h
}

// ---------------------------------------------------------------- snapshot

type snapshot struct {
	Time  int64  `json:"time"`
	User  string `json:"user"`
	Title string `json:"title"`
	// Content of the drop-in before the change (nil = it did not exist).
	Content   *string `json:"content"`
	Restarted bool    `json:"restarted"`
}

func (m *Manager) snapshotPath() string { return filepath.Join(m.StateDir, "logs", "last.json") }

func (m *Manager) loadSnapshot() (snapshot, bool) {
	var sn snapshot
	if m.StateDir == "" {
		return sn, false
	}
	b, err := os.ReadFile(m.snapshotPath())
	if err != nil || json.Unmarshal(b, &sn) != nil || sn.Title == "" {
		return snapshot{}, false
	}
	return sn, true
}

func (m *Manager) saveSnapshot(sn snapshot) error {
	if m.StateDir == "" {
		return nil
	}
	b, _ := json.MarshalIndent(sn, "", " ")
	return writeAtomic(m.snapshotPath(), append(b, '\n'), 0o600)
}

func writeAtomic(path string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".ananas-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			os.Remove(name)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, path); err != nil {
		return err
	}
	ok = true
	return nil
}

// ---------------------------------------------------------------- journald limits

func (m *Manager) usage() uint64 {
	var n uint64
	for _, f := range ListJournalFiles(m.root()) {
		n += f.Size
	}
	return n
}

// Plan checks a request and says what Apply would do. It changes nothing.
func (m *Manager) Plan(req Request) (Plan, error) {
	if err := m.refuse(); err != nil {
		return Plan{}, err
	}
	p, _ := PlanChange(ReadConf(m.root()), m.usage(), req)
	return p, nil
}

// Prepare checks a request against the confirmation and returns the runner of the job.
func (m *Manager) Prepare(req Request, confirm, user string) (Plan, jobs.Runner, error) {
	if err := m.refuse(); err != nil {
		return Plan{}, nil, err
	}
	p, _ := PlanChange(ReadConf(m.root()), m.usage(), req)
	if len(p.Blockers) > 0 {
		return p, nil, model.Errorf(model.KindInvalid, "the change is refused: %s", p.Blockers[0].Code)
	}
	if !p.OK {
		return p, nil, model.Errorf(model.KindInvalid, "nothing to do")
	}
	if confirm != p.Confirm {
		return p, nil, model.Errorf(model.KindInvalid, "the confirmation does not match the change (%q)", p.Confirm)
	}
	return p, func(ctx context.Context, emit func(string)) error {
		m.mu.Lock()
		defer m.mu.Unlock()
		p, content := PlanChange(ReadConf(m.root()), m.usage(), req)
		if !p.OK {
			return model.Errorf(model.KindConflict, "the situation changed since the check")
		}
		if p.Confirm != confirm {
			return model.Errorf(model.KindConflict, "the situation changed since the check: %s", p.Confirm)
		}
		sn := snapshot{Time: m.now().Unix(), User: user, Title: p.Title, Restarted: req.Restart}
		if b, err := os.ReadFile(m.p(dropinRel)); err == nil {
			c := string(b)
			sn.Content = &c
		}
		if err := m.saveSnapshot(sn); err != nil {
			return fmt.Errorf("could not keep the previous state: %w", err)
		}
		if req.Reset {
			emit("remove /" + dropinRel)
			if err := os.Remove(m.p(dropinRel)); err != nil && !os.IsNotExist(err) {
				return err
			}
		} else {
			emit("write /" + dropinRel)
			if err := writeAtomic(m.p(dropinRel), []byte(content), 0o644); err != nil {
				return err
			}
		}
		if req.Restart {
			emit("systemctl restart systemd-journald")
			if _, err := m.Run(ctx, "", "systemctl", "restart", "systemd-journald"); err != nil {
				return err
			}
		}
		emit("##progress 100")
		emit("done: " + p.Title)
		return nil
	}, nil
}

// PrepareRevert returns the runner that restores the drop-in as it was before the last change.
func (m *Manager) PrepareRevert(confirm string) (string, jobs.Runner, error) {
	if err := m.refuse(); err != nil {
		return "", nil, err
	}
	sn, ok := m.loadSnapshot()
	if !ok {
		return "", nil, model.Errorf(model.KindNotFound, "there is no change to undo")
	}
	if confirm != sn.Title {
		return sn.Title, nil, model.Errorf(model.KindInvalid, "the confirmation does not match the change (%q)", sn.Title)
	}
	return sn.Title, func(ctx context.Context, emit func(string)) error {
		m.mu.Lock()
		defer m.mu.Unlock()
		sn, ok := m.loadSnapshot()
		if !ok {
			return model.Errorf(model.KindNotFound, "there is no change to undo")
		}
		if sn.Content == nil {
			emit("remove /" + dropinRel)
			if err := os.Remove(m.p(dropinRel)); err != nil && !os.IsNotExist(err) {
				return err
			}
		} else {
			emit("restore /" + dropinRel)
			if err := writeAtomic(m.p(dropinRel), []byte(*sn.Content), 0o644); err != nil {
				return err
			}
		}
		if sn.Restarted {
			emit("systemctl restart systemd-journald")
			if _, err := m.Run(ctx, "", "systemctl", "restart", "systemd-journald"); err != nil {
				return err
			}
		}
		_ = os.Remove(m.snapshotPath())
		emit("##progress 100")
		emit("undone: " + sn.Title)
		return nil
	}, nil
}

// ---------------------------------------------------------------- vacuum

// VacuumPlan shows how much a vacuum would free.
func (m *Manager) VacuumPlan(req VacuumRequest) (VacuumPlan, error) {
	if err := m.refuse(); err != nil {
		return VacuumPlan{}, err
	}
	return PlanVacuum(ListJournalFiles(m.root()), req, m.now()), nil
}

// PrepareVacuum returns the runner of a vacuum (it cannot be undone).
func (m *Manager) PrepareVacuum(req VacuumRequest, confirm string) (VacuumPlan, jobs.Runner, error) {
	p, err := m.VacuumPlan(req)
	if err != nil {
		return p, nil, err
	}
	if len(p.Blockers) > 0 {
		return p, nil, model.Errorf(model.KindInvalid, "the vacuum is refused: %s", p.Blockers[0].Code)
	}
	if confirm != p.Confirm {
		return p, nil, model.Errorf(model.KindInvalid, "the confirmation does not match the change (%q)", p.Confirm)
	}
	return p, func(ctx context.Context, emit func(string)) error {
		m.mu.Lock()
		defer m.mu.Unlock()
		args := append([]string{}, vacuumArgs(req)...)
		emit("journalctl " + strings.Join(args, " "))
		out, err := m.Run(ctx, "", "journalctl", args...)
		for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
			if l != "" {
				emit(l)
			}
		}
		if err != nil {
			return err
		}
		emit("##progress 100")
		emit("done: " + p.Title)
		return nil
	}, nil
}
