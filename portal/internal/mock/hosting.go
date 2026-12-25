package mock

// Simulated websites for the demo and tests: the same hosting.Service as the root helper,
// with a fake container engine and gateway and a host that touches no files.

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"time"

	"nasportal/internal/audit"
	"nasportal/internal/hosting"
	"nasportal/internal/model"
	"nasportal/internal/priv"
	"nasportal/internal/tenant"
)

var _ priv.HostingBackend = (*Source)(nil)

type hostingMock struct {
	once sync.Once
	svc  *hosting.Service
	eng  *hosting.FakeEngine
	gw   *hosting.FakeGateway
	cb   *hosting.FakeCertbot
}

type mockHostingAuth struct{ s *Source }

func (a mockHostingAuth) IsSysadmin(user string) bool { return mockTenantHost{a.s}.IsSysadmin(user) }
func (a mockHostingAuth) Tenants() (tenant.State, error) {
	if !a.s.cfg.Tenants.Enabled {
		return tenant.State{Version: tenant.StateVersion, Tenants: []tenant.Tenant{}, Members: []tenant.Membership{}}, nil
	}
	svc, err := a.s.tenantService()
	if err != nil {
		return tenant.State{}, err
	}
	return svc.State()
}

func (s *Source) hostingService() (*hosting.Service, error) {
	if !s.cfg.Hosting.Enabled {
		return nil, model.Errorf(model.KindUnavailable, "hosting is switched off ([hosting] enabled)")
	}
	h := &s.hostingData
	h.once.Do(func() {
		h.eng = hosting.NewFakeEngine()
		h.eng.Starting = 1
		gw := hosting.NewFakeGateway()
		gw.Others = []string{"nas.example.org", "photos.example.org"}
		gw.Strict = true // like the real gateway: no vhost without a certificate that covers the name
		h.gw = gw
		h.eng.ExecHook = demoExec
		h.eng.ExecInHook = demoDBExec
		net := hosting.NewFakeNet()
		// demo DNS: example.org and example.net point here, example.com points somewhere else, the rest does not exist
		net.Rule = func(host string) ([]string, string) {
			switch {
			case strings.HasSuffix(host, ".example.org"), strings.HasSuffix(host, ".example.net"):
				return []string{"203.0.113.7"}, ""
			case strings.HasSuffix(host, ".example.com"):
				return []string{"198.51.100.23"}, ""
			}
			return nil, ""
		}
		cb := hosting.NewFakeCertbot()
		cb.OnIssue = gw.AddCert
		h.cb = cb
		c := s.cfg.Hosting
		h.svc = &hosting.Service{
			Config: hosting.Config{StateDir: "/var/lib/nasportal-helper/hosting", SysBase: c.Base, TenantBase: s.cfg.Tenants.Base, Images: c.Images,
				UpdateWindow: c.UpdateWindow, PortMin: c.PortMin, PortMax: c.PortMax, HealthTimeout: 20 * time.Second,
				PollEvery: 120 * time.Millisecond, DomainSuffixes: c.DomainSuffixes,
				TenantPublic: c.TenantPublic, MaxSiteRAMMB: c.MaxSiteRAMMB, MaxSiteCPUs: c.MaxSiteCPUs,
				Databases: c.Databases, SFTP: c.SFTP, SFTPPort: c.SFTPPort, SFTPPasswords: c.SFTPPasswords,
				DBRAMMB: map[string]int{hosting.EngineMariaDB: c.MariaDBRAMMB, hosting.EnginePostgres: c.PostgresRAMMB}},
			Store: &hosting.Store{}, Engine: h.eng, Gateway: gw, Host: hosting.NoopHost{}, Auth: mockHostingAuth{s}, Net: net, Certbot: cb}
		s.seedHosting(h.svc)
	})
	return h.svc, nil
}

