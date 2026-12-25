package gateway

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"nasportal/internal/origin"
)

func writeCert(t *testing.T, dir, name string, names []string, notAfter time.Time) string {
	t.Helper()
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: names[0]}, DNSNames: names,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: notAfter}
	der, _ := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	p := filepath.Join(dir, name, "fullchain.pem")
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(p, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644)
	return p
}

type fakeNginx struct {
	calls  []string
	failT  bool
	failRl bool
}

func (f *fakeNginx) run(_ context.Context, args ...string) (string, error) {
	f.calls = append(f.calls, strings.Join(args, " "))
	if args[0] == "-t" && f.failT {
		return "emerg: unexpected", errors.New("exit 1")
	}
	if args[0] == "-s" && f.failRl {
		return "", errors.New("exit 1")
	}
	return "", nil
}

func newMgr(t *testing.T, f *fakeNginx) (*Manager, string) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "sites-available"), 0o755)
	os.MkdirAll(filepath.Join(root, "sites-enabled"), 0o755)
	nets, err := origin.Parse(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	cert := writeCert(t, filepath.Join(root, "live"), "disk.example.org", []string{"disk.example.org", "*.disk.example.org"}, time.Now().Add(60*24*time.Hour))
	return &Manager{SitesAvailable: filepath.Join(root, "sites-available"), SitesEnabled: filepath.Join(root, "sites-enabled"),
		CertDir: filepath.Join(root, "live"), Env: Env{Nets: nets, ErrorDir: filepath.Join(root, "pages")},
		Store: &Store{Path: filepath.Join(root, "state", "gateway.json")}, Nginx: f.run}, cert
}

func svc(cert string) Service {
	return Service{Kind: "app", ID: "vikunja", Name: "Vikunja", Target: "127.0.0.1:13456", Scheme: "http", Port: 3456,
		Host: "disk.example.org", Certificate: cert, Networks: DefaultNetworks(), Enabled: true}
}

func TestRenderDefaultsHomeNetworkOnly(t *testing.T) {
	m, cert := newMgr(t, &fakeNginx{})
	st, _ := m.Store.Load()
	conf, err := Render(svc(cert), st.Defaults, m.Env)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"listen 3456 ssl;", "proxy_pass http://127.0.0.1:13456;", "allow 192.168.0.0/16;", "allow 127.0.0.0/8;", "deny all;",
		"limit_req zone=gw_rate_vikunja", "error_page 502 =503 /_gw/502.html;", "error_page 504 =503 /_gw/504.html;", "location = /_gw_state.json", "X-Content-Type-Options", "frame-ancestors 'self'",
		"privkey.pem;", "access_log /var/log/nginx/gateway-vikunja.log;"} {
		if !strings.Contains(conf, want) {
			t.Errorf("missing %q in\n%s", want, conf)
		}
	}
	if strings.Contains(conf, "Strict-Transport-Security") || strings.Contains(conf, "10.213.218.") || strings.Contains(conf, "auth_request") {
		t.Errorf("HSTS, tunnel network or sign-in in the default:\n%s", conf)
	}
}

func TestRenderNetworksSignInAndHostMode(t *testing.T) {
	m, cert := newMgr(t, &fakeNginx{})
	st, _ := m.Store.Load()
	d := svc(cert)
	d.Networks = Networks{LAN: true, Tunnel: true, Custom: []string{"203.0.113.7/24"}}
	d.Auth = true
	conf, _ := Render(d, st.Defaults, m.Env)
	for _, want := range []string{"allow 10.213.218.0/30;", "allow 203.0.113.0/24;", "auth_request /_gw_auth;", "/api/auth/verify"} {
		if !strings.Contains(conf, want) {
			t.Errorf("missing %q", want)
		}
	}
	d.Networks = Networks{Internet: true}
	conf, _ = Render(d, st.Defaults, m.Env)
	if strings.Contains(conf, "deny all") || strings.Contains(conf, "allow 1") {
		t.Errorf("internet access renders a filter:\n%s", conf)
	}
	d.Mode, d.Host = "host", "vikunja.disk.example.org"
	conf, _ = Render(d, st.Defaults, m.Env)
	if !strings.Contains(conf, "listen 443 ssl;") || !strings.Contains(conf, "server_name vikunja.disk.example.org;") {
		t.Errorf("host mode:\n%s", conf)
	}
	if !(Service{Networks: Networks{Tunnel: true}}).LocksOutHome() || svc(cert).LocksOutHome() {
		t.Error("lock-out detection")
	}
}

