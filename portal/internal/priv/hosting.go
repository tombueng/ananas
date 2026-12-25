package priv

// Websites (internal/hosting, docs/admin/hosting.md). The root helper owns
// sites.json and runs the containers. Operations:
//
//	hosting.list    sites the acting account may see, runtimes, limits (read only)
//	hosting.get     one site (name = id)
//	hosting.apply   one change (hosting.Request) as a job; audited, with the tenant of the actor
//	hosting.logs    last lines of the containers (name = id, lines = tail)
//	hosting.stats   a fresh sample of the containers (name = id)
//	hosting.domain_check        read only: can this domain of the site get a certificate here? (hosting.Request: id, domain)
//	hosting.domain_certificate  request a Let's Encrypt certificate for one domain as a job (id, domain, confirm, test, email); audited
//	hosting.cron_runs           recorded runs of the cron jobs of a site (name = id)
//	hosting.db_status           databases of a site with sizes and the state of the database servers (name = id; read only, no secrets)
//	hosting.db_reveal           the password of a database right after create / reset, ONCE (hosting.Request: id, db); audited, the answer is never logged
//	hosting.sftp_status         SFTP accounts of a site, server state, host key, router forward of the port (name = id; read only)
//	hosting.sftp_log            the last 50 sign-ins of the accounts of a site (name = id; read only)
//
// Databases and SFTP accounts change through hosting.apply (actions db.*, sftp.account_*).
// hosting.Service checks the rights of the acting account again, so a tenant user only
// reaches sites of the own tenant even if the web process is tricked. Without [hosting]
// enabled every operation answers "unavailable".

import (
	"context"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"nasportal/internal/assistants"
	"nasportal/internal/catalog"
	"nasportal/internal/gateway"
	"nasportal/internal/hosting"
	"nasportal/internal/model"
	"nasportal/internal/stacks"
	"nasportal/internal/sysexec"
	"nasportal/internal/tenant"
)

// HostingBackend is implemented by the helper client, the root helper and the demo source.
type HostingBackend interface {
	HostingList(ctx context.Context) (hosting.Overview, error)
	HostingGet(ctx context.Context, id string) (hosting.SiteView, error)
	HostingApply(ctx context.Context, r hosting.Request) (model.JobRef, error)
	HostingLogs(ctx context.Context, id string, tail int) ([]string, error)
	HostingStats(ctx context.Context, id string) (hosting.Usage, error)
	HostingDomainCheck(ctx context.Context, id, domain string) (hosting.DomainReport, error)
	HostingDomainCertificate(ctx context.Context, r hosting.Request) (model.JobRef, error)
	HostingCronRuns(ctx context.Context, id string) ([]hosting.CronRun, error)
	HostingDBStatus(ctx context.Context, id string) (hosting.DBStatus, error)
	HostingDBReveal(ctx context.Context, id, db string) (hosting.DBCredentials, error)
	HostingSFTPStatus(ctx context.Context, id string) (hosting.SFTPStatus, error)
	HostingSFTPLog(ctx context.Context, id string) ([]hosting.SFTPLogEntry, error)
}

var (
	_ HostingBackend = (*Direct)(nil)
	_ HostingBackend = Client{}
)

type hostingState struct {
	once sync.Once
	svc  *hosting.Service
}

func (d *Direct) hostingService() (*hosting.Service, error) {
	h := d.cfg.Hosting
	if !h.Enabled {
		return nil, model.Errorf(model.KindUnavailable, "hosting is switched off ([hosting] enabled)")
	}
	st := &d.hosting
	st.once.Do(func() {
		if st.svc != nil { // tests
			return
		}
		dir := filepath.Join(d.cfg.Helper.StateDir, "hosting")
		st.svc = &hosting.Service{
			Config: hosting.Config{StateDir: dir, SysBase: h.Base, TenantBase: d.cfg.Tenants.Base, Images: h.Images,
				UpdateWindow: h.UpdateWindow, PortMin: h.PortMin, PortMax: h.PortMax,
				HealthTimeout: time.Duration(h.HealthTimeoutSeconds) * time.Second, DomainSuffixes: h.DomainSuffixes,
				TenantPublic: h.TenantPublic, MaxSiteRAMMB: h.MaxSiteRAMMB, MaxSiteCPUs: h.MaxSiteCPUs, SFTPBind: sftpBind(h.SFTPBind),
				CronDir:   filepath.Join(dir, "cron"),
				Databases: h.Databases, SFTP: h.SFTP, SFTPPort: h.SFTPPort, SFTPPasswords: h.SFTPPasswords,
				DBRAMMB: map[string]int{hosting.EngineMariaDB: h.MariaDBRAMMB, hosting.EnginePostgres: h.PostgresRAMMB}},
			Store:   &hosting.Store{Path: filepath.Join(dir, "sites.json")},
			Engine:  &hosting.DockerEngine{Compose: stacks.ComposeCmd(), Docker: d.docker, Env: sysexec.Env},
			Gateway: hostingGateway{d},
			Host:    hosting.OSHost{Roots: []string{h.Base, d.cfg.Tenants.Base, dir}},
			Auth:    hostingAuth{d},
			Net:     hostingNet{d},
			Certbot: hosting.NewOSCertbot(sysexec.Env),
		}
		if n := st.svc.Recover(); n > 0 {
			log.Printf("hosting: %d site(s) were left in a transitional state and were repaired", n)
		}
	})
	return st.svc, nil
}

