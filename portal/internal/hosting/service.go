package hosting

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"nasportal/internal/jobs"
	"nasportal/internal/model"
	"nasportal/internal/tenant"
)

// Config of the Service (the [hosting] table plus paths).
type Config struct {
	// StateDir holds sites.json and one folder of generated files per site.
	StateDir string
	// SysBase is the folder of sites of the device level; TenantBase the tenant folders.
	SysBase, TenantBase string
	// Images overrides image references ("<runtime>" or "<runtime>-<version>").
	Images map[string]string
	// UpdateWindow is the default window "HH:MM-HH:MM".
	UpdateWindow string
	// PortMin..PortMax: host ports on 127.0.0.1 for the web containers.
	PortMin, PortMax int
	// HealthTimeout is how long a new container may take to become healthy.
	HealthTimeout time.Duration
	// PollEvery is the interval of the health polling.
	PollEvery time.Duration
	// DomainSuffixes: when set, tenants may only use names below these domains.
	DomainSuffixes []string
	// TenantPublic lets tenant accounts switch a site to "public" (reachable from the internet); default: only
	// the device administrator does.
	TenantPublic bool
	// MaxSiteRAMMB and MaxSiteCPUs cap the limits a tenant account may give one site (0 = 4096 MB and 4 CPUs,
	// negative = no cap). The device administrator is not capped.
	MaxSiteRAMMB int
	MaxSiteCPUs  float64
	// SFTPBind is the host address the SFTP port is bound to (empty = 127.0.0.1, see bindSFTP).
	SFTPBind string
	// CronDir keeps the output of cron runs (<CronDir>/<site>.json); empty = in memory only.
	CronDir string
	// Databases switches the shared database servers on (db.go), SFTP the file access (sftp.go).
	Databases, SFTP bool
	// SFTPPort is the host port of the SFTP server (default 2022); SFTPPasswords allows password logins.
	SFTPPort      int
	SFTPPasswords bool
	// DBRAMMB overrides the memory limit of a database server (engine -> MB).
	DBRAMMB map[string]int
}

// Service creates, changes and updates sites. Every operation checks the
// rights of the acting account itself.
type Service struct {
	Config
	portMu   sync.Mutex
	portHeld map[int]bool
	Store    *Store
	Engine   Engine
	Gateway  Gateway
	Host     Host
	Auth     Auth
	Now      func() time.Time
	// Net and Certbot serve the domain assistant (domains.go); nil = unknown / not installed.
	Net     NetProbe
	Certbot Certbot

	certMu    sync.Mutex
	certFails map[string][]time.Time
	certRunMu sync.Mutex
	certRuns  map[string][]time.Time
	cron      cronState
	sec       secretStore
	rev       revealState
	dbMu      sync.Mutex
	sftp      sftpState

	mu     sync.Mutex // serialises the checks and inserts of Do (limits, names, domains)
	cmu    sync.Mutex
	usage  map[string]Usage
	disk   map[string]diskEntry
	diskMu sync.Mutex
}

type diskEntry struct {
	bytes   int64
	partial bool
	at      time.Time
}

// Actions of Request.
const (
	ActCreate   = "site.create"
	ActSettings = "site.settings"
	ActStart    = "site.start"
	ActStop     = "site.stop"
	ActRestart  = "site.restart"
	ActRoll     = "site.update"
	ActDelete   = "site.delete"
	// ActDomainCert requests a certificate for one domain of the site (domains.go).
	ActDomainCert = "site.domain_certificate"
	// ActCronRun runs one cron job now (cron.go).
	ActCronRun = "site.cron_run"
)

// Request is one change; fields that are nil stay as they are.
type Request struct {
	Action string `json:"action"`
	ID     string `json:"id"`
	// Tenant: only the device administrator outside of a tenant may name one on create
	// (empty = a site of the device level).
	Tenant       string             `json:"tenant,omitempty"`
	Name         *string            `json:"name,omitempty"`
	Runtime      string             `json:"runtime,omitempty"`
	Version      string             `json:"version,omitempty"`
	Entry        *string            `json:"entry,omitempty"`
	Domains      *[]string          `json:"domains,omitempty"`
	Env          *map[string]string `json:"env,omitempty"`
	Limits       *Limits            `json:"limits,omitempty"`
	Public       *bool              `json:"public,omitempty"`
	UpdateWindow *string            `json:"update_window,omitempty"`
	Template     string             `json:"template,omitempty"`
	// Confirm must equal the ID for delete.
	Confirm string `json:"confirm,omitempty"`
	// DeleteData also removes www, data and logs (default: they stay).
	DeleteData bool `json:"delete_data,omitempty"`
	// Force: update even when no image is newer.
	Force bool `json:"force,omitempty"`
	// Cron replaces the cron jobs of the site (settings).
	Cron *[]CronJob `json:"cron,omitempty"`
	// Job is the ID of the cron job to run (ActCronRun).
	Job string `json:"job,omitempty"`
	// Domain is the domain a certificate is requested for (ActDomainCert); Confirm must equal it
	// unless Test is set.
	Domain string `json:"domain,omitempty"`
	// Test only rehearses the request against the staging server of Let's Encrypt
	// (certbot --dry-run): nothing is issued or saved.
	Test bool `json:"test,omitempty"`
	// Email is the contact address for a new certbot account; it is handed to certbot and not stored here.
	Email string `json:"email,omitempty"`
	// Databases (db.go): DB is the short name, Engine mariadb or postgres, DumpFirst writes a dump before
	// a delete (Confirm must equal the full name <site>_<name>).
	DB        string `json:"db,omitempty"`
	Engine    string `json:"engine,omitempty"`
	DumpFirst bool   `json:"dump_first,omitempty"`
	// SFTP (sftp.go): Account is the label, Keys replace the public keys, Password sets a password (only
	// when the device allows it; the audit log never keeps it), ClearPassword removes it.
	Account       string    `json:"account,omitempty"`
	Keys          *[]string `json:"keys,omitempty"`
	Password      string    `json:"password,omitempty"`
	ClearPassword bool      `json:"clear_password,omitempty"`
}

