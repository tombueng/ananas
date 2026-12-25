package server

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"nasportal/internal/config"
	"nasportal/internal/mock"
	"nasportal/internal/model"
	"nasportal/internal/priv"
	"nasportal/internal/tenant"
)

func newHostingServer(t *testing.T, hostingOn bool) (*httptest.Server, *Server) {
	t.Helper()
	cfg, err := config.Parse(config.Example())
	if err != nil {
		t.Fatal(err)
	}
	cfg.Tenants.Enabled = true
	cfg.Hosting.Enabled = hostingOn
	cfg.Hosting.Base = "/volume1/hosting"
	cfg.Hosting.DomainSuffixes = nil
	cfg.Hosting.Databases, cfg.Hosting.SFTP = hostingOn, hostingOn
	static := fstest.MapFS{"index.html": {Data: []byte("<!doctype html><title>x</title>")}}
	s := New(cfg, mock.New(cfg), static, Options{Version: "test"})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	s.Run(ctx)
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return ts, s
}

// addTenantAdmin makes a second tenant with an administrator (the mock seeds "werkstatt" without users).
func addTenantAdmin(t *testing.T, s *Server) (user, pw string) {
	t.Helper()
	tb := s.src.(priv.TenantBackend)
	ctx := priv.WithActor(context.Background(), model.Actor{User: "admin", IP: "127.0.0.1"})
	name := "Hans Huber"
	if _, err := tb.TenantApply(ctx, tenant.Request{Action: tenant.ActUserCreate, Tenant: "werkstatt", Name: "hans", FullName: &name,
		Password: "demo-Huber-Hans-1", Role: tenant.RoleAdmin}); err != nil {
		t.Fatal(err)
	}
	return "werkstatt.hans", "demo-Huber-Hans-1"
}

func siteIDs(body map[string]any) string {
	var ids []string
	for _, x := range body["sites"].([]any) {
		ids = append(ids, x.(map[string]any)["id"].(string))
	}
	return strings.Join(ids, ",")
}

func TestHostingOffEverythingIs404(t *testing.T) {
	ts, _ := newHostingServer(t, false)
	for _, who := range []struct{ u, p string }{{"admin", "admin"}, {"meier.anna", pwAnna}} {
		c := login(t, ts, who.u, who.p)
		for _, p := range hostingPatterns {
			m, path := pathOf(p)
			path = strings.NewReplacer("{id}", "x1", "{action}", "start").Replace(path)
			if r, _ := c.do(m, path, ""); r.StatusCode != 404 {
				t.Errorf("%s: %s -> %d, want 404", who.u, p, r.StatusCode)
			}
		}
		_, meta := c.do("GET", "/api/meta", "")
		if caps := meta["capabilities"].(map[string]any); caps["hosting"] != false {
			t.Errorf("capability hosting while off: %v", caps["hosting"])
		}
	}
}

