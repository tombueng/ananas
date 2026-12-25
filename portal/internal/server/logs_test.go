package server

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"nasportal/internal/config"
	"nasportal/internal/mock"
)

// logsTenantPatterns are the routes of the log centre that a tenant scope may call (the others are closed).
var logsTenantPatterns = []string{"GET /api/hosting/logs/sources", "GET /api/hosting/logs/query", "GET /api/hosting/logs/export"}

func newLogsServer(t *testing.T, manage bool) (*httptest.Server, *Server) {
	t.Helper()
	cfg, err := config.Parse(config.Example())
	if err != nil {
		t.Fatal(err)
	}
	cfg.Tenants.Enabled = true
	cfg.Hosting.Enabled = true
	cfg.Hosting.Base = "/volume1/hosting"
	cfg.Hosting.DomainSuffixes = nil
	cfg.Logs.Manage = manage
	static := fstest.MapFS{"index.html": {Data: []byte("<!doctype html><title>x</title>")}}
	s := New(cfg, mock.New(cfg), static, Options{Version: "test"})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	s.Run(ctx)
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return ts, s
}

// raw reads a response body (the export is text).
func (c *tclient) raw(path string) (*http.Response, string) {
	c.t.Helper()
	req, _ := http.NewRequest("GET", c.base+path, nil)
	req.Header.Set("Cookie", cookieName+"="+c.cookie)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func srcIDs(m map[string]any) string {
	var ids []string
	for _, x := range m["sources"].([]any) {
		ids = append(ids, x.(map[string]any)["id"].(string))
	}
	return strings.Join(ids, ",")
}

func TestLogsAdminAPI(t *testing.T) {
	ts, _ := newLogsServer(t, true)
	if r, _ := (&client{t: t, base: ts.URL}).do("GET", "/api/logs/sources", "", nil); r.StatusCode != 401 {
		t.Fatalf("without session: %d", r.StatusCode)
	}
	adm := login(t, ts, "admin", "admin")
	r, m := adm.do("GET", "/api/logs/sources", "")
	if r.StatusCode != 200 || m["admin"] != true {
		t.Fatalf("sources: %d %v", r.StatusCode, m)
	}
	ids := srcIDs(m)
	for _, want := range []string{"unit:smbd.service", "unit:ssh.service", "kernel", "auth", "audit", "container:immich_server", "site:meier-blog:access", "site:meier-blog:cron", "container:ws-meier-blog-a"} {
		if !strings.Contains(ids, want) {
			t.Errorf("source %s is missing: %s", want, ids)
		}
	}
	r, m = adm.do("GET", "/api/logs/query?sources=unit:nasportal.service,kernel&level=warning&limit=50&q=", "")
	if r.StatusCode != 200 {
		t.Fatalf("query: %d %v", r.StatusCode, m)
	}
	ents := m["entries"].([]any)
	if len(ents) == 0 || len(ents) > 50 {
		t.Fatalf("entries: %d", len(ents))
	}
	for _, e := range ents {
		if p := e.(map[string]any)["p"].(float64); p > 4 {
			t.Errorf("level filter let %v through", p)
		}
	}
	// the secrets of the demo journal never leave the server
	_, m = adm.do("GET", "/api/logs/query?sources=unit:nasportal.service&limit=5000", "")
	body := ""
	for _, e := range m["entries"].([]any) {
		body += e.(map[string]any)["msg"].(string) + "\n"
	}
	for _, leak := range []string{"hunter2", "3f2a9c1b2d4e5f60718293a4b5c6d7e8", "eyJhbGciOiJIUzI1NiJ9"} {
		if strings.Contains(body, leak) {
			t.Errorf("%s leaked", leak)
		}
	}
	if !strings.Contains(body, "token=***") {
		t.Errorf("no masked token in the demo journal:\n%.300s", body)
	}
	for _, p := range []string{"/api/logs/query", "/api/logs/query?sources=unit:sshd.service", "/api/logs/query?sources=unit:smbd.service;id", "/api/logs/query?sources=kernel&level=x",
		"/api/logs/query?sources=kernel&since=abc", "/api/logs/query?sources=kernel&before=zz", "/api/logs/query?sources=site:meier-blog:../x"} {
		if r, _ := adm.do("GET", p, ""); r.StatusCode != 400 && r.StatusCode != 403 {
			t.Errorf("%s: %d", p, r.StatusCode)
		}
	}
	_, p1 := adm.do("GET", "/api/logs/query?sources=unit:docker.service&limit=40", "")
	older, _ := p1["older"].(string)
	if older == "" {
		t.Fatal("no older cursor")
	}
	_, p2 := adm.do("GET", "/api/logs/query?sources=unit:docker.service&limit=40&before="+older, "")
	first1 := p1["entries"].([]any)[0].(map[string]any)["t"].(float64)
	page2 := p2["entries"].([]any)
	if len(page2) == 0 || page2[len(page2)-1].(map[string]any)["t"].(float64) > first1 {
		t.Errorf("pages overlap")
	}
	r, m = adm.do("GET", "/api/logs/overview", "")
	items, _ := m["items"].([]any)
	if r.StatusCode != 200 || len(items) == 0 {
		t.Fatalf("overview: %d %v", r.StatusCode, m)
	}
	if first := items[0].(map[string]any); first["errors"].(float64)+first["warnings"].(float64) == 0 {
		t.Errorf("overview item: %v", first)
	}
	r, m = adm.do("GET", "/api/logs/health", "")
	if r.StatusCode != 200 || m["manage"] != true || len(m["files"].([]any)) == 0 {
		t.Fatalf("health: %d %v", r.StatusCode, m)
	}
	if r, _ := adm.do("GET", "/api/logs", ""); r.StatusCode != 200 {
		t.Errorf("legacy units: %d", r.StatusCode)
	}
}

func TestLogsSettingsFlow(t *testing.T) {
	ts, _ := newLogsServer(t, true)
	adm := login(t, ts, "admin", "admin")
	r, m := adm.do("POST", "/api/logs/settings/plan", `{"max_use_mib":10}`)
	if r.StatusCode != 200 || m["ok"] != false {
		t.Fatalf("plan out of range: %d %v", r.StatusCode, m)
	}
	r, m = adm.do("POST", "/api/logs/settings/plan", `{"max_use_mib":400,"retention_days":30,"restart":true}`)
	if r.StatusCode != 200 || m["ok"] != true || m["confirm"] != "journald: SystemMaxUse=400M, MaxRetentionSec=30d (restart journald)" {
		t.Fatalf("plan: %d %v", r.StatusCode, m)
	}
	if r, _ := adm.do("POST", "/api/logs/settings/apply", `{"request":{"max_use_mib":400},"confirm":"nope"}`); r.StatusCode != 400 {
		t.Errorf("apply with a wrong confirmation: %d", r.StatusCode)
	}
	r, m = adm.do("POST", "/api/logs/settings/apply", `{"request":{"max_use_mib":400,"retention_days":30,"restart":true},"confirm":"journald: SystemMaxUse=400M, MaxRetentionSec=30d (restart journald)"}`)
	if r.StatusCode != 200 || m["job"] == nil {
		t.Fatalf("apply: %d %v", r.StatusCode, m)
	}
	r, m = adm.do("POST", "/api/logs/vacuum/plan", `{"size_mib":200}`)
	if r.StatusCode != 200 || m["ok"] != true || m["freed"].(float64) <= 0 {
		t.Fatalf("vacuum plan: %d %v", r.StatusCode, m)
	}
	if r, _ := adm.do("POST", "/api/logs/vacuum/apply", `{"request":{"size_mib":200},"confirm":"x"}`); r.StatusCode != 400 {
		t.Errorf("vacuum with a wrong confirmation: %d", r.StatusCode)
	}
	if r, _ := adm.do("POST", "/api/logs/settings/revert", `{"confirm":"x"}`); r.StatusCode != 400 && r.StatusCode != 404 {
		t.Errorf("revert: %d", r.StatusCode)
	}
}

func TestLogsSettingsOffByDefault(t *testing.T) {
	ts, _ := newLogsServer(t, false)
	adm := login(t, ts, "admin", "admin")
	if r, m := adm.do("GET", "/api/logs/health", ""); r.StatusCode != 200 || m["manage"] != false {
		t.Errorf("health: %d %v", r.StatusCode, m)
	}
	for _, p := range [][3]string{{"POST", "/api/logs/settings/plan", `{"max_use_mib":400}`}, {"POST", "/api/logs/settings/apply", `{"request":{},"confirm":"x"}`},
		{"POST", "/api/logs/settings/revert", `{"confirm":"x"}`}, {"POST", "/api/logs/vacuum/plan", `{"size_mib":200}`}, {"POST", "/api/logs/vacuum/apply", `{"request":{},"confirm":"x"}`}} {
		if r, _ := adm.do(p[0], p[1], p[2]); r.StatusCode != 503 {
			t.Errorf("%s while off: %d", p[1], r.StatusCode)
		}
	}
	if r, _ := adm.do("GET", "/api/logs/query?sources=kernel", ""); r.StatusCode != 200 {
		t.Errorf("query while manage is off: %d", r.StatusCode)
	}
}

func TestLogsTenantIsolation(t *testing.T) {
	ts, s := newLogsServer(t, true)
	hu, hp := addTenantAdmin(t, s)
	adm := login(t, ts, "admin", "admin")
	anna := login(t, ts, "meier.anna", pwAnna)
	hans := login(t, ts, hu, hp)

	for _, p := range []string{"/api/logs", "/api/logs/sources", "/api/logs/query?sources=kernel", "/api/logs/export?sources=kernel", "/api/logs/overview", "/api/logs/health", "/api/logs/smbd.service"} {
		if r, _ := anna.do("GET", p, ""); r.StatusCode != 403 {
			t.Errorf("tenant GET %s: %d", p, r.StatusCode)
		}
	}
	for _, p := range []string{"/api/logs/settings/plan", "/api/logs/settings/apply", "/api/logs/settings/revert", "/api/logs/vacuum/plan", "/api/logs/vacuum/apply"} {
		if r, _ := anna.do("POST", p, "{}"); r.StatusCode != 403 {
			t.Errorf("tenant POST %s: %d", p, r.StatusCode)
		}
	}
	r, m := anna.do("GET", "/api/hosting/logs/sources", "")
	if r.StatusCode != 200 || m["admin"] != false {
		t.Fatalf("tenant sources: %d %v", r.StatusCode, m)
	}
	ids := srcIDs(m)
	if !strings.Contains(ids, "site:meier-blog:access") || !strings.Contains(ids, "container:ws-meier-blog-a") {
		t.Errorf("own sources missing: %s", ids)
	}
	for _, x := range strings.Split(ids, ",") {
		if !strings.HasPrefix(x, "site:meier-") && !strings.HasPrefix(x, "container:ws-meier-") {
			t.Errorf("foreign source %s", x)
		}
	}
	r, m = anna.do("GET", "/api/hosting/logs/query?sources=site:meier-blog:access,site:meier-blog:error,container:ws-meier-blog-a,site:meier-blog:cron&limit=100", "")
	if r.StatusCode != 200 || len(m["entries"].([]any)) == 0 {
		t.Fatalf("own logs: %d %v", r.StatusCode, m)
	}
	for _, e := range m["entries"].([]any) {
		if strings.Contains(e.(map[string]any)["msg"].(string), "token=9a8b") {
			t.Errorf("token in an access line: %v", e)
		}
	}
	for _, src := range []string{"unit:smbd.service", "kernel", "auth", "audit", "container:immich_server", "container:ws-club-wiki-a", "site:club-wiki:access", "site:werkstatt-x:access", "site:meier-blog:access,kernel"} {
		if r, _ := anna.do("GET", "/api/hosting/logs/query?sources="+src, ""); r.StatusCode != 403 && r.StatusCode != 400 {
			t.Errorf("tenant read %s: %d", src, r.StatusCode)
		}
		if r, body := anna.raw("/api/hosting/logs/export?sources=" + src); r.StatusCode != 403 && r.StatusCode != 400 {
			t.Errorf("tenant export %s: %d %.80s", src, r.StatusCode, body)
		}
	}
	if r, _ := hans.do("GET", "/api/hosting/logs/query?sources=site:meier-blog:access", ""); r.StatusCode != 403 {
		t.Errorf("foreign tenant admin: %d", r.StatusCode)
	}
	if r, _ := adm.do("POST", "/api/tenants/meier/enter", ""); r.StatusCode != 200 {
		t.Fatal("enter")
	}
	if r, _ := adm.do("GET", "/api/logs/query?sources=kernel", ""); r.StatusCode != 403 {
		t.Errorf("acting admin on the admin route: %d", r.StatusCode)
	}
	if r, _ := adm.do("GET", "/api/hosting/logs/query?sources=kernel", ""); r.StatusCode != 403 && r.StatusCode != 400 {
		t.Errorf("acting admin on the tenant route reads a system source: %d", r.StatusCode)
	}
	if r, _ := adm.do("GET", "/api/hosting/logs/query?sources=site:meier-blog:error", ""); r.StatusCode != 200 {
		t.Errorf("acting admin reads the tenant's site: %d", r.StatusCode)
	}
	if r, _ := adm.do("GET", "/api/hosting/logs/query?sources=site:club-wiki:error", ""); r.StatusCode == 200 {
		t.Errorf("acting admin reads a site of another tenant")
	}
}

func TestLogsTenantRoutesAreOnTheAllowList(t *testing.T) {
	for _, p := range []string{"GET /api/hosting/logs/sources", "GET /api/hosting/logs/query", "GET /api/hosting/logs/export"} {
		if _, ok := tenantRoutes[p]; !ok {
			t.Errorf("%s is not on the tenant allow-list", p)
		}
	}
	for p := range tenantRoutes {
		if strings.Contains(p, "/api/logs") || strings.Contains(p, "/api/audit") {
			t.Errorf("system log route on the tenant allow-list: %s", p)
		}
	}
}

func TestLogsExport(t *testing.T) {
	ts, _ := newLogsServer(t, true)
	adm := login(t, ts, "admin", "admin")
	r, body := adm.raw("/api/logs/export?sources=unit:docker.service,kernel&level=info")
	if r.StatusCode != 200 || !strings.HasPrefix(r.Header.Get("Content-Type"), "text/plain") || !strings.Contains(r.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("export: %d %v", r.StatusCode, r.Header)
	}
	lines := strings.Split(strings.TrimSpace(body), "\n")
	if len(lines) < 100 || !strings.HasPrefix(lines[0], "# log export") {
		t.Fatalf("lines: %d\n%.300s", len(lines), body)
	}
	if lines[1] < lines[len(lines)-1] {
		t.Errorf("not newest first:\n%s\n%s", lines[1], lines[len(lines)-1])
	}
	if r, _ := adm.raw("/api/logs/export?sources=unit:sshd.service"); r.StatusCode != 400 {
		t.Errorf("bad export: %d", r.StatusCode)
	}
	// the size limit: the stream stops with a note and never goes over
	old := logsExportMax
	logsExportMax = 20000
	defer func() { logsExportMax = old }()
	r, body = adm.raw("/api/logs/export?sources=unit:docker.service,unit:smbd.service,unit:nasportal.service,kernel&level=debug")
	if r.StatusCode != 200 {
		t.Fatal(r.StatusCode)
	}
	if !strings.Contains(body, "# stopped at") {
		t.Errorf("no stop note: %d bytes", len(body))
	}
	if n := len(body); n > logsExportMax+200 {
		t.Errorf("export is %d bytes, limit %d", n, logsExportMax)
	}
}
