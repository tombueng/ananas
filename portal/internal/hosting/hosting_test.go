package hosting

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nasportal/internal/model"
	"nasportal/internal/tenant"
)

type fakeAuth struct {
	sysadmins map[string]bool
	st        tenant.State
}

func (a *fakeAuth) IsSysadmin(u string) bool       { return a.sysadmins[u] }
func (a *fakeAuth) Tenants() (tenant.State, error) { return a.st, nil }

// testHost uses the real file system below a temporary folder, with the account of the test run.
type testHost struct{ OSHost }

func (testHost) Identity(string, string) (int, int, error) {
	uid, gid := os.Getuid(), os.Getgid()
	if uid == 0 {
		uid, gid = 1000, 1000
	}
	return uid, gid, nil
}

// PrepareDir does not chown: the tests do not run as root (the real one is checked on the device).
func (testHost) PrepareDir(dir string, _, _ int, mode os.FileMode) error {
	return os.MkdirAll(dir, mode)
}

type rig struct {
	t    *testing.T
	svc  *Service
	eng  *FakeEngine
	gw   *FakeGateway
	dir  string
	auth *fakeAuth
}

func newRig(t *testing.T) *rig {
	t.Helper()
	dir := t.TempDir()
	eng := NewFakeEngine()
	gw := NewFakeGateway()
	gw.Log = func(s string) { eng.mu.Lock(); eng.rec("%s", s); eng.mu.Unlock() }
	auth := &fakeAuth{sysadmins: map[string]bool{"admin": true}}
	auth.st = tenant.State{Version: 1,
		Tenants: []tenant.Tenant{{ID: "meier", Name: "Meier", Limits: tenant.Limits{Sites: 2, RAMMB: 600, CPUPercent: 200}}, {ID: "huber", Name: "Huber"}},
		Members: []tenant.Membership{
			{User: "meier.anna", Tenant: "meier", Role: tenant.RoleAdmin},
			{User: "meier.ben", Tenant: "meier", Role: tenant.RoleUser, Permissions: []tenant.Permission{tenant.PermHosting}},
			{User: "meier.cora", Tenant: "meier", Role: tenant.RoleUser, Permissions: []tenant.Permission{tenant.PermFiles}},
			{User: "huber.hans", Tenant: "huber", Role: tenant.RoleAdmin},
		}}
	svc := &Service{
		Config: Config{StateDir: filepath.Join(dir, "state"), SysBase: filepath.Join(dir, "hosting"), TenantBase: filepath.Join(dir, "tenants"),
			UpdateWindow: "03:00-05:00", PortMin: 18000, PortMax: 18050, HealthTimeout: 2 * time.Second, PollEvery: time.Millisecond},
		Store: &Store{Path: filepath.Join(dir, "state", "sites.json")}, Engine: eng, Gateway: gw,
		Host: testHost{OSHost{Roots: []string{dir}}}, Auth: auth}
	return &rig{t: t, svc: svc, eng: eng, gw: gw, dir: dir, auth: auth}
}

var (
	sys   = model.Actor{User: "admin"}
	anna  = model.Actor{User: "meier.anna", Tenant: "meier"}
	ben   = model.Actor{User: "meier.ben", Tenant: "meier"}
	cora  = model.Actor{User: "meier.cora", Tenant: "meier"}
	hans  = model.Actor{User: "huber.hans", Tenant: "huber"}
	enter = model.Actor{User: "admin", Tenant: "meier", ActingAs: "admin"}
)

// do prepares and runs a plan synchronously.
func (r *rig) do(a model.Actor, req Request) (string, error) {
	r.t.Helper()
	p, err := r.svc.Do(context.Background(), a, req)
	if err != nil {
		return "", err
	}
	var log []string
	err = p.Run(context.Background(), func(l string) { log = append(log, l) })
	return strings.Join(log, "\n"), err
}

func (r *rig) must(a model.Actor, req Request) string {
	r.t.Helper()
	out, err := r.do(a, req)
	if err != nil {
		r.t.Fatalf("%s %s: %v\n%s", req.Action, req.ID, err, out)
	}
	return out
}

func (r *rig) site(id string) Site {
	r.t.Helper()
	st, _ := r.svc.Store.Load()
	x, ok := st.Find(id)
	if !ok {
		r.t.Fatalf("site %s missing", id)
	}
	return x
}

func create(id, rt string, domains ...string) Request {
	return Request{Action: ActCreate, ID: id, Runtime: rt, Domains: &domains}
}

// ---------------- rendering ----------------

type composeFile struct {
	Name     string                    `json:"name"`
	Services map[string]map[string]any `json:"services"`
	Networks map[string]map[string]any `json:"networks"`
}

func renderFor(t *testing.T, rt string, env map[string]string) (Rendered, composeFile) {
	t.Helper()
	v, _ := CheckRuntime(rt, "")
	site := Site{ID: "blog", Name: "Blog", Tenant: "meier", Owner: "meier.anna", Runtime: rt, Version: v, Env: env,
		Limits: Limits{RAMMB: 256, CPUs: 0.5, DiskMB: 100}}
	rd, err := Render(RenderParams{Site: site, Slot: "a", Port: 18001, UID: 2001, GID: 3001, Dir: "/srv/sites/blog", CfgDir: "/var/lib/h/blog", Images: Images(site, nil)})
	if err != nil {
		t.Fatal(err)
	}
	var c composeFile
	body := rd.Compose[strings.Index(rd.Compose, "{"):]
	if err := json.Unmarshal([]byte(body), &c); err != nil {
		t.Fatalf("%s: compose is not valid: %v\n%s", rt, err, rd.Compose)
	}
	return rd, c
}

