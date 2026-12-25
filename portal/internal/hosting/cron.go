package hosting

// Cron jobs of a site (docs/admin/hosting.md, "Cron"). A job is a command line
// run inside the site's container with "docker exec ... timeout <n> sh -c <command>",
// never on the host. CronTick starts due jobs every minute; a job that is still
// running is not started twice. The last 50 output lines and 20 runs are kept.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"nasportal/internal/model"
)

// Limits of the cron feature.
const (
	MaxCronJobs        = 20
	MaxCronCommand     = 500
	DefaultCronTimeout = 300  // seconds
	MaxCronTimeout     = 3600 // seconds
	MinCronTimeout     = 5
	CronRunsKept       = 20
	CronLinesKept      = 50
	cronLineMax        = 400
)

// CronJob is one scheduled command of a site.
type CronJob struct {
	// ID is generated when empty; it keys the run history.
	ID string `json:"id"`
	// Schedule: five fields (minute hour day-of-month month day-of-week) or @hourly, @daily, @weekly, @monthly, @yearly.
	Schedule string `json:"schedule"`
	Command  string `json:"command"`
	Enabled  bool   `json:"enabled"`
	// TimeoutSeconds ends the command; 0 = DefaultCronTimeout.
	TimeoutSeconds int `json:"timeout_seconds,omitempty"`
}

// Timeout returns the effective timeout.
func (j CronJob) Timeout() time.Duration {
	if j.TimeoutSeconds <= 0 {
		return DefaultCronTimeout * time.Second
	}
	return time.Duration(j.TimeoutSeconds) * time.Second
}

// Run states.
const (
	CronOK      = "ok"
	CronFailed  = "failed"
	CronTimeout = "timeout"
	CronError   = "error"   // the command could not be started
	CronSkipped = "skipped" // the previous run was still active or the site was not running
)

// CronRun is the record of one run.
type CronRun struct {
	Job      string   `json:"job"`
	Started  string   `json:"started"` // RFC 3339
	Seconds  float64  `json:"seconds"`
	Status   string   `json:"status"`
	ExitCode int      `json:"exit_code"`
	Trigger  string   `json:"trigger"` // schedule | manual
	Output   []string `json:"output"`
	Error    string   `json:"error,omitempty"`
	// Count is how many consecutive skipped runs this record stands for.
	Count int `json:"count,omitempty"`
}

// ---------------- schedule ----------------

// Schedule is a parsed five-field cron expression.
type Schedule struct {
	min, hour, dom, mon, dow uint64
	domStar, dowStar         bool
}

var cronMacros = map[string]string{
	"@hourly": "0 * * * *", "@daily": "0 0 * * *", "@midnight": "0 0 * * *",
	"@weekly": "0 0 * * 0", "@monthly": "0 0 1 * *", "@yearly": "0 0 1 1 *", "@annually": "0 0 1 1 *",
}

// ParseSchedule parses "m h dom mon dow" (numbers, lists a,b, ranges a-b, steps */n and a-b/n;
// day of week 0-7, both 0 and 7 are Sunday) or one of the macros.
func ParseSchedule(s string) (Schedule, error) {
	s = strings.TrimSpace(s)
	if m, ok := cronMacros[strings.ToLower(s)]; ok {
		s = m
	}
	f := strings.Fields(s)
	if len(f) != 5 {
		return Schedule{}, model.Errorf(model.KindInvalid, "schedule %q must have five fields (minute hour day month weekday) or be @hourly, @daily, @weekly, @monthly or @yearly", s)
	}
	var sc Schedule
	var err error
	if sc.min, _, err = cronField(f[0], 0, 59); err != nil {
		return Schedule{}, fieldErr("minute", err)
	}
	if sc.hour, _, err = cronField(f[1], 0, 23); err != nil {
		return Schedule{}, fieldErr("hour", err)
	}
	if sc.dom, sc.domStar, err = cronField(f[2], 1, 31); err != nil {
		return Schedule{}, fieldErr("day of month", err)
	}
	if sc.mon, _, err = cronField(f[3], 1, 12); err != nil {
		return Schedule{}, fieldErr("month", err)
	}
	if sc.dow, sc.dowStar, err = cronField(f[4], 0, 7); err != nil {
		return Schedule{}, fieldErr("day of week", err)
	}
	if sc.dow&(1<<7) != 0 {
		sc.dow |= 1
	}
	sc.dow &^= 1 << 7
	return sc, nil
}