func (s *Source) seedHosting(svc *hosting.Service) {
	ctx := context.Background()
	run := func(actor model.Actor, r hosting.Request) {
		if p, err := svc.Do(ctx, actor, r); err == nil {
			_ = p.Run(ctx, func(string) {})
		}
	}
	sysadmin := model.Actor{User: "admin"}
	strs := func(l ...string) *[]string { return &l }
	run(sysadmin, hosting.Request{Action: hosting.ActCreate, ID: "portfolio", Name: ptr("Portfolio"), Runtime: "static", Version: "1.28",
		Domains: strs("portfolio.example.org", "www.portfolio.example.org"), Public: ptr(true), Limits: &hosting.Limits{RAMMB: 64, CPUs: 0.25, DiskMB: 512}})
	run(sysadmin, hosting.Request{Action: hosting.ActCreate, ID: "club-wiki", Name: ptr("Club wiki"), Runtime: "python", Version: "3.12",
		Domains: strs("wiki.example.org"), Env: &map[string]string{"WIKI_TITLE": "Club wiki", "SECRET_KEY": "demo-not-a-secret"},
		Limits: &hosting.Limits{RAMMB: 384, CPUs: 1, DiskMB: 2048}})
	// cron jobs with a short history
	jobs := []hosting.CronJob{{ID: "cleanup", Schedule: "*/15 * * * *", Command: "python manage.py clear_cache", Enabled: true},
		{ID: "nightly", Schedule: "30 3 * * *", Command: "python manage.py backup --keep 7", Enabled: true, TimeoutSeconds: 900},
		{ID: "report", Schedule: "@weekly", Command: "python manage.py send_report --fail", Enabled: false}}
	run(sysadmin, hosting.Request{Action: hosting.ActSettings, ID: "club-wiki", Cron: &jobs})
	for _, j := range []string{"cleanup", "cleanup", "nightly", "report"} {
		_ = svc.RunCron(ctx, func(string) {}, "club-wiki", j, "schedule")
	}
	c := s.cfg.Hosting
	demoKey := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl editor@laptop"
	if c.Databases {
		run(sysadmin, hosting.Request{Action: hosting.ActDBCreate, ID: "club-wiki", DB: "wiki", Engine: hosting.EngineMariaDB})
		run(sysadmin, hosting.Request{Action: hosting.ActDBCreate, ID: "club-wiki", DB: "stats", Engine: hosting.EnginePostgres})
		run(sysadmin, hosting.Request{Action: hosting.ActDBDump, ID: "club-wiki", DB: "wiki"})
	}
	if c.SFTP {
		run(sysadmin, hosting.Request{Action: hosting.ActSFTPCreate, ID: "club-wiki", Account: "editor", Keys: &[]string{demoKey}})
		now := time.Now().UTC()
		ts := func(ago time.Duration) string { return now.Add(-ago).Format("2006-01-02T15:04:05.000000000Z") }
		h := &s.hostingData
		h.eng.LogLines = map[string][]string{hosting.SFTPContainer: {
			ts(26*time.Hour) + " Accepted publickey for club-wiki.editor from 192.168.1.34 port 51022 ssh2: ED25519 SHA256:2Rj1Dq0cT3ovZb1p5mT0v2g6Y3b0r9ZzG0y4K8uPzJs",
			ts(5*time.Hour) + " Failed password for invalid user admin from 203.0.113.50 port 40110 ssh2",
			ts(3*time.Hour) + " Failed publickey for club-wiki.editor from 192.168.1.77 port 40222 ssh2: ED25519 SHA256:other",
			ts(40*time.Minute) + " Accepted publickey for club-wiki.editor from 192.168.1.34 port 52144 ssh2: ED25519 SHA256:2Rj1Dq0cT3ovZb1p5mT0v2g6Y3b0r9ZzG0y4K8uPzJs",
		}}
	}
	if !s.cfg.Tenants.Enabled {
		return
	}
	run(sysadmin, hosting.Request{Action: hosting.ActCreate, ID: "meier-blog", Tenant: "meier", Name: ptr("Meier blog"), Runtime: "php", Version: "8.3",
		Domains: strs("blog.example.org"), Public: ptr(true), Limits: &hosting.Limits{RAMMB: 256, CPUs: 0.25, DiskMB: 1024}})
	run(sysadmin, hosting.Request{Action: hosting.ActCreate, ID: "meier-kita", Tenant: "meier", Name: ptr("Kita Sonnenschein"), Runtime: "static", Version: "1.28",
		Domains: strs("kita.example.org"), Limits: &hosting.Limits{RAMMB: 64, CPUs: 0.1, DiskMB: 256}})
	run(model.Actor{User: "meier.anna", Tenant: "meier"}, hosting.Request{Action: hosting.ActStop, ID: "meier-kita"})
	if c.Databases {
		run(model.Actor{User: "meier.anna", Tenant: "meier"}, hosting.Request{Action: hosting.ActDBCreate, ID: "meier-blog", DB: "blog", Engine: hosting.EngineMariaDB})
	}
	// one site shows a failed update in its history
	_ = svc.Store.Update(func(st *hosting.State) error {
		for i := range st.Sites {
			if st.Sites[i].ID == "club-wiki" {
				st.Sites[i].Update.Result = "failed"
				st.Sites[i].Update.Error = "ws-club-wiki-b is unhealthy: gunicorn: Worker failed to boot (demo)"
				st.Sites[i].Update.LastCheck = time.Now().Add(-9 * time.Hour).UTC().Format(time.RFC3339)
			}
		}
		return nil
	})
}

