package mock

// Demo of the log centre: logs for every source, generated from a time grid so that "follow"
// shows new lines. The query code is the real one (logs.Service); journalctl, Docker, log files
// and system settings are simulated. Nothing is written.

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"nasportal/internal/hosting"
	"nasportal/internal/logs"
	"nasportal/internal/model"
	"nasportal/internal/priv"
)

var _ priv.LogsBackend = (*Source)(nil)

type mockLogsSnap struct {
	title string
	user  string
	at    int64
	conf  logs.Conf
}

type mockLogs struct {
	once  sync.Once
	svc   *logs.Service
	mu    sync.Mutex
	conf  logs.Conf
	files []logs.JournalFile
	last  *mockLogsSnap
}

func hash32(parts ...any) uint32 {
	h := fnv.New32a()
	for _, p := range parts {
		fmt.Fprint(h, p, "|")
	}
	return h.Sum32()
}

type jrec struct {
	t     int64 // microseconds
	p     int
	ident string
	unit  string
	trans string
	msg   string
	pid   int
}

var (
	infoMsgs = []string{"Running normally", "Reloading configuration", "Health check ok", "Connection from 192.168.1.20 accepted", "Cache cleaned: 12 entries removed", "Finished periodic task"}
	warnMsgs = []string{"slow response (1.8 s), retrying", "disk latency high on /dev/sda", "certificate expires in 12 days", "connection reset by peer", "queue is 80 % full"}
	errMsgs  = []string{"failed to open /var/lib/app/state.db: Permission denied", "timeout talking to upstream 127.0.0.1:8080", "job failed with exit status 1", "could not write to the socket: broken pipe"}
	kernInfo = []string{"usb 1-1: new high-speed USB device number 3 using xhci_hcd", "br0: port 2(vnet1) entered forwarding state", "EXT4-fs (sda1): re-mounted", "nf_conntrack: table full is not an issue"}
	kernWarn = []string{"ata1: link is slow to respond, please be patient", "Out of memory: cgroup limit reached, killing process 4411 (node)"}
	kernErr  = []string{"EXT4-fs error (device sdb1): ext4_lookup:1855: inode #12: comm find: deleted inode referenced", "ata2.00: failed command: READ FPDMA QUEUED"}
)

// genJournal makes the journal of one unit ("" = kernel) on a time grid: a line every 5 s for
// the last 5 minutes, then one every 20 minutes for about a week. Oldest first.
func genJournal(unit string, kernel bool, now time.Time) []jrec {
	key := unit
	if kernel {
		key = "kernel"
	}
	nowS := now.Unix()
	var out []jrec
	add := func(ts int64) {
		h := hash32(key, ts)
		r := int(h % 100)
		p := 6
		var pool []string
		switch {
		case r < 2:
			p = 3
		case r < 8:
			p = 4
		case r < 12:
			p = 5
		case r >= 96:
			p = 7
		}
		switch {
		case kernel && p == 3:
			pool = kernErr
		case kernel && p == 4:
			pool = kernWarn
		case kernel:
			pool = kernInfo
		case p == 3:
			pool = errMsgs
		case p == 4:
			pool = warnMsgs
		default:
			pool = infoMsgs
		}
		msg := pool[int(h/100)%len(pool)]
		ident := strings.TrimSuffix(strings.TrimSuffix(unit, ".service"), ".timer")
		if kernel {
			ident = "kernel"
		}
		switch unit {
		case "ssh.service":
			ident, p = "sshd", 6
			ip := fmt.Sprintf("192.168.1.%d", 20+int(h%5))
			switch {
			case r%7 == 0:
				ip = fmt.Sprintf("203.0.113.%d", 9+int(h%40))
				msg = fmt.Sprintf("Failed password for invalid user %s from %s port %d ssh2", []string{"admin", "root", "test", "ubuntu"}[int(h/7)%4], ip, 30000+int(h%20000))
			case r%11 == 0:
				msg = fmt.Sprintf("Failed password for alice from %s port %d ssh2", ip, 40000+int(h%9000))
			case r%3 == 0:
				msg = fmt.Sprintf("Accepted publickey for alice from %s port %d ssh2: ED25519 SHA256:2Rj1Dq0cT3ovZb1p5mT0v2g6Y3b0r9ZzG0y4K8uPzJs", ip, 50000+int(h%9000))
			default:
				msg = "pam_unix(sshd:session): session opened for user alice(uid=1000) by (uid=0)"
			}
		case "nasportal.service":
			switch {
			case r%13 == 0:
				msg = "request GET /api/session?token=3f2a9c1b2d4e5f60718293a4b5c6d7e8 from 192.168.1.20"
			case r%17 == 0:
				msg = "upstream call failed: Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJ0aG9tYXMifQ.c2lnbmF0dXJl password=hunter2"
			}
		case "smbd.service":
			if r%9 == 0 {
				msg = "smbd_smb2_request_error_ex: idx[1] status[NT_STATUS_ACCESS_DENIED] || at ../../source3/smbd/smb2_create.c:353"
				p = 4
			}
		}
		out = append(out, jrec{t: ts * 1e6, p: p, ident: ident, unit: unit, trans: map[bool]string{true: "kernel", false: "journal"}[kernel], msg: msg, pid: 400 + int(h%900)})
	}
	for i := 59; i >= 0; i-- {
		add((nowS/5 - int64(i)) * 5)
	}
	for i := 1; i <= 500; i++ {
		add(((nowS-300)/1200 - int64(i-1)) * 1200)
	}
	sortJrec(out)
	return out
}

