package server

import (
	"context"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"nasportal/internal/config"
	"nasportal/internal/mock"
)

// newTenantFilesServer: a tenant server whose demo files live in a private folder.
func newTenantFilesServer(t *testing.T) (*httptest.Server, *Server, *mock.Source, string) {
	t.Helper()
	cfg, err := config.Parse(config.Example())
	if err != nil {
		t.Fatal(err)
	}
	cfg.Tenants.Enabled = true
	src := mock.New(cfg)
	dir := t.TempDir()
	t.Cleanup(func() {
		filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				os.Chmod(p, 0o755)
			}
			return nil
		})
	})
	src.SetFilesRoot(dir)
	static := fstest.MapFS{"index.html": {Data: []byte("<!doctype html><title>x</title>")}}
	s := New(cfg, src, static, Options{Version: "test"})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	s.Run(ctx)
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return ts, s, src, dir
}

func (c *tclient) rawBody(method, path, body string) (*http.Response, []byte) {
	c.t.Helper()
	var rd *strings.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	if rd == nil {
		rd = strings.NewReader("")
	}
	h := map[string]string{csrfHeader: c.csrf, "Origin": c.base}
	if body != "" && strings.HasPrefix(body, "{") {
		h["Content-Type"] = "application/json"
	}
	return c.client.raw(method, path, rd, h)
}

func jsonOf(b []byte) map[string]any {
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	return m
}

// A tenant user sees exactly one root, the tenant folder, and can work in it.
func TestTenantFilesOnlyTheOwnFolder(t *testing.T) {
	ts, s, _, dir := newTenantFilesServer(t)
	ben := login(t, ts, "meier.ben", pwBen)

	r, b := ben.rawBody("GET", "/api/explorer/shares", "")
	m := jsonOf(b)
	list, _ := m["shares"].([]any)
	if r.StatusCode != 200 || len(list) != 1 || list[0].(map[string]any)["name"] != "mine" {
		t.Fatalf("shares: %d %s", r.StatusCode, b)
	}
	if list[0].(map[string]any)["zeitreise"] == true {
		t.Error("time travel offered to a tenant")
	}
	for _, sh := range []string{"share", "music", "volume1", "System", "home"} {
		if r, _ := ben.rawBody("GET", "/api/explorer/list?"+q("share", sh), ""); r.StatusCode != 404 {
			t.Errorf("share %q: %d (want 404)", sh, r.StatusCode)
		}
	}
	if r, b := ben.rawBody("GET", "/api/explorer/list?"+q("share", "mine"), ""); r.StatusCode != 200 || !strings.Contains(string(b), "Willkommen.txt") {
		t.Fatalf("list: %d %s", r.StatusCode, b)
	}
	if r, b := ben.rawBody("POST", "/api/explorer/folder", `{"share":"mine","path":"","name":"Bilder"}`); r.StatusCode != 200 {
		t.Fatalf("folder: %d %s", r.StatusCode, b)
	}
	if r, b := ben.rawBody("POST", "/api/explorer/upload?"+q("share", "mine", "path", "Bilder", "name", "a.txt"), "hallo"); r.StatusCode != 200 {
		t.Fatalf("upload: %d %s", r.StatusCode, b)
	}
	if _, err := os.Stat(filepath.Join(dir, "tenants", "meier", "Bilder", "a.txt")); err != nil {
		t.Errorf("file not in the tenant folder: %v", err)
	}
	if r, b := ben.rawBody("GET", "/api/explorer/file?"+q("share", "mine", "path", "Bilder/a.txt"), ""); r.StatusCode != 200 || string(b) != "hallo" {
		t.Fatalf("read: %d %q", r.StatusCode, b)
	}
	if r, b := ben.rawBody("POST", "/api/explorer/rename", `{"share":"mine","path":"Bilder/a.txt","name":"b.txt"}`); r.StatusCode != 200 {
		t.Fatalf("rename: %d %s", r.StatusCode, b)
	}
	if r, _ := ben.rawBody("POST", "/api/explorer/delete", `{"share":"mine","paths":["Bilder/b.txt"]}`); r.StatusCode != 409 {
		t.Errorf("delete without confirmation: %d", r.StatusCode)
	}
	if r, b := ben.rawBody("POST", "/api/explorer/delete", `{"share":"mine","paths":["Bilder/b.txt"],"permanent":true}`); r.StatusCode != 200 {
		t.Fatalf("delete: %d %s", r.StatusCode, b)
	}
	// ".." and absolute paths never leave the folder
	for _, p := range []string{"..", "../..", "/etc", "Bilder/../../x"} {
		if r, _ := ben.rawBody("GET", "/api/explorer/list?"+q("share", "mine", "path", p), ""); r.StatusCode != 400 {
			t.Errorf("path %q: %d (want 400)", p, r.StatusCode)
		}
	}
	outside := filepath.Join(dir, "secret.txt")
	os.WriteFile(outside, []byte("geheim"), 0o644)
	if err := os.Symlink(outside, filepath.Join(dir, "tenants", "meier", "flucht")); err != nil {
		t.Fatal(err)
	}
	if r, b := ben.rawBody("GET", "/api/explorer/file?"+q("share", "mine", "path", "flucht"), ""); r.StatusCode == 200 || strings.Contains(string(b), "geheim") {
		t.Errorf("symbolic link escape: %d %q", r.StatusCode, b)
	}
	entries, _ := s.src.AuditTail(context.Background(), 100)
	found := false
	for _, e := range entries {
		if strings.HasPrefix(e.Action, "file.") && e.User == "meier.ben" && e.Tenant == "meier" {
			found = true
		}
	}
	if !found {
		t.Error("file actions are not audited with the tenant")
	}
}

