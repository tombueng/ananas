package server

// Standard users and app sign-in (oidc.allow_standard_users): a regular account signs in to an app
// only when the app names it, never gets into the portal, and loses access when the account,
// the switch or the app policy changes.

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"nasportal/internal/config"
	"nasportal/internal/totp"
)

const (
	famCB   = "https://fam.example.org/cb"
	stdPass = "ein-langes-Passwort-1"
)

// stdEnv is the OIDC test server with the main switch and a set of apps and accounts.
type stdEnv struct {
	*oidcEnv
}

func stdAuth(e *oidcEnv, client string, extra map[string]string) string {
	p := map[string]string{"client_id": client, "redirect_uri": famCB, "response_type": "code",
		"scope": "openid profile email groups", "state": "s1", "nonce": "n1"}
	for k, v := range extra {
		p[k] = v
	}
	return authorizeURL(e.iss, p)
}

func newStdEnv(t *testing.T, on, tenants bool) *stdEnv {
	t.Helper()
	e := newOIDCEnvWith(t, func(cfg *config.Config) {
		cfg.OIDC.AllowStandardUsers = on
		cfg.Tenants.Enabled = tenants
		dir := cfg.Server.StateDir
		add := func(c config.OIDCClient) {
			writeSecret(t, dir+"/"+c.ID+".secret")
			c.SecretFile = dir + "/" + c.ID + ".secret"
			c.RedirectURIs = []string{famCB}
			cfg.OIDC.Clients = append(cfg.OIDC.Clients, c)
		}
		add(config.OIDCClient{ID: "fam", AllowedUsers: []string{"ANNA"}})                     // a login, other case
		add(config.OIDCClient{ID: "grp", AllowedGroups: []string{"familie"}})                 // a group
		add(config.OIDCClient{ID: "admg", AllowedGroups: []string{"administrators", "sudo"}}) // admin groups only
		add(config.OIDCClient{ID: "closed"})                                                  // no list at all
		add(config.OIDCClient{ID: "mfa", AllowedUsers: []string{"anna"}, MFA: "always"})      // second factor
		add(config.OIDCClient{ID: "ten", AllowedUsers: []string{"anna"}, AllowedTenants: []string{"meier"}})
		add(config.OIDCClient{ID: "usr", AllowedGroups: []string{"users"}}) // the primary group of everybody
		add(config.OIDCClient{ID: "everyone", AllowedUsers: []string{"anna", "bob", "svc", "low", "high", "edge1", "edge2", "lena", "kai", "ex"}})
	})
	for _, id := range []string{"fam", "grp", "admg", "closed", "mfa", "ten", "usr", "everyone"} {
		e.secrets[id] = id + "-geheimnis-0123456789"
	}
	m := e.src
	m.TestAddGroup("familie")
	m.TestAddGroup("t-kunde") // looks like a tenant group
	m.TestAddLogin("anna", 1100, stdPass, []string{"users", "familie"})
	m.TestAddLogin("bob", 1101, stdPass, []string{"users"})
	m.TestAddLogin("svc", 999, stdPass, []string{"users"})     // system account
	m.TestAddLogin("low", 998, stdPass, []string{"users"})     // below the regular range
	m.TestAddLogin("high", 60000, stdPass, []string{"users"})  // above it (Debian system accounts)
	m.TestAddLogin("edge1", 1000, stdPass, []string{"users"})  // first regular UID
	m.TestAddLogin("edge2", 59999, stdPass, []string{"users"}) // last regular UID
	m.TestAddLogin("lena", 1102, stdPass, []string{"users"})
	m.TestSetLocked("lena", true)
	m.TestAddLogin("ex", 1103, stdPass, []string{"users"})
	m.TestExpire("ex")
	m.TestAddLogin("kai", 1104, stdPass, []string{"users", "t-kunde"}) // tenant-shaped group, tenants may be off
	return &stdEnv{e}
}

// apiLogin posts /api/login and returns status, body and the cookies.
func (e *oidcEnv) apiLogin(user, pass, target string) (int, map[string]any, []*http.Cookie) {
	e.t.Helper()
	b, _ := json.Marshal(map[string]string{"username": user, "password": pass, "target": target})
	return e.postJSON("/api/login", b, nil)
}