// Plan is a prepared action: validated, rights checked, the record written;
// Run does the work as a job.
type Plan struct {
	Title  string
	Lock   string
	Target string
	Run    jobs.Runner
}

func denied(format string, a ...any) error { return model.Errorf(model.KindDenied, format, a...) }

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) pollEvery() time.Duration {
	if s.PollEvery > 0 {
		return s.PollEvery
	}
	return 2 * time.Second
}

func (s *Service) healthTimeout() time.Duration {
	if s.HealthTimeout > 0 {
		return s.HealthTimeout
	}
	return 5 * time.Minute
}

// ---------------- rights ----------------

type access struct {
	user     string
	sysadmin bool
	all      bool   // every site (device administrator outside of a tenant)
	tenant   string // otherwise: sites of this tenant
}

// accessOf decides what the acting account may see and do. It never trusts the
// tenant the web process names more than the membership says.
func (s *Service) accessOf(actor model.Actor) (access, error) {
	if actor.User == "" {
		return access{}, denied("no acting user")
	}
	if s.Auth.IsSysadmin(actor.User) {
		a := access{user: actor.User, sysadmin: true}
		if actor.Tenant == "" {
			a.all = true
			return a, nil
		}
		st, err := s.Auth.Tenants()
		if err != nil {
			return access{}, err
		}
		if _, ok := st.Tenant(actor.Tenant); !ok {
			return access{}, model.Errorf(model.KindNotFound, "unknown tenant")
		}
		a.tenant = actor.Tenant
		return a, nil
	}
	st, err := s.Auth.Tenants()
	if err != nil {
		return access{}, err
	}
	t, m, ok := st.Resolve(actor.User)
	if !ok || t.Disabled || m.Disabled {
		return access{}, denied("not a member of an active tenant")
	}
	if actor.Tenant != m.Tenant {
		return access{}, denied("the request names another tenant than the account belongs to")
	}
	if !m.Has(tenant.PermHosting) {
		return access{}, denied("no permission for hosting")
	}
	return access{user: actor.User, tenant: m.Tenant}, nil
}

func (a access) can(site Site) bool {
	if a.all {
		return true
	}
	t := site.Tenant
	if t == "" {
		t = System
	}
	return t == a.tenant
}

func (s *Service) siteFor(a access, id string) (Site, State, error) {
	st, err := s.Store.Load()
	if err != nil {
		return Site{}, st, err
	}
	site, ok := st.Find(id)
	if !ok || !a.can(site) {
		return Site{}, st, model.Errorf(model.KindNotFound, "no site %q", id)
	}
	return site, st, nil
}

// ---------------- paths ----------------

func (s *Service) siteDir(site Site) string { return site.Dir(s.SysBase, s.TenantBase) }
func (s *Service) cfgDir(id string) string  { return filepath.Join(s.StateDir, id) }

func (s *Service) unit(site Site, slot string, r *Rendered) Unit {
	u := Unit{Project: site.Project(slot), Dir: s.cfgDir(site.ID), File: "compose-" + slot + ".yaml"}
	if r != nil {
		u.Compose = r.Compose
	}
	return u
}

// legacyDBNet tells whether the generated compose file of the slot still joins the shared database
// network ws-db.
func (s *Service) legacyDBNet(site Site, slot string) bool {
	if len(site.Databases) == 0 || slot == "" {
		return false
	}
	b, err := os.ReadFile(filepath.Join(s.cfgDir(site.ID), "compose-"+slot+".yaml"))
	return err == nil && strings.Contains(string(b), `"name": "`+DBNetwork+`"`)
}

func containerNames(site Site, slot string) []string {
	p := site.Project(slot)
	if site.Runtime == "php" {
		return []string{p, p + "-php"}
	}
	return []string{p}
}

// ---------------- checks ----------------

func (s *Service) effectiveWindow(site Site) string {
	if site.UpdateWindow != "" {
		return site.UpdateWindow
	}
	if s.UpdateWindow != "" {
		return s.UpdateWindow
	}
	return "03:00-05:00"
}

func (s *Service) checkDomains(st State, a access, id string, domains []string) error {
	taken := map[string]string{}
	for _, o := range st.Sites {
		if o.ID == id {
			continue
		}
		for _, d := range o.Domains {
			taken[d] = o.ID
		}
	}
	for _, d := range domains {
		if _, ok := taken[d]; ok {
			return model.Errorf(model.KindConflict, "the domain %s is already used by another site", d)
		}
	}
	var reserved map[string]bool
	if s.Gateway != nil {
		reserved = map[string]bool{}
		for _, h := range s.Gateway.Reserved() {
			reserved[strings.ToLower(h)] = true
		}
	}
	for _, d := range domains {
		if reserved[d] {
			// our own vhost of this site is no conflict
			own := false
			for _, o := range st.Sites {
				if o.ID == id && contains(o.Domains, d) {
					own = true
				}
			}
			if !own {
				return model.Errorf(model.KindConflict, "the domain %s is already used by another service of the gateway", d)
			}
		}
	}
	if !a.sysadmin {
		// only names that are new count: a name that was set earlier (by the administrator, or before the
		// suffixes were set) stays as it is
		var had []string
		if cur, ok := st.Find(id); ok {
			had = cur.Domains
		}
		for _, d := range domains {
			if contains(had, d) {
				continue
			}
			if len(s.DomainSuffixes) == 0 {
				return model.Errorf(model.KindDenied, "the domain %s cannot be set here: the administrator has not allowed own domains for tenants ([hosting] domain_suffixes)", d)
			}
			if !s.domainAllowed(d) {
				return model.Errorf(model.KindDenied, "the domain %s is not below an allowed domain (%s)", d, strings.Join(s.DomainSuffixes, ", "))
			}
		}
	}
	return nil
}