func fieldErr(name string, err error) error {
	return model.Errorf(model.KindInvalid, "schedule, %s: %v", name, err)
}

var cronNumRe = regexp.MustCompile(`^[0-9]{1,2}$`)

// cronField parses one field into a bit set; star is true for a plain "*" or "*/n".
func cronField(f string, lo, hi int) (bits uint64, star bool, err error) {
	star = strings.HasPrefix(f, "*")
	for _, part := range strings.Split(f, ",") {
		step := 1
		rng := part
		if a, b, ok := strings.Cut(part, "/"); ok {
			rng = a
			if !cronNumRe.MatchString(b) {
				return 0, false, fmt.Errorf("bad step in %q", part)
			}
			step, _ = strconv.Atoi(b)
			if step < 1 {
				return 0, false, fmt.Errorf("the step in %q must be at least 1", part)
			}
		}
		from, to := lo, hi
		switch {
		case rng == "*":
		case strings.Contains(rng, "-"):
			a, b, _ := strings.Cut(rng, "-")
			if !cronNumRe.MatchString(a) || !cronNumRe.MatchString(b) {
				return 0, false, fmt.Errorf("bad range %q (only numbers are accepted)", part)
			}
			from, _ = strconv.Atoi(a)
			to, _ = strconv.Atoi(b)
		case cronNumRe.MatchString(rng):
			from, _ = strconv.Atoi(rng)
			to = from
			if strings.Contains(part, "/") {
				to = hi
			}
		default:
			return 0, false, fmt.Errorf("%q is not a number, range or *", part)
		}
		if from < lo || to > hi || from > to {
			return 0, false, fmt.Errorf("%q is outside %d-%d", part, lo, hi)
		}
		for v := from; v <= to; v += step {
			bits |= 1 << uint(v)
		}
	}
	if bits == 0 {
		return 0, false, fmt.Errorf("no value")
	}
	return bits, star, nil
}

// Matches reports whether the minute of t (in t's location) is a run time. As in
// classic cron, when both day of month and day of week are restricted, either matches.
func (sc Schedule) Matches(t time.Time) bool {
	if sc.min&(1<<uint(t.Minute())) == 0 || sc.hour&(1<<uint(t.Hour())) == 0 || sc.mon&(1<<uint(t.Month())) == 0 {
		return false
	}
	domOK := sc.dom&(1<<uint(t.Day())) != 0
	dowOK := sc.dow&(1<<uint(t.Weekday())) != 0
	switch {
	case sc.domStar || sc.dowStar:
		return domOK && dowOK
	default:
		return domOK || dowOK
	}
}

// ---------------- validation ----------------

var cronIDRe = regexp.MustCompile(`^[a-z0-9]{3,16}$`)

func newCronID() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ValidCronCommand checks the command line: 1 to 500 characters, no control characters except tab.
func ValidCronCommand(c string) error {
	if strings.TrimSpace(c) == "" {
		return model.Errorf(model.KindInvalid, "the cron command is empty")
	}
	if utf8.RuneCountInString(c) > MaxCronCommand {
		return model.Errorf(model.KindInvalid, "the cron command is longer than %d characters", MaxCronCommand)
	}
	if !utf8.ValidString(c) {
		return model.Errorf(model.KindInvalid, "the cron command is not valid UTF-8")
	}
	for _, r := range c {
		if r < 0x20 && r != '\t' || r == 0x7f {
			return model.Errorf(model.KindInvalid, "the cron command must be one line without control characters")
		}
	}
	return nil
}

