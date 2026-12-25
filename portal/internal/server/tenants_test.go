package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"testing/fstest"

	"nasportal/internal/config"
	"nasportal/internal/mock"
	"nasportal/internal/tenant"
)

// The mock source seeds the tenants "meier" (anna = admin, ben = user with "files") and
// "werkstatt" (no users, limit 3) when [tenants] is on.
const (
	pwAnna = "demo-Meier-Anna-1"
	pwBen  = "demo-Meier-Ben-1"
)

func newTenantServer(t *testing.T, enabled bool) (*httptest.Server, *Server) {
	t.Helper()
	cfg, err := config.Parse(config.Example())
	if err != nil {
		t.Fatal(err)
	}
	cfg.Tenants.Enabled = enabled
	static := fstest.MapFS{"index.html": {Data: []byte("<!doctype html><title>x</title>")}}
	s := New(cfg, mock.New(cfg), static, Options{Version: "test"})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	s.Run(ctx)
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return ts, s
}

type tclient struct {
	*client
	h map[string]string
}

func login(t *testing.T, ts *httptest.Server, user, pass string) *tclient {
	t.Helper()
	c := &client{t: t, base: ts.URL}
	r, m := c.login(user, pass)
	if r.StatusCode != 200 {
		t.Fatalf("login %s: %d %v", user, r.StatusCode, m)
	}
	return &tclient{c, map[string]string{csrfHeader: c.csrf, "Origin": ts.URL}}
}

func (c *tclient) do(method, path, body string) (*http.Response, map[string]any) {
	c.t.Helper()
	if body == "" && method != "GET" && method != "DELETE" {
		body = "{}"
	}
	if method == "GET" {
		return c.client.do(method, path, "", nil)
	}
	return c.client.do(method, path, body, c.h)
}

func TestTenantsOffChangesNothing(t *testing.T) {
	ts, s := newTenantServer(t, false)
	c := login(t, ts, "admin", "admin")
	for _, p := range []string{"/api/tenants", "/api/tenant", "/api/tenant/users"} {
		if r, _ := c.do("GET", p, ""); r.StatusCode != 404 && r.StatusCode != 400 {
			t.Errorf("%s: %d", p, r.StatusCode)
		}
	}
	if r, _ := c.do("POST", "/api/tenants", `{"id":"neu","name":"Neu"}`); r.StatusCode != 404 {
		t.Errorf("create with tenants off: %d", r.StatusCode)
	}
	if r, m := c.do("GET", "/api/session", ""); r.StatusCode != 200 || m["scope"] != nil {
		t.Errorf("session: %v", m)
	}
	if r, _ := c.do("GET", "/api/system", ""); r.StatusCode != 200 {
		t.Errorf("system: %d", r.StatusCode)
	}
	if s.capabilities()["tenants"] {
		t.Error("capability on")
	}
	c.do("POST", "/api/accounts/users", `{"name":"normal","password":"lang-genug-123"}`)
	cc := &client{t: t, base: ts.URL}
	if r, _ := cc.login("normal", "lang-genug-123"); r.StatusCode != 401 {
		t.Errorf("non-admin login: %d", r.StatusCode)
	}
}

func TestTenantLogin(t *testing.T) {
	ts, s := newTenantServer(t, true)
	if !s.capabilities()["tenants"] {
		t.Fatal("capability off")
	}
	anna := login(t, ts, "meier.anna", pwAnna)
	r, m := anna.do("GET", "/api/session", "")
	sc, _ := m["scope"].(map[string]any)
	if r.StatusCode != 200 || sc["kind"] != "tenant" || sc["tenant"] != "meier" || sc["role"] != "admin" || sc["acting"] != false {
		t.Fatalf("session: %v", m)
	}
	ben := login(t, ts, "meier.ben", pwBen)
	_, m = ben.do("GET", "/api/session", "")
	if sc, _ := m["scope"].(map[string]any); sc["role"] != "user" {
		t.Fatalf("ben: %v", m)
	}
	bad := &client{t: t, base: ts.URL}
	if r, _ := bad.login("meier.anna", "falsch-falsch-1"); r.StatusCode != 401 {
		t.Errorf("wrong password: %d", r.StatusCode)
	}
	adm := login(t, ts, "admin", "admin")
	adm.do("POST", "/api/accounts/users", `{"name":"normal","password":"lang-genug-123"}`)
	if r, _ := bad.login("normal", "lang-genug-123"); r.StatusCode != 401 {
		t.Errorf("non-member non-admin login: %d", r.StatusCode)
	}
	if r, m := adm.do("PATCH", "/api/tenants/meier", `{"disabled":true}`); r.StatusCode != 200 {
		t.Fatalf("disable: %d %v", r.StatusCode, m)
	}
	if r, _ := anna.do("GET", "/api/session", ""); r.StatusCode != 401 {
		t.Errorf("session of a disabled tenant: %d", r.StatusCode)
	}
	if r, _ := bad.login("meier.ben", pwBen); r.StatusCode != 401 {
		t.Errorf("login in a disabled tenant: %d", r.StatusCode)
	}
	adm.do("PATCH", "/api/tenants/meier", `{"disabled":false}`)
	login(t, ts, "meier.ben", pwBen)
}

