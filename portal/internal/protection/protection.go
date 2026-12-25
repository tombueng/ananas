// Package protection answers one question for the whole device: which data is
// protected how? It only reads. The inputs come from the parts that exist
// already (shares, Btrfs snapshots, catalogue apps with their database dumps,
// VM snapshots, the history service's backup jobs, the cloud and PC backup,
// the configuration archive and the restore test); Build joins them into one
// overview with a traffic light per item.
//
// The overview carries no display texts: hints are codes with arguments and
// the web interface translates them (English is the base language).
package protection

import (
	"path"
	"sort"
	"strings"
	"time"

	"nasportal/internal/model"
)

// Targets, in the order of the columns.
const (
	TargetLocal   = "local"   // Btrfs snapshot, VM snapshot, configuration archive on this device
	TargetPartner = "partner" // Kopia to the partner site
	TargetCloud   = "cloud"   // Kopia to the cloud
	TargetPC      = "pc"      // PCs back up to this device
)

// States of a target, an item and the overview. Item states may also be
// StateUnprotected.
const (
	StateOK          = "ok"
	StateWarn        = "warn"
	StateError       = "error"
	StateNone        = "none" // the target does not cover the item
	StateUnprotected = "unprotected"
)

// Kinds of items.
const (
	KindShare  = "share"
	KindApp    = "app"
	KindSite   = "site" // a website of the Websites app: its folder with www, data and logs
	KindVM     = "vm"
	KindConfig = "config"
	KindPC     = "pc"
)

// Hint levels.
const (
	LevelInfo  = "info"
	LevelWarn  = "warn"
	LevelError = "error"
)

// Limits that turn a target amber or red.
type Limits struct {
	PartnerWarn, PartnerError time.Duration
	CloudWarn, CloudError     time.Duration // daily plan
	CloudWeeklyWarn           time.Duration // weekly plan: warn after this, error after 2x CloudError
	ConfigWarn, ConfigError   time.Duration
	DumpWarn, DumpError       time.Duration
	VMSnapshotWarn            time.Duration
	RestoreTestWarn           time.Duration
	PCError                   time.Duration // a PC without a snapshot for this long is red (amber: stale)
}

// DefaultLimits are tuned to the nightly jobs of the setup scripts.
func DefaultLimits() Limits {
	const day = 24 * time.Hour
	return Limits{
		PartnerWarn: 36 * time.Hour, PartnerError: 7 * day,
		CloudWarn: 36 * time.Hour, CloudError: 7 * day, CloudWeeklyWarn: 9 * day,
		ConfigWarn: 36 * time.Hour, ConfigError: 7 * day,
		DumpWarn: 36 * time.Hour, DumpError: 7 * day,
		VMSnapshotWarn:  60 * day,
		RestoreTestWarn: 21 * day,
		PCError:         30 * day,
	}
}

// Hint is a note with a code the interface translates.
type Hint struct {
	Code  string         `json:"code"`
	Level string         `json:"level"`
	Args  map[string]any `json:"args,omitempty"`
}

// RestoreInfo is the newest result of the weekly restore test of a job.
type RestoreInfo struct {
	Job    string `json:"job"`
	Time   int64  `json:"time"`
	Result string `json:"result"` // ok | failed | inconclusive
	Error  string `json:"error,omitempty"`
}

// Target is one place data can be protected at.
type Target struct {
	ID          string       `json:"id"`
	Configured  bool         `json:"configured"` // false: not set up (Link leads to the setup)
	State       string       `json:"state"`      // ok | warn | error | none (not configured)
	LastSuccess int64        `json:"last_success,omitempty"`
	Jobs        []string     `json:"jobs,omitempty"`
	Items       int          `json:"items"` // items this target covers
	RestoreTest *RestoreInfo `json:"restore_test,omitempty"`
	Hints       []Hint       `json:"hints,omitempty"`
	Link        string       `json:"link"`
}