func TestRenderEveryRuntimeIsHardened(t *testing.T) {
	for _, rt := range Runtimes() {
		rd, c := renderFor(t, rt.ID, map[string]string{"A": "1"})
		if c.Name != "ws-blog-a" || rd.Project != "ws-blog-a" {
			t.Errorf("%s: project %q", rt.ID, c.Name)
		}
		if n := c.Networks["site"]; n["name"] != "ws-blog" || n["external"] != true {
			t.Errorf("%s: own external network expected, got %v", rt.ID, n)
		}
		want := 1
		if rt.ID == "php" {
			want = 2
		}
		if len(c.Services) != want {
			t.Errorf("%s: %d services", rt.ID, len(c.Services))
		}
		for name, sv := range c.Services {
			chk := func(k string, want any) {
				if got := sv[k]; got != want {
					t.Errorf("%s/%s: %s = %v, want %v", rt.ID, name, k, got, want)
				}
			}
			chk("read_only", true)
			chk("user", "2001:3001")
			chk("init", true)
			if _, ok := sv["privileged"]; ok {
				t.Errorf("%s/%s: privileged", rt.ID, name)
			}
			if _, ok := sv["network_mode"]; ok {
				t.Errorf("%s/%s: network_mode", rt.ID, name)
			}
			if cd, _ := sv["cap_drop"].([]any); len(cd) != 1 || cd[0] != "ALL" {
				t.Errorf("%s/%s: cap_drop %v", rt.ID, name, sv["cap_drop"])
			}
			if so, _ := sv["security_opt"].([]any); len(so) != 1 || so[0] != "no-new-privileges:true" {
				t.Errorf("%s/%s: security_opt %v", rt.ID, name, sv["security_opt"])
			}
			for _, k := range []string{"pids_limit", "mem_limit", "memswap_limit", "cpus", "tmpfs", "healthcheck", "restart", "image"} {
				if sv[k] == nil {
					t.Errorf("%s/%s: %s missing", rt.ID, name, k)
				}
			}
			if nw, _ := sv["networks"].([]any); len(nw) != 1 || nw[0] != "site" {
				t.Errorf("%s/%s: networks %v", rt.ID, name, sv["networks"])
			}
			if ps, ok := sv["ports"].([]any); ok && (len(ps) != 1 || ps[0] != "127.0.0.1:18001:8080") {
				t.Errorf("%s/%s: ports %v (must be bound to 127.0.0.1)", rt.ID, name, ps)
			}
			// only the site folders and the generated config are mounted, never the host
			for _, v := range sv["volumes"].([]any) {
				vm := v.(map[string]any)
				src := vm["source"].(string)
				if !strings.HasPrefix(src, "/srv/sites/blog/") && !strings.HasPrefix(src, "/var/lib/h/blog/") {
					t.Errorf("%s/%s: mount of %s", rt.ID, name, src)
				}
				if strings.HasPrefix(src, "/var/lib/h/blog/") && vm["read_only"] != true {
					t.Errorf("%s/%s: generated file %s is writable", rt.ID, name, src)
				}
				if b := vm["bind"].(map[string]any); b["create_host_path"] != false {
					t.Errorf("%s/%s: compose may create host paths", rt.ID, name)
				}
			}
		}
	}
}

func TestRenderRefusesRoot(t *testing.T) {
	site := Site{ID: "x1", Runtime: "static", Version: "1.28", Limits: DefaultLimits}
	if _, err := Render(RenderParams{Site: site, Slot: "a", Port: 18001, UID: 0, GID: 0, Dir: "/d", CfgDir: "/c", Images: Images(site, nil)}); err == nil {
		t.Fatal("uid 0 accepted")
	}
}

func TestRenderEscapesDollar(t *testing.T) {
	_, c := renderFor(t, "node", map[string]string{"PASS": "a$b${C}"})
	env := c.Services["web"]["environment"].(map[string]any)
	if env["PASS"] != "a$$b$${C}" {
		t.Fatalf("not escaped for compose: %v", env["PASS"])
	}
}

func TestRenderPHPHasFPMAndNginx(t *testing.T) {
	rd, c := renderFor(t, "php", nil)
	if c.Services["php"]["image"] != "php:8.3-fpm-alpine" || c.Services["web"]["image"] != "nginx:1.28-alpine" {
		t.Fatalf("images: %v %v", c.Services["php"]["image"], c.Services["web"]["image"])
	}
	if !strings.Contains(rd.Files["nginx-a.conf"], "fastcgi_pass ws-blog-a-php:9000;") {
		t.Fatal("nginx does not point to php-fpm")
	}
	if !strings.Contains(rd.Files["php-fpm-a.conf"], "pm = ondemand") {
		t.Fatal("php-fpm conf")
	}
	if strings.Contains(rd.Files["nginx-a.conf"], "@@") || strings.Contains(rd.Files["php-fpm-a.conf"], "@@") {
		t.Fatal("placeholder left in config")
	}
}

func TestImageOverrides(t *testing.T) {
	if got := ImageFor("php", "8.3", nil); got != "php:8.3-fpm-alpine" {
		t.Fatal(got)
	}
	if got := ImageFor("php", "8.3", map[string]string{"php": "reg.local/php:8"}); got != "reg.local/php:8" {
		t.Fatal(got)
	}
	if got := ImageFor("php", "8.3", map[string]string{"php": "a", "php-8.3": "b"}); got != "b" {
		t.Fatal(got)
	}
	for _, rt := range Runtimes() {
		if !ValidImage(ImageFor(rt.ID, rt.Default, nil)) {
			t.Errorf("default image of %s is not a valid reference", rt.ID)
		}
	}
}

// ---------------- validation ----------------