// expectedPublic are the routes that need no session. A new one must be added deliberately.
var expectedPublic = []string{
	"GET /api/meta", "GET /manifest.webmanifest", "POST /api/login", "POST /api/login/totp",
	"POST /api/login/passkey/start", "POST /api/login/passkey/finish", "GET /api/auth/verify", "POST /api/push/hook",
	"POST /api/network/confirm", "/api/", "/",
}

func pathOf(pattern string) (method, path string) {
	method = "GET"
	if i := strings.IndexByte(pattern, ' '); i > 0 {
		method, path = pattern[:i], pattern[i+1:]
	} else {
		path = pattern
	}
	for {
		i := strings.IndexByte(path, '{')
		if i < 0 {
			break
		}
		j := strings.IndexByte(path[i:], '}')
		path = path[:i] + "x" + path[i+j+1:]
	}
	if strings.HasSuffix(path, "/") {
		path += "x"
	}
	return
}

// A tenant user walks every route of the portal: only the tenant allow-list may answer, all others 403 without data.
func TestTenantUserCannotReachSystemRoutes(t *testing.T) {
	ts, s := newTenantServer(t, true)
	routes := s.Routes()
	if len(routes) < 150 {
		t.Fatalf("only %d routes recorded", len(routes))
	}
	anon := &client{t: t, base: ts.URL}
	var public []string
	for _, p := range routes {
		m, path := pathOf(p)
		if m == "HEAD" {
			continue // answered like the GET route
		}
		if strings.HasPrefix(path, "/oidc/") || strings.HasPrefix(path, "/.well-known/") {
			public = append(public, p) // protocol endpoints with their own checks (oidc_test.go)
			continue
		}
		var hdr map[string]string
		if m != "GET" {
			hdr = map[string]string{"Origin": ts.URL}
		}
		if p == "GET /api/events" || strings.Contains(p, "/vnc") || strings.Contains(p, "/serial") {
			hdr = map[string]string{"Origin": ts.URL}
		}
		body := ""
		if m != "GET" && m != "HEAD" {
			body = "{}"
		}
		r, ab := anon.do(m, path, body, hdr)
		if r.StatusCode != 401 || ab["code"] != "unauthenticated" {
			public = append(public, p)
		}
	}
	sort.Strings(public)
	var want []string
	for _, p := range expectedPublic {
		want = append(want, p)
	}
	for _, p := range routes {
		_, path := pathOf(p)
		if strings.HasPrefix(path, "/oidc/") || strings.HasPrefix(path, "/.well-known/") {
			want = append(want, p)
		}
	}
	sort.Strings(want)
	if strings.Join(public, "\n") != strings.Join(want, "\n") {
		t.Fatalf("routes without a session differ from the expected list:\n got: %v\nwant: %v", public, want)
	}
	isPublic := map[string]bool{}
	for _, p := range public {
		isPublic[p] = true
	}

	have := map[string]bool{}
	for _, p := range routes {
		have[p] = true
	}
	for _, p := range TenantRoutes() {
		if !have[p] {
			t.Errorf("allow-list names unknown route %q", p)
		}
	}

	selfOnly := []string{"GET /api/session", "POST /api/logout", "GET /api/desktop", "PUT /api/desktop", "GET /api/tenant",
		"POST /api/tenant/password", "GET /api/account/totp", "POST /api/account/totp/start", "POST /api/account/totp/confirm",
		"POST /api/account/totp/disable", "POST /api/account/sessions/end", "GET /api/tenant/usage"}
	selfOnly = append(selfOnly, explorerTenantPatterns...)
	adminExtra := append([]string{"GET /api/tenant/activity", "GET /api/tenant/apps", "POST /api/tenant/users/{name}/second-factor/reset", "GET /api/tenant/users", "POST /api/tenant/users", "PATCH /api/tenant/users/{name}",
		"DELETE /api/tenant/users/{name}", "POST /api/tenant/users/{name}/password"}, append(append([]string{}, hostingPatterns...), logsTenantPatterns...)...)
	allowed := func(admin bool) map[string]bool {
		m := map[string]bool{}
		for _, p := range selfOnly {
			m[p] = true
		}
		if admin {
			for _, p := range adminExtra {
				m[p] = true
			}
		}
		return m
	}
	for _, who := range []struct {
		user, pw string
		admin    bool
	}{{"meier.ben", pwBen, false}, {"meier.anna", pwAnna, true}} {
		c := login(t, ts, who.user, who.pw)
		ok := allowed(who.admin)
		denied, passed := 0, 0
		for _, p := range routes {
			if isPublic[p] {
				continue
			}
			if ok[p] {
				passed++
				continue // exercised in the other tests; here only the closed ones
			}
			m, path := pathOf(p)
			var r *http.Response
			var body map[string]any
			switch {
			case p == "GET /api/events" || strings.Contains(p, "/vnc") || strings.Contains(p, "/serial"):
				r, body = c.client.do(m, path, "", map[string]string{"Origin": ts.URL})
			case m == "GET" || m == "HEAD":
				r, body = c.client.do(m, path, "", nil)
			default:
				r, body = c.client.do(m, path, "{}", c.h)
			}
			if r.StatusCode != 403 {
				t.Errorf("%s: %s %s -> %d (want 403)", who.user, m, path, r.StatusCode)
				continue
			}
			if m != "HEAD" && (body["code"] != "denied" || len(body) != 2) {
				t.Errorf("%s: %s %s: body %v", who.user, m, path, body)
			}
			denied++
		}
		if denied < 120 || passed != len(ok) {
			t.Errorf("%s: denied %d, allowed %d of %d", who.user, denied, passed, len(ok))
		}
		if r, _ := c.do("GET", "/api/session", ""); r.StatusCode != 200 {
			t.Errorf("%s: session after the walk: %d", who.user, r.StatusCode)
		}
	}
	ben := login(t, ts, "meier.ben", pwBen)
	for _, p := range adminExtra {
		m, path := pathOf(p)
		if r, _ := ben.do(m, path, ""); r.StatusCode != 403 {
			t.Errorf("ben: %s -> %d", p, r.StatusCode)
		}
	}
	anna := login(t, ts, "meier.anna", pwAnna)
	for _, p := range []string{"GET /api/tenants", "POST /api/tenants", "GET /api/tenants/{id}", "PATCH /api/tenants/{id}",
		"DELETE /api/tenants/{id}", "POST /api/tenants/{id}/enter", "POST /api/tenant/leave"} {
		m, path := pathOf(p)
		if r, _ := anna.do(m, path, ""); r.StatusCode != 403 {
			t.Errorf("anna: %s -> %d", p, r.StatusCode)
		}
	}
}