// ItemTarget says how one target treats one item.
type ItemTarget struct {
	ID          string       `json:"id"`
	State       string       `json:"state"`
	Method      string       `json:"method,omitempty"` // btrfs | vm | archive | kopia | pc
	Job         string       `json:"job,omitempty"`
	LastSuccess int64        `json:"last_success,omitempty"`
	AgeS        int64        `json:"age_s,omitempty"`
	Partial     bool         `json:"partial,omitempty"` // only a part of the item is covered
	RestoreTest *RestoreInfo `json:"restore_test,omitempty"`
}

// Dump is the database dump of a catalogue app (taken before the Kopia run).
type Dump struct {
	State       string `json:"state"` // ok | warn | error
	LastSuccess int64  `json:"last_success,omitempty"`
	AgeS        int64  `json:"age_s,omitempty"`
	SizeB       int64  `json:"size_b,omitempty"`
	Error       string `json:"error,omitempty"`
}

// Item is one body of data.
type Item struct {
	ID          string       `json:"id"` // kind:name
	Kind        string       `json:"kind"`
	Name        string       `json:"name"`
	Path        string       `json:"path,omitempty"`
	State       string       `json:"state"`
	LastSuccess int64        `json:"last_success,omitempty"` // newest success of any target
	AgeS        int64        `json:"age_s,omitempty"`
	Targets     []ItemTarget `json:"targets"` // one per target of the overview
	Dump        *Dump        `json:"dump,omitempty"`
	Hints       []Hint       `json:"hints,omitempty"`
	Link        string       `json:"link"`
}

// Retention is one retention rule, display only.
type Retention struct {
	Target  string   `json:"target"`
	Scope   string   `json:"scope"`          // btrfs | partner | cloud | pc | vm | config
	Rule    string   `json:"rule,omitempty"` // as written in the configuration
	Latest  int      `json:"latest,omitempty"`
	Hourly  int      `json:"hourly,omitempty"`
	Daily   int      `json:"daily,omitempty"`
	Weekly  int      `json:"weekly,omitempty"`
	Monthly int      `json:"monthly,omitempty"`
	Annual  int      `json:"annual,omitempty"`
	Count   int      `json:"count,omitempty"`  // simply the newest N (archives, VM snapshots)
	Source  string   `json:"source"`           // config: read from the configuration; setup: value the setup script writes, not re-read
	Scopes  []string `json:"scopes,omitempty"` // VM names for scope vm
}

// Summary counts the items per state.
type Summary struct {
	OK          int `json:"ok"`
	Warn        int `json:"warn"`
	Error       int `json:"error"`
	Unprotected int `json:"unprotected"`
	Total       int `json:"total"`
}

// Overview is the answer of GET /api/protection.
type Overview struct {
	Time      int64       `json:"time"`
	State     string      `json:"state"` // worst state of all items
	Summary   Summary     `json:"summary"`
	Targets   []Target    `json:"targets"`
	Items     []Item      `json:"items"`
	Retention []Retention `json:"retention"`
	Notes     []Hint      `json:"notes,omitempty"`
}

// Inputs are the already collected data. A nil pointer or slice means "not
// available here" and leaves the matching part out.
type Inputs struct {
	Now           time.Time
	Limits        Limits
	Shares        *model.Shares
	Snapshots     *model.Snapshots
	Catalog       *model.Catalog
	VMs           *model.VMs
	VMSnaps       map[string]model.VMSnapshotInfo
	Jobs          []Job // backup jobs of the history service
	JobsKnown     bool  // the history service answered
	Cloud         *model.CloudBackupOverview
	Clients       *model.ClientBackupOverview
	Files         *Files
	IncomingPaths []string // folders other sites write their backups into
	Sites         []Site   // websites (Websites app); nil = the app is off
	ClientRepoDir string
}

// Site is a website with the folder that holds its www, data and logs folders.
type Site struct {
	ID     string
	Name   string
	Dir    string
	Tenant string // "system" or a tenant ID
	// Databases is the number of databases of the site; their dumps are in data/dumps and so part of the site folder.
	Databases int
}

