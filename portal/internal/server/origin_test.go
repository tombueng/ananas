package server

// Sign-in origin rules: enforcement at login, on every request, at the verification
// endpoint and for app sign-in, plus the self-lock-out checks.

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"nasportal/internal/model"
	"nasportal/internal/priv"
	"nasportal/internal/totp"
)

const (
	ipInternet = "203.0.113.111"
	ipTunnel   = "10.213.218.2"
	ipLAN      = "192.168.1.30"
)

// from adds the address a proxy on this machine reports (like nginx auth_request over loopback).
func from(ip string, h map[string]string) map[string]string {
	m := map[string]string{"X-Real-IP": ip}
	for k, v := range h {
		m[k] = v
	}
	return m
}

func loginFrom(t *testing.T, base, user, pass, ip string) (*client, *http.Response, map[string]any) {
	t.Helper()
	c := &client{t: t, base: base}
	resp, m := c.do("POST", "/api/login", `{"username":"`+user+`","password":"`+pass+`"}`, from(ip, nil))
	for _, ck := range resp.Cookies() {
		if ck.Name == cookieName {
			c.cookie = ck.Value
		}
	}
	if v, ok := m["csrf"].(string); ok {
		c.csrf = v
	}
	return c, resp, m
}

// newAnna creates an administrator "anna": new users get the default rule.
func newAnna(t *testing.T, ts *httptest.Server) (*client, map[string]string) {
	t.Helper()
	admin := &client{t: t, base: ts.URL}
	admin.login("admin", "admin")
	h := map[string]string{csrfHeader: admin.csrf, "Origin": ts.URL}
	if r, _ := admin.do("POST", "/api/accounts/users", `{"name":"anna","full_name":"Anna","password":"lang-genug-123","groups":["administrators"]}`, h); r.StatusCode != 200 {
		t.Fatalf("create: %d", r.StatusCode)
	}
	return admin, h
}

func auditActions(srv *Server, ctxUser string) []model.AuditEntry {
	e, _ := srv.src.AuditTail(testCtx(ctxUser), 200)
	return e
}

func TestOriginNewUserDefaultAndRefusal(t *testing.T) {
	ts, srv := newTestServer(t)
	admin, h := newAnna(t, ts)

	_, m := admin.do("GET", "/api/accounts", "", nil)
	var rule map[string]any
	for _, u := range m["users"].([]any) {
		if u.(map[string]any)["name"] == "anna" {
			rule, _ = u.(map[string]any)["origin"].(map[string]any)
		}
	}
	if rule == nil || len(rule["allowed"].([]any)) != 1 || rule["allowed"].([]any)[0] != "lan" {
		t.Fatalf("default rule of a new user: %v", rule)
	}

	if _, r, _ := loginFrom(t, ts.URL, "anna", "lang-genug-123", ipLAN); r.StatusCode != 200 {
		t.Fatalf("lan: %d", r.StatusCode)
	}
	_, wrong, wm := loginFrom(t, ts.URL, "anna", "falsches-passwort", ipInternet)
	for _, ip := range []string{ipInternet, ipTunnel} {
		_, r, m := loginFrom(t, ts.URL, "anna", "lang-genug-123", ip)
		if r.StatusCode != 401 || m["code"] != "bad_credentials" || m["error"] != wm["error"] || r.StatusCode != wrong.StatusCode {
			t.Fatalf("%s: %d %v (wrong password: %d %v)", ip, r.StatusCode, m, wrong.StatusCode, wm)
		}
		if m["csrf"] != nil || m["totp_required"] != nil || m["ticket"] != nil {
			t.Errorf("%s: answer reveals more: %v", ip, m)
		}
	}
	found := 0
	for _, e := range auditActions(srv, "admin") {
		if e.Action == "origin.rejected" && e.Params["user"] == "anna" {
			found++
			if e.Params["class"] != "internet" && e.Params["class"] != "tunnel" {
				t.Errorf("class missing: %v", e.Params)
			}
			if e.Params["address"] != ipInternet && e.Params["address"] != ipTunnel {
				t.Errorf("address missing: %v", e.Params)
			}
		}
	}
	if found != 2 {
		t.Errorf("%d audit entries, want 2", found)
	}

	if r, m := admin.do("POST", "/api/accounts/users/anna/herkunft", `{"allowed":["lan","tunnel"],"exceptions":[]}`, h); r.StatusCode != 200 {
		t.Fatalf("set: %d %v", r.StatusCode, m)
	}
	if _, r, _ := loginFrom(t, ts.URL, "anna", "lang-genug-123", ipTunnel); r.StatusCode != 200 {
		t.Errorf("tunnel after allowing: %d", r.StatusCode)
	}
	if _, r, _ := loginFrom(t, ts.URL, "anna", "lang-genug-123", ipInternet); r.StatusCode != 401 {
		t.Errorf("internet: %d", r.StatusCode)
	}
	if r, _ := admin.do("POST", "/api/accounts/users/anna/herkunft", `{"allowed":["lan"],"exceptions":["203.0.113.0/24"]}`, h); r.StatusCode != 200 {
		t.Fatalf("exception: %d", r.StatusCode)
	}
	if _, r, _ := loginFrom(t, ts.URL, "anna", "lang-genug-123", "203.0.113.5"); r.StatusCode != 200 {
		t.Errorf("exception: %d", r.StatusCode)
	}
	if _, r, _ := loginFrom(t, ts.URL, "anna", "lang-genug-123", "198.51.100.1"); r.StatusCode != 401 {
		t.Errorf("outside the exception: %d", r.StatusCode)
	}
	for _, body := range []string{`{"allowed":["mond"],"exceptions":[]}`, `{"allowed":[],"exceptions":[]}`, `{"allowed":["lan"],"exceptions":["kein netz"]}`} {
		if r, _ := admin.do("POST", "/api/accounts/users/anna/herkunft", body, h); r.StatusCode != 400 {
			t.Errorf("%s: %d", body, r.StatusCode)
		}
	}
}