func TestSysadminEnterLeaveAndAudit(t *testing.T) {
	ts, _ := newTenantServer(t, true)
	adm := login(t, ts, "admin", "admin")
	if r, m := adm.do("GET", "/api/tenants", ""); r.StatusCode != 200 || len(m["tenants"].([]any)) != 2 {
		t.Fatalf("list: %d %v", r.StatusCode, m)
	}
	if r, _ := adm.do("GET", "/api/tenant/users", ""); r.StatusCode != 400 {
		t.Errorf("users before enter: %d", r.StatusCode)
	}
	if r, _ := adm.do("POST", "/api/tenant/leave", ""); r.StatusCode != 409 {
		t.Errorf("leave without enter: %d", r.StatusCode)
	}
	if r, _ := adm.do("POST", "/api/tenants/nope/enter", ""); r.StatusCode != 404 {
		t.Errorf("enter unknown: %d", r.StatusCode)
	}
	if r, m := adm.do("POST", "/api/tenants/meier/enter", ""); r.StatusCode != 200 {
		t.Fatalf("enter: %d %v", r.StatusCode, m)
	}
	_, m := adm.do("GET", "/api/session", "")
	sc := m["scope"].(map[string]any)
	if sc["acting"] != true || sc["acting_as"] != "admin" || sc["tenant"] != "meier" || sc["tenant_name"] != "Familie Meier" || sc["sysadmin"] != true {
		t.Fatalf("scope: %v", sc)
	}
	for _, p := range []string{"/api/system", "/api/storage", "/api/accounts", "/api/containers", "/api/audit", "/api/tenants", "/api/events"} {
		if r, _ := adm.do("GET", p, ""); r.StatusCode != 403 {
			t.Errorf("acting in tenant: GET %s -> %d", p, r.StatusCode)
		}
	}
	if r, _ := adm.do("POST", "/api/tenants/werkstatt/enter", ""); r.StatusCode != 403 {
		t.Errorf("enter a second tenant: %d", r.StatusCode)
	}
	r, m := adm.do("GET", "/api/tenant/users", "")
	if r.StatusCode != 200 || len(m["users"].([]any)) != 2 {
		t.Fatalf("users: %d %v", r.StatusCode, m)
	}
	if r, m := adm.do("POST", "/api/tenant/users", `{"name":"cara","password":"geheim-geheim-7","role":"user","permissions":["hosting"]}`); r.StatusCode != 200 {
		t.Fatalf("create as sysadmin in tenant: %d %v", r.StatusCode, m)
	}
	login(t, ts, "meier.cara", "geheim-geheim-7")
	if r, _ := adm.do("POST", "/api/tenant/leave", ""); r.StatusCode != 200 {
		t.Fatalf("leave: %d", r.StatusCode)
	}
	if r, _ := adm.do("GET", "/api/system", ""); r.StatusCode != 200 {
		t.Errorf("system after leave: %d", r.StatusCode)
	}
	_, m = adm.do("GET", "/api/audit?lines=200", "")
	var enter, create, leave, outside bool
	for _, e := range m["entries"].([]any) {
		en := e.(map[string]any)
		act, _ := en["action"].(string)
		ten, _ := en["tenant"].(string)
		as, _ := en["acting_as"].(string)
		switch {
		case act == "tenant.enter" && ten == "meier" && as == "admin" && en["user"] == "admin":
			enter = true
		case act == "tenant.apply" && ten == "meier" && as == "admin" && en["user"] == "admin":
			if p, _ := en["params"].(map[string]any); p != nil {
				if rq, _ := p["tenant"].(map[string]any); rq != nil && rq["action"] == "user.create" {
					create = true
					if rq["password"] != nil && rq["password"] != "***" {
						t.Errorf("password in audit: %v", rq["password"])
					}
				}
			}
		case act == "tenant.leave" && ten == "meier":
			leave = true
		case act == "tenant.apply" && ten == "" && as == "":
			outside = true // the seed entries (device level)
		}
	}
	if !enter || !create || !leave {
		t.Errorf("audit: enter=%v create=%v leave=%v\n%v", enter, create, leave, m)
	}
	_ = outside
}

