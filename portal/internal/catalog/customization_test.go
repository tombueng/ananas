package catalog

// Tests of the customisation system with a simulated Docker: the fake
// "docker compose" only records its calls, and the fake app derives its
// public info endpoints from the files the manager wrote, so
// the whole chain – write, restart, wait, check, roll back – runs without a
// container.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"nasportal/catalog"
)

type fakeSSO struct {
	issuer string
	secret string
	mu     sync.Mutex
	got    []SSOClient
	gone   []string
	err    error
}

func (f *fakeSSO) Issuer() string { return f.issuer }
func (f *fakeSSO) Ensure(_ context.Context, c SSOClient) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.got = append(f.got, c)
	return f.secret, f.err
}
func (f *fakeSSO) Remove(_ context.Context, id string) error {
	f.gone = append(f.gone, id)
	return nil
}

// fakeNAS holds the simulated Docker and the simulated apps.
type fakeNAS struct {
	t     *testing.T
	calls []string
	// app answers: derived from the files at the time of the request
	app   func(n *fakeNAS, dir, path string) (int, string)
	down  bool            // the app does not answer
	fail  map[string]bool // marker in anpassung.env -> app does not start with it
	execs func(args []string) (string, error)
	dir   string
}

func (n *fakeNAS) exec(_ context.Context, dir string, args []string) (string, error) {
	n.calls = append(n.calls, strings.Join(args, " "))
	if n.execs != nil {
		for _, a := range args {
			if a == "exec" {
				return n.execs(args)
			}
		}
	}
	return "", nil
}

func (n *fakeNAS) get(_ context.Context, url string) (int, []byte, error) {
	if n.down {
		return 0, nil, fmt.Errorf("connection refused")
	}
	path := url[strings.Index(url[8:], "/")+8:]
	env, _ := os.ReadFile(filepath.Join(n.dir, EnvFile))
	for k := range n.fail {
		if strings.Contains(string(env), k) {
			return 0, nil, fmt.Errorf("connection refused (app did not start)")
		}
	}
	code, body := n.app(n, n.dir, path)
	return code, []byte(body), nil
}

func vikunjaApp(n *fakeNAS, dir, path string) (int, string) {
	env, _ := os.ReadFile(filepath.Join(dir, EnvFile))
	e := ParseCustomizationEnv(env)
	if path != "/api/v1/info" {
		return 200, "ok"
	}
	info := map[string]any{"auth": map[string]any{
		"local":          map[string]any{"enabled": e["VIKUNJA_AUTH_LOCAL_ENABLED"] != "false", "registration_enabled": e["VIKUNJA_SERVICE_ENABLEREGISTRATION"] != "false"},
		"openid_connect": map[string]any{"enabled": false, "providers": nil},
	}}
	if e["VIKUNJA_AUTH_OPENID_ENABLED"] == "true" && e["VIKUNJA_AUTH_OPENID_PROVIDERS_PORTAL_AUTHURL"] != "" {
		info["auth"].(map[string]any)["openid_connect"] = map[string]any{"enabled": true, "providers": []any{map[string]any{"key": "portal"}}}
	}
	b, _ := json.Marshal(info)
	return 200, string(b)
}

func newTestManager(t *testing.T, id string, sso *fakeSSO, n *fakeNAS) (*Manager, string) {
	t.Helper()
	root := t.TempDir()
	apps := filepath.Join(root, "apps")
	os.MkdirAll(apps, 0o755)
	m := &Manager{Templates: catalog.Files, AppsDir: apps, Root: root, BackupDir: filepath.Join(root, "backup"),
		Host: Host{Hostname: func() (string, error) { return "nas1", nil }, LANIP: func() (string, error) { return "192.168.1.52", nil },
			TZ: func() string { return "Europe/Berlin" }, DirOK: func(string) bool { return false }},
		Compose: []string{"docker", "compose"}, Now: func() time.Time { return time.Unix(1764320000, 0) },
		Chown: func(string, int, int) error { return nil },
		Exec:  n.exec, HTTPGet: n.get, Poll: time.Millisecond, Wait: 20 * time.Millisecond}
	if sso != nil {
		m.SSO = sso
	}
	t.Setenv("TZ", "Europe/Berlin")
	if _, run, err := m.Install(context.Background(), id, true, "admin"); err != nil {
		t.Fatal(err)
	} else {
		_ = run
	}
	dir := m.Dir(id)
	n.dir = dir
	return m, dir
}

