package backup

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"ananas-chronik/internal/config"
	"ananas-chronik/internal/legacy"
	"ananas-chronik/internal/store"
)

const (
	kindRun = "backup.run"
	days    = 31
	// the rate is measured over this span
	rateWindow = 30 * 60
)

// Service collects and shows the backups.
type Service struct {
	Store *store.Store
	Cfg   *config.Config
	// Root is put in front of all paths (tests).
	Root string
	Host string
	// Systemctl runs "systemctl show ...".
	Systemctl func(ctx context.Context, args ...string) (string, error)
	// Tc reads the queue of an interface (throttle); nil = the real "tc".
	Tc func(ctx context.Context, dev string) (string, error)

	mu      sync.Mutex
	tcCache map[string]tcRemember
	samples map[string][]probe
	read    map[string]string // .runs: last state read (time/size)
}

type probe struct {
	key                 string
	asOf                int64
	read, unchanged, up int64
}

// Systemctl is the real execution, with times in UTC.
func Systemctl(ctx context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "systemctl", args...)
	cmd.Env = []string{"TZ=UTC", "LC_ALL=C", "PATH=/usr/bin:/bin"}
	b, err := cmd.Output()
	return string(b), err
}

type job struct {
	name, target string
}

var descriptionRe = regexp.MustCompile(`(?m)^Description=(?:Sicherung|Backup) .+ \(Kopia (?:nach|to) (.+)\)\s*$`)

func (d *Service) jobs() []job {
	units, _ := filepath.Glob(d.Root + "/etc/systemd/system/kopia-*.service")
	var out []job
	for _, u := range units {
		b, err := os.ReadFile(u)
		if err != nil {
			continue
		}
		if m := descriptionRe.FindStringSubmatch(string(b)); m != nil {
			n := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(u), "kopia-"), ".service")
			out = append(out, job{n, m[1]})
		}
	}
	return out
}

// firstExisting returns dir/prefix+suffix for the first suffix whose file
// exists; when none exists, the path of the first suffix.
func firstExisting(prefix string, suffixes []string) string {
	for _, sx := range suffixes {
		if _, err := os.Stat(prefix + sx); err == nil {
			return prefix + sx
		}
	}
	return prefix + suffixes[0]
}

// lib is /var/lib/kopia/<job>.<suffix>; pass the new suffix first, then the old one.
func (d *Service) lib(a string, suffixes ...string) string {
	return firstExisting(d.Root+"/var/lib/kopia/"+a+".", suffixes)
}

// run is /run/kopia/kopia-<job>.<suffix>; pass the new suffix first, then the old one.
func (d *Service) run(a string, suffixes ...string) string {
	return firstExisting(d.Root+"/run/kopia/kopia-"+a+".", suffixes)
}

func text(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(b)
}

// Collect adopts new runs into the database and remembers the progress
// of running jobs (for the rate).
func (d *Service) Collect() {
	for _, a := range d.jobs() {
		if err := d.adopt(a.name); err != nil {
			log.Printf("backup %s: %v", a.name, err)
		}
		d.measureProgress(a.name)
	}
}

func (d *Service) adopt(a string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.read == nil {
		d.read = map[string]string{}
	}
	var runs []Run
	asOf := ""
	if st, err := os.Stat(d.lib(a, "runs", "laeufe")); err == nil {
		asOf = fmt.Sprint(st.ModTime().UnixNano(), "/", st.Size())
		if d.read[a] != asOf {
			b, err := os.ReadFile(d.lib(a, "runs", "laeufe"))
			if err != nil {
				return err
			}
			runs = ParseRuns(string(b))
		}
	}

	// adopt the old history file once (only runs before the first new one); the settings keys "sicherung.<job>.verlauf|bis" are stored data
	marker := "sicherung." + a + ".verlauf"
	if d.Store.Remembered(marker) == "" {
		old := HistoryRuns(text(d.lib(a, "history", "verlauf")))
		all := ParseRuns(text(d.lib(a, "runs", "laeufe")))
		if len(old) > 0 || len(all) > 0 {
			for _, l := range old {
				if len(all) > 0 && l.End >= all[0].Start {
					continue
				}
				if err := d.store(a, l); err != nil {
					return err
				}
			}
			if err := d.Store.Remember(marker, "1"); err != nil {
				return err
			}
		}
	}

	if len(runs) > 0 {
		marker = "sicherung." + a + ".bis"
		to, _ := strconv.ParseInt(d.Store.Remembered(marker), 10, 64)
		new := to
		for _, l := range runs {
			if l.End < to {
				continue
			}
			if err := d.store(a, l); err != nil {
				return err
			}
			new = max(new, l.End)
		}
		if new != to {
			if err := d.Store.Remember(marker, strconv.FormatInt(new, 10)); err != nil {
				return err
			}
		}
	}
	if asOf != "" {
		d.read[a] = asOf
	}
	return nil
}