func sortJrec(l []jrec) { sort.SliceStable(l, func(i, j int) bool { return l[i].t < l[j].t }) }

// fakeJournalctl understands the arguments logs.Service builds.
func (s *Source) fakeJournalctl(_ context.Context, args []string) ([]byte, error) {
	var units []string
	kernel := false
	var since, until int64
	maxP := 7
	n := 1 << 30
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-u" && i+1 < len(args):
			units = append(units, args[i+1])
			i++
		case a == "-k":
			kernel = true
		case a == "-p" && i+1 < len(args):
			if v, err := strconv.Atoi(args[i+1]); err == nil {
				maxP = v
			} else if args[i+1] == "warning" {
				maxP = 4
			}
			i++
		case a == "-n" && i+1 < len(args):
			n, _ = strconv.Atoi(args[i+1])
			i++
		case strings.HasPrefix(a, "--since=@"):
			since, _ = strconv.ParseInt(strings.TrimPrefix(a, "--since=@"), 10, 64)
		case strings.HasPrefix(a, "--until=@"):
			until, _ = strconv.ParseInt(strings.TrimPrefix(a, "--until=@"), 10, 64)
		}
	}
	now := time.Now()
	var recs []jrec
	if len(units) == 0 && !kernel { // the overview: everything
		for _, u := range append([]string{"nasportal.service", "docker.service", "smbd.service", "ssh.service"}, s.cfg.Services.Units...) {
			recs = append(recs, genJournal(u, false, now)...)
		}
		recs = append(recs, genJournal("", true, now)...)
	}
	for _, u := range units {
		recs = append(recs, genJournal(u, false, now)...)
	}
	if kernel {
		recs = append(recs, genJournal("", true, now)...)
	}
	sortJrec(recs)
	var sel []jrec
	for _, r := range recs {
		sec := r.t / 1e6
		if r.p > maxP || (since > 0 && sec < since) || (until > 0 && sec >= until) {
			continue
		}
		sel = append(sel, r)
	}
	if len(sel) > n {
		sel = sel[len(sel)-n:]
	}
	var b strings.Builder
	for _, r := range sel {
		m := map[string]any{"__REALTIME_TIMESTAMP": strconv.FormatInt(r.t, 10), "PRIORITY": strconv.Itoa(r.p), "SYSLOG_IDENTIFIER": r.ident,
			"_PID": strconv.Itoa(r.pid), "_TRANSPORT": r.trans, "MESSAGE": r.msg}
		if r.unit != "" {
			m["_SYSTEMD_UNIT"] = r.unit
		}
		j, _ := json.Marshal(m)
		b.Write(j)
		b.WriteByte('\n')
	}
	return []byte(b.String()), nil
}

