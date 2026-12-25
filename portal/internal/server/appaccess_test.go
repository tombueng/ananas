package server

import "testing"

func TestAppAccessMatrix(t *testing.T) {
	ts, _ := newLoginServer(t)
	c := &client{t: t, base: ts.URL}
	if r, _ := c.do("GET", "/api/app-access", "", nil); r.StatusCode != 401 {
		t.Fatalf("anonymous: %d", r.StatusCode)
	}
	c.login("admin", "admin")
	r, m := c.do("GET", "/api/app-access", "", nil)
	if r.StatusCode != 200 {
		t.Fatalf("status %d %v", r.StatusCode, m)
	}
	apps, _ := m["apps"].([]any)
	users, _ := m["users"].([]any)
	if len(apps) == 0 || len(users) == 0 {
		t.Fatalf("empty matrix: %v", m)
	}
	u := users[0].(map[string]any)
	if _, ok := u["allowed"].(map[string]any); !ok {
		t.Fatalf("user row without allowed map: %v", u)
	}
}