func (d *Service) store(a string, l Run) error {
	daysMax, _ := d.Store.Limits()
	if l.End < d.Store.Now().Unix()-int64(daysMax)*86400 {
		return nil
	}
	l.Job = a
	j, err := json.Marshal(l)
	if err != nil {
		return err
	}
	_, new, err := d.Store.Event(l.End, kindRun, j, fmt.Sprintf("lauf:%s:%d:%d", a, l.Start, l.End))
	if err != nil || !new {
		return err
	}
	g, u, h := l.Sums()
	p := "backup." + a + "."
	return d.Store.Add(
		store.Point{Series: p + "new_b", Unit: "B", T: l.End, Value: float64(g)},
		store.Point{Series: p + "uploaded_b", Unit: "B", T: l.End, Value: float64(h)},
		store.Point{Series: p + "total_b", Unit: "B", T: l.End, Value: float64(g + u)},
		store.Point{Series: p + "duration_s", Unit: "s", T: l.End, Value: float64(max(l.End-l.Start, 0))})
}

func (d *Service) runState(a string) (runningRun, bool) {
	var l runningRun
	b, err := os.ReadFile(d.run(a, "run.json", "lauf.json"))
	return l, err == nil && json.Unmarshal(legacy.Normalize(b), &l) == nil
}

func (d *Service) source(a string) (no, count int, path string) {
	p := strings.SplitN(strings.TrimSpace(text(d.run(a, "source", "quelle"))), "\t", 3)
	if len(p) != 3 {
		return 0, 0, ""
	}
	no, _ = strconv.Atoi(p[0])
	count, _ = strconv.Atoi(p[1])
	return no, count, p[2]
}

// measureProgress reads the progress line and collects samples of the same
// source for the rate.
func (d *Service) measureProgress(a string) (Progress, int64, []probe, bool) {
	st, err := os.Stat(d.run(a, "progress", "fortschritt"))
	if err != nil {
		return Progress{}, 0, nil, false
	}
	f, ok := ParseProgress(text(d.run(a, "progress", "fortschritt")))
	if !ok {
		return Progress{}, 0, nil, false
	}
	asOf := st.ModTime().Unix()
	_, _, path := d.source(a)
	l, _ := d.runState(a)
	p := probe{key: fmt.Sprint(l.Start, " ", path), asOf: asOf,
		read: f.ReadB, unchanged: f.UnchangedB, up: f.UploadedB}

	d.mu.Lock()
	defer d.mu.Unlock()
	if d.samples == nil {
		d.samples = map[string][]probe{}
	}
	ps := d.samples[a]
	if n := len(ps); n > 0 {
		v := ps[n-1]
		// another source, or Kopia counts from the start again
		if v.key != p.key || p.read < v.read || p.unchanged < v.unchanged {
			ps = nil
		}
	}
	if n := len(ps); n == 0 || asOf > ps[n-1].asOf {
		ps = append(ps, p)
	}
	for len(ps) > 2 && ps[0].asOf < asOf-rateWindow {
		ps = ps[1:]
	}
	d.samples[a] = ps
	return f, asOf, append([]probe(nil), ps...), true
}

type unitState map[string]map[string]string

