package server

import "testing"

func TestProtectionAPI(t *testing.T) {
	ts, _ := newTestServer(t)
	c := &client{t: t, base: ts.URL}
	if r, _ := c.do("GET", "/api/protection", "", nil); r.StatusCode != 401 {
		t.Fatalf("without session: %d", r.StatusCode)
	}
	c.login("admin", "admin")
	r, m := c.do("GET", "/api/protection", "", nil)
	if r.StatusCode != 200 {
		t.Fatalf("overview: %d %v", r.StatusCode, m)
	}
	for _, k := range []string{"time", "state", "summary", "targets", "items", "retention"} {
		if _, ok := m[k]; !ok {
			t.Errorf("field %s missing: %v", k, m)
		}
	}
	items := m["items"].([]any)
	if len(items) == 0 {
		t.Fatalf("the demo source has data: %v", m)
	}
	kinds := map[string]bool{}
	nt := len(m["targets"].([]any))
	for _, x := range items {
		it := x.(map[string]any)
		kinds[it["kind"].(string)] = true
		if len(it["targets"].([]any)) != nt {
			t.Errorf("%v: one entry per target expected", it["id"])
		}
	}
	for _, k := range []string{"share", "config"} {
		if !kinds[k] {
			t.Errorf("kind %s missing: %v", k, kinds)
		}
	}
	if len(m["retention"].([]any)) == 0 {
		t.Errorf("retention rules missing")
	}
}
