package cloudsync

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"nasportal/internal/model"
)

// Status reads everything the page shows. Nothing is changed (apart from the status file for nasmelder).
func (s *Service) Status(ctx context.Context) Status {
	conf := s.loadConf()
	st := s.loadState()
	meta := s.loadMeta()
	now := s.now()
	out := Status{Enabled: true, RAMMB: s.ramMB(), Types: typeSpecs, Remotes: []RemoteView{}, Jobs: []JobView{}, Shares: []ShareInfo{},
		Limits:   Limits{Remotes: MaxRemotes, Jobs: MaxJobs, Patterns: MaxPatterns},
		Defaults: Defaults{Bwlimit: DefaultBwlimit, Transfers: DefaultTransfers, Checkers: DefaultCheckers, MaxDeletePercent: DefaultDeletePct, MaxDeleteFiles: DefaultDeleteFile}}
	out.RAMOK = out.RAMMB >= MinRAMMB
	out.Rclone = RcloneInfo{Path: s.rclone(), Installed: s.rcloneInstalled()}
	if out.Rclone.Installed {
		out.Rclone.Version = s.rcloneVersion(ctx)
	} else {
		out.Rclone.Hint = InstallHint
	}
	used := map[string][]string{}
	for _, j := range st.Jobs {
		used[j.Remote] = append(used[j.Remote], j.Name)
	}
	types := map[string]string{}
	for _, sec := range conf.Sections {
		t, _ := sec.get("type")
		types[sec.Name] = t
		out.Remotes = append(out.Remotes, s.viewRemote(sec, meta[sec.Name], used[sec.Name]))
	}
	sort.Slice(out.Remotes, func(i, j int) bool { return out.Remotes[i].Name < out.Remotes[j].Name })
	shares, list, _ := s.shareMap()
	for _, sh := range list {
		in := ShareInfo{Name: sh.Name, Path: sh.Path, Offered: true}
		if _, f := s.resolveFolder(sh.Name, "", shares); f != nil {
			in.Offered, in.Why = false, f.Code
		}
		out.Shares = append(out.Shares, in)
	}
	for _, j := range st.Jobs {
		out.Jobs = append(out.Jobs, s.viewJob(j, conf, types, now))
	}
	return out
}

func (s *Service) viewJob(j Job, conf *confFile, types map[string]string, now time.Time) JobView {
	v := JobView{Job: j, Target: j.Target(), Problem: []Finding{}}
	v.Last = s.loadLast(j.Name)
	if v.Last != nil && v.Last.Result == "running" && !s.isRunning(j.Name) {
		l := *v.Last // the process is gone: the record is stale
		l.Result = "aborted"
		v.Last = &l
	}
	if d := s.loadDry(j.Name); d != nil {
		v.DryFits, _ = s.dryFits(j, d)
		c := *d
		c.Files = []DryFile{}
		v.Dry = &c
	}
	running := s.isRunning(j.Name)
	switch {
	case running:
		v.State = "running"
	case j.Direction == DirMirror && !j.Armed:
		v.State = "disabled"
	default:
		v.State = "idle"
	}
	v.CanRun = !running && (j.Direction != DirMirror || j.Armed)
	if timerWanted(j) {
		if t := j.Schedule.NextRun(now); !t.IsZero() {
			v.Next = t.Format(time.RFC3339)
		}
	}
	if _, ok := types[j.Remote]; !ok {
		v.Problem = append(v.Problem, fnd("remote_unknown", "name", j.Remote))
		v.CanRun = false
	} else if why := unmanaged(conf.find(j.Remote)); why != "" {
		v.Problem = append(v.Problem, fnd("remote_unmanaged", "name", j.Remote, "why", why))
		v.CanRun = false
	}
	if f := s.checkLocal(j.Local); f != nil {
		v.Problem = append(v.Problem, *f)
		v.CanRun = false
	}
	return v
}

var versionRe = regexp.MustCompile(`rclone v[0-9][0-9A-Za-z.+-]*`)

func (s *Service) rcloneVersion(ctx context.Context) string {
	if s.Run == nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	o, err := s.Run(ctx, "", s.rclone(), "version")
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(versionRe.FindString(o), "rclone ")
}

// DryResult returns the stored dry run of a job with its file list.
func (s *Service) DryResult(name string) (DryRun, error) {
	if !nameRe.MatchString(name) {
		return DryRun{}, model.Errorf(model.KindInvalid, "invalid job name")
	}
	d := s.loadDry(name)
	if d == nil {
		return DryRun{}, model.Errorf(model.KindNotFound, "no dry run of job %s yet", name)
	}
	if d.Files == nil {
		d.Files = []DryFile{}
	}
	return *d, nil
}

// Log returns the log of one run (run "" = the newest) and the list of runs.
func (s *Service) Log(name, run string) (LogView, error) {
	if !nameRe.MatchString(name) {
		return LogView{}, model.Errorf(model.KindInvalid, "invalid job name")
	}
	if _, i := s.loadState().find(name); i < 0 {
		return LogView{}, model.Errorf(model.KindNotFound, "no job %s", name)
	}
	v := LogView{Job: name, Lines: []string{}, Runs: s.runs(name), Running: s.isRunning(name)}
	if run == "" && len(v.Runs) > 0 {
		run = v.Runs[0].ID
	}
	if run != "" {
		if !regexp.MustCompile(`^[0-9]{8}T[0-9]{6}(-[a-z]+)?$`).MatchString(run) {
			return LogView{}, model.Errorf(model.KindInvalid, "invalid run")
		}
		for i := range v.Runs {
			if v.Runs[i].ID == run {
				r := v.Runs[i]
				v.Run = &r
			}
		}
		v.Lines = s.readLog(name, run)
	}
	return v, nil
}