func (d *Direct) HostingList(ctx context.Context) (hosting.Overview, error) {
	svc, err := d.hostingService()
	if err != nil {
		return hosting.Overview{}, err
	}
	return svc.List(ctx, actorOf(ctx))
}

func (d *Direct) HostingGet(ctx context.Context, id string) (hosting.SiteView, error) {
	svc, err := d.hostingService()
	if err != nil {
		return hosting.SiteView{}, err
	}
	return svc.Get(ctx, actorOf(ctx), id)
}

func (d *Direct) HostingApply(ctx context.Context, r hosting.Request) (model.JobRef, error) {
	svc, err := d.hostingService()
	if err != nil {
		return model.JobRef{}, err
	}
	plan, err := svc.Do(ctx, actorOf(ctx), r)
	if err != nil {
		return model.JobRef{}, err
	}
	ref, err := d.startJob(ctx, "hosting", plan.Title, plan.Lock, plan.Run, plan.Target)
	if err != nil && r.Action == hosting.ActCreate {
		// the record was written, but the job could not start: do not leave a dead record
		_ = svc.Abandon(r.ID)
	}
	return ref, err
}

func (d *Direct) HostingDomainCheck(ctx context.Context, id, domain string) (hosting.DomainReport, error) {
	svc, err := d.hostingService()
	if err != nil {
		return hosting.DomainReport{}, err
	}
	return svc.DomainCheck(ctx, actorOf(ctx), id, domain)
}

// HostingDomainCertificate is HostingApply with the action fixed, so the web process cannot
// smuggle another action through this operation.
func (d *Direct) HostingDomainCertificate(ctx context.Context, r hosting.Request) (model.JobRef, error) {
	r.Action = hosting.ActDomainCert
	return d.HostingApply(ctx, r)
}

func (d *Direct) HostingCronRuns(ctx context.Context, id string) ([]hosting.CronRun, error) {
	svc, err := d.hostingService()
	if err != nil {
		return nil, err
	}
	return svc.CronRuns(ctx, actorOf(ctx), id)
}

func (d *Direct) HostingDBStatus(ctx context.Context, id string) (hosting.DBStatus, error) {
	svc, err := d.hostingService()
	if err != nil {
		return hosting.DBStatus{}, err
	}
	return svc.DBStatus(ctx, actorOf(ctx), id)
}

func (d *Direct) HostingDBReveal(ctx context.Context, id, db string) (hosting.DBCredentials, error) {
	svc, err := d.hostingService()
	if err != nil {
		return hosting.DBCredentials{}, err
	}
	return svc.Reveal(ctx, actorOf(ctx), id, db)
}

func (d *Direct) HostingSFTPStatus(ctx context.Context, id string) (hosting.SFTPStatus, error) {
	svc, err := d.hostingService()
	if err != nil {
		return hosting.SFTPStatus{}, err
	}
	return svc.SFTPStatus(ctx, actorOf(ctx), id)
}

func (d *Direct) HostingSFTPLog(ctx context.Context, id string) ([]hosting.SFTPLogEntry, error) {
	svc, err := d.hostingService()
	if err != nil {
		return nil, err
	}
	return svc.SFTPLog(ctx, actorOf(ctx), id)
}

func (d *Direct) HostingLogs(ctx context.Context, id string, tail int) ([]string, error) {
	svc, err := d.hostingService()
	if err != nil {
		return nil, err
	}
	return svc.Logs(ctx, actorOf(ctx), id, tail)
}