func TestDomainValidation(t *testing.T) {
	good := []string{"example.org", "Blog.Example.ORG", "a-b.c-d.de", "xn--bcher-kva.example", "x.y.z.example.com"}
	for _, d := range good {
		if _, err := NormalizeDomain(d); err != nil {
			t.Errorf("%q: %v", d, err)
		}
	}
	bad := []string{"", "localhost", "a", "-a.org", "a-.org", "a..org", "a b.org", "*.example.org", "http://x.org", "x.org:8080", "x.org/path",
		"192.168.1.1", "[::1]", "::1", "a_b.example.org", "example.123", "example.o", strings.Repeat("a", 64) + ".org", strings.Repeat("a.", 130) + "org", "x.o\nrg", "ex@mple.org"}
	for _, d := range bad {
		if n, err := NormalizeDomain(d); err == nil {
			t.Errorf("%q accepted as %q", d, n)
		}
	}
	if n, _ := NormalizeDomain(" Blog.Example.ORG "); n != "blog.example.org" {
		t.Errorf("not normalised: %q", n)
	}
	if l, err := NormalizeDomains([]string{"a.example.org", "A.example.org", "b.example.org"}); err != nil || len(l) != 2 {
		t.Errorf("duplicates: %v %v", l, err)
	}
}

func TestIDAndEnvValidation(t *testing.T) {
	for _, id := range []string{"a", "1abc", "Abc", "a_b", "a--b", "abc-", "system", strings.Repeat("a", 33), "ab c", "../x"} {
		if ValidID(id) == nil {
			t.Errorf("id %q accepted", id)
		}
	}
	for _, id := range []string{"ab", "blog", "my-shop-2", strings.Repeat("a", 32)} {
		if err := ValidID(id); err != nil {
			t.Errorf("id %q: %v", id, err)
		}
	}
	if ValidEnv(map[string]string{"PATH": "/x"}) == nil || ValidEnv(map[string]string{"LD_PRELOAD": "x"}) == nil ||
		ValidEnv(map[string]string{"1A": "x"}) == nil || ValidEnv(map[string]string{"A": "x\ny"}) == nil || ValidEnv(map[string]string{"HOSTING_ENTRY": "x"}) == nil {
		t.Error("bad environment accepted")
	}
	if err := ValidEnv(map[string]string{"DB_URL": "postgres://u:p@h/db?x=$y"}); err != nil {
		t.Error(err)
	}
}

func TestWindow(t *testing.T) {
	w, err := ParseWindow("03:00-05:00")
	if err != nil || w.Length() != 120 {
		t.Fatal(w, err)
	}
	at := func(h, m int) time.Time { return time.Date(2026, 12, 3, h, m, 0, 0, time.UTC) }
	if !w.Contains(at(3, 0)) || !w.Contains(at(4, 59)) || w.Contains(at(5, 0)) || w.Contains(at(2, 59)) {
		t.Error("contains")
	}
	n, _ := ParseWindow("23:00-01:00")
	if !n.Contains(at(23, 30)) || !n.Contains(at(0, 30)) || n.Contains(at(1, 0)) || n.Length() != 120 {
		t.Error("wrap")
	}
	for _, bad := range []string{"", "off", "03:00-03:00", "03:00-03:20", "3:00-5:00", "25:00-26:00", "03:00-05:00 "} {
		if _, err := ParseWindow(bad); err == nil {
			t.Errorf("%q accepted: the window cannot be switched off", bad)
		}
	}
}

// ---------------- life cycle ----------------

func TestCreateStartsSiteAndSwitchesGateway(t *testing.T) {
	r := newRig(t)
	r.must(sys, create("blog", "static", "blog.example.org", "www.example.org"))
	x := r.site("blog")
	if x.State != StateRunning || x.Slot != "a" || x.Port < 18000 || x.Tenant != System || !x.Gateway.OK {
		t.Fatalf("site: %+v", x)
	}
	// folders and starter file exist, config is root-owned and next to nothing the tenant can change
	for _, f := range []string{"hosting/blog/www/index.html", "hosting/blog/data", "hosting/blog/logs", "state/blog/compose-a.yaml", "state/blog/nginx-a.conf"} {
		if _, err := os.Stat(filepath.Join(r.dir, f)); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}
	if g := r.gw.Sites["blog"]; len(g.Hosts) != 2 || !strings.HasPrefix(g.Target, "127.0.0.1:") {
		t.Errorf("gateway: %+v", g)
	}
	if !r.eng.Networks["ws-blog"] {
		t.Error("own network missing")
	}
	// persisted: a new Store on the same file sees it
	st, err := (&Store{Path: r.svc.Store.Path}).Load()
	if err != nil || len(st.Sites) != 1 {
		t.Fatalf("sites.json: %v %v", st, err)
	}
	fi, _ := os.Stat(r.svc.Store.Path)
	if fi.Mode().Perm() != 0o640 {
		t.Errorf("sites.json mode %v", fi.Mode().Perm())
	}
}

func TestCreateFailureLeavesFailedSiteThatCanBeDeleted(t *testing.T) {
	r := newRig(t)
	r.eng.FailUp["ws-bad-a"] = os.ErrInvalid
	if _, err := r.do(sys, create("bad", "static")); err == nil {
		t.Fatal("expected failure")
	}
	if x := r.site("bad"); x.State != StateFailed || x.Error == "" {
		t.Fatalf("%+v", x)
	}
	delete(r.eng.FailUp, "ws-bad-a")
	r.must(sys, Request{Action: ActStart, ID: "bad"})
	if x := r.site("bad"); x.State != StateRunning {
		t.Fatalf("start after failure: %+v", x)
	}
}

func TestDuplicateIDAndDomain(t *testing.T) {
	r := newRig(t)
	r.must(sys, create("one", "static", "a.example.org"))
	if _, err := r.svc.Do(context.Background(), sys, create("one", "static")); model.KindOf(err) != model.KindConflict {
		t.Errorf("same ID: %v", err)
	}
	if _, err := r.svc.Do(context.Background(), sys, create("two", "static", "a.example.org")); model.KindOf(err) != model.KindConflict {
		t.Errorf("same domain: %v", err)
	}
	if _, err := r.svc.Do(context.Background(), sys, create("two", "static", "A.EXAMPLE.org")); model.KindOf(err) != model.KindConflict {
		t.Errorf("same domain other case: %v", err)
	}
	r.gw.Others = []string{"nas.example.org"}
	if _, err := r.svc.Do(context.Background(), sys, create("two", "static", "nas.example.org")); model.KindOf(err) != model.KindConflict {
		t.Errorf("gateway host: %v", err)
	}
	if _, err := r.svc.Do(context.Background(), sys, create("two", "static", "not a domain")); model.KindOf(err) != model.KindInvalid {
		t.Errorf("invalid: %v", err)
	}
	// the own domain stays valid when the site is changed
	d := []string{"a.example.org", "b.example.org"}
	r.must(sys, Request{Action: ActSettings, ID: "one", Domains: &d})
	if x := r.site("one"); len(x.Domains) != 2 {
		t.Errorf("%v", x.Domains)
	}
}