func (d *Service) showUnits(ctx context.Context, as []job) unitState {
	args := []string{"show", "-p", "Id,ActiveState,SubState,Result,ExecMainStartTimestamp,NextElapseUSecRealtime"}
	seen := map[string]bool{}
	for _, a := range as {
		args = append(args, "kopia-"+a.name+".service", "kopia-"+a.name+".timer")
		// timer of the tunnel throttle: while it runs, "unthrottled" is intended (remote station in the same LAN)
		if dev := d.iface(a); dev != "" && !seen[dev] {
			seen[dev] = true
			args = append(args, "tunnel-drossel@"+dev+".timer")
		}
	}
	o, err := d.Systemctl(ctx, args...)
	if err != nil {
		log.Printf("systemctl show: %v", err)
		return nil
	}
	u := unitState{}
	for _, block := range strings.Split(o, "\n\n") {
		m := map[string]string{}
		for _, z := range strings.Split(block, "\n") {
			if k, v, ok := strings.Cut(z, "="); ok {
				m[k] = v
			}
		}
		if m["Id"] != "" {
			u[m["Id"]] = m
		}
	}
	return u
}

// systemdWhen reads "Wed 2026-12-02 01:36:45 UTC".
func systemdWhen(s string) int64 {
	t, err := time.Parse("Mon 2006-01-02 15:04:05 MST", s)
	if err != nil {
		return 0
	}
	return t.Unix()
}

// Response of GET /v1/backups.
type Response struct {
	Jobs []View `json:"jobs"`
}

// View of one job.
type View struct {
	Name string `json:"name"`
	From struct {
		Host    string   `json:"host"`
		Folders []string `json:"folders"`
	} `json:"from"`
	Destination struct {
		Target string `json:"target"`
		Name   string `json:"name"`
	} `json:"destination"`
	State           string     `json:"state"`
	PausedSince     int64      `json:"paused_since,omitempty"`
	FirstBackup     bool       `json:"first_backup"`
	Begin           int64      `json:"start"`
	Next            int64      `json:"next"`
	Current         *Current   `json:"current,omitempty"`
	FinishedSources []Done     `json:"finished_sources"`
	Total           Total      `json:"total"`
	LastSuccess     int64      `json:"last_success"`
	LastRun         *Short     `json:"last_run,omitempty"`
	Days            []DayValue `json:"days"`
	// Sources: one row per source with size, share and state (only when there is a pass)
	Sources []SourceRow `json:"sources,omitempty"`
	// Rate, bandwidth (throttle, priority) and the history of the last 24 h
	Rate        *Rate      `json:"rate,omitempty"`
	Bandwidth   *Bandwidth `json:"bandwidth,omitempty"`
	RateHistory *History   `json:"rate_history,omitempty"`
}

// Current describes the running source.
type Current struct {
	SourceNo   int     `json:"source_no"`
	Sources    int     `json:"sources"`
	Source     string  `json:"source"`
	ReadB      int64   `json:"read_b"`
	UnchangedB int64   `json:"unchanged_b"`
	UploadedB  int64   `json:"uploaded_b"`
	EstimatedB int64   `json:"estimated_b"`
	Percent    float64 `json:"percent"`
	RateBps    int64   `json:"rate_bps"`
	RemainingS int64   `json:"remaining_s"`
	AsOf       int64   `json:"as_of"`
}

// Done is a finished source of the running run.
type Done struct {
	Source     string `json:"source"`
	ReadB      int64  `json:"read_b"`
	UnchangedB int64  `json:"unchanged_b"`
	UploadedB  int64  `json:"uploaded_b"`
	Files      int64  `json:"files"`
	Seconds    int64  `json:"seconds"`
}

// Total over the running run.
type Total struct {
	ProcessedB int64 `json:"processed_b"`
	UploadedB  int64 `json:"uploaded_b"`
	ExpectedB  int64 `json:"expected_b"`
	// RemainingS: rough remaining time of the whole run (0 = unknown)
	RemainingS int64 `json:"remaining_s"`

	// Amount of the whole pass (also while paused or waiting, state at the stop).
	// ExpectedB: sum of the source sizes (estimate); finished sources count with their real size.
	// ExpectedSource: estimated | last_run (no estimate yet). With ExpectedComplete = false
	// the sum does not know all sources; percent and open_b are missing then.
	BackedUpB        int64    `json:"backed_up_b"`
	OpenB            int64    `json:"open_b"`
	Percent          *float64 `json:"percent"`
	ToTransferB      *int64   `json:"to_transfer_b_estimated"`
	NewShare         *float64 `json:"new_share"`
	NewShareAssumed  bool     `json:"new_share_assumed,omitempty"` // first backup, nothing finished yet: all new assumed (upper bound)
	SourcesDone      int      `json:"sources_done"`
	SourcesTotal     int      `json:"sources_total"`
	ExpectedComplete bool     `json:"expected_complete"`
	ExpectedSource   string   `json:"expected_source,omitempty"`
	// Pass: there is a started pass (running, paused or aborted)
	Pass bool `json:"pass"`
}

