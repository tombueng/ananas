package logs

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"nasportal/internal/docker"
	"nasportal/internal/journal"
	"nasportal/internal/model"
)

// SiteRef is a hosted site the caller may see. Everything comes from the hosting store,
// after its own rights check; nothing in it is taken from a request.
type SiteRef struct {
	ID         string
	Name       string
	Dir        string   // site folder (www, data, logs)
	Containers []string // containers of the active slot
}

// CronRun is one recorded cron run of a site (a copy of hosting.CronRun, so this package
// does not depend on hosting).
type CronRun struct {
	Job      string
	Started  string // RFC 3339
	Seconds  float64
	Status   string
	ExitCode int
	Trigger  string
	Output   []string
	Error    string
}

// Built-in units that are always readable by administrators, in addition to [services].units.
var BuiltinUnits = []string{"ssh.service", "docker.service", "nasportal.service", "nasportal-helper.service", "cron.service"}

var unitRe = regexp.MustCompile(`^[A-Za-z0-9@._:\\-]+\.(service|socket|timer|mount|target|path)$`)

// ValidUnit is the syntax of a unit name (it must not start with "-").
func ValidUnit(u string) bool {
	return len(u) < 200 && !strings.HasPrefix(u, "-") && unitRe.MatchString(u)
}

// MergeUnits joins unit lists (built-ins, [services].units, [logs].extra_units): valid names
// only, no duplicates, in order.
func MergeUnits(lists ...[]string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, l := range lists {
		for _, u := range l {
			if ValidUnit(u) && !seen[u] {
				seen[u] = true
				out = append(out, u)
			}
		}
	}
	return out
}

// Service answers queries. Every field that touches the system is a function, so tests and
// the demo source replace them.
type Service struct {
	// Units is the allow-list of systemd units (see MergeUnits).
	Units []string
	// Sysadmin tells whether a user is a device administrator.
	Sysadmin func(user string) bool
	// Journal runs journalctl with the arguments and returns stdout (default journal.Exec).
	Journal func(ctx context.Context, args []string) ([]byte, error)
	// Containers lists the names of all containers (administrators).
	Containers func(ctx context.Context) ([]string, error)
	// DockerLogs returns the last lines of a container with timestamps.
	DockerLogs func(ctx context.Context, name string, tail int) ([]string, error)
	// Sites lists the sites the actor may see (device administrator: all; tenant: its own).
	Sites func(ctx context.Context, actor model.Actor) ([]SiteRef, error)
	// SiteLog reads the end of a site's access or error log (default OpenSiteLog).
	SiteLog func(site SiteRef, which string, maxBytes int64) (Tail, error)
	// CronRuns returns the recorded runs of a site, newest first (rights checked by the caller of Sites).
	CronRuns func(ctx context.Context, actor model.Actor, id string) ([]CronRun, error)
	// Audit returns the last n entries of the change log.
	Audit func(n int) ([]model.AuditEntry, error)
	// SambaLog reads the end of the Samba log; nil = none.
	SambaLog func(maxBytes int64) (Tail, error)
	// Loc is the time zone of logs without an offset (nginx error log, Samba); default UTC.
	Loc *time.Location
	Now func() time.Time

	ovMu sync.Mutex
	ov   *Overview
	ovAt time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) journal(ctx context.Context, args []string) ([]byte, error) {
	if s.Journal != nil {
		return s.Journal(ctx, args)
	}
	return journal.Exec(ctx, args)
}