func TestDomainSuffixOnlyForTenants(t *testing.T) {
	r := newRig(t)
	r.svc.DomainSuffixes = []string{"meier.example.org"}
	if _, err := r.svc.Do(context.Background(), anna, create("shop", "static", "shop.other.com")); model.KindOf(err) != model.KindDenied {
		t.Errorf("tenant outside suffix: %v", err)
	}
	r.must(anna, create("shop", "static", "shop.meier.example.org"))
	r.must(sys, create("free", "static", "free.other.com"))
}

func TestStopStartRestartDelete(t *testing.T) {
	r := newRig(t)
	r.must(sys, create("s1", "static"))
	r.must(sys, Request{Action: ActStop, ID: "s1"})
	if r.site("s1").State != StateStopped {
		t.Fatal("not stopped")
	}
	r.must(sys, Request{Action: ActStart, ID: "s1"})
	if r.site("s1").State != StateRunning {
		t.Fatal("not started")
	}
	r.must(sys, Request{Action: ActRestart, ID: "s1"})
	// delete needs the ID typed in
	if _, err := r.svc.Do(context.Background(), sys, Request{Action: ActDelete, ID: "s1"}); err == nil {
		t.Fatal("delete without confirmation")
	}
	if _, err := r.svc.Do(context.Background(), sys, Request{Action: ActDelete, ID: "s1", Confirm: "other"}); err == nil {
		t.Fatal("delete with a wrong confirmation")
	}
	r.must(sys, Request{Action: ActDelete, ID: "s1", Confirm: "s1"})
	if st, _ := r.svc.Store.Load(); len(st.Sites) != 0 {
		t.Fatal("still there")
	}
	if r.eng.Networks["ws-s1"] {
		t.Error("network not removed")
	}
	if _, err := os.Stat(filepath.Join(r.dir, "hosting/s1/www")); err != nil {
		t.Error("files must stay without delete_data")
	}
	if _, err := os.Stat(filepath.Join(r.dir, "state/s1")); err == nil {
		t.Error("generated config must go")
	}
	r.must(sys, create("s2", "static"))
	r.must(sys, Request{Action: ActDelete, ID: "s2", Confirm: "s2", DeleteData: true})
	if _, err := os.Stat(filepath.Join(r.dir, "hosting/s2")); err == nil {
		t.Error("files must go with delete_data")
	}
}

func TestSettingsRollOnEnvAndLimits(t *testing.T) {
	r := newRig(t)
	r.must(sys, create("app", "python", "app.example.org"))
	first := r.site("app")
	env := map[string]string{"MODE": "prod"}
	lim := Limits{RAMMB: 512, CPUs: 1, DiskMB: 2048}
	r.must(sys, Request{Action: ActSettings, ID: "app", Env: &env, Limits: &lim})
	x := r.site("app")
	if x.Slot == first.Slot || x.Env["MODE"] != "prod" || x.Limits.RAMMB != 512 || x.State != StateRunning {
		t.Fatalf("%+v", x)
	}
	// the name only changes the record, no container is replaced
	before := len(r.eng.CallLog())
	n := "New name"
	r.must(sys, Request{Action: ActSettings, ID: "app", Name: &n})
	for _, c := range r.eng.CallLog()[before:] {
		if !strings.HasPrefix(c, "gateway") {
			t.Errorf("name change touched containers: %v", c)
		}
	}
	if rt := "node"; true {
		if _, err := r.svc.Do(context.Background(), sys, Request{Action: ActSettings, ID: "app", Runtime: rt}); err == nil {
			t.Error("runtime change accepted")
		}
	}
}

// ---------------- rolling update ----------------

func idx(log []string, prefix string) int {
	for i, l := range log {
		if strings.HasPrefix(l, prefix) {
			return i
		}
	}
	return -1
}