// Short summarises the last run.
type Short struct {
	Start     int64 `json:"start"`
	End       int64 `json:"end"`
	RC        int   `json:"rc"`
	UploadedB int64 `json:"uploaded_b"`
	ReadB     int64 `json:"read_b"`
	TotalB    int64 `json:"total_b"`
}

// DayValue sums the runs that ended on this day.
type DayValue struct {
	Day       string `json:"day"`
	NewB      int64  `json:"new_b"`
	UploadedB int64  `json:"uploaded_b"`
	Runs      int    `json:"runs"`
	Errors    int    `json:"error"`
}

// stored returns the runs per job, newest first.
func (d *Service) stored() (map[string][]Run, error) {
	es, err := d.Store.Events(kindRun, 0, 1<<40, 3000)
	if err != nil {
		return nil, err
	}
	m := map[string][]Run{}
	for _, e := range es {
		var l Run
		if e.Kind == kindRun && json.Unmarshal(legacy.Normalize(e.Data), &l) == nil {
			m[l.Job] = append(m[l.Job], l)
		}
	}
	return m, nil
}

// View composes GET /v1/backups.
func (d *Service) View(ctx context.Context) (Response, error) {
	res := Response{Jobs: []View{}}
	as := d.jobs()
	if len(as) == 0 {
		return res, nil
	}
	for _, a := range as {
		if err := d.adopt(a.name); err != nil {
			log.Printf("backup %s: %v", a.name, err)
		}
	}
	runs, err := d.stored()
	if err != nil {
		return res, err
	}
	units := d.showUnits(ctx, as)
	for _, a := range as {
		res.Jobs = append(res.Jobs, d.view(ctx, a, units, runs[a.name]))
	}
	return res, nil
}