func TestTenantAdminManagesOnlyOwnUsers(t *testing.T) {
	ts, _ := newTenantServer(t, true)
	anna := login(t, ts, "meier.anna", pwAnna)
	r, m := anna.do("GET", "/api/tenant/users", "")
	if r.StatusCode != 200 || len(m["users"].([]any)) != 2 {
		t.Fatalf("list: %d %v", r.StatusCode, m)
	}
	for _, u := range m["users"].([]any) {
		if u.(map[string]any)["user"].(string)[:6] != "meier." {
			t.Errorf("foreign user in list: %v", u)
		}
	}
	for _, body := range []string{
		`{"name":"x1","password":"geheim-geheim-1","tenant":"werkstatt"}`,
		`{"name":"x1","password":"geheim-geheim-1","groups":["sudo"]}`,
		`{"name":"x1","password":"geheim-geheim-1","ssh":true}`,
		`{"name":"x1","password":"geheim-geheim-1","role":"sysadmin"}`,
		`{"name":"werkstatt.x1","password":"geheim-geheim-1"}`,
		`{"name":"../x1","password":"geheim-geheim-1"}`,
		`{"name":"x1/../../etc","password":"geheim-geheim-1"}`,
		`{"name":"admin","password":"geheim-geheim-1","role":"user"}`,
		`{"name":"x1","password":"kurz"}`,
		`{"name":"root","password":"geheim-geheim-1"}`,
	} {
		r, m := anna.do("POST", "/api/tenant/users", body)
		if body == `{"name":"admin","password":"geheim-geheim-1","role":"user"}` || body == `{"name":"root","password":"geheim-geheim-1"}` {
			if r.StatusCode != 200 {
				t.Errorf("%s: %d %v", body, r.StatusCode, m)
			}
			continue
		}
		if r.StatusCode != 400 {
			t.Errorf("%s: %d %v (want 400)", body, r.StatusCode, m)
		}
	}
	if r, m := anna.do("POST", "/api/tenant/users", `{"name":"dora","full_name":"Dora M","password":"geheim-geheim-2","role":"user","permissions":["files","hosting"]}`); r.StatusCode != 200 {
		t.Fatalf("create: %d %v", r.StatusCode, m)
	}
	if r, _ := anna.do("POST", "/api/tenant/users", `{"name":"dora","password":"geheim-geheim-2"}`); r.StatusCode != 409 {
		t.Errorf("duplicate: %d", r.StatusCode)
	}
	if r, m := anna.do("PATCH", "/api/tenant/users/dora", `{"role":"admin"}`); r.StatusCode != 200 {
		t.Fatalf("promote: %d %v", r.StatusCode, m)
	}
	for _, name := range []string{"werkstatt.x", "administrator", "alice", "..", "meier.anna", "x%2Fy", "a.b"} {
		for _, req := range [][2]string{{"PATCH", `{"role":"user"}`}, {"POST", `{"password":"geheim-geheim-3"}`}, {"DELETE", ""}} {
			path := "/api/tenant/users/" + name
			if req[0] == "POST" {
				path += "/password"
			}
			if req[0] == "DELETE" {
				path += "?confirm=" + name
			}
			r, _ := anna.do(req[0], path, req[1])
			if name == "meier.anna" && r.StatusCode == 200 {
				t.Errorf("%s %s accepted", req[0], path)
			}
			if r.StatusCode == 200 {
				t.Errorf("%s %s accepted: %d", req[0], path, r.StatusCode)
			}
		}
	}
	adm := login(t, ts, "admin", "admin")
	_, acc := adm.do("GET", "/api/accounts", "")
	names := []string{}
	for _, u := range acc["users"].([]any) {
		names = append(names, u.(map[string]any)["name"].(string))
	}
	for _, n := range []string{"admin", "alice"} {
		found := false
		for _, x := range names {
			found = found || x == n
		}
		if !found {
			t.Errorf("system account %s vanished: %v", n, names)
		}
	}
	if r, _ := anna.do("DELETE", "/api/tenant/users/anna?confirm=anna", ""); r.StatusCode != 403 {
		t.Errorf("delete self: %d", r.StatusCode)
	}
	if r, _ := anna.do("PATCH", "/api/tenant/users/anna", `{"disabled":true}`); r.StatusCode != 403 {
		t.Errorf("disable self: %d", r.StatusCode)
	}
	if r, _ := anna.do("POST", "/api/tenant/users/anna/password", `{"password":"geheim-geheim-7"}`); r.StatusCode != 403 {
		t.Errorf("own password through the admin route: %d", r.StatusCode)
	}
	dora := login(t, ts, "meier.dora", "geheim-geheim-2")
	if r, m := anna.do("POST", "/api/tenant/users/dora/password", `{"password":"geheim-geheim-4"}`); r.StatusCode != 200 {
		t.Fatalf("reset: %d %v", r.StatusCode, m)
	}
	if r, _ := dora.do("GET", "/api/session", ""); r.StatusCode != 401 {
		t.Errorf("session after reset: %d", r.StatusCode)
	}
	bad := &client{t: t, base: ts.URL}
	if r, _ := bad.login("meier.dora", "geheim-geheim-2"); r.StatusCode != 401 {
		t.Errorf("old password: %d", r.StatusCode)
	}
	dora = login(t, ts, "meier.dora", "geheim-geheim-4")
	if r, _ := anna.do("PATCH", "/api/tenant/users/dora", `{"disabled":true}`); r.StatusCode != 200 {
		t.Fatalf("disable: %d", r.StatusCode)
	}
	if r, _ := dora.do("GET", "/api/session", ""); r.StatusCode != 401 {
		t.Errorf("session of a disabled user: %d", r.StatusCode)
	}
	if r, _ := bad.login("meier.dora", "geheim-geheim-4"); r.StatusCode != 401 {
		t.Errorf("login of a disabled user: %d", r.StatusCode)
	}
	if r, _ := anna.do("DELETE", "/api/tenant/users/dora?confirm=falsch", ""); r.StatusCode != 400 {
		t.Errorf("delete without confirmation: %d", r.StatusCode)
	}
	if r, _ := anna.do("DELETE", "/api/tenant/users/dora?confirm=dora", ""); r.StatusCode != 200 {
		t.Errorf("delete: %d", r.StatusCode)
	}
	ben := login(t, ts, "meier.ben", pwBen)
	if r, _ := ben.do("POST", "/api/tenant/password", `{"current":"falsch-falsch-1","password":"geheim-geheim-9"}`); r.StatusCode != 403 {
		t.Errorf("wrong current password: %d", r.StatusCode)
	}
	if r, m := ben.do("POST", "/api/tenant/password", `{"current":"`+pwBen+`","password":"geheim-geheim-9"}`); r.StatusCode != 200 {
		t.Errorf("own password: %d %v", r.StatusCode, m)
	}
	login(t, ts, "meier.ben", "geheim-geheim-9")
	limited := false
	for i := 0; i < 12 && !limited; i++ {
		r, _ := ben.do("POST", "/api/tenant/password", `{"current":"falsch-falsch-1","password":"geheim-geheim-8"}`)
		limited = r.StatusCode == 429
	}
	if !limited {
		t.Error("the current-password check is not rate limited")
	}
}