func TestRollingUpdateOrder(t *testing.T) {
	r := newRig(t)
	r.must(sys, create("web", "static", "web.example.org"))
	old := r.site("web")
	// nothing new: no restart
	n := len(r.eng.CallLog())
	r.must(sys, Request{Action: ActRoll, ID: "web"})
	if got := r.eng.CallLog()[n:]; idx(got, "up ") >= 0 {
		t.Fatalf("up although the image did not change: %v", got)
	}
	if x := r.site("web"); x.Update.Result != "current" || x.Update.LastCheck == "" || x.Slot != old.Slot {
		t.Fatalf("%+v", x.Update)
	}
	// a newer image arrives
	r.eng.Publish("nginx:1.28-alpine")
	n = len(r.eng.CallLog())
	log := r.must(sys, Request{Action: ActRoll, ID: "web"})
	calls := r.eng.CallLog()[n:]
	pull, up, gw, down := idx(calls, "pull ws-web-b"), idx(calls, "up ws-web-b"), idx(calls, "gateway apply web 127.0.0.1:"), idx(calls, "down ws-web-a")
	if !(pull >= 0 && pull < up && up < gw && gw < down) {
		t.Fatalf("order pull<up<gateway<down violated: %v\n%s", calls, log)
	}
	x := r.site("web")
	if x.Slot != "b" || x.Port == old.Port || x.Update.Result != "ok" || x.Update.LastUpdate == "" || x.State != StateRunning || !x.Gateway.OK {
		t.Fatalf("%+v", x)
	}
	if !strings.HasSuffix(r.gw.Sites["web"].Target, ":"+itoa(x.Port)) {
		t.Errorf("gateway target %s, site port %d", r.gw.Sites["web"].Target, x.Port)
	}
	// and back to slot a
	r.eng.Publish("nginx:1.28-alpine")
	r.must(sys, Request{Action: ActRoll, ID: "web"})
	if r.site("web").Slot != "a" {
		t.Error("slots do not alternate")
	}
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func TestRollingUpdateRollsBackWhenUnhealthy(t *testing.T) {
	r := newRig(t)
	r.must(sys, create("web", "static", "web.example.org"))
	old := r.site("web")
	r.eng.Publish("nginx:1.28-alpine")
	r.eng.Unhealthy["ws-web-b"] = true
	n := len(r.eng.CallLog())
	out, err := r.do(sys, Request{Action: ActRoll, ID: "web"})
	if err == nil || !strings.Contains(err.Error(), "unhealthy") {
		t.Fatalf("err %v\n%s", err, out)
	}
	calls := r.eng.CallLog()[n:]
	if idx(calls, "gateway apply") >= 0 {
		t.Errorf("gateway switched although the new version is unhealthy: %v", calls)
	}
	if idx(calls, "down ws-web-b") < 0 || idx(calls, "down ws-web-a") >= 0 {
		t.Errorf("the new containers must go and the old stay: %v", calls)
	}
	x := r.site("web")
	if x.Slot != old.Slot || x.Port != old.Port || x.State != StateRunning || x.Update.Result != "failed" || x.Update.Error == "" || x.Error == "" {
		t.Fatalf("%+v", x)
	}
}

func TestRollingUpdateRollsBackWhenGatewayFails(t *testing.T) {
	r := newRig(t)
	r.must(sys, create("web", "static", "web.example.org"))
	old := r.site("web")
	r.eng.Publish("nginx:1.28-alpine")
	r.gw.FailApply = os.ErrPermission
	if _, err := r.do(sys, Request{Action: ActRoll, ID: "web"}); err == nil {
		t.Fatal("expected failure")
	}
	x := r.site("web")
	if x.Slot != old.Slot || x.State != StateRunning || !x.Gateway.OK {
		t.Fatalf("%+v", x)
	}
	if idx(r.eng.CallLog(), "down ws-web-b") < 0 {
		t.Error("new containers not removed")
	}
}

func TestRollingUpdatePullFailureKeepsOldVersion(t *testing.T) {
	r := newRig(t)
	r.must(sys, create("web", "static"))
	r.eng.FailPull = os.ErrDeadlineExceeded
	if _, err := r.do(sys, Request{Action: ActRoll, ID: "web"}); err == nil {
		t.Fatal("expected failure")
	}
	if x := r.site("web"); x.State != StateRunning || x.Slot != "a" || x.Update.Result != "failed" {
		t.Fatalf("%+v", x)
	}
}

func TestBusySiteRefusesSecondAction(t *testing.T) {
	r := newRig(t)
	r.must(sys, create("web", "static"))
	r.svc.set("web", func(x *Site) { x.State = StateUpdating })
	if _, err := r.svc.Do(context.Background(), sys, Request{Action: ActStop, ID: "web"}); model.KindOf(err) != model.KindBusy {
		t.Errorf("%v", err)
	}
}

func TestDueAndAutoPlan(t *testing.T) {
	r := newRig(t)
	r.must(sys, create("web", "static"))
	r.must(sys, create("late", "static"))
	win := "10:00-11:00"
	r.must(sys, Request{Action: ActSettings, ID: "late", UpdateWindow: &win})
	at := func(h int) { r.svc.Now = func() time.Time { return time.Date(2026, 12, 3, h, 5, 0, 0, time.Local) } }
	at(1)
	if d := r.svc.Due(); len(d) != 0 {
		t.Errorf("outside the windows: %v", d)
	}
	at(3)
	if d := r.svc.Due(); len(d) != 1 || d[0] != "web" {
		t.Errorf("default window: %v", d)
	}
	at(10)
	if d := r.svc.Due(); len(d) != 1 || d[0] != "late" {
		t.Errorf("own window: %v", d)
	}
	at(3)
	p, err := r.svc.AutoPlan("web")
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Run(context.Background(), func(string) {}); err != nil {
		t.Fatal(err)
	}
	if d := r.svc.Due(); len(d) != 0 {
		t.Errorf("checked today: %v", d)
	}
	// window cannot be switched off by a tenant
	off := "off"
	if _, err := r.svc.Do(context.Background(), sys, Request{Action: ActSettings, ID: "web", UpdateWindow: &off}); err == nil {
		t.Error("window switched off")
	}
	short := "03:00-03:10"
	if _, err := r.svc.Do(context.Background(), sys, Request{Action: ActSettings, ID: "web", UpdateWindow: &short}); err == nil {
		t.Error("window of 10 minutes accepted")
	}
}

// ---------------- rights and tenants ----------------

func TestTenantBoundaries(t *testing.T) {
	r := newRig(t)
	r.auth.st.Tenants[0].Limits = tenant.Limits{}
	r.must(anna, create("meier-blog", "static"))
	r.must(hans, create("huber-shop", "static"))
	r.must(sys, create("sysweb", "static"))
	ids := func(a model.Actor) string {
		ov, err := r.svc.List(context.Background(), a)
		if err != nil {
			return "ERR " + err.Error()
		}
		var l []string
		for _, s := range ov.Sites {
			l = append(l, s.ID)
		}
		return strings.Join(l, ",")
	}
	if got := ids(anna); got != "meier-blog" {
		t.Errorf("anna sees %s", got)
	}
	if got := ids(ben); got != "meier-blog" {
		t.Errorf("ben (hosting permission) sees %s", got)
	}
	if got := ids(hans); got != "huber-shop" {
		t.Errorf("hans sees %s", got)
	}
	if got := ids(sys); got != "huber-shop,meier-blog,sysweb" {
		t.Errorf("sysadmin sees %s", got)
	}
	if got := ids(enter); got != "meier-blog" {
		t.Errorf("sysadmin acting in meier sees %s", got)
	}
	if got := ids(cora); !strings.HasPrefix(got, "ERR") {
		t.Errorf("cora has no hosting permission but sees %s", got)
	}
	// foreign sites do not exist for a tenant: every operation answers "not found"
	ctx := context.Background()
	for _, req := range []Request{{Action: ActStop, ID: "huber-shop"}, {Action: ActStart, ID: "huber-shop"}, {Action: ActDelete, ID: "huber-shop", Confirm: "huber-shop"},
		{Action: ActRoll, ID: "huber-shop"}, {Action: ActSettings, ID: "huber-shop", Name: new(string)}, {Action: ActStop, ID: "sysweb"}} {
		if _, err := r.svc.Do(ctx, anna, req); model.KindOf(err) != model.KindNotFound {
			t.Errorf("%s %s by anna: %v", req.Action, req.ID, err)
		}
	}
	if _, err := r.svc.Get(ctx, anna, "huber-shop"); model.KindOf(err) != model.KindNotFound {
		t.Errorf("get: %v", err)
	}
	if _, err := r.svc.Logs(ctx, anna, "huber-shop", 10); model.KindOf(err) != model.KindNotFound {
		t.Errorf("logs: %v", err)
	}
	if _, err := r.svc.Stats(ctx, anna, "huber-shop"); model.KindOf(err) != model.KindNotFound {
		t.Errorf("stats: %v", err)
	}
	if _, err := r.svc.Do(ctx, anna, create("x1", "static")); err != nil {
		t.Errorf("anna create: %v", err)
	}
	// without the permission nothing works
	if _, err := r.svc.Do(ctx, cora, create("c1", "static")); model.KindOf(err) != model.KindDenied {
		t.Errorf("cora: %v", err)
	}
	// a request that names another tenant than the membership says
	if _, err := r.svc.List(ctx, model.Actor{User: "meier.anna", Tenant: "huber"}); model.KindOf(err) != model.KindDenied {
		t.Errorf("forged tenant: %v", err)
	}
	if _, err := r.svc.List(ctx, model.Actor{User: "meier.anna"}); model.KindOf(err) != model.KindDenied {
		t.Errorf("no tenant: %v", err)
	}
	// a stranger
	if _, err := r.svc.List(ctx, model.Actor{User: "mallory", Tenant: "meier"}); model.KindOf(err) != model.KindDenied {
		t.Errorf("stranger: %v", err)
	}
	// a tenant admin cannot create for another tenant
	req := create("evil", "static")
	req.Tenant = "huber"
	r.must(anna, req)
	if x := r.site("evil"); x.Tenant != "meier" {
		t.Errorf("tenant of the new site: %s", x.Tenant)
	}
	// the sysadmin may name the tenant, the owner is its administrator, files go below the tenant folder
	req = create("for-huber", "static")
	req.Tenant = "huber"
	r.must(sys, req)
	if x := r.site("for-huber"); x.Tenant != "huber" || x.Owner != "huber.hans" {
		t.Errorf("%+v", x)
	}
	if _, err := os.Stat(filepath.Join(r.dir, "tenants/huber/sites/for-huber/www/index.html")); err != nil {
		t.Error(err)
	}
	// disabled tenants have no hosting
	r.auth.st.Tenants[0].Disabled = true
	if _, err := r.svc.List(ctx, anna); model.KindOf(err) != model.KindDenied {
		t.Errorf("disabled tenant: %v", err)
	}
}

func TestTenantLimits(t *testing.T) {
	r := newRig(t)
	big := Limits{RAMMB: 400, CPUs: 0.5}
	one := create("one", "static")
	one.Limits = &big
	r.must(anna, one)
	two := create("two", "static")
	two.Limits = &big
	if _, err := r.svc.Do(context.Background(), anna, two); err == nil || !strings.Contains(err.Error(), "memory limit") {
		t.Errorf("RAM limit: %v", err)
	}
	small := create("two", "static")
	small.Limits = &Limits{RAMMB: 128}
	r.must(anna, small)
}

func TestTenantSiteCountAndRAM(t *testing.T) {
	r := newRig(t)
	r.auth.st.Tenants[0].Limits = tenant.Limits{Sites: 2, RAMMB: 600}
	r.must(anna, create("one", "static")) // 256
	r.must(anna, create("two", "static")) // 512 total
	if _, err := r.svc.Do(context.Background(), anna, create("three", "static")); err == nil || !strings.Contains(err.Error(), "limit of 2 sites") {
		t.Errorf("site limit: %v", err)
	}
	big := Limits{RAMMB: 1024}
	if _, err := r.svc.Do(context.Background(), anna, Request{Action: ActSettings, ID: "one", Limits: &big}); err == nil || !strings.Contains(err.Error(), "memory limit") {
		t.Errorf("raising the memory over the limit: %v", err)
	}
	// php needs 64 MB more for its web server
	r.auth.st.Tenants[0].Limits = tenant.Limits{RAMMB: 300}
	if _, err := r.svc.Do(context.Background(), anna, create("p", "php")); err == nil {
		t.Error("php 256+64 MB inside a 300 MB tenant limit")
	}
}

func TestCannotRunAsRoot(t *testing.T) {
	r := newRig(t)
	r.svc.Host = OSHost{Roots: []string{r.dir}}
	if _, err := r.svc.Do(context.Background(), model.Actor{User: "admin"}, create("x1", "static")); err == nil {
		t.Error("expected an error for the account that does not exist here")
	}
	if _, _, err := (OSHost{}).Identity("", "root"); err == nil {
		t.Error("root accepted as the owner of a site")
	}
}

func TestHostRemoveStaysInsideRoots(t *testing.T) {
	d := t.TempDir()
	h := OSHost{Roots: []string{d}}
	for _, p := range []string{"/", "/etc", d, filepath.Join(d, ".."), "/home"} {
		if err := h.Remove(p); err == nil {
			t.Errorf("Remove(%q) accepted", p)
		}
	}
	sub := filepath.Join(d, "a", "b")
	os.MkdirAll(sub, 0o755)
	if err := h.Remove(sub); err != nil {
		t.Error(err)
	}
}

func TestCheckFolderRefusesSymlink(t *testing.T) {
	d := t.TempDir()
	os.MkdirAll(filepath.Join(d, "data"), 0o755)
	os.MkdirAll(filepath.Join(d, "logs"), 0o755)
	os.Symlink("/etc", filepath.Join(d, "www"))
	if err := (OSHost{}).CheckFolder(d); err == nil {
		t.Error("symlinked www accepted")
	}
}

func TestStoreDoesNotOverwriteUnreadableFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sites.json")
	os.WriteFile(p, []byte("{broken"), 0o640)
	s := &Store{Path: p}
	if err := s.Update(func(st *State) error { st.put(Site{ID: "x1"}); return nil }); err == nil {
		t.Fatal("overwrote an unreadable file")
	}
	if b, _ := os.ReadFile(p); string(b) != "{broken" {
		t.Error("file changed")
	}
}