func TestHostingRightsAcrossTenants(t *testing.T) {
	ts, s := newHostingServer(t, true)
	hu, hp := addTenantAdmin(t, s)
	adm := login(t, ts, "admin", "admin")
	anna := login(t, ts, "meier.anna", pwAnna)
	ben := login(t, ts, "meier.ben", pwBen) // permission "files" only
	hans := login(t, ts, hu, hp)

	_, meta := adm.do("GET", "/api/meta", "")
	if meta["capabilities"].(map[string]any)["hosting"] != true {
		t.Fatalf("capability hosting missing: %v", meta["capabilities"])
	}
	// who sees what
	_, b := adm.do("GET", "/api/hosting/sites", "")
	if got := siteIDs(b); got != "portfolio,club-wiki,meier-blog,meier-kita" && got != "club-wiki,portfolio,meier-blog,meier-kita" && !strings.Contains(got, "meier-blog") {
		t.Errorf("sysadmin sees %s", got)
	}
	if n := len(b["sites"].([]any)); n != 4 {
		t.Errorf("sysadmin sees %d sites", n)
	}
	_, b = anna.do("GET", "/api/hosting/sites", "")
	if got := siteIDs(b); got != "meier-blog,meier-kita" {
		t.Errorf("anna sees %s", got)
	}
	_, b = hans.do("GET", "/api/hosting/sites", "")
	if got := siteIDs(b); got != "" {
		t.Errorf("hans sees %s", got)
	}
	if r, _ := ben.do("GET", "/api/hosting/sites", ""); r.StatusCode != 403 {
		t.Errorf("ben without the permission: %d", r.StatusCode)
	}
	for _, p := range hostingPatterns {
		m, path := pathOf(p)
		path = strings.NewReplacer("{id}", "meier-blog", "{action}", "stop").Replace(path)
		if r, _ := ben.do(m, path, ""); r.StatusCode != 403 {
			t.Errorf("ben (no hosting permission) %s -> %d, want 403", p, r.StatusCode)
		}
	}
	// hans cannot read or change the sites of meier (and not of the device): not found
	for _, id := range []string{"meier-blog", "portfolio"} {
		for _, call := range [][2]string{{"GET", ""}, {"PATCH", ""}, {"DELETE", "?confirm=" + id}, {"GET", "/logs"}, {"GET", "/stats"},
			{"POST", "/start"}, {"POST", "/stop"}, {"POST", "/restart"}, {"POST", "/update"}} {
			body := ""
			if call[0] == "PATCH" {
				body = `{"name":"mine now"}`
			}
			if r, _ := hans.do(call[0], "/api/hosting/sites/"+id+call[1], body); r.StatusCode != 404 {
				t.Errorf("hans %s %s%s -> %d, want 404", call[0], id, call[1], r.StatusCode)
			}
		}
	}
	// the same for anna and the site of the device
	if r, _ := anna.do("GET", "/api/hosting/sites/portfolio", ""); r.StatusCode != 404 {
		t.Errorf("anna reads a system site: %d", r.StatusCode)
	}
	if r, _ := anna.do("GET", "/api/hosting/sites/meier-blog", ""); r.StatusCode != 200 {
		t.Errorf("anna reads her own site: %d", r.StatusCode)
	}
	if r, v := anna.do("GET", "/api/hosting/sites/meier-blog/stats", ""); r.StatusCode != 200 || v["mem_mb"] == nil {
		t.Errorf("stats: %d %v", r.StatusCode, v)
	}
	if r, v := anna.do("GET", "/api/hosting/sites/meier-blog/logs?tail=5", ""); r.StatusCode != 200 || len(v["lines"].([]any)) == 0 {
		t.Errorf("logs: %d %v", r.StatusCode, v)
	}
	// a tenant can not pick the tenant of a new site through the body
	r, v := anna.do("POST", "/api/hosting/sites", `{"id":"anna-new","runtime":"static","tenant":"werkstatt","limits":{"ram_mb":64,"cpus":0.1}}`)
	if r.StatusCode != 200 || v["job"] == nil {
		t.Fatalf("create: %d %v", r.StatusCode, v)
	}
	_, b = hans.do("GET", "/api/hosting/sites", "")
	if got := siteIDs(b); got != "" {
		t.Errorf("a site of meier appeared at werkstatt: %s", got)
	}
	_, b = anna.do("GET", "/api/hosting/sites", "")
	if got := siteIDs(b); !strings.Contains(got, "anna-new") {
		t.Errorf("anna: %s", got)
	}
	// the device administrator creates for a tenant
	if r, v := adm.do("POST", "/api/hosting/sites", `{"id":"for-huber","runtime":"static","tenant":"werkstatt"}`); r.StatusCode != 200 {
		t.Fatalf("%d %v", r.StatusCode, v)
	}
	_, b = hans.do("GET", "/api/hosting/sites", "")
	if got := siteIDs(b); got != "for-huber" {
		t.Errorf("hans sees %s", got)
	}
	// entered into meier, the sysadmin sees only meier's sites
	if r, _ := adm.do("POST", "/api/tenants/meier/enter", ""); r.StatusCode != 200 {
		t.Fatal("enter")
	}
	_, b = adm.do("GET", "/api/hosting/sites", "")
	if got := siteIDs(b); strings.Contains(got, "portfolio") || strings.Contains(got, "for-huber") || !strings.Contains(got, "meier-blog") {
		t.Errorf("acting sysadmin sees %s", got)
	}
	if r, _ := adm.do("GET", "/api/hosting/sites/portfolio", ""); r.StatusCode != 404 {
		t.Errorf("acting sysadmin reads a site of another scope: %d", r.StatusCode)
	}
}