func TestTenantCRUDBySysadmin(t *testing.T) {
	ts, _ := newTenantServer(t, true)
	adm := login(t, ts, "admin", "admin")
	r, m := adm.do("POST", "/api/tenants", `{"id":"neu","name":"Neu GmbH","limits":{"users":2,"disk_gb":10},"admin":{"name":"chef","full_name":"Chef","password":"geheim-geheim-5"}}`)
	if r.StatusCode != 200 {
		t.Fatalf("create: %d %v", r.StatusCode, m)
	}
	login(t, ts, "neu.chef", "geheim-geheim-5")
	for _, bad := range []string{`{"id":"system","name":"x"}`, `{"id":"Neu","name":"x"}`, `{"id":"a/b","name":"x"}`, `{"id":"neu","name":"x"}`,
		`{"id":"ok1","name":""}`, `{"id":"ok1","name":"x","limits":{"users":-1}}`, `{"id":"ok1","name":"x","unknown":1}`} {
		if r, _ := adm.do("POST", "/api/tenants", bad); r.StatusCode < 400 {
			t.Errorf("%s accepted", bad)
		}
	}
	if r, m := adm.do("PATCH", "/api/tenants/neu", `{"name":"Neu AG","limits":{"users":5,"sites":2}}`); r.StatusCode != 200 {
		t.Fatalf("patch: %d %v", r.StatusCode, m)
	}
	r, m = adm.do("GET", "/api/tenants/neu", "")
	if r.StatusCode != 200 || m["name"] != "Neu AG" || m["limits"].(map[string]any)["users"].(float64) != 5 || len(m["users"].([]any)) != 1 {
		t.Fatalf("get: %v", m)
	}
	if r, _ := adm.do("GET", "/api/tenants/nope", ""); r.StatusCode != 404 {
		t.Errorf("unknown: %d", r.StatusCode)
	}
	if r, _ := adm.do("DELETE", "/api/tenants/neu?confirm=neu", ""); r.StatusCode != 409 {
		t.Errorf("delete with users: %d", r.StatusCode)
	}
	if r, _ := adm.do("DELETE", "/api/tenants/werkstatt", ""); r.StatusCode != 400 {
		t.Errorf("delete without confirm: %d", r.StatusCode)
	}
	if r, m := adm.do("DELETE", "/api/tenants/werkstatt?confirm=werkstatt", ""); r.StatusCode != 200 {
		t.Errorf("delete: %d %v", r.StatusCode, m)
	}
	adm.do("POST", "/api/tenants", `{"id":"eins","name":"Eins","limits":{"users":1}}`)
	adm.do("POST", "/api/tenants/eins/enter", "")
	if r, _ := adm.do("POST", "/api/tenant/users", `{"name":"u1","password":"geheim-geheim-6"}`); r.StatusCode != 200 {
		t.Fatalf("first user: %d", r.StatusCode)
	}
	if r, _ := adm.do("POST", "/api/tenant/users", `{"name":"u2","password":"geheim-geheim-6"}`); r.StatusCode != 409 {
		t.Errorf("over the limit: %d", r.StatusCode)
	}
}