func (d *Direct) HostingStats(ctx context.Context, id string) (hosting.Usage, error) {
	svc, err := d.hostingService()
	if err != nil {
		return hosting.Usage{}, err
	}
	return svc.Stats(ctx, actorOf(ctx), id)
}

// HostingLoop runs in the helper: every minute it starts the cron jobs that are due, and every
// few minutes the update job of each site whose maintenance window is open.
// Does nothing while [hosting] is off.
func (d *Direct) HostingLoop(ctx context.Context, lg *log.Logger) {
	if !d.cfg.Hosting.Enabled {
		return
	}
	svc, err := d.hostingService()
	if err != nil {
		return
	}
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	var lastUpdate time.Time
	for {
		if n := svc.CronTick(ctx, time.Now()); n > 0 {
			lg.Printf("hosting: %d cron job(s) started", n)
		}
		if time.Since(lastUpdate) >= 5*time.Minute {
			lastUpdate = time.Now()
			for _, id := range svc.Due() {
				plan, err := svc.AutoPlan(id)
				if err != nil {
					continue
				}
				if _, err := d.jobs.Start("hosting", plan.Title, plan.Lock, "hosting-auto", plan.Run); err != nil {
					lg.Printf("hosting: automatic update of %s: %v", id, err)
				}
			}
		}
		select {
		case <-ctx.Done():
			svc.CronWait()
			return
		case <-t.C:
		}
	}
}

// hostingAuth answers the Service's questions about accounts and tenants.
type hostingAuth struct{ d *Direct }

func (a hostingAuth) IsSysadmin(user string) bool { return tenantHost{a.d}.IsSysadmin(user) }

func (a hostingAuth) Tenants() (tenant.State, error) {
	if !a.d.cfg.Tenants.Enabled {
		return tenant.State{Version: tenant.StateVersion, Tenants: []tenant.Tenant{}, Members: []tenant.Membership{}}, nil
	}
	svc, err := a.d.tenantService()
	if err != nil {
		return tenant.State{}, err
	}
	return svc.State()
}

// hostingNet answers the domain check: the router (UPnP, as the DDNS assistant asks it) and the resolver.
type hostingNet struct{ d *Direct }

func (n hostingNet) Router(ctx context.Context) hosting.RouterInfo {
	ri := hosting.RouterInfo{OwnIPv4: assistants.OwnIPv4()}
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if ip, ok := a.(*net.IPNet); ok && ip.IP.To4() == nil && ip.IP.IsGlobalUnicast() {
			ri.OwnIPv6 = append(ri.OwnIPv6, ip.IP.String())
		}
	}
	g, _, _, err := assistants.OpenGateway("/proc/net/route", nil)
	if err != nil {
		return ri
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	shares, err := g.Shares(ctx)
	if err != nil && len(shares) == 0 {
		return ri
	}
	ri.Reachable, ri.Shares = true, shares
	ri.WAN4, _ = g.ExternalIP(ctx)
	ri.WAN6, _ = g.ExternalIPv6(ctx)
	return ri
}

func (hostingNet) LookupIP(ctx context.Context, network, host string) ([]net.IP, error) {
	return net.DefaultResolver.LookupIP(ctx, network, host)
}

func (hostingNet) LookupCNAME(ctx context.Context, host string) (string, error) {
	return net.DefaultResolver.LookupCNAME(ctx, host)
}

// DeviceNames are the names that stand for this device: the DDNS name of the port forwards,
// the host name of the gateway and the host name of the machine.
func (n hostingNet) DeviceNames() []string {
	var out []string
	for _, x := range []string{n.d.cfg.PortForwards.DDNSName, n.d.gatewayHost()} {
		if x != "" {
			out = append(out, x)
		}
	}
	if h, err := os.Hostname(); err == nil && strings.Contains(h, ".") {
		out = append(out, h)
	}
	return out
}

// hostingGateway puts the sites into the app gateway: one service "ws-<id>" of
// kind "site" in host mode (name based, port 443, certificate of the name).
type hostingGateway struct{ d *Direct }

func (g hostingGateway) Available() (bool, string) {
	a := g.d.gatewayMgr().Available()
	return a.OK, a.Reason
}

