package cloudsync

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"nasportal/internal/jobs"
	"nasportal/internal/model"
)

// planned is a plan and the work that carries it out.
type planned struct {
	Plan
	do func(ctx context.Context, emit func(string)) error
}

func (p *planned) block(code string, kv ...any) { p.Blockers = append(p.Blockers, fnd(code, kv...)) }
func (p *planned) warn(code string, kv ...any)  { p.Warnings = append(p.Warnings, fnd(code, kv...)) }
func (p *planned) step(code string, kv ...any) {
	f := fnd(code, kv...)
	p.Steps = append(p.Steps, Step{Code: f.Code, Args: f.Args})
}

func newPlanned() planned {
	return planned{Plan: Plan{Steps: []Step{}, Warnings: []Finding{}, Blockers: []Finding{}}}
}

// Err makes a refused plan an error for the caller.
func (p Plan) Err() error {
	if len(p.Blockers) == 0 {
		return nil
	}
	b := p.Blockers[0]
	msg := b.Code
	if len(b.Args) > 0 {
		keys := make([]string, 0, len(b.Args))
		for k := range b.Args {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var kvs []string
		for _, k := range keys {
			kvs = append(kvs, fmt.Sprintf("%s=%v", k, b.Args[k]))
		}
		msg += " (" + strings.Join(kvs, ", ") + ")"
	}
	return model.Errorf(model.KindInvalid, "%s", msg)
}

// Plan is the dry run of a request: nothing is changed.
func (s *Service) Plan(ctx context.Context, r Request) Plan {
	return s.plan(ctx, r).Plan
}

// Prepare checks a request against the confirmation and returns the runner of the job. The confirmation is the title
// of the plan: it must be the one the caller was shown.
func (s *Service) Prepare(ctx context.Context, r Request, confirm, user string) (Plan, jobs.Runner, error) {
	p := s.plan(ctx, r)
	if err := p.Plan.Err(); err != nil {
		return p.Plan, nil, err
	}
	if !p.Plan.OK || p.do == nil {
		return p.Plan, nil, model.Errorf(model.KindInvalid, "nothing to do")
	}
	if confirm != p.Plan.Confirm {
		return p.Plan, nil, model.Errorf(model.KindInvalid, "the confirmation does not match the change (%q)", p.Plan.Confirm)
	}
	return p.Plan, func(ctx context.Context, emit func(string)) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		q := s.plan(ctx, r)
		if err := q.Plan.Err(); err != nil {
			return err
		}
		if q.Plan.Confirm != confirm || q.do == nil {
			return model.Errorf(model.KindConflict, "the situation changed since the check: %s", q.Plan.Confirm)
		}
		defer s.writeStatusFile()
		return q.do(ctx, emit)
	}, nil
}

func (s *Service) rcloneInstalled() bool {
	st, err := os.Stat(s.p(s.rclone()))
	return err == nil && !st.IsDir()
}

func (s *Service) ramMB() int {
	if s.RAMMB != nil {
		return s.RAMMB()
	}
	return ReadRAMMB(s.p("/proc/meminfo"))
}

// ReadRAMMB reads MemTotal from a meminfo file (0 = unknown).
func ReadRAMMB(path string) int {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(l, "MemTotal:"); ok {
			f := strings.Fields(v)
			if len(f) > 0 {
				n := 0
				for _, c := range f[0] {
					if c < '0' || c > '9' {
						return 0
					}
					n = n*10 + int(c-'0')
				}
				return n / 1024
			}
		}
	}
	return 0
}

func (s *Service) shareMap() (map[string]ShareDef, []ShareDef, error) {
	m := map[string]ShareDef{}
	if s.Shares == nil {
		return m, nil, nil
	}
	l, err := s.Shares()
	if err != nil {
		return m, nil, err
	}
	for _, x := range l {
		m[x.Name] = x
	}
	return m, l, nil
}

