package hosting

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"nasportal/internal/model"
	"nasportal/internal/tenant"
)

// Live is what the containers of the active slot do right now.
type Live struct {
	// Status: running, starting, unhealthy, stopped, missing (no containers), or the state of the site while it changes.
	Status     string   `json:"status"`
	Containers []string `json:"containers"`
	// Detail is the Docker status text of the web container ("Up 3 hours (healthy)").
	Detail string `json:"detail,omitempty"`
}

// DomainInfo is a domain with the state of its certificate.
type DomainInfo struct {
	Name string     `json:"name"`
	TLS  CertStatus `json:"tls"`
	// Vhost: the gateway serves the site under this name.
	Vhost bool `json:"vhost"`
	// Outside: a domain of a tenant site that is not below an allowed domain (domain_suffixes); it was set
	// before the rule or by the administrator and stays, a tenant account cannot add such a name.
	Outside bool `json:"outside,omitempty"`
}

// SiteView is a site as the page shows it.
type SiteView struct {
	Site
	Live Live `json:"live"`
	// Folder is the path of the site folder (www, data, logs below it).
	Folder       string       `json:"folder"`
	DiskUsedMB   int          `json:"disk_used_mb"`
	DiskPartial  bool         `json:"disk_partial,omitempty"`
	DiskOver     bool         `json:"disk_over"`
	Usage        *Usage       `json:"usage,omitempty"`
	LastActivity int64        `json:"last_activity,omitempty"`
	DomainInfo   []DomainInfo `json:"domain_info"`
	// Window is the update window in effect (the own one or the default of the device).
	Window string `json:"window"`
	// Images are the images in use (service -> reference).
	Images map[string]string `json:"images"`
	URL    string            `json:"url,omitempty"`
}

// TenantUse is the use of the limits of the tenant.
type TenantUse struct {
	Tenant     string        `json:"tenant"`
	Limits     tenant.Limits `json:"limits"`
	Sites      int           `json:"sites"`
	RAMMB      int           `json:"ram_mb"`
	CPUPercent int           `json:"cpu_percent"`
}

// Overview is the answer of the list.
type Overview struct {
	Sites     []SiteView `json:"sites"`
	Runtimes  []Runtime  `json:"runtimes"`
	Templates []string   `json:"templates"`
	Gateway   struct {
		OK  bool   `json:"ok"`
		Why string `json:"why,omitempty"`
	} `json:"gateway"`
	// UpdateWindow is the default window of the device.
	UpdateWindow string `json:"update_window"`
	// Tenant: set when the account works inside a tenant.
	Tenant string     `json:"tenant,omitempty"`
	Use    *TenantUse `json:"use,omitempty"`
	// All: the account sees the sites of every tenant.
	All            bool     `json:"all"`
	DomainSuffixes []string `json:"domain_suffixes,omitempty"`
	// Databases: the database servers (state, memory); SFTP: the file access server.
	Databases DBOverview   `json:"databases"`
	SFTP      SFTPOverview `json:"sftp"`
}

// DBOverview is the head of the databases tab: are the servers on, how much memory do they use.
type DBOverview struct {
	Enabled bool            `json:"enabled"`
	Engines []DBEngineState `json:"engines"`
}

// List returns the sites the account may see.
func (s *Service) List(ctx context.Context, actor model.Actor) (Overview, error) {
	a, err := s.accessOf(actor)
	if err != nil {
		return Overview{}, err
	}
	st, err := s.Store.Load()
	if err != nil {
		return Overview{}, err
	}
	ov := Overview{Sites: []SiteView{}, Runtimes: Runtimes(), Templates: Templates(), UpdateWindow: s.effectiveWindow(Site{}),
		Tenant: a.tenant, All: a.all}
	if !a.sysadmin {
		ov.DomainSuffixes = s.DomainSuffixes
	}
	if s.Gateway != nil {
		ov.Gateway.OK, ov.Gateway.Why = s.Gateway.Available()
	}
	var mine []Site
	for _, x := range st.Sites {
		if a.can(x) {
			mine = append(mine, x)
		}
	}
	cs, _ := s.Engine.Containers(ctx)
	byName := map[string]model.Container{}
	for _, c := range cs {
		byName[c.Name] = c
	}
	usage := s.usageFor(ctx, mine, byName, 15*time.Second)
	for _, x := range mine {
		ov.Sites = append(ov.Sites, s.view(ctx, x, byName, usage[x.ID]))
	}
	sort.Slice(ov.Sites, func(i, j int) bool {
		if ov.Sites[i].Tenant != ov.Sites[j].Tenant {
			return ov.Sites[i].Tenant < ov.Sites[j].Tenant
		}
		return ov.Sites[i].ID < ov.Sites[j].ID
	})
	ov.Databases = DBOverview{Enabled: s.Databases, Engines: s.engineStates(ctx, mine)}
	ov.SFTP = s.sftpOverview(ctx, mine)
	if a.tenant != "" && a.tenant != System {
		if ts, err := s.Auth.Tenants(); err == nil {
			if t, ok := ts.Tenant(a.tenant); ok {
				u := &TenantUse{Tenant: t.ID, Limits: t.Limits, Sites: len(mine)}
				for _, x := range mine {
					u.RAMMB += x.TotalRAMMB()
					u.CPUPercent += x.TotalCPUPercent()
				}
				ov.Use = u
			}
		}
	}
	return ov, nil
}