// ---- path helpers ----

func within(p, root string) bool {
	return root != "" && (p == root || strings.HasPrefix(p, strings.TrimSuffix(root, "/")+"/"))
}

const standMarker = "/.kopia-stand/"

// normFolder maps the read-only snapshot a job reads from back to the live
// folder (/volume1/.kopia-stand/Daten -> /volume1/Daten).
func normFolder(f string) string {
	f = path.Clean(f)
	if i := strings.Index(f, standMarker); i >= 0 {
		return f[:i] + "/" + f[i+len(standMarker):]
	}
	return f
}

// staticPath cuts a share path at the first placeholder (%U, %S ...).
func staticPath(p string) string {
	if i := strings.Index(p, "%"); i >= 0 {
		p = p[:i]
		if j := strings.LastIndex(p, "/"); j >= 0 {
			p = p[:j]
		}
	}
	if p == "" {
		return ""
	}
	return path.Clean(p)
}

// coverage compares a path with the folders a target reads: full when a
// folder is the path or above it, partial when only folders below it are read.
func coverage(p string, folders []string) (full, partial bool) {
	for _, f := range folders {
		f = normFolder(f)
		switch {
		case within(p, f):
			return true, false
		case within(f, p):
			partial = true
		}
	}
	return false, partial
}

// subvolumeName is the first path component below the mount point (the name
// btrbk gives its snapshots).
func subvolumeName(p, mount string) string {
	rel := p
	if mount != "" && mount != "/" && within(p, mount) {
		rel = strings.TrimPrefix(p, strings.TrimSuffix(mount, "/"))
	}
	rel = strings.TrimPrefix(rel, "/")
	if mount == "" || mount == "/" {
		// unknown mount: /volume1/Daten -> Daten
		if parts := strings.SplitN(rel, "/", 3); len(parts) >= 2 {
			return parts[1]
		}
	}
	if i := strings.Index(rel, "/"); i >= 0 {
		rel = rel[:i]
	}
	return rel
}

// ---- state helpers ----

func rank(s string) int {
	switch s {
	case StateWarn:
		return 1
	case StateError:
		return 2
	case StateUnprotected:
		return 3
	}
	return 0
}

func worse(a, b string) string {
	if rank(b) > rank(a) {
		return b
	}
	return a
}

func age(now time.Time, t int64) int64 {
	if t <= 0 {
		return 0
	}
	if d := now.Unix() - t; d > 0 {
		return d
	}
	return 0
}

func hint(code, level string, kv ...any) Hint {
	h := Hint{Code: code, Level: level}
	for i := 0; i+1 < len(kv); i += 2 {
		if h.Args == nil {
			h.Args = map[string]any{}
		}
		h.Args[kv[i].(string)] = kv[i+1]
	}
	return h
}

func addHint(hs []Hint, h Hint) []Hint {
	for _, x := range hs {
		if x.Code == h.Code {
			return hs
		}
	}
	return append(hs, h)
}

// Build joins the inputs.
func Build(in Inputs) Overview {
	if in.Now.IsZero() {
		in.Now = time.Now()
	}
	if in.Limits == (Limits{}) {
		in.Limits = DefaultLimits()
	}
	b := &builder{in: in}
	b.targets()
	b.shares()
	b.apps()
	b.sites()
	b.vms()
	b.config()
	b.clients()
	b.finish()
	return b.out
}

type builder struct {
	in  Inputs
	out Overview

	// per target: usable? and the folders it reads
	have    map[string]bool
	partner []partnerJob
	cloud   *cloudInfo
	local   map[string]model.SnapshotGroup
	order   []string
}

func (b *builder) add(it Item) { b.out.Items = append(b.out.Items, it) }