func TestTenantRoutesRecorded(t *testing.T) {
	_, s := newTenantServer(t, true)
	for _, p := range []string{"GET /api/tenants", "POST /api/tenants", "GET /api/tenants/{id}", "PATCH /api/tenants/{id}",
		"DELETE /api/tenants/{id}", "POST /api/tenants/{id}/enter", "POST /api/tenant/leave", "GET /api/tenant/users"} {
		found := false
		for _, r := range s.Routes() {
			found = found || r == p
		}
		if !found {
			t.Errorf("route %s missing", p)
		}
	}
	_ = tenant.System
}

// A sysadmin who entered a tenant sees exactly what its admin sees (all routes closed but the tenant area and "leave").
func TestSysadminActingInTenantIsConfined(t *testing.T) {
	ts, s := newTenantServer(t, true)
	adm := login(t, ts, "admin", "admin")
	if r, _ := adm.do("POST", "/api/tenants/meier/enter", ""); r.StatusCode != 200 {
		t.Fatal("enter")
	}
	open := map[string]bool{"GET /api/session": true, "POST /api/logout": true, "GET /api/desktop": true, "PUT /api/desktop": true,
		"GET /api/tenant": true, "POST /api/tenant/leave": true, "GET /api/tenant/users": true, "POST /api/tenant/users": true,
		"PATCH /api/tenant/users/{name}": true, "DELETE /api/tenant/users/{name}": true, "POST /api/tenant/users/{name}/password": true,
		"GET /api/tenant/usage": true, "GET /api/tenant/activity": true, "GET /api/tenant/apps": true, "POST /api/tenant/users/{name}/second-factor/reset": true}
	for _, p := range append(append([]string{}, hostingPatterns...), logsTenantPatterns...) {
		open[p] = true
	}
	denied := 0
	for _, p := range s.Routes() {
		m, path := pathOf(p)
		if open[p] || m == "HEAD" || p == "GET /api/meta" || p == "GET /manifest.webmanifest" || strings.HasPrefix(path, "/oidc/") ||
			strings.HasPrefix(path, "/.well-known/") || strings.HasPrefix(p, "POST /api/login") || p == "GET /api/auth/verify" ||
			p == "POST /api/push/hook" || p == "POST /api/network/confirm" || p == "/api/" || p == "/" {
			continue
		}
		var r *http.Response
		switch {
		case p == "GET /api/events" || strings.Contains(p, "/vnc") || strings.Contains(p, "/serial") || m == "GET":
			r, _ = adm.client.do(m, path, "", map[string]string{"Origin": ts.URL})
		default:
			r, _ = adm.client.do(m, path, "{}", adm.h)
		}
		if r.StatusCode != 403 {
			t.Errorf("acting sysadmin: %s -> %d", p, r.StatusCode)
		}
		denied++
	}
	if denied < 120 {
		t.Fatalf("only %d routes checked", denied)
	}
}