func (e *oidcEnv) postJSON(path string, b []byte, cookies []*http.Cookie) (int, map[string]any, []*http.Cookie) {
	e.t.Helper()
	req, _ := http.NewRequest("POST", e.iss+path, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", e.iss)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	res, err := e.hc.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	var m map[string]any
	_ = json.NewDecoder(res.Body).Decode(&m)
	return res.StatusCode, m, res.Cookies()
}

func cookieNamed(cs []*http.Cookie, name string) *http.Cookie {
	for _, c := range cs {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// doCookies sends a request with arbitrary cookies.
func (e *oidcEnv) doCookies(method, rawURL string, cookies []*http.Cookie, hdr map[string]string) resp {
	e.t.Helper()
	if strings.HasPrefix(rawURL, "/") {
		rawURL = e.iss + rawURL
	}
	req, _ := http.NewRequest(method, rawURL, nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	res, err := e.hc.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	buf := new(bytes.Buffer)
	_, _ = buf.ReadFrom(res.Body)
	out := resp{code: res.StatusCode, hdr: res.Header, body: buf.Bytes()}
	_ = json.Unmarshal(out.body, &out.json)
	return out
}

// resetLimits clears the failed-login counters of the test client (every refusal counts as a failure).
func (e *oidcEnv) resetLimits(user string) {
	e.srv.ipLimit.Reset("ip:127.0.0.1")
	e.srv.userLimit.Reset("user:" + strings.ToLower(user))
}

// appLogin signs a standard user in for the target; it fails the test unless the answer is a session.
func (e *oidcEnv) appLogin(user, target string) *http.Cookie {
	e.t.Helper()
	code, m, cs := e.apiLogin(user, stdPass, target)
	c := cookieNamed(cs, appCookieName)
	if code != 200 || c == nil || m["app_only"] != true || m["redirect"] != target {
		e.t.Fatalf("app login %s: %d %v", user, code, m)
	}
	return c
}

func appCookie(c *http.Cookie) []*http.Cookie {
	return []*http.Cookie{{Name: appCookieName, Value: c.Value}}
}

func TestStandardUserSignsInToANamedApp(t *testing.T) {
	e := newStdEnv(t, true, false)
	target := stdAuth(e.oidcEnv, "fam", nil)
	code, m, cs := e.apiLogin("anna", stdPass, target)
	c := cookieNamed(cs, appCookieName)
	if code != 200 || c == nil || m["app_only"] != true || m["redirect"] != target {
		t.Fatalf("login: %d %v", code, m)
	}
	if cookieNamed(cs, cookieName) != nil || m["csrf"] != nil || m["scope"] != nil {
		t.Errorf("app login leaks portal data: %v %v", m, cs)
	}
	if !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/" {
		t.Errorf("cookie attributes: %+v", c)
	}
	r := e.doCookies("GET", target, appCookie(c), nil)
	loc := r.location()
	if r.code != http.StatusFound || !strings.HasPrefix(loc.String(), famCB+"?") || loc.Query().Get("code") == "" {
		t.Fatalf("authorize: %d %s", r.code, r.hdr.Get("Location"))
	}
	tok := e.tokenBasic("fam", e.secrets["fam"], codeForm(loc.Query().Get("code"), famCB))
	if tok.code != 200 {
		t.Fatalf("token: %d %s", tok.code, tok.body)
	}
	idc := verifyRS256(t, e.jwks(), tok.json["id_token"].(string))
	if idc["sub"] != "anna" || idc["preferred_username"] != "anna" || idc["email"] != "anna@example.org" {
		t.Errorf("claims: %v", idc)
	}
	g := groupsOf(idc["groups"])
	if !containsStr(g, "users") || !containsStr(g, "familie") || len(g) != 2 {
		t.Errorf("groups %v: only the real groups of the account", g)
	}
	for _, k := range []string{"tenant", "tenant_role", "permissions"} {
		if idc[k] != nil {
			t.Errorf("claim %s on a standard user: %v", k, idc[k])
		}
	}
	if am := groupsOf(idc["amr"]); len(am) != 1 || am[0] != "pwd" {
		t.Errorf("amr: %v", idc["amr"])
	}
	ui := e.do("GET", "/oidc/userinfo", "", nil, map[string]string{"Authorization": "Bearer " + tok.json["access_token"].(string)})
	if ui.code != 200 || ui.json["sub"] != "anna" {
		t.Errorf("userinfo: %d %s", ui.code, ui.body)
	}
	for _, id := range []string{"grp", "usr"} {
		tg := stdAuth(e.oidcEnv, id, nil)
		cc := e.appLogin("anna", tg)
		if r := e.doCookies("GET", tg, appCookie(cc), nil); r.location().Query().Get("code") == "" {
			t.Errorf("%s: %d %s", id, r.code, r.hdr.Get("Location"))
		}
	}
	r = e.doCookies("GET", "/oidc/logout?client_id=fam", appCookie(c), nil)
	gone := false
	for _, sc := range r.hdr.Values("Set-Cookie") {
		if strings.HasPrefix(sc, appCookieName+"=;") || strings.HasPrefix(sc, appCookieName+"=; ") {
			gone = true
		}
	}
	if !gone {
		t.Errorf("logout did not expire the app cookie: %v", r.hdr.Values("Set-Cookie"))
	}
	if r := e.doCookies("GET", target, appCookie(c), nil); r.location().Path != "/login" {
		t.Errorf("session after logout: %d %s", r.code, r.hdr.Get("Location"))
	}
}

// Refusals (not a standard user, app not naming the account, missing target) answer like a wrong password.
func TestStandardUserRefusals(t *testing.T) {
	e := newStdEnv(t, true, false)
	type tc struct {
		name, user, client string
		target             string // "" = built from client
		ok                 bool
	}
	cases := []tc{
		{"named by login (other case)", "anna", "fam", "", true},
		{"not named", "bob", "fam", "", false},
		{"group the account has", "anna", "grp", "", true},
		{"group the account lacks", "bob", "grp", "", false},
		{"app without any list is closed", "anna", "closed", "", false},
		{"an admin-group list never opens the app", "anna", "admg", "", false},
		{"tenant-restricted app", "anna", "ten", "", false},
		{"primary group users named", "bob", "usr", "", true},
		{"no target at all", "anna", "", "none", false},
		{"target is not the authorize endpoint", "anna", "", e.iss + "/", false},
		{"target on the authorize endpoint of an unknown app", "anna", "nosuch", "", false},
		{"foreign target", "anna", "", "https://evil.example/oidc/authorize?client_id=fam", false},
		{"system account UID 999", "svc", "everyone", "", false},
		{"UID 998", "low", "everyone", "", false},
		{"UID 60000", "high", "everyone", "", false},
		{"UID 1000 (edge)", "edge1", "everyone", "", true},
		{"UID 59999 (edge)", "edge2", "everyone", "", true},
		{"locked account", "lena", "everyone", "", false},
		{"expired account", "ex", "everyone", "", false},
		{"tenant-shaped group, tenants off", "kai", "everyone", "", false},
		{"root", "root", "everyone", "", false},
	}
	for _, c := range cases {
		target := c.target
		switch {
		case target == "none":
			target = ""
		case target == "":
			target = stdAuth(e.oidcEnv, c.client, nil)
		}
		e.resetLimits(c.user)
		code, m, cs := e.apiLogin(c.user, stdPass, target)
		if c.ok {
			if code != 200 || cookieNamed(cs, appCookieName) == nil || m["app_only"] != true {
				t.Errorf("%s: want a session, got %d %v", c.name, code, m)
			}
			continue
		}
		if code != 401 || m["code"] != "bad_credentials" || len(cs) != 0 {
			t.Errorf("%s: want 401 bad_credentials without a cookie, got %d %v %v", c.name, code, m, cs)
		}
	}
	// the refusal is no oracle: the same answer as for a wrong password
	e.resetLimits("anna")
	c1, m1, _ := e.apiLogin("anna", "falsch-falsch-falsch", stdAuth(e.oidcEnv, "closed", nil))
	c2, m2, _ := e.apiLogin("anna", stdPass, stdAuth(e.oidcEnv, "closed", nil))
	if c1 != c2 || m1["code"] != m2["code"] || m1["error"] != m2["error"] {
		t.Errorf("distinguishable: %d %v / %d %v", c1, m1, c2, m2)
	}
	tf := stdAuth(e.oidcEnv, "fam", nil)
	e.resetLimits("anna")
	cf := e.appLogin("anna", tf)
	for _, id := range []string{"closed", "admg", "ten", "mfa_none"} {
		r := e.doCookies("GET", stdAuth(e.oidcEnv, id, nil), appCookie(cf), nil)
		if id == "mfa_none" {
			continue // unknown app: error page, covered elsewhere
		}
		if r.code != http.StatusFound || !strings.Contains(r.hdr.Get("Location"), "error=access_denied") {
			t.Errorf("authorize %s with a session for fam: %d %s", id, r.code, r.hdr.Get("Location"))
		}
	}
}

// With the main switch off a standard user gets nothing, whatever the lists say.
func TestStandardUserSwitchOff(t *testing.T) {
	e := newStdEnv(t, false, false)
	target := stdAuth(e.oidcEnv, "fam", nil)
	if code, m, cs := e.apiLogin("anna", stdPass, target); code != 401 || m["code"] != "bad_credentials" || len(cs) != 0 {
		t.Errorf("switch off: %d %v %v", code, m, cs)
	}
	sess := e.srv.sessions.CreateApp("anna", []string{"users", "familie"}, false, "pwd")
	r := e.doCookies("GET", target, []*http.Cookie{{Name: appCookieName, Value: sess.Token}}, nil)
	if r.code != http.StatusFound || r.location().Path != "/login" {
		t.Errorf("session with the switch off: %d %s", r.code, r.hdr.Get("Location"))
	}
	cookie, _ := e.login("admin", "admin", "")
	if r := e.do("GET", e.immichAuth(nil), cookie, nil, nil); r.location().Query().Get("code") == "" {
		t.Errorf("admin: %d %s", r.code, r.hdr.Get("Location"))
	}
	on := newStdEnv(t, true, false)
	if on.srv.cfg.OIDC.AllowStandardUsers != true || e.srv.cfg.OIDC.AllowStandardUsers {
		t.Error("switch state")
	}
}

// An app session is never a portal session: every route of the portal refuses it.
func TestAppSessionIsNotAPortalSession(t *testing.T) {
	e := newStdEnv(t, true, false)
	target := stdAuth(e.oidcEnv, "fam", nil)
	c := e.appLogin("anna", target)
	tok := e.tokenBasic("fam", e.secrets["fam"],
		codeForm(e.doCookies("GET", target, appCookie(c), nil).location().Query().Get("code"), famCB))
	at := tok.json["access_token"].(string)

	routes := e.srv.Routes()
	asPortal := []*http.Cookie{{Name: cookieName, Value: c.Value}} // 2. the app token presented as the portal cookie
	n := 0
	for _, p := range routes {
		m, path := pathOf(p)
		if m == "HEAD" || strings.HasPrefix(path, "/oidc/") || strings.HasPrefix(path, "/.well-known/") || containsStr(expectedPublic, p) {
			continue
		}
		hdr := map[string]string{"Origin": e.iss, csrfHeader: "x", "Authorization": "Bearer " + at}
		r := e.doCookies(m, path, appCookie(c), hdr)
		if r.code != 401 || r.json["code"] != "unauthenticated" {
			t.Errorf("%s with the app cookie: %d %s", p, r.code, r.body)
		}
		r = e.doCookies(m, path, asPortal, hdr)
		if r.code != 403 || r.json["code"] != "app_session_only" {
			t.Errorf("%s with the app token as portal cookie: %d %s", p, r.code, r.body)
		}
		n++
	}
	if n < 150 {
		t.Fatalf("only %d routes walked", n)
	}
	for _, cs := range [][]*http.Cookie{appCookie(c), asPortal} {
		if r := e.doCookies("GET", "/api/auth/verify", cs, map[string]string{"Authorization": "Bearer " + at}); r.code != 401 {
			t.Errorf("verify: %d", r.code)
		}
	}
	if r := e.doCookies("GET", "/api/session", appCookie(c), nil); r.code != 401 {
		t.Errorf("session: %d", r.code)
	}
	b, _ := json.Marshal(map[string]string{"username": "admin", "password": "admin"})
	_, _, cs := e.postJSON("/api/login", b, appCookie(c))
	if cc := cookieNamed(cs, appCookieName); cc == nil || cc.MaxAge >= 0 {
		t.Errorf("portal login left the app cookie: %v", cs)
	}
	if r := e.doCookies("GET", target, appCookie(c), nil); r.location().Path != "/login" {
		t.Errorf("app session after a portal login in the same browser: %s", r.hdr.Get("Location"))
	}
	e.resetLimits("anna")
	if code, _, _ := e.apiLogin("anna", stdPass, ""); code != 401 {
		t.Errorf("portal login of a standard user: %d", code)
	}
	if code, _, _ := e.apiLogin("anna", stdPass, e.iss+"/"); code != 401 {
		t.Errorf("portal login of a standard user with a portal target: %d", code)
	}
}

// The second factor works for standard users as for everybody; failures are limited.
func TestStandardUserSecondFactorAndLimits(t *testing.T) {
	e := newStdEnv(t, true, false)
	target := stdAuth(e.oidcEnv, "mfa", nil)

	c := e.appLogin("anna", target)
	r := e.doCookies("GET", target, appCookie(c), nil)
	if r.code != http.StatusFound || r.location().Path != "/login" {
		t.Fatalf("step-up redirect: %d %s", r.code, r.hdr.Get("Location"))
	}
	var step *http.Cookie
	for _, sc := range (&http.Response{Header: r.hdr}).Cookies() {
		if sc.Name == stepUpCookie {
			step = sc
		}
	}
	if step == nil {
		t.Fatalf("no step-up marker: %v", r.hdr.Values("Set-Cookie"))
	}
	_, _, cs := e.apiLogin("anna", stdPass, target)
	c = cookieNamed(cs, appCookieName)
	r = e.doCookies("GET", target, append(appCookie(c), step), nil)
	if r.code != http.StatusForbidden || !strings.Contains(string(r.body), "ask the administrator") {
		t.Errorf("without a second factor: %d %s", r.code, r.body)
	}

	secret := e.src.TestEnableTOTP("anna")
	if secret == "" {
		t.Fatal("cannot enable TOTP")
	}
	raw, _ := totp.DecodeSecret(secret)
	code, m, _ := e.apiLogin("anna", stdPass, target)
	if code != 200 || m["totp_required"] != true || m["ticket"] == nil {
		t.Fatalf("password step: %d %v", code, m)
	}
	tk := m["ticket"].(string)
	b, _ := json.Marshal(map[string]string{"ticket": tk, "code": "000000", "target": target})
	if code, m, _ := e.postJSON("/api/login/totp", b, nil); code != 401 {
		t.Errorf("wrong code: %d %v", code, m)
	}
	_, m, _ = e.apiLogin("anna", stdPass, target)
	tk = m["ticket"].(string)
	good := totp.Code(raw, totp.Step(time.Now().Unix())+1)
	b, _ = json.Marshal(map[string]any{"ticket": tk, "code": good, "target": target, "trust_device": true})
	code, m, cs = e.postJSON("/api/login/totp", b, nil)
	c = cookieNamed(cs, appCookieName)
	if code != 200 || c == nil || m["app_only"] != true || m["redirect"] != target || cookieNamed(cs, cookieName) != nil {
		t.Fatalf("second step: %d %v %v", code, m, cs)
	}
	if m["trusted_until"] != nil {
		t.Errorf("a standard user got a trusted device: %v", m)
	}
	for _, sc := range cs {
		if strings.Contains(sc.Name, "trust") || strings.Contains(sc.Name, "device") {
			t.Errorf("device cookie for a standard user: %v", sc)
		}
	}
	r = e.doCookies("GET", target, appCookie(c), nil)
	if r.location().Query().Get("code") == "" {
		t.Fatalf("authorize with the second factor: %d %s", r.code, r.hdr.Get("Location"))
	}
	tr := e.tokenBasic("mfa", e.secrets["mfa"], codeForm(r.location().Query().Get("code"), famCB))
	idc := verifyRS256(t, e.jwks(), tr.json["id_token"].(string))
	if am := groupsOf(idc["amr"]); !containsStr(am, "otp") || !containsStr(am, "pwd") {
		t.Errorf("amr: %v", idc["amr"])
	}

	limited := false
	for i := 0; i < 30 && !limited; i++ {
		code, _, _ := e.apiLogin("bob", "falsch-falsch-"+string(rune('a'+i)), stdAuth(e.oidcEnv, "usr", nil))
		limited = code == http.StatusTooManyRequests
	}
	if !limited {
		t.Fatal("wrong passwords are not limited")
	}
	if code, _, _ := e.apiLogin("bob", stdPass, stdAuth(e.oidcEnv, "usr", nil)); code != http.StatusTooManyRequests {
		t.Errorf("right password while locked out: %d", code)
	}
}

// The token and userinfo endpoints check the policy again; the grant types stay what they are.
func TestStandardUserTokenAndUserinfoRecheck(t *testing.T) {
	e := newStdEnv(t, true, false)
	target := stdAuth(e.oidcEnv, "fam", nil)
	getCode := func(user string) string {
		c := e.appLogin(user, target)
		r := e.doCookies("GET", target, appCookie(c), nil)
		if r.location().Query().Get("code") == "" {
			t.Fatalf("authorize: %s", r.hdr.Get("Location"))
		}
		return r.location().Query().Get("code")
	}
	redeem := func(code string) resp { return e.tokenBasic("fam", e.secrets["fam"], codeForm(code, famCB)) }
	denied := func(what string, r resp) {
		t.Helper()
		if r.code != 400 || r.json["error"] != "invalid_grant" {
			t.Errorf("%s: %d %s", what, r.code, r.body)
		}
	}

	code := getCode("anna")
	e.srv.cfg.OIDC.AllowStandardUsers = false
	denied("switch off", redeem(code))
	e.srv.cfg.OIDC.AllowStandardUsers = true
	denied("code reuse", redeem(code))

	code = getCode("anna")
	e.src.TestSetLocked("anna", true)
	e.srv.forgetAccount("anna")
	denied("locked", redeem(code))
	e.src.TestSetLocked("anna", false)
	e.srv.forgetAccount("anna")

	code = getCode("anna")
	e.src.TestSetGroups("anna", []string{"users", "administrators"})
	denied("promoted", redeem(code))
	e.src.TestSetGroups("anna", []string{"users", "familie"})
	e.srv.forgetAccount("anna")

	code = getCode("anna")
	cl := append([]config.OIDCClient(nil), e.srv.cfg.OIDC.Clients...)
	for i := range cl {
		if cl[i].ID == "fam" {
			cl[i].AllowedUsers = []string{"bob"}
		}
	}
	e.srv.oidc.SetClients(cl)
	denied("list changed", redeem(code))

	for i := range cl {
		if cl[i].ID == "fam" {
			cl[i].AllowedUsers = []string{"anna"}
		}
	}
	e.srv.oidc.SetClients(cl)
	tk := redeem(getCode("anna"))
	if tk.code != 200 {
		t.Fatalf("token: %d %s", tk.code, tk.body)
	}
	at := tk.json["access_token"].(string)
	ui := func() int {
		return e.do("GET", "/oidc/userinfo", "", nil, map[string]string{"Authorization": "Bearer " + at}).code
	}
	if ui() != 200 {
		t.Fatal("userinfo")
	}
	e.src.TestSetGroups("anna", []string{"users", "administrators"})
	e.srv.forgetAccount("anna")
	if c := ui(); c != 401 {
		t.Errorf("userinfo after promotion: %d", c)
	}
	e.src.TestSetGroups("anna", []string{"users", "familie"})
	e.srv.forgetAccount("anna")
	tk = redeem(getCode("anna"))
	at = tk.json["access_token"].(string)
	e.srv.cfg.OIDC.AllowStandardUsers = false
	e.srv.forgetAccount("anna")
	if c := ui(); c != 401 {
		t.Errorf("userinfo with the switch off: %d", c)
	}
	e.srv.cfg.OIDC.AllowStandardUsers = true

	r := e.tokenBasic("fam", e.secrets["fam"], url.Values{"grant_type": {"refresh_token"}, "refresh_token": {"x"}})
	if r.code != 400 || r.json["error"] != "unsupported_grant_type" {
		t.Errorf("refresh_token grant: %d %s", r.code, r.body)
	}
	if got := groupsOf(e.do("GET", "/.well-known/openid-configuration", "", nil, nil).json["grant_types_supported"]); len(got) != 1 || got[0] != "authorization_code" {
		t.Errorf("grant types: %v", got)
	}
}

// An open app session follows the account: locked, demoted or promoted, it is gone.
func TestStandardUserSessionFollowsTheAccount(t *testing.T) {
	e := newStdEnv(t, true, false)
	target := stdAuth(e.oidcEnv, "fam", nil)
	ok := func(c *http.Cookie) bool {
		return e.doCookies("GET", target, appCookie(c), nil).location().Query().Get("code") != ""
	}
	c := e.appLogin("anna", target)
	if !ok(c) {
		t.Fatal("authorize")
	}
	e.src.TestSetLocked("anna", true)
	e.srv.forgetAccount("anna")
	if ok(c) {
		t.Error("locked account still signs in")
	}
	e.src.TestSetLocked("anna", false)
	c = e.appLogin("anna", target)
	e.src.TestSetGroups("anna", []string{"users", "administrators"})
	e.srv.forgetAccount("anna")
	if ok(c) {
		t.Error("an administrator keeps the app session of its time as a standard user")
	}
	if n := e.srv.sessions.DeleteUserKind("anna", true); n != 0 {
		t.Errorf("%d app sessions left", n)
	}
	e.src.TestSetGroups("anna", []string{"users", "familie"})
	e.srv.forgetAccount("anna")
	tg := stdAuth(e.oidcEnv, "grp", nil)
	c = e.appLogin("anna", tg)
	e.src.TestSetGroups("anna", []string{"users"})
	e.srv.forgetAccount("anna")
	if r := e.doCookies("GET", tg, appCookie(c), nil); !strings.Contains(r.hdr.Get("Location"), "error=access_denied") {
		t.Errorf("group removed: %d %s", r.code, r.hdr.Get("Location"))
	}
}

// Administrators and tenant accounts keep what they had.
func TestStandardUsersDoNotChangeAdminsAndTenants(t *testing.T) {
	e := newStdEnv(t, true, true)
	adm, _ := e.login("admin", "admin", "")
	if r := e.do("GET", stdAuth(e.oidcEnv, "closed", nil), adm, nil, nil); r.location().Query().Get("code") == "" {
		t.Errorf("admin, open app: %s", r.hdr.Get("Location"))
	}
	if r := e.do("GET", stdAuth(e.oidcEnv, "admg", nil), adm, nil, nil); r.location().Query().Get("code") == "" {
		t.Errorf("admin, admin-group app: %s", r.hdr.Get("Location"))
	}
	code, m, cs := e.apiLogin("admin", "admin", "")
	if code != 200 || cookieNamed(cs, cookieName) == nil || m["app_only"] != nil || m["csrf"] == nil {
		t.Errorf("admin login: %d %v", code, m)
	}
	ben, _ := e.login("meier.ben", pwBen, "")
	e.src.TestAddGroup("noop")
	for _, c := range []struct {
		client string
		ok     bool
	}{{"ten", false}, {"closed", false}, {"fam", false}, {"usr", false}} {
		r := e.do("GET", stdAuth(e.oidcEnv, c.client, nil), ben, nil, nil)
		if (r.location().Query().Get("code") != "") != c.ok {
			t.Errorf("tenant user, app %s: %s", c.client, r.hdr.Get("Location"))
		}
	}
	cl := append([]config.OIDCClient(nil), e.srv.cfg.OIDC.Clients...)
	for i := range cl {
		if cl[i].ID == "fam" {
			cl[i].AllowedUsers = []string{"meier.ben"}
		}
	}
	e.srv.oidc.SetClients(cl)
	if r := e.do("GET", stdAuth(e.oidcEnv, "fam", nil), ben, nil, nil); !strings.Contains(r.hdr.Get("Location"), "error=access_denied") {
		t.Errorf("tenant user listed in allowed_users: %s", r.hdr.Get("Location"))
	}
	b, _ := json.Marshal(map[string]string{"username": "meier.ben", "password": pwBen, "target": stdAuth(e.oidcEnv, "fam", nil)})
	code, m, cs = e.postJSON("/api/login", b, nil)
	if code != 200 || m["app_only"] != nil || cookieNamed(cs, appCookieName) != nil || cookieNamed(cs, cookieName) == nil {
		t.Errorf("tenant login: %d %v", code, m)
	}
}

// The editor: the state of the switch, the mark per app and the suggestion list.
func TestStandardUserEditorViews(t *testing.T) {
	e := newStdEnv(t, true, true)
	adm, _ := e.login("admin", "admin", "")
	sess, _ := e.srv.sessions.Get(adm, false)
	for _, body := range []string{`{"name":"carla","password":"lang-genug-123","groups":["users"]}`,
		`{"name":"dora","password":"lang-genug-123","groups":["users","administrators"]}`} {
		req, _ := http.NewRequest("POST", e.iss+"/api/accounts/users", strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: cookieName, Value: adm})
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(csrfHeader, sess.CSRF)
		req.Header.Set("Origin", e.iss)
		res, err := e.hc.Do(req)
		if err != nil || res.StatusCode != 200 {
			t.Fatalf("create user: %v %v", err, res)
		}
		res.Body.Close()
	}
	get := func(path string) resp {
		return e.doCookies("GET", path, []*http.Cookie{{Name: cookieName, Value: adm}}, nil)
	}
	r := get("/api/sign-in-service/clients")
	if r.code != 200 || r.json["standard_users"] != true {
		t.Fatalf("clients: %d %s", r.code, r.body)
	}
	mark := map[string]bool{}
	for _, c := range r.json["clients"].([]any) {
		cm := c.(map[string]any)
		mark[cm["id"].(string)] = cm["standard_access"] == true
	}
	want := map[string]bool{"fam": true, "grp": true, "usr": true, "everyone": true, "closed": false, "admg": false, "ten": false, "immich": false, "paperless": false}
	for id, w := range want {
		if got, ok := mark[id]; !ok || got != w {
			t.Errorf("standard_access of %s: %v (present %v)", id, got, ok)
		}
	}
	r = get("/api/sign-in-service/standard-users")
	if r.code != 200 || r.json["enabled"] != true {
		t.Fatalf("standard-users: %d %s", r.code, r.body)
	}
	var names []string
	for _, u := range r.json["users"].([]any) {
		names = append(names, u.(map[string]any)["name"].(string))
	}
	has := func(n string) bool { return containsStr(names, n) }
	for _, n := range []string{"carla", "svetlana", "homeassistant"} {
		if !has(n) {
			t.Errorf("suggestions lack %s: %v", n, names)
		}
	}
	for _, n := range []string{"admin", "alice", "wartung", "dora", "a300", "root", "meier.ben", "meier.anna"} {
		if has(n) {
			t.Errorf("suggestions contain %s: %v", n, names)
		}
	}
	if r := e.doCookies("GET", "/api/sign-in-service/standard-users", nil, nil); r.code != 401 {
		t.Errorf("anonymous: %d", r.code)
	}
	app := e.srv.sessions.CreateApp("anna", []string{"users"}, false, "pwd")
	if r := e.doCookies("GET", "/api/sign-in-service/standard-users", []*http.Cookie{{Name: cookieName, Value: app.Token}}, nil); r.code != 403 {
		t.Errorf("app session: %d", r.code)
	}
	r = get("/api/app-access")
	if r.code != 200 {
		t.Fatalf("app-access: %d", r.code)
	}
	rows := map[string]map[string]any{}
	for _, u := range r.json["users"].([]any) {
		um := u.(map[string]any)
		rows[um["user"].(string)] = um
	}
	carla, dora, svet := rows["carla"], rows["dora"], rows["svetlana"]
	if carla == nil || dora == nil || svet == nil {
		t.Fatalf("rows: %v", rows)
	}
	if carla["standard"] != true || dora["standard"] == true || rows["a300"]["standard"] == true {
		t.Errorf("standard flags: carla %v dora %v a300 %v", carla["standard"], dora["standard"], rows["a300"]["standard"])
	}
	for id, v := range carla["allowed"].(map[string]any) {
		if v != false && id != "usr" {
			t.Errorf("carla may use %s", id)
		}
	}
	if carla["allowed"].(map[string]any)["usr"] != true {
		t.Error("carla is in the primary group users, app usr names it")
	}
	if dora["allowed"].(map[string]any)["closed"] != true {
		t.Errorf("dora (admin) and the open app: %v", dora["allowed"])
	}
	off := newStdEnv(t, false, false)
	adm2, _ := off.login("admin", "admin", "")
	r = off.doCookies("GET", "/api/sign-in-service/clients", []*http.Cookie{{Name: cookieName, Value: adm2}}, nil)
	if r.json["standard_users"] != false {
		t.Errorf("switch off: %s", r.body)
	}
}