func TestValidateRejectsInjection(t *testing.T) {
	m, cert := newMgr(t, &fakeNginx{})
	st, _ := m.Store.Load()
	for name, mod := range map[string]func(*Service){
		"id":     func(d *Service) { d.ID = "../etc" },
		"target": func(d *Service) { d.Target = "127.0.0.1:1;} server {" },
		"cert":   func(d *Service) { d.Certificate = "/etc/x.pem;\nroot /" },
		"upload": func(d *Service) { d.MaxUpload = "1g; deny" },
		"net":    func(d *Service) { d.Networks.Custom = []string{"1.2.3.4/33"} },
		"port":   func(d *Service) { d.Port = 0 },
		"mode":   func(d *Service) { d.Mode = "sni" },
		"scheme": func(d *Service) { d.Scheme = "ftp" },
		"host":   func(d *Service) { d.Mode, d.Host = "host", "a b" },
		"kind":   func(d *Service) { d.Kind = "x" },
	} {
		d := svc(cert)
		mod(&d)
		if _, err := Render(d, st.Defaults, m.Env); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestApplyRemoveAndStore(t *testing.T) {
	f := &fakeNginx{}
	m, _ := newMgr(t, f)
	d := svc("auto")
	if err := m.Apply(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	avail := filepath.Join(m.SitesAvailable, "ananas-gw-vikunja.conf")
	if _, err := os.Stat(avail); err != nil {
		t.Fatal(err)
	}
	if l, err := os.Readlink(filepath.Join(m.SitesEnabled, "ananas-gw-vikunja.conf")); err != nil || !strings.HasSuffix(l, "sites-available/ananas-gw-vikunja.conf") {
		t.Fatalf("link %q %v", l, err)
	}
	for _, p := range []string{"502.html", "503.html", "504.html", "403.html", "429.html"} {
		b, err := os.ReadFile(filepath.Join(m.Env.ErrorDir, "vikunja", p))
		if err != nil || !strings.Contains(string(b), "Vikunja") || !strings.Contains(string(b), "ananas_theme") {
			t.Fatalf("%s: %v", p, err)
		}
	}
	if strings.Join(f.calls, "|") != "-t|-s reload" {
		t.Fatalf("calls %v", f.calls)
	}
	st, _ := m.Store.Load()
	if s := st.Services["vikunja"]; s.Certificate == "auto" || !strings.HasSuffix(s.Certificate, "fullchain.pem") {
		t.Fatalf("stored %+v", s)
	}
	f.calls = nil
	if err := m.Apply(context.Background(), d); err != nil || strings.Contains(strings.Join(f.calls, "|"), "reload") {
		t.Fatalf("not idempotent: %v %v", err, f.calls)
	}
	f.calls = nil
	if err := m.Remove(context.Background(), "vikunja"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(avail); err == nil {
		t.Fatal("file stays")
	}
	if st, _ := m.Store.Load(); len(st.Services) != 0 {
		t.Fatal("entry stays")
	}
	f.calls = nil
	if err := m.Remove(context.Background(), "vikunja"); err != nil || len(f.calls) != 0 {
		t.Fatalf("%v %v", err, f.calls)
	}
}

func TestApplyRollsBack(t *testing.T) {
	f := &fakeNginx{failT: true}
	m, _ := newMgr(t, f)
	err := m.Apply(context.Background(), svc("auto"))
	if err == nil || !strings.Contains(err.Error(), "removed again") {
		t.Fatalf("%v", err)
	}
	if _, e := os.Stat(filepath.Join(m.SitesAvailable, "ananas-gw-vikunja.conf")); e == nil {
		t.Fatal("broken file left")
	}
	if _, e := os.Lstat(filepath.Join(m.SitesEnabled, "ananas-gw-vikunja.conf")); e == nil {
		t.Fatal("link left")
	}
	if st, _ := m.Store.Load(); len(st.Services) != 0 {
		t.Fatal("stored although it failed")
	}
	for _, c := range f.calls {
		if strings.Contains(c, "reload") {
			t.Fatal("reloaded a configuration that failed the test")
		}
	}
	f.failT = false
	if err := m.Apply(context.Background(), svc("auto")); err != nil {
		t.Fatal(err)
	}
	good, _ := os.ReadFile(filepath.Join(m.SitesAvailable, "ananas-gw-vikunja.conf"))
	f.failT = true
	d := svc("auto")
	d.RateLimit = 5
	if err := m.Apply(context.Background(), d); err == nil {
		t.Fatal("expected failure")
	}
	now, _ := os.ReadFile(filepath.Join(m.SitesAvailable, "ananas-gw-vikunja.conf"))
	if string(now) != string(good) {
		t.Fatal("previous configuration not restored")
	}
}

func TestNoNginxAndCertificates(t *testing.T) {
	m := &Manager{Store: &Store{Path: filepath.Join(t.TempDir(), "g.json")}}
	if a := m.Available(); a.OK || a.Nginx || a.Reason == "" {
		t.Fatalf("%+v", a)
	}
	if err := m.Apply(context.Background(), svc("auto")); err == nil {
		t.Fatal("no nginx must refuse")
	}
	f := &fakeNginx{}
	m, _ = newMgr(t, f)
	// host mode needs a certificate that covers the name
	d := svc("auto")
	d.Mode, d.Host = "host", "app.other.net"
	if err := m.Apply(context.Background(), d); !errors.Is(err, ErrNoCertificate) || len(f.calls) != 0 {
		t.Fatalf("%v %v", err, f.calls)
	}
	d.Host = "vikunja.disk.example.org" // covered by the wildcard
	if err := m.Apply(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	// an expired certificate is not valid
	m2, _ := newMgr(t, &fakeNginx{})
	writeCert(t, m2.CertDir, "disk.example.org", []string{"disk.example.org"}, time.Now().Add(-time.Hour))
	if m2.Available().OK {
		t.Fatal("expired certificate accepted")
	}
}

func TestErrorPagesStatesAndPortalLink(t *testing.T) {
	d := svc("/x/fullchain.pem")
	d.Kind, d.ID, d.Name = "vm", "vm-ha", "Home <Assistant>"
	pages, err := ErrorPages(d)
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range []string{"502.html", "503.html", "504.html"} {
		p := pages[code]
		for _, want := range []string{"/_gw_state.json", `"stopped"`, `"port_closed"`, `"starting"`, "Home &lt;Assistant&gt;", "/vms'", "Zum Portal"} {
			if !strings.Contains(p, want) {
				t.Errorf("%s: missing %q", code, want)
			}
		}
		if strings.Contains(p, "Home <Assistant>") || strings.Contains(p, "{{") {
			t.Errorf("%s: unescaped name or unreplaced placeholder", code)
		}
	}
	if !strings.Contains(pages["403.html"], "if(false){") {
		t.Error("403 page must not poll")
	}
	if PortalPath("app") != "/apps" || PortalPath("url") != "/gateway" {
		t.Error("portal path")
	}
}

func TestStateFileAndObserve(t *testing.T) {
	m, _ := newMgr(t, &fakeNginx{})
	now := time.Now().Truncate(time.Second)
	m.Now = func() time.Time { return now }
	if err := m.Apply(context.Background(), svc("auto")); err != nil {
		t.Fatal(err)
	}
	m.Probe = func(context.Context, string) string { return StatePortClosed }
	m.Backing = func(context.Context, Service) string { return "stopped" }
	got, err := m.RefreshStates(context.Background())
	if err != nil || got["vikunja"] != StateStopped {
		t.Fatalf("%v %v", got, err)
	}
	ps := m.ReadState("vikunja")
	if ps.State != StateStopped || !ps.Since.Equal(now) {
		t.Fatalf("%+v", ps)
	}
	b, _ := os.ReadFile(filepath.Join(m.Env.ErrorDir, "vikunja", "state.json"))
	if !strings.Contains(string(b), `"state":"stopped"`) {
		t.Fatalf("%s", b)
	}
	// running container, closed port = starting; since moves with the change only
	now = now.Add(2 * time.Minute)
	m.Backing = func(context.Context, Service) string { return "running" }
	if got, _ := m.RefreshStates(context.Background()); got["vikunja"] != StateStarting {
		t.Fatalf("%v", got)
	}
	if ps := m.ReadState("vikunja"); !ps.Since.Equal(now) {
		t.Fatalf("since %v", ps.Since)
	}
	now = now.Add(5 * time.Minute)
	m.Probe = func(context.Context, string) string { return StateRunning }
	if got, _ := m.RefreshStates(context.Background()); got["vikunja"] != StateRunning {
		t.Fatalf("%v", got)
	}
	// a real dial: nothing listens = port_closed
	if s := ProbeTarget(context.Background(), "127.0.0.1:1", time.Second); s != StatePortClosed {
		t.Fatalf("probe %s", s)
	}
}

func TestSuggestTargets(t *testing.T) {
	probe := func(_ context.Context, hp string) bool {
		return hp == "192.168.1.147:8123" || hp == "192.168.1.147:443"
	}
	got := SuggestTargets(context.Background(), []string{"192.168.1.147"}, probe)
	if len(got) != 2 || got[0].Target != "192.168.1.147:8123" || got[0].Scheme != "http" || !got[0].Open || got[1].Scheme != "https" {
		t.Fatalf("%+v", got)
	}
	if all := SuggestTargets(context.Background(), []string{"10.0.0.5"}, nil); len(all) != len(WebPorts) || all[0].Open {
		t.Fatalf("no probe: %+v", all)
	}
}

func TestRenderStripsPortalCookieAndSetsRealIP(t *testing.T) {
	m, cert := newMgr(t, &fakeNginx{})
	st, _ := m.Store.Load()
	d := svc(cert)
	d.Auth = true
	conf, err := Render(d, st.Defaults, m.Env)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"map $http_cookie $gw_ck1_vikunja {", "map $gw_ck7_vikunja $gw_cookie_vikunja {", "nasportal_(?:sid|app|device|geraet)(?:_[a-z0-9-]+)?=[^;]*", "proxy_set_header Cookie $gw_cookie_vikunja;",
		`proxy_set_header Remote-User "";`, `proxy_set_header X-Remote-User "";`} {
		if !strings.Contains(conf, want) {
			t.Errorf("missing %q in\n%s", want, conf)
		}
	}
	// the auth subrequest needs the client address for the origin rules and still gets the cookie
	i := strings.Index(conf, "location = /_gw_auth {")
	j := strings.Index(conf[i:], "}")
	sub := conf[i : i+j]
	if !strings.Contains(sub, "proxy_set_header X-Real-IP $remote_addr;") || !strings.Contains(sub, "proxy_set_header Cookie $http_cookie;") {
		t.Errorf("auth subrequest:\n%s", sub)
	}
	// "location /" must not pass the raw cookie
	k := strings.Index(conf, "    location / {")
	if strings.Contains(conf[k:], "Cookie $http_cookie") {
		t.Errorf("location / passes the raw cookie")
	}
	// braces stay balanced (cheap stand-in for nginx -t)
	if strings.Count(conf, "{") != strings.Count(conf, "}") {
		t.Errorf("unbalanced braces:\n%s", conf)
	}
}

// The map regexes mirror what nginx evaluates; check them with Go's regexp (RE2 syntax is shared by these patterns).
func TestCookieMapPatterns(t *testing.T) {
	m, cert := newMgr(t, &fakeNginx{})
	st, _ := m.Store.Load()
	conf, _ := Render(svc(cert), st.Defaults, m.Env)
	type rule struct {
		re  *regexp.Regexp
		out string
	}
	var rules []rule
	for _, l := range strings.Split(conf, "\n") {
		l = strings.TrimSpace(l)
		if !strings.HasPrefix(l, `"~`) {
			continue
		}
		q := strings.Split(l, `" "`)
		re := regexp.MustCompile(strings.TrimPrefix(q[0], `"~`))
		rules = append(rules, rule{re, strings.TrimSuffix(strings.TrimSuffix(q[1], ";"), `"`)})
	}
	if len(rules) != 4*cookiePasses || strings.Count(conf, "map ") < cookiePasses {
		t.Fatalf("rules: %d", len(rules))
	}
	// the maps are chained, each removes one portal cookie
	pass := func(in string) string {
		for _, r := range rules[:4] {
			if mt := r.re.FindStringSubmatch(in); mt != nil {
				out := r.out
				for i, n := range r.re.SubexpNames() {
					if n != "" {
						out = strings.ReplaceAll(out, "$"+n, mt[i])
					}
				}
				return out
			}
		}
		return in
	}
	eval := func(in string) string {
		for i := 0; i < cookiePasses; i++ {
			in = pass(in)
		}
		return in
	}
	for in, want := range map[string]string{
		"__Host-nasportal_sid=x; a=b":                              "a=b",
		"a=b; __Host-nasportal_sid=x":                              "a=b",
		"a=b; __Host-nasportal_sid=x; c=d":                         "a=b; c=d",
		"__Host-nasportal_sid=x":                                   "",
		"nasportal_sid=x; a=b":                                     "a=b",
		"a=b; c=d":                                                 "a=b; c=d",
		"my_nasportal_sid=1; a=b":                                  "my_nasportal_sid=1; a=b",
		"a=b; __Host-nasportal_sid=x;c=d;e=f":                      "a=b; c=d;e=f",
		"__Host-nasportal_app=y; a=b":                              "a=b",
		"a=b; nasportal_app=y":                                     "a=b",
		"nasportal_sid=x; nasportal_app=y; a=b":                    "a=b",
		"a=b; __Host-nasportal_sid=x; __Host-nasportal_app=y; c=d": "a=b; c=d",
		"nasportal_sid=x; __Host-nasportal_sid=x; nasportal_app=y; __Host-nasportal_app=y": "",
		"xnasportal_app=y; a=b": "xnasportal_app=y; a=b",
		"__Host-nasportal_sid_nas2=x; a=b; __Host-nasportal_device=t": "a=b",
		"nasportal_sidx=1": "nasportal_sidx=1",
	} {
		if got := eval(in); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
}

func TestErrorPageNameEscapedOnce(t *testing.T) {
	pages, err := ErrorPages(Service{ID: "x", Name: "A & <B>", Kind: "app"})
	if err != nil {
		t.Fatal(err)
	}
	p := pages["502.html"]
	// HTML part: escaped once; script part (JSON, shown via textContent): raw name, JSON-escaped
	if !strings.Contains(p, "A &amp; &lt;B&gt;") || strings.Contains(p, "&amp;amp;") {
		t.Errorf("html name: %s", p)
	}
	if !strings.Contains(p, "A \\u0026 \\u003cB\\u003e: Port ist zu") {
		t.Error("json name not raw")
	}
}

func TestApplyFailsWhenPortIsNotServed(t *testing.T) {
	f := &fakeNginx{}
	m, _ := newMgr(t, f)
	m.ListenWait = time.Millisecond
	m.Listening = func(context.Context, int) bool { return false }
	err := m.Apply(context.Background(), svc("auto"))
	if err == nil || !strings.Contains(err.Error(), "nothing listens on port 3456") {
		t.Fatalf("%v", err)
	}
	if _, e := os.Stat(filepath.Join(m.SitesAvailable, "ananas-gw-vikunja.conf")); e == nil {
		t.Fatal("file left")
	}
	if st, _ := m.Store.Load(); len(st.Services) != 0 {
		t.Fatal("stored although the port is not served")
	}
	m.Listening = func(_ context.Context, p int) bool { return p == 3456 }
	if err := m.Apply(context.Background(), svc("auto")); err != nil {
		t.Fatal(err)
	}
}

// Websites of the hosting app: kind "site", several names in host mode, 40-character IDs.
func TestRenderSiteWithAliases(t *testing.T) {
	m, cert := newMgr(t, &fakeNginx{})
	st, _ := m.Store.Load()
	d := Service{Kind: "site", ID: "ws-" + strings.Repeat("a", 32), Name: "Blog", Target: "127.0.0.1:18001", Scheme: "http", Mode: "host",
		Host: "blog.example.org", Aliases: []string{"www.example.org", "example.org"}, Certificate: cert,
		Networks: Networks{LAN: true, Internet: true}, Enabled: true}
	conf, err := Render(d, st.Defaults, m.Env)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(conf, "server_name blog.example.org www.example.org example.org;") {
		t.Errorf("server_name:\n%s", conf)
	}
	if strings.Contains(conf, "deny all") {
		t.Error("a public site must not have a network filter")
	}
	d.Aliases = []string{"bad name"}
	if _, err := Render(d, st.Defaults, m.Env); err == nil {
		t.Error("invalid alias accepted")
	}
	d.Aliases = []string{"x.example.org"}
	d.Mode = "port"
	d.Port = 4000
	if err := d.Validate(); err == nil {
		t.Error("aliases outside host mode accepted")
	}
}