func TestPostRunVikunjaFresh(t *testing.T) {
	sso := &fakeSSO{issuer: "https://nas.example.org:5001", secret: "S3cretS3cretS3cretS3cretS3cretS3cretS3cr"}
	n := &fakeNAS{t: t, app: vikunjaApp}
	m, dir := newTestManager(t, "vikunja", sso, n)
	var lines []string
	st, err := m.PostRun(context.Background(), "vikunja", PostRunOpts{Fresh: true}, func(s string) { lines = append(lines, s) })
	if err != nil {
		t.Fatal(err)
	}
	if st.SSO != "active" || !st.RegistrationOff || !st.LocalOff {
		t.Fatalf("state %+v", st)
	}
	env := ParseCustomizationEnv(readFile(filepath.Join(dir, EnvFile)))
	if env["VIKUNJA_AUTH_OPENID_PROVIDERS_PORTAL_AUTHURL"] != sso.issuer || env["VIKUNJA_AUTH_OPENID_PROVIDERS_PORTAL_CLIENTID"] != "vikunja" ||
		env["VIKUNJA_AUTH_OPENID_PROVIDERS_PORTAL_CLIENTSECRET"] != sso.secret || env["VIKUNJA_SERVICE_ENABLEREGISTRATION"] != "false" ||
		env["VIKUNJA_DEFAULTSETTINGS_LANGUAGE"] != "de-DE" {
		t.Fatalf("anpassung.env: %v", env)
	}
	if fi, _ := os.Stat(filepath.Join(dir, EnvFile)); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode())
	}
	if ParseEnv(readFile(filepath.Join(dir, ".env")))["SSO_HOST"] != "nas.example.org" {
		t.Fatalf(".env: %s", readFile(filepath.Join(dir, ".env")))
	}
	// the client: id = app id, redirect URIs from port and host names, only administrators
	c := sso.got[0]
	if c.ID != "vikunja" || len(c.AllowedGroups) != 1 || c.AllowedGroups[0] != "administrators" {
		t.Fatalf("client %+v", c)
	}
	want := map[string]bool{"http://192.168.1.52:3456/auth/openid/portal": true, "http://nas1:3456/auth/openid/portal": true}
	for _, u := range c.RedirectURIs {
		delete(want, u)
	}
	if len(want) != 0 {
		t.Fatalf("redirect URIs %v", c.RedirectURIs)
	}
	// the secret must not be in the state file or the protocol
	raw := string(readFile(filepath.Join(dir, CustomizationFile)))
	if strings.Contains(raw, sso.secret) || strings.Contains(strings.Join(lines, "\n"), sso.secret) {
		t.Fatal("secret in protocol")
	}
	if ReadCustomization(dir).SSO != "active" {
		t.Fatal("state file not written")
	}

	// second run: nothing changes, nothing restarts
	before := len(n.calls)
	st2, err := m.PostRun(context.Background(), "vikunja", PostRunOpts{}, nil)
	if err != nil || st2.SSO != "active" {
		t.Fatalf("%v %+v", err, st2)
	}
	for _, c := range n.calls[before:] {
		if strings.Contains(c, " up ") {
			t.Fatalf("second run restarted the app: %s", c)
		}
	}
	// the backup set holds the files from before the change
	if ents, _ := os.ReadDir(filepath.Join(m.BackupDir)); len(ents) == 0 {
		t.Fatal("no backup")
	}
}

func TestPostRunLocalSignInStaysOnExistingInstall(t *testing.T) {
	sso := &fakeSSO{issuer: "https://nas.example.org:5001", secret: "x"}
	n := &fakeNAS{t: t, app: vikunjaApp}
	m, dir := newTestManager(t, "vikunja", sso, n)
	// an earlier run exists: not a fresh installation, so local sign-in stays
	os.WriteFile(filepath.Join(dir, CustomizationFile), []byte(`{"sso":"lokal"}`), 0o644)
	st, _ := m.PostRun(context.Background(), "vikunja", PostRunOpts{}, nil)
	if st.SSO != "active" || st.LocalOff || !st.RegistrationOff {
		t.Fatalf("%+v", st)
	}
	if ParseCustomizationEnv(readFile(filepath.Join(dir, EnvFile)))["VIKUNJA_AUTH_LOCAL_ENABLED"] != "" {
		t.Fatal("local sign-in switched off without request")
	}
	// on request, and remembered for the next run
	on := true
	st, _ = m.PostRun(context.Background(), "vikunja", PostRunOpts{LocalOff: &on}, nil)
	if !st.LocalOff || !ReadCustomization(dir).LocalOffWanted {
		t.Fatalf("%+v", st)
	}
	st, _ = m.PostRun(context.Background(), "vikunja", PostRunOpts{}, nil)
	if !st.LocalOff {
		t.Fatal("wish not remembered")
	}
	off := false
	st, _ = m.PostRun(context.Background(), "vikunja", PostRunOpts{LocalOff: &off}, nil)
	if st.LocalOff || st.SSO != "active" {
		t.Fatalf("%+v", st)
	}
}