// Get returns one site.
func (s *Service) Get(ctx context.Context, actor model.Actor, id string) (SiteView, error) {
	a, err := s.accessOf(actor)
	if err != nil {
		return SiteView{}, err
	}
	x, _, err := s.siteFor(a, id)
	if err != nil {
		return SiteView{}, err
	}
	cs, _ := s.Engine.Containers(ctx)
	byName := map[string]model.Container{}
	for _, c := range cs {
		byName[c.Name] = c
	}
	usage := s.usageFor(ctx, []Site{x}, byName, 4*time.Second)
	return s.view(ctx, x, byName, usage[x.ID]), nil
}

func (s *Service) live(x Site, by map[string]model.Container) Live {
	l := Live{Status: x.State, Containers: []string{}}
	switch x.State {
	case StateCreating, StateUpdating, StateDeleting, StateFailed:
		return l
	}
	if x.Slot == "" {
		l.Status = "missing"
		return l
	}
	names := containerNames(x, x.Slot)
	status := "running"
	for _, n := range names {
		c, ok := by[n]
		if !ok {
			status = "missing"
			continue
		}
		l.Containers = append(l.Containers, n)
		if n == names[0] {
			l.Detail = c.Status
		}
		switch {
		case c.State != "running":
			if status != "missing" {
				status = "stopped"
			}
		case c.Health == "unhealthy":
			status = "unhealthy"
		case c.Health == "starting" && status == "running":
			status = "starting"
		}
	}
	l.Status = status
	return l
}

func (s *Service) view(ctx context.Context, x Site, by map[string]model.Container, u *Usage) SiteView {
	v := SiteView{Site: x, Live: s.live(x, by), Folder: s.siteDir(x), Window: s.effectiveWindow(x), Images: Images(x, s.Images),
		DomainInfo: []DomainInfo{}, Usage: u}
	if v.Domains == nil {
		v.Domains = []string{}
	}
	if v.Env == nil {
		v.Env = map[string]string{}
	}
	used, partial := s.diskUsage(ctx, x)
	v.DiskUsedMB, v.DiskPartial = int(used>>20), partial
	v.DiskOver = x.Limits.DiskMB > 0 && v.DiskUsedMB > x.Limits.DiskMB
	for _, d := range x.Domains {
		di := DomainInfo{Name: d, Vhost: x.Gateway.OK, Outside: x.Tenant != "" && x.Tenant != System && !s.domainAllowed(d)}
		if s.Gateway != nil {
			di.TLS = s.Gateway.Cert(d)
		}
		v.DomainInfo = append(v.DomainInfo, di)
	}
	if len(x.Domains) > 0 {
		v.URL = "https://" + x.Domains[0]
	}
	if s.Gateway != nil && x.Gateway.OK {
		v.LastActivity = s.Gateway.Activity(x.ID)
	}
	return v
}

func (s *Service) diskUsage(ctx context.Context, x Site) (int64, bool) {
	s.diskMu.Lock()
	if s.disk == nil {
		s.disk = map[string]diskEntry{}
	}
	e, ok := s.disk[x.ID]
	s.diskMu.Unlock()
	if ok && time.Since(e.at) < 90*time.Second {
		return e.bytes, e.partial
	}
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	b, partial, err := s.Host.DiskUsage(cctx, s.siteDir(x))
	if err != nil {
		return e.bytes, e.partial
	}
	s.diskMu.Lock()
	s.disk[x.ID] = diskEntry{bytes: b, partial: partial, at: time.Now()}
	s.diskMu.Unlock()
	return b, partial
}