func TestOriginMigrationNoEntryMeansAll(t *testing.T) {
	ts, _ := newTestServer(t)
	for _, ip := range []string{ipLAN, ipTunnel, ipInternet} {
		if _, r, _ := loginFrom(t, ts.URL, "admin", "admin", ip); r.StatusCode != 200 {
			t.Errorf("admin from %s: %d", ip, r.StatusCode)
		}
	}
}

func TestOriginSessionEndsOnChangedAddress(t *testing.T) {
	ts, srv := newTestServer(t)
	_, _ = newAnna(t, ts)
	srv.accounts.ttl = time.Millisecond

	a, r, _ := loginFrom(t, ts.URL, "anna", "lang-genug-123", ipLAN)
	if r.StatusCode != 200 {
		t.Fatal(r.StatusCode)
	}
	if resp, m := a.do("GET", "/api/origin", "", from(ipLAN, nil)); resp.StatusCode != 200 || m["class"] != "lan" || m["signed_in_from"] != "lan" {
		t.Fatalf("herkunft: %d %v", resp.StatusCode, m)
	}
	if resp, _ := a.do("GET", "/api/system", "", from("192.168.1.77", nil)); resp.StatusCode != 200 {
		t.Fatalf("same class: %d", resp.StatusCode)
	}
	time.Sleep(5 * time.Millisecond)
	if resp, _ := a.do("GET", "/api/system", "", from(ipInternet, nil)); resp.StatusCode != 401 {
		t.Fatalf("internet: %d", resp.StatusCode)
	}
	time.Sleep(5 * time.Millisecond)
	if resp, _ := a.do("GET", "/api/system", "", from(ipLAN, nil)); resp.StatusCode != 401 {
		t.Fatalf("session must be invalid for good: %d", resp.StatusCode)
	}
	ended := false
	for _, e := range auditActions(srv, "admin") {
		if e.Action == "origin.session_ended" && e.Params["user"] == "anna" && e.Params["class"] == "internet" && e.Params["address"] == ipInternet {
			ended = true
		}
	}
	if !ended {
		t.Error("audit entry for the ended session missing")
	}
}