// newItem starts an item with an empty entry per target.
func (b *builder) newItem(kind, name, p, link string) Item {
	it := Item{ID: kind + ":" + name, Kind: kind, Name: name, Path: p, Link: link, Targets: []ItemTarget{}}
	for _, id := range b.order {
		it.Targets = append(it.Targets, ItemTarget{ID: id, State: StateNone})
	}
	return it
}

func (it *Item) target(id string) *ItemTarget {
	for i := range it.Targets {
		if it.Targets[i].ID == id {
			return &it.Targets[i]
		}
	}
	return nil
}

func (b *builder) finish() {
	now := b.in.Now
	for i := range b.out.Items {
		it := &b.out.Items[i]
		b.judge(it)
		sortHints(it.Hints)
		for j := range it.Targets {
			t := &it.Targets[j]
			t.AgeS = age(now, t.LastSuccess)
			if t.LastSuccess > it.LastSuccess {
				it.LastSuccess = t.LastSuccess
			}
		}
		it.AgeS = age(now, it.LastSuccess)
		b.out.Summary.Total++
		switch it.State {
		case StateOK:
			b.out.Summary.OK++
		case StateWarn:
			b.out.Summary.Warn++
		case StateError:
			b.out.Summary.Error++
		case StateUnprotected:
			b.out.Summary.Unprotected++
		}
	}
	sort.SliceStable(b.out.Items, func(i, j int) bool {
		x, y := b.out.Items[i], b.out.Items[j]
		if rank(x.State) != rank(y.State) {
			return rank(x.State) > rank(y.State)
		}
		if x.Kind != y.Kind {
			return kindOrder(x.Kind) < kindOrder(y.Kind)
		}
		return strings.ToLower(x.Name) < strings.ToLower(y.Name)
	})
	for i := range b.out.Targets {
		t := &b.out.Targets[i]
		for _, it := range b.out.Items {
			if tt := it.target(t.ID); tt != nil && tt.State != StateNone {
				t.Items++
			}
		}
	}
	b.out.Time = now.Unix()
	st := StateOK
	for _, it := range b.out.Items {
		st = worse(st, it.State)
	}
	b.out.State = st
	b.retention()
	if b.out.Items == nil {
		b.out.Items = []Item{}
	}
	if b.out.Targets == nil {
		b.out.Targets = []Target{}
	}
}

func kindOrder(k string) int {
	switch k {
	case KindShare:
		return 0
	case KindApp:
		return 1
	case KindSite:
		return 2
	case KindVM:
		return 3
	case KindPC:
		return 4
	}
	return 5
}

// judge sets the traffic light of one item from its targets, dump and hints.
func (b *builder) judge(it *Item) {
	covering, offsite := 0, 0
	st := StateOK
	for _, t := range it.Targets {
		if t.State == StateNone {
			continue
		}
		covering++
		st = worse(st, t.State)
		if t.ID == TargetPartner || t.ID == TargetCloud {
			offsite++
		}
	}
	if it.Dump != nil {
		st = worse(st, it.Dump.State)
	}
	for _, h := range it.Hints {
		switch h.Level {
		case LevelError:
			st = worse(st, StateError)
		case LevelWarn:
			st = worse(st, StateWarn)
		}
	}
	replica := false
	for _, h := range it.Hints {
		if h.Code == "replica" {
			replica = true
		}
	}
	switch {
	case covering == 0:
		// a dump alone does not protect: it lies next to the data
		it.Hints = addHint(it.Hints, hint("not_protected", LevelError))
		it.State = StateUnprotected
		return
	}
	if it.Kind != KindPC && !replica && offsite == 0 {
		code := "no_offsite_target"
		for _, id := range []string{TargetPartner, TargetCloud} {
			if t := it.target(id); t != nil && b.targetConfigured(id) {
				code = "not_offsite"
			}
		}
		it.Hints = addHint(it.Hints, hint(code, LevelWarn))
		st = worse(st, StateWarn)
	}
	it.State = st
}

func (b *builder) targetConfigured(id string) bool {
	for _, t := range b.out.Targets {
		if t.ID == id {
			return t.Configured
		}
	}
	return false
}
