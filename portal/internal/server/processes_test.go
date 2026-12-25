package server

import (
	"testing"
)

func TestProcessesAPI(t *testing.T) {
	ts, _ := newTestServer(t)
	c := &client{t: t, base: ts.URL}
	c.login("admin", "admin")
	h := map[string]string{csrfHeader: c.csrf, "Origin": ts.URL}
	r, m := c.do("GET", "/api/processes?gen=0&lang=en", "", nil)
	if r.StatusCode != 200 || m["sys"] == nil || m["p"] == nil || m["new"] == nil || m["groups"] == nil {
		t.Fatalf("list: %d %v", r.StatusCode, m)
	}
	gen := m["gen"].(float64)
	_, m2 := c.do("GET", "/api/processes?gen="+itoa(int(gen)), "", nil)
	if m2["new"] != nil {
		t.Fatalf("incremental answer carries news: %v", m2["new"])
	}
	if r, d := c.do("GET", "/api/processes/2210", "", nil); r.StatusCode != 200 || d["files"] == nil {
		t.Fatalf("detail: %d %v", r.StatusCode, d)
	}
	if r, _ := c.do("GET", "/api/processes/999999", "", nil); r.StatusCode != 404 {
		t.Fatalf("detail unknown: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/processes/unit", `{"unit":"cron.service","action":"restart"}`, h); r.StatusCode != 204 {
		t.Fatalf("restart: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/processes/unit", `{"unit":"sshd.service","action":"stop"}`, h); r.StatusCode != 403 {
		t.Fatalf("critical without extra confirmation: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/processes/unit", `{"unit":"sshd.service","action":"restart","extra":true}`, h); r.StatusCode != 204 {
		t.Fatalf("critical with confirmation: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/processes/unit", `{"unit":"nasportal-helper.service","action":"stop","extra":true}`, h); r.StatusCode != 403 {
		t.Fatalf("helper: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/processes/unit", `{"unit":"x; rm -rf /.service","action":"stop"}`, h); r.StatusCode != 400 {
		t.Fatalf("bad name: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/processes/812345/nice", `{"name":"immich","nice":10}`, h); r.StatusCode != 204 {
		t.Fatalf("nice: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/processes/812345/nice", `{"name":"immich","nice":-20}`, h); r.StatusCode != 400 {
		t.Fatalf("nice range: %d", r.StatusCode)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	s := ""
	for ; n > 0; n /= 10 {
		s = string(rune('0'+n%10)) + s
	}
	return s
}