func (s *Source) fakeDockerLogs(_ context.Context, name string, tail int) ([]string, error) {
	now := time.Now().UTC()
	var out []string
	nowS := now.Unix()
	for i := 119; i >= 0; i-- {
		ts := (nowS/10 - int64(i)) * 10
		h := hash32(name, ts)
		r := int(h % 100)
		msg := []string{"GET /api/server/ping 200 2ms", "worker heartbeat ok", "cache hit ratio 0.93", "job queue empty"}[int(h/100)%4]
		switch {
		case r < 3:
			msg = "ERROR failed to connect to database: connection refused (retrying in 5s)"
		case r < 10:
			msg = "WARN slow query took 1.4s"
		case r > 96:
			msg = "DEBUG tick"
		}
		out = append(out, time.Unix(ts, int64(h%1e6)*1000).UTC().Format(time.RFC3339Nano)+" "+msg)
	}
	if len(out) > tail {
		out = out[len(out)-tail:]
	}
	return out, nil
}

func (s *Source) fakeSiteLog(site logs.SiteRef, which string, _ int64) (logs.Tail, error) {
	now := time.Now().UTC()
	nowS := now.Unix()
	var lines []string
	for i := 400; i >= 0; i-- {
		ts := (nowS/20 - int64(i)) * 20
		h := hash32(site.ID, which, ts)
		t := time.Unix(ts, 0).UTC()
		if which == "access" {
			status := 200
			switch r := int(h % 100); {
			case r < 2:
				status = 500
			case r < 8:
				status = 404
			case r < 12:
				status = 301
			}
			path := []string{"/", "/index.html", "/wp-login.php", "/assets/app.js", "/api/v1/items?token=9a8b7c6d5e4f30211203948576a1b2c3", "/images/logo.png"}[int(h/100)%6]
			lines = append(lines, fmt.Sprintf(`192.168.1.%d - - [%s] "GET %s HTTP/1.1" %d %d "-" "Mozilla/5.0 (X11; Linux x86_64)"`,
				20+int(h%20), t.Format("02/Jan/2006:15:04:05 -0700"), path, status, 200+int(h%9000)))
		} else if i%9 == 0 {
			lvl, msg := "warn", "an upstream response is buffered to a temporary file /var/cache/nginx/proxy_temp/3/00/0000000003"
			if h%3 == 0 {
				lvl, msg = "error", `open() "/www/favicon.ico" failed (2: No such file or directory), client: 192.168.1.21, server: _, request: "GET /favicon.ico HTTP/1.1"`
			}
			lines = append(lines, fmt.Sprintf("%s [%s] 29#29: *%d %s", t.Format("2006/01/02 15:04:05"), lvl, 100+i, msg))
		}
	}
	return logs.Tail{Lines: lines, MTime: now.UnixMilli()}, nil
}

func (s *Source) fakeSambaLog(_ int64) (logs.Tail, error) {
	now := time.Now().UTC()
	var lines []string
	for i := 6; i >= 1; i-- {
		t := now.Add(-time.Duration(i) * 97 * time.Minute)
		res, who := "succeeded", "alice"
		if i == 4 {
			res, who = "FAILED with error NT_STATUS_WRONG_PASSWORD, authoritative=1", "gast"
		}
		lines = append(lines,
			fmt.Sprintf("[%s.123456,  2] ../../source3/auth/auth.c:344(auth_check_ntlm_password)", t.Format("2006/01/02 15:04:05")),
			fmt.Sprintf("  check_ntlm_password:  authentication for user [%s] -> [%s] -> [%s] %s", who, who, who, res))
	}
	return logs.Tail{Lines: lines, MTime: now.UnixMilli()}, nil
}

// demoSites: shown while [hosting] is off, so that every source has data in the demo.
func demoLogSites() []logs.SiteRef {
	return []logs.SiteRef{
		{ID: "club-wiki", Name: "Club wiki", Dir: "/volume1/hosting/club-wiki", Containers: []string{"ws-club-wiki-a", "ws-club-wiki-a-php"}},
		{ID: "demo-blog", Name: "Demo blog", Dir: "/volume1/hosting/demo-blog", Containers: []string{"ws-demo-blog-a"}},
	}
}