func TestHostingValidationAndLimits(t *testing.T) {
	ts, _ := newHostingServer(t, true)
	anna := login(t, ts, "meier.anna", pwAnna)
	post := func(body string) int { r, _ := anna.do("POST", "/api/hosting/sites", body); return r.StatusCode }
	if c := post(`{"id":"Bad_ID","runtime":"static"}`); c != 400 {
		t.Errorf("bad id: %d", c)
	}
	if c := post(`{"id":"ok1","runtime":"cobol"}`); c != 400 {
		t.Errorf("bad runtime: %d", c)
	}
	if c := post(`{"id":"ok1","runtime":"static","domains":["not a domain"]}`); c != 400 {
		t.Errorf("bad domain: %d", c)
	}
	if c := post(`{"id":"ok1","runtime":"static","domains":["blog.example.org"]}`); c != 409 {
		t.Errorf("domain of another site: %d", c)
	}
	if c := post(`{"id":"meier-blog","runtime":"static"}`); c != 409 {
		t.Errorf("same id: %d", c)
	}
	if c := post(`{"id":"ok1","runtime":"static","env":{"PATH":"/x"}}`); c != 400 {
		t.Errorf("reserved variable: %d", c)
	}
	if c := post(`{"id":"ok1","runtime":"static","update_window":"off"}`); c != 400 {
		t.Errorf("update window switched off: %d", c)
	}
	if c := post(`{"id":"ok1","runtime":"static","bogus":1}`); c != 400 {
		t.Errorf("unknown field: %d", c)
	}
	// limit of the tenant: 3 sites, two exist
	small := `,"runtime":"static","limits":{"ram_mb":64,"cpus":0.1}}`
	if c := post(`{"id":"lim-a"` + small); c != 200 {
		t.Errorf("lim-a: %d", c)
	}
	if c := post(`{"id":"lim-b"` + small); c != 400 {
		t.Errorf("the limit of 3 sites was not enforced: %d", c)
	}
	// delete needs the ID
	if r, _ := anna.do("DELETE", "/api/hosting/sites/meier-kita", ""); r.StatusCode != 400 {
		t.Errorf("delete without confirmation: %d", r.StatusCode)
	}
	if r, _ := anna.do("DELETE", "/api/hosting/sites/meier-kita?confirm=meier-kita", ""); r.StatusCode != 200 {
		t.Errorf("delete: %d", r.StatusCode)
	}
	// runtimes
	r, v := anna.do("GET", "/api/hosting/runtimes", "")
	if r.StatusCode != 200 || len(v["runtimes"].([]any)) != 5 {
		t.Errorf("runtimes: %d %v", r.StatusCode, v)
	}
}

func jobOf(t *testing.T, v map[string]any) string {
	t.Helper()
	id, _ := v["job"].(string)
	if id == "" {
		t.Fatalf("no job in %v", v)
	}
	return id
}

func jobState(t *testing.T, c *tclient, id string) string {
	t.Helper()
	m := waitJob(t, c.client, id)
	job, _ := m["job"].(map[string]any)
	return job["state"].(string)
}