// Another tenant sees its own (empty) folder, never the files of meier.
func TestTenantFilesIsolationBetweenTenants(t *testing.T) {
	ts, s, _, dir := newTenantFilesServer(t)
	user, pw := addTenantAdmin(t, s)
	ben := login(t, ts, "meier.ben", pwBen)
	if r, b := ben.rawBody("POST", "/api/explorer/folder", `{"share":"mine","path":"","name":"nur-meier"}`); r.StatusCode != 200 {
		t.Fatalf("folder: %d %s", r.StatusCode, b)
	}
	hans := login(t, ts, user, pw)
	r, b := hans.rawBody("GET", "/api/explorer/list?"+q("share", "mine"), "")
	if r.StatusCode != 200 || strings.Contains(string(b), "nur-meier") {
		t.Fatalf("werkstatt sees: %d %s", r.StatusCode, b)
	}
	// the tenant is never taken from the request
	for _, p := range []string{"/api/explorer/list?" + q("share", "meier"), "/api/explorer/list?" + q("share", "mine", "path", "../meier")} {
		if r, _ := hans.rawBody("GET", p, ""); r.StatusCode == 200 {
			t.Errorf("%s: %d", p, r.StatusCode)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "tenants", "werkstatt")); err != nil {
		t.Errorf("werkstatt folder: %v", err)
	}
}

