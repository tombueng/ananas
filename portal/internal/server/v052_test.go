package server

// Regression tests for session revocation, login limits, password oracle, host cookie and tokens.

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"nasportal/internal/auth"
	"nasportal/internal/config"
	"nasportal/internal/jwt"
	"nasportal/internal/mock"
	"nasportal/internal/model"
	"nasportal/internal/source"
)

// Sessions end when the account is locked, demoted, deleted or its password changes, also outside the portal.
func TestM1SessionRevocation(t *testing.T) {
	ts, srv := newTestServer(t)
	admin := &client{t: t, base: ts.URL}
	admin.login("admin", "admin")
	h := map[string]string{csrfHeader: admin.csrf, "Origin": ts.URL}
	if r, _ := admin.do("POST", "/api/accounts/users", `{"name":"anna","full_name":"Anna","password":"lang-genug-123","groups":["administrators"]}`, h); r.StatusCode != 200 {
		t.Fatalf("create: %d", r.StatusCode)
	}
	anna := func() *client {
		c := &client{t: t, base: ts.URL}
		if r, m := c.login("anna", "lang-genug-123"); r.StatusCode != 200 {
			t.Fatalf("anna login: %d %v", r.StatusCode, m)
		}
		return c
	}
	status := func(c *client) int { r, _ := c.do("GET", "/api/system", "", nil); return r.StatusCode }

	a := anna()
	if status(a) != 200 {
		t.Fatal("anna not logged in")
	}
	admin.do("POST", "/api/accounts/users/anna/lock", `{"lock":true}`, h)
	if status(a) != 401 {
		t.Fatal("session survived locking")
	}
	admin.do("POST", "/api/accounts/users/anna/lock", `{"lock":false}`, h)

	a = anna()
	admin.do("POST", "/api/accounts/users/anna/groups", `{"groups":["users"]}`, h)
	if status(a) != 401 {
		t.Fatal("session survived losing the admin group")
	}
	admin.do("POST", "/api/accounts/users/anna/groups", `{"groups":["administrators"]}`, h)

	a = anna()
	admin.do("POST", "/api/accounts/users/anna/password", `{"password":"noch-laenger-456"}`, h)
	if status(a) != 401 {
		t.Fatal("session survived a password change")
	}

	a = &client{t: t, base: ts.URL}
	a.login("anna", "noch-laenger-456")
	srv.accounts.ttl = time.Millisecond
	srv.src.(*mock.Source).TestExpire("anna")
	time.Sleep(5 * time.Millisecond)
	if status(a) != 401 {
		t.Fatal("expired account still has a session")
	}
	if r, _ := a.login("anna", "noch-laenger-456"); r.StatusCode != 401 {
		t.Fatalf("expired account logged in: %d", r.StatusCode)
	}

	other := &client{t: t, base: ts.URL}
	other.login("admin", "admin")
	if r, _ := admin.do("POST", "/api/accounts/users/admin/password", `{"password":"admin-neu-12345"}`, h); r.StatusCode != 200 {
		t.Fatalf("own password: %d", r.StatusCode)
	}
	if status(admin) != 200 || status(other) != 401 {
		t.Fatalf("own password change: current %d, other %d", status(admin), status(other))
	}

	third := &client{t: t, base: ts.URL}
	third.login("admin", "admin") // the mock keeps the built-in admin password
	r, m := admin.do("POST", "/api/account/sessions/end", "{}", h)
	if r.StatusCode != 200 || m["ended"].(float64) != 1 || status(third) != 401 || status(admin) != 200 {
		t.Fatalf("end other sessions: %d %v", r.StatusCode, m)
	}
}

