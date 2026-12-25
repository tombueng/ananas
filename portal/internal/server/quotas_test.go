package server

import "testing"

func TestQuotaAPI(t *testing.T) {
	ts, _ := newTestServer(t)
	c := &client{t: t, base: ts.URL}
	if r, _ := c.do("GET", "/api/quotas", "", nil); r.StatusCode != 401 {
		t.Fatalf("without session: %d", r.StatusCode)
	}
	c.login("admin", "admin")
	h := map[string]string{csrfHeader: c.csrf}

	r, m := c.do("GET", "/api/quotas", "", nil)
	if r.StatusCode != 200 || m["available"] != true {
		t.Fatalf("list: %d %v", r.StatusCode, m)
	}
	if mt := m["mounts"].([]any)[0].(map[string]any); mt["enabled"] != false {
		t.Fatalf("quotas on by default: %v", mt)
	}
	if r, _ := c.do("POST", "/api/quotas/limit", `{"id":"share:photo","size":"900 GB"}`, h); r.StatusCode != 409 {
		t.Fatalf("limit while off: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/quotas/enable", `{"mount":"/volume1"}`, nil); r.StatusCode != 403 {
		t.Fatalf("csrf: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/quotas/enable", `{"mount":"/volume1"}`, h); r.StatusCode != 400 {
		t.Fatalf("enable without confirm: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/quotas/enable", `{"mount":"/volume1","confirm":true}`, h); r.StatusCode != 200 {
		t.Fatalf("enable: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/quotas/limit", `{"id":"share:docker","size":"10 GB"}`, h); r.StatusCode != 400 {
		t.Fatalf("not a subvolume: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/quotas/limit", `{"id":"share:photo","size":"ten"}`, h); r.StatusCode != 400 {
		t.Fatalf("bad size: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/quotas/limit", `{"id":"share:nope","size":"10 GB"}`, h); r.StatusCode != 404 {
		t.Fatalf("unknown: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/quotas/limit", `{"id":"share:music","size":"1 TB","warn_percent":80}`, h); r.StatusCode != 200 {
		t.Fatalf("limit: %d", r.StatusCode)
	}
	_, m = c.do("GET", "/api/quotas", "", nil)
	found := false
	for _, x := range m["targets"].([]any) {
		tg := x.(map[string]any)
		if tg["id"] == "share:music" {
			found = true
			if tg["limit"] != float64(1<<40) || tg["warn_percent"] != float64(80) || tg["state"] != "ok" {
				t.Fatalf("music: %v", tg)
			}
		}
	}
	if !found {
		t.Fatal("music missing")
	}
	if r, _ := c.do("POST", "/api/quotas/unlimit", `{"id":"share:music"}`, h); r.StatusCode != 200 {
		t.Fatalf("unlimit: %d", r.StatusCode)
	}
}