// NormalizeCron checks the list, trims it and gives new jobs an ID.
func NormalizeCron(in []CronJob) ([]CronJob, error) {
	if len(in) > MaxCronJobs {
		return nil, model.Errorf(model.KindInvalid, "at most %d cron jobs per site", MaxCronJobs)
	}
	out := make([]CronJob, 0, len(in))
	seen := map[string]bool{}
	for _, j := range in {
		j.Schedule = strings.TrimSpace(j.Schedule)
		j.Command = strings.TrimSpace(j.Command)
		if _, err := ParseSchedule(j.Schedule); err != nil {
			return nil, err
		}
		if err := ValidCronCommand(j.Command); err != nil {
			return nil, err
		}
		if j.TimeoutSeconds != 0 && (j.TimeoutSeconds < MinCronTimeout || j.TimeoutSeconds > MaxCronTimeout) {
			return nil, model.Errorf(model.KindInvalid, "the cron timeout must be between %d and %d seconds", MinCronTimeout, MaxCronTimeout)
		}
		if j.ID == "" {
			for {
				j.ID = newCronID()
				if !seen[j.ID] {
					break
				}
			}
		}
		if !cronIDRe.MatchString(j.ID) {
			return nil, model.Errorf(model.KindInvalid, "invalid cron job ID %q", j.ID)
		}
		if seen[j.ID] {
			return nil, model.Errorf(model.KindInvalid, "duplicate cron job ID %q", j.ID)
		}
		seen[j.ID] = true
		out = append(out, j)
	}
	return out, nil
}

// ---------------- state ----------------

type cronState struct {
	mu      sync.Mutex
	running map[string]bool      // site/job
	last    time.Time            // last minute that CronDue looked at
	runs    map[string][]CronRun // site -> runs (memory copy of the file)
	loaded  map[string]bool
	wg      sync.WaitGroup
}

func cronKey(site, job string) string { return site + "/" + job }

func (s *Service) cronFile(site string) string {
	if s.CronDir == "" {
		return ""
	}
	return filepath.Join(s.CronDir, site+".json")
}

// loadRunsLocked fills the memory copy from the file once.
func (s *Service) loadRunsLocked(site string) {
	c := &s.cron
	if c.runs == nil {
		c.runs, c.loaded = map[string][]CronRun{}, map[string]bool{}
	}
	if c.loaded[site] {
		return
	}
	c.loaded[site] = true
	if p := s.cronFile(site); p != "" {
		if b, err := os.ReadFile(p); err == nil {
			var runs []CronRun
			if json.Unmarshal(b, &runs) == nil {
				c.runs[site] = runs
			}
		}
	}
}

func (s *Service) saveRunsLocked(site string) {
	p := s.cronFile(site)
	if p == "" {
		return
	}
	b, err := json.Marshal(s.cron.runs[site])
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".cron-*")
	if err != nil {
		return
	}
	defer os.Remove(tmp.Name())
	_ = tmp.Chmod(0o640)
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return
	}
	if tmp.Close() == nil {
		_ = os.Rename(tmp.Name(), p)
	}
}

// addRun appends a run and keeps the newest CronRunsKept runs of the job. A skipped run
// directly after another skipped run of the same job only counts up.
func (s *Service) addRun(site string, r CronRun) {
	c := &s.cron
	c.mu.Lock()
	defer c.mu.Unlock()
	s.loadRunsLocked(site)
	runs := c.runs[site]
	if r.Status == CronSkipped {
		for i := len(runs) - 1; i >= 0; i-- {
			if runs[i].Job != r.Job {
				continue
			}
			if runs[i].Status == CronSkipped && runs[i].Error == r.Error {
				if runs[i].Count == 0 {
					runs[i].Count = 1
				}
				runs[i].Count++
				runs[i].Started = r.Started
				c.runs[site] = runs
				s.saveRunsLocked(site)
				return
			}
			break
		}
	}
	runs = append(runs, r)
	// keep CronRunsKept per job
	n := 0
	keep := make([]CronRun, 0, len(runs))
	for i := len(runs) - 1; i >= 0; i-- {
		if runs[i].Job == r.Job {
			n++
			if n > CronRunsKept {
				continue
			}
		}
		keep = append(keep, runs[i])
	}
	for i, j := 0, len(keep)-1; i < j; i, j = i+1, j-1 {
		keep[i], keep[j] = keep[j], keep[i]
	}
	c.runs[site] = keep
	s.saveRunsLocked(site)
}