func (s *Source) logsParts() *logs.Service {
	m := &s.logsDemo
	m.once.Do(func() {
		m.svc = &logs.Service{
			Units:    logs.MergeUnits(logs.BuiltinUnits, s.cfg.Services.Units, s.cfg.Logs.ExtraUnits),
			Sysadmin: mockTenantHost{s}.IsSysadmin,
			Journal:  s.fakeJournalctl,
			Containers: func(ctx context.Context) ([]string, error) {
				var names []string
				for _, c := range s.Containers(ctx).Containers {
					names = append(names, c.Name)
				}
				if !s.cfg.Hosting.Enabled {
					for _, st := range demoLogSites() {
						names = append(names, st.Containers...)
					}
				} else if svc, err := s.hostingService(); err == nil {
					if sites, err := svc.LogSites(ctx, model.Actor{User: "admin"}); err == nil {
						for _, st := range sites {
							names = append(names, st.Containers...)
						}
					}
				}
				return names, nil
			},
			DockerLogs: s.fakeDockerLogs,
			Sites: func(ctx context.Context, actor model.Actor) ([]logs.SiteRef, error) {
				if !s.cfg.Hosting.Enabled {
					if actor.Tenant != "" {
						return nil, nil
					}
					return demoLogSites(), nil
				}
				svc, err := s.hostingService()
				if err != nil {
					return nil, err
				}
				sites, err := svc.LogSites(ctx, actor)
				if err != nil {
					return nil, err
				}
				var out []logs.SiteRef
				for _, x := range sites {
					out = append(out, logs.SiteRef{ID: x.ID, Name: x.Name, Dir: x.Dir, Containers: x.Containers})
				}
				return out, nil
			},
			SiteLog: s.fakeSiteLog,
			CronRuns: func(ctx context.Context, actor model.Actor, id string) ([]logs.CronRun, error) {
				if s.cfg.Hosting.Enabled {
					runs, err := s.hostingServiceRuns(ctx, actor, id)
					if err == nil && len(runs) > 0 {
						return runs, nil
					}
				}
				now := time.Now().UTC()
				var out []logs.CronRun
				for i := 0; i < 8; i++ {
					r := logs.CronRun{Job: "cleanup", Started: now.Add(-time.Duration(i) * 3 * time.Hour).Format(time.RFC3339), Seconds: 1.2, Status: "ok", Trigger: "schedule",
						Output: []string{"removed 14 temporary files"}}
					if i == 2 {
						r.Status, r.ExitCode, r.Error, r.Output = "failed", 1, "exit status 1", []string{"rm: cannot remove 'cache/lock': Device or resource busy", "db password=hunter2 rejected"}
					}
					out = append(out, r)
				}
				return out, nil
			},
			Audit:    func(n int) ([]model.AuditEntry, error) { return s.AuditTail(context.Background(), n) },
			SambaLog: s.fakeSambaLog,
			Loc:      time.UTC,
		}
		m.conf = logs.Conf{Storage: "persistent", Persistent: true, Overrides: []string{}}
		now := time.Now()
		add := func(name string, mib uint64, ago time.Duration, active bool) {
			m.files = append(m.files, logs.JournalFile{Path: "/var/log/journal/0123456789abcdef0123456789abcdef/" + name, Size: mib << 20, MTime: now.Add(-ago).Unix(), Active: active})
		}
		add("system.journal", 62, 0, true)
		add("user-1000.journal", 8, 0, true)
		for i := 1; i <= 10; i++ {
			add(fmt.Sprintf("system@%032x-%016x.journal", i, i), uint64(30+i*9), time.Duration(i)*5*24*time.Hour, false)
		}
		// sign-ins of the portal for the "auth" view
		a := s.admin()
		_ = a.audit.Write(model.Actor{User: "alice", IP: "192.168.1.20"}, "login", map[string]any{"user": "alice"}, nil, "")
		_ = a.audit.Write(model.Actor{User: "svetlana", IP: "192.168.1.31"}, "login", map[string]any{"user": "svetlana"}, model.Errorf(model.KindDenied, "invalid username or password"), "")
		_ = a.audit.Write(model.Actor{User: "alice", IP: "192.168.1.20"}, "share.update", map[string]any{"name": "photo"}, nil, "")
	})
	return m.svc
}