func TestStatsAndLogsAndView(t *testing.T) {
	r := newRig(t)
	r.must(sys, create("web", "php", "web.example.org"))
	ctx := context.Background()
	ov, err := r.svc.List(ctx, sys)
	if err != nil || len(ov.Sites) != 1 {
		t.Fatal(err, ov)
	}
	v := ov.Sites[0]
	if v.Live.Status != "running" || len(v.Live.Containers) != 2 || v.Usage == nil || v.URL != "https://web.example.org" || !v.DomainInfo[0].TLS.OK || v.Window != "03:00-05:00" {
		t.Errorf("%+v", v)
	}
	u, err := r.svc.Stats(ctx, sys, "web")
	if err != nil || u.MemMB <= 0 {
		t.Errorf("%v %+v", err, u)
	}
	l, err := r.svc.Logs(ctx, sys, "web", 5)
	if err != nil || len(l) == 0 || len(l) > 5 {
		t.Errorf("%v %v", err, l)
	}
	r.must(sys, Request{Action: ActStop, ID: "web"})
	ov, _ = r.svc.List(ctx, sys)
	if ov.Sites[0].Live.Status != "stopped" || ov.Sites[0].Usage != nil {
		t.Errorf("%+v", ov.Sites[0].Live)
	}
	if _, err := r.svc.Stats(ctx, sys, "web"); err == nil {
		t.Error("stats of a stopped site")
	}
}

