package server

import (
	"strings"
	"testing"
	"time"
)

var autoUpdatePatterns = []string{"GET /api/updates/auto", "PUT /api/updates/auto/apps/{name}", "PUT /api/updates/auto/ha",
	"POST /api/updates/auto/ha/check", "POST /api/updates/auto/ha/run"}

func TestAutoUpdateAPI(t *testing.T) {
	ts, _ := newTestServer(t)
	c := &client{t: t, base: ts.URL}
	for _, p := range autoUpdatePatterns {
		m, path := pathOf(p)
		path = strings.ReplaceAll(path, "{name}", "paperless")
		if r, _ := c.do(m, path, "{}", map[string]string{"Origin": ts.URL}); r.StatusCode != 401 {
			t.Fatalf("%s without session: %d", p, r.StatusCode)
		}
	}
	c.login("admin", "admin")
	h := map[string]string{csrfHeader: c.csrf}

	r, m := c.do("GET", "/api/updates/auto", "", nil)
	if r.StatusCode != 200 {
		t.Fatalf("status: %d %v", r.StatusCode, m)
	}
	apps := m["apps"].(map[string]any)
	if apps["available"] != true || len(apps["projects"].([]any)) < 5 || apps["timer"].(map[string]any)["enabled"] != true {
		t.Fatalf("apps: %v", apps)
	}
	mode := func(name string) string {
		_, m := c.do("GET", "/api/updates/auto", "", nil)
		for _, p := range m["apps"].(map[string]any)["projects"].([]any) {
			if p.(map[string]any)["name"] == name {
				return p.(map[string]any)["mode"].(string)
			}
		}
		return ""
	}
	if mode("paperless") != "notify" {
		t.Fatalf("start mode: %s", mode("paperless"))
	}
	if r, _ := c.do("PUT", "/api/updates/auto/apps/paperless", `{"mode":"auto"}`, nil); r.StatusCode != 403 {
		t.Fatalf("without CSRF token: %d", r.StatusCode)
	}
	if r, _ := c.do("PUT", "/api/updates/auto/apps/paperless", `{"mode":"auto","confirm":"updates.app_mode:paperless"}`, h); r.StatusCode != 200 || mode("paperless") != "auto" {
		t.Fatalf("set mode: %d %s", r.StatusCode, mode("paperless"))
	}
	// without the confirmation of the dialog nothing changes
	if r, _ := c.do("PUT", "/api/updates/auto/apps/paperless", `{"mode":"off"}`, h); r.StatusCode != 400 || mode("paperless") != "auto" {
		t.Fatalf("no confirm: %d %s", r.StatusCode, mode("paperless"))
	}
	if r, _ := c.do("POST", "/api/updates/auto/ha/run", `{}`, h); r.StatusCode != 400 {
		t.Fatalf("run without confirm: %d", r.StatusCode)
	}
	if r, _ := c.do("PUT", "/api/updates/auto/ha", `{"apps":true,"supervisor":true,"core":false,"os":false,"time":"02:20","enabled":false}`, h); r.StatusCode != 400 {
		t.Fatalf("settings without confirm: %d", r.StatusCode)
	}
	for _, bad := range []struct{ name, body string }{
		{"paperless", `{"mode":"sometimes","confirm":"updates.app_mode:paperless"}`}, {"paperless", `{"confirm":"updates.app_mode:paperless"}`}, {"paperless", `{"mode":"auto","x":1,"confirm":"updates.app_mode:paperless"}`},
		{"unbekannt", `{"mode":"auto","confirm":"updates.app_mode:unbekannt"}`}, {"Paperless", `{"mode":"auto","confirm":"updates.app_mode:Paperless"}`}, {"..", `{"mode":"auto","confirm":"updates.app_mode:.."}`},
	} {
		if r, _ := c.do("PUT", "/api/updates/auto/apps/"+bad.name, bad.body, h); r.StatusCode != 400 && r.StatusCode != 404 {
			t.Errorf("%s %s: %d", bad.name, bad.body, r.StatusCode)
		}
	}

	ha := m["ha"].(map[string]any)
	if ha["available"] != true || ha["time"] != "02:30" || ha["status"] == nil {
		t.Fatalf("ha: %v", ha)
	}
	if r, _ := c.do("PUT", "/api/updates/auto/ha", `{"apps":true,"supervisor":true,"core":false,"os":false,"time":"25:00","enabled":true,"confirm":"updates.ha_settings"}`, h); r.StatusCode != 400 {
		t.Fatalf("bad time: %d", r.StatusCode)
	}
	if r, _ := c.do("PUT", "/api/updates/auto/ha", `{"apps":true,"supervisor":true,"core":false,"os":false,"time":"02:20","enabled":false,"confirm":"updates.ha_settings"}`, h); r.StatusCode != 200 {
		t.Fatalf("settings: %d", r.StatusCode)
	}
	_, m = c.do("GET", "/api/updates/auto", "", nil)
	ha = m["ha"].(map[string]any)
	set := ha["settings"].(map[string]any)
	if ha["time"] != "02:20" || set["core"] != false || set["enabled"] != false || set["apps"] != true {
		t.Fatalf("settings not kept: %v", ha)
	}
	// check as a job, update run with a lock against a second run
	r, m = c.do("POST", "/api/updates/auto/ha/check", "", h)
	if r.StatusCode != 200 || m["job"] == "" || m["job"] == nil {
		t.Fatalf("check: %d %v", r.StatusCode, m)
	}
	if r, _ := c.do("POST", "/api/updates/auto/ha/run", `{"confirm":"updates.ha_run"}`, h); r.StatusCode != 200 {
		t.Fatalf("run: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/updates/auto/ha/run", `{"confirm":"updates.ha_run"}`, h); r.StatusCode != 409 {
		t.Fatalf("second run: %d", r.StatusCode)
	}
	// the helper log (mock audit) has the changes, with the acting user
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		_, m = c.do("GET", "/api/updates/auto", "", nil)
		if m["ha"].(map[string]any)["running"] == true {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if m["ha"].(map[string]any)["running"] != true {
		t.Errorf("run not shown as running: %v", m["ha"])
	}
	_, am := c.do("GET", "/api/audit?lines=100", "", nil)
	entries, _ := am["entries"].([]any)
	var got []string
	for _, e := range entries {
		got = append(got, e.(map[string]any)["action"].(string))
	}
	for _, want := range []string{"updates.app_mode", "updates.ha_settings", "updates.ha_check", "updates.ha_run"} {
		if !strings.Contains(strings.Join(got, ","), want) {
			t.Errorf("audit lacks %s: %v", want, got)
		}
	}
}

func TestAutoUpdateClosedToTenants(t *testing.T) {
	ts, s := newTenantServer(t, true)
	have := map[string]bool{}
	for _, p := range s.Routes() {
		have[p] = true
	}
	for _, p := range autoUpdatePatterns {
		if !have[p] {
			t.Errorf("route %s is not registered", p)
		}
		if _, ok := tenantRoutes[p]; ok {
			t.Errorf("%s is on the tenant allow-list", p)
		}
	}
	for _, who := range []struct{ user, pw string }{{"meier.ben", pwBen}, {"meier.anna", pwAnna}} {
		c := login(t, ts, who.user, who.pw)
		for _, p := range autoUpdatePatterns {
			m, path := pathOf(p)
			path = strings.ReplaceAll(path, "{name}", "paperless")
			body := ""
			if m == "PUT" {
				body = `{"mode":"auto"}`
			}
			r, b := c.do(m, path, body)
			if r.StatusCode != 403 || b["code"] != "denied" {
				t.Errorf("%s %s: %s -> %d %v", who.user, p, path, r.StatusCode, b)
			}
		}
	}
	// the sysadmin of the device can still use it
	adm := login(t, ts, "admin", "admin")
	if r, _ := adm.do("GET", "/api/updates/auto", ""); r.StatusCode != 200 {
		t.Errorf("sysadmin: %d", r.StatusCode)
	}
}