func (s *Source) hostingServiceRuns(ctx context.Context, actor model.Actor, id string) ([]logs.CronRun, error) {
	svc, err := s.hostingService()
	if err != nil {
		return nil, err
	}
	runs, err := svc.CronRuns(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	return cronRuns(runs), nil
}

func cronRuns(runs []hosting.CronRun) []logs.CronRun {
	out := make([]logs.CronRun, 0, len(runs))
	for _, r := range runs {
		out = append(out, logs.CronRun{Job: r.Job, Started: r.Started, Seconds: r.Seconds, Status: r.Status, ExitCode: r.ExitCode, Trigger: r.Trigger, Output: r.Output, Error: r.Error})
	}
	return out
}

func (s *Source) LogsSources(ctx context.Context) (logs.Sources, error) {
	return s.logsParts().Sources(ctx, actorFull(ctx))
}

func (s *Source) LogsQuery(ctx context.Context, q logs.Query) (logs.Result, error) {
	return s.logsParts().Query(ctx, actorFull(ctx), q)
}

func (s *Source) LogsOverview(ctx context.Context) (logs.Overview, error) {
	return s.logsParts().Overview(ctx, actorFull(ctx))
}

func actorFull(ctx context.Context) model.Actor {
	a, _ := priv.ActorFrom(ctx)
	return a
}

func (s *Source) logsAdmin(ctx context.Context) error {
	a := actorFull(ctx)
	if a.Tenant != "" || a.User == "" || !(mockTenantHost{s}).IsSysadmin(a.User) {
		return model.Errorf(model.KindDenied, "administrators only")
	}
	return nil
}

func (s *Source) logsManage() error {
	if !s.cfg.Logs.Manage {
		return model.Errorf(model.KindUnavailable, "changing the log settings is switched off ([logs] manage)")
	}
	return nil
}

func (s *Source) logsUsage() (uint64, int, int) {
	var n uint64
	arch := 0
	for _, f := range s.logsDemo.files {
		n += f.Size
		if !f.Active {
			arch++
		}
	}
	return n, len(s.logsDemo.files), arch
}

func (s *Source) LogsHealth(ctx context.Context) (logs.Health, error) {
	if err := s.logsAdmin(ctx); err != nil {
		return logs.Health{}, err
	}
	s.logsParts()
	m := &s.logsDemo
	m.mu.Lock()
	defer m.mu.Unlock()
	bytes, files, arch := s.logsUsage()
	now := time.Now()
	h := logs.Health{Manage: s.cfg.Logs.Manage,
		Journal: logs.JournalHealth{Bytes: bytes, Files: files, Archived: arch, Conf: m.conf, Min: logs.MinMaxUseMiB, Max: logs.MaxMaxUseMiB, MinDays: logs.MinDays, MaxDays: logs.MaxDays},
		Files: []logs.BigFile{
			{Path: "/var/log/journal/0123456789abcdef0123456789abcdef/system@0000000000000000000000000000000a-000000000000000a.journal", Size: 120 << 20, MTime: now.Add(-50 * 24 * time.Hour).Unix()},
			{Path: "/var/log/nginx/access.log", Size: 38 << 20, MTime: now.Add(-time.Minute).Unix()},
			{Path: "/var/log/nasportal/audit.log", Size: 4 << 20, MTime: now.Add(-time.Hour).Unix()},
			{Path: "/var/log/samba/log.smbd", Size: 3 << 20, MTime: now.Add(-3 * time.Hour).Unix()},
			{Path: "/var/log/apt/term.log", Size: 1 << 20, MTime: now.Add(-30 * time.Hour).Unix()},
			{Path: "/var/log/auth.log", Size: 900 << 10, MTime: now.Add(-time.Minute).Unix()},
		},
		Logrotate: logs.Logrotate{Installed: true, TimerActive: "active", LastRun: now.Add(-5 * time.Hour).Unix(), LastResult: "success", Configs: 14},
		Docker:    logs.DockerLog{Present: false, Driver: "json-file", Unbounded: true},
	}
	if m.last != nil {
		h.Revert = &logs.RevertInfo{Title: m.last.title, Time: m.last.at, User: m.last.user}
	}
	return h, nil
}

func (s *Source) LogsPlan(ctx context.Context, req logs.Request) (logs.Plan, error) {
	if err := s.logsAdmin(ctx); err != nil {
		return logs.Plan{}, err
	}
	if err := s.logsManage(); err != nil {
		return logs.Plan{}, err
	}
	s.logsParts()
	m := &s.logsDemo
	m.mu.Lock()
	defer m.mu.Unlock()
	u, _, _ := s.logsUsage()
	p, _ := logs.PlanChange(m.conf, u, req)
	return p, nil
}

func (s *Source) LogsApply(ctx context.Context, req logs.Request, confirm string) (model.JobRef, error) {
	p, err := s.LogsPlan(ctx, req)
	if err != nil {
		return model.JobRef{}, err
	}
	if !p.OK || confirm != p.Confirm {
		return model.JobRef{}, model.Errorf(model.KindInvalid, "the confirmation does not match the change (%q)", p.Confirm)
	}
	user := actorFull(ctx).User
	return s.start(ctx, "logs", p.Title, "logs", func(ctx context.Context, emit func(string)) error {
		m := &s.logsDemo
		m.mu.Lock()
		defer m.mu.Unlock()
		m.last = &mockLogsSnap{title: p.Title, user: user, at: time.Now().Unix(), conf: m.conf}
		for i, st := range p.Steps {
			emit(fmt.Sprintf("##step %d/%d: %s", i+1, len(p.Steps), st.Code))
			time.Sleep(500 * time.Millisecond)
		}
		c := m.conf
		if req.Reset {
			c.Ours, c.OurMaxUseMiB, c.OurRetentionDays, c.MaxUse, c.MaxUseMiB, c.Retention, c.RetentionDays = false, 0, 0, "", 0, "", 0
		} else {
			if req.MaxUseMiB != 0 {
				c.OurMaxUseMiB = req.MaxUseMiB
			}
			if req.RetentionDays != 0 {
				c.OurRetentionDays = req.RetentionDays
			}
			c.Ours = true
			c.MaxUseMiB, c.MaxUse = c.OurMaxUseMiB, fmt.Sprintf("%dM", c.OurMaxUseMiB)
			if c.OurMaxUseMiB == 0 {
				c.MaxUse = ""
			}
			c.RetentionDays, c.Retention = c.OurRetentionDays, fmt.Sprintf("%dday", c.OurRetentionDays)
			if c.OurRetentionDays == 0 {
				c.Retention = ""
			}
		}
		m.conf = c
		emit("##progress 100")
		emit("done: " + p.Title)
		return nil
	}, "")
}

func (s *Source) LogsRevert(ctx context.Context, confirm string) (model.JobRef, error) {
	if err := s.logsAdmin(ctx); err != nil {
		return model.JobRef{}, err
	}
	if err := s.logsManage(); err != nil {
		return model.JobRef{}, err
	}
	s.logsParts()
	m := &s.logsDemo
	m.mu.Lock()
	last := m.last
	m.mu.Unlock()
	if last == nil {
		return model.JobRef{}, model.Errorf(model.KindNotFound, "there is no change to undo")
	}
	if confirm != last.title {
		return model.JobRef{}, model.Errorf(model.KindInvalid, "the confirmation does not match the change (%q)", last.title)
	}
	return s.start(ctx, "logs", "undo: "+last.title, "logs", func(ctx context.Context, emit func(string)) error {
		m.mu.Lock()
		defer m.mu.Unlock()
		emit("restore the previous limits")
		time.Sleep(500 * time.Millisecond)
		m.conf, m.last = last.conf, nil
		emit("##progress 100")
		return nil
	}, "")
}

func (s *Source) LogsVacuumPlan(ctx context.Context, req logs.VacuumRequest) (logs.VacuumPlan, error) {
	if err := s.logsAdmin(ctx); err != nil {
		return logs.VacuumPlan{}, err
	}
	if err := s.logsManage(); err != nil {
		return logs.VacuumPlan{}, err
	}
	s.logsParts()
	m := &s.logsDemo
	m.mu.Lock()
	defer m.mu.Unlock()
	return logs.PlanVacuum(m.files, req, time.Now()), nil
}

func (s *Source) LogsVacuum(ctx context.Context, req logs.VacuumRequest, confirm string) (model.JobRef, error) {
	p, err := s.LogsVacuumPlan(ctx, req)
	if err != nil {
		return model.JobRef{}, err
	}
	if !p.OK || confirm != p.Confirm {
		return model.JobRef{}, model.Errorf(model.KindInvalid, "the confirmation does not match the change (%q)", p.Confirm)
	}
	return s.start(ctx, "logs", p.Title, "logs", func(ctx context.Context, emit func(string)) error {
		m := &s.logsDemo
		m.mu.Lock()
		defer m.mu.Unlock()
		del := map[string]bool{}
		for _, f := range logs.SelectVacuum(m.files, req, time.Now()) {
			del[f.Path] = true
			emit("Deleted archived journal " + f.Path)
		}
		time.Sleep(500 * time.Millisecond)
		var keep []logs.JournalFile
		for _, f := range m.files {
			if !del[f.Path] {
				keep = append(keep, f)
			}
		}
		m.files = keep
		emit("##progress 100")
		return nil
	}, "")
}