func (d *Service) view(ctx context.Context, a job, units unitState, runs []Run) View {
	now := d.Store.Now()
	v := View{Name: a.name, FinishedSources: []Done{}}
	v.From.Host = d.Host
	v.Destination.Target, v.Destination.Name = a.target, a.target
	if n := d.Cfg.Targets[a.target]; n != "" {
		v.Destination.Name = n
	}

	service := units["kopia-"+a.name+".service"]
	v.Next = systemdWhen(units["kopia-"+a.name+".timer"]["NextElapseUSecRealtime"])
	as, sub := service["ActiveState"], service["SubState"]
	isRunning := (as == "activating" && sub != "auto-restart") || as == "active" || as == "reloading"
	if units == nil { // systemd not reachable: tell from fresh files
		st, err := os.Stat(d.run(a.name, "progress", "fortschritt"))
		isRunning = err == nil && now.Sub(st.ModTime()) < 5*time.Minute
	}

	okWhen := int64(0)
	if st, err := os.Stat(d.lib(a.name, "ok")); err == nil {
		okWhen = st.ModTime().Unix()
	}
	v.FirstBackup = okWhen == 0
	v.LastSuccess = okWhen
	var expected int64
	for _, l := range runs { // newest first
		if l.RC == 0 {
			g, u, _ := l.Sums()
			expected = g + u
			v.LastSuccess = max(v.LastSuccess, l.End)
			v.FirstBackup = false
			break
		}
	}
	if len(runs) > 0 {
		l := runs[0]
		g, u, h := l.Sums()
		v.LastRun = &Short{Start: l.Start, End: l.End, RC: l.RC, UploadedB: h, ReadB: g, TotalB: g + u}
	}

	apiError := as == "failed" || sub == "auto-restart" ||
		(service["Result"] != "" && service["Result"] != "success") ||
		(v.LastRun != nil && v.LastRun.RC != 0 && v.LastRun.End > okWhen)
	// marker of "ananas-backup pause": content Unix seconds
	paused := d.pausedSince(a.name)
	v.PausedSince = paused
	switch {
	case paused > 0:
		v.State = "paused"
		v.Next = 0 // the schedule rests
	case isRunning:
		v.State = "running"
	case apiError:
		v.State = "error"
	case v.LastSuccess == 0 && len(runs) == 0:
		v.State = "never"
	default:
		v.State = "waiting"
	}

	var lj runningRun
	hasRun := false
	if paused > 0 {
		isRunning = false
	}
	if isRunning {
		v.Begin = systemdWhen(service["ExecMainStartTimestamp"])
		lj, hasRun = d.runState(a.name)
		// do not show leftovers of an aborted run
		if hasRun && lj.Start < v.Begin-60 {
			lj, hasRun = runningRun{}, false
		}
		if hasRun && v.Begin == 0 {
			v.Begin = lj.Start
		}
	}

	v.From.Folders = d.folders(a.name, lj, runs)
	name := func(p string) string { return path.Base(displayPath(p, v.From.Folders)) }
	v.Total.ExpectedB = expected

	if paused > 0 {
		d.pausedState(&v, paused, runs)
	}
	if isRunning {
		ak := &Current{}
		no, count, path := d.source(a.name)
		if hasRun {
			if no == 0 {
				no, path = lj.Current.No, lj.Current.Path
			}
			if count == 0 {
				count = lj.SourcesTotal
			}
			for _, q := range lj.Sources {
				v.FinishedSources = append(v.FinishedSources, Done{Source: name(q.Path), ReadB: q.ReadB,
					UnchangedB: q.UnchangedB, UploadedB: q.UploadedB, Files: q.Files, Seconds: q.Seconds})
				v.Total.ProcessedB += q.ReadB + q.UnchangedB
				v.Total.UploadedB += q.UploadedB
			}
		}
		if count == 0 {
			count = len(v.From.Folders)
		}
		ak.SourceNo, ak.Sources = no, count
		if path != "" {
			ak.Source = name(path)
		}
		if f, asOf, ps, ok := d.measureProgress(a.name); ok && asOf >= v.Begin {
			ak.ReadB, ak.UnchangedB, ak.UploadedB = f.ReadB, f.UnchangedB, f.UploadedB
			ak.EstimatedB, ak.Percent, ak.AsOf = f.TotalB, f.Percent, asOf
			// start of the source as far as known (for the first one: that of the run)
			since := lj.Current.Start
			if since == 0 && (no == 1 || count == 1) {
				since = v.Begin
			}
			var read int64
			ak.RateBps, ak.RemainingS, read = rate(f, asOf, since, ps)
			if open := f.TotalB - f.ReadB - f.UnchangedB; read > 0 && ak.RemainingS > 0 && expected > 0 {
				// rough: the other sources by the expectation of the last run, at the rate of this source
				remaining := expected - (v.Total.ProcessedB + f.ReadB + f.UnchangedB) - max(open, 0)
				v.Total.RemainingS = ak.RemainingS + max(remaining, 0)/read
			}
			v.Total.ProcessedB += f.ReadB + f.UnchangedB
			v.Total.UploadedB += f.UploadedB
		}
		v.Current = ak
	}

	d.pass(ctx, &v, a, runs, expected, units, isRunning && paused == 0)

	// the last 31 days, today last
	idx := map[string]int{}
	today := now.Local()
	for i := days - 1; i >= 0; i-- {
		day := time.Date(today.Year(), today.Month(), today.Day()-i, 12, 0, 0, 0, time.Local).Format(time.DateOnly)
		idx[day] = len(v.Days)
		v.Days = append(v.Days, DayValue{Day: day})
	}
	for _, l := range runs {
		i, ok := idx[time.Unix(l.End, 0).Local().Format(time.DateOnly)]
		if !ok {
			continue
		}
		g, _, h := l.Sums()
		t := &v.Days[i]
		t.NewB += g
		t.UploadedB += h
		t.Runs++
		if l.RC != 0 {
			t.Errors++
		}
	}
	return v
}