// Without the permission "files" the explorer stays closed, also for a sysadmin acting in the tenant.
func TestTenantFilesNeedThePermission(t *testing.T) {
	ts, _, _, _ := newTenantFilesServer(t)
	anna := login(t, ts, "meier.anna", pwAnna)
	if r, b := anna.do("POST", "/api/tenant/users", `{"name":"cara","password":"lang-genug-123","role":"user","permissions":["users"]}`); r.StatusCode != 200 {
		t.Fatalf("create: %d %v", r.StatusCode, b)
	}
	cara := login(t, ts, "meier.cara", "lang-genug-123")
	for _, p := range explorerTenantPatterns {
		m, path := pathOf(p)
		if r, _ := cara.do(m, path, ""); r.StatusCode != 403 {
			t.Errorf("cara %s: %d (want 403)", p, r.StatusCode)
		}
	}
	if r, _ := anna.do("PATCH", "/api/tenant/users/ben", `{"permissions":["hosting"]}`); r.StatusCode != 200 {
		t.Fatalf("patch: %d", r.StatusCode)
	}
	ben := login(t, ts, "meier.ben", pwBen)
	if r, _ := ben.do("GET", "/api/explorer/shares", ""); r.StatusCode != 403 {
		t.Errorf("ben without files: %d", r.StatusCode)
	}
	adm := login(t, ts, "admin", "admin")
	if r, _ := adm.do("POST", "/api/tenants/meier/enter", ""); r.StatusCode != 200 {
		t.Fatal("enter")
	}
	for _, p := range explorerTenantPatterns {
		m, path := pathOf(p)
		if r, _ := adm.do(m, path, ""); r.StatusCode != 403 {
			t.Errorf("acting admin %s: %d (want 403)", p, r.StatusCode)
		}
	}
	if r, _ := adm.do("GET", "/api/tenant/usage", ""); r.StatusCode != 200 {
		t.Errorf("acting admin usage: %d", r.StatusCode)
	}
}

// The device administrator keeps the explorer (shares and places, no tenant root).
func TestTenantFilesDeviceAdminUnchanged(t *testing.T) {
	ts, _, _, _ := newTenantFilesServer(t)
	adm := login(t, ts, "admin", "admin")
	_, b := adm.rawBody("GET", "/api/explorer/shares", "")
	if !strings.Contains(string(b), `"name":"share"`) || strings.Contains(string(b), `"name":"mine"`) {
		t.Fatalf("admin shares: %s", b)
	}
}

func TestTenantUsageAndQuotaPlan(t *testing.T) {
	ts, s, _, _ := newTenantFilesServer(t)
	anna := login(t, ts, "meier.anna", pwAnna)
	ben := login(t, ts, "meier.ben", pwBen)
	adm := login(t, ts, "admin", "admin")

	for _, c := range []*tclient{anna, ben} {
		r, m := c.do("GET", "/api/tenant/usage", "")
		q, _ := m["quota"].(map[string]any)
		if r.StatusCode != 200 || q["disk_gb"] != float64(50) || q["enforced"] != false || q["state"] != "unavailable" || q["reason"] != "quota_disabled" || m["tenant"] != "meier" {
			t.Fatalf("usage with quotas off: %d %v", r.StatusCode, m)
		}
	}
	r, plan := adm.do("GET", "/api/tenants/quotas", "")
	if r.StatusCode != 200 || plan["available"] != true || plan["enabled"] != false || plan["mount"] != "/volume1" ||
		plan["enable_command"] != "btrfs quota enable -- /volume1" || plan["disable_command"] != "btrfs quota disable -- /volume1" ||
		plan["limits_wanted"] != float64(1) || plan["limits_not_enforced"] != float64(1) {
		t.Fatalf("plan: %d %v", r.StatusCode, plan)
	}
	if r, _ := adm.do("POST", "/api/tenants/quotas/enable", `{}`); r.StatusCode != 400 {
		t.Errorf("enable without confirmation: %d", r.StatusCode)
	}
	_, plan = adm.do("GET", "/api/tenants/quotas", "")
	if plan["enabled"] != false {
		t.Fatal("enabled without confirmation")
	}
	if r, m := adm.do("POST", "/api/tenants/quotas/enable", `{"confirm":true}`); r.StatusCode != 200 {
		t.Fatalf("enable: %d %v", r.StatusCode, m)
	}
	r, m := ben.do("GET", "/api/tenant/usage", "")
	q, _ := m["quota"].(map[string]any)
	if r.StatusCode != 200 || q["enforced"] != true || q["limit"] != float64(50<<30) || q["state"] != "warn" || q["used"] != float64(46<<30) || q["used_known"] != true {
		t.Fatalf("usage with quotas on: %v", m)
	}
	if strings.Contains(string(mustJSON(m)), "werkstatt") {
		t.Errorf("foreign tenant in the usage: %v", m)
	}
	s.forgetQuotas()
	if r, _ := adm.do("POST", "/api/tenants/quotas/disable", `{}`); r.StatusCode != 400 {
		t.Errorf("disable without confirmation: %d", r.StatusCode)
	}
	if r, m := adm.do("POST", "/api/tenants/quotas/disable", `{"confirm":true}`); r.StatusCode != 200 {
		t.Fatalf("disable: %d %v", r.StatusCode, m)
	}
	_, m = ben.do("GET", "/api/tenant/usage", "")
	if q, _ := m["quota"].(map[string]any); q["enforced"] != false {
		t.Errorf("still enforced after disable: %v", m)
	}
	entries, _ := s.src.AuditTail(context.Background(), 200)
	seen := map[string]bool{}
	for _, e := range entries {
		seen[e.Action] = true
	}
	if !seen["quota.enable"] || !seen["quota.disable"] {
		t.Errorf("audit: %v", seen)
	}
	for _, p := range []string{"GET /api/tenants/quotas", "POST /api/tenants/quotas/enable", "POST /api/tenants/quotas/disable", "POST /api/tenants/quotas/sync",
		"GET /api/quotas", "POST /api/quotas/enable", "POST /api/quotas/disable"} {
		mm, path := pathOf(p)
		for name, c := range map[string]*tclient{"anna": anna, "ben": ben} {
			if r, _ := c.do(mm, path, `{"confirm":true}`); r.StatusCode != 403 && r.StatusCode != 404 {
				t.Errorf("%s %s: %d", name, p, r.StatusCode)
			}
		}
	}
	adm.do("POST", "/api/tenants/meier/enter", "")
	for _, p := range []string{"GET /api/tenants/quotas", "POST /api/tenants/quotas/enable"} {
		mm, path := pathOf(p)
		if r, _ := adm.do(mm, path, `{"confirm":true}`); r.StatusCode != 403 {
			t.Errorf("acting admin %s: %d", p, r.StatusCode)
		}
	}
}

