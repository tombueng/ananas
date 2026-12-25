// Package appprogress reads progress counters of apps from their databases:
// "3,120 of 4,000 media have their metadata read". A counter is one fixed,
// read-only SQL query that returns one number. The queries come from the
// [progress] table of an app template (meta.toml) or from the built-in list
// for apps that are installed outside the catalogue (Immich). They never
// contain input of a caller.
//
//	[progress]
//	kind = "psql"                  # docker exec <container> psql ... (PostgreSQL)
//	container = "immich_postgres"  # container name
//	user = "postgres"
//	database = "immich"
//
//	[[progress.counter]]
//	id = "assets"
//	label = "Medien gesamt"
//	label_en = "Media total"
//	query = 'SELECT count(*) FROM asset WHERE "deletedAt" IS NULL'
//
//	[[progress.counter]]
//	id = "metadata"
//	of = "assets"                  # percentage of this counter
//	...
//
// An app is only shown while a container of the compose project with that
// name runs: no container, no query.
package appprogress

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"nasportal/internal/model"
	"nasportal/internal/sysexec"
)

// Counter is one number of an app.
type Counter struct {
	ID      string `toml:"id"`
	Label   string `toml:"label"`
	LabelEN string `toml:"label_en"`
	Query   string `toml:"query"`
	// Of names the counter that is 100 % of this one ("" = plain number).
	Of string `toml:"of"`
}

// Spec is the [progress] table of a template.
type Spec struct {
	Kind      string    `toml:"kind"` // "psql"
	Container string    `toml:"container"`
	User      string    `toml:"user"`
	Database  string    `toml:"database"`
	Counters  []Counter `toml:"counter"`
}

// Entry is one app with progress counters. Project is the compose project
// the container belongs to (for catalogue apps the app id).
type Entry struct {
	App     string
	Name    string
	Project string
	Spec    Spec
}

var (
	idRe    = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
	identRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
	// a query is one SELECT without a semicolon, quote tricks cannot end it
	selectRe = regexp.MustCompile(`(?is)^\s*select\s`)
	numberRe = regexp.MustCompile(`^[0-9]{1,18}$`)
)

// MaxCounters limits the counters of one app.
const MaxCounters = 8

// Errors lists everything wrong with a spec (empty = fine).
func (s Spec) Errors() []string {
	var errs []string
	bad := func(f string, a ...any) { errs = append(errs, fmt.Sprintf(f, a...)) }
	if s.Kind != "psql" {
		bad("progress.kind %q: only \"psql\" is supported", s.Kind)
	}
	for name, v := range map[string]string{"container": s.Container, "user": s.User, "database": s.Database} {
		if !identRe.MatchString(v) {
			bad("progress.%s %q is not a plain name", name, v)
		}
	}
	if len(s.Counters) == 0 || len(s.Counters) > MaxCounters {
		bad("progress needs 1 to %d counters", MaxCounters)
	}
	seen := map[string]bool{}
	for _, c := range s.Counters {
		if !idRe.MatchString(c.ID) || seen[c.ID] {
			bad("progress counter %q: invalid or duplicate id", c.ID)
		}
		seen[c.ID] = true
		if c.Label == "" {
			bad("progress counter %s: label missing", c.ID)
		}
		if err := checkQuery(c.Query); err != nil {
			bad("progress counter %s: %v", c.ID, err)
		}
	}
	for _, c := range s.Counters {
		if c.Of != "" && (!seen[c.Of] || c.Of == c.ID) {
			bad("progress counter %s: of %q is not another counter", c.ID, c.Of)
		}
	}
	return errs
}

func checkQuery(q string) error {
	if len(q) == 0 || len(q) > 1000 {
		return fmt.Errorf("query is empty or too long")
	}
	if !selectRe.MatchString(q) {
		return fmt.Errorf("query must be a SELECT")
	}
	if strings.ContainsAny(q, ";\x00\\") {
		return fmt.Errorf("query must be a single statement without ; or backslash")
	}
	return nil
}

// Immich is the built-in entry for the Immich compose project: Immich is not a
// catalogue app, the portal only finds its compose project "immich".
// Tables: asset, asset_job_status, smart_search (Immich 1.13x and later).
var Immich = Entry{App: "immich", Name: "Immich", Project: "immich", Spec: Spec{
	Kind: "psql", Container: "immich_postgres", User: "postgres", Database: "immich",
	Counters: []Counter{
		{ID: "assets", Label: "Medien gesamt", LabelEN: "Media total",
			Query: `SELECT count(*) FROM asset WHERE "deletedAt" IS NULL`},
		{ID: "metadata", Label: "Metadaten gelesen", LabelEN: "Metadata read", Of: "assets",
			Query: `SELECT count(*) FROM asset a JOIN asset_job_status j ON j."assetId" = a.id WHERE a."deletedAt" IS NULL AND j."metadataExtractedAt" IS NOT NULL`},
		{ID: "faces", Label: "Gesichter erkannt", LabelEN: "Faces detected", Of: "assets",
			Query: `SELECT count(*) FROM asset a JOIN asset_job_status j ON j."assetId" = a.id WHERE a."deletedAt" IS NULL AND j."facesRecognizedAt" IS NOT NULL`},
		{ID: "clip", Label: "Smart-Suche (CLIP)", LabelEN: "Smart search (CLIP)", Of: "assets",
			Query: `SELECT count(*) FROM asset a JOIN smart_search s ON s."assetId" = a.id WHERE a."deletedAt" IS NULL`},
	}}}