func TestStarterTemplates(t *testing.T) {
	for _, rt := range Runtimes() {
		got := Starter(rt.ID, "welcome")
		if len(got) == 0 {
			t.Errorf("%s: no starter file", rt.ID)
		}
		if len(Starter(rt.ID, "empty")) != 0 {
			t.Errorf("%s: empty template has files", rt.ID)
		}
	}
	for _, f := range []string{"python.sh", "node.sh", "java.sh"} {
		if !strings.HasPrefix(tmpl("scripts/"+f), "#!/bin/sh") {
			t.Errorf("%s", f)
		}
	}
}

func TestAllocPortParallelJobsGetDifferentPorts(t *testing.T) {
	s := &Service{Host: testHost{OSHost{Roots: []string{t.TempDir()}}}}
	st := State{}
	seen := map[int]bool{}
	for i := 0; i < 5; i++ {
		p, err := s.allocPort(st, Site{})
		if err != nil {
			t.Fatal(err)
		}
		if seen[p] {
			t.Fatalf("port %d handed out twice while the first roll still runs", p)
		}
		seen[p] = true
	}
}

// Members can replace "sites" of their tenant folder by a link. The root helper must neither
// delete nor change anything behind such a link.
func TestRemoveFollowsIntermediateSymlink(t *testing.T) {
	base := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside")
	os.MkdirAll(filepath.Join(outside, "docker", "data"), 0o755)
	os.WriteFile(filepath.Join(outside, "docker", "data", "f"), []byte("x"), 0o644)
	os.MkdirAll(filepath.Join(base, "acme"), 0o755)
	if err := os.Symlink(outside, filepath.Join(base, "acme", "sites")); err != nil {
		t.Fatal(err)
	}
	h := OSHost{Roots: []string{base}}
	if err := h.Remove(filepath.Join(base, "acme", "sites", "docker")); err == nil {
		t.Error("a link in the middle of the path was accepted")
	}
	if _, err := os.Stat(filepath.Join(outside, "docker", "data", "f")); err != nil {
		t.Fatalf("the target of the link was deleted: %v", err)
	}
}

func TestRemoveLastComponentLinkAndTree(t *testing.T) {
	base := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside")
	os.MkdirAll(outside, 0o755)
	os.WriteFile(filepath.Join(outside, "keep"), []byte("x"), 0o644)
	h := OSHost{Roots: []string{base}}
	// the last component is a link: only the link goes
	os.MkdirAll(filepath.Join(base, "acme", "sites"), 0o755)
	os.Symlink(outside, filepath.Join(base, "acme", "sites", "blog"))
	if err := h.Remove(filepath.Join(base, "acme", "sites", "blog")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(base, "acme", "sites", "blog")); err == nil {
		t.Error("link still there")
	}
	if _, err := os.Stat(filepath.Join(outside, "keep")); err != nil {
		t.Error("target deleted")
	}
	// a link inside the tree is removed, not followed
	site := filepath.Join(base, "acme", "sites", "shop")
	os.MkdirAll(filepath.Join(site, "www", "deep"), 0o755)
	os.WriteFile(filepath.Join(site, "www", "deep", "f"), []byte("x"), 0o644)
	os.Symlink(outside, filepath.Join(site, "www", "lnk"))
	if err := h.Remove(site); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(site); err == nil {
		t.Error("site still there")
	}
	if _, err := os.Stat(filepath.Join(outside, "keep")); err != nil {
		t.Error("followed a link inside the tree")
	}
	// missing is fine
	if err := h.Remove(filepath.Join(base, "nothere", "x")); err != nil {
		t.Error(err)
	}
}