func mustJSON(v any) []byte { b, _ := json.Marshal(v); return b }

func TestTenantActivity(t *testing.T) {
	ts, s, _, _ := newTenantFilesServer(t)
	user, pw := addTenantAdmin(t, s)
	anna := login(t, ts, "meier.anna", pwAnna)
	ben := login(t, ts, "meier.ben", pwBen)
	hans := login(t, ts, user, pw)
	adm := login(t, ts, "admin", "admin")

	anna.do("POST", "/api/tenant/users", `{"name":"dora","password":"lang-genug-123","role":"user"}`)
	hans.do("POST", "/api/tenant/users", `{"name":"emil","password":"lang-genug-123","role":"user"}`)
	ben.rawBody("POST", "/api/explorer/folder", `{"share":"mine","path":"","name":"X"}`)
	adm.do("POST", "/api/tenants/meier/enter", "")
	adm.do("POST", "/api/tenant/users/dora/password", `{"password":"anderes-passwort-9"}`)
	adm.do("POST", "/api/tenant/leave", "")

	r, m := anna.do("GET", "/api/tenant/activity", "")
	if r.StatusCode != 200 {
		t.Fatalf("activity: %d %v", r.StatusCode, m)
	}
	body := string(mustJSON(m))
	if strings.Contains(body, "emil") || strings.Contains(body, "werkstatt") {
		t.Errorf("another tenant in the view: %s", body)
	}
	if strings.Contains(body, `"user":"admin"`) || strings.Contains(body, "lang-genug") || strings.Contains(body, "anderes-passwort") {
		t.Errorf("device administrator name or a password in the view: %s", body)
	}
	kinds := map[string]bool{}
	hasDevice := false
	for _, x := range m["entries"].([]any) {
		e := x.(map[string]any)
		kinds[e["kind"].(string)] = true
		if e["device"] == true {
			hasDevice = true
			if e["user"] != "" {
				t.Errorf("name of the acting administrator shown: %v", e)
			}
		}
	}
	if !kinds["users"] || !kinds["files"] || !kinds["access"] || !hasDevice {
		t.Errorf("kinds %v device=%v: %s", kinds, hasDevice, body)
	}
	_, m = anna.do("GET", "/api/tenant/activity?kind=files", "")
	for _, x := range m["entries"].([]any) {
		if x.(map[string]any)["kind"] != "files" {
			t.Errorf("kind filter: %v", x)
		}
	}
	if len(m["entries"].([]any)) == 0 {
		t.Error("no file entries")
	}
	_, m = anna.do("GET", "/api/tenant/activity?user=meier.anna", "")
	for _, x := range m["entries"].([]any) {
		if x.(map[string]any)["user"] != "meier.anna" {
			t.Errorf("user filter: %v", x)
		}
	}
	_, m = anna.do("GET", "/api/tenant/activity?from=2999-01-01", "")
	if len(m["entries"].([]any)) != 0 {
		t.Errorf("time filter: %v", m)
	}
	_, m = anna.do("GET", "/api/tenant/activity?tenant=werkstatt", "")
	if m["tenant"] != "meier" || strings.Contains(string(mustJSON(m)), "emil") {
		t.Errorf("tenant from the request: %v", m)
	}
	if r, _ := ben.do("GET", "/api/tenant/activity", ""); r.StatusCode != 403 {
		t.Errorf("ben: %d", r.StatusCode)
	}
	_, m = adm.do("GET", "/api/tenant/activity", "")
	body = string(mustJSON(m))
	if !strings.Contains(body, "emil") || !strings.Contains(body, "dora") {
		t.Errorf("sysadmin view: %s", body)
	}
	_, m = adm.do("GET", "/api/tenant/activity?tenant=werkstatt", "")
	if strings.Contains(string(mustJSON(m)), "dora") || !strings.Contains(string(mustJSON(m)), "emil") {
		t.Errorf("sysadmin view of one tenant: %v", m)
	}
	adm.do("POST", "/api/tenants/werkstatt/enter", "")
	_, m = adm.do("GET", "/api/tenant/activity?tenant=meier", "")
	if m["tenant"] != "werkstatt" || strings.Contains(string(mustJSON(m)), "dora") {
		t.Errorf("acting view: %v", m)
	}
}