func (s *Service) plan(ctx context.Context, r Request) planned {
	p := newPlanned()
	switch r.Action {
	case ActRemoteSave:
		s.planRemoteSave(ctx, &p, r)
	case ActRemoteDelete:
		s.planRemoteDelete(&p, r)
	case ActJobSave:
		s.planJobSave(&p, r)
	case ActJobDelete:
		s.planJobDelete(&p, r)
	case ActJobArm:
		s.planJobArm(&p, r)
	case ActJobDisarm:
		s.planJobDisarm(&p, r)
	case ActJobRun:
		s.planJobRun(&p, r, false)
	case ActJobDryRun:
		s.planJobRun(&p, r, true)
	case ActJobCancel:
		s.planJobCancel(&p, r)
	default:
		p.block("action_unknown")
	}
	if p.Plan.Confirm == "" {
		p.Plan.Confirm = p.Plan.Title
	}
	p.Plan.OK = len(p.Blockers) == 0 && p.do != nil
	return p
}

// ---------------------------------------------------------------- connections

func (s *Service) planRemoteSave(ctx context.Context, p *planned, r Request) {
	if r.Remote == nil {
		p.block("remote_missing_input")
		return
	}
	in := *r.Remote
	conf := s.loadConf()
	ch, blockers, warns := s.planRemote(in, conf)
	p.Warnings = append(p.Warnings, warns...)
	if len(blockers) > 0 {
		p.Blockers = append(p.Blockers, blockers...)
		return
	}
	if len(ch.obscure) > 0 && !s.rcloneInstalled() {
		p.block("rclone_missing", "hint", InstallHint)
		return
	}
	verb := "Create"
	if !in.Create {
		verb = "Change"
	}
	p.Title = fmt.Sprintf("%s connection %s (%s)", verb, in.Name, in.Type)
	p.step("remote_write", "name", in.Name, "type", in.Type, "file", ConfPath)
	if len(ch.newCreds) > 0 {
		sort.Strings(ch.newCreds)
		p.step("remote_secrets", "fields", ch.newCreds)
	}
	if !in.Create {
		for _, j := range s.loadState().Jobs {
			if j.Remote == in.Name {
				p.warn("remote_in_use", "jobs", j.Name)
				break
			}
		}
	}
	p.do = func(ctx context.Context, emit func(string)) error {
		obscured, err := s.obscureAll(ctx, ch.obscure)
		if err != nil {
			return err
		}
		c := s.loadConf()
		if err := s.applyRemote(in.Name, ch, c, obscured); err != nil {
			return fmt.Errorf("the connection could not be written: %v", err)
		}
		emit("connection " + in.Name + " (" + in.Type + ") written to " + ConfPath)
		return nil
	}
}

func (s *Service) planRemoteDelete(p *planned, r Request) {
	conf := s.loadConf()
	if !nameRe.MatchString(r.Name) {
		p.block("name_invalid")
		return
	}
	if conf.find(r.Name) == nil {
		p.block("remote_missing", "name", r.Name)
		return
	}
	var used []string
	for _, j := range s.loadState().Jobs {
		if j.Remote == r.Name {
			used = append(used, j.Name)
		}
	}
	if len(used) > 0 {
		p.block("remote_used", "jobs", strings.Join(used, ", "))
		return
	}
	p.Title = "Delete connection " + r.Name
	p.step("remote_delete", "name", r.Name, "file", ConfPath)
	p.warn("remote_delete_note")
	name := r.Name
	p.do = func(ctx context.Context, emit func(string)) error {
		c := s.loadConf()
		c.remove(name)
		if err := s.saveConf(c); err != nil {
			return err
		}
		_ = removeFile(s.p(HostsDir + "/" + name))
		m := s.loadMeta()
		delete(m, name)
		_ = s.saveMeta(m)
		emit("connection " + name + " deleted")
		return nil
	}
}

// ---------------------------------------------------------------- jobs