func TestOriginRuleChangeEndsSession(t *testing.T) {
	ts, srv := newTestServer(t)
	admin, h := newAnna(t, ts)
	srv.accounts.ttl = time.Hour
	if r, _ := admin.do("POST", "/api/accounts/users/anna/herkunft", `{"allowed":["lan","internet"],"exceptions":[]}`, h); r.StatusCode != 200 {
		t.Fatal(r.StatusCode)
	}
	a, r, _ := loginFrom(t, ts.URL, "anna", "lang-genug-123", ipInternet)
	if r.StatusCode != 200 {
		t.Fatalf("login: %d", r.StatusCode)
	}
	if resp, _ := a.do("GET", "/api/system", "", from(ipInternet, nil)); resp.StatusCode != 200 {
		t.Fatalf("before: %d", resp.StatusCode)
	}
	if r, _ := admin.do("POST", "/api/accounts/users/anna/herkunft", `{"allowed":["lan"],"exceptions":[]}`, h); r.StatusCode != 200 {
		t.Fatal(r.StatusCode)
	}
	if resp, _ := a.do("GET", "/api/system", "", from(ipInternet, nil)); resp.StatusCode != 401 {
		t.Fatalf("after: %d", resp.StatusCode)
	}
}

func TestOriginForwardingHeadersOnlyFromLoopback(t *testing.T) {
	mk := func(remote, real, xff string) *http.Request {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = remote
		if real != "" {
			r.Header.Set("X-Real-IP", real)
		}
		if xff != "" {
			r.Header.Set("X-Forwarded-For", xff)
		}
		return r
	}
	_, srv := newTestServer(t)
	for name, c := range map[string]struct {
		r    *http.Request
		ip   string
		want string
	}{
		"internet peer cannot claim lan":     {mk("203.0.113.111:5000", ipLAN, ipLAN), "203.0.113.111", "internet"},
		"lan peer cannot claim a class":      {mk("192.168.1.9:5000", ipInternet, ""), "192.168.1.9", "lan"},
		"loopback peer: X-Real-IP counts":    {mk("127.0.0.1:5000", ipInternet, ""), ipInternet, "internet"},
		"loopback peer: last XFF entry":      {mk("127.0.0.1:5000", "", ipLAN+", "+ipInternet), ipInternet, "internet"},
		"loopback peer: junk header ignored": {mk("127.0.0.1:5000", "kein-ip", ""), "127.0.0.1", "lan"},
		"loopback without header is the lan": {mk("[::1]:5000", "", ""), "::1", "lan"},
		"tunnel peer":                        {mk("10.213.218.2:4000", "", ""), ipTunnel, "tunnel"},
		"ipv4 in ipv6 form":                  {mk("[::ffff:203.0.113.111]:1", "", ""), "203.0.113.111", "internet"},
	} {
		if got := clientIP(c.r); got != c.ip {
			t.Errorf("%s: clientIP %q, want %q", name, got, c.ip)
		}
		if got := string(srv.class(c.r)); got != c.want {
			t.Errorf("%s: class %q, want %q", name, got, c.want)
		}
	}
}

func TestOriginSelfLockoutRefused(t *testing.T) {
	ts, _ := newTestServer(t)
	admin := &client{t: t, base: ts.URL}
	admin.login("admin", "admin")
	h := map[string]string{csrfHeader: admin.csrf, "Origin": ts.URL}
	for _, body := range []string{`{"allowed":["internet"],"exceptions":[]}`, `{"allowed":["tunnel"],"exceptions":["203.0.113.0/24"]}`} {
		r, m := admin.do("POST", "/api/accounts/users/admin/herkunft", body, h)
		if r.StatusCode != 409 || m["code"] != "selbstaussperrung" {
			t.Errorf("%s: %d %v", body, r.StatusCode, m)
		}
	}
	hh := from(ipLAN, h)
	if r, m := admin.do("POST", "/api/accounts/users/admin/herkunft", `{"allowed":["internet"],"exceptions":["`+ipLAN+`"]}`, hh); r.StatusCode != 200 {
		t.Errorf("own address as exception: %d %v", r.StatusCode, m)
	}
	if r, _ := admin.do("GET", "/api/origin", "", from(ipLAN, nil)); r.StatusCode != 200 {
		t.Errorf("still signed in: %d", r.StatusCode)
	}
}