func (s *Service) allowedUnit(u string) bool {
	for _, x := range s.Units {
		if x == u {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------- sources

// SourceInfo describes one selectable source.
type SourceInfo struct {
	ID    string `json:"id"`
	Group string `json:"group"` // system, kernel, container, site, auth, audit
	Label string `json:"label"`
	Site  string `json:"site,omitempty"`
	Part  string `json:"part,omitempty"` // access, error, cron
}

// Sources is what the caller may select.
type Sources struct {
	// Admin: the caller is a device administrator (system sources are included).
	Admin   bool         `json:"admin"`
	Sources []SourceInfo `json:"sources"`
}

type scope struct {
	admin bool
	sites []SiteRef
}

func (s *Service) scope(ctx context.Context, actor model.Actor) (scope, error) {
	var sc scope
	sc.admin = actor.Tenant == "" && actor.User != "" && s.Sysadmin != nil && s.Sysadmin(actor.User)
	if s.Sites != nil {
		sites, err := s.Sites(ctx, actor)
		if err != nil {
			if sc.admin || model.KindOf(err) == model.KindUnavailable {
				sites = nil // hosting off or unreadable: system sources still work
			} else {
				return sc, err
			}
		}
		sc.sites = sites
	}
	if !sc.admin && actor.User == "" {
		return sc, denied("no acting user")
	}
	return sc, nil
}

// Sources lists what the actor may read.
func (s *Service) Sources(ctx context.Context, actor model.Actor) (Sources, error) {
	sc, err := s.scope(ctx, actor)
	if err != nil {
		return Sources{}, err
	}
	out := Sources{Admin: sc.admin, Sources: []SourceInfo{}}
	if sc.admin {
		for _, u := range s.Units {
			out.Sources = append(out.Sources, SourceInfo{ID: KindUnit + ":" + u, Group: "system", Label: u})
		}
		out.Sources = append(out.Sources,
			SourceInfo{ID: KindKernel, Group: "kernel", Label: "kernel"},
			SourceInfo{ID: KindAuth, Group: "auth", Label: "auth"},
			SourceInfo{ID: KindAudit, Group: "audit", Label: "audit"})
		if s.Containers != nil {
			names, err := s.Containers(ctx)
			if err == nil {
				sort.Strings(names)
				for _, n := range names {
					out.Sources = append(out.Sources, SourceInfo{ID: KindContainer + ":" + n, Group: "container", Label: n})
				}
			}
		}
	} else {
		for _, site := range sc.sites {
			for _, c := range site.Containers {
				out.Sources = append(out.Sources, SourceInfo{ID: KindContainer + ":" + c, Group: "container", Label: c, Site: site.Name})
			}
		}
	}
	for _, site := range sc.sites {
		for _, part := range []string{"access", "error", "cron"} {
			out.Sources = append(out.Sources, SourceInfo{ID: fmt.Sprintf("%s:%s:%s", KindSite, site.ID, part), Group: "site", Label: site.Name + " " + part, Site: site.Name, Part: part})
		}
	}
	return out, nil
}

// ---------------------------------------------------------------- query

type target struct {
	id        string
	kind      string
	unit      string
	container string
	site      SiteRef
	part      string
}

func (s *Service) resolve(ctx context.Context, sc scope, ids []string) ([]target, []Warn, error) {
	var out []target
	var warns []Warn
	var containers map[string]bool
	for _, id := range ids {
		kind, rest, _ := strings.Cut(id, ":")
		switch kind {
		case KindKernel, KindAuth, KindAudit:
			if rest != "" {
				return nil, nil, invalid("bad source %q", id)
			}
			if !sc.admin {
				return nil, nil, denied("this source is for administrators")
			}
			out = append(out, target{id: id, kind: kind})
		case KindUnit:
			if !sc.admin {
				return nil, nil, denied("this source is for administrators")
			}
			if !ValidUnit(rest) || !s.allowedUnit(rest) {
				return nil, nil, invalid("unit %q is not readable", rest)
			}
			out = append(out, target{id: id, kind: kind, unit: rest})
		case KindContainer:
			if !docker.ValidID(rest) {
				return nil, nil, invalid("bad container name")
			}
			ok := false
			if sc.admin {
				if containers == nil {
					containers = map[string]bool{}
					if s.Containers != nil {
						if names, err := s.Containers(ctx); err == nil {
							for _, n := range names {
								containers[n] = true
							}
						}
					}
				}
				ok = containers[rest]
				if !ok {
					warns = append(warns, Warn{Src: id, Code: "unavailable", Msg: "no such container"})
					continue
				}
			} else {
				for _, site := range sc.sites {
					for _, c := range site.Containers {
						if c == rest {
							ok = true
						}
					}
				}
				if !ok {
					return nil, nil, denied("this container does not belong to one of your sites")
				}
			}
			out = append(out, target{id: id, kind: kind, container: rest})
		case KindSite:
			sid, part, found := strings.Cut(rest, ":")
			if !found || (part != "access" && part != "error" && part != "cron") {
				return nil, nil, invalid("bad source %q", id)
			}
			var site *SiteRef
			for i := range sc.sites {
				if sc.sites[i].ID == sid {
					site = &sc.sites[i]
				}
			}
			if site == nil {
				return nil, nil, denied("no such site")
			}
			out = append(out, target{id: id, kind: kind, site: *site, part: part})
		default:
			return nil, nil, invalid("unknown source %q", id)
		}
	}
	return out, warns, nil
}

// Query reads the selected sources, filters, orders and pages them.
func (s *Service) Query(ctx context.Context, actor model.Actor, q Query) (Result, error) {
	q, err := q.Normalize()
	if err != nil {
		return Result{}, err
	}
	sc, err := s.scope(ctx, actor)
	if err != nil {
		return Result{}, err
	}
	targets, warns, err := s.resolve(ctx, sc, q.Sources)
	if err != nil {
		return Result{}, err
	}
	// the window to read: a cursor moves one end
	rq := q
	if c, ok, _ := parseCursor(q.Before); ok && (rq.Until == 0 || c.t < rq.Until) {
		rq.Until = c.t
	}
	if c, ok, _ := parseCursor(q.After); ok && c.t > rq.Since {
		rq.Since = c.t
	}
	cands := make([][]Entry, len(targets))
	tw := make([][]Warn, len(targets))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for i, t := range targets {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			cands[i], tw[i] = s.read(ctx, actor, t, rq)
		}()
	}
	wg.Wait()
	for _, w := range tw {
		warns = append(warns, w...)
	}
	res := Select(cands, q)
	res.Warnings = append(res.Warnings, warns...)
	return res, nil
}

func (s *Service) read(ctx context.Context, actor model.Actor, t target, q Query) ([]Entry, []Warn) {
	var (
		es []Entry
		ws []Warn
	)
	switch t.kind {
	case KindUnit:
		sel := []string{"-u", t.unit}
		if base, ok := strings.CutSuffix(t.unit, ".timer"); ok {
			sel = append(sel, "-u", base+".service") // the work of a timer is logged by its service
		}
		es, ws = s.readJournal(ctx, t.id, sel, q)
	case KindKernel:
		es, ws = s.readJournal(ctx, t.id, []string{"-k"}, q)
		for i := range es {
			es[i].Ident = "kernel"
		}
	case KindContainer:
		es, ws = s.readContainer(ctx, t, q)
	case KindSite:
		es, ws = s.readSite(ctx, actor, t, q)
	case KindAuth:
		es, ws = s.readAuth(ctx, t.id, q)
	case KindAudit:
		es, ws = s.readAudit(t.id)
	}
	if len(es) > scanCap {
		es = es[len(es)-scanCap:]
	}
	return es, ws
}

// journalArgs builds the journalctl arguments; sel selects the unit or the kernel.
func journalArgs(sel []string, q Query, limit int) []string {
	args := []string{"--no-pager", "-q", "-o", "json", "--output-fields=" + journal.RecordFields, "-n", strconv.Itoa(limit)}
	args = append(args, sel...)
	if q.Boot != "" {
		args = append(args, "--boot="+q.Boot)
	}
	if q.Since > 0 {
		args = append(args, "--since=@"+strconv.FormatInt(q.Since/1000, 10))
	}
	if q.Until > 0 {
		args = append(args, "--until=@"+strconv.FormatInt(q.Until/1000+1, 10))
	}
	if p, ok := levelMax[q.Level]; ok && p < 7 {
		args = append(args, "-p", strconv.Itoa(p))
	}
	return args
}

func (s *Service) readJournal(ctx context.Context, src string, sel []string, q Query) ([]Entry, []Warn) {
	out, err := s.journal(ctx, journalArgs(sel, q, scanCap))
	if err != nil {
		return nil, []Warn{{Src: src, Code: "unavailable", Msg: err.Error()}}
	}
	recs := journal.ParseRecords(out, maxMsg)
	es := make([]Entry, 0, len(recs))
	for _, r := range recs {
		es = append(es, Entry{T: r.T, Src: src, P: r.Priority, Ident: r.Identity, PID: r.PID, Msg: Mask(r.Msg)})
	}
	var ws []Warn
	if len(recs) >= scanCap {
		ws = append(ws, Warn{Src: src, Code: "scan_limit"})
	}
	return es, ws
}

func (s *Service) readContainer(ctx context.Context, t target, q Query) ([]Entry, []Warn) {
	if s.DockerLogs == nil {
		return nil, []Warn{{Src: t.id, Code: "unavailable"}}
	}
	const tail = 2000
	lines, err := s.DockerLogs(ctx, t.container, tail)
	if err != nil {
		return nil, []Warn{{Src: t.id, Code: "unavailable", Msg: err.Error()}}
	}
	es := ParseDocker(lines, t.id, t.container)
	for i := range es {
		es[i].Msg = Mask(es[i].Msg)
	}
	var ws []Warn
	if len(lines) >= tail && len(es) > 0 && es[0].T > q.Since {
		ws = append(ws, Warn{Src: t.id, Code: "tail_only"})
	}
	return es, ws
}

func (s *Service) readSite(ctx context.Context, actor model.Actor, t target, q Query) ([]Entry, []Warn) {
	if t.part == "cron" {
		if s.CronRuns == nil {
			return nil, []Warn{{Src: t.id, Code: "unavailable"}}
		}
		runs, err := s.CronRuns(ctx, actor, t.site.ID)
		if err != nil {
			return nil, []Warn{{Src: t.id, Code: "unavailable", Msg: err.Error()}}
		}
		return cronEntries(runs, t.id), nil
	}
	read := s.SiteLog
	if read == nil {
		read = func(site SiteRef, which string, n int64) (Tail, error) { return OpenSiteLog(site.Dir, which, n) }
	}
	tail, err := read(t.site, t.part, FileTailBytes)
	if err != nil {
		return nil, []Warn{{Src: t.id, Code: "unavailable", Msg: err.Error()}}
	}
	var es []Entry
	if t.part == "access" {
		es = ParseNginxAccess(tail.Lines, t.id, tail.MTime)
	} else {
		es = ParseNginxError(tail.Lines, t.id, s.Loc, tail.MTime)
	}
	for i := range es {
		es[i].Msg = Mask(es[i].Msg)
		es[i].Ident = t.site.Name
	}
	var ws []Warn
	if tail.Cut && (len(es) == 0 || es[0].T > q.Since) {
		ws = append(ws, Warn{Src: t.id, Code: "tail_only"})
	}
	return es, ws
}

func cronEntries(runs []CronRun, src string) []Entry {
	es := make([]Entry, 0, len(runs))
	for i := len(runs) - 1; i >= 0; i-- { // oldest first
		r := runs[i]
		ts, err := time.Parse(time.RFC3339, r.Started)
		if err != nil {
			continue
		}
		p := 6
		switch r.Status {
		case "ok":
		case "skipped":
			p = 5
		default:
			p = 3
		}
		var b strings.Builder
		fmt.Fprintf(&b, "%s: %s, exit %d, %.1f s, %s", r.Job, r.Status, r.ExitCode, r.Seconds, r.Trigger)
		if r.Error != "" {
			b.WriteString("\n" + r.Error)
		}
		for j, l := range r.Output {
			if j >= 30 {
				b.WriteString("\n…")
				break
			}
			b.WriteString("\n" + l)
		}
		es = append(es, Entry{T: ts.UnixMilli(), Src: src, P: p, Ident: "cron", Msg: Mask(b.String())})
	}
	return es
}

// authActions are the audit actions that are sign-ins (they appear in "auth", not in "audit").
func authAction(a string) bool {
	return a == "login" || a == "login.password" || strings.HasPrefix(a, "passkey.login")
}

func (s *Service) auditEntries() ([]model.AuditEntry, error) {
	if s.Audit == nil {
		return nil, nil
	}
	return s.Audit(5000)
}

func (s *Service) readAudit(src string) ([]Entry, []Warn) {
	list, err := s.auditEntries()
	if err != nil {
		return nil, []Warn{{Src: src, Code: "unavailable", Msg: err.Error()}}
	}
	var es []Entry
	for _, a := range list {
		if authAction(a.Action) {
			continue
		}
		ts, err := time.Parse(time.RFC3339, a.Time)
		if err != nil {
			continue
		}
		msg := a.Action
		if len(a.Params) > 0 {
			if b, err := json.Marshal(a.Params); err == nil {
				msg += " " + string(b)
			}
		}
		p := 6
		if a.Result != "ok" {
			p = 3
			if a.Error != "" {
				msg += ": " + a.Error
			}
		}
		if a.Tenant != "" {
			msg += " [tenant " + a.Tenant + "]"
		}
		if len(msg) > maxMsg {
			msg = msg[:maxMsg] + " …"
		}
		es = append(es, Entry{T: ts.UnixMilli(), Src: src, P: p, Ident: a.User, Msg: Mask(msg)})
	}
	return es, nil
}

func (s *Service) readAuth(ctx context.Context, src string, q Query) ([]Entry, []Warn) {
	var (
		es []Entry
		ws []Warn
	)
	// sshd: through the journal; the units are fixed here, not taken from the request
	jq := q
	jq.Level = "" // the level of a sign-in is derived from the result, not from the journal
	jq.Text = ""
	recs, w := s.readJournal(ctx, src, []string{"-u", "ssh.service", "-u", "sshd.service"}, jq)
	ws = append(ws, w...)
	for _, e := range recs {
		if info, ok := ParseSSH(e.Msg); ok {
			e.Auth = &info
			e.Ident = "sshd"
			e.P = 6
			if !info.OK {
				e.P = 4
			}
			es = append(es, e)
		}
	}
	// the portal: sign-ins in the change log
	if list, err := s.auditEntries(); err != nil {
		ws = append(ws, Warn{Src: src, Code: "unavailable", Msg: err.Error()})
	} else {
		for _, a := range list {
			if !authAction(a.Action) {
				continue
			}
			ts, err := time.Parse(time.RFC3339, a.Time)
			if err != nil {
				continue
			}
			user, _ := a.Params["user"].(string)
			if user == "" {
				user = a.User
			}
			method := "password"
			if f, _ := a.Params["factor"].(string); f != "" {
				method = f
			} else if strings.HasPrefix(a.Action, "passkey") {
				method = "passkey"
			}
			ok := a.Result == "ok"
			p := 6
			msg := fmt.Sprintf("portal sign-in %s from %s (%s)", user, a.IP, method)
			if !ok {
				p = 4
				msg += ": failed"
				if a.Error != "" {
					msg += " – " + a.Error
				}
			}
			es = append(es, Entry{T: ts.UnixMilli(), Src: src, P: p, Ident: "portal", Msg: Mask(msg),
				Auth: &AuthInfo{Via: "portal", Method: method, OK: ok, User: user, IP: a.IP}})
		}
	}
	// Samba
	if s.SambaLog != nil {
		if tail, err := s.SambaLog(FileTailBytes); err == nil {
			for _, e := range ParseSamba(tail.Lines, src, s.Loc, tail.MTime) {
				e.Msg = Mask(e.Msg)
				es = append(es, e)
			}
		}
	}
	sort.SliceStable(es, func(i, j int) bool { return es[i].T < es[j].T })
	return es, ws
}