// A burst of parallel wrong passwords must not get past the limit.
func TestM2ParallelLoginLimit(t *testing.T) {
	ts, _ := newTestServer(t) // max_failures = 3
	const n = 30
	var wg sync.WaitGroup
	var mu sync.Mutex
	start := make(chan struct{})
	codes := map[int]int{}
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			req, _ := http.NewRequest("POST", ts.URL+"/api/login", strings.NewReader(`{"username":"admin","password":"falsch-falsch"}`))
			req.Header.Set("Content-Type", "application/json")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				return
			}
			resp.Body.Close()
			mu.Lock()
			codes[resp.StatusCode]++
			mu.Unlock()
		}()
	}
	close(start)
	wg.Wait()
	if codes[http.StatusUnauthorized] > 3 || codes[http.StatusTooManyRequests] < n-3 {
		t.Fatalf("limit bypassed: %v", codes)
	}
}

// No password oracle: a wrong password and a non-admin answer alike.
func TestN3NoPasswordOracle(t *testing.T) {
	ts, _ := newTestServer(t)
	c := &client{t: t, base: ts.URL}
	r1, m1 := c.do("POST", "/api/login", `{"username":"gast","password":"gast"}`, nil)
	r2, m2 := c.do("POST", "/api/login", `{"username":"gast","password":"falsch"}`, nil)
	if r1.StatusCode != r2.StatusCode || m1["code"] != m2["code"] || m1["error"] != m2["error"] {
		t.Fatalf("answers differ: %d %v / %d %v", r1.StatusCode, m1, r2.StatusCode, m2)
	}
}