func TestOriginLastLANAdminGuard(t *testing.T) {
	ts, _ := newTestServer(t)
	admin := &client{t: t, base: ts.URL}
	admin.login("admin", "admin")
	h := map[string]string{csrfHeader: admin.csrf, "Origin": ts.URL}
	post := func(user, body string) int {
		r, _ := admin.do("POST", "/api/accounts/users/"+user+"/herkunft", body, h)
		return r.StatusCode
	}
	internet := `{"allowed":["internet"],"exceptions":["127.0.0.1"]}`
	if c := post("alice", internet); c != 200 {
		t.Fatalf("alice: %d", c)
	}
	if c := post("wartung", internet); c != 200 {
		t.Fatalf("wartung: %d", c)
	}
	if c := post("admin", internet); c != 409 {
		t.Fatalf("last administrator in the lan: %d", c)
	}
	if c := post("niemand", `{"allowed":["lan"],"exceptions":[]}`); c != 404 {
		t.Errorf("unknown user: %d", c)
	}
}

func TestOriginDefaultForNewUsers(t *testing.T) {
	ts, _ := newTestServer(t)
	admin := &client{t: t, base: ts.URL}
	admin.login("admin", "admin")
	h := map[string]string{csrfHeader: admin.csrf, "Origin": ts.URL}
	if r, _ := admin.do("POST", "/api/accounts/origin-default", `{"allowed":["lan","tunnel"],"exceptions":[]}`, h); r.StatusCode != 200 {
		t.Fatal(r.StatusCode)
	}
	admin.do("POST", "/api/accounts/users", `{"name":"berta","full_name":"Berta","password":"lang-genug-123","groups":["administrators"]}`, h)
	_, m := admin.do("GET", "/api/accounts", "", nil)
	if v, _ := m["origin_default"].(map[string]any); v == nil || len(v["allowed"].([]any)) != 2 {
		t.Errorf("default: %v", m["origin_default"])
	}
	for _, u := range m["users"].([]any) {
		if u.(map[string]any)["name"] == "berta" {
			if r, _ := u.(map[string]any)["origin"].(map[string]any); r == nil || len(r["allowed"].([]any)) != 2 {
				t.Errorf("berta: %v", r)
			}
		}
	}
	if r, _ := admin.do("POST", "/api/accounts/origin-default", `{"allowed":[],"exceptions":[]}`, h); r.StatusCode != 400 {
		t.Errorf("empty default: %d", r.StatusCode)
	}
}

func TestOriginVerifyEndpoint(t *testing.T) {
	ts, _ := newTestServer(t)
	_, _ = newAnna(t, ts)
	a, r, _ := loginFrom(t, ts.URL, "anna", "lang-genug-123", ipLAN)
	if r.StatusCode != 200 {
		t.Fatal(r.StatusCode)
	}
	// nginx with X-Real-IP: the real address counts
	if resp, _ := a.do("GET", "/api/auth/verify", "", from(ipLAN, nil)); resp.StatusCode != 204 {
		t.Errorf("lan: %d", resp.StatusCode)
	}
	if resp, _ := a.do("GET", "/api/auth/verify", "", from(ipInternet, nil)); resp.StatusCode != 401 {
		t.Errorf("internet: %d", resp.StatusCode)
	}
	if resp, _ := a.do("GET", "/api/auth/verify", "", from(ipLAN, nil)); resp.StatusCode != 401 {
		t.Errorf("after: %d", resp.StatusCode)
	}
	b, _, _ := loginFrom(t, ts.URL, "anna", "lang-genug-123", ipLAN)
	if resp, _ := b.do("GET", "/api/auth/verify", "", nil); resp.StatusCode != 204 {
		t.Errorf("no header: %d", resp.StatusCode)
	}
}

