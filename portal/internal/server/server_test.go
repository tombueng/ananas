package server

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"nasportal/internal/config"
	"nasportal/internal/mock"
)

func newTestServer(t *testing.T) (*httptest.Server, *Server) {
	t.Helper()
	cfg, err := config.Parse(config.Example())
	if err != nil {
		t.Fatal(err)
	}
	cfg.Auth.MaxFailures = 3
	static := fstest.MapFS{
		"index.html":         {Data: []byte("<!doctype html><title>x</title>")},
		"assets/app.js":      {Data: []byte("console.log(1)")},
		"assets/app.js.gz":   {Data: []byte("gz")},
		"sw.js":              {Data: []byte("// sw")},
		"icons/icon-192.png": {Data: []byte("png")},
	}
	s := New(cfg, mock.New(cfg), static, Options{Version: "test"})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	s.Run(ctx)
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return ts, s
}

type client struct {
	t      *testing.T
	base   string
	cookie string
	csrf   string
}

func (c *client) do(method, path, body string, hdr map[string]string) (*http.Response, map[string]any) {
	c.t.Helper()
	req, _ := http.NewRequest(method, c.base+path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.cookie != "" {
		req.Header.Set("Cookie", cookieName+"="+c.cookie)
	}
	for k, v := range hdr {
		if k == "Host" {
			req.Host = v
			continue
		}
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	var m map[string]any
	b, _ := io.ReadAll(resp.Body)
	_ = json.Unmarshal(b, &m)
	return resp, m
}

func (c *client) login(user, pass string) (*http.Response, map[string]any) {
	resp, m := c.do("POST", "/api/login", `{"username":"`+user+`","password":"`+pass+`"}`, nil)
	for _, ck := range resp.Cookies() {
		if ck.Name == cookieName {
			c.cookie = ck.Value
			if !ck.HttpOnly || ck.SameSite != http.SameSiteLaxMode {
				c.t.Errorf("cookie flags: %+v", ck)
			}
		}
	}
	if v, ok := m["csrf"].(string); ok {
		c.csrf = v
	}
	return resp, m
}

func TestLoginFlowAndCSRF(t *testing.T) {
	ts, _ := newTestServer(t)
	c := &client{t: t, base: ts.URL}

	if r, _ := c.do("GET", "/api/system", "", nil); r.StatusCode != 401 {
		t.Fatalf("unauthenticated system: %d", r.StatusCode)
	}
	if r, m := c.login("admin", "falsch"); r.StatusCode != 401 || m["code"] != "bad_credentials" {
		t.Fatalf("wrong password: %d %v", r.StatusCode, m)
	}
	if r, m := c.login("gast", "gast"); r.StatusCode != 401 || m["code"] != "bad_credentials" {
		t.Fatalf("non-admin: %d %v", r.StatusCode, m)
	}
	r, m := c.login("admin", "admin")
	if r.StatusCode != 200 || c.cookie == "" || c.csrf == "" || m["user"] != "admin" {
		t.Fatalf("login: %d %v", r.StatusCode, m)
	}
	if r, m := c.do("GET", "/api/system", "", nil); r.StatusCode != 200 || m["info"] == nil {
		t.Fatalf("system: %d %v", r.StatusCode, m)
	}
	if r.Header.Get("Content-Security-Policy") == "" || r.Header.Get("Cache-Control") != "no-store" {
		t.Error("security headers missing")
	}

	if r, m := c.do("GET", "/api/ups", "", nil); r.StatusCode != 200 || m["enabled"] != true || m["state"] == nil {
		t.Fatalf("ups: %d %v", r.StatusCode, m)
	}
	if r, _ := (&client{t: t, base: c.base}).do("GET", "/api/ups", "", nil); r.StatusCode != 401 {
		t.Errorf("ups without session: %d", r.StatusCode)
	}

	body := `{"command":"fan","value":40}`
	if r, m := c.do("POST", "/api/hardware", body, nil); r.StatusCode != 403 || m["code"] != "csrf" {
		t.Fatalf("POST without CSRF: %d %v", r.StatusCode, m)
	}
	if r, _ := c.do("POST", "/api/hardware", body, map[string]string{csrfHeader: c.csrf, "Origin": "https://evil.example"}); r.StatusCode != 403 {
		t.Fatalf("cross origin: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/hardware", body, map[string]string{csrfHeader: c.csrf, "Sec-Fetch-Site": "cross-site"}); r.StatusCode != 403 {
		t.Fatalf("sec-fetch-site cross-site: %d", r.StatusCode)
	}
	h := map[string]string{csrfHeader: c.csrf, "Origin": ts.URL}
	if r, m := c.do("POST", "/api/hardware", body, h); r.StatusCode != 200 || m["command"] != "fan 40" {
		t.Fatalf("fan 40: %d %v", r.StatusCode, m)
	}
	if r, m := c.do("GET", "/api/hardware", "", nil); r.StatusCode != 200 || m["fan_manual"] != true {
		t.Fatalf("hardware after fan: %d %v", r.StatusCode, m)
	}
	if r, _ := c.do("POST", "/api/hardware", `{"command":"fan","value":5}`, h); r.StatusCode != 400 {
		t.Fatalf("fan 5: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/hardware", `{"command":"reboot"}`, h); r.StatusCode != 400 {
		t.Fatalf("reboot: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/hardware", `{"command":"beep","x":1}`, h); r.StatusCode != 400 {
		t.Fatalf("unknown field: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/containers/kopia/start", "", h); r.StatusCode != 200 {
		t.Fatalf("container start: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/containers/kopia/remove", "", h); r.StatusCode != 400 {
		t.Fatalf("container remove must be refused: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/vms/homeassistant/destroy", "", h); r.StatusCode != 400 {
		t.Fatalf("vm destroy must be refused: %d", r.StatusCode)
	}
	for _, p := range []string{"/api/storage", "/api/services", "/api/containers", "/api/vms", "/api/updates", "/api/apps",
		"/api/containers/kopia/logs?tail=5", "/api/session", "/api/shares", "/api/snapshots", "/api/network", "/api/logs",
		"/api/logs/smbd.service?lines=20"} {
		if r, _ := c.do("GET", p, "", nil); r.StatusCode != 200 {
			t.Errorf("%s: %d", p, r.StatusCode)
		}
	}
	if r, m := c.do("GET", "/api/shares", "", nil); r.StatusCode != 200 || m["available"] != true || len(m["shares"].([]any)) != 13 {
		t.Fatalf("shares: %d %v", r.StatusCode, m["error"])
	}
	if r, m := c.do("GET", "/api/snapshots", "", nil); r.StatusCode != 200 || m["total"].(float64) < 100 {
		t.Fatalf("snapshots: %d %v", r.StatusCode, m["error"])
	}
	if r, m := c.do("GET", "/api/logs/sshd.service", "", nil); r.StatusCode != 400 {
		t.Fatalf("logs of unlisted unit must be refused: %d %v", r.StatusCode, m)
	}
	if r, m := c.do("GET", "/api/logs/smbd.service?lines=5", "", nil); r.StatusCode != 200 || len(m["lines"].([]any)) != 5 {
		t.Fatalf("logs: %d %v", r.StatusCode, m)
	}
	if r, _ := c.do("POST", "/api/logout", "", h); r.StatusCode != 200 {
		t.Fatalf("logout: %d", r.StatusCode)
	}
	if r, _ := c.do("GET", "/api/system", "", nil); r.StatusCode != 401 {
		t.Fatalf("after logout: %d", r.StatusCode)
	}
}

func TestLoginRateLimit(t *testing.T) {
	ts, _ := newTestServer(t)
	c := &client{t: t, base: ts.URL}
	for i := 0; i < 3; i++ {
		c.login("admin", "nope")
	}
	r, m := c.login("admin", "admin")
	if r.StatusCode != 429 || r.Header.Get("Retry-After") == "" || m["code"] != "ratelimit" {
		t.Fatalf("expected 429, got %d %v", r.StatusCode, m)
	}
}

// A successful sign-in must not wipe the IP's failure counter, otherwise password spraying with one valid account is unlimited.
func TestSuccessDoesNotResetIPLimit(t *testing.T) {
	ts, _ := newTestServer(t)
	c := &client{t: t, base: ts.URL}
	c.login("admin", "nope")
	c.login("admin", "nope")
	if r, _ := c.login("admin", "admin"); r.StatusCode != 200 {
		t.Fatalf("valid login: %d", r.StatusCode)
	}
	c.login("admin", "nope") // third failure of the IP, the success in between did not erase the first two
	if r, m := c.login("admin", "admin"); r.StatusCode != 429 {
		t.Fatalf("the success reset the IP counter: %d %v", r.StatusCode, m)
	}
}

func TestLoginRequiresJSON(t *testing.T) {
	ts, _ := newTestServer(t)
	resp, err := http.Post(ts.URL+"/api/login", "application/x-www-form-urlencoded", strings.NewReader("username=admin&password=admin"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("form login: %d", resp.StatusCode)
	}
}

func TestStaticAndSPA(t *testing.T) {
	ts, _ := newTestServer(t)
	get := func(p, enc string) *http.Response {
		req, _ := http.NewRequest("GET", ts.URL+p, nil)
		req.Header.Set("Accept-Encoding", enc)
		r, err := http.DefaultTransport.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		return r
	}
	if r := get("/", ""); r.StatusCode != 200 || !strings.HasPrefix(r.Header.Get("Content-Type"), "text/html") {
		t.Fatalf("index: %d %s", r.StatusCode, r.Header.Get("Content-Type"))
	}
	if r := get("/container", ""); r.StatusCode != 200 {
		t.Fatalf("spa route: %d", r.StatusCode)
	}
	if r := get("/assets/app.js", "gzip"); r.Header.Get("Content-Encoding") != "gzip" || !strings.Contains(r.Header.Get("Cache-Control"), "immutable") {
		t.Fatalf("gzip asset: %v", r.Header)
	}
	if r := get("/assets/missing.js", ""); r.StatusCode != 404 {
		t.Fatalf("missing asset: %d", r.StatusCode)
	}
	if r := get("/api/nope", ""); r.StatusCode != 404 {
		t.Fatalf("unknown api: %d", r.StatusCode)
	}
}

func TestEventsStream(t *testing.T) {
	ts, _ := newTestServer(t)
	c := &client{t: t, base: ts.URL}
	c.login("admin", "admin")
	req, _ := http.NewRequest("GET", ts.URL+"/api/events", nil)
	req.Header.Set("Cookie", cookieName+"="+c.cookie)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("content type %q", resp.Header.Get("Content-Type"))
	}
	got := map[string]bool{}
	done := make(chan struct{})
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			if ev, ok := strings.CutPrefix(sc.Text(), "event: "); ok {
				got[ev] = true
				if got["sample"] && got["hardware"] {
					close(done)
					return
				}
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(6 * time.Second):
		t.Fatalf("events seen: %v", got)
	}
}

func TestRedirect(t *testing.T) {
	h := RedirectHandler("5001")
	req := httptest.NewRequest("GET", "http://nas.local:5000/container?x=1", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 301 || rec.Header().Get("Location") != "https://nas.local:5001/container?x=1" {
		t.Fatalf("redirect: %d %s", rec.Code, rec.Header().Get("Location"))
	}
}
