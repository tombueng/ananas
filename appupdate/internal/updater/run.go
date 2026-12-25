package updater

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"

	"ananas-appupdate/internal/registry"
)

// Registry is the part of registry.Client that is used.
type Registry interface {
	Digest(ctx context.Context, image string) (string, error)
	Inspect(ctx context.Context, image, platform string) (registry.Info, error)
}

// Updater runs the updates.
type Updater struct {
	Config   Config
	Exec     Exec
	FS       FS
	Registry Registry
	Platform string // "linux/amd64"
	Now      func() time.Time
	Log      func(format string, a ...any)
	DryRun   bool // only determine and print

	persist persisted
}

// Results of a project.
const (
	ResultCurrent    = "current"
	ResultUpdated    = "updated"
	ResultRolledBack = "rolled_back"
	ResultReported   = "notify_only"
	ResultError      = "error"
	ResultOff        = "off"
	ResultIdle       = "idle"
)

// Sources of a project and phases of the journal.
const (
	SourceCatalog = "catalog"
	SourceConfig  = "config"
	PhaseRollback = "rollback"
)

// Names of the files in the state directory (the old ones are still read).
const (
	stateFile         = "state.json"
	stateFileLegacy   = "zustand.json"
	journalFile       = "running.json"
	journalFileLegacy = "laufend.json"
)

// ServiceStatus is one pending or applied update.
type ServiceStatus struct {
	Service string `json:"service"`
	Image   string `json:"image"`
	Old     string `json:"old"`
	New     string `json:"new"`
}

// ProjectStatus is one project in the status file.
type ProjectStatus struct {
	Name     string          `json:"name"`
	Mode     string          `json:"mode"`
	Source   string          `json:"source"` // catalog | config
	Result   string          `json:"result"`
	Text     string          `json:"text,omitempty"`
	Services []ServiceStatus `json:"services,omitempty"`
}

// Status is /run/ananas/app-update.json.
type Status struct {
	Time     int64           `json:"as_of"`
	Running  bool            `json:"running"`
	Projects []ProjectStatus `json:"projects"`
}

type kept struct {
	Project   string   `json:"project"`
	Time      int64    `json:"time"`
	Snapshots []string `json:"snapshots"`
	Tags      []string `json:"tags"`
}

type persisted struct {
	Blocked  map[string]string `json:"blocked"`  // "project/service" → target
	Reported map[string]string `json:"reported"` // "project/service" → target and reason
	Kept     []kept            `json:"recovery_points"`
	Pending  []Event           `json:"unsent"`
}

type candidate struct {
	Service string `json:"service"`
	Ref     string `json:"ref"`     // image before
	NewRef  string `json:"new_ref"` // image after (equal: new digest of the tag)
	OldID   string `json:"old_id"`
	Digest  string `json:"digest"` // of NewRef in the registry
	Refused string `json:"-"`      // why this must not happen automatically
}

func (c candidate) target() string { return c.NewRef + "@" + c.Digest }

// journal describes an update in progress, so that it can be undone after a
// crash or power cut.
type journal struct {
	Spec       ComposeSpec       `json:"spec"`
	Phase      string            `json:"phase"` // pull, stop, up, rollback
	Candidates []candidate       `json:"candidates"`
	Refs       map[string]string `json:"refs"` // image ref → image ID before
	Tags       []string          `json:"tags"` // keep-alive tags of those images
	Running    []string          `json:"running"`
	Points     []RecoveryPoint   `json:"points"`
	Compose    string            `json:"compose,omitempty"`        // file replaced by a template
	Backup     string            `json:"compose_backup,omitempty"` // its earlier content
	Web        string            `json:"web,omitempty"`
	CheckTime  Duration          `json:"check_time"`
	Mode       string            `json:"mode"`
	Source     string            `json:"source"`
	// Written is when the journal was last written; Restored says that the data has been put back
	// (or must not be touched any more): a rollback that is repeated never restores it a second time.
	Written  int64 `json:"written,omitempty"`
	Restored bool  `json:"restored,omitempty"`
}

// staleAfter: an interrupted update older than this does not restore data any more, because the apps
// may have been used since and everything added in the meantime would be lost.
const staleAfter = 6 * time.Hour

func (u *Updater) now() time.Time {
	if u.Now != nil {
		return u.Now()
	}
	return time.Now()
}

func (u *Updater) log(f string, a ...any) {
	if u.Log != nil {
		u.Log(f, a...)
	}
}