func cleanComment(c string) string {
	c = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(c))
	if utf8.RuneCountInString(c) > 80 {
		c = string([]rune(c)[:80])
	}
	return c
}

// buildJob validates a JobInput and returns the stored job.
func (s *Service) buildJob(p *planned, in JobInput, old *Job, conf *confFile) (Job, string, bool) {
	var j Job
	bad := func(code string, kv ...any) (Job, string, bool) { p.block(code, kv...); return j, "", false }
	if !nameRe.MatchString(in.Name) {
		return bad("name_invalid")
	}
	switch in.Direction {
	case DirUpload, DirMirror, DirDownload:
	default:
		return bad("direction_invalid")
	}
	shares, _, err := s.shareMap()
	if err != nil {
		return bad("shares_unreadable")
	}
	local, f := s.resolveFolder(in.Share, in.Path, shares)
	if f != nil {
		p.Blockers = append(p.Blockers, *f)
		return j, "", false
	}
	sub := strings.Trim(filepath.ToSlash(filepath.Clean(strings.TrimSpace(in.Path))), "/")
	if sub == "." {
		sub = ""
	}
	sec := conf.find(in.Remote)
	if !nameRe.MatchString(in.Remote) || sec == nil {
		return bad("remote_unknown", "name", in.Remote)
	}
	if why := unmanaged(sec); why != "" {
		return bad("remote_unmanaged", "name", in.Remote, "why", why)
	}
	rtype, _ := sec.get("type")
	rpath, ok := cleanRemotePath(in.RemotePath)
	if !ok {
		return bad("remote_path_invalid")
	}
	if (rtype == "s3" || rtype == "b2") && rpath == "" {
		return bad("remote_path_needed")
	}
	if rtype == "s3" || rtype == "b2" {
		if strings.HasPrefix(rpath, "/") {
			return bad("remote_path_invalid")
		}
	}
	incl, ok1 := cleanPatterns(in.Include)
	excl, ok2 := cleanPatterns(in.Exclude)
	if !ok1 || !ok2 {
		return bad("pattern_invalid")
	}
	maxSize := strings.TrimSpace(in.MaxSize)
	if maxSize != "" && !maxSizeRe.MatchString(maxSize) {
		return bad("max_size_invalid")
	}
	minAge := strings.TrimSpace(in.MinAge)
	if minAge != "" && !minAgeRe.MatchString(minAge) {
		return bad("min_age_invalid")
	}
	bw := strings.TrimSpace(in.Bwlimit)
	if bw == "" {
		bw = DefaultBwlimit
	}
	if !bwlimitRe.MatchString(bw) {
		return bad("bwlimit_invalid")
	}
	tr, ch := in.Transfers, in.Checkers
	if tr == 0 {
		tr = DefaultTransfers
	}
	if ch == 0 {
		ch = DefaultCheckers
	}
	if tr < 1 || tr > 8 || ch < 1 || ch > 16 {
		return bad("parallel_invalid")
	}
	sc := in.Schedule
	switch sc.Kind {
	case "", "none":
		sc = Schedule{Kind: "none"}
	case "daily":
		if !timeRe.MatchString(sc.Time) {
			return bad("schedule_invalid")
		}
		sc.Day = ""
	case "weekly":
		if !timeRe.MatchString(sc.Time) || !validDay(sc.Day) {
			return bad("schedule_invalid")
		}
	default:
		return bad("schedule_invalid")
	}
	pct, abs := in.MaxDeletePercent, in.MaxDeleteFiles
	if pct == 0 {
		pct = DefaultDeletePct
	}
	if abs == 0 {
		abs = DefaultDeleteFile
	}
	if pct < 1 || pct > 100 || abs < 1 || abs > 100000 {
		return bad("delete_limit_invalid")
	}
	backup := true
	if in.BackupDir != nil {
		backup = *in.BackupDir
	}
	j = Job{Name: in.Name, Comment: cleanComment(in.Comment), Direction: in.Direction, Share: strings.TrimSpace(in.Share), Path: sub,
		Local: local, Remote: in.Remote, RemotePath: rpath, Include: incl, Exclude: excl, MaxSize: maxSize, MinAge: minAge,
		Bwlimit: bw, Transfers: tr, Checkers: ch, Schedule: sc, MaxDeletePercent: pct, MaxDeleteFiles: abs, BackupDir: backup}
	if j.Direction == DirMirror {
		if rpath == "" || rpath == "/" {
			return bad("mirror_needs_path")
		}
		if backup {
			if _, ok := BackupPath(rtype, rpath, "2000-01-01"); !ok {
				return bad("backup_dir_needs_folder")
			}
		}
	} else {
		j.BackupDir = false
		j.MaxDeletePercent, j.MaxDeleteFiles = DefaultDeletePct, DefaultDeleteFile
	}
	return j, rtype, true
}