func (g hostingGateway) Apply(ctx context.Context, s hosting.GatewaySite) error {
	if len(s.Hosts) == 0 {
		return model.Errorf(model.KindInvalid, "no domain")
	}
	m := g.d.gatewayMgr()
	id := "ws-" + s.ID
	st, err := m.Store.Load()
	if err != nil {
		return err
	}
	svc, ok := st.Services[id]
	if !ok {
		svc = gateway.Service{Kind: "site", ID: id, Certificate: "auto", Networks: gateway.Networks{LAN: true}}
	}
	svc.Kind, svc.Name, svc.Target, svc.Scheme, svc.Mode = "site", s.Name, s.Target, "http", "host"
	svc.Host, svc.Aliases, svc.Port, svc.Enabled = s.Hosts[0], append([]string{}, s.Hosts[1:]...), 0, true
	svc.Certificate = "auto"
	svc.Networks.LAN, svc.Networks.Internet = true, s.Public
	svc.Auth = false
	svc.PortalPort = portOf(g.d.cfg.Server.HTTPS)
	return m.Apply(ctx, svc)
}

func (g hostingGateway) Remove(ctx context.Context, id string) error {
	return g.d.gatewayMgr().Remove(ctx, "ws-"+id)
}

func (g hostingGateway) Reserved() []string {
	m := g.d.gatewayMgr()
	var out []string
	if h := g.d.gatewayHost(); h != "" {
		out = append(out, h)
	}
	if st, err := m.Store.Load(); err == nil {
		for id, s := range st.Services {
			if strings.HasPrefix(id, "ws-") && s.Kind == "site" {
				continue // sites are checked against each other by the Service
			}
			if s.Host != "" {
				out = append(out, s.Host)
			}
			out = append(out, s.Aliases...)
		}
	}
	return out
}

func (g hostingGateway) Cert(host string) hosting.CertStatus {
	for _, c := range g.d.gatewayMgr().Certificates() {
		if c.Valid && c.Covers(host) {
			return hosting.CertStatus{OK: true, Expires: c.NotAfter.UTC().Format(time.RFC3339)}
		}
	}
	return hosting.CertStatus{}
}

func (g hostingGateway) Activity(id string) int64 {
	dir := g.d.cfg.Gateway.LogDir
	if dir == "" {
		dir = "/var/log/nginx"
	}
	if fi, err := os.Stat(filepath.Join(dir, "gateway-ws-"+id+".log")); err == nil {
		return fi.ModTime().Unix()
	}
	return 0
}

func init() {
	need := func(b Backend) (HostingBackend, error) {
		hb, ok := b.(HostingBackend)
		if !ok {
			return nil, model.Errorf(model.KindUnavailable, "the helper cannot manage websites")
		}
		return hb, nil
	}
	adminOps["hosting.list"] = opDef{false, func(ctx context.Context, b Backend, a Args) (any, error) {
		hb, err := need(b)
		if err != nil {
			return nil, err
		}
		return hb.HostingList(ctx)
	}}
	adminOps["hosting.get"] = opDef{false, func(ctx context.Context, b Backend, a Args) (any, error) {
		hb, err := need(b)
		if err != nil {
			return nil, err
		}
		return hb.HostingGet(ctx, a.Name)
	}}
	adminOps["hosting.apply"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		hb, err := need(b)
		if err != nil {
			return nil, err
		}
		if a.Hosting == nil {
			return nil, model.Errorf(model.KindInvalid, "missing hosting request")
		}
		return hb.HostingApply(ctx, *a.Hosting)
	}}
	adminOps["hosting.logs"] = opDef{false, func(ctx context.Context, b Backend, a Args) (any, error) {
		hb, err := need(b)
		if err != nil {
			return nil, err
		}
		return hb.HostingLogs(ctx, a.Name, a.Lines)
	}}
	adminOps["hosting.domain_check"] = opDef{false, func(ctx context.Context, b Backend, a Args) (any, error) {
		hb, err := need(b)
		if err != nil {
			return nil, err
		}
		if a.Hosting == nil {
			return nil, model.Errorf(model.KindInvalid, "missing hosting request")
		}
		return hb.HostingDomainCheck(ctx, a.Hosting.ID, a.Hosting.Domain)
	}}
	adminOps["hosting.domain_certificate"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		hb, err := need(b)
		if err != nil {
			return nil, err
		}
		if a.Hosting == nil {
			return nil, model.Errorf(model.KindInvalid, "missing hosting request")
		}
		return hb.HostingDomainCertificate(ctx, *a.Hosting)
	}}
	adminOps["hosting.cron_runs"] = opDef{false, func(ctx context.Context, b Backend, a Args) (any, error) {
		hb, err := need(b)
		if err != nil {
			return nil, err
		}
		return hb.HostingCronRuns(ctx, a.Name)
	}}
	adminOps["hosting.db_status"] = opDef{false, func(ctx context.Context, b Backend, a Args) (any, error) {
		hb, err := need(b)
		if err != nil {
			return nil, err
		}
		return hb.HostingDBStatus(ctx, a.Name)
	}}
	// mutating on purpose: every look at a password lands in the audit log (the answer itself never does)
	adminOps["hosting.db_reveal"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		hb, err := need(b)
		if err != nil {
			return nil, err
		}
		if a.Hosting == nil {
			return nil, model.Errorf(model.KindInvalid, "missing hosting request")
		}
		return hb.HostingDBReveal(ctx, a.Hosting.ID, a.Hosting.DB)
	}}
	adminOps["hosting.sftp_status"] = opDef{false, func(ctx context.Context, b Backend, a Args) (any, error) {
		hb, err := need(b)
		if err != nil {
			return nil, err
		}
		return hb.HostingSFTPStatus(ctx, a.Name)
	}}
	adminOps["hosting.sftp_log"] = opDef{false, func(ctx context.Context, b Backend, a Args) (any, error) {
		hb, err := need(b)
		if err != nil {
			return nil, err
		}
		return hb.HostingSFTPLog(ctx, a.Name)
	}}
	adminOps["hosting.stats"] = opDef{false, func(ctx context.Context, b Backend, a Args) (any, error) {
		hb, err := need(b)
		if err != nil {
			return nil, err
		}
		return hb.HostingStats(ctx, a.Name)
	}}
}