func TestHostingDomainCertificateAssistant(t *testing.T) {
	ts, s := newHostingServer(t, true)
	hu, hp := addTenantAdmin(t, s)
	adm := login(t, ts, "admin", "admin")
	anna := login(t, ts, "meier.anna", pwAnna)
	ben := login(t, ts, "meier.ben", pwBen)
	hans := login(t, ts, hu, hp)

	// a covered name needs nothing
	r, v := adm.do("GET", "/api/hosting/sites/portfolio/domains/portfolio.example.org/check", "")
	if r.StatusCode != 200 || v["covered"] != true || v["ready"] != false {
		t.Fatalf("covered: %d %v", r.StatusCode, v)
	}
	// a new site with a name no certificate covers: the vhost fails first
	r, v = adm.do("POST", "/api/hosting/sites", `{"id":"shop","runtime":"static","domains":["shop.example.net"],"limits":{"ram_mb":64,"cpus":0.1}}`)
	if r.StatusCode != 200 {
		t.Fatalf("create: %d %v", r.StatusCode, v)
	}
	jobState(t, adm, jobOf(t, v))
	_, v = adm.do("GET", "/api/hosting/sites/shop", "")
	if gw, _ := v["gateway"].(map[string]any); gw["ok"] != false || !strings.Contains(gw["error"].(string), "no valid certificate") {
		t.Fatalf("gateway: %v", v["gateway"])
	}
	r, v = adm.do("GET", "/api/hosting/sites/shop/domains/shop.example.net/check", "")
	if r.StatusCode != 200 || v["ready"] != true || v["dns"] != "ok" || v["covered"] != false {
		t.Fatalf("check: %d %v", r.StatusCode, v)
	}
	// the real request needs the domain as confirmation; a test does not
	for _, body := range []string{`{}`, `{"confirm":"shop"}`} {
		if r, _ := adm.do("POST", "/api/hosting/sites/shop/domains/shop.example.net/certificate", body); r.StatusCode != 400 {
			t.Errorf("without confirmation %s: %d", body, r.StatusCode)
		}
	}
	r, v = adm.do("POST", "/api/hosting/sites/shop/domains/shop.example.net/certificate", `{"test":true}`)
	if r.StatusCode != 200 || jobState(t, adm, jobOf(t, v)) != "ok" {
		t.Fatalf("test run: %d %v", r.StatusCode, v)
	}
	if _, v = adm.do("GET", "/api/hosting/sites/shop/domains/shop.example.net/check", ""); v["covered"] != false {
		t.Error("a test run issued a certificate")
	}
	r, v = adm.do("POST", "/api/hosting/sites/shop/domains/shop.example.net/certificate", `{"confirm":"shop.example.net"}`)
	if r.StatusCode != 200 || jobState(t, adm, jobOf(t, v)) != "ok" {
		t.Fatalf("issue: %d %v", r.StatusCode, v)
	}
	_, v = adm.do("GET", "/api/hosting/sites/shop", "")
	if gw, _ := v["gateway"].(map[string]any); gw["ok"] != true {
		t.Errorf("the vhost was not published after the certificate: %v", v["gateway"])
	}
	// a name that points elsewhere is a blocker
	adm.do("POST", "/api/hosting/sites", `{"id":"far","runtime":"static","domains":["far.example.com"],"limits":{"ram_mb":64,"cpus":0.1}}`)
	_, v = adm.do("GET", "/api/hosting/sites/far/domains/far.example.com/check", "")
	if v["ready"] != false || v["dns"] != "mismatch" {
		t.Errorf("wrong DNS: %v", v)
	}
	// rights: the member with the permission works on the own site only
	if r, v = anna.do("GET", "/api/hosting/sites/meier-blog/domains/blog.example.org/check", ""); r.StatusCode != 200 || v["covered"] != true {
		t.Errorf("anna: %d %v", r.StatusCode, v)
	}
	if r, _ = ben.do("GET", "/api/hosting/sites/meier-blog/domains/blog.example.org/check", ""); r.StatusCode != 403 {
		t.Errorf("ben without the permission: %d", r.StatusCode)
	}
	for _, id := range []string{"meier-blog", "shop"} {
		dom := map[string]string{"meier-blog": "blog.example.org", "shop": "shop.example.net"}[id]
		for _, call := range [][3]string{{"GET", "/domains/" + dom + "/check", ""}, {"POST", "/domains/" + dom + "/certificate", `{"test":true}`},
			{"GET", "/cron", ""}, {"POST", "/cron/abcd1234/run", ""}} {
			if r, _ := hans.do(call[0], "/api/hosting/sites/"+id+call[1], call[2]); r.StatusCode != 404 {
				t.Errorf("hans %s %s%s -> %d, want 404", call[0], id, call[1], r.StatusCode)
			}
		}
	}
	// a domain that is not one of the site
	if r, _ = adm.do("POST", "/api/hosting/sites/shop/domains/other.example.net/certificate", `{"test":true}`); r.StatusCode != 400 {
		t.Errorf("foreign domain: %d", r.StatusCode)
	}
}

