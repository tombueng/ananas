package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"nasportal/internal/config"
	"nasportal/internal/mock"
)

// withSignInService serves the sign-in service routes beside the normal handler.
func withSignInService(s *Server) http.Handler {
	mux := http.NewServeMux()
	s.signInServiceRoutes(mux)
	own := s.headers(mux)
	full := s.Handler()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/anmeldedienst/") {
			own.ServeHTTP(w, r)
			return
		}
		full.ServeHTTP(w, r)
	})
}

func newLoginServer(t *testing.T) (*httptest.Server, *Server) {
	t.Helper()
	cfg, err := config.Parse(config.Example())
	if err != nil {
		t.Fatal(err)
	}
	s := New(cfg, mock.New(cfg), fstest.MapFS{"index.html": {Data: []byte("<!doctype html>")}}, Options{Version: "test"})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	s.Run(ctx)
	ts := httptest.NewServer(withSignInService(s))
	t.Cleanup(ts.Close)
	return ts, s
}

func TestSignInServiceAPIMock(t *testing.T) {
	ts, _ := newLoginServer(t)
	c := &client{t: t, base: ts.URL}

	if r, _ := c.do("GET", "/api/sign-in-service/clients", "", nil); r.StatusCode != 401 {
		t.Fatalf("anonymous list: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/sign-in-service/clients", `{"client":{"id":"x"}}`, map[string]string{"Origin": ts.URL}); r.StatusCode != 401 {
		t.Fatalf("anonymous create: %d", r.StatusCode)
	}
	c.login("admin", "admin")
	h := map[string]string{csrfHeader: c.csrf, "Origin": ts.URL}

	r, m := c.do("GET", "/api/sign-in-service/clients", "", nil)
	if r.StatusCode != 200 || m["issuer"] != mock.DemoIssuer || m["discovery_url"] != mock.DemoIssuer+"/.well-known/openid-configuration" ||
		m["running"] != true || len(m["clients"].([]any)) != 4 {
		t.Fatalf("list: %d %v", r.StatusCode, m)
	}
	if _, ok := m["secret"]; ok {
		t.Fatal("secret in the list")
	}
	first := m["clients"].([]any)[0].(map[string]any)
	if first["id"] != "immich" || first["claims"].([]any)[0] != "immich_role" || first["secret_ok"] != true {
		t.Fatalf("first: %v", first)
	}

	body := `{"client":{"id":"arcane","name":"Arcane","public":false,"require_pkce":true,"redirect_uris":["http://nas1:3552/auth/oidc/callback"],"post_logout_redirect_uris":[],"allowed_groups":["administrators"]}}`
	if r, _ := c.do("POST", "/api/sign-in-service/clients", body, map[string]string{"Origin": ts.URL}); r.StatusCode != 403 {
		t.Fatalf("no csrf: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/sign-in-service/clients", body, map[string]string{csrfHeader: "falsch", "Origin": ts.URL}); r.StatusCode != 403 {
		t.Fatalf("wrong csrf: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/sign-in-service/clients", body, map[string]string{csrfHeader: c.csrf, "Origin": "https://evil.example"}); r.StatusCode != 403 {
		t.Fatalf("cross origin: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/sign-in-service/clients", body, map[string]string{csrfHeader: c.csrf, "Sec-Fetch-Site": "cross-site"}); r.StatusCode != 403 {
		t.Fatalf("cross site: %d", r.StatusCode)
	}

	r, m = c.do("POST", "/api/sign-in-service/clients", body, h)
	secret, _ := m["secret"].(string)
	if r.StatusCode != 200 || len(secret) != 43 || len(m["clients"].([]any)) != 5 || r.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("create: %d %v", r.StatusCode, m)
	}
	if _, m = c.do("GET", "/api/sign-in-service/clients", "", nil); strings.Contains(toJSON(m), secret) {
		t.Fatal("secret listed again")
	}
	if r, _ := c.do("POST", "/api/sign-in-service/clients", body, h); r.StatusCode != 409 {
		t.Fatalf("duplicate: %d", r.StatusCode)
	}
	for _, b := range []string{
		`{"client":{"id":"neu","redirect_uris":["http://example.org/cb"]}}`,
		`{"client":{"id":"neu","redirect_uris":[]}}`,
		`{"client":{"id":"../x","redirect_uris":["https://a.example.org/cb"]}}`,
		`{"client":{"id":"neu","redirect_uris":["https://a.example.org/cb"],"secret_file":"/etc/shadow"}}`,
		`{"client":{"id":"neu","redirect_uris":["https://a.example.org/cb"]},"extra":1}`,
		`{}`,
	} {
		if r, m := c.do("POST", "/api/sign-in-service/clients", b, h); r.StatusCode != 400 {
			t.Errorf("%s: %d %v", b, r.StatusCode, m)
		}
	}

	r, m = c.do("POST", "/api/sign-in-service/check", `{"client":{"id":"neu","redirect_uris":["https://ok.example.org/cb","http://example.org/cb"],"allowed_groups":["a b"]}}`, h)
	if r.StatusCode != 200 || m["ok"] != false || len(m["problems"].([]any)) != 2 {
		t.Fatalf("check: %d %v", r.StatusCode, m)
	}
	p0 := m["problems"].([]any)[0].(map[string]any)
	if p0["field"] != "redirect_uris" || p0["index"] != float64(1) {
		t.Fatalf("problem: %v", p0)
	}
	if r, m := c.do("POST", "/api/sign-in-service/check", `{"client":{"id":"neu","public":true,"redirect_uris":["http://localhost/*"]}}`, h); r.StatusCode != 200 || m["ok"] != true {
		t.Fatalf("check ok: %d %v", r.StatusCode, m)
	}

	upd := `{"client":{"id":"arcane","name":"Arcane 2","public":true,"redirect_uris":["http://nas1:3552/auth/oidc/callback"]}}`
	if r, _ := c.do("POST", "/api/sign-in-service/clients/immich/update", upd, h); r.StatusCode != 400 {
		t.Fatalf("id mismatch: %d", r.StatusCode)
	}
	r, m = c.do("POST", "/api/sign-in-service/clients/arcane/update", upd, h)
	if r.StatusCode != 200 {
		t.Fatalf("update: %d %v", r.StatusCode, m)
	}
	for _, x := range m["clients"].([]any) {
		if a := x.(map[string]any); a["id"] == "arcane" && (a["name"] != "Arcane 2" || a["public"] != true || a["require_pkce"] != true) {
			t.Fatalf("updated: %v", a)
		}
	}
	if r, _ := c.do("POST", "/api/sign-in-service/clients/arcane/secret", `{}`, h); r.StatusCode != 400 {
		t.Fatalf("secret of public client: %d", r.StatusCode)
	}
	r, m = c.do("POST", "/api/sign-in-service/clients/immich/secret", `{}`, h)
	if r.StatusCode != 200 || len(m["secret"].(string)) != 43 {
		t.Fatalf("new secret: %d %v", r.StatusCode, m)
	}
	secret2 := m["secret"].(string)
	if r, _ := c.do("POST", "/api/sign-in-service/clients/x%2F..%2Fy/secret", `{}`, h); r.StatusCode != 400 && r.StatusCode != 404 {
		t.Fatalf("path id: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/sign-in-service/clients/immich/explode", `{}`, h); r.StatusCode != 404 {
		t.Fatalf("unknown action: %d", r.StatusCode)
	}

	if r, _ := c.do("POST", "/api/sign-in-service/clients/arcane/delete", `{"confirm":"Arcane"}`, h); r.StatusCode != 400 {
		t.Fatalf("wrong confirm: %d", r.StatusCode)
	}
	if r, m := c.do("POST", "/api/sign-in-service/clients/arcane/delete", `{"confirm":"arcane"}`, h); r.StatusCode != 200 || len(m["clients"].([]any)) != 4 {
		t.Fatalf("delete: %d %v", r.StatusCode, m)
	}

	_, a := c.do("GET", "/api/audit?lines=50", "", nil)
	raw := toJSON(a)
	if strings.Contains(raw, secret) || strings.Contains(raw, secret2) {
		t.Fatal("secret in the audit log")
	}
	n := 0
	for _, e := range a["entries"].([]any) {
		if strings.HasPrefix(e.(map[string]any)["action"].(string), "oidc.client.") {
			n++
		}
	}
	if n < 8 {
		t.Fatalf("audit entries: %d\n%s", n, raw)
	}
}

func toJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// An app created or deleted on the page takes effect at once, without restart.
func TestSignInServiceReloadsProvider(t *testing.T) {
	e := newOIDCEnv(t)
	e.src.SetOIDCSecretDir(t.TempDir())
	admin := httptest.NewUnstartedServer(withSignInService(e.srv))
	admin.StartTLS()
	t.Cleanup(admin.Close)
	jar, _ := cookiejar.New(nil)
	hc := admin.Client()
	hc.Jar = jar
	call := func(method, path, body, csrf string) (int, map[string]any) {
		t.Helper()
		req, _ := http.NewRequest(method, admin.URL+path, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("Origin", admin.URL)
		if csrf != "" {
			req.Header.Set(csrfHeader, csrf)
		}
		res, err := hc.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		var m map[string]any
		json.Unmarshal(b, &m)
		return res.StatusCode, m
	}
	code, m := call("POST", "/api/login", `{"username":"admin","password":"admin"}`, "")
	if code != 200 {
		t.Fatalf("login: %d %v", code, m)
	}
	csrf := m["csrf"].(string)

	cb := "https://wiki.example.org/oauth/callback"
	code, m = call("POST", "/api/sign-in-service/clients", `{"client":{"id":"wiki","name":"Wiki","redirect_uris":["`+cb+`"],"allowed_groups":["administrators"]}}`, csrf)
	if code != 200 || m["reloaded"] != true || m["running"] != true {
		t.Fatalf("create: %d %v", code, m)
	}
	secret := m["secret"].(string)
	for _, x := range m["clients"].([]any) {
		if a := x.(map[string]any); a["id"] == "wiki" && a["active"] != true {
			t.Fatalf("new client not active: %v", a)
		}
	}

	cookie, _ := e.login("admin", "admin", "")
	auth := authorizeURL(e.iss, map[string]string{"client_id": "wiki", "redirect_uri": cb, "response_type": "code", "scope": "openid profile"})
	codeV := e.code(auth, cookie, cb)
	if tr := e.tokenBasic("wiki", secret, codeForm(codeV, cb)); tr.code != 200 || tr.json["id_token"] == nil {
		t.Fatalf("token with the new secret: %d %s", tr.code, tr.body)
	}

	code, m = call("POST", "/api/sign-in-service/clients/wiki/secret", `{}`, csrf)
	if code != 200 {
		t.Fatalf("secret: %d %v", code, m)
	}
	codeV = e.code(auth, cookie, cb)
	if tr := e.tokenBasic("wiki", secret, codeForm(codeV, cb)); tr.code != 401 {
		t.Fatalf("old secret still accepted: %d %s", tr.code, tr.body)
	}
	codeV = e.code(auth, cookie, cb)
	if tr := e.tokenBasic("wiki", m["secret"].(string), codeForm(codeV, cb)); tr.code != 200 {
		t.Fatalf("new secret refused: %d %s", tr.code, tr.body)
	}

	code, _ = call("POST", "/api/sign-in-service/clients/wiki/delete", `{"confirm":"wiki"}`, csrf)
	if code != 200 {
		t.Fatalf("delete: %d", code)
	}
	if r := e.do("GET", auth, cookie, nil, nil); r.code != 400 {
		t.Fatalf("deleted client still accepted: %d %s", r.code, r.hdr.Get("Location"))
	}
	if e.srv.oidc.Client("immich") == nil {
		t.Fatal("other clients lost")
	}
}