func (s *Source) HostingList(ctx context.Context) (hosting.Overview, error) {
	svc, err := s.hostingService()
	if err != nil {
		return hosting.Overview{}, err
	}
	a, _ := priv.ActorFrom(ctx)
	return svc.List(ctx, a)
}

func (s *Source) HostingGet(ctx context.Context, id string) (hosting.SiteView, error) {
	svc, err := s.hostingService()
	if err != nil {
		return hosting.SiteView{}, err
	}
	a, _ := priv.ActorFrom(ctx)
	return svc.Get(ctx, a, id)
}

func (s *Source) HostingApply(ctx context.Context, r hosting.Request) (ref model.JobRef, err error) {
	svc, err := s.hostingService()
	if err != nil {
		return model.JobRef{}, err
	}
	a, _ := priv.ActorFrom(ctx)
	defer func() {
		params := map[string]any{}
		if b, merr := json.Marshal(map[string]any{"hosting": r}); merr == nil {
			_ = json.Unmarshal(b, &params)
		}
		s.admin().audit.Write(a, "hosting.apply", audit.Clean(params), err, ref.Job)
	}()
	plan, err := svc.Do(ctx, a, r)
	if err != nil {
		return model.JobRef{}, err
	}
	inner := plan.Run
	paced := func(ctx context.Context, emit func(string)) error {
		// the demo is quick; a short pause makes the job visible in the interface
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(600 * time.Millisecond):
		}
		return inner(ctx, emit)
	}
	return s.start(ctx, "hosting", plan.Title, plan.Lock, paced, plan.Target)
}

// demoExec answers the cron jobs of the demo: a command with "--fail" fails, the others print a few lines.
func demoExec(_ context.Context, _ string, argv []string) (hosting.ExecResult, error) {
	cmd := argv[len(argv)-1]
	stamp := time.Now().Format("15:04:05")
	if strings.Contains(cmd, "--fail") {
		return hosting.ExecResult{Output: stamp + " sending the report ...\nsmtplib.SMTPConnectError: (421, 'no mail server configured (demo)')\n", ExitCode: 1}, nil
	}
	return hosting.ExecResult{Output: stamp + " started: " + cmd + "\n" + stamp + " 12 entries processed\n" + stamp + " done\n"}, nil
}