func contains(l []string, x string) bool {
	for _, y := range l {
		if y == x {
			return true
		}
	}
	return false
}

// checkSiteCaps keeps one site of a tenant below the per-site caps of the device.
func (s *Service) checkSiteCaps(next Site) error {
	ram, cpus := s.MaxSiteRAMMB, s.MaxSiteCPUs
	if ram == 0 {
		ram = 4096
	}
	if cpus == 0 {
		cpus = 4
	}
	if ram > 0 && next.Limits.RAMMB > ram {
		return model.Errorf(model.KindInvalid, "a site may use at most %d MB of memory (the administrator sets [hosting] max_site_ram_mb)", ram)
	}
	if cpus > 0 && next.Limits.CPUs > cpus {
		return model.Errorf(model.KindInvalid, "a site may use at most %g CPUs (the administrator sets [hosting] max_site_cpus)", cpus)
	}
	return nil
}

// checkPublic: only the device administrator makes a site public, unless [hosting] tenant_public allows it.
func (s *Service) checkPublic(a access, was, now bool) error {
	if now && !was && !a.sysadmin && !s.TenantPublic {
		return model.Errorf(model.KindDenied, "only the administrator may make a site public (it is then reachable from the internet without a login)")
	}
	return nil
}

// checkLimits enforces the limits of the tenant: number of sites, memory and CPU.
func (s *Service) checkLimits(st State, a access, next Site, creating bool) error {
	if next.Tenant == System || next.Tenant == "" {
		return nil
	}
	if !a.sysadmin {
		if err := s.checkSiteCaps(next); err != nil {
			return err
		}
	}
	ts, err := s.Auth.Tenants()
	if err != nil {
		return err
	}
	t, ok := ts.Tenant(next.Tenant)
	if !ok {
		return model.Errorf(model.KindNotFound, "unknown tenant %q", next.Tenant)
	}
	count, ram, cpu := 0, 0, 0
	for _, o := range st.Sites {
		if o.Tenant != next.Tenant || o.ID == next.ID {
			continue
		}
		count++
		ram += o.TotalRAMMB()
		cpu += o.TotalCPUPercent()
	}
	l := t.Limits
	if creating && l.Sites > 0 && count+1 > l.Sites {
		return model.Errorf(model.KindInvalid, "the limit of %d sites of this tenant is reached", l.Sites)
	}
	if l.RAMMB > 0 && ram+next.TotalRAMMB() > l.RAMMB {
		return model.Errorf(model.KindInvalid, "memory limit of the tenant (%d MB) would be exceeded: %d MB are used by other sites, this site needs %d MB", l.RAMMB, ram, next.TotalRAMMB())
	}
	if l.CPUPercent > 0 && cpu+next.TotalCPUPercent() > l.CPUPercent {
		return model.Errorf(model.KindInvalid, "CPU limit of the tenant (%d %%) would be exceeded: %d %% are used by other sites, this site needs %d %%", l.CPUPercent, cpu, next.TotalCPUPercent())
	}
	return nil
}

// ownerFor picks the account the containers run as.
func (s *Service) ownerFor(a access, tenantID string) (string, error) {
	if tenantID == System {
		return a.user, nil
	}
	ts, err := s.Auth.Tenants()
	if err != nil {
		return "", err
	}
	if m, ok := ts.Member(a.user); ok && m.Tenant == tenantID && !m.Disabled {
		return a.user, nil
	}
	// a device administrator acts for the tenant: the first active administrator of it owns the site
	for _, m := range ts.MembersOf(tenantID) {
		if m.Role == tenant.RoleAdmin && !m.Disabled {
			return m.User, nil
		}
	}
	return "", model.Errorf(model.KindInvalid, "the tenant has no active administrator that could own the site")
}

// ---------------- Do ----------------