// Tenants off: no tenant routes answer.
func TestTenantPhase2OffChangesNothing(t *testing.T) {
	ts, _ := newTenantServer(t, false)
	adm := login(t, ts, "admin", "admin")
	for _, p := range []string{"GET /api/tenant/usage", "GET /api/tenant/activity", "GET /api/tenants/quotas"} {
		m, path := pathOf(p)
		if r, _ := adm.do(m, path, ""); r.StatusCode != 404 && r.StatusCode != 400 && r.StatusCode != 403 {
			t.Errorf("%s: %d", p, r.StatusCode)
		}
	}
	if r, _ := adm.do("POST", "/api/tenants/quotas/enable", `{"confirm":true}`); r.StatusCode != 404 {
		t.Errorf("enable with tenants off: %d", r.StatusCode)
	}
}

// A lost phone: the tenant admin removes the second factor of one of the own users.
func TestTenantAdminResetsSecondFactor(t *testing.T) {
	ts, s, _, _ := newTenantFilesServer(t)
	user, pw := addTenantAdmin(t, s)
	anna := login(t, ts, "meier.anna", pwAnna)
	ben := login(t, ts, "meier.ben", pwBen)
	setupTOTP(t, ben.client, ben.h)
	if _, m := ben.do("GET", "/api/account/totp", ""); m["enabled"] != true {
		t.Fatalf("totp of ben: %v", m)
	}
	_, m := anna.do("GET", "/api/tenant/users", "")
	for _, x := range m["users"].([]any) {
		u := x.(map[string]any)
		if (u["user"] == "meier.ben") != (u["second_factor"] == true) {
			t.Errorf("second_factor flag: %v", u)
		}
	}
	if r, _ := ben.do("POST", "/api/tenant/users/anna/second-factor/reset", ""); r.StatusCode != 403 {
		t.Errorf("ben resets anna: %d", r.StatusCode)
	}
	if r, _ := anna.do("POST", "/api/tenant/users/anna/second-factor/reset", ""); r.StatusCode != 403 {
		t.Errorf("anna resets herself: %d", r.StatusCode)
	}
	if r, _ := anna.do("POST", "/api/tenant/users/"+strings.TrimPrefix(user, "werkstatt.")+"/second-factor/reset", ""); r.StatusCode != 404 {
		t.Errorf("anna resets a user of another tenant: %d", r.StatusCode)
	}
	hans := login(t, ts, user, pw)
	setupTOTP(t, hans.client, hans.h)
	if r, _ := anna.do("POST", "/api/tenant/users/hans/second-factor/reset", ""); r.StatusCode != 404 {
		t.Errorf("hans is no user of meier: %d", r.StatusCode)
	}
	if _, m := hans.do("GET", "/api/account/totp", ""); m["enabled"] != true {
		t.Error("the other tenant's second factor changed")
	}
	if r, m := anna.do("POST", "/api/tenant/users/ben/second-factor/reset", ""); r.StatusCode != 200 {
		t.Fatalf("reset: %d %v", r.StatusCode, m)
	}
	if r, _ := ben.do("GET", "/api/session", ""); r.StatusCode != 401 {
		t.Errorf("session of ben after the reset: %d", r.StatusCode)
	}
	again := &client{t: t, base: ts.URL}
	if r, m := again.login("meier.ben", pwBen); r.StatusCode != 200 || m["totp_required"] == true {
		t.Errorf("login after the reset: %d %v", r.StatusCode, m)
	}
	_, m = anna.do("GET", "/api/tenant/activity?kind=users", "")
	found := false
	for _, x := range m["entries"].([]any) {
		if x.(map[string]any)["action"] == "user.mfa_reset" {
			found = true
		}
	}
	if !found {
		t.Errorf("reset not in the activity: %v", m)
	}
}

