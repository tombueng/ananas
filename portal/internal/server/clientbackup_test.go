package server

import (
	"strings"
	"testing"
)

func TestClientBackupAPI(t *testing.T) {
	ts, _ := newTestServer(t)
	c := &client{t: t, base: ts.URL}
	if r, _ := c.do("GET", "/api/client-backup", "", nil); r.StatusCode != 401 {
		t.Fatalf("without session: %d", r.StatusCode)
	}
	c.login("admin", "admin")
	h := map[string]string{csrfHeader: c.csrf}

	r, m := c.do("GET", "/api/client-backup", "", nil)
	if r.StatusCode != 200 || m["repo_ready"] != true || len(m["devices"].([]any)) < 4 {
		t.Fatalf("overview: %d %v", r.StatusCode, m)
	}
	if r, _ := c.do("POST", "/api/client-backup/devices", `{"name":"pc-neu"}`, nil); r.StatusCode != 403 {
		t.Fatalf("csrf: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/client-backup/devices", `{"name":"Bad Name"}`, h); r.StatusCode != 400 {
		t.Fatalf("invalid name: %d", r.StatusCode)
	}
	r, m = c.do("POST", "/api/client-backup/devices", `{"name":"pc-neu","os":"linux"}`, h)
	if r.StatusCode != 200 || len(m["password"].(string)) != 24 || r.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("create: %d %v %v", r.StatusCode, m, r.Header)
	}
	if r, _ := c.do("POST", "/api/client-backup/devices", `{"name":"pc-neu"}`, h); r.StatusCode != 409 {
		t.Fatalf("duplicate: %d", r.StatusCode)
	}
	r, m = c.do("GET", "/api/client-backup/devices/pc-neu/setup?os=windows", "", nil)
	if r.StatusCode != 200 || !strings.Contains(m["script"].(string), "pc-neu") || strings.Contains(m["script"].(string), "KOPIA_PASSWORD = '") {
		t.Fatalf("setup: %d %v", r.StatusCode, m)
	}
	if r, _ := c.do("GET", "/api/client-backup/devices/pc-neu/setup?os=amiga", "", nil); r.StatusCode != 400 {
		t.Fatalf("system: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/client-backup/devices/pc-neu/lock", `{}`, h); r.StatusCode != 200 {
		t.Fatalf("lock: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/client-backup/devices/pc-neu/password", `{}`, h); r.StatusCode != 200 {
		t.Fatalf("password: %d", r.StatusCode)
	}
	if r, _ := c.do("PUT", "/api/client-backup/retention", `{"daily":0,"weekly":8,"monthly":12}`, h); r.StatusCode != 400 {
		t.Fatalf("retention: %d", r.StatusCode)
	}
	if r, _ := c.do("PUT", "/api/client-backup/retention", `{"daily":30,"weekly":8,"monthly":12}`, h); r.StatusCode != 200 {
		t.Fatalf("retention: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/client-backup/devices/pc-neu/delete", `{"confirm":"anders"}`, h); r.StatusCode != 400 {
		t.Fatalf("delete confirm: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/client-backup/devices/pc-neu/delete", `{"confirm":"pc-neu"}`, h); r.StatusCode != 200 {
		t.Fatalf("delete: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/client-backup/server", `{"action":"x"}`, h); r.StatusCode != 400 {
		t.Fatalf("server verb: %d", r.StatusCode)
	}
}