func TestOriginTOTPStep(t *testing.T) {
	ts, _ := newTestServer(t)
	admin, h := newAnna(t, ts)
	if r, _ := admin.do("POST", "/api/accounts/users/anna/herkunft", `{"allowed":["lan","internet"],"exceptions":[]}`, h); r.StatusCode != 200 {
		t.Fatal(r.StatusCode)
	}
	a, r, _ := loginFrom(t, ts.URL, "anna", "lang-genug-123", ipLAN)
	if r.StatusCode != 200 {
		t.Fatal(r.StatusCode)
	}
	ah := map[string]string{csrfHeader: a.csrf, "Origin": ts.URL}
	secret, _ := setupTOTP(t, a, ah)
	_, r, m := loginFrom(t, ts.URL, "anna", "lang-genug-123", ipInternet)
	if r.StatusCode != 200 || m["totp_required"] != true {
		t.Fatalf("password step: %d %v", r.StatusCode, m)
	}
	ticket := m["ticket"].(string)
	admin.do("POST", "/api/accounts/users/anna/herkunft", `{"allowed":["lan"],"exceptions":[]}`, h)
	code := totp.Code(secret, totp.Step(time.Now().Unix())+1)
	c2 := &client{t: t, base: ts.URL}
	resp, m2 := c2.do("POST", "/api/login/totp", `{"ticket":"`+ticket+`","code":"`+code+`"}`, from(ipInternet, nil))
	if resp.StatusCode != 401 || m2["code"] != "bad_credentials" {
		t.Fatalf("second step: %d %v", resp.StatusCode, m2)
	}
	for _, ck := range resp.Cookies() {
		if ck.Name == cookieName {
			t.Error("a session was created")
		}
	}
	if _, r, m := loginFrom(t, ts.URL, "anna", "lang-genug-123", ipInternet); r.StatusCode != 401 || m["totp_required"] != nil {
		t.Errorf("password step after the change: %d %v", r.StatusCode, m)
	}
}

// Apps sign in through the portal: the rule applies to the browser at authorize; token and
// userinfo requests come from the app server and are not judged by the user's origin.
func TestOriginOIDC(t *testing.T) {
	e := newOIDCEnv(t)
	if err := e.src.OriginSet(testCtx("admin"), "admin", model.LoginRule{Allowed: []string{"lan"}, Exceptions: []string{}}); err != nil {
		t.Fatal(err)
	}
	cookie, _ := e.login("admin", "admin", "")
	code := e.code(e.immichAuth(nil), cookie, immichCB)
	tr := e.do("POST", "/oidc/token", "", codeForm(code, immichCB), map[string]string{
		"Authorization": "Basic " + basicAuth("immich", e.secrets["immich"]), "X-Real-IP": ipInternet})
	if tr.code != 200 {
		t.Fatalf("token: %d %s", tr.code, tr.body)
	}
	at, _ := tr.json["access_token"].(string)
	if ui := e.do("GET", "/oidc/userinfo", "", nil, map[string]string{"Authorization": "Bearer " + at, "X-Real-IP": ipInternet}); ui.code != 200 {
		t.Fatalf("userinfo from another class: %d %s", ui.code, ui.body)
	}
	r := e.do("GET", e.immichAuth(nil), cookie, nil, map[string]string{"X-Real-IP": ipInternet})
	if loc := r.location(); r.code != http.StatusFound || loc.Path != "/login" || loc.Query().Get("code") != "" {
		t.Fatalf("authorize from the internet: %d %s", r.code, r.hdr.Get("Location"))
	}
}

func basicAuth(id, secret string) string {
	return strings.TrimSpace(base64Std(url.QueryEscape(id) + ":" + url.QueryEscape(secret)))
}