// cronForget drops the run history of a deleted site.
func (s *Service) cronForget(site string) {
	c := &s.cron
	c.mu.Lock()
	delete(c.runs, site)
	delete(c.loaded, site)
	c.mu.Unlock()
	if p := s.cronFile(site); p != "" {
		_ = os.Remove(p)
	}
}

// CronRuns returns the recorded runs of a site, newest first.
func (s *Service) CronRuns(ctx context.Context, actor model.Actor, id string) ([]CronRun, error) {
	a, err := s.accessOf(actor)
	if err != nil {
		return nil, err
	}
	if _, _, err := s.siteFor(a, id); err != nil {
		return nil, err
	}
	c := &s.cron
	c.mu.Lock()
	defer c.mu.Unlock()
	s.loadRunsLocked(id)
	// stored oldest first
	out := make([]CronRun, 0, len(c.runs[id]))
	for i := len(c.runs[id]) - 1; i >= 0; i-- {
		out = append(out, c.runs[id][i])
	}
	return out, nil
}

// ---------------- running ----------------

// cronContainer is the container the commands run in: php-fpm for PHP, the web container otherwise.
func cronContainer(site Site, slot string) string {
	p := site.Project(slot)
	if site.Runtime == "php" {
		return p + "-php"
	}
	return p
}

// cronArgv wraps the command in busybox "timeout" so that it also ends inside the
// container when the time is up (killing the docker client alone would leave it running).
func cronArgv(j CronJob) []string {
	return []string{"timeout", "-k", "10", strconv.Itoa(int(j.Timeout() / time.Second)), "sh", "-c", j.Command}
}

func tailLines(out string, n int) []string {
	out = strings.ReplaceAll(strings.TrimRight(out, "\r\n"), "\r\n", "\n")
	if out == "" {
		return []string{}
	}
	l := strings.Split(out, "\n")
	if len(l) > n {
		l = l[len(l)-n:]
	}
	for i, x := range l {
		x = strings.TrimRight(x, "\r")
		if utf8.RuneCountInString(x) > cronLineMax {
			x = string([]rune(x)[:cronLineMax]) + "…"
		}
		l[i] = x
	}
	return l
}

// RunCron runs one job of a running site and records the run. A job that is still
// running is skipped. The returned error is non-nil when the run failed (so a manual run shows it).
func (s *Service) RunCron(ctx context.Context, emit func(string), siteID, jobID, trigger string) error {
	cur, err := s.get(siteID)
	if err != nil {
		return err
	}
	var job CronJob
	found := false
	for _, j := range cur.Cron {
		if j.ID == jobID {
			job, found = j, true
		}
	}
	if !found {
		return model.Errorf(model.KindNotFound, "no cron job %q on site %s", jobID, siteID)
	}
	now := s.now()
	rec := CronRun{Job: jobID, Started: nowRFC(now), Trigger: trigger, Output: []string{}}
	if cur.State != StateRunning || cur.Slot == "" {
		rec.Status, rec.Error = CronSkipped, "the site is not running"
		s.addRun(siteID, rec)
		emit("skipped: the site is not running")
		return model.Errorf(model.KindBusy, "the site is not running")
	}
	c := &s.cron
	key := cronKey(siteID, jobID)
	c.mu.Lock()
	if c.running == nil {
		c.running = map[string]bool{}
	}
	if c.running[key] {
		c.mu.Unlock()
		rec.Status, rec.Error = CronSkipped, "the previous run is still active"
		s.addRun(siteID, rec)
		emit("skipped: the previous run is still active")
		return model.Errorf(model.KindBusy, "the previous run is still active")
	}
	c.running[key] = true
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.running, key)
		c.mu.Unlock()
	}()

	emit(fmt.Sprintf("running in %s (timeout %s): %s", cronContainer(cur, cur.Slot), job.Timeout(), job.Command))
	started := time.Now()
	rctx, cancel := context.WithTimeout(ctx, job.Timeout()+30*time.Second)
	res, err := s.Engine.Exec(rctx, cronContainer(cur, cur.Slot), cronArgv(job))
	cancel()
	rec.Seconds = float64(int(time.Since(started).Seconds()*10)) / 10
	rec.ExitCode = res.ExitCode
	rec.Output = tailLines(res.Output, CronLinesKept)
	for _, l := range rec.Output {
		emit(l)
	}
	switch {
	case err != nil:
		rec.Status, rec.Error = CronError, err.Error()
		if errors.Is(err, context.DeadlineExceeded) {
			rec.Status, rec.Error = CronTimeout, "the command did not end in time"
		}
	case res.ExitCode == 124 || res.ExitCode == 137:
		rec.Status, rec.Error = CronTimeout, fmt.Sprintf("stopped after %s", job.Timeout())
	case res.ExitCode != 0:
		rec.Status, rec.Error = CronFailed, fmt.Sprintf("exit code %d", res.ExitCode)
	default:
		rec.Status = CronOK
	}
	s.addRun(siteID, rec)
	if rec.Status != CronOK {
		emit("error: " + rec.Error)
		return errors.New(rec.Error)
	}
	emit("done")
	return nil
}