// usageFor samples the running containers of the sites (in parallel, cached).
func (s *Service) usageFor(ctx context.Context, sites []Site, by map[string]model.Container, maxAge time.Duration) map[string]*Usage {
	out := map[string]*Usage{}
	var wg sync.WaitGroup
	var mu sync.Mutex
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for _, x := range sites {
		if x.Slot == "" || (x.State != StateRunning && x.State != StateUpdating) {
			continue
		}
		s.cmu.Lock()
		c, ok := s.usage[x.ID]
		s.cmu.Unlock()
		if ok && time.Since(time.Unix(c.At, 0)) < maxAge {
			cc := c
			out[x.ID] = &cc
			continue
		}
		wg.Add(1)
		go func(x Site) {
			defer wg.Done()
			var sum Usage
			got := false
			for _, n := range containerNames(x, x.Slot) {
				if c, ok := by[n]; !ok || c.State != "running" {
					continue
				}
				u, err := s.Engine.Stats(cctx, n)
				if err != nil {
					continue
				}
				got = true
				sum.CPUPercent += u.CPUPercent
				sum.MemMB += u.MemMB
				sum.MemLimitMB += u.MemLimitMB
				sum.NetRx += u.NetRx
				sum.NetTx += u.NetTx
				sum.PIDs += u.PIDs
			}
			if !got {
				return
			}
			sum.At = time.Now().Unix()
			s.cmu.Lock()
			if s.usage == nil {
				s.usage = map[string]Usage{}
			}
			s.usage[x.ID] = sum
			s.cmu.Unlock()
			mu.Lock()
			out[x.ID] = &sum
			mu.Unlock()
		}(x)
	}
	wg.Wait()
	return out
}

// Stats returns a fresh sample of one site.
func (s *Service) Stats(ctx context.Context, actor model.Actor, id string) (Usage, error) {
	a, err := s.accessOf(actor)
	if err != nil {
		return Usage{}, err
	}
	x, _, err := s.siteFor(a, id)
	if err != nil {
		return Usage{}, err
	}
	cs, _ := s.Engine.Containers(ctx)
	by := map[string]model.Container{}
	for _, c := range cs {
		by[c.Name] = c
	}
	u := s.usageFor(ctx, []Site{x}, by, 0)[id]
	if u == nil {
		return Usage{}, model.Errorf(model.KindUnavailable, "the site is not running")
	}
	return *u, nil
}

// Logs returns the last lines of the containers of the active slot (php-fpm lines are marked).
func (s *Service) Logs(ctx context.Context, actor model.Actor, id string, tail int) ([]string, error) {
	a, err := s.accessOf(actor)
	if err != nil {
		return nil, err
	}
	x, _, err := s.siteFor(a, id)
	if err != nil {
		return nil, err
	}
	if x.Slot == "" {
		return []string{}, nil
	}
	if tail < 1 || tail > 2000 {
		tail = 200
	}
	var out []string
	for i, n := range containerNames(x, x.Slot) {
		l, err := s.Engine.Logs(ctx, n, tail)
		if err != nil {
			if model.KindOf(err) == model.KindNotFound {
				continue
			}
			return nil, err
		}
		for _, line := range l {
			if i > 0 {
				line = "[php] " + line
			}
			out = append(out, line)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return sortKey(out[i]) < sortKey(out[j]) })
	if len(out) > tail {
		out = out[len(out)-tail:]
	}
	if out == nil {
		out = []string{}
	}
	return out, nil
}

// sortKey orders merged log lines by their timestamp (Docker writes it first).
func sortKey(l string) string {
	l = strings.TrimPrefix(l, "[php] ")
	if i := strings.IndexByte(l, ' '); i > 0 && i < 40 {
		return l[:i]
	}
	return ""
}

// domainAllowed tells whether a tenant account may use the name: it is below one of the domain_suffixes.
func (s *Service) domainAllowed(d string) bool {
	for _, suf := range s.DomainSuffixes {
		suf = strings.ToLower(strings.TrimPrefix(suf, "."))
		if d == suf || strings.HasSuffix(d, "."+suf) {
			return true
		}
	}
	return false
}
