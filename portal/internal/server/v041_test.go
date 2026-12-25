package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"nasportal/internal/config"
	"nasportal/internal/mock"
	"nasportal/internal/totp"
)

func newTestServerWith(t *testing.T, mutate func(*config.Config)) *httptest.Server {
	t.Helper()
	cfg, err := config.Parse(config.Example())
	if err != nil {
		t.Fatal(err)
	}
	mutate(&cfg)
	s := New(cfg, mock.New(cfg), fstest.MapFS{"index.html": {Data: []byte("x")}}, Options{Version: "test"})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	s.Run(ctx)
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return ts
}

// setupTOTP runs start + confirm and returns the secret and recovery codes.
func setupTOTP(t *testing.T, c *client, h map[string]string) ([]byte, []string) {
	t.Helper()
	r, m := c.do("POST", "/api/account/totp/start", "{}", h)
	if r.StatusCode != 200 || !strings.HasPrefix(m["uri"].(string), "otpauth://totp/") || !strings.HasPrefix(m["svg"].(string), "<svg") {
		t.Fatalf("start: %d %v", r.StatusCode, m)
	}
	secret, err := totp.DecodeSecret(m["secret"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if r, m := c.do("POST", "/api/account/totp/confirm", `{"code":"000000"}`, h); r.StatusCode != 403 || m["code"] != "denied" {
		t.Fatalf("wrong confirm code: %d %v", r.StatusCode, m)
	}
	code := totp.Code(secret, totp.Step(time.Now().Unix()))
	r, m = c.do("POST", "/api/account/totp/confirm", `{"code":"`+code+`"}`, h)
	if r.StatusCode != 200 {
		t.Fatalf("confirm: %d %v", r.StatusCode, m)
	}
	var codes []string
	for _, x := range m["recovery_codes"].([]any) {
		codes = append(codes, x.(string))
	}
	if len(codes) != 10 {
		t.Fatalf("recovery codes: %v", codes)
	}
	return secret, codes
}

func TestTOTPLogin(t *testing.T) {
	ts, srv := newTestServer(t)
	c := &client{t: t, base: ts.URL}
	c.login("admin", "admin")
	h := map[string]string{csrfHeader: c.csrf, "Origin": ts.URL}
	if r, m := c.do("GET", "/api/account/totp", "", nil); r.StatusCode != 200 || m["enabled"] != false || m["required"] != false {
		t.Fatalf("status: %v", m)
	}
	secret, codes := setupTOTP(t, c, h)
	if _, m := c.do("GET", "/api/account/totp", "", nil); m["enabled"] != true || m["recovery_left"].(float64) != 10 {
		t.Fatalf("status after setup: %v", m)
	}
	if r, _ := c.do("POST", "/api/account/totp/start", "{}", h); r.StatusCode != 409 {
		t.Fatalf("second setup: %d", r.StatusCode)
	}

	c2 := &client{t: t, base: ts.URL}
	r, m := c2.login("admin", "admin")
	if r.StatusCode != 200 || m["totp_required"] != true || m["ticket"] == "" || c2.cookie != "" || m["csrf"] != nil {
		t.Fatalf("password step: %d %v cookie=%q", r.StatusCode, m, c2.cookie)
	}
	ticket := m["ticket"].(string)
	if r, m := c2.do("POST", "/api/login/totp", `{"ticket":"`+ticket+`","code":"123456"}`, nil); r.StatusCode != 401 || m["code"] != "bad_code" {
		t.Fatalf("wrong code: %d %v", r.StatusCode, m)
	}
	if r, m := c2.do("POST", "/api/login/totp", `{"ticket":"nope","code":"123456"}`, nil); r.StatusCode != 401 || m["code"] != "ticket_invalid" {
		t.Fatalf("bad ticket: %d %v", r.StatusCode, m)
	}
	next := totp.Code(secret, totp.Step(time.Now().Unix())+1)
	r, m = c2.do("POST", "/api/login/totp", `{"ticket":"`+ticket+`","code":"`+next+`"}`, nil)
	if r.StatusCode != 200 || m["factor"] != "totp" || m["csrf"] == nil {
		t.Fatalf("second step: %d %v", r.StatusCode, m)
	}
	var cookie string
	for _, ck := range r.Cookies() {
		if ck.Name == cookieName {
			cookie = ck.Value
		}
	}
	c2.cookie, c2.csrf = cookie, m["csrf"].(string)
	if r, _ := c2.do("GET", "/api/system", "", nil); r.StatusCode != 200 {
		t.Fatalf("session after 2FA: %d", r.StatusCode)
	}
	if r, _ := c2.do("POST", "/api/login/totp", `{"ticket":"`+ticket+`","code":"`+next+`"}`, nil); r.StatusCode != 401 {
		t.Fatalf("ticket reused: %d", r.StatusCode)
	}

	srv.ipLimit.Reset("ip:127.0.0.1") // successes no longer reset the IP counter (P1-2); the test made failures
	c3 := &client{t: t, base: ts.URL}
	_, m = c3.login("admin", "admin")
	r, m = c3.do("POST", "/api/login/totp", `{"ticket":"`+m["ticket"].(string)+`","code":"`+strings.ToUpper(codes[0])+`"}`, nil)
	if r.StatusCode != 200 || m["factor"] != "recovery" || m["recovery_left"].(float64) != 9 {
		t.Fatalf("recovery login: %d %v", r.StatusCode, m)
	}
	_, m = c3.login("admin", "admin")
	if r, _ := c3.do("POST", "/api/login/totp", `{"ticket":"`+m["ticket"].(string)+`","code":"`+codes[0]+`"}`, nil); r.StatusCode != 401 {
		t.Fatalf("recovery code reused: %d", r.StatusCode)
	}

	_, m = c.do("GET", "/api/audit", "", nil)
	a := dump(m)
	if !strings.Contains(a, `"action":"login.password"`) || !strings.Contains(a, `"factor":"recovery"`) ||
		strings.Contains(a, codes[0]) || strings.Contains(a, next) || !strings.Contains(a, `"action":"totp.confirm"`) {
		t.Fatalf("audit: %s", a)
	}
	_, m = c.do("GET", "/api/events?range=24h&kind=login&fresh=1", "", nil)
	if e := dump(m); !strings.Contains(e, `"factor":"totp"`) || strings.Contains(e, "login.password") {
		t.Fatalf("timeline: %s", e)
	}

	if r, _ := c.do("POST", "/api/account/totp/disable", `{"password":"falsch","code":"`+codes[1]+`"}`, h); r.StatusCode != 403 {
		t.Fatalf("disable with wrong password: %d", r.StatusCode)
	}
	if r, m := c.do("POST", "/api/account/totp/disable", `{"password":"admin","code":"`+codes[1]+`"}`, h); r.StatusCode != 200 {
		t.Fatalf("disable: %d %v", r.StatusCode, m)
	}
	c4 := &client{t: t, base: ts.URL}
	if _, m := c4.login("admin", "admin"); m["totp_required"] != nil || c4.cookie == "" {
		t.Fatalf("login after disable: %v", m)
	}
}

func TestTOTPRequiredGroup(t *testing.T) {
	ts := newTestServerWith(t, func(c *config.Config) { c.Auth.TOTPRequiredGroups = []string{"administrators"} })
	c := &client{t: t, base: ts.URL}
	r, m := c.login("admin", "admin")
	if r.StatusCode != 200 || m["totp_setup_required"] != true || c.cookie == "" {
		t.Fatalf("login: %d %v", r.StatusCode, m)
	}
	h := map[string]string{csrfHeader: c.csrf, "Origin": ts.URL}
	if r, m := c.do("GET", "/api/system", "", nil); r.StatusCode != 403 || m["code"] != "totp_setup_required" {
		t.Fatalf("restricted session: %d %v", r.StatusCode, m)
	}
	verify := func() int {
		req, _ := http.NewRequest("GET", ts.URL+"/api/auth/verify", nil)
		req.Header.Set("Cookie", cookieName+"="+c.cookie)
		resp, _ := http.DefaultClient.Do(req)
		resp.Body.Close()
		return resp.StatusCode
	}
	if v := verify(); v != 401 {
		t.Fatalf("verify before setup: %d", v)
	}
	if _, m := c.do("GET", "/api/account/totp", "", nil); m["required"] != true || m["enabled"] != false {
		t.Fatalf("status: %v", m)
	}
	if _, m := c.do("GET", "/api/session", "", nil); m["totp_setup_required"] != true {
		t.Fatalf("session: %v", m)
	}
	setupTOTP(t, c, h)
	if r, _ := c.do("GET", "/api/system", "", nil); r.StatusCode != 200 {
		t.Fatalf("after setup: %d", r.StatusCode)
	}
	if v := verify(); v != 204 {
		t.Fatalf("verify after setup: %d", v)
	}
	if r, m := c.do("POST", "/api/account/totp/disable", `{"password":"admin","code":"x"}`, h); r.StatusCode != 403 || m["code"] != "totp_required" {
		t.Fatalf("disable mandatory: %d %v", r.StatusCode, m)
	}
}

func TestBackupAndRemoveImage(t *testing.T) {
	ts, _ := newTestServer(t)
	c := &client{t: t, base: ts.URL}
	c.login("admin", "admin")
	r, m := c.do("GET", "/api/backup", "", nil)
	rec := m["receive"].([]any)[0].(map[string]any)
	if r.StatusCode != 200 || rec["name"] != "Remote" || rec["account"] != "nas2-backup" || rec["size"] == nil ||
		rec["snapshots"].(map[string]any)["share"] != "Backup-Remote" || m["send"].(map[string]any)["configured"] != true {
		t.Fatalf("sicherung: %d %v", r.StatusCode, m)
	}
	h := map[string]string{csrfHeader: c.csrf, "Origin": ts.URL}
	r, m = c.do("POST", "/api/catalog/uptime-kuma/remove", `{"delete_data":true,"confirm":"uptime-kuma","remove_image":true}`, h)
	if r.StatusCode != 200 {
		t.Fatalf("remove: %d %v", r.StatusCode, m)
	}
	if out := waitJob(t, c, m["job"].(string)); !strings.Contains(dump(out["lines"]), "image removed: louislam/uptime-kuma:2.5.12") {
		t.Fatalf("job: %v", out["lines"])
	}
}

func TestLoginRemember(t *testing.T) {
	ts, _ := newTestServer(t)
	for _, tc := range []struct {
		body     string
		remember bool
	}{
		{`{"username":"admin","password":"admin"}`, false},
		{`{"username":"admin","password":"admin","remember":true}`, true},
	} {
		req, _ := http.NewRequest("POST", ts.URL+"/api/login", strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		var ck *http.Cookie
		for _, c := range resp.Cookies() {
			if strings.HasSuffix(c.Name, "nasportal_sid") {
				ck = c
			}
		}
		if resp.StatusCode != 200 || ck == nil {
			t.Fatalf("login %s: %d %v", tc.body, resp.StatusCode, resp.Cookies())
		}
		if tc.remember && ck.MaxAge < 300*24*3600 || !tc.remember && ck.MaxAge != 0 {
			t.Fatalf("remember=%v: cookie MaxAge %d", tc.remember, ck.MaxAge)
		}
	}
}