// CronTask is one due job.
type CronTask struct{ Site, Job string }

// CronDue lists the jobs that are due at now, looking at every minute since the last call
// (at most ten, so a short pause of the helper does not lose a run). Each job appears once.
func (s *Service) CronDue(now time.Time) []CronTask {
	now = now.Truncate(time.Minute)
	c := &s.cron
	c.mu.Lock()
	from := now
	if !c.last.IsZero() && c.last.Before(now) {
		from = c.last.Add(time.Minute)
		if now.Sub(from) > 10*time.Minute {
			from = now.Add(-10 * time.Minute)
		}
	}
	if c.last.IsZero() || now.After(c.last) {
		c.last = now
	}
	c.mu.Unlock()
	st, err := s.Store.Load()
	if err != nil {
		return nil
	}
	var out []CronTask
	for _, x := range st.Sites {
		if x.State != StateRunning || x.Slot == "" {
			continue
		}
		for _, j := range x.Cron {
			if !j.Enabled {
				continue
			}
			sc, err := ParseSchedule(j.Schedule)
			if err != nil {
				continue
			}
			for t := from; !t.After(now); t = t.Add(time.Minute) {
				if sc.Matches(t) {
					out = append(out, CronTask{x.ID, j.ID})
					break
				}
			}
		}
	}
	return out
}

// CronTick starts the due jobs in the background (the helper calls it every minute).
func (s *Service) CronTick(ctx context.Context, now time.Time) int {
	tasks := s.CronDue(now)
	for _, t := range tasks {
		t := t
		s.cron.wg.Add(1)
		go func() {
			defer s.cron.wg.Done()
			_ = s.RunCron(ctx, func(string) {}, t.Site, t.Job, "schedule")
		}()
	}
	return len(tasks)
}

// CronWait waits for the background runs (tests, shutdown).
func (s *Service) CronWait() { s.cron.wg.Wait() }

func (s *Service) prepareCronRun(a access, r Request) (Plan, error) {
	cur, _, err := s.siteFor(a, r.ID)
	if err != nil {
		return Plan{}, err
	}
	var found bool
	for _, j := range cur.Cron {
		if j.ID == r.Job {
			found = true
		}
	}
	if !found {
		return Plan{}, model.Errorf(model.KindNotFound, "no cron job %q on site %s", r.Job, cur.ID)
	}
	if cur.State != StateRunning {
		return Plan{}, model.Errorf(model.KindBusy, "the site is not running (%s)", cur.State)
	}
	id, job := cur.ID, r.Job
	// not the site lock: a cron run must not block updates for its whole duration, and a run
	// of the same job is refused by RunCron itself
	return Plan{Title: "Website " + id + ": cron " + job, Lock: "hosting-cron:" + id + ":" + job, Target: id,
		Run: func(ctx context.Context, emit func(string)) error { return s.RunCron(ctx, emit, id, job, "manual") }}, nil
}
