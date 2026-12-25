package server

import "testing"

func TestAppProgressAPI(t *testing.T) {
	ts, _ := newTestServer(t)
	c := &client{t: t, base: ts.URL}
	if r, _ := c.do("GET", "/api/app-progress", "", nil); r.StatusCode != 401 {
		t.Fatalf("without session: %d", r.StatusCode)
	}
	c.login("admin", "admin")
	r, m := c.do("GET", "/api/app-progress", "", nil)
	if r.StatusCode != 200 {
		t.Fatalf("%d %v", r.StatusCode, m)
	}
	apps, _ := m["apps"].([]any)
	if len(apps) != 1 || apps[0].(map[string]any)["app"] != "immich" || len(apps[0].(map[string]any)["counters"].([]any)) != 4 {
		t.Fatalf("%v", m)
	}
}
