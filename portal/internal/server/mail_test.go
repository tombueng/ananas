package server

import (
	"context"
	"net/http/httptest"
	"net/url"
	"testing"
	"testing/fstest"

	"nasportal/internal/config"
	"nasportal/internal/mock"
)

func newMailServer(t *testing.T) *httptest.Server {
	t.Helper()
	cfg, err := config.Parse(config.Example())
	if err != nil {
		t.Fatal(err)
	}
	cfg.Tenants.Enabled = true
	static := fstest.MapFS{"index.html": {Data: []byte("<!doctype html><title>x</title>")}}
	s := New(cfg, mock.New(cfg), static, Options{Version: "test"})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	s.Run(ctx)
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return ts
}

func TestMailCheckAPI(t *testing.T) {
	ts := newMailServer(t)
	anon := &client{t: t, base: ts.URL}
	if r, _ := anon.do("GET", "/api/mail/check?domain=example.org", "", nil); r.StatusCode != 401 {
		t.Fatalf("without session: %d", r.StatusCode)
	}
	adm := login(t, ts, "admin", "admin")
	r, m := adm.do("GET", "/api/mail/check?domain=Example.org", "")
	if r.StatusCode != 200 || m["domain"] != "example.org" || m["host"] != "mail.example.org" {
		t.Fatalf("check: %d %v", r.StatusCode, m)
	}
	v := m["verdict"].(map[string]any)
	if v["send_direct"] != "not_recommended" || v["relay"] != "recommended" || len(m["findings"].([]any)) < 10 || len(m["records"].([]any)) != 5 {
		t.Fatalf("home scenario: %v", v)
	}
	if _, m = adm.do("GET", "/api/mail/check?domain=ready.example.org&selector=default", ""); m["verdict"].(map[string]any)["send_direct"] != "possible" {
		t.Errorf("ready: %v", m["verdict"])
	}
	for _, bad := range []string{"", "localhost", "192.168.1.1", "nas.local", "a b.example.org", "example.org/../x", "x@example.org"} {
		if r, _ := adm.do("GET", "/api/mail/check?domain="+url.QueryEscape(bad), ""); r.StatusCode != 400 {
			t.Errorf("domain %q: %d", bad, r.StatusCode)
		}
	}
	if r, _ := adm.do("GET", "/api/mail/check?domain=example.org&selector=a_b", ""); r.StatusCode != 400 {
		t.Errorf("selector: %d", r.StatusCode)
	}
}

func TestMailCheckNotForTenants(t *testing.T) {
	ts := newMailServer(t)
	anna := login(t, ts, "meier.anna", pwAnna)
	if r, _ := anna.do("GET", "/api/mail/check?domain=example.org", ""); r.StatusCode != 403 {
		t.Errorf("tenant administrator: %d", r.StatusCode)
	}
	adm := login(t, ts, "admin", "admin")
	if r, _ := adm.do("POST", "/api/tenants/meier/enter", ""); r.StatusCode != 200 {
		t.Fatal("enter")
	}
	if r, _ := adm.do("GET", "/api/mail/check?domain=example.org", ""); r.StatusCode != 403 {
		t.Errorf("acting in a tenant: %d", r.StatusCode)
	}
}