func (c Client) HostingList(ctx context.Context) (hosting.Overview, error) {
	return callT[hosting.Overview](c, ctx, "hosting.list", nil)
}

func (c Client) HostingGet(ctx context.Context, id string) (hosting.SiteView, error) {
	return callT[hosting.SiteView](c, ctx, "hosting.get", Args{Name: id})
}

func (c Client) HostingApply(ctx context.Context, r hosting.Request) (model.JobRef, error) {
	return callT[model.JobRef](c, ctx, "hosting.apply", Args{Hosting: &r})
}

func (c Client) HostingLogs(ctx context.Context, id string, tail int) ([]string, error) {
	return callT[[]string](c, ctx, "hosting.logs", Args{Name: id, Lines: tail})
}

func (c Client) HostingStats(ctx context.Context, id string) (hosting.Usage, error) {
	return callT[hosting.Usage](c, ctx, "hosting.stats", Args{Name: id})
}

func (c Client) HostingDomainCheck(ctx context.Context, id, domain string) (hosting.DomainReport, error) {
	return callT[hosting.DomainReport](c, ctx, "hosting.domain_check", Args{Hosting: &hosting.Request{ID: id, Domain: domain}})
}

func (c Client) HostingDomainCertificate(ctx context.Context, r hosting.Request) (model.JobRef, error) {
	return callT[model.JobRef](c, ctx, "hosting.domain_certificate", Args{Hosting: &r})
}

func (c Client) HostingCronRuns(ctx context.Context, id string) ([]hosting.CronRun, error) {
	return callT[[]hosting.CronRun](c, ctx, "hosting.cron_runs", Args{Name: id})
}

func (c Client) HostingDBStatus(ctx context.Context, id string) (hosting.DBStatus, error) {
	return callT[hosting.DBStatus](c, ctx, "hosting.db_status", Args{Name: id})
}

func (c Client) HostingDBReveal(ctx context.Context, id, db string) (hosting.DBCredentials, error) {
	return callT[hosting.DBCredentials](c, ctx, "hosting.db_reveal", Args{Hosting: &hosting.Request{ID: id, DB: db}})
}

func (c Client) HostingSFTPStatus(ctx context.Context, id string) (hosting.SFTPStatus, error) {
	return callT[hosting.SFTPStatus](c, ctx, "hosting.sftp_status", Args{Name: id})
}

func (c Client) HostingSFTPLog(ctx context.Context, id string) ([]hosting.SFTPLogEntry, error) {
	return callT[[]hosting.SFTPLogEntry](c, ctx, "hosting.sftp_log", Args{Name: id})
}

// sftpBind is the address the website SFTP port is published on: the configured one, else the LAN address
// of the device, else the loopback address (then only the device itself reaches the port).
func sftpBind(configured string) string {
	if configured != "" {
		return configured
	}
	if ip, err := catalog.LANIP("/"); err == nil {
		return ip
	}
	log.Printf("hosting: no LAN address found: the SFTP port is bound to 127.0.0.1 (set [hosting] sftp_bind)")
	return "127.0.0.1"
}