// hostingPatterns are the routes of the websites app: open for members with the permission "hosting".
var hostingPatterns = []string{"GET /api/hosting/runtimes", "GET /api/hosting/sites", "POST /api/hosting/sites", "GET /api/hosting/sites/{id}",
	"PATCH /api/hosting/sites/{id}", "DELETE /api/hosting/sites/{id}", "POST /api/hosting/sites/{id}/{action}",
	"GET /api/hosting/sites/{id}/logs", "GET /api/hosting/sites/{id}/stats",
	"GET /api/hosting/sites/{id}/domains/{domain}/check", "POST /api/hosting/sites/{id}/domains/{domain}/certificate",
	"GET /api/hosting/sites/{id}/cron", "POST /api/hosting/sites/{id}/cron/{job}/run",
	"GET /api/hosting/sites/{id}/databases", "POST /api/hosting/sites/{id}/databases", "DELETE /api/hosting/sites/{id}/databases/{name}",
	"POST /api/hosting/sites/{id}/databases/{name}/password", "POST /api/hosting/sites/{id}/databases/{name}/dump",
	"POST /api/hosting/sites/{id}/databases/{name}/reveal",
	"GET /api/hosting/sites/{id}/sftp", "GET /api/hosting/sites/{id}/sftp/log", "POST /api/hosting/sites/{id}/sftp/accounts",
	"PUT /api/hosting/sites/{id}/sftp/accounts/{account}", "DELETE /api/hosting/sites/{id}/sftp/accounts/{account}"}