func TestPrepareFollowsNoLinks(t *testing.T) {
	base := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside")
	os.MkdirAll(outside, 0o777)
	os.Chmod(outside, 0o777)
	h := OSHost{Roots: []string{base}}
	uid, gid := os.Getuid(), os.Getgid()
	mode := func(p string) os.FileMode { fi, _ := os.Stat(p); return fi.Mode().Perm() }

	// "sites" is a link
	os.MkdirAll(filepath.Join(base, "acme"), 0o755)
	os.Symlink(outside, filepath.Join(base, "acme", "sites"))
	if err := h.Prepare(filepath.Join(base, "acme", "sites", "blog"), uid, gid, map[string][]byte{"index.html": []byte("x")}); err == nil {
		t.Error("link as sites accepted")
	}
	if ents, _ := os.ReadDir(outside); len(ents) != 0 {
		t.Errorf("wrote behind the link: %v", ents)
	}
	// the site folder is a link
	os.Remove(filepath.Join(base, "acme", "sites"))
	os.MkdirAll(filepath.Join(base, "acme", "sites"), 0o755)
	os.Symlink(outside, filepath.Join(base, "acme", "sites", "blog"))
	if err := h.Prepare(filepath.Join(base, "acme", "sites", "blog"), uid, gid, nil); err == nil {
		t.Error("link as site folder accepted")
	}
	// www is a link
	os.Remove(filepath.Join(base, "acme", "sites", "blog"))
	os.MkdirAll(filepath.Join(base, "acme", "sites", "blog"), 0o755)
	os.Symlink(outside, filepath.Join(base, "acme", "sites", "blog", "www"))
	if err := h.Prepare(filepath.Join(base, "acme", "sites", "blog"), uid, gid, map[string][]byte{"index.html": []byte("x")}); err == nil {
		t.Error("link as www accepted")
	}
	if ents, _ := os.ReadDir(outside); len(ents) != 0 || mode(outside) != 0o777 {
		t.Errorf("changed behind the link: %v %v", ents, mode(outside))
	}
	// a path outside the roots is refused
	if err := h.Prepare(filepath.Join(t.TempDir(), "x"), uid, gid, nil); err == nil {
		t.Error("path outside the roots accepted")
	}
	// normal case
	os.Remove(filepath.Join(base, "acme", "sites", "blog", "www"))
	if err := h.Prepare(filepath.Join(base, "acme", "sites", "blog"), uid, gid, map[string][]byte{"index.html": []byte("hi")}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(base, "acme", "sites", "blog", "www", "index.html")); string(b) != "hi" {
		t.Errorf("starter file: %q", b)
	}
	if fi, _ := os.Stat(filepath.Join(base, "acme", "sites", "blog", "data")); fi.Mode()&os.ModeSetgid == 0 || fi.Mode().Perm() != 0o770 {
		t.Errorf("data mode %v", fi.Mode())
	}
}

func TestTenantDomainsPublicAndCaps(t *testing.T) {
	r := newRig(t)
	// no suffixes: a tenant account cannot set own domains, the administrator can
	if _, err := r.do(anna, create("blog", "static", "blog.example.net")); err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Errorf("tenant domain without suffixes: %v", err)
	}
	r.must(anna, create("blog", "static"))
	if _, err := r.do(anna, Request{Action: ActSettings, ID: "blog", Domains: &[]string{"blog.example.net"}}); err == nil {
		t.Error("tenant must not add a domain without suffixes")
	}
	r.must(sys, Request{Action: ActSettings, ID: "blog", Domains: &[]string{"blog.example.net"}})
	// an existing domain stays when the tenant saves other settings, but no other one can be added
	nm := "Blog"
	r.must(anna, Request{Action: ActSettings, ID: "blog", Name: &nm, Domains: &[]string{"blog.example.net"}})
	if _, err := r.do(anna, Request{Action: ActSettings, ID: "blog", Domains: &[]string{"blog.example.net", "other.example.net"}}); err == nil {
		t.Error("a second domain must be refused")
	}
	// public: only the administrator, unless the device allows it
	yes := true
	if _, err := r.do(anna, Request{Action: ActSettings, ID: "blog", Public: &yes}); err == nil || !strings.Contains(err.Error(), "public") {
		t.Errorf("tenant public: %v", err)
	}
	r.svc.TenantPublic = true
	r.must(anna, Request{Action: ActSettings, ID: "blog", Public: &yes})
	// caps per site
	r.must(hans, create("hub", "static"))
	lim := Limits{RAMMB: 8192, CPUs: 0.5, DiskMB: 100}
	if _, err := r.do(hans, Request{Action: ActSettings, ID: "hub", Limits: &lim}); err == nil || !strings.Contains(err.Error(), "at most 4096 MB") {
		t.Errorf("RAM above the cap must be refused for a tenant: %v", err)
	}
	lim = Limits{RAMMB: 128, CPUs: 8, DiskMB: 100}
	if _, err := r.do(hans, Request{Action: ActSettings, ID: "hub", Limits: &lim}); err == nil || !strings.Contains(err.Error(), "at most 4 CPUs") {
		t.Errorf("CPUs above the cap must be refused for a tenant: %v", err)
	}
	lim = Limits{RAMMB: 8192, CPUs: 8, DiskMB: 100}
	r.must(sys, Request{Action: ActSettings, ID: "hub", Limits: &lim})
}

func TestComposeFileWithSiteEnvIsRootOnly(t *testing.T) {
	r := newRig(t)
	env := map[string]string{"API_KEY": "s3cret"}
	r.must(anna, Request{Action: ActCreate, ID: "blog", Runtime: "node", Env: &env})
	site := r.site("blog")
	fi, err := os.Stat(filepath.Join(r.svc.StateDir, "blog", "compose-"+site.Slot+".yaml"))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("compose file: %v %v", fi, err)
	}
}