func dirText(d string) string {
	switch d {
	case DirMirror:
		return "mirror"
	case DirDownload:
		return "download"
	}
	return "upload"
}

func jobLine(j Job) string {
	if j.Direction == DirDownload {
		return fmt.Sprintf("%s: %s -> %s", dirText(j.Direction), j.Target(), j.Local)
	}
	return fmt.Sprintf("%s: %s -> %s", dirText(j.Direction), j.Local, j.Target())
}

func (s *Service) planJobSave(p *planned, r Request) {
	if r.Job == nil {
		p.block("job_missing_input")
		return
	}
	in := *r.Job
	st := s.loadState()
	conf := s.loadConf()
	old, idx := st.find(in.Name)
	if in.Create && idx >= 0 {
		p.block("job_exists", "name", in.Name)
		return
	}
	if !in.Create && idx < 0 {
		p.block("job_missing", "name", in.Name)
		return
	}
	if in.Create && len(st.Jobs) >= MaxJobs {
		p.block("too_many_jobs", "max", MaxJobs)
		return
	}
	if r := s.ramMB(); r < MinRAMMB {
		p.block("ram_low", "ram_mb", r, "min_mb", MinRAMMB)
		return
	}
	var oldp *Job
	if idx >= 0 {
		oldp = &old
	}
	j, rtype, ok := s.buildJob(p, in, oldp, conf)
	if !ok {
		return
	}
	_ = rtype
	if idx >= 0 {
		j.Created = old.Created
		j.Armed = old.Armed && Fingerprint(j) == Fingerprint(old)
		if old.Armed && !j.Armed {
			p.warn("disarmed_by_change")
		}
	} else {
		j.Created = s.now().Unix()
	}
	j.Modified = s.now().Unix()
	if in.Direction == DirMirror {
		p.warn("mirror_dryrun_first")
		if j.MaxDeletePercent > 50 {
			p.warn("delete_limit_high", "percent", j.MaxDeletePercent)
		}
		if !j.BackupDir {
			p.warn("no_backup_dir")
		}
	}
	if in.Direction == DirDownload {
		p.warn("download_overwrites", "folder", j.Local)
	}
	for _, o := range st.Jobs {
		if o.Name != j.Name && o.Local == j.Local && o.Remote == j.Remote && o.RemotePath == j.RemotePath {
			p.warn("same_pair", "job", o.Name)
		}
	}
	verb := "Create"
	if idx >= 0 {
		verb = "Change"
	}
	p.Title = fmt.Sprintf("%s job %s (%s)", verb, j.Name, jobLine(j))
	p.step("job_write", "name", j.Name, "direction", j.Direction, "local", j.Local, "target", j.Target())
	if j.Schedule.OnCalendar() != "" {
		p.step("job_timer", "name", j.Name, "when", j.Schedule.OnCalendar(), "active", timerWanted(j))
	}
	p.do = func(ctx context.Context, emit func(string)) error {
		st := s.loadState()
		_, i := st.find(j.Name)
		if i >= 0 {
			st.Jobs[i] = j
		} else {
			st.Jobs = append(st.Jobs, j)
		}
		if err := s.saveState(st); err != nil {
			return err
		}
		emit("job " + j.Name + " saved")
		return s.syncUnits(ctx, j, emit)
	}
}

