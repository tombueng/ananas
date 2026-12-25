package server

import (
	"context"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"nasportal/internal/config"
	"nasportal/internal/mock"
)

func newMemoryServer(t *testing.T, memoryOn bool) *httptest.Server {
	t.Helper()
	cfg, err := config.Parse(config.Example())
	if err != nil {
		t.Fatal(err)
	}
	cfg.Tenants.Enabled = true
	cfg.Memory.Enabled = memoryOn
	static := fstest.MapFS{"index.html": {Data: []byte("<!doctype html><title>x</title>")}}
	s := New(cfg, mock.New(cfg), static, Options{Version: "test"})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	s.Run(ctx)
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return ts
}

func TestMemoryAPI(t *testing.T) {
	ts := newMemoryServer(t, true)
	anon := &client{t: t, base: ts.URL}
	if r, _ := anon.do("GET", "/api/memory", "", nil); r.StatusCode != 401 {
		t.Fatalf("without session: %d", r.StatusCode)
	}
	adm := login(t, ts, "admin", "admin")
	r, m := adm.do("GET", "/api/memory", "")
	if r.StatusCode != 200 || m["enabled"] != true || len(m["sysctl"].([]any)) != 7 || m["zram"].(map[string]any)["active"] != true {
		t.Fatalf("status: %d %v", r.StatusCode, m)
	}
	if _, meta := adm.do("GET", "/api/meta", ""); meta["capabilities"].(map[string]any)["memory"] != true {
		t.Errorf("meta: %v", meta["capabilities"])
	}
	r, m = adm.do("POST", "/api/memory/plan", `{"sysctl":{"vm.swappiness":999}}`)
	if r.StatusCode != 200 || m["ok"] != false || len(m["blockers"].([]any)) != 1 {
		t.Fatalf("plan refused: %d %v", r.StatusCode, m)
	}
	r, m = adm.do("POST", "/api/memory/plan", `{"sysctl":{"vm.swappiness":20}}`)
	if r.StatusCode != 200 || m["ok"] != true || m["confirm"] != "vm.swappiness=20" {
		t.Fatalf("plan: %d %v", r.StatusCode, m)
	}
	if r, _ := adm.do("POST", "/api/memory/apply", `{"request":{"sysctl":{"vm.swappiness":20}},"confirm":"nope"}`); r.StatusCode != 400 {
		t.Fatalf("apply wrong confirmation: %d", r.StatusCode)
	}
	if r, _ := adm.do("POST", "/api/memory/revert", `{"confirm":"x"}`); r.StatusCode != 404 {
		t.Fatalf("revert without change: %d", r.StatusCode)
	}
	r, m = adm.do("POST", "/api/memory/apply", `{"request":{"sysctl":{"vm.swappiness":20}},"confirm":"vm.swappiness=20"}`)
	if r.StatusCode != 200 || m["job"] == "" || m["job"] == nil {
		t.Fatalf("apply: %d %v", r.StatusCode, m)
	}
	if r, _ := adm.client.do("POST", "/api/memory/plan", `{}`, nil); r.StatusCode != 403 {
		t.Errorf("without CSRF header: %d", r.StatusCode)
	}
}

func TestMemoryOffAndTenants(t *testing.T) {
	ts := newMemoryServer(t, false)
	adm := login(t, ts, "admin", "admin")
	r, m := adm.do("GET", "/api/memory", "")
	if r.StatusCode != 200 || m["enabled"] != false {
		t.Fatalf("off status: %d %v", r.StatusCode, m)
	}
	if _, meta := adm.do("GET", "/api/meta", ""); meta["capabilities"].(map[string]any)["memory"] != false {
		t.Errorf("meta: %v", meta["capabilities"])
	}
	for _, p := range [][3]string{{"POST", "/api/memory/plan", `{"sysctl":{"vm.swappiness":20}}`}, {"POST", "/api/memory/apply", `{"request":{},"confirm":"x"}`}, {"POST", "/api/memory/revert", `{"confirm":"x"}`}} {
		if r, _ := adm.do(p[0], p[1], p[2]); r.StatusCode != 503 {
			t.Errorf("%s %s while off: %d", p[0], p[1], r.StatusCode)
		}
	}
	// tenant members never reach the page, even a tenant administrator; neither does a sysadmin acting in a tenant
	anna := login(t, ts, "meier.anna", pwAnna)
	for _, p := range [][2]string{{"GET", "/api/memory"}, {"POST", "/api/memory/plan"}, {"POST", "/api/memory/apply"}, {"POST", "/api/memory/revert"}} {
		if r, _ := anna.do(p[0], p[1], "{}"); r.StatusCode != 403 {
			t.Errorf("tenant admin %s %s: %d", p[0], p[1], r.StatusCode)
		}
	}
	if r, _ := adm.do("POST", "/api/tenants/meier/enter", ""); r.StatusCode != 200 {
		t.Fatal("enter")
	}
	if r, _ := adm.do("GET", "/api/memory", ""); r.StatusCode != 403 {
		t.Errorf("acting in a tenant: %d", r.StatusCode)
	}
}