// demoDBExec answers the SQL clients and dump tools of the database servers of the demo; everything else is the cron demo.
func demoDBExec(ctx context.Context, container string, argv []string, o hosting.ExecOpts) (hosting.ExecResult, error) {
	if !strings.HasPrefix(container, "ws-db-") {
		return demoExec(ctx, container, argv)
	}
	switch argv[0] {
	case "mariadb-dump", "pg_dump":
		return hosting.ExecResult{Output: "-- demo dump of " + argv[len(argv)-1] + "\nCREATE TABLE pages (id int primary key, title text);\n"}, nil
	}
	if i := strings.Index(o.Stdin, " IN ("); i > 0 && strings.HasPrefix(o.Stdin, "SELECT") {
		var out strings.Builder
		for n, name := range strings.Split(o.Stdin[i+5:max(i+5, strings.LastIndex(o.Stdin, ")"))], ",") {
			name = strings.Trim(name, "' ")
			if name != "" {
				out.WriteString(name + "\t" + strconv.Itoa((n+3)*1_310_000+len(name)*7919) + "\n")
			}
		}
		return hosting.ExecResult{Output: out.String()}, nil
	}
	return hosting.ExecResult{Output: ""}, nil
}

func (s *Source) HostingDomainCheck(ctx context.Context, id, domain string) (hosting.DomainReport, error) {
	svc, err := s.hostingService()
	if err != nil {
		return hosting.DomainReport{}, err
	}
	a, _ := priv.ActorFrom(ctx)
	return svc.DomainCheck(ctx, a, id, domain)
}

func (s *Source) HostingDomainCertificate(ctx context.Context, r hosting.Request) (model.JobRef, error) {
	r.Action = hosting.ActDomainCert
	return s.HostingApply(ctx, r)
}

func (s *Source) HostingCronRuns(ctx context.Context, id string) ([]hosting.CronRun, error) {
	svc, err := s.hostingService()
	if err != nil {
		return nil, err
	}
	a, _ := priv.ActorFrom(ctx)
	return svc.CronRuns(ctx, a, id)
}

func (s *Source) HostingLogs(ctx context.Context, id string, tail int) ([]string, error) {
	svc, err := s.hostingService()
	if err != nil {
		return nil, err
	}
	a, _ := priv.ActorFrom(ctx)
	return svc.Logs(ctx, a, id, tail)
}

func (s *Source) HostingStats(ctx context.Context, id string) (hosting.Usage, error) {
	svc, err := s.hostingService()
	if err != nil {
		return hosting.Usage{}, err
	}
	a, _ := priv.ActorFrom(ctx)
	return svc.Stats(ctx, a, id)
}

func (s *Source) HostingDBStatus(ctx context.Context, id string) (hosting.DBStatus, error) {
	svc, err := s.hostingService()
	if err != nil {
		return hosting.DBStatus{}, err
	}
	a, _ := priv.ActorFrom(ctx)
	return svc.DBStatus(ctx, a, id)
}

// HostingDBReveal is audited like the helper does (the answer is not part of the entry).
func (s *Source) HostingDBReveal(ctx context.Context, id, db string) (c hosting.DBCredentials, err error) {
	svc, err := s.hostingService()
	if err != nil {
		return hosting.DBCredentials{}, err
	}
	a, _ := priv.ActorFrom(ctx)
	defer func() {
		s.admin().audit.Write(a, "hosting.db_reveal", audit.Clean(map[string]any{"hosting": map[string]any{"id": id, "db": db}}), err, "")
	}()
	return svc.Reveal(ctx, a, id, db)
}

func (s *Source) HostingSFTPStatus(ctx context.Context, id string) (hosting.SFTPStatus, error) {
	svc, err := s.hostingService()
	if err != nil {
		return hosting.SFTPStatus{}, err
	}
	a, _ := priv.ActorFrom(ctx)
	return svc.SFTPStatus(ctx, a, id)
}

func (s *Source) HostingSFTPLog(ctx context.Context, id string) ([]hosting.SFTPLogEntry, error) {
	svc, err := s.hostingService()
	if err != nil {
		return nil, err
	}
	a, _ := priv.ActorFrom(ctx)
	return svc.SFTPLog(ctx, a, id)
}