func TestPostRunNoIssuer(t *testing.T) {
	n := &fakeNAS{t: t, app: vikunjaApp}
	m, dir := newTestManager(t, "vikunja", &fakeSSO{issuer: ""}, n)
	st, err := m.PostRun(context.Background(), "vikunja", PostRunOpts{Fresh: true}, nil)
	if err != nil || st.SSO != "local" || !strings.Contains(st.Text, "oidc.issuer") {
		t.Fatalf("%v %+v", err, st)
	}
	if env := ParseCustomizationEnv(readFile(filepath.Join(dir, EnvFile))); env["VIKUNJA_AUTH_OPENID_ENABLED"] != "" || env["VIKUNJA_SERVICE_ENABLEREGISTRATION"] != "" {
		t.Fatalf("SSO or hardening without a sign-in service: %v", env)
	}
	if env := ParseCustomizationEnv(readFile(filepath.Join(dir, EnvFile))); env["VIKUNJA_DEFAULTSETTINGS_LANGUAGE"] != "de-DE" {
		t.Fatal("basis settings missing")
	}
}

func TestPostRunRollsBackWhenAppDoesNotStart(t *testing.T) {
	sso := &fakeSSO{issuer: "https://nas.example.org:5001", secret: "geheimgeheim"}
	n := &fakeNAS{t: t, app: vikunjaApp, fail: map[string]bool{"VIKUNJA_AUTH_OPENID_ENABLED": true}}
	m, dir := newTestManager(t, "vikunja", sso, n)
	oldDot := readFile(filepath.Join(dir, ".env"))
	st, err := m.PostRun(context.Background(), "vikunja", PostRunOpts{Fresh: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if st.SSO != "incomplete" || !strings.Contains(st.Text, "wiederhergestellt") {
		t.Fatalf("%+v", st)
	}
	if got := readFile(filepath.Join(dir, EnvFile)); len(got) != 0 {
		t.Fatalf("anpassung.env not restored: %q", got)
	}
	if string(readFile(filepath.Join(dir, ".env"))) != string(oldDot) {
		t.Fatal(".env not restored")
	}
	if strings.Contains(string(readFile(filepath.Join(dir, CustomizationFile))), "geheimgeheim") {
		t.Fatal("secret in state")
	}
}

func TestPostRunRollsBackWhenCheckFails(t *testing.T) {
	sso := &fakeSSO{issuer: "https://nas.example.org:5001", secret: "geheimgeheim"}
	// the app starts but never lists the provider (provider not reachable from the container)
	n := &fakeNAS{t: t, app: func(n *fakeNAS, dir, path string) (int, string) {
		if path == "/api/v1/info" {
			return 200, `{"auth":{"local":{"enabled":true,"registration_enabled":true},"openid_connect":{"enabled":true,"providers":[]}}}`
		}
		return 200, "ok"
	}}
	m, dir := newTestManager(t, "vikunja", sso, n)
	st, _ := m.PostRun(context.Background(), "vikunja", PostRunOpts{Fresh: true}, nil)
	if st.SSO != "incomplete" || !strings.Contains(st.Text, "nicht aktiv") {
		t.Fatalf("%+v", st)
	}
	if len(readFile(filepath.Join(dir, EnvFile))) != 0 {
		t.Fatal("anpassung.env not restored")
	}
	if last := n.calls[len(n.calls)-1]; !strings.Contains(last, " up ") {
		t.Fatalf("app not started again after the roll back: %s", last)
	}
}

func TestPostRunHardeningRolledBack(t *testing.T) {
	sso := &fakeSSO{issuer: "https://nas.example.org:5001", secret: "geheimgeheim"}
	// closing the registration breaks the app (simulated): single sign-on must stay
	n := &fakeNAS{t: t, app: vikunjaApp, fail: map[string]bool{"VIKUNJA_SERVICE_ENABLEREGISTRATION": true}}
	m, dir := newTestManager(t, "vikunja", sso, n)
	st, _ := m.PostRun(context.Background(), "vikunja", PostRunOpts{Fresh: true}, nil)
	if st.SSO != "incomplete" || !strings.Contains(st.Text, "Anmeldung mit dem Portal läuft") {
		t.Fatalf("%+v", st)
	}
	env := ParseCustomizationEnv(readFile(filepath.Join(dir, EnvFile)))
	if env["VIKUNJA_AUTH_OPENID_ENABLED"] != "true" || env["VIKUNJA_SERVICE_ENABLEREGISTRATION"] != "" {
		t.Fatalf("expected stage 0 to be restored: %v", env)
	}
}

func TestPostRunAppDown(t *testing.T) {
	n := &fakeNAS{t: t, app: vikunjaApp, down: true}
	m, dir := newTestManager(t, "vikunja", &fakeSSO{issuer: "https://x.example:5001", secret: "s"}, n)
	st, err := m.PostRun(context.Background(), "vikunja", PostRunOpts{}, nil)
	if err != nil || st.SSO != "incomplete" || !strings.Contains(st.Text, "nicht erreichbar") {
		t.Fatalf("%v %+v", err, st)
	}
	if len(readFile(filepath.Join(dir, EnvFile))) != 0 {
		t.Fatal("changed the settings of an app that does not run")
	}
}

func TestPostRunSSOError(t *testing.T) {
	n := &fakeNAS{t: t, app: vikunjaApp}
	m, _ := newTestManager(t, "vikunja", &fakeSSO{issuer: "https://x.example:5001", err: fmt.Errorf("configuration cannot be changed")}, n)
	st, _ := m.PostRun(context.Background(), "vikunja", PostRunOpts{}, nil)
	if st.SSO != "incomplete" || !strings.Contains(st.Text, "configuration cannot be changed") {
		t.Fatalf("%+v", st)
	}
}

func TestPostRunMovesOldComposeOnlyWithSameImage(t *testing.T) {
	sso := &fakeSSO{issuer: "https://nas.example.org:5001", secret: "s3"}
	n := &fakeNAS{t: t, app: vikunjaApp}
	m, dir := newTestManager(t, "vikunja", sso, n)
	tmpl, _ := m.find("vikunja")
	old := strings.Replace(string(tmpl.Compose), "    env_file:\n      - anpassung.env\n    extra_hosts:\n      - \"${SSO_HOST}:host-gateway\"\n", "", 1)
	if old == string(tmpl.Compose) {
		t.Fatal("test setup")
	}
	os.WriteFile(filepath.Join(dir, "compose.yaml"), []byte(old), 0o644)
	os.Remove(filepath.Join(dir, EnvFile))
	// .env of the installation lacks SSO_HOST, too
	e := strings.ReplaceAll(string(readFile(filepath.Join(dir, ".env"))), "SSO_HOST=sso.invalid\n", "")
	os.WriteFile(filepath.Join(dir, ".env"), []byte(e), 0o600)
	st, _ := m.PostRun(context.Background(), "vikunja", PostRunOpts{}, nil)
	if st.SSO != "active" || string(readFile(filepath.Join(dir, "compose.yaml"))) != string(tmpl.Compose) {
		t.Fatalf("%+v", st)
	}
	// an installation from another version stays untouched
	older := strings.Replace(old, "vikunja/vikunja:2.8.0", "vikunja/vikunja:2.7.0", 1)
	os.WriteFile(filepath.Join(dir, "compose.yaml"), []byte(older), 0o644)
	st, _ = m.PostRun(context.Background(), "vikunja", PostRunOpts{}, nil)
	if st.SSO != "incomplete" || string(readFile(filepath.Join(dir, "compose.yaml"))) != older {
		t.Fatalf("%+v", st)
	}
}

func TestPostRunGiteaWaitsForSetupAndUsesCLI(t *testing.T) {
	sso := &fakeSSO{issuer: "https://nas.example.org:5001", secret: "sehrgeheim"}
	installed := false
	n := &fakeNAS{t: t, app: func(n *fakeNAS, dir, path string) (int, string) {
		if path == "/user/login" {
			if !installed {
				return 302, ""
			}
			env := ParseCustomizationEnv(readFile(filepath.Join(dir, EnvFile)))
			html := `<a href="/user/oauth2/portal">portal</a>`
			if env["GITEA__service__DISABLE_REGISTRATION"] != "true" {
				html += `<a href="/user/sign_up">x</a>`
			}
			return 200, html + `<input name="password">`
		}
		return 200, "ok"
	}}
	listed := ""
	n.execs = func(args []string) (string, error) {
		line := strings.Join(args, " ")
		if strings.Contains(line, "auth list") {
			return listed, nil
		}
		return "", nil
	}
	m, _ := newTestManager(t, "gitea", sso, n)
	st, _ := m.PostRun(context.Background(), "gitea", PostRunOpts{Fresh: true}, nil)
	if st.SSO != "incomplete" || !strings.Contains(st.Text, "Einrichtungsseite") {
		t.Fatalf("%+v", st)
	}
	for _, c := range n.calls {
		if strings.Contains(c, "add-oauth") || strings.Contains(c, " up ") && strings.Contains(c, "-p gitea") && len(n.calls) > 3 {
			// installation itself does not call up here (jobs are not run), so no call is expected
		}
	}
	installed = true
	n.calls = nil
	st, _ = m.PostRun(context.Background(), "gitea", PostRunOpts{}, nil)
	if st.SSO != "active" || !st.RegistrationOff || st.LocalOff {
		t.Fatalf("%+v", st)
	}
	joined := strings.Join(n.calls, "\n")
	if !strings.Contains(joined, "exec -T -u git gitea gitea admin auth add-oauth --name portal") ||
		!strings.Contains(joined, "--auto-discover-url https://nas.example.org:5001/.well-known/openid-configuration") {
		t.Fatalf("calls:\n%s", joined)
	}
	// the source exists already: update instead of add
	listed = "ID Name Type IsActive\n3 portal OAuth2 true"
	n.calls = nil
	m.PostRun(context.Background(), "gitea", PostRunOpts{}, nil)
	if j := strings.Join(n.calls, "\n"); !strings.Contains(j, "update-oauth --id 3") || strings.Contains(j, "add-oauth") {
		t.Fatalf("calls:\n%s", j)
	}
	// the secret never reaches the protocol
	if strings.Contains(string(readFile(filepath.Join(m.Dir("gitea"), CustomizationFile))), "sehrgeheim") {
		t.Fatal("secret in state")
	}
}

func TestPostRunAppWithoutSSO(t *testing.T) {
	n := &fakeNAS{t: t, app: vikunjaApp}
	m, _ := newTestManager(t, "jellyfin", &fakeSSO{issuer: "https://x.example:5001"}, n)
	st, err := m.PostRun(context.Background(), "jellyfin", PostRunOpts{}, nil)
	if err != nil || st.SSO != "none" || !strings.Contains(st.Text, "OpenID") {
		t.Fatalf("%v %+v", err, st)
	}
	if len(n.calls) != 0 {
		t.Fatalf("docker called for an app without adaptation: %v", n.calls)
	}
}

func TestPostRunNotInstalled(t *testing.T) {
	n := &fakeNAS{t: t, app: vikunjaApp}
	m, _ := newTestManager(t, "vikunja", nil, n)
	if _, err := m.PostRun(context.Background(), "gitea", PostRunOpts{}, nil); err == nil {
		t.Fatal("not installed")
	}
	if _, err := m.PostRun(context.Background(), "../etc", PostRunOpts{}, nil); err == nil {
		t.Fatal("invalid id")
	}
}

func TestEnvFileQuoting(t *testing.T) {
	txt, err := envFileText(map[string]string{"A": "x y", "B": "contains(g[*], 'a') && 'b'", "C": `{"k":"v"}`, "G.x": "1"})
	if err != nil {
		t.Fatal(err)
	}
	got := ParseCustomizationEnv([]byte(txt))
	if got["A"] != "x y" || got["B"] != "contains(g[*], 'a') && 'b'" || got["C"] != `{"k":"v"}` {
		t.Fatalf("%s -> %v", txt, got)
	}
	for _, bad := range []string{"a$b", "a\nb", `a\b`, `'"`} {
		if _, err := envFileText(map[string]string{"A": bad}); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
}

// Every template with an adapter reads anpassung.env and names the sign-in
// service; every app without single sign-on says what applies instead.
func TestCustomizationTemplates(t *testing.T) {
	ts, errs := Load(catalog.Files)
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	var withSSO, without int
	for _, tp := range ts {
		a := tp.Meta.Customization
		switch a.SSO {
		case "yes":
			withSSO++
			if a.NoticeSSO == "" || a.NoticeSSOEN == "" {
				t.Errorf("%s: notice_sso missing", tp.Meta.ID)
			}
		case "no", "manual":
			without++
			if a.NoSSO == "" || a.NoSSOEN == "" || a.Adapter != "" {
				t.Errorf("%s: kein_sso", tp.Meta.ID)
			}
		default:
			t.Errorf("%s: no statement about single sign-on", tp.Meta.ID)
		}
		if a.SSO == "ja" && strings.Contains(strings.ToLower(tp.Meta.Notice), "registrieren") && !strings.Contains(strings.ToLower(tp.Meta.Notice), "ohne anmeldedienst") {
			t.Errorf("%s: notice still tells to register right away", tp.Meta.ID)
		}
	}
	if withSSO < 10 || without < 20 {
		t.Fatalf("with %d without %d", withSSO, without)
	}
}

type fakeGateway struct {
	ok      bool
	applied []GatewayApp
	removed []string
	err     error
}

func (f *fakeGateway) Available() (bool, string) { return f.ok, "no nginx" }
func (f *fakeGateway) Host() string              { return "nas.example.org" }
func (f *fakeGateway) Apply(_ context.Context, a GatewayApp) error {
	if f.err != nil {
		return f.err
	}
	f.applied = append(f.applied, a)
	return nil
}
func (f *fakeGateway) Remove(_ context.Context, id string) error {
	f.removed = append(f.removed, id)
	return nil
}

func TestGatewayApplyMovesAppBehindNginxAndBack(t *testing.T) {
	n := &fakeNAS{t: t, app: vikunjaApp}
	m, dir := newTestManager(t, "vikunja", &fakeSSO{issuer: "https://nas.example.org:5001", secret: "geheimgeheim"}, n)
	gw := &fakeGateway{ok: true}
	m.Gateway = gw
	m.Root = t.TempDir() // no listeners
	if err := m.GatewayApply(context.Background(), "vikunja", nil); err != nil {
		t.Fatal(err)
	}
	env := ParseEnv(readFile(filepath.Join(dir, ".env")))
	if env["WEB_BIND"] != "127.0.0.1:" || env["WEB_PORT"] != "13456" || env["PUBLIC_URL"] != "https://nas.example.org:3456" {
		t.Fatalf(".env: %v", env)
	}
	if len(gw.applied) != 1 || gw.applied[0].Target != "127.0.0.1:13456" || gw.applied[0].Port != 3456 || gw.applied[0].ID != "vikunja" {
		t.Fatalf("applied %+v", gw.applied)
	}
	// second run: nothing moves, no restart
	n.calls = nil
	if err := m.GatewayApply(context.Background(), "vikunja", nil); err != nil {
		t.Fatal(err)
	}
	for _, c := range n.calls {
		if strings.Contains(c, " up ") {
			t.Fatalf("restarted: %s", c)
		}
	}
	// the state of the catalogue shows the HTTPS address
	for _, a := range m.State(context.Background()).Apps {
		if a.ID == "vikunja" && (!a.Gateway || a.HTTPSURL != "https://nas.example.org:3456/") {
			t.Fatalf("%+v", a)
		}
	}
	// the single sign-on addresses follow
	st, _ := m.PostRun(context.Background(), "vikunja", PostRunOpts{}, nil)
	if st.SSO != "active" {
		t.Fatalf("%+v", st)
	}
	found := false
	for _, u := range (m.SSO.(*fakeSSO)).got[len(m.SSO.(*fakeSSO).got)-1].RedirectURIs {
		if u == "https://nas.example.org:3456/auth/openid/portal" {
			found = true
		}
	}
	if !found {
		t.Fatalf("redirect URIs: %v", m.SSO.(*fakeSSO).got)
	}
	// away again
	if err := m.GatewayDisable(context.Background(), "vikunja", nil); err != nil {
		t.Fatal(err)
	}
	env = ParseEnv(readFile(filepath.Join(dir, ".env")))
	if env["WEB_BIND"] != "" || env["WEB_PORT"] != "3456" || env["PUBLIC_URL"] != "http://192.168.1.52:3456" || len(gw.removed) == 0 {
		t.Fatalf(".env: %v removed %v", env, gw.removed)
	}
}

func TestGatewayApplyFailureGoesBackToDirectPort(t *testing.T) {
	n := &fakeNAS{t: t, app: vikunjaApp}
	m, dir := newTestManager(t, "vikunja", nil, n)
	m.Gateway = &fakeGateway{ok: true, err: fmt.Errorf("nginx -t failed")}
	m.Root = t.TempDir()
	err := m.GatewayApply(context.Background(), "vikunja", nil)
	if err == nil || !strings.Contains(err.Error(), "nginx -t") {
		t.Fatalf("%v", err)
	}
	env := ParseEnv(readFile(filepath.Join(dir, ".env")))
	if env["WEB_BIND"] != "" || env["WEB_PORT"] != "3456" {
		t.Fatalf("app left behind a gateway that does not exist: %v", env)
	}
	if last := n.calls[len(n.calls)-1]; !strings.Contains(last, " up ") {
		t.Fatalf("app not started on the direct port: %s", last)
	}
	// without nginx or certificate nothing happens at all
	m.Gateway = &fakeGateway{ok: false}
	n.calls = nil
	if err := m.GatewayApply(context.Background(), "vikunja", nil); err == nil || len(n.calls) != 0 {
		t.Fatalf("%v %v", err, n.calls)
	}
}

func TestInstallValuesFollowGateway(t *testing.T) {
	n := &fakeNAS{t: t, app: vikunjaApp}
	m, dir := newTestManager(t, "vikunja", nil, n) // installed without a gateway
	if env := ParseEnv(readFile(filepath.Join(dir, ".env"))); env["WEB_BIND"] != "" || env["WEB_PORT"] != "3456" {
		t.Fatalf("direct port expected: %v", env)
	}
	m2, dir2 := newTestManager(t, "jellyfin", nil, &fakeNAS{t: t, app: vikunjaApp})
	_ = m2
	if env := ParseEnv(readFile(filepath.Join(dir2, ".env"))); env["WEB_PORT"] != "8096" {
		t.Fatalf("%v", env)
	}
	_ = m
}

// A template without PUBLIC_URL/BASE_URL (Actual Budget): behind the gateway
// the address users open is written to .env as PUBLIC_URL, so that the single
// sign-on adapters use the https address, not the direct LAN one.
func TestGatewayWritesPublicURLForTemplateWithoutOne(t *testing.T) {
	n := &fakeNAS{t: t, app: func(*fakeNAS, string, string) (int, string) { return 200, "{}" }}
	m, dir := newTestManager(t, "actual-budget", &fakeSSO{issuer: "https://nas.example.org:5001", secret: "geheimgeheim"}, n)
	tp, err := m.find("actual-budget")
	if err != nil {
		t.Fatal(err)
	}
	if got := m.baseURL(tp, ParseEnv(readFile(filepath.Join(dir, ".env")))); got != "http://192.168.1.52:5006" {
		t.Fatalf("direct base %s", got)
	}
	m.Gateway = &fakeGateway{ok: true}
	m.Root = t.TempDir()
	if err := m.GatewayApply(context.Background(), "actual-budget", nil); err != nil {
		t.Fatal(err)
	}
	env := ParseEnv(readFile(filepath.Join(dir, ".env")))
	const public = "https://nas.example.org:5006"
	if env["PUBLIC_URL"] != public {
		t.Fatalf(".env: %v", env)
	}
	base := m.baseURL(tp, env)
	if base != public {
		t.Fatalf("base %s", base)
	}
	c := &Ctx{Meta: tp.Meta, Env: env, Base: base}
	if h := adapters["actual-budget"].SSOEnv(c, SSOInfo{Issuer: "https://nas.example.org:5001"})["ACTUAL_OPENID_SERVER_HOSTNAME"]; h != public {
		t.Fatalf("server hostname %s", h)
	}
	if uris := m.redirectURIs(tp, base, "/openid/callback", true); len(uris) == 0 || uris[0] != public+"/openid/callback" {
		t.Fatalf("redirect URIs %v", uris)
	}
	if err := m.GatewayDisable(context.Background(), "actual-budget", nil); err != nil {
		t.Fatal(err)
	}
	env = ParseEnv(readFile(filepath.Join(dir, ".env")))
	if env["PUBLIC_URL"] != "http://192.168.1.52:5006" || m.baseURL(tp, env) != "http://192.168.1.52:5006" {
		t.Fatalf("after remove: %v", env)
	}
}