func base64Std(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func testCtx(user string) context.Context {
	return priv.WithActor(context.Background(), model.Actor{User: user, IP: "127.0.0.1"})
}

func TestTunnelAccessAPI(t *testing.T) {
	ts, srv := newTestServer(t)
	admin := &client{t: t, base: ts.URL}
	admin.login("admin", "admin")
	h := map[string]string{csrfHeader: admin.csrf, "Origin": ts.URL}
	r, st := admin.do("GET", "/api/tunnel-access", "", nil)
	if r.StatusCode != 200 || st["state"] != "not_prepared" || st["preparable"] != true || st["available"] != false || st["technology"] == "" {
		t.Fatalf("not prepared: %d %v", r.StatusCode, st)
	}
	if r, _ := admin.do("POST", "/api/tunnel-access/apply", `{"level":"all"}`, h); r.StatusCode != 409 {
		t.Errorf("apply before preparing: %d", r.StatusCode)
	}
	if r, _ := anonDo(t, ts, "POST", "/api/tunnel-access/prepare"); r.StatusCode != 401 {
		t.Errorf("prepare without session: %d", r.StatusCode)
	}
	if r, _ := admin.do("POST", "/api/tunnel-access/prepare", `{}`, map[string]string{"Origin": ts.URL}); r.StatusCode != 403 {
		t.Errorf("prepare without CSRF token: %d", r.StatusCode)
	}
	if r, m := admin.do("POST", "/api/tunnel-access/prepare", `{}`, h); r.StatusCode != 200 || m["loaded"] != true {
		t.Fatalf("prepare: %d %v", r.StatusCode, m)
	}
	r, st = admin.do("GET", "/api/tunnel-access", "", nil)
	if r.StatusCode != 200 || st["level"] != "backup_only" || st["available"] != true || st["state"] != "ok" || st["pending"] != nil {
		t.Fatalf("status: %d %v", r.StatusCode, st)
	}
	rules := st["rules"].(map[string]any)
	if rules["backup_only"] != "" || !strings.Contains(rules["portal_and_apps"].(string), "tcp dport") || !strings.Contains(rules["all"].(string), "accept") {
		t.Errorf("rules: %v", rules)
	}
	if r, m := admin.do("POST", "/api/tunnel-access/preview", `{"level":"all"}`, h); r.StatusCode != 200 || !strings.Contains(m["rules"].(string), "flush chain") {
		t.Fatalf("preview: %d %v", r.StatusCode, m)
	}
	if _, st := admin.do("GET", "/api/tunnel-access", "", nil); st["pending"] != nil {
		t.Fatal("a preview must not change anything")
	}
	if r, _ := admin.do("POST", "/api/tunnel-access/preview", `{"level":"alles-und-mehr"}`, h); r.StatusCode != 400 {
		t.Errorf("unknown level: %d", r.StatusCode)
	}
	r, ap := admin.do("POST", "/api/tunnel-access/apply", `{"level":"portal_and_apps"}`, from(ipTunnel, h))
	if r.StatusCode != 200 || ap["token"] == "" {
		t.Fatalf("apply: %d %v", r.StatusCode, ap)
	}
	pend := ap["pending"].(map[string]any)
	body := `{"id":"` + pend["id"].(string) + `","token":"` + ap["token"].(string) + `"}`
	if r, _ := admin.do("POST", "/api/tunnel-access/apply", `{"level":"all"}`, h); r.StatusCode != 409 {
		t.Errorf("second change while one is waiting: %d", r.StatusCode)
	}
	if r, _ := admin.do("POST", "/api/tunnel-access/confirm", `{"id":"`+pend["id"].(string)+`","token":"falsch"}`, from(ipTunnel, h)); r.StatusCode != 401 && r.StatusCode != 403 {
		t.Errorf("wrong token: %d", r.StatusCode)
	}
	if r, _ := admin.do("POST", "/api/tunnel-access/confirm", body, h); r.StatusCode == 200 {
		t.Error("confirmed from the lan although applied through the tunnel")
	}
	if r, _ := admin.do("POST", "/api/tunnel-access/confirm", body, from(ipTunnel, h)); r.StatusCode != 200 {
		t.Fatalf("confirm: %d", r.StatusCode)
	}
	if _, st := admin.do("GET", "/api/tunnel-access", "", nil); st["level"] != "portal_and_apps" || st["pending"] != nil {
		t.Errorf("after confirmation: %v", st)
	}
	_, ap = admin.do("POST", "/api/tunnel-access/apply", `{"level":"all"}`, h)
	id := ap["pending"].(map[string]any)["id"].(string)
	if r, _ := admin.do("POST", "/api/tunnel-access/revert", `{"id":"`+id+`"}`, h); r.StatusCode != 200 {
		t.Fatalf("revert: %d", r.StatusCode)
	}
	if _, st := admin.do("GET", "/api/tunnel-access", "", nil); st["level"] != "portal_and_apps" {
		t.Errorf("after the revert: %v", st)
	}
	seen := map[string]bool{}
	for _, e := range auditActions(srv, "admin") {
		seen[e.Action] = true
	}
	for _, a := range []string{"tunnel.prepare", "tunnel.apply", "tunnel.confirm", "tunnel.revert"} {
		if !seen[a] {
			t.Errorf("audit entry %s missing", a)
		}
	}
	anon := &client{t: t, base: ts.URL}
	if r, _ := anon.do("GET", "/api/tunnel-access", "", nil); r.StatusCode != 401 {
		t.Errorf("anonymous: %d", r.StatusCode)
	}
}

func anonDo(t *testing.T, ts *httptest.Server, method, path string) (*http.Response, map[string]any) {
	c := &client{t: t, base: ts.URL}
	return c.do(method, path, "{}", map[string]string{"Origin": ts.URL})
}
