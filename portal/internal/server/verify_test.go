package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"nasportal/internal/config"
	"nasportal/internal/mock"
)

func TestVerify(t *testing.T) {
	cfg, _ := config.Parse(config.Example())
	s := New(cfg, mock.New(cfg), nil, Options{})
	h := s.Handler()
	admin := s.sessions.Create("admin", []string{"users", "administrators"})
	noAdmin := s.sessions.Create("gast", []string{"users"})
	check := func(cookie, query string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "/api/auth/verify"+query, nil)
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: cookieName, Value: cookie})
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	rec := check(admin.Token, "")
	if rec.Code != 204 || rec.Header().Get("X-Remote-User") != "admin" || rec.Header().Get("X-Remote-Groups") != "users,administrators" {
		t.Fatalf("valid: %d %v", rec.Code, rec.Header())
	}
	if rec := check(admin.Token, "?gruppe=administrators"); rec.Code != 204 {
		t.Fatalf("group member: %d", rec.Code)
	}
	if rec := check(admin.Token, "?gruppe=docker"); rec.Code != 403 {
		t.Fatalf("wrong group: %d", rec.Code)
	}
	for name, c := range map[string]string{"none": "", "unknown": "abc", "not admin": noAdmin.Token} {
		if rec := check(c, ""); rec.Code != 401 || rec.Body.Len() != 0 {
			t.Fatalf("%s: %d %q", name, rec.Code, rec.Body.String())
		}
	}
	s2 := New(cfg, mock.New(cfg), nil, Options{})
	sess := s2.sessions.Create("alice", []string{"administrators"})
	s2.sessions.Expire(sess.Token, time.Now().Add(-time.Second))
	req := httptest.NewRequest("GET", "/api/auth/verify", nil)
	req.AddCookie(&http.Cookie{Name: cookieName, Value: sess.Token})
	rec2 := httptest.NewRecorder()
	s2.Handler().ServeHTTP(rec2, req)
	if rec2.Code != 401 {
		t.Fatalf("expired: %d", rec2.Code)
	}
	// 401s must not lock anybody out
	if ok, _ := s2.ipLimit.Allow("ip:192.0.2.1"); !ok {
		t.Fatal("limiter touched")
	}
}

func TestSafeTarget(t *testing.T) {
	ok := map[string]string{
		"https://nas1:5003/":              "nas1:5001",
		"https://NAS1:5003/files?x=1":     "nas1:5001",
		"https://192.168.1.52:5003/":      "192.168.1.52:5001",
		"https://[fd00::52]:5003/":        "[fd00::52]:5001",
		"https://nas1.local/filebrowser/": "nas1.local",
	}
	for target, host := range ok {
		if _, good := SafeTarget(target, host); !good {
			t.Errorf("%s on %s rejected", target, host)
		}
	}
	bad := map[string]string{
		"http://nas1:5003/":            "nas1:5001",
		"https://evil.example/":        "nas1:5001",
		"https://nas1.evil.example/":   "nas1:5001",
		"https://user@nas1:5003/":      "nas1:5001",
		"//nas1:5003/":                 "nas1:5001",
		"/relative":                    "nas1:5001",
		"javascript:alert(1)":          "nas1:5001",
		"https://nas1\\@evil.example/": "nas1:5001",
		"":                             "nas1:5001",
	}
	for target, host := range bad {
		if _, good := SafeTarget(target, host); good {
			t.Errorf("%q accepted", target)
		}
	}
}