func (s *Service) findJob(p *planned, name string) (Job, bool) {
	if !nameRe.MatchString(name) {
		p.block("name_invalid")
		return Job{}, false
	}
	j, i := s.loadState().find(name)
	if i < 0 {
		p.block("job_missing", "name", name)
		return Job{}, false
	}
	return j, true
}

func (s *Service) planJobDelete(p *planned, r Request) {
	j, ok := s.findJob(p, r.Name)
	if !ok {
		return
	}
	p.Title = "Delete job " + j.Name
	p.step("job_delete", "name", j.Name)
	p.warn("job_delete_note")
	if s.isRunning(j.Name) {
		p.warn("job_running_stop")
	}
	p.do = func(ctx context.Context, emit func(string)) error {
		s.removeUnits(ctx, j.Name, emit)
		st := s.loadState()
		if _, i := st.find(j.Name); i >= 0 {
			st.Jobs = append(st.Jobs[:i], st.Jobs[i+1:]...)
		}
		if err := s.saveState(st); err != nil {
			return err
		}
		s.forgetJob(j.Name)
		emit("job " + j.Name + " deleted")
		return nil
	}
}

// dryFits: the stored dry run belongs to the job as it is and is recent.
func (s *Service) dryFits(j Job, d *DryRun) (bool, string) {
	switch {
	case d == nil:
		return false, "dryrun_missing"
	case d.Result != "ok":
		return false, "dryrun_failed"
	case d.Fingerprint != Fingerprint(j):
		return false, "dryrun_stale"
	case s.now().Sub(time.Unix(d.Time, 0)) > DryRunMaxAge:
		return false, "dryrun_old"
	}
	return true, ""
}

func (s *Service) planJobArm(p *planned, r Request) {
	j, ok := s.findJob(p, r.Name)
	if !ok {
		return
	}
	if j.Direction != DirMirror {
		p.block("not_mirror")
		return
	}
	if j.Armed {
		p.block("already_armed")
		return
	}
	d := s.loadDry(j.Name)
	if fits, why := s.dryFits(j, d); !fits {
		p.block(why)
		return
	}
	p.Title = fmt.Sprintf("Arm mirror job %s: %s (dry run: %d new, %d changed, %d to delete)", j.Name, jobLine(j), d.New, d.Changed, d.Delete)
	p.step("job_arm", "name", j.Name)
	if d.Delete > 0 {
		p.warn("arm_deletes", "n", d.Delete, "max", d.MaxDelete)
	}
	if d.Exceeds {
		p.warn("arm_exceeds", "n", d.Delete, "max", d.MaxDelete)
	}
	p.do = func(ctx context.Context, emit func(string)) error {
		st := s.loadState()
		_, i := st.find(j.Name)
		if i < 0 {
			return model.Errorf(model.KindConflict, "job %s is gone", j.Name)
		}
		st.Jobs[i].Armed = true
		st.Jobs[i].Modified = s.now().Unix()
		if err := s.saveState(st); err != nil {
			return err
		}
		emit("job " + j.Name + " armed")
		return s.syncUnits(ctx, st.Jobs[i], emit)
	}
}

func (s *Service) planJobDisarm(p *planned, r Request) {
	j, ok := s.findJob(p, r.Name)
	if !ok {
		return
	}
	if j.Direction != DirMirror || !j.Armed {
		p.block("not_armed")
		return
	}
	p.Title = "Disarm mirror job " + j.Name
	p.step("job_disarm", "name", j.Name)
	p.do = func(ctx context.Context, emit func(string)) error {
		st := s.loadState()
		_, i := st.find(j.Name)
		if i < 0 {
			return model.Errorf(model.KindConflict, "job %s is gone", j.Name)
		}
		st.Jobs[i].Armed = false
		st.Jobs[i].Modified = s.now().Unix()
		if err := s.saveState(st); err != nil {
			return err
		}
		emit("job " + j.Name + " disarmed; its timer is off")
		return s.syncUnits(ctx, st.Jobs[i], emit)
	}
}