func TestHostingCronJobs(t *testing.T) {
	ts, s := newHostingServer(t, true)
	hu, hp := addTenantAdmin(t, s)
	adm := login(t, ts, "admin", "admin")
	anna := login(t, ts, "meier.anna", pwAnna)
	hans := login(t, ts, hu, hp)

	// the demo has cron jobs with a history
	_, v := adm.do("GET", "/api/hosting/sites/club-wiki", "")
	jobs, _ := v["cron"].([]any)
	if len(jobs) != 3 {
		t.Fatalf("cron: %v", v["cron"])
	}
	r, v := adm.do("GET", "/api/hosting/sites/club-wiki/cron", "")
	runs, _ := v["runs"].([]any)
	if r.StatusCode != 200 || len(runs) < 3 {
		t.Fatalf("runs: %d %v", r.StatusCode, v)
	}
	// a change is checked
	for _, bad := range []string{`{"cron":[{"schedule":"every day","command":"x","enabled":true}]}`,
		`{"cron":[{"schedule":"@daily","command":"` + strings.Repeat("x", 501) + `","enabled":true}]}`,
		`{"cron":[{"schedule":"@daily","command":"x","enabled":true,"timeout_seconds":4000}]}`} {
		if r, _ := adm.do("PATCH", "/api/hosting/sites/club-wiki", bad); r.StatusCode != 400 {
			t.Errorf("%.60s -> %d", bad, r.StatusCode)
		}
	}
	r, v = adm.do("PATCH", "/api/hosting/sites/club-wiki", `{"cron":[{"id":"hello","schedule":"*/10 * * * *","command":"echo hello","enabled":true}]}`)
	if r.StatusCode != 200 || jobState(t, adm, jobOf(t, v)) != "ok" {
		t.Fatalf("patch: %d %v", r.StatusCode, v)
	}
	r, v = adm.do("POST", "/api/hosting/sites/club-wiki/cron/hello/run", "")
	if r.StatusCode != 200 || jobState(t, adm, jobOf(t, v)) != "ok" {
		t.Fatalf("run: %d %v", r.StatusCode, v)
	}
	_, v = adm.do("GET", "/api/hosting/sites/club-wiki/cron", "")
	runs, _ = v["runs"].([]any)
	if first, _ := runs[0].(map[string]any); first["job"] != "hello" || first["trigger"] != "manual" || first["status"] != "ok" {
		t.Errorf("newest run: %v", runs[0])
	}
	if r, _ = adm.do("POST", "/api/hosting/sites/club-wiki/cron/nothere1/run", ""); r.StatusCode != 404 {
		t.Errorf("unknown job: %d", r.StatusCode)
	}
	// tenants: own site yes, a foreign one no
	r, v = anna.do("PATCH", "/api/hosting/sites/meier-blog", `{"cron":[{"schedule":"@hourly","command":"php cron.php","enabled":true}]}`)
	if r.StatusCode != 200 {
		t.Errorf("anna: %d %v", r.StatusCode, v)
	}
	if r, _ = hans.do("PATCH", "/api/hosting/sites/meier-blog", `{"cron":[{"schedule":"@hourly","command":"evil","enabled":true}]}`); r.StatusCode != 404 {
		t.Errorf("hans changes foreign cron: %d", r.StatusCode)
	}
	if r, _ = anna.do("PATCH", "/api/hosting/sites/club-wiki", `{"cron":[]}`); r.StatusCode != 404 {
		t.Errorf("anna changes a site of the device: %d", r.StatusCode)
	}
}

// Websites appear in the protection overview with folder and backup coverage; nothing with the app off.
func TestHostingSitesInProtectionOverview(t *testing.T) {
	kinds := func(on bool) map[string]bool {
		ts, _ := newHostingServer(t, on)
		adm := login(t, ts, "admin", "admin")
		r, v := adm.do("GET", "/api/protection", "")
		if r.StatusCode != 200 {
			t.Fatalf("protection: %d", r.StatusCode)
		}
		out := map[string]bool{}
		for _, x := range v["items"].([]any) {
			it := x.(map[string]any)
			if it["kind"] == "site" {
				out[it["id"].(string)] = true
				if it["link"] != "/hosting" || !strings.HasPrefix(it["path"].(string), "/volume1/") || len(it["targets"].([]any)) == 0 {
					t.Errorf("site item: %v", it)
				}
			}
		}
		return out
	}
	if got := kinds(true); !got["site:portfolio"] || !got["site:club-wiki"] || !got["site:meier-blog"] {
		t.Errorf("sites in the overview: %v", got)
	}
	if got := kinds(false); len(got) != 0 {
		t.Errorf("sites while hosting is off: %v", got)
	}
}