// Apps for tenants: only the short allow-list, nothing of the device.
func TestTenantAppsAllowList(t *testing.T) {
	ts, _, _, _ := newTenantFilesServer(t)
	anna := login(t, ts, "meier.anna", pwAnna)
	ben := login(t, ts, "meier.ben", pwBen)
	r, m := anna.do("GET", "/api/tenant/apps", "")
	if r.StatusCode != 200 || m["install_available"] != false || m["tenant"] != "meier" {
		t.Fatalf("apps: %d %v", r.StatusCode, m)
	}
	var ids []string
	for _, x := range m["apps"].([]any) {
		a := x.(map[string]any)
		ids = append(ids, a["id"].(string))
		if a["installable"] != false || a["status"] != "available" {
			t.Errorf("%v", a)
		}
		for _, k := range []string{"dir", "installed", "ports", "conflicts", "image", "env", "folders"} {
			if _, has := a[k]; has {
				t.Errorf("device field %q in the tenant view of %v", k, a["id"])
			}
		}
	}
	if strings.Join(ids, " ") != "bytestash cyberchef drawio memos privatebin trilium" {
		t.Errorf("apps: %v", ids)
	}
	if lim, _ := m["limits"].(map[string]any); lim["apps"] != float64(4) || lim["ram_mb"] != float64(2048) {
		t.Errorf("limits: %v", m["limits"])
	}
	if r, _ := ben.do("GET", "/api/tenant/apps", ""); r.StatusCode != 403 {
		t.Errorf("ben: %d", r.StatusCode)
	}
	for _, p := range []string{"POST /api/catalog/install", "GET /api/catalog", "POST /api/catalog/{id}/remove"} {
		mm, path := pathOf(p)
		if r, _ := anna.do(mm, path, `{}`); r.StatusCode != 403 && r.StatusCode != 404 {
			t.Errorf("anna %s: %d", p, r.StatusCode)
		}
	}
}
