package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"nasportal/internal/assistants"
	"nasportal/internal/auth"
	"nasportal/internal/config"
	"nasportal/internal/mock"
)

// withAssistants: routes of the assistants next to the normal handler.
func withAssistants(s *Server) http.Handler {
	mux := http.NewServeMux()
	s.assistantsRoutes(mux)
	own := s.headers(mux)
	full := s.Handler()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/assistenten/") || strings.HasPrefix(r.URL.Path, "/api/initial-setup") {
			own.ServeHTTP(w, r)
			return
		}
		full.ServeHTTP(w, r)
	})
}

func newAssistServer(t *testing.T) (*httptest.Server, *Server) {
	t.Helper()
	cfg, err := config.Parse(config.Example())
	if err != nil {
		t.Fatal(err)
	}
	s := New(cfg, mock.New(cfg), fstest.MapFS{"index.html": {Data: []byte("<!doctype html>")}}, Options{Version: "test"})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	s.Run(ctx)
	ts := httptest.NewServer(withAssistants(s))
	t.Cleanup(ts.Close)
	return ts, s
}

func jsonBody(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestAssistantsAPI(t *testing.T) {
	ts, s := newAssistServer(t)
	anon := &client{t: t, base: ts.URL}
	if r, _ := anon.do("GET", "/api/assistants/certificates", "", nil); r.StatusCode != 401 {
		t.Fatalf("ohne Anmeldung: %d", r.StatusCode)
	}
	c := &client{t: t, base: ts.URL}
	if r, _ := c.login("admin", "admin"); r.StatusCode != 200 {
		t.Fatal("login")
	}
	csrf := map[string]string{csrfHeader: c.csrf}

	// read
	r, m := c.do("GET", "/api/assistants/certificates", "", nil)
	if r.StatusCode != 200 || len(m["certificates"].([]any)) < 5 {
		t.Fatalf("zertifikate %d %v", r.StatusCode, m)
	}
	r, m = c.do("GET", "/api/assistants/port-forwards", "", nil)
	if r.StatusCode != 200 || m["external_ip"] != "87.182.225.31" || len(m["forwards"].([]any)) != 5 {
		t.Fatalf("portfreigaben %v", m)
	}
	// managed forwards (demo: in-memory router)
	r, m = c.do("GET", "/api/assistants/port-forwards/managed", "", nil)
	if r.StatusCode != 200 || m["enabled"] != true || len(m["forwards"].([]any)) != 5 || m["ddns"].(map[string]any)["verdict"] != "ok" {
		t.Fatalf("managed %v", m)
	}
	if r, _ = c.do("POST", "/api/assistants/port-forwards/switch", `{"name":"teddycloud","on":true}`, nil); r.StatusCode != 403 {
		t.Fatalf("switch without csrf %d", r.StatusCode)
	}
	r, m = c.do("POST", "/api/assistants/port-forwards/switch", `{"name":"teddycloud","on":true}`, csrf)
	if r.StatusCode != 200 {
		t.Fatalf("switch %d %v", r.StatusCode, m)
	}
	for _, f := range m["forwards"].([]any) {
		if f.(map[string]any)["name"] == "teddycloud" && f.(map[string]any)["state"] != "ok" {
			t.Fatalf("teddycloud %v", f)
		}
	}
	for path, want := range map[string]struct {
		body string
		code int
	}{
		"switch": {`{"name":"nope","on":true}`, 404},
		"renew":  {`{"name":"immich"}`, 409}, // switched off in the demo
	} {
		if r, _ := c.do("POST", "/api/assistants/port-forwards/"+path, want.body, csrf); r.StatusCode != want.code {
			t.Errorf("%s: %d, want %d", path, r.StatusCode, want.code)
		}
	}
	if r, _ := c.do("POST", "/api/assistants/port-forwards/switch", `{"name":"tunnel","until":"morgen"}`, csrf); r.StatusCode != 400 {
		t.Errorf("until: %d", r.StatusCode)
	}
	r, m = c.do("GET", "/api/assistants/backup-partner", "", nil)
	if r.StatusCode != 200 || len(m["tunnel"].([]any)) != 1 {
		t.Fatalf("partner %v", m)
	}
	r, m = c.do("GET", "/api/assistants/dns?name=nas.example.org", "", nil)
	if r.StatusCode != 200 || m["matches"] != true || m["entry"] != "_acme-challenge.nas.example.org" {
		t.Fatalf("dns %v", m)
	}
	if r, _ = c.do("GET", "/api/assistants/dns?name=localhost", "", nil); r.StatusCode != 400 {
		t.Fatalf("dns invalid %d", r.StatusCode)
	}

	// write without CSRF token: rejected
	if r, _ = c.do("POST", "/api/initial-setup/name", `{"value":"nas2"}`, nil); r.StatusCode != 403 {
		t.Fatalf("ohne csrf %d", r.StatusCode)
	}
	// foreign origin: rejected
	if r, _ = c.do("POST", "/api/initial-setup/name", `{"value":"nas2"}`, map[string]string{csrfHeader: c.csrf, "Origin": "https://evil.example"}); r.StatusCode != 403 {
		t.Fatalf("fremde herkunft %d", r.StatusCode)
	}

	// initial setup
	r, m = c.do("GET", "/api/initial-setup", "", nil)
	if r.StatusCode != 200 || m["progress"].(map[string]any)["steps"].(map[string]any)["name"].(map[string]any)["status"] != "open" {
		t.Fatalf("ersteinrichtung %v", m)
	}
	r, m = c.do("POST", "/api/initial-setup/name", `{"value":"nas2"}`, csrf)
	if r.StatusCode != 200 || m["values"].(map[string]any)["title"] != "nas2" ||
		m["progress"].(map[string]any)["steps"].(map[string]any)["name"].(map[string]any)["status"] != "done" {
		t.Fatalf("name %d %v", r.StatusCode, m)
	}
	for path, body := range map[string]string{
		"/api/initial-setup/name":     `{"value":"a\nb"}`,
		"/api/initial-setup/language": `{"value":"fr"}`,
		"/api/initial-setup/timezone": `{"value":"Mars/Olympus"}`,
		"/api/initial-setup/restart":  `{"value":"4:30"}`,
		"/api/initial-setup/step":     `{"step":"x","status":"erledigt"}`,
	} {
		if r, _ := c.do("POST", path, body, csrf); r.StatusCode != 400 {
			t.Errorf("%s %s: %d", path, body, r.StatusCode)
		}
	}
	if r, _ := c.do("POST", "/api/initial-setup/name", `{"value":"x","boese":1}`, csrf); r.StatusCode != 400 {
		t.Errorf("unbekanntes Feld: %d", r.StatusCode)
	}
	r, m = c.do("POST", "/api/initial-setup/timezone", `{"value":"Europe/Vienna"}`, csrf)
	if r.StatusCode != 200 || m["values"].(map[string]any)["timezone"] != "Europe/Vienna" {
		t.Fatalf("zone %v", m)
	}
	r, m = c.do("POST", "/api/initial-setup/restart", `{"value":"03:30"}`, csrf)
	if r.StatusCode != 200 || m["values"].(map[string]any)["restart"].(map[string]any)["time"] != "03:30" {
		t.Fatalf("neustart %v", m)
	}
	r, m = c.do("POST", "/api/initial-setup/step", `{"step":"fertig","status":"erledigt"}`, csrf)
	if r.StatusCode != 200 || m["progress"].(map[string]any)["completed"] == nil {
		t.Fatalf("fertig %v", m)
	}
	if r, _ = c.do("POST", "/api/initial-setup/reset", "", csrf); r.StatusCode != 200 {
		t.Fatalf("zuruecksetzen %d", r.StatusCode)
	}
	r, m = c.do("GET", "/api/initial-setup/timezones", "", nil)
	if r.StatusCode != 200 || len(m["zones"].([]any)) < 5 {
		t.Fatalf("zonen %v", m)
	}

	// check and install certificate
	now := time.Now()
	k, _ := assistants.NewTestChain([]string{"127.0.0.1.nip.io"}, now.Add(-time.Hour), now.Add(90*24*time.Hour))
	other, _ := assistants.NewTestChain([]string{"x.example"}, now.Add(-time.Hour), now.Add(90*24*time.Hour))
	r, m = c.do("POST", "/api/assistants/certificates/check", jsonBody(map[string]string{"certificate": string(k.CertPEM), "key": string(other.KeyPEM)}), csrf)
	if r.StatusCode != 200 || m["ok"] != false || !strings.Contains(jsonBody(m["problems"]), "schluessel_passt_nicht") {
		t.Fatalf("pruefen %v", m)
	}
	if r, m = c.do("POST", "/api/assistants/certificates/install", jsonBody(map[string]string{"certificate": string(k.CertPEM), "key": string(other.KeyPEM)}), csrf); r.StatusCode != 400 || m["check"] == nil {
		t.Fatalf("einspielen falsch %d %v", r.StatusCode, m)
	}
	r, m = c.do("POST", "/api/assistants/certificates/install", jsonBody(map[string]string{"certificate": string(k.CertPEM) + string(k.CAPEM), "key": string(k.KeyPEM)}), csrf)
	if r.StatusCode != 200 || m["file"] != "/etc/nasportal/tls/fullchain.pem" {
		t.Fatalf("einspielen %d %v", r.StatusCode, m)
	}
	_, m = c.do("GET", "/api/assistants/certificates", "", nil)
	if first := m["certificates"].([]any)[0].(map[string]any); first["name"] != "127.0.0.1.nip.io" {
		t.Fatalf("portal danach %v", first)
	}

	// monitoring, renewal
	r, m = c.do("POST", "/api/assistants/certificates/watch", `{"files":["/etc/cockpit/ws-certs.d/90-letsencrypt.cert"]}`, csrf)
	if r.StatusCode != 200 || !strings.Contains(jsonBody(m["pulse"]), "90-letsencrypt.cert") {
		t.Fatalf("ueberwachen %d %v", r.StatusCode, m)
	}
	if r, _ = c.do("POST", "/api/assistants/certificates/watch", `{"files":["/etc/shadow"]}`, csrf); r.StatusCode != 400 {
		t.Fatalf("fremde datei %d", r.StatusCode)
	}
	r, m = c.do("POST", "/api/assistants/certificates/renew", `{"name":"nas.example.org"}`, csrf)
	if r.StatusCode != 200 || m["job"] == nil {
		t.Fatalf("erneuern %v", m)
	}
	if r, _ = c.do("POST", "/api/assistants/certificates/renew", `{"name":"../etc"}`, csrf); r.StatusCode != 400 {
		t.Fatalf("renew invalid %d", r.StatusCode)
	}

	// audit log of the demo contains the actions, without keys
	_, m = c.do("GET", "/api/audit?lines=50", "", nil)
	log := jsonBody(m)
	for _, want := range []string{"assist.ui_set", "assist.timezone", "assist.reboot_time", "assist.cert_install", "assist.cert_watch", "assist.cert_renew"} {
		if !strings.Contains(log, want) {
			t.Errorf("audit ohne %s", want)
		}
	}
	if strings.Contains(log, "PRIVATE KEY") {
		t.Error("key in the log")
	}

	// session without admin rights (e.g. group removed): read yes, write no
	sess := s.sessions.Create("gast", []string{"users"})
	g := &client{t: t, base: ts.URL, cookie: sess.Token, csrf: sess.CSRF}
	if r, _ := g.do("POST", "/api/initial-setup/step", `{"step":"name","status":"erledigt"}`, map[string]string{csrfHeader: sess.CSRF}); r.StatusCode != 403 && r.StatusCode != 401 {
		t.Fatalf("gast schreibt: %d", r.StatusCode)
	}
}

func TestOnlyAdmin(t *testing.T) {
	_, s := newAssistServer(t)
	w := httptest.NewRecorder()
	if s.onlyAdmin(w, sessionFor("gast", "users")) || w.Code != 403 {
		t.Fatalf("gast: %d", w.Code)
	}
	if !s.onlyAdmin(httptest.NewRecorder(), sessionFor("admin", "administrators")) {
		t.Fatal("admin abgewiesen")
	}
}

func sessionFor(user string, groups ...string) auth.Session {
	return auth.Session{User: user, Groups: groups}
}
