package cloudsync

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
)

func readFile(p string) ([]byte, error) { return os.ReadFile(p) }

func removeFile(p string) error {
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func (s *Service) dir() string                 { return filepath.Join(s.StateDir, "cloudsync") }
func (s *Service) jobsPath() string            { return filepath.Join(s.dir(), "jobs.json") }
func (s *Service) metaPath() string            { return filepath.Join(s.dir(), "remotes.json") }
func (s *Service) runsDir(j string) string     { return filepath.Join(s.dir(), "runs", j) }
func (s *Service) dryPath(j string) string     { return filepath.Join(s.dir(), "dryrun", j+".json") }
func (s *Service) lockPath(j string) string    { return filepath.Join(s.dir(), "locks", j+".lock") }
func (s *Service) triggerPath(j string) string { return filepath.Join(s.dir(), "trigger-"+j) }
func (s *Service) homeDir() string             { return filepath.Join(s.dir(), "home") }

// loadState reads the jobs; a missing file is an empty state.
func (s *Service) loadState() State {
	st := State{Version: 1, Jobs: []Job{}}
	if s.StateDir == "" {
		return st
	}
	b, err := os.ReadFile(s.jobsPath())
	if err != nil || json.Unmarshal(b, &st) != nil {
		return State{Version: 1, Jobs: []Job{}}
	}
	if st.Jobs == nil {
		st.Jobs = []Job{}
	}
	sort.Slice(st.Jobs, func(i, j int) bool { return st.Jobs[i].Name < st.Jobs[j].Name })
	return st
}

func (s *Service) saveState(st State) error {
	if s.StateDir == "" {
		return fmt.Errorf("no state folder")
	}
	st.Version = 1
	sort.Slice(st.Jobs, func(i, j int) bool { return st.Jobs[i].Name < st.Jobs[j].Name })
	b, _ := json.MarshalIndent(st, "", " ")
	return writeAtomic(s.jobsPath(), append(b, '\n'), 0o600)
}

func (st State) find(name string) (Job, int) {
	for i, j := range st.Jobs {
		if j.Name == name {
			return j, i
		}
	}
	return Job{}, -1
}

func (s *Service) loadMeta() map[string]RemoteMeta {
	m := map[string]RemoteMeta{}
	if s.StateDir == "" {
		return m
	}
	b, err := os.ReadFile(s.metaPath())
	if err != nil || json.Unmarshal(b, &m) != nil || m == nil {
		return map[string]RemoteMeta{}
	}
	return m
}

func (s *Service) saveMeta(m map[string]RemoteMeta) error {
	if s.StateDir == "" {
		return nil
	}
	b, _ := json.MarshalIndent(m, "", " ")
	return writeAtomic(s.metaPath(), append(b, '\n'), 0o600)
}

// ---------------------------------------------------------------- run records and logs

func (s *Service) lastPath(j string) string { return filepath.Join(s.runsDir(j), "last.json") }

func (s *Service) loadLast(j string) *RunRecord {
	b, err := os.ReadFile(s.lastPath(j))
	if err != nil {
		return nil
	}
	var r RunRecord
	if json.Unmarshal(b, &r) != nil || r.ID == "" {
		return nil
	}
	return &r
}

func (s *Service) saveRun(j string, r RunRecord) error {
	b, _ := json.MarshalIndent(r, "", " ")
	b = append(b, '\n')
	if err := writeAtomic(filepath.Join(s.runsDir(j), r.ID+".json"), b, 0o600); err != nil {
		return err
	}
	if r.Mode != "run" {
		return nil // a dry run does not replace "the last run"
	}
	return writeAtomic(s.lastPath(j), b, 0o600)
}

func (s *Service) logPath(j, id string) string { return filepath.Join(s.runsDir(j), id+".log") }

func (s *Service) writeLog(j, id string, lines []string) {
	data := strings.Join(lines, "\n")
	if data != "" {
		data += "\n"
	}
	_ = writeAtomic(s.logPath(j, id), []byte(data), 0o600)
}

func (s *Service) readLog(j, id string) []string {
	f, err := os.Open(s.logPath(j, id))
	if err != nil {
		return []string{}
	}
	defer f.Close()
	var out []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		out = append(out, sc.Text())
	}
	if len(out) > LogLines {
		out = out[len(out)-LogLines:]
	}
	if out == nil {
		out = []string{}
	}
	return out
}

// runs lists the records of a job, newest first.
func (s *Service) runs(j string) []RunRecord {
	es, err := os.ReadDir(s.runsDir(j))
	if err != nil {
		return []RunRecord{}
	}
	var out []RunRecord
	for _, e := range es {
		n := e.Name()
		if !strings.HasSuffix(n, ".json") || n == "last.json" {
			continue
		}
		b, err := os.ReadFile(filepath.Join(s.runsDir(j), n))
		var r RunRecord
		if err != nil || json.Unmarshal(b, &r) != nil || r.ID == "" {
			continue
		}
		out = append(out, r)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].ID > out[b].ID })
	if out == nil {
		out = []RunRecord{}
	}
	return out
}

// pruneRuns keeps the newest KeptRuns records and logs.
func (s *Service) pruneRuns(j string) {
	rs := s.runs(j)
	for i := KeptRuns; i < len(rs); i++ {
		_ = removeFile(filepath.Join(s.runsDir(j), rs[i].ID+".json"))
		_ = removeFile(s.logPath(j, rs[i].ID))
	}
}

func (s *Service) loadDry(j string) *DryRun {
	b, err := os.ReadFile(s.dryPath(j))
	if err != nil {
		return nil
	}
	var d DryRun
	if json.Unmarshal(b, &d) != nil || d.Job == "" {
		return nil
	}
	return &d
}

func (s *Service) saveDry(d DryRun) error {
	b, _ := json.MarshalIndent(d, "", " ")
	return writeAtomic(s.dryPath(d.Job), append(b, '\n'), 0o600)
}

// forgetJob removes everything the module keeps for a job.
func (s *Service) forgetJob(j string) {
	_ = os.RemoveAll(s.runsDir(j))
	_ = removeFile(s.dryPath(j))
	_ = removeFile(s.lockPath(j))
	_ = removeFile(s.triggerPath(j))
}

// ---------------------------------------------------------------- lock

// lockFile is held (exclusive flock) while a job runs. The kernel drops it when the process dies.
type lockFile struct{ f *os.File }

func (s *Service) acquire(j string, wait time.Duration) (*lockFile, error) {
	if err := os.MkdirAll(filepath.Dir(s.lockPath(j)), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(s.lockPath(j), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(wait)
	for {
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
			return &lockFile{f}, nil
		}
		if time.Now().After(deadline) {
			f.Close()
			return nil, fmt.Errorf("job %s is already running", j)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (l *lockFile) release() {
	if l != nil && l.f != nil {
		_ = syscall.Flock(int(l.f.Fd()), syscall.LOCK_UN)
		l.f.Close()
	}
}

// isRunning: some process holds the lock of the job.
func (s *Service) isRunning(j string) bool {
	f, err := os.OpenFile(s.lockPath(j), os.O_RDONLY, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB); err != nil {
		return true
	}
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return false
}