// rate: transfer rate, remaining time of the source and read rate (newly read
// bytes per second). Measured over the last samples (30 min), else since
// the start of the source. Kopia's own "left" is never used: it
// is useless for resumed runs and missing while Kopia still estimates.
func rate(f Progress, asOf, since int64, ps []probe) (bps, remaining, read int64) {
	var dt, dRead, dUp int64
	if len(ps) > 1 && asOf-ps[0].asOf >= 120 {
		dt, dRead, dUp = asOf-ps[0].asOf, f.ReadB-ps[0].read, f.UploadedB-ps[0].up
	}
	// window too short or without new data (only skipped files): since the start of the source
	if (dt == 0 || dRead <= 1e6) && since > 0 && asOf-since >= 120 {
		dt, dRead, dUp = asOf-since, f.ReadB, f.UploadedB
	}
	if dt <= 0 {
		return 0, 0, 0
	}
	bps = max(dUp, 0) / dt
	read = max(dRead, 0) / dt
	open := f.TotalB - f.ReadB - f.UnchangedB
	if f.TotalB > 0 && open > 0 && dRead > 1e6 {
		remaining = int64(float64(open) / (float64(dRead) / float64(dt)))
	}
	return
}

// pausedSince reads the marker <job>.paused (Unix seconds; when the
// content is unreadable, the modification time counts). 0 = not paused.
func (d *Service) pausedSince(a string) int64 {
	st, err := os.Stat(d.lib(a, "paused", "pausiert"))
	if err != nil {
		return 0
	}
	if t, err := strconv.ParseInt(strings.TrimSpace(text(d.lib(a, "paused", "pausiert"))), 10, 64); err == nil && t > 0 {
		return t
	}
	return max(st.ModTime().Unix(), 1)
}

// pausedState takes from the run recorded at pausing what
// should stay visible: start, finished sources and the source that ran
// last with its last state. Rate and remaining time are dropped.
func (d *Service) pausedState(v *View, since int64, runs []Run) {
	if len(runs) == 0 {
		return
	}
	l := runs[0]
	if l.RC == 0 || l.End < since-600 {
		return // the pause began between two runs
	}
	v.Begin = l.Start
	name := func(p string) string { return path.Base(displayPath(p, v.From.Folders)) }
	var ak *Current
	for i, q := range l.Sources {
		if q.Done != nil && !*q.Done {
			ak = &Current{SourceNo: i + 1, Source: name(q.Path), ReadB: q.ReadB, UnchangedB: q.UnchangedB,
				UploadedB: q.UploadedB, AsOf: l.End}
		} else {
			v.FinishedSources = append(v.FinishedSources, Done{Source: name(q.Path), ReadB: q.ReadB,
				UnchangedB: q.UnchangedB, UploadedB: q.UploadedB, Files: q.Files, Seconds: q.Seconds})
		}
		v.Total.ProcessedB += q.ReadB + q.UnchangedB
		v.Total.UploadedB += q.UploadedB
	}
	if ak != nil {
		ak.Sources = max(len(v.From.Folders), len(l.Sources))
		v.Current = ak
	}
}

const asOfDir = "/.kopia-stand/"

// displayPath replaces the path of an intermediate state (Btrfs snapshot) with
// the backed-up folder.
func displayPath(p string, folders []string) string {
	i := strings.Index(p, asOfDir)
	if i < 0 {
		return p
	}
	for _, o := range folders {
		if path.Base(o) == path.Base(p) {
			return o
		}
	}
	return p[:i] + "/" + p[i+len(asOfDir):]
}

func (d *Service) folders(a string, lj runningRun, runs []Run) []string {
	for _, c := range d.Cfg.Job {
		if c.Name == a && len(c.Folders) > 0 {
			return c.Folders
		}
	}
	var file []string
	for _, z := range strings.Split(text(d.lib(a, "folders", "ordner")), "\n") {
		if z = strings.TrimSpace(z); z != "" {
			file = append(file, z)
		}
	}
	raw := lj.Folders
	if len(raw) == 0 && len(runs) > 0 {
		raw = runs[0].Folders
		if len(raw) == 0 {
			for _, q := range runs[0].Sources {
				raw = append(raw, q.Path)
			}
		}
	}
	// the file counts as long as it fits the number of backed-up sources
	if len(file) > 0 && (len(raw) == 0 || len(file) == len(raw)) {
		return file
	}
	out := []string{}
	for _, p := range raw {
		out = append(out, displayPath(p, file))
	}
	return out
}