// Builtin lists the apps known outside the catalogue.
func Builtin() []Entry { return []Entry{Immich} }

// Reader runs the queries. Run is the program runner (sysexec.Run, a fake in
// tests); Containers lists the Docker containers.
type Reader struct {
	Run        sysexec.Cmd
	Containers func(ctx context.Context) ([]model.Container, error)
	Now        func() time.Time
	// TTL keeps the last result of an app (default 30 s) so that many open
	// pages do not query the database at the same rate.
	TTL time.Duration
	// QueryTimeout per query (default 10 s).
	QueryTimeout time.Duration

	mu    sync.Mutex
	cache map[string]cached
}

type cached struct {
	at  time.Time
	val model.AppProgress
}

func (r *Reader) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

// Read returns the progress of every entry whose container runs. Entries of
// the second list lose against the first with the same App (catalogue before
// built-in).
func (r *Reader) Read(ctx context.Context, lists ...[]Entry) model.AppProgressList {
	out := model.AppProgressList{Apps: []model.AppProgress{}}
	cts, err := r.Containers(ctx)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	seen := map[string]bool{}
	for _, list := range lists {
		for _, e := range list {
			if seen[e.App] {
				continue
			}
			seen[e.App] = true
			if len(e.Spec.Errors()) > 0 || !running(cts, e) {
				continue
			}
			out.Apps = append(out.Apps, r.one(ctx, e))
		}
	}
	return out
}

func running(cts []model.Container, e Entry) bool {
	for _, c := range cts {
		if c.Project == e.Project && c.Name == e.Spec.Container && c.State == "running" {
			return true
		}
	}
	return false
}

func (r *Reader) one(ctx context.Context, e Entry) model.AppProgress {
	ttl := r.TTL
	if ttl <= 0 {
		ttl = 30 * time.Second
	}
	r.mu.Lock()
	if c, ok := r.cache[e.App]; ok && r.now().Sub(c.at) < ttl {
		r.mu.Unlock()
		return c.val
	}
	r.mu.Unlock()

	p := model.AppProgress{App: e.App, Name: e.Name, Time: r.now().Unix(), Counters: []model.ProgressCounter{}}
	values := map[string]int64{}
	for _, c := range e.Spec.Counters {
		v, err := r.query(ctx, e.Spec, c)
		pc := model.ProgressCounter{ID: c.ID, Label: c.Label, LabelEN: c.LabelEN, Of: c.Of}
		if err != nil {
			p.Error = err.Error()
			p.Counters = append(p.Counters, pc)
			continue
		}
		values[c.ID] = v
		pc.Value, pc.Known = v, true
		p.Counters = append(p.Counters, pc)
	}
	for i, pc := range p.Counters {
		if pc.Of == "" || !pc.Known {
			continue
		}
		if total, ok := values[pc.Of]; ok {
			p.Counters[i].Total = total
			if total > 0 {
				p.Counters[i].Percent = percent(pc.Value, total)
			} else {
				p.Counters[i].Percent = 100
			}
		}
	}
	r.mu.Lock()
	if r.cache == nil {
		r.cache = map[string]cached{}
	}
	if p.Error == "" {
		r.cache[e.App] = cached{at: r.now(), val: p}
	}
	r.mu.Unlock()
	return p
}

func percent(v, total int64) float64 {
	p := float64(v) / float64(total) * 100
	if p > 100 {
		p = 100
	}
	return float64(int(p*10+0.5)) / 10
}

// query runs one counter inside the container. The session is read-only
// (PGOPTIONS) in addition to the query check, nothing can be written even if
// a template were wrong.
func (r *Reader) query(ctx context.Context, s Spec, c Counter) (int64, error) {
	to := r.QueryTimeout
	if to <= 0 {
		to = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, to)
	defer cancel()
	out, err := r.Run(ctx, "", "docker", "exec", "-e", "PGOPTIONS=-c default_transaction_read_only=on",
		s.Container, "psql", "-X", "-U", s.User, "-d", s.Database, "-At", "-c", c.Query)
	if err != nil {
		return 0, fmt.Errorf("counter %s: %s", c.ID, firstLine(out, err))
	}
	out = strings.TrimSpace(out)
	if !numberRe.MatchString(out) {
		return 0, fmt.Errorf("counter %s: unexpected answer", c.ID)
	}
	return strconv.ParseInt(out, 10, 64)
}

func firstLine(out string, err error) string {
	s := out
	if s == "" {
		s = err.Error()
	}
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 160 {
		s = s[:160]
	}
	return s
}