func (u *Updater) path(elem ...string) string {
	return filepath.Join(append([]string{u.Config.StateDir}, elem...)...)
}

// lock prevents two runs at the same time and loads the state.
func (u *Updater) lock() (func(), error) {
	if err := os.MkdirAll(u.Config.StateDir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(u.path("lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, errors.New("another ananas-appupdate is already running")
	}
	u.persist = persisted{}
	if b, name, err := u.readFirst(stateFile, stateFileLegacy); err == nil {
		if err := unmarshalLegacy(b, &u.persist); err != nil {
			f.Close()
			return nil, fmt.Errorf("%s is corrupt: %w", name, err)
		}
	}
	if u.persist.Blocked == nil {
		u.persist.Blocked = map[string]string{}
	}
	if u.persist.Reported == nil {
		u.persist.Reported = map[string]string{}
	}
	return func() { f.Close() }, nil
}

func (u *Updater) save() {
	if u.DryRun {
		return
	}
	if err := writeJSON(u.path(stateFile), u.persist, 0o600); err != nil {
		u.log("state not saved: %v", err)
	}
}

func (u *Updater) writeStatus(s Status) {
	if u.DryRun {
		return
	}
	s.Time = u.now().Unix()
	if err := os.MkdirAll(filepath.Dir(u.Config.StatusFile), 0o755); err == nil {
		err = writeJSON(u.Config.StatusFile, s, 0o644)
		if err != nil {
			u.log("status file: %v", err)
		}
	}
}

func (u *Updater) send(ctx context.Context) {
	var rest []Event
	for i, e := range u.persist.Pending {
		if err := postEvent(ctx, u.Config.ChronikSocket, e); err != nil {
			rest = u.persist.Pending[i:]
			u.log("chronik not reachable, %d events stay queued", len(rest))
			break
		}
	}
	if len(rest) > 200 {
		rest = rest[len(rest)-200:]
	}
	u.persist.Pending = rest
}

// event queues one event per candidate. Reports that were already made
// are not repeated every night.
func (u *Updater) event(ctx context.Context, project string, cands []candidate, auto bool, result, text string) {
	if u.DryRun {
		return
	}
	for _, c := range cands {
		key := project + "/" + c.Service
		if result == ResultReported {
			mark := c.target() + " " + text
			if u.persist.Reported[key] == mark {
				continue
			}
			u.persist.Reported[key] = mark
		}
		d := EventData{Name: project, Service: c.Service, Image: c.NewRef, Auto: auto, Result: result, Text: text,
			Old: tagOf(c.Ref), New: tagOf(c.NewRef)}
		if c.Ref == c.NewRef {
			if img, err := u.image(ctx, c.OldID); err == nil && len(img.RepoDigests) > 0 {
				_, dg, _ := strings.Cut(img.RepoDigests[0], "@")
				d.Old += " (" + short(dg) + ")"
			}
			d.New += " (" + short(c.Digest) + ")"
		}
		if info, err := u.Registry.Inspect(ctx, c.NewRef, u.Platform); err == nil && !info.Created.IsZero() && info.Created.Unix() > 0 {
			d.Published = info.Created.Unix()
		}
		u.persist.Pending = append(u.persist.Pending, Event{Kind: "update.app", Time: u.now().Unix(), Data: d})
	}
}

type job struct {
	project Project
	spec    ComposeSpec
	mode    string
	source  string
	web     string
}

// jobs lists catalogue apps and configured projects.
func (u *Updater) jobs(ctx context.Context) []job {
	conf := map[string]Project{}
	for _, p := range u.Config.Projects {
		conf[p.Name] = p
	}
	var out []job
	modes := LoadModes(u.Config.StateDir)
	catalog := map[string]bool{}
	for _, id := range catalogApps(u.Config.AppsDir) {
		catalog[id] = true
		p := conf[id]
		p.Name = id
		dir := filepath.Join(u.Config.AppsDir, id)
		j := job{project: p, source: SourceCatalog, mode: u.Config.CatalogMode, web: p.Web,
			spec: ComposeSpec{Name: id, Folder: dir, Files: []string{filepath.Join(dir, "compose.yaml")}, EnvFile: filepath.Join(dir, ".env")}}
		if p.Mode != "" {
			j.mode = p.Mode
		}
		if m, ok := modes[id]; ok {
			j.mode = m
		}
		if _, m, err := readTemplate(u.Config.CatalogDir, id); err == nil && j.web == "" && m.WebPort > 0 {
			path := m.WebPath
			if !strings.HasPrefix(path, "/") {
				path = "/" + path
			}
			j.web = fmt.Sprintf("%s://127.0.0.1:%d%s", m.WebScheme, m.WebPort, path)
		}
		out = append(out, j)
	}
	for _, p := range u.Config.Projects {
		if catalog[p.Name] {
			continue
		}
		j := job{project: p, source: SourceConfig, mode: u.Config.ForeignMode, web: p.Web,
			spec: ComposeSpec{Name: p.Name, Folder: p.Folder, EnvFile: p.EnvFile}}
		if p.Mode != "" {
			j.mode = p.Mode
		}
		if m, ok := modes[p.Name]; ok {
			j.mode = m
		}
		for _, f := range p.Files {
			if !filepath.IsAbs(f) {
				f = filepath.Join(p.Folder, f)
			}
			j.spec.Files = append(j.spec.Files, f)
		}
		out = append(out, j)
	}
	return out
}

// locate fills folder and files of a configured project from the labels of
// its containers or from the usual file names.
func locate(spec *ComposeSpec, own []Container) error {
	var labelDir, labelFiles string
	for _, c := range own {
		if f := c.label("project.config_files"); len(strings.Split(f, ",")) >= len(strings.Split(labelFiles, ",")) && f != "" {
			labelDir, labelFiles = c.label("project.working_dir"), f
		}
	}
	if spec.Folder == "" {
		spec.Folder = labelDir
		if len(spec.Files) == 0 && labelFiles != "" {
			spec.Files = strings.Split(labelFiles, ",")
		}
	}
	if spec.Folder == "" {
		return errors.New("ordner fehlt in der Konfiguration")
	}
	if len(spec.Files) == 0 {
		for _, set := range [][]string{{"compose.yaml", "compose.override.yaml"}, {"compose.yml", "compose.override.yml"},
			{"docker-compose.yml", "docker-compose.override.yml"}, {"docker-compose.yaml", "docker-compose.override.yaml"}} {
			if _, err := os.Stat(filepath.Join(spec.Folder, set[0])); err != nil {
				continue
			}
			for _, n := range set {
				if _, err := os.Stat(filepath.Join(spec.Folder, n)); err == nil {
					spec.Files = append(spec.Files, filepath.Join(spec.Folder, n))
				}
			}
			break
		}
	}
	if len(spec.Files) == 0 {
		return errors.New("keine Compose-Datei in " + spec.Folder)
	}
	return nil
}

// Run checks and updates all projects (or only the named ones).
func (u *Updater) Run(ctx context.Context, only ...string) (Status, error) {
	var st Status
	unlock, err := u.lock()
	if err != nil {
		return st, err
	}
	defer unlock()
	if _, err := u.journalStat(); err == nil {
		if u.DryRun {
			return st, errors.New("an interrupted update is waiting (ananas-appupdate resume)")
		}
		if err := u.resume(ctx); err != nil {
			return st, err
		}
	}
	jobs := u.jobs(ctx)
	for _, n := range only {
		if !slices.ContainsFunc(jobs, func(j job) bool { return j.project.Name == n }) {
			return st, fmt.Errorf("unbekanntes Projekt %q", n)
		}
	}
	st.Running = true
	u.writeStatus(st)
	var failed []string
	for _, j := range jobs {
		if len(only) > 0 && !slices.Contains(only, j.project.Name) {
			continue
		}
		if ctx.Err() != nil {
			break
		}
		ps := u.one(ctx, j)
		u.log("%s [%s]: %s %s", ps.Name, ps.Mode, ps.Result, ps.Text)
		for _, s := range ps.Services {
			u.log("  %s: %s %s → %s", s.Service, s.Image, s.Old, s.New)
		}
		if ps.Result == ResultError {
			failed = append(failed, ps.Name)
		}
		st.Projects = append(st.Projects, ps)
		u.send(ctx)
		u.save()
		u.writeStatus(st)
		if _, err := u.journalStat(); err == nil && !u.DryRun {
			break // something is left to repair; do not start another update
		}
	}
	if !u.DryRun {
		u.expire(ctx)
		u.save()
	}
	st.Running, st.Time = false, u.now().Unix()
	u.writeStatus(st)
	if len(failed) > 0 {
		return st, fmt.Errorf("Fehler bei: %s", strings.Join(failed, ", "))
	}
	return st, ctx.Err()
}

func (u *Updater) one(ctx context.Context, j job) (ps ProjectStatus) {
	name := j.project.Name
	ps = ProjectStatus{Name: name, Mode: j.mode, Source: j.source, Result: ResultCurrent}
	fail := func(err error) ProjectStatus {
		ps.Result, ps.Text = ResultError, err.Error()
		return ps
	}
	if j.mode == ModeOff {
		ps.Result = ResultOff
		return ps
	}
	own, err := u.containers(ctx, name)
	if err != nil {
		return fail(err)
	}
	if len(own) == 0 {
		ps.Result, ps.Text = ResultIdle, "keine Container"
		return ps
	}
	spec := j.spec
	if err := locate(&spec, own); err != nil {
		return fail(err)
	}
	defs, err := u.services(ctx, spec)
	if err != nil {
		return fail(err)
	}
	if err := checkDefs(defs); err != nil {
		return fail(err)
	}

	// services that run now; stopped ones are left alone
	var running []string
	for _, c := range own {
		s := c.Service()
		if _, ok := defs[s]; ok && (c.State.Status == "running" || c.State.Status == "restarting") && !slices.Contains(running, s) {
			running = append(running, s)
		}
	}
	sort.Strings(running)
	if len(running) == 0 {
		ps.Result, ps.Text = ResultIdle, "angehalten"
		return ps
	}

	var notes, reasons []string // notes: information; reasons: why not automatically

	// catalogue apps: newer template?
	var newCompose []byte
	newRef := map[string]string{}
	if j.source == SourceCatalog {
		tmpl, meta, err := readTemplate(u.Config.CatalogDir, name)
		if err == nil {
			installed, err := os.ReadFile(spec.Files[0])
			if err != nil {
				return fail(err)
			}
			basePath := u.path("basis", name+".yaml")
			base, _ := os.ReadFile(basePath)
			if string(installed) == string(tmpl) {
				if !u.DryRun && string(base) != string(tmpl) {
					os.MkdirAll(filepath.Dir(basePath), 0o700)
					writeFile(basePath, tmpl, 0o600)
				}
			} else {
				plan := planTemplate(installed, tmpl, base, envKeys(spec.EnvFile), spec.Folder, meta.Folders)
				if plan.Blocked != "" {
					reasons = append(reasons, plan.Blocked)
					// report the images of the new template
					for s, d := range defs {
						for _, n := range plan.Newer {
							if d.Image != n && sameRepo(d.Image, n) {
								newRef[s] = n
							}
						}
					}
				} else if plan.Content != nil {
					newCompose = plan.Content
					for s, d := range defs {
						for _, n := range plan.Newer {
							if d.Image != n && sameRepo(d.Image, n) {
								newRef[s] = n
							}
						}
					}
				}
			}
		}
	}

	var cands []candidate
	for _, s := range running {
		def := defs[s]
		var c Container
		for _, x := range own {
			if x.Service() == s {
				c = x
			}
		}
		if def.Build != nil {
			notes = append(notes, s+": wird lokal gebaut, nicht geprüft")
			continue
		}
		if c.Config.Image != def.Image {
			reasons = append(reasons, s+": compose-Datei nennt ein anderes Image als der laufende Container (nicht angewandte Änderung)")
		}
		target := def.Image
		if n := newRef[s]; n != "" {
			target = n
		}
		if target == def.Image && strings.Contains(target, "@sha256:") {
			continue // pinned to a digest
		}
		img, err := u.image(ctx, c.Image)
		if err != nil {
			return fail(err)
		}
		if len(img.RepoDigests) == 0 {
			notes = append(notes, s+": lokales Image, nicht geprüft")
			continue
		}
		digest, err := u.Registry.Digest(ctx, target)
		if err != nil {
			notes = append(notes, s+": Registry nicht abfragbar ("+err.Error()+")")
			continue
		}
		if target == def.Image && hasDigest(img.RepoDigests, digest) {
			continue
		}
		cd := candidate{Service: s, Ref: def.Image, NewRef: target, OldID: c.Image, Digest: digest}
		cd.Refused = forbidden(def.Image, target)
		cands = append(cands, cd)
	}
	if len(cands) == 0 {
		if len(reasons) > 0 && len(newRef) > 0 {
			ps.Result = ResultReported
		}
		ps.Text = strings.Join(append(reasons, notes...), "; ")
		return ps
	}
	for _, c := range cands {
		s := ServiceStatus{Service: c.Service, Image: c.NewRef, Old: tagOf(c.Ref), New: tagOf(c.NewRef)}
		if c.Ref == c.NewRef {
			s.Old, s.New = short(c.OldID), short(c.Digest)
		}
		ps.Services = append(ps.Services, s)
		if c.Refused != "" {
			reasons = append(reasons, c.Service+": "+c.Refused)
		}
		if u.persist.Blocked[name+"/"+c.Service] == c.target() {
			reasons = append(reasons, c.Service+": diese Version ist nach einem fehlgeschlagenen Versuch gesperrt (ananas-appupdate entsperren "+name+")")
		}
	}
	if j.mode == ModeReport {
		ps.Result = ResultReported
		ps.Text = strings.Join(append(append([]string{"Update verfügbar"}, reasons...), notes...), "; ")
		u.event(ctx, name, cands, false, ResultReported, strings.Join(append([]string{"Update verfügbar"}, reasons...), "; "))
		return ps
	}

	// automatic mode: preconditions
	var points []RecoveryPoint
	stamp := u.now().Format("20060102T150405.000")
	if len(reasons) == 0 {
		if wait, _ := state(own, running); wait != "" {
			reasons = append(reasons, "schon vor dem Update nicht in Ordnung: "+wait)
		} else if j.web != "" {
			if err := webAnswers(ctx, j.web); err != nil {
				reasons = append(reasons, "schon vor dem Update nicht in Ordnung: "+err.Error())
			}
		}
	}
	if len(reasons) == 0 {
		all, err := u.containers(ctx, "")
		if err != nil {
			return fail(err)
		}
		paths, err := dataPaths(j.project, spec, j.source == SourceCatalog, u.Config.AppsDir, own, all)
		if err == nil {
			points, err = planSnapshots(u.FS, name, stamp, paths)
		}
		if err != nil {
			reasons = append(reasons, "kein Wiederherstellungspunkt möglich: "+err.Error())
		}
	}
	if len(reasons) > 0 {
		text := "Update verfügbar, nicht automatisch: " + strings.Join(reasons, "; ")
		ps.Result, ps.Text = ResultReported, strings.Join(append([]string{text}, notes...), "; ")
		u.event(ctx, name, cands, false, ResultReported, text)
		return ps
	}
	if u.DryRun {
		var where []string
		for _, p := range points {
			where = append(where, p.Paths...)
		}
		ps.Result = ResultReported
		ps.Text = strings.Join(append([]string{"würde automatisch aktualisieren; Wiederherstellungspunkt für: " + strings.Join(where, ", ")}, notes...), "; ")
		return ps
	}

	jr := &journal{Spec: spec, Candidates: cands, Refs: map[string]string{}, Running: running, Points: points,
		Web: j.web, CheckTime: j.project.CheckTime, Mode: j.mode, Source: j.source}
	if jr.CheckTime == 0 {
		jr.CheckTime = u.Config.CheckTime
	}
	if newCompose != nil {
		jr.Compose = spec.Files[0]
		jr.Backup = u.path("backup", name, stamp, filepath.Base(jr.Compose))
	}
	result, text := u.apply(ctx, jr, stamp, newCompose)
	ps.Result, ps.Text = result, strings.Join(append([]string{text}, notes...), "; ")
	return ps
}

// checkDefs refuses service and image names that docker would read as options
// (service names such as "-x" are valid in compose, but are passed on the command line).
func checkDefs(defs map[string]serviceDef) error {
	for s, d := range defs {
		if strings.HasPrefix(s, "-") || strings.HasPrefix(d.Image, "-") {
			return fmt.Errorf("service or image name %q begins with \"-\"", s)
		}
	}
	return nil
}

func (u *Updater) writeJournal(j *journal, phase string) error {
	j.Phase = phase
	j.Written = u.now().Unix()
	return writeJSON(u.path(journalFile), j, 0o600)
}

func (u *Updater) clearJournal() {
	os.Remove(u.path(journalFile))
	os.Remove(u.path(journalFileLegacy))
}

// readFirst reads the first of the named files in the state directory that exists.
func (u *Updater) readFirst(names ...string) ([]byte, string, error) {
	var err error
	for _, n := range names {
		var b []byte
		if b, err = os.ReadFile(u.path(n)); err == nil {
			return b, n, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return nil, n, err
		}
	}
	return nil, names[0], err
}

// journalStat reports whether an interrupted update is recorded (new or old file name).
func (u *Updater) journalStat() (os.FileInfo, error) {
	fi, err := os.Stat(u.path(journalFile))
	if err != nil {
		fi, err = os.Stat(u.path(journalFileLegacy))
	}
	return fi, err
}

func (u *Updater) removeTags(ctx context.Context, tags []string) {
	for _, t := range tags {
		u.docker(ctx, "image", "rm", t) // only the tag; the image stays while used
	}
}

// revert undoes what happened before the new containers were created: the
// compose file and the image tags.
func (u *Updater) revert(ctx context.Context, j *journal) error {
	var errs []error
	if j.Compose != "" {
		b, err := os.ReadFile(j.Backup)
		if err == nil {
			err = writeFile(j.Compose, b, 0o644)
		}
		errs = append(errs, err)
	}
	for ref, id := range j.Refs {
		if strings.Contains(ref, "@") {
			continue
		}
		if _, err := u.docker(ctx, "image", "tag", id, ref); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// apply runs the update of one project: pull, stop, recovery point, up,
// health check, and the rollback if that fails.
func (u *Updater) apply(ctx context.Context, j *journal, stamp string, newCompose []byte) (string, string) {
	name := j.Spec.Name
	// a rollback must also run when the service is being stopped
	bg := context.WithoutCancel(ctx)
	giveUp := func(text string) (string, string) {
		u.event(bg, name, j.Candidates, true, ResultError, text)
		return ResultError, text
	}

	// remember the old images and keep them from being pruned
	for i, c := range j.Candidates {
		tag := fmt.Sprintf("ananas-rueckfall/%s-%d:%s", strings.Trim(name, "_-"), i, stamp)
		if _, err := u.docker(ctx, "image", "tag", c.OldID, tag); err != nil {
			u.removeTags(bg, j.Tags)
			return giveUp("altes Image nicht festzuhalten: " + err.Error())
		}
		j.Tags = append(j.Tags, tag)
		j.Refs[c.Ref] = c.OldID
	}
	if j.Compose != "" {
		b, err := os.ReadFile(j.Compose)
		if err == nil {
			err = os.MkdirAll(filepath.Dir(j.Backup), 0o700)
		}
		if err == nil {
			err = writeFile(j.Backup, b, 0o600)
		}
		if err != nil {
			u.removeTags(bg, j.Tags)
			return giveUp("compose.yaml nicht zu sichern: " + err.Error())
		}
	}
	if err := u.writeJournal(j, "pull"); err != nil {
		u.removeTags(bg, j.Tags)
		return giveUp(err.Error())
	}
	abort := func(text string) (string, string) {
		if err := u.revert(bg, j); err != nil {
			return giveUp(text + "; Aufräumen fehlgeschlagen: " + err.Error())
		}
		u.removeTags(bg, j.Tags)
		u.clearJournal()
		return giveUp(text)
	}
	if j.Compose != "" {
		if err := writeFile(j.Compose, newCompose, 0o644); err != nil {
			return abort("compose.yaml nicht zu schreiben: " + err.Error())
		}
	}
	var services []string
	for _, c := range j.Candidates {
		services = append(services, c.Service)
	}
	u.log("%s: lade Images", name)
	if _, err := u.compose(ctx, j.Spec, append([]string{"pull", "--quiet"}, services...)...); err != nil {
		return abort("Laden fehlgeschlagen, nichts geändert: " + err.Error())
	}
	changed := j.Compose != ""
	for _, c := range j.Candidates {
		img, err := u.image(ctx, c.NewRef)
		if err != nil {
			return abort("neues Image fehlt: " + err.Error())
		}
		changed = changed || img.ID != c.OldID
		if isDatabase(c.NewRef) {
			old, err := u.image(ctx, c.OldID)
			if err != nil {
				return abort("altes Image nicht lesbar: " + err.Error())
			}
			if why := envMajorChange(old, img); why != "" {
				u.persist.Blocked[name+"/"+c.Service] = c.target()
				return abort(c.Service + ": " + why + "; nicht gestartet")
			}
		}
	}
	if !changed {
		u.removeTags(bg, j.Tags)
		u.clearJournal()
		return ResultCurrent, "neuer Digest, aber gleiches Image für diese Plattform"
	}

	// consistent recovery point: stop, snapshot
	if err := u.writeJournal(j, "stop"); err != nil {
		return abort(err.Error())
	}
	restart := func() error {
		_, err := u.compose(bg, j.Spec, append([]string{"start"}, j.Running...)...)
		return err
	}
	if _, err := u.compose(ctx, j.Spec, "stop"); err != nil {
		restart()
		return abort("Anhalten fehlgeschlagen: " + err.Error())
	}
	for _, p := range j.Points {
		if err := u.snapshot(ctx, p.Subvolume, p.Snapshot); err != nil {
			text := "Wiederherstellungspunkt fehlgeschlagen, nicht aktualisiert: " + err.Error()
			if err := restart(); err != nil {
				text += "; Neustart der alten Version fehlgeschlagen: " + err.Error()
			}
			return abort(text)
		}
	}

	if err := u.writeJournal(j, "up"); err != nil {
		restart()
		return abort(err.Error())
	}
	u.log("%s: starte neue Version", name)
	err := u.up(ctx, j.Spec, j.Running, false, time.Duration(j.CheckTime))
	if err == nil {
		err = u.watch(ctx, j.Spec, j.Running, j.Web, time.Duration(j.CheckTime))
	}
	if err == nil {
		k := kept{Project: name, Time: u.now().Unix(), Tags: j.Tags}
		for _, p := range j.Points {
			k.Snapshots = append(k.Snapshots, p.Snapshot)
		}
		u.persist.Kept = append(u.persist.Kept, k)
		for _, c := range j.Candidates {
			delete(u.persist.Blocked, name+"/"+c.Service)
			delete(u.persist.Reported, name+"/"+c.Service)
		}
		if j.Source == SourceCatalog && j.Compose != "" {
			if t, m, terr := readTemplate(u.Config.CatalogDir, name); terr == nil {
				os.MkdirAll(u.path("basis"), 0o700)
				writeFile(u.path("basis", name+".yaml"), t, 0o600)
				for _, c := range j.Candidates {
					if c.NewRef == m.Image {
						setMarkerImage(j.Spec.Folder, m.Image)
					}
				}
			}
		}
		u.save()
		u.clearJournal()
		u.event(bg, name, j.Candidates, true, "ok", "aktualisiert")
		return ResultUpdated, "aktualisiert"
	}
	why := err.Error()
	if ctx.Err() != nil {
		why = "der Lauf wurde während der Prüfung abgebrochen"
	}
	u.log("%s: new version failed: %s - rolling back to the old one", name, why)
	return u.rollback(bg, j, why, ctx.Err() == nil)
}

// rollback restores images, compose file and data after the new version
// was started.
func (u *Updater) rollback(ctx context.Context, j *journal, why string, block bool) (string, string) {
	name := j.Spec.Name
	if block {
		for _, c := range j.Candidates {
			u.persist.Blocked[name+"/"+c.Service] = c.target()
		}
		u.save()
	}
	broken := func(step string, err error) (string, string) {
		// the journal stays: "fortsetzen" tries again
		text := why + "; RÜCKFALL FEHLGESCHLAGEN (" + step + "): " + err.Error() + "; die alten Daten liegen in " + snapshotNames(j.Points)
		u.event(ctx, name, j.Candidates, true, ResultError, text)
		return ResultError, text
	}
	if err := u.writeJournal(j, PhaseRollback); err != nil {
		return broken("Protokoll", err)
	}
	if _, err := u.compose(ctx, j.Spec, "stop"); err != nil {
		return broken("Anhalten", err)
	}
	var saved []string
	if !j.Restored {
		for _, p := range j.Points {
			after, err := u.restore(ctx, p)
			if err != nil {
				return broken("Daten", err)
			}
			saved = append(saved, after)
		}
		j.Restored = true
		if err := u.writeJournal(j, PhaseRollback); err != nil {
			return broken("Protokoll", err)
		}
	}
	if err := u.revert(ctx, j); err != nil {
		return broken("Images", err)
	}
	if err := u.up(ctx, j.Spec, j.Running, true, time.Duration(j.CheckTime)); err != nil {
		return broken("Start der alten Version", err)
	}
	if err := u.watch(ctx, j.Spec, j.Running, j.Web, time.Duration(j.CheckTime)); err != nil {
		u.clearJournal()
		text := why + "; zurückgerollt, aber auch die alte Version ist nicht in Ordnung: " + err.Error()
		u.event(ctx, name, j.Candidates, true, ResultError, text)
		return ResultError, text
	}
	u.clearJournal()
	text := why + "; alte Version wiederhergestellt"
	if len(saved) > 0 {
		text += " (Stand der fehlgeschlagenen Version: " + strings.Join(saved, ", ") + ")"
	}
	u.event(ctx, name, j.Candidates, true, ResultRolledBack, text)
	return ResultRolledBack, text
}

func snapshotNames(points []RecoveryPoint) string {
	var s []string
	for _, p := range points {
		s = append(s, p.Snapshot)
	}
	return strings.Join(s, ", ")
}

// resume finishes an update that was interrupted (crash, power cut).
func (u *Updater) resume(ctx context.Context) error {
	b, name, err := u.readFirst(journalFile, journalFileLegacy)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var j journal
	if err := unmarshalLegacy(b, &j); err != nil {
		return fmt.Errorf("%s is corrupt: %w", name, err)
	}
	j.Phase, j.Mode, j.Source = currentValue(j.Phase), currentValue(j.Mode), currentValue(j.Source)
	u.log("%s: interrupted update (step %s), restoring the old version", j.Spec.Name, j.Phase)
	written := time.Unix(j.Written, 0)
	if fi, err := u.journalStat(); j.Written == 0 && err == nil {
		written = fi.ModTime()
	}
	stale := !j.Restored && u.now().Sub(written) > staleAfter
	if stale {
		j.Restored = true
		u.log("%s: the interrupted update is older than %s, data is left as it is (the recovery point stays)", j.Spec.Name, staleAfter)
	}
	var result, text string
	if j.Phase == "up" || j.Phase == PhaseRollback {
		result, text = u.rollback(ctx, &j, "Update wurde unterbrochen", false)
	} else {
		// the new version never ran: data is untouched
		err := u.revert(ctx, &j)
		if err == nil && j.Phase == "stop" {
			err = u.up(ctx, j.Spec, j.Running, false, time.Duration(j.CheckTime))
		}
		if err != nil {
			result, text = ResultError, "unterbrochenes Update nicht aufzuräumen: "+err.Error()
		} else {
			u.removeTags(ctx, j.Tags)
			u.clearJournal()
			result, text = ResultError, "Update unterbrochen, bevor die neue Version lief; alte Version läuft"
		}
		u.event(ctx, j.Spec.Name, j.Candidates, true, result, text)
	}
	u.log("%s: %s %s", j.Spec.Name, result, text)
	u.send(ctx)
	u.save()
	if _, err := u.journalStat(); err == nil {
		return errors.New(text)
	}
	return nil
}

// Resume is "ananas-appupdate fortsetzen".
func (u *Updater) Resume(ctx context.Context) error {
	unlock, err := u.lock()
	if err != nil {
		return err
	}
	defer unlock()
	return u.resume(context.WithoutCancel(ctx))
}

// expire deletes the recovery points of successful updates after
// behalten_tage. Snapshots of failed updates are never deleted here.
func (u *Updater) expire(ctx context.Context) {
	if u.Config.KeepDays <= 0 {
		return
	}
	limit := u.now().Add(-time.Duration(u.Config.KeepDays) * 24 * time.Hour).Unix()
	var rest []kept
	for _, k := range u.persist.Kept {
		if k.Time > limit {
			rest = append(rest, k)
			continue
		}
		var left []string
		for _, s := range k.Snapshots {
			// only snapshots we created ourselves
			if filepath.Base(filepath.Dir(filepath.Dir(s))) != "appupdate" || strings.HasSuffix(s, "-fehlgeschlagen") {
				continue
			}
			if _, err := os.Stat(s); err != nil {
				continue
			}
			if _, err := u.Exec(ctx, "btrfs", "subvolume", "delete", s); err != nil {
				u.log("old recovery point not deleted: %v", err)
				left = append(left, s)
			}
		}
		u.removeTags(ctx, k.Tags)
		if len(left) > 0 {
			k.Snapshots, k.Tags = left, nil
			rest = append(rest, k)
		}
	}
	u.persist.Kept = rest
}

// Unblock removes the block of a project's failed versions.
func (u *Updater) Unblock(project string) (int, error) {
	unlock, err := u.lock()
	if err != nil {
		return 0, err
	}
	defer unlock()
	n := 0
	for k := range u.persist.Blocked {
		if strings.HasPrefix(k, project+"/") {
			delete(u.persist.Blocked, k)
			n++
		}
	}
	for k := range u.persist.Reported {
		if strings.HasPrefix(k, project+"/") {
			delete(u.persist.Reported, k)
		}
	}
	u.save()
	return n, nil
}