// With TLS the cookie is a __Host- cookie.
func TestN8HostCookie(t *testing.T) {
	cfg, _ := config.Parse(config.Example())
	s := New(cfg, mock.New(cfg), fstest.MapFS{"index.html": {Data: []byte("x")}}, Options{SecureCookie: true, TLS: true})
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	req, _ := http.NewRequest("POST", ts.URL+"/api/login", strings.NewReader(`{"username":"admin","password":"admin"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	var ck *http.Cookie
	for _, c := range resp.Cookies() {
		ck = c
	}
	if ck == nil || ck.Name != "__Host-nasportal_sid" || !ck.Secure || ck.Path != "/" || ck.Domain != "" || !ck.HttpOnly {
		t.Fatalf("cookie %+v", ck)
	}
	get := func(name string) int {
		r, _ := http.NewRequest("GET", ts.URL+"/api/session", nil)
		r.Header.Set("Cookie", name+"="+ck.Value)
		resp, _ := http.DefaultClient.Do(r)
		resp.Body.Close()
		return resp.StatusCode
	}
	if get("__Host-nasportal_sid") != 200 || get("nasportal_sid") != 401 {
		t.Fatal("cookie name not enforced")
	}
}

// verify gives nginx (loopback) a signed token, nobody else.
func TestH1PortalToken(t *testing.T) {
	cfg, _ := config.Parse(config.Example())
	keyFile := filepath.Join(t.TempDir(), "jwt.key")
	os.WriteFile(keyFile, []byte("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef\n"), 0o640)
	cfg.Auth.JWTKey = keyFile
	s := New(cfg, mock.New(cfg), nil, Options{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.Run(ctx)
	sess := s.sessions.Create("admin", []string{"users", "administrators"})
	call := func(remote string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "/api/auth/verify", nil)
		req.RemoteAddr = remote
		req.AddCookie(&http.Cookie{Name: cookieName, Value: sess.Token})
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return rec
	}
	rec := call("127.0.0.1:40000")
	tok := rec.Header().Get("X-Portal-Token")
	c, err := jwt.Verify([]byte(strings.TrimSpace("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")), tok, time.Now())
	if rec.Code != 204 || err != nil || c.Sub != "admin" || len(c.Groups) != 2 || c.Exp-c.Iat != 300 {
		t.Fatalf("token: %d %q %v %+v", rec.Code, tok, err, c)
	}
	if rec := call("192.168.1.20:50000"); rec.Code != 204 || rec.Header().Get("X-Portal-Token") != "" {
		t.Fatalf("token for a browser: %v", rec.Header())
	}
	os.Remove(keyFile)
	s.jwtKey = &jwt.Key{Path: keyFile}
	if rec := call("127.0.0.1:40000"); rec.Header().Get("X-Portal-Token") != "" {
		t.Fatal("token without key")
	}
}

// Cockpit SSO: ?aud=cockpit gives a cockpit token and the Basic credentials;
// an unknown audience falls back to the file manager.
func TestVerifyCockpitToken(t *testing.T) {
	cfg, _ := config.Parse(config.Example())
	keyFile := filepath.Join(t.TempDir(), "jwt.key")
	const hexKey = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	os.WriteFile(keyFile, []byte(hexKey+"\n"), 0o640)
	cfg.Auth.JWTKey = keyFile
	s := New(cfg, mock.New(cfg), nil, Options{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.Run(ctx)
	sess := s.sessions.Create("admin", []string{"users", "administrators"})
	call := func(q string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "/api/auth/verify"+q, nil)
		req.RemoteAddr = "127.0.0.1:40000"
		req.AddCookie(&http.Cookie{Name: cookieName, Value: sess.Token})
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return rec
	}
	rec := call("?aud=cockpit")
	c, err := jwt.Verify([]byte(hexKey), rec.Header().Get("X-Portal-Token"), time.Now())
	if rec.Code != 204 || err != nil || c.Aud != "cockpit" {
		t.Fatalf("cockpit token: %d %v %+v", rec.Code, err, c)
	}
	basic, _ := base64.StdEncoding.DecodeString(rec.Header().Get("X-Basic-Auth"))
	if string(basic) != "admin:"+rec.Header().Get("X-Portal-Token") {
		t.Fatalf("basic credentials %q", basic)
	}
	rec = call("?aud=boese")
	c, _ = jwt.Verify([]byte(hexKey), rec.Header().Get("X-Portal-Token"), time.Now())
	if c.Aud != "dateimanager" || rec.Header().Get("X-Basic-Auth") != "" {
		t.Fatalf("fallback audience: %+v %v", c, rec.Header())
	}
}

// A password changed on the console ends the sessions made under the old one.
func TestPasswordChangeOnConsoleEndsSessions(t *testing.T) {
	ts, srv := newTestServer(t)
	adm := &client{t: t, base: ts.URL}
	adm.login("admin", "admin")
	h := map[string]string{csrfHeader: adm.csrf, "Origin": ts.URL}
	if r, _ := adm.do("POST", "/api/accounts/users", `{"name":"anna","full_name":"Anna","password":"lang-genug-123","groups":["administrators"]}`, h); r.StatusCode != 200 {
		t.Fatalf("create: %d", r.StatusCode)
	}
	srv.accounts.ttl = time.Millisecond
	a := &client{t: t, base: ts.URL}
	a.login("anna", "lang-genug-123")
	status := func(c *client) int { r, _ := c.do("GET", "/api/system", "", nil); return r.StatusCode }
	time.Sleep(5 * time.Millisecond)
	if status(a) != 200 { // the first check stamps the session
		t.Fatal("session not valid")
	}
	time.Sleep(5 * time.Millisecond)
	if status(a) != 200 {
		t.Fatal("session lost without a change")
	}
	srv.src.(*mock.Source).TestChangePassword("anna", "ganz-neues-passwort-1")
	time.Sleep(5 * time.Millisecond)
	if status(a) != 401 {
		t.Fatal("session survived a password change on the console")
	}
}

type statusFails struct{ source.Source }

func (statusFails) AccountStatus(context.Context, string) (model.AccountStatus, error) {
	return model.AccountStatus{}, errors.New("helper down")
}

// With the helper down and nothing cached, portal sessions stay but app-only sessions end.
func TestAccountValidFailClosedForAppOnly(t *testing.T) {
	_, srv := newTestServer(t)
	srv.src = statusFails{srv.src}
	if !srv.accountValid(context.Background(), auth.Session{User: "admin"}) {
		t.Error("a helper restart must not end portal sessions of administrators")
	}
	if srv.accountValid(context.Background(), auth.Session{User: "gast", AppOnly: true}) {
		t.Error("app-only session valid although the account cannot be checked")
	}
}