// Databases and SFTP accounts through the routes, with the mock.
func TestHostingDatabasesAndSFTPRoutes(t *testing.T) {
	ts, s := newHostingServer(t, true)
	hu, hp := addTenantAdmin(t, s)
	adm := login(t, ts, "admin", "admin")
	anna := login(t, ts, "meier.anna", pwAnna)
	hans := login(t, ts, hu, hp)

	// the page header knows the switches and the database servers
	_, v := adm.do("GET", "/api/hosting/sites", "")
	dbo, _ := v["databases"].(map[string]any)
	if dbo["enabled"] != true || len(dbo["engines"].([]any)) != 2 {
		t.Fatalf("overview databases: %v", v["databases"])
	}
	if sf, _ := v["sftp"].(map[string]any); sf["enabled"] != true || sf["port"] != float64(2022) {
		t.Fatalf("overview sftp: %v", v["sftp"])
	}

	// create a database; the password comes once, through the reveal route only
	for _, bad := range []string{`{"name":"Main","engine":"mariadb"}`, `{"name":"a;b","engine":"mariadb"}`, `{"name":"main","engine":"oracle"}`} {
		if r, _ := anna.do("POST", "/api/hosting/sites/meier-blog/databases", bad); r.StatusCode != 400 {
			t.Errorf("%s -> %d", bad, r.StatusCode)
		}
	}
	r, v := anna.do("POST", "/api/hosting/sites/meier-blog/databases", `{"name":"main","engine":"mariadb"}`)
	if r.StatusCode != 200 || jobState(t, adm, jobOf(t, v)) != "ok" {
		t.Fatalf("create: %d %v", r.StatusCode, v)
	}
	if b, _ := json.Marshal(v); strings.Contains(string(b), "password") {
		t.Errorf("the job answer mentions a password: %s", b)
	}
	r, v = anna.do("GET", "/api/hosting/sites/meier-blog/databases", "")
	dbs, _ := v["databases"].([]any) // the demo seeds one more database ("blog") on this site
	if r.StatusCode != 200 || len(dbs) != 2 {
		t.Fatalf("status: %d %v", r.StatusCode, v)
	}
	if b, _ := json.Marshal(v); strings.Contains(strings.ToLower(string(b)), `"password"`) {
		t.Errorf("a status must not carry a password: %s", b)
	}
	var found bool
	for _, x := range dbs {
		if d := x.(map[string]any); d["full"] == "meier_blog_main" {
			found = true
			if d["revealable"] != true || d["host"] != "ws-db-mariadb" {
				t.Errorf("database: %v", d)
			}
		}
	}
	if !found {
		t.Errorf("meier_blog_main missing in %v", dbs)
	}
	// a foreign tenant gets nothing, not even the existence
	if r, _ = hans.do("POST", "/api/hosting/sites/meier-blog/databases/main/reveal", ""); r.StatusCode != 404 {
		t.Errorf("foreign reveal: %d", r.StatusCode)
	}
	if r, _ = hans.do("GET", "/api/hosting/sites/meier-blog/databases", ""); r.StatusCode != 404 {
		t.Errorf("foreign status: %d", r.StatusCode)
	}
	r, v = anna.do("POST", "/api/hosting/sites/meier-blog/databases/main/reveal", "")
	pw, _ := v["password"].(string)
	if r.StatusCode != 200 || len(pw) != 32 || v["user"] != "meier_blog_main" || r.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("reveal: %d %v %v", r.StatusCode, v, r.Header)
	}
	if r, _ = anna.do("POST", "/api/hosting/sites/meier-blog/databases/main/reveal", ""); r.StatusCode != 404 {
		t.Errorf("second reveal: %d", r.StatusCode)
	}
	// the audit log records the look at the password, never the password
	_, a := adm.do("GET", "/api/audit?lines=200", "")
	b, _ := json.Marshal(a)
	if !strings.Contains(string(b), "hosting.db_reveal") || strings.Contains(string(b), pw) {
		t.Errorf("audit: reveal missing or password present")
	}
	// delete wants the full name
	if r, _ = anna.do("DELETE", "/api/hosting/sites/meier-blog/databases/main?confirm=main", ""); r.StatusCode != 400 {
		t.Errorf("delete with the short name: %d", r.StatusCode)
	}
	r, v = anna.do("POST", "/api/hosting/sites/meier-blog/databases/main/dump", "")
	if r.StatusCode != 200 || jobState(t, adm, jobOf(t, v)) != "ok" {
		t.Errorf("dump: %d %v", r.StatusCode, v)
	}
	r, v = anna.do("DELETE", "/api/hosting/sites/meier-blog/databases/main?confirm=meier_blog_main&dump=1", "")
	if r.StatusCode != 200 || jobState(t, adm, jobOf(t, v)) != "ok" {
		t.Errorf("delete: %d %v", r.StatusCode, v)
	}

	// SFTP: keys are validated, passwords are off
	key := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl test@example"
	for _, bad := range []string{`{"account":"anna","keys":["command=\"id\" ` + key + `"]}`, `{"account":"Anna","keys":["` + key + `"]}`,
		`{"account":"anna","keys":[]}`, `{"account":"anna","keys":["` + key + `"],"password":"a-very-long-password"}`} {
		if r, _ := anna.do("POST", "/api/hosting/sites/meier-blog/sftp/accounts", bad); r.StatusCode != 400 {
			t.Errorf("%.70s -> %d", bad, r.StatusCode)
		}
	}
	r, v = anna.do("POST", "/api/hosting/sites/meier-blog/sftp/accounts", `{"account":"anna","keys":["`+key+`"]}`)
	if r.StatusCode != 200 || jobState(t, adm, jobOf(t, v)) != "ok" {
		t.Fatalf("account: %d %v", r.StatusCode, v)
	}
	r, v = anna.do("GET", "/api/hosting/sites/meier-blog/sftp", "")
	acc, _ := v["accounts"].([]any)
	if r.StatusCode != 200 || len(acc) != 1 || v["port"] != float64(2022) || v["passwords"] != false {
		t.Fatalf("sftp status: %d %v", r.StatusCode, v)
	}
	if x := acc[0].(map[string]any); x["login"] != "meier-blog.anna" {
		t.Errorf("account: %v", x)
	}
	if r, _ = hans.do("GET", "/api/hosting/sites/meier-blog/sftp", ""); r.StatusCode != 404 {
		t.Errorf("foreign sftp: %d", r.StatusCode)
	}
	if r, _ = hans.do("DELETE", "/api/hosting/sites/meier-blog/sftp/accounts/anna", ""); r.StatusCode != 404 {
		t.Errorf("foreign delete: %d", r.StatusCode)
	}
	if r, _ = anna.do("GET", "/api/hosting/sites/meier-blog/sftp/log", ""); r.StatusCode != 200 {
		t.Errorf("log: %d", r.StatusCode)
	}
	r, v = anna.do("DELETE", "/api/hosting/sites/meier-blog/sftp/accounts/anna", "")
	if r.StatusCode != 200 || jobState(t, adm, jobOf(t, v)) != "ok" {
		t.Errorf("delete account: %d %v", r.StatusCode, v)
	}

	// each group answers 404 while its own switch is off, even with the permission
	s.cfg.Hosting.Databases, s.cfg.Hosting.SFTP = false, false
	for _, p := range []struct{ m, path string }{{"GET", "/api/hosting/sites/meier-blog/databases"}, {"POST", "/api/hosting/sites/meier-blog/databases"},
		{"GET", "/api/hosting/sites/meier-blog/sftp"}, {"GET", "/api/hosting/sites/meier-blog/sftp/log"}} {
		if r, _ := anna.do(p.m, p.path, "{}"); r.StatusCode != 404 {
			t.Errorf("%s %s with the switch off: %d", p.m, p.path, r.StatusCode)
		}
	}
	// the site list itself still works
	if r, _ := anna.do("GET", "/api/hosting/sites", ""); r.StatusCode != 200 {
		t.Errorf("list: %d", r.StatusCode)
	}
}