// Do checks the rights and the request, writes the record and returns the job
// that does the work.
func (s *Service) Do(ctx context.Context, actor model.Actor, r Request) (Plan, error) {
	a, err := s.accessOf(actor)
	if err != nil {
		return Plan{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch r.Action {
	case ActCreate:
		return s.prepareCreate(a, r)
	case ActSettings:
		return s.prepareSettings(a, r)
	case ActStart, ActStop, ActRestart, ActRoll, ActDelete:
		return s.prepareSimple(a, r)
	case ActDomainCert:
		return s.prepareDomainCert(a, r)
	case ActCronRun:
		return s.prepareCronRun(a, r)
	case ActDBCreate, ActDBDelete, ActDBPassword, ActDBDump:
		return s.prepareDB(a, r)
	case ActSFTPCreate, ActSFTPUpdate, ActSFTPDelete:
		return s.prepareSFTP(a, r)
	}
	return Plan{}, model.Errorf(model.KindInvalid, "unknown action %q", r.Action)
}

func (s *Service) checkCommon(a access, site *Site, tenantID string) error {
	if err := site.Limits.Validate(); err != nil {
		return err
	}
	if err := ValidEnv(site.Env); err != nil {
		return err
	}
	if err := ValidEntry(site.Runtime, site.Entry); err != nil {
		return err
	}
	if site.UpdateWindow != "" {
		if _, err := ParseWindow(site.UpdateWindow); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) prepareCreate(a access, r Request) (Plan, error) {
	if err := ValidID(r.ID); err != nil {
		return Plan{}, err
	}
	name := r.ID
	if r.Name != nil && strings.TrimSpace(*r.Name) != "" {
		name = strings.TrimSpace(*r.Name)
	}
	if err := ValidName(name); err != nil {
		return Plan{}, err
	}
	version, err := CheckRuntime(r.Runtime, r.Version)
	if err != nil {
		return Plan{}, err
	}
	tenantID := a.tenant
	if a.all {
		tenantID = r.Tenant
		if tenantID == "" {
			tenantID = System
		}
		if tenantID != System {
			ts, err := s.Auth.Tenants()
			if err != nil {
				return Plan{}, err
			}
			if _, ok := ts.Tenant(tenantID); !ok {
				return Plan{}, model.Errorf(model.KindInvalid, "unknown tenant %q", tenantID)
			}
		}
	}
	tpl := r.Template
	if tpl == "" {
		tpl = "welcome"
	}
	if tpl != "welcome" && tpl != "empty" {
		return Plan{}, model.Errorf(model.KindInvalid, "unknown template %q", tpl)
	}
	site := Site{ID: r.ID, Name: name, Tenant: tenantID, Runtime: r.Runtime, Version: version, State: StateCreating,
		Created: nowRFC(s.now()), Template: tpl, Env: map[string]string{}, Domains: []string{}}
	if r.Entry != nil {
		site.Entry = *r.Entry
	}
	if r.Env != nil {
		site.Env = *r.Env
	}
	if r.Limits != nil {
		site.Limits = *r.Limits
	}
	if r.Public != nil {
		site.Public = *r.Public
		if err := s.checkPublic(a, false, site.Public); err != nil {
			return Plan{}, err
		}
	}
	if r.UpdateWindow != nil {
		site.UpdateWindow = *r.UpdateWindow
	}
	if r.Domains != nil {
		if site.Domains, err = NormalizeDomains(*r.Domains); err != nil {
			return Plan{}, err
		}
	}
	if r.Cron != nil {
		if site.Cron, err = NormalizeCron(*r.Cron); err != nil {
			return Plan{}, err
		}
	}
	if err := s.checkCommon(a, &site, tenantID); err != nil {
		return Plan{}, err
	}
	if site.Owner, err = s.ownerFor(a, tenantID); err != nil {
		return Plan{}, err
	}
	if _, _, err := s.Host.Identity(tenantID, site.Owner); err != nil {
		return Plan{}, err
	}
	st, err := s.Store.Load()
	if err != nil {
		return Plan{}, err
	}
	if _, exists := st.Find(site.ID); exists {
		return Plan{}, model.Errorf(model.KindConflict, "the site ID %q is already in use", site.ID)
	}
	if err := s.checkDomains(st, a, site.ID, site.Domains); err != nil {
		return Plan{}, err
	}
	if err := s.checkLimits(st, a, site, true); err != nil {
		return Plan{}, err
	}
	if err := s.Store.Update(func(st *State) error { st.put(site); return nil }); err != nil {
		return Plan{}, err
	}
	id := site.ID
	return Plan{Title: "Website " + id + ": create", Lock: "hosting:" + id, Target: id,
		Run: func(ctx context.Context, emit func(string)) error {
			return s.roll(ctx, emit, id, rollOpts{first: true, keepStopped: false})
		}}, nil
}

func (s *Service) prepareSettings(a access, r Request) (Plan, error) {
	cur, st, err := s.siteFor(a, r.ID)
	if err != nil {
		return Plan{}, err
	}
	if cur.State == StateCreating || cur.State == StateUpdating || cur.State == StateDeleting {
		return Plan{}, model.Errorf(model.KindBusy, "the site is busy (%s)", cur.State)
	}
	next := cloneSite(cur)
	if r.Name != nil {
		next.Name = strings.TrimSpace(*r.Name)
		if err := ValidName(next.Name); err != nil {
			return Plan{}, err
		}
	}
	if r.Runtime != "" && r.Runtime != cur.Runtime {
		return Plan{}, model.Errorf(model.KindInvalid, "the runtime of a site cannot be changed: create a new site")
	}
	if r.Version != "" {
		if next.Version, err = CheckRuntime(cur.Runtime, r.Version); err != nil {
			return Plan{}, err
		}
	}
	if r.Entry != nil {
		next.Entry = *r.Entry
	}
	if r.Env != nil {
		next.Env = *r.Env
	}
	if r.Limits != nil {
		next.Limits = *r.Limits
	}
	if r.Public != nil {
		next.Public = *r.Public
		if err := s.checkPublic(a, cur.Public, next.Public); err != nil {
			return Plan{}, err
		}
	}
	if r.UpdateWindow != nil {
		next.UpdateWindow = *r.UpdateWindow
	}
	if r.Domains != nil {
		if next.Domains, err = NormalizeDomains(*r.Domains); err != nil {
			return Plan{}, err
		}
	}
	if r.Cron != nil {
		if next.Cron, err = NormalizeCron(*r.Cron); err != nil {
			return Plan{}, err
		}
	}
	if err := s.checkCommon(a, &next, next.Tenant); err != nil {
		return Plan{}, err
	}
	if err := s.checkDomains(st, a, next.ID, next.Domains); err != nil {
		return Plan{}, err
	}
	if err := s.checkLimits(st, a, next, false); err != nil {
		return Plan{}, err
	}
	needRoll := next.Version != cur.Version || next.Entry != cur.Entry || !sameEnv(next.Env, cur.Env) || next.Limits != cur.Limits
	gwChange := !equalStrings(next.Domains, cur.Domains) || next.Public != cur.Public || next.Name != cur.Name
	id := cur.ID
	mutate := func(x *Site) {
		x.Name, x.Version, x.Entry, x.Env, x.Limits, x.Public, x.UpdateWindow, x.Domains = next.Name, next.Version, next.Entry, next.Env, next.Limits, next.Public, next.UpdateWindow, next.Domains
		x.Cron = next.Cron
	}
	title := "Website " + id + ": settings"
	if needRoll {
		return Plan{Title: title, Lock: "hosting:" + id, Target: id, Run: func(ctx context.Context, emit func(string)) error {
			return s.roll(ctx, emit, id, rollOpts{mutate: mutate, keepStopped: cur.State == StateStopped})
		}}, nil
	}
	return Plan{Title: title, Lock: "hosting:" + id, Target: id, Run: func(ctx context.Context, emit func(string)) error {
		return s.applyMeta(ctx, emit, id, mutate, gwChange)
	}}, nil
}

func sameEnv(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || w != v {
			return false
		}
	}
	return true
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (s *Service) prepareSimple(a access, r Request) (Plan, error) {
	cur, _, err := s.siteFor(a, r.ID)
	if err != nil {
		return Plan{}, err
	}
	id := cur.ID
	lock := "hosting:" + id
	busy := cur.State == StateCreating || cur.State == StateUpdating || cur.State == StateDeleting
	if busy && r.Action != ActDelete {
		return Plan{}, model.Errorf(model.KindBusy, "the site is busy (%s)", cur.State)
	}
	switch r.Action {
	case ActStart:
		return Plan{Title: "Website " + id + ": start", Lock: lock, Target: id,
			Run: func(ctx context.Context, emit func(string)) error { return s.start(ctx, emit, id) }}, nil
	case ActStop:
		return Plan{Title: "Website " + id + ": stop", Lock: lock, Target: id,
			Run: func(ctx context.Context, emit func(string)) error { return s.stop(ctx, emit, id) }}, nil
	case ActRestart:
		return Plan{Title: "Website " + id + ": restart", Lock: lock, Target: id,
			Run: func(ctx context.Context, emit func(string)) error { return s.restart(ctx, emit, id) }}, nil
	case ActRoll:
		force := r.Force
		return Plan{Title: "Website " + id + ": update", Lock: lock, Target: id,
			Run: func(ctx context.Context, emit func(string)) error {
				return s.roll(ctx, emit, id, rollOpts{pull: true, onlyIfNewer: !force, keepStopped: cur.State == StateStopped})
			}}, nil
	case ActDelete:
		if r.Confirm != id {
			return Plan{}, model.Errorf(model.KindInvalid, "type the ID of the site (%s) to confirm", id)
		}
		if len(cur.Databases) > 0 {
			return Plan{}, model.Errorf(model.KindInvalid, "the site still has %d database(s) with data: delete them first (with a dump if you may need them)", len(cur.Databases))
		}
		del := r.DeleteData
		return Plan{Title: "Website " + id + ": delete", Lock: lock, Target: id,
			Run: func(ctx context.Context, emit func(string)) error { return s.remove(ctx, emit, id, del) }}, nil
	}
	return Plan{}, model.Errorf(model.KindInvalid, "unknown action %q", r.Action)
}

// ---------------- state helpers ----------------

func (s *Service) set(id string, fn func(*Site)) {
	_ = s.Store.Update(func(st *State) error {
		if x, ok := st.Find(id); ok {
			fn(&x)
			st.put(x)
		}
		return nil
	})
}

func (s *Service) get(id string) (Site, error) {
	st, err := s.Store.Load()
	if err != nil {
		return Site{}, err
	}
	x, ok := st.Find(id)
	if !ok {
		return Site{}, model.Errorf(model.KindNotFound, "no site %q", id)
	}
	return x, nil
}

// ---------------- jobs ----------------

type rollOpts struct {
	mutate      func(*Site)
	pull        bool // pull the images first
	onlyIfNewer bool // stop when no image changed (automatic updates)
	first       bool // the site was just created: prepare the folders
	keepStopped bool // the site was stopped: stop the new containers again
}

// releasePort ends the reservation made by allocPort (the roll has stored or dropped the port).
func (s *Service) releasePort(p int) {
	s.portMu.Lock()
	delete(s.portHeld, p)
	s.portMu.Unlock()
}

func (s *Service) allocPort(st State, cur Site) (int, error) {
	lo, hi := s.PortMin, s.PortMax
	if lo == 0 {
		lo = 18000
	}
	if hi == 0 {
		hi = lo + 999
	}
	used := map[int]bool{}
	for _, o := range st.Sites {
		if o.Port > 0 {
			used[o.Port] = true
		}
	}
	// ports chosen by rolls that are still running: nothing listens there yet, so two parallel
	// jobs would pick the same free port
	s.portMu.Lock()
	defer s.portMu.Unlock()
	for p := lo; p <= hi; p++ {
		if !used[p] && !s.portHeld[p] && s.Host.PortFree(p) {
			if s.portHeld == nil {
				s.portHeld = map[int]bool{}
			}
			s.portHeld[p] = true
			return p, nil
		}
	}
	return 0, model.Errorf(model.KindUnavailable, "no free host port between %d and %d", lo, hi)
}

// roll starts a new generation of the site next to the running one, waits until
// it is healthy, switches the gateway and stops the old one. On any error the
// old generation keeps running and the new one is removed.
func (s *Service) roll(ctx context.Context, emit func(string), id string, o rollOpts) (err error) {
	cur, err := s.get(id)
	if err != nil {
		return err
	}
	next := cloneSite(cur)
	if o.mutate != nil {
		o.mutate(&next)
	}
	hadSlot := cur.Slot != ""
	newSlot := "a"
	if hadSlot {
		newSlot = SlotOther(cur.Slot)
	}
	prevState := cur.State
	prevResult := cur.Update
	if o.first {
		prevState = StateFailed
	}
	busyState := StateUpdating
	if o.first {
		busyState = StateCreating
	}
	now := nowRFC(s.now())
	s.set(id, func(x *Site) {
		x.State = busyState
		if o.pull {
			x.Update.LastCheck = now
		}
	})
	var newUnit Unit
	started := false
	fail := func(e error) error {
		emit("error: " + e.Error())
		if started {
			emit("removing the new containers, the previous version stays in service")
			dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
			_ = s.Engine.Down(dctx, newUnit)
			cancel()
		}
		s.set(id, func(x *Site) {
			x.State = prevState
			if !hadSlot {
				x.State = StateFailed
			}
			x.Error = e.Error()
			x.Update.Result, x.Update.Error = "failed", e.Error()
			if !o.pull {
				x.Update.LastCheck = prevResult.LastCheck
			}
		})
		return e
	}
	uid, gid, err := s.Host.Identity(next.Tenant, next.Owner)
	if err != nil {
		return fail(err)
	}
	dir := s.siteDir(next)
	if o.first {
		emit("preparing " + dir)
		var starter map[string][]byte
		if next.Template != "empty" {
			starter = Starter(next.Runtime, next.Template)
		}
		if err := s.Host.Prepare(dir, uid, gid, starter); err != nil {
			return fail(err)
		}
	}
	if err := s.Host.CheckFolder(dir); err != nil {
		return fail(err)
	}
	if next.Limits.DiskMB > 0 {
		if used, _, derr := s.Host.DiskUsage(ctx, dir); derr == nil && used > int64(next.Limits.DiskMB)<<20 {
			return fail(model.Errorf(model.KindInvalid, "the site uses %d MB but its disk limit is %d MB: free space or raise the limit", used>>20, next.Limits.DiskMB))
		}
	}
	st, err := s.Store.Load()
	if err != nil {
		return fail(err)
	}
	port, err := s.allocPort(st, cur)
	if err != nil {
		return fail(err)
	}
	defer s.releasePort(port)
	images := Images(next, s.Images)
	dbs, err := s.bindings(next)
	if err != nil {
		return fail(err)
	}
	for _, eng := range enginesOf(dbs) {
		if err := s.ensureEngine(ctx, emit, eng); err != nil {
			return fail(err)
		}
	}
	rd, err := Render(RenderParams{Site: next, Slot: newSlot, Port: port, UID: uid, GID: gid, Dir: dir, CfgDir: s.cfgDir(id), Images: images, DBs: dbs})
	if err != nil {
		return fail(err)
	}
	files := rd.Files
	files[rd.ComposeFile] = rd.Compose
	if err := s.Host.WriteConfig(s.cfgDir(id), files); err != nil {
		return fail(err)
	}
	newUnit = s.unit(next, newSlot, &rd)
	if err := s.Engine.EnsureNetwork(ctx, next.Network()); err != nil {
		return fail(err)
	}
	if err := s.attachDBNet(ctx, emit, next, dbs, false); err != nil {
		return fail(err)
	}
	refs := imageRefs(images)
	if o.pull {
		emit("pulling images: " + strings.Join(refs, ", "))
		if err := s.Engine.Pull(ctx, newUnit); err != nil {
			return fail(err)
		}
	}
	ids, _ := s.Engine.ImageIDs(ctx, refs)
	newImages := map[string]string{}
	changed := !hadSlot
	for svc, ref := range images {
		newImages[svc] = ids[ref]
		if ids[ref] == "" || ids[ref] != cur.Update.Images[svc] {
			changed = true
		}
	}
	if o.onlyIfNewer && !changed && prevState == StateRunning {
		emit("no newer image: nothing to update")
		s.set(id, func(x *Site) {
			x.State = prevState
			x.Update.Result, x.Update.Error, x.Error = "current", "", ""
		})
		return nil
	}
	emit(fmt.Sprintf("starting the new version in slot %s on 127.0.0.1:%d", newSlot, port))
	started = true
	if err := s.Engine.Up(ctx, newUnit); err != nil {
		return fail(err)
	}
	if err := s.waitReady(ctx, emit, next, newSlot); err != nil {
		return fail(err)
	}
	emit("the new version is healthy")
	if ids, err := s.Engine.ImageIDs(ctx, refs); err == nil {
		for svc, ref := range images {
			newImages[svc] = ids[ref]
		}
	}
	// switch the gateway
	gw := GatewayInfo{}
	if len(next.Domains) > 0 && s.Gateway != nil {
		if ok, why := s.Gateway.Available(); !ok {
			gw.Error = why
			emit("gateway not available: " + why)
		} else if err := s.Gateway.Apply(ctx, GatewaySite{ID: next.ID, Name: next.Name, Hosts: next.Domains,
			Target: fmt.Sprintf("127.0.0.1:%d", port), Public: next.Public}); err != nil {
			if cur.Gateway.OK && hadSlot {
				return fail(fmt.Errorf("the gateway could not switch to the new version: %v", err))
			}
			gw.Error = err.Error()
			emit("gateway: " + err.Error())
		} else {
			gw.OK = true
			emit("gateway now points to the new version")
		}
	} else if s.Gateway != nil && (len(cur.Domains) > 0 || cur.Gateway.OK) {
		_ = s.Gateway.Remove(ctx, next.ID)
		emit("no domains: the gateway entry was removed")
	}
	if o.keepStopped {
		emit("the site was stopped: stopping the new containers again")
		_ = s.Engine.Stop(ctx, newUnit)
	}
	// the old generation goes away
	if hadSlot {
		emit("stopping the previous version (slot " + cur.Slot + ")")
		old := s.unit(cur, cur.Slot, nil)
		dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		if err := s.Engine.Down(dctx, old); err != nil {
			emit("warning: " + err.Error())
		}
		cancel()
	}
	// the old containers left the database network: now detach what the site no longer uses (or drop the network)
	if err := s.attachDBNet(ctx, emit, next, dbs, true); err != nil {
		emit("warning: " + err.Error())
	}
	final := StateRunning
	if o.keepStopped {
		final = StateStopped
	}
	if err := s.Store.Update(func(st *State) error {
		x, ok := st.Find(id)
		if !ok {
			return nil
		}
		next.State, next.Slot, next.Port, next.Gateway, next.Error = final, newSlot, port, gw, ""
		next.Update = x.Update
		next.SFTP = x.SFTP // changed by the SFTP jobs, which do not hold the site lock
		next.Update.Images = newImages
		next.Update.Result, next.Update.Error = "ok", ""
		if o.pull {
			next.Update.LastCheck = x.Update.LastCheck
		}
		if changed {
			next.Update.LastUpdate = now
		}
		st.put(next)
		return nil
	}); err != nil {
		return err
	}
	emit("done")
	return nil
}

func imageRefs(m map[string]string) []string {
	var out []string
	for _, r := range m {
		out = append(out, r)
	}
	sort.Strings(out)
	return out
}

// waitReady polls until every container of the slot is running and healthy.
func (s *Service) waitReady(ctx context.Context, emit func(string), site Site, slot string) error {
	return s.waitNames(ctx, emit, containerNames(site, slot))
}

// waitNames polls until the named containers are running and healthy.
func (s *Service) waitNames(ctx context.Context, emit func(string), names []string) error {
	deadline := time.Now().Add(s.healthTimeout())
	last := ""
	for {
		cs, err := s.Engine.Containers(ctx)
		if err != nil {
			return err
		}
		by := map[string]model.Container{}
		for _, c := range cs {
			by[c.Name] = c
		}
		ready := true
		for _, n := range names {
			c, ok := by[n]
			switch {
			case !ok:
				ready = false
				last = n + ": not created"
			case c.State == "exited" || c.State == "dead":
				return s.notReady(ctx, n, "stopped unexpectedly ("+c.Status+")")
			case c.Health == "unhealthy":
				return s.notReady(ctx, n, "is unhealthy")
			case c.State != "running" || c.Health == "starting":
				ready = false
				last = n + ": " + c.Status
			}
		}
		if ready {
			return nil
		}
		if time.Now().After(deadline) {
			return model.Errorf(model.KindUnavailable, "the new containers were not healthy within %s (%s)", s.healthTimeout().Round(time.Second), last)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(s.pollEvery()):
		}
	}
}

func (s *Service) notReady(ctx context.Context, name, why string) error {
	msg := name + " " + why
	if l, err := s.Engine.Logs(ctx, name, 8); err == nil && len(l) > 0 {
		msg += ": " + strings.Join(l, " | ")
	}
	return model.Errorf(model.KindUnavailable, "%s", msg)
}

func (s *Service) start(ctx context.Context, emit func(string), id string) error {
	cur, err := s.get(id)
	if err != nil {
		return err
	}
	if cur.Slot == "" || cur.State == StateFailed {
		emit("the site has no running version yet: setting it up")
		return s.roll(ctx, emit, id, rollOpts{first: cur.Slot == "" && cur.Update.LastUpdate == ""})
	}
	if s.legacyDBNet(cur, cur.Slot) {
		emit("the site still uses the shared database network: rolling it onto its own network")
		return s.roll(ctx, emit, id, rollOpts{})
	}
	if err := s.Host.CheckFolder(s.siteDir(cur)); err != nil {
		return err
	}
	u := s.unit(cur, cur.Slot, nil)
	if dbs, err := s.bindings(cur); err == nil {
		for _, eng := range enginesOf(dbs) {
			if err := s.ensureEngine(ctx, emit, eng); err != nil {
				return err
			}
		}
	}
	emit("starting " + u.Project)
	if err := s.Engine.EnsureNetwork(ctx, cur.Network()); err != nil {
		return err
	}
	if dbs, err := s.bindings(cur); err == nil {
		if err := s.attachDBNet(ctx, emit, cur, dbs, false); err != nil {
			return err
		}
	}
	if err := s.Engine.Up(ctx, u); err != nil {
		return err
	}
	if err := s.waitReady(ctx, emit, cur, cur.Slot); err != nil {
		s.set(id, func(x *Site) { x.Error = err.Error() })
		return err
	}
	s.set(id, func(x *Site) { x.State, x.Error = StateRunning, "" })
	return nil
}

func (s *Service) stop(ctx context.Context, emit func(string), id string) error {
	cur, err := s.get(id)
	if err != nil {
		return err
	}
	if cur.Slot != "" {
		emit("stopping " + cur.Project(cur.Slot))
		if err := s.Engine.Stop(ctx, s.unit(cur, cur.Slot, nil)); err != nil {
			return err
		}
	}
	s.set(id, func(x *Site) { x.State, x.Error = StateStopped, "" })
	return nil
}

func (s *Service) restart(ctx context.Context, emit func(string), id string) error {
	cur, err := s.get(id)
	if err != nil {
		return err
	}
	if cur.Slot == "" {
		return s.start(ctx, emit, id)
	}
	if s.legacyDBNet(cur, cur.Slot) {
		emit("the site still uses the shared database network: rolling it onto its own network")
		return s.roll(ctx, emit, id, rollOpts{keepStopped: cur.State == StateStopped})
	}
	emit("restarting " + cur.Project(cur.Slot))
	if err := s.Engine.Restart(ctx, s.unit(cur, cur.Slot, nil)); err != nil {
		return err
	}
	if err := s.waitReady(ctx, emit, cur, cur.Slot); err != nil {
		s.set(id, func(x *Site) { x.Error = err.Error() })
		return err
	}
	s.set(id, func(x *Site) { x.State, x.Error = StateRunning, "" })
	return nil
}

// applyMeta changes what needs no new container: name, update window, and the
// gateway entry for domains and reachability.
func (s *Service) applyMeta(ctx context.Context, emit func(string), id string, mutate func(*Site), gwChange bool) error {
	cur, err := s.get(id)
	if err != nil {
		return err
	}
	next := cloneSite(cur)
	mutate(&next)
	gw := cur.Gateway
	if gwChange && s.Gateway != nil {
		switch {
		case len(next.Domains) == 0:
			if err := s.Gateway.Remove(ctx, id); err != nil {
				return err
			}
			gw = GatewayInfo{}
			emit("no domains: the gateway entry was removed")
		case next.Port > 0:
			gw = s.applyGateway(ctx, emit, next)
			// keep the settings; the page shows the problem next to the domain
		}
	}
	s.set(id, func(x *Site) {
		mutate(x)
		x.Gateway = gw
	})
	return nil
}

func (s *Service) remove(ctx context.Context, emit func(string), id string, deleteData bool) error {
	cur, err := s.get(id)
	if err != nil {
		return err
	}
	s.set(id, func(x *Site) { x.State = StateDeleting })
	for _, slot := range []string{"a", "b"} {
		emit("removing containers of slot " + slot)
		if err := s.Engine.Down(ctx, s.unit(cur, slot, nil)); err != nil {
			s.set(id, func(x *Site) { x.State, x.Error = StateFailed, err.Error() })
			return err
		}
	}
	if s.Gateway != nil {
		if err := s.Gateway.Remove(ctx, id); err != nil {
			emit("warning: gateway: " + err.Error())
		}
	}
	if err := s.Engine.RemoveNetwork(ctx, cur.Network()); err != nil {
		emit("warning: network: " + err.Error())
	}
	s.dropDBNet(ctx, emit, cur)
	if err := s.Host.Remove(s.cfgDir(id)); err != nil {
		emit("warning: " + err.Error())
	}
	if deleteData {
		emit("deleting the files of the site")
		if err := s.Host.Remove(s.siteDir(cur)); err != nil {
			return err
		}
	} else {
		emit("the files stay in " + s.siteDir(cur))
	}
	s.cmu.Lock()
	delete(s.usage, id)
	s.cmu.Unlock()
	s.cronForget(id)
	if err := s.Store.Update(func(st *State) error { st.remove(id); return nil }); err != nil {
		return err
	}
	if len(cur.SFTP) > 0 && s.SFTP {
		var logins []string
		for _, ac := range cur.SFTP {
			logins = append(logins, ac.Login)
		}
		if err := s.syncSFTP(ctx, emit, logins...); err != nil {
			emit("warning: SFTP: " + err.Error())
		}
	}
	return nil
}

// enginesOf lists the distinct engines of the bindings.
func enginesOf(dbs []DBBinding) []string {
	var out []string
	seen := map[string]bool{}
	for _, d := range dbs {
		if !seen[d.Engine] {
			seen[d.Engine] = true
			out = append(out, d.Engine)
		}
	}
	return out
}

// ---------------- automatic updates ----------------

// Due lists the sites whose update window is open now and that were not checked today.
func (s *Service) Due() []string {
	st, err := s.Store.Load()
	if err != nil {
		return nil
	}
	now := s.now()
	var out []string
	for _, x := range st.Sites {
		if x.State != StateRunning || x.Slot == "" {
			continue
		}
		w, err := ParseWindow(s.effectiveWindow(x))
		if err != nil || !w.Contains(now) {
			continue
		}
		if x.Update.LastCheck != "" {
			if t, err := time.Parse(time.RFC3339, x.Update.LastCheck); err == nil {
				y1, m1, d1 := t.In(now.Location()).Date()
				y2, m2, d2 := now.Date()
				if y1 == y2 && m1 == m2 && d1 == d2 {
					continue
				}
			}
		}
		out = append(out, x.ID)
	}
	return out
}

// AutoPlan is the update job of one site, started by the helper itself (no
// acting account): it only pulls and rolls when an image changed.
func (s *Service) AutoPlan(id string) (Plan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, err := s.get(id)
	if err != nil {
		return Plan{}, err
	}
	if cur.State != StateRunning {
		return Plan{}, model.Errorf(model.KindBusy, "the site is not running")
	}
	return Plan{Title: "Website " + id + ": automatic update", Lock: "hosting:" + id, Target: id,
		Run: func(ctx context.Context, emit func(string)) error {
			return s.roll(ctx, emit, id, rollOpts{pull: true, onlyIfNewer: true})
		}}, nil
}

// Recover repairs the states a helper restart left behind: a job that was cut
// short leaves "creating", "updating" or "deleting". The old generation of an
// update is still the active one (the switch is the last step), so the site
// goes back to running; the others are marked failed and can be started or deleted.
func (s *Service) Recover() int {
	n := 0
	_ = s.Store.Update(func(st *State) error {
		for i := range st.Sites {
			x := &st.Sites[i]
			switch x.State {
			case StateUpdating:
				x.State, x.Error = StateRunning, "an update was interrupted; the previous version stays in service"
			case StateCreating, StateDeleting:
				x.State, x.Error = StateFailed, "interrupted: start the site again or delete it"
			default:
				continue
			}
			n++
		}
		return nil
	})
	return n
}

// Abandon removes the record of a site whose creation job could not be started.
func (s *Service) Abandon(id string) error {
	return s.Store.Update(func(st *State) error {
		if x, ok := st.Find(id); ok && x.State == StateCreating && x.Slot == "" {
			st.remove(id)
		}
		return nil
	})
}