// ---------------------------------------------------------------- test of a connection

var lsdRe = regexp.MustCompile(`^\s*-?\d+\s+\S+\s+\S+\s+-?\d+\s+(.+)$`)

// Test lists the top level of a connection (rclone lsd, 30 seconds at most). The answer holds a shortened message
// without secrets and the first folder names.
func (s *Service) Test(ctx context.Context, name string) (TestResult, error) {
	if !nameRe.MatchString(name) {
		return TestResult{}, model.Errorf(model.KindInvalid, "invalid connection name")
	}
	conf := s.loadConf()
	sec := conf.find(name)
	if sec == nil {
		return TestResult{}, model.Errorf(model.KindNotFound, "no connection %s", name)
	}
	if why := unmanaged(sec); why != "" {
		return TestResult{}, model.Errorf(model.KindInvalid, "the connection %s is not one the portal manages (%s): it is not tested", name, why)
	}
	if !s.rcloneInstalled() {
		return TestResult{}, model.Errorf(model.KindUnavailable, "rclone is missing: %s", InstallHint)
	}
	if s.Run == nil {
		return TestResult{}, model.Errorf(model.KindUnavailable, "no way to run programs")
	}
	meta := s.loadMeta()
	target := name + ":"
	if b := meta[name].Bucket; b != "" {
		target += b
	}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	start := time.Now()
	o, err := s.Run(cctx, "", s.rclone(), "lsd", target, "--max-depth", "1", "--config", ConfPath,
		"--contimeout", "15s", "--timeout", "20s", "--retries", "1", "--low-level-retries", "1",
		"--cache-dir", filepath.Join(s.StateDir, "cloudsync", "cache"))
	res := TestResult{Time: s.now().Unix(), Duration: time.Since(start).Seconds()}
	known := secretValues(sec)
	if err != nil {
		res.Message = Short(Mask(firstLines(o, err), known...), 600)
		if cctx.Err() != nil {
			res.Message = "timeout after 30 seconds"
		}
	} else {
		res.OK = true
		for _, l := range strings.Split(o, "\n") {
			if m := lsdRe.FindStringSubmatch(l); m != nil && len(res.Entries) < 10 {
				res.Entries = append(res.Entries, Short(Mask(strings.TrimSpace(m[1]), known...), 100))
			}
		}
	}
	if res.Entries == nil {
		res.Entries = []string{}
	}
	if s.StateDir != "" {
		s.mu.Lock()
		m := s.loadMeta()
		e := m[name]
		e.LastTest = &res
		m[name] = e
		_ = s.saveMeta(m)
		s.mu.Unlock()
	}
	return res, nil
}

func firstLines(o string, err error) string {
	t := strings.TrimSpace(o)
	if t == "" {
		t = err.Error()
	}
	l := strings.Split(t, "\n")
	if len(l) > 6 {
		l = l[:6]
	}
	return strings.Join(l, "\n")
}

// ---------------------------------------------------------------- status file for nasmelder

type fileJob struct {
	Name       string `json:"name"`
	Direction  string `json:"direction"`
	LastOK     bool   `json:"last_ok"`
	LastResult string `json:"last_result"`
	LastError  string `json:"last_error"`
	LastEnd    int64  `json:"last_end"`
	// Age is the number of seconds since the last run ended (-1: never ran).
	Age      int64  `json:"age"`
	Running  bool   `json:"running"`
	Armed    bool   `json:"armed"`
	Schedule string `json:"schedule"`
}

type fileStatus struct {
	Updated int64     `json:"updated"`
	Enabled bool      `json:"enabled"`
	Jobs    []fileJob `json:"jobs"`
}

// StatusDoc builds the content of the status file.
func (s *Service) StatusDoc() []byte {
	now := s.now()
	doc := fileStatus{Updated: now.Unix(), Enabled: true, Jobs: []fileJob{}}
	for _, j := range s.loadState().Jobs {
		fj := fileJob{Name: j.Name, Direction: j.Direction, LastResult: "never", Age: -1, Armed: j.Armed || j.Direction != DirMirror,
			Running: s.isRunning(j.Name), Schedule: j.Schedule.OnCalendar()}
		if l := s.loadLast(j.Name); l != nil {
			res := l.Result
			if res == "running" && !fj.Running {
				res = "aborted"
			}
			if res != "running" {
				fj.LastResult, fj.LastOK, fj.LastError, fj.LastEnd = res, res == "ok", Short(Mask(l.LastError), 300), l.End
				if l.End > 0 {
					fj.Age = now.Unix() - l.End
				}
			}
		}
		doc.Jobs = append(doc.Jobs, fj)
	}
	b, _ := json.MarshalIndent(doc, "", "  ")
	return append(b, '\n')
}

// WriteStatusFile writes the status file atomically (0644). Errors are not reported: the file is a courtesy.
func (s *Service) writeStatusFile() {
	if s.StatusFile == "" {
		return
	}
	_ = writeAtomic(s.StatusFile, s.StatusDoc(), 0o644)
}

// WriteStatusFile is for the runner and the helper.
func (s *Service) WriteStatusFile() { s.writeStatusFile() }

func (j Job) String() string { return fmt.Sprintf("%s (%s)", j.Name, j.Direction) }