func (s *Service) planJobRun(p *planned, r Request, dry bool) {
	j, ok := s.findJob(p, r.Name)
	if !ok {
		return
	}
	if !s.rcloneInstalled() {
		p.block("rclone_missing", "hint", InstallHint)
		return
	}
	if rm := s.ramMB(); rm < MinRAMMB {
		p.block("ram_low", "ram_mb", rm, "min_mb", MinRAMMB)
		return
	}
	if s.isRunning(j.Name) {
		p.block("already_running")
		return
	}
	if !dry && j.Direction == DirMirror && !j.Armed {
		p.block("not_armed")
		return
	}
	if conf := s.loadConf(); conf.find(j.Remote) == nil {
		p.block("remote_unknown", "name", j.Remote)
		return
	} else if why := unmanaged(conf.find(j.Remote)); why != "" {
		p.block("remote_unmanaged", "name", j.Remote, "why", why)
		return
	}
	if f := s.checkLocal(j.Local); f != nil {
		p.Blockers = append(p.Blockers, *f)
		return
	}
	if dry {
		p.Title = "Dry run of job " + j.Name
		p.step("job_dryrun", "name", j.Name)
		p.do = func(ctx context.Context, emit func(string)) error {
			if s.Run == nil {
				return fmt.Errorf("no way to run programs")
			}
			if err := writeAtomic(s.templatePath(), []byte(s.templateText()), 0o644); err != nil {
				return err
			}
			out, err := s.Run(ctx, "", "systemd-run", s.dryRunArgs(j)...)
			if err != nil {
				return fmt.Errorf("the dry run could not be started: %s", Mask(Short(out, 300)))
			}
			emit("dry run of " + j.Name + " started (unit " + dryUnitName(j.Name) + ")")
			return nil
		}
		return
	}
	p.Title = "Run job " + j.Name + " now"
	p.step("job_run", "name", j.Name, "direction", j.Direction)
	if j.Direction == DirMirror {
		p.warn("run_deletes", "target", j.Target())
	}
	p.do = func(ctx context.Context, emit func(string)) error {
		if s.Run == nil {
			return fmt.Errorf("no way to run programs")
		}
		if err := s.syncUnits(ctx, j, func(string) {}); err != nil {
			return err
		}
		_ = writeAtomic(s.triggerPath(j.Name), []byte("manual\n"), 0o600)
		_, _ = s.Run(ctx, "", "systemctl", "reset-failed", unitName(j.Name)) // the last aborted run must not mask this one
		if out, err := s.Run(ctx, "", "systemctl", "start", "--no-block", unitName(j.Name)); err != nil {
			return fmt.Errorf("the job could not be started: %s", Mask(Short(out, 300)))
		}
		emit("job " + j.Name + " started (unit " + unitName(j.Name) + ")")
		return nil
	}
}

func (s *Service) planJobCancel(p *planned, r Request) {
	j, ok := s.findJob(p, r.Name)
	if !ok {
		return
	}
	if !s.isRunning(j.Name) {
		p.block("not_running")
		return
	}
	p.Title = "Cancel job " + j.Name
	p.step("job_cancel", "name", j.Name)
	p.do = func(ctx context.Context, emit func(string)) error {
		if s.Run == nil {
			return fmt.Errorf("no way to run programs")
		}
		_, _ = s.Run(ctx, "", "systemctl", "stop", unitName(j.Name), dryUnitName(j.Name))
		emit("job " + j.Name + " is being stopped")
		return nil
	}
}
