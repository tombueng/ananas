package catalog

// Customization: after the start of a catalogue app and after every
// update the manager adapts the app to this NAS – single sign-on with the
// portal (OpenID Connect), time zone and language, telemetry, public URL.
//
// Rules every adaptation follows:
//
//   - It only changes what the manager owns: the customization env file of the
//     app (settings that go into the app's environment through env_file), the
//     managed keys of <app>/.env and compose.yaml (replaced by the template,
//     only when the image is the same).
//     Before every change the old files go into the backup set.
//   - It never touches user data and never reaches into databases from
//     outside. Settings go through environment variables, the documented
//     command line of the app (docker compose exec) or its documented API.
//   - Every step checks its precondition (app reachable, set-up finished),
//     has a time limit and recognises "already done" by comparing the wanted
//     with the present state.
//   - It checks the result at a public info endpoint of the app. When that
//     fails the previous files are restored and the app is started again;
//     the state becomes "incomplete" with a text. The app keeps running.
//   - Local registration and local sign-in are switched off only after
//     single sign-on is proven to work, and local sign-in only on request or
//     on a fresh installation (meta local_off = "new"); apps with a first
//     local administrator always keep it as the emergency access.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"nasportal/internal/fsx"
	"nasportal/internal/model"
)

var envKeyRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.]{0,127}$`)

// AnpassungFile holds the result of the last run (no secrets).
const CustomizationFile = ".nasportal-customization.json"

// oldCustomizationFile is the name before the English renaming (read, not written).
const oldCustomizationFile = ".nasportal-anpassung.json"

// EnvFile is the settings file owned by the manager; compose.yaml reads it
// with env_file.
const EnvFile = "anpassung.env"

// Customization is the section [customization] of meta.toml.
type Customization struct {
	// Adapter names the Go adapter that adapts the app ("" = none).
	Adapter string `toml:"adapter"`
	// SSO: "yes" (the adapter sets it up), "manual" (the app can do it, not
	// automated yet) or "no" (the app has no OpenID Connect).
	SSO         string `toml:"sso"`
	NoSSO       string `toml:"no_sso"` // what applies instead (sso = nein or manuell)
	NoSSOEN     string `toml:"no_sso_en"`
	NoticeSSO   string `toml:"notice_sso"` // replaces notice while single sign-on is active
	NoticeSSOEN string `toml:"notice_sso_en"`
	// LokalAus = "new": on a fresh installation local sign-in is switched
	// off after single sign-on works; otherwise only on request.
	LocalOff string `toml:"local_off"`
}

// addCustomizationEnv adds the settings the customisation and the gateway own:
// SSO_HOST (apps with an adapter), WEB_BIND and WEB_PORT (the published web
// port: "" and the web port as shipped; "127.0.0.1:" and the internal port when
// the gateway is in front).
func (m *Meta) addCustomizationEnv() {
	has := map[string]bool{}
	for _, e := range m.Env {
		has[e.Name] = true
	}
	if m.Customization.Adapter != "" && !has["SSO_HOST"] {
		m.Env = append(m.Env, EnvDef{Name: "SSO_HOST", Default: "sso.invalid",
			Description: "Name des Anmeldedienstes; setzt das Anpassungssystem (extra_hosts)"})
	}
	if !has["WEB_BIND"] && m.Service == nil {
		m.Env = append(m.Env, EnvDef{Name: "WEB_BIND", Default: "", Description: "Adresse des Webports (leer = alle; 127.0.0.1: hinter dem Gateway)"},
			EnvDef{Name: "WEB_PORT", Default: strconv.Itoa(m.WebPort), Description: "Veröffentlichter Webport (hinter dem Gateway der interne)"})
	}
}

func (t Template) customizationErrors() []string {
	a := t.Meta.Customization
	var errs []string
	switch a.SSO {
	case "", "yes", "manual", "no":
	default:
		errs = append(errs, fmt.Sprintf("customization.sso %q must be yes, manual or no", a.SSO))
	}
	if a.LocalOff != "" && a.LocalOff != "new" {
		errs = append(errs, "customization.local_off must be new or empty")
	}
	if (a.SSO == "no" || a.SSO == "manual") && a.NoSSO == "" {
		errs = append(errs, "customization.no_sso must say what applies instead of single sign-on")
	}
	if a.Adapter == "" {
		if a.SSO == "yes" {
			errs = append(errs, "customization.sso = yes needs an adapter")
		}
		return errs
	}
	ad, ok := adapters[a.Adapter]
	if !ok {
		return append(errs, fmt.Sprintf("customization.adapter %q is unknown", a.Adapter))
	}
	if a.SSO == "yes" && ad.SSOEnv == nil && ad.SSOExec == nil {
		errs = append(errs, "adapter "+a.Adapter+" has no single sign-on")
	}
	if !strings.Contains(string(t.Compose), EnvFile) {
		errs = append(errs, "compose.yaml must read "+EnvFile+" (env_file)")
	}
	if !strings.Contains(string(t.Compose), "${SSO_HOST}") {
		errs = append(errs, "compose.yaml must list ${SSO_HOST}:host-gateway under extra_hosts")
	}
	return errs
}

// ---------------- state ----------------

// Schritt is one step of a run.
type Step = model.CatalogStep

// AnpassungState is the file AnpassungFile.
type CustomizationState struct {
	Adapter         string   `json:"adapter,omitempty"`
	SSO             string   `json:"sso"`
	Text            string   `json:"text,omitempty"`
	At              int64    `json:"time"`
	Image           string   `json:"image,omitempty"`
	RegistrationOff bool     `json:"registration_off,omitempty"`
	LocalOff        bool     `json:"local_off,omitempty"`
	LocalOffWanted  bool     `json:"local_off_wanted,omitempty"` // remembered for the next runs
	Steps           []Step   `json:"steps,omitempty"`
	Protocol        []string `json:"protocol,omitempty"`
}

// ReadAnpassung reads the state of an app folder (nil = never run).
func ReadCustomization(dir string) *CustomizationState {
	b, err := os.ReadFile(filepath.Join(dir, CustomizationFile))
	if err != nil {
		if b, err = os.ReadFile(filepath.Join(dir, oldCustomizationFile)); err != nil {
			return nil
		}
	}
	var s CustomizationState
	if json.Unmarshal(b, &s) != nil {
		return nil
	}
	s.SSO = normSSOState(s.SSO)
	for i := range s.Steps {
		s.Steps[i].Status = normStepStatus(s.Steps[i].Status)
	}
	return &s
}

func (s *CustomizationState) api() *model.CatalogCustomization {
	if s == nil {
		return nil
	}
	return &model.CatalogCustomization{Adapter: s.Adapter, SSO: s.SSO, Text: s.Text, At: s.At,
		RegistrationOff: s.RegistrationOff, LocalOff: s.LocalOff, Steps: s.Steps, Protocol: s.Protocol}
}

// ---------------- adapters ----------------

// SSOInfo is what an adapter needs to connect the app to the portal.
type SSOInfo struct {
	Issuer   string // https://host:5001, no trailing slash
	Host     string // host name of the issuer
	ClientID string
	Secret   string
	Name     string // shown on the sign-in button
	Auth     string // endpoints of the portal (from the issuer, no network needed)
	Token    string
	Userinfo string
	JWKS     string
	Logout   string
	Callback string // redirect URI of the app (base URL + adapter path)
}

// Befund is what an adapter finds in the running app.
type Finding struct {
	SSOActive       bool
	RegistrationOff bool
	LocalOff        bool
	Text            string
}

// Ctx is the view of an adapter on one installed app.
type Ctx struct {
	ID      string
	Meta    Meta
	Dir     string
	Env     map[string]string // .env
	Base    string            // address users open, no trailing slash
	Local   string            // address of the app from the host (127.0.0.1:<web port>)
	Fresh   bool              // fresh installation: no user data can exist
	Enforce bool              // the operator accepts what the adapter would otherwise refuse
	get     func(ctx context.Context, path string) (int, []byte, error)
	exec    func(ctx context.Context, user, service string, args ...string) (string, error)
}

// Get fetches a path of the app (host side, time limited).
func (c *Ctx) Get(ctx context.Context, path string) (int, []byte, error) { return c.get(ctx, path) }

// JSON fetches a path and decodes the answer.
func (c *Ctx) JSON(ctx context.Context, path string, v any) error {
	code, b, err := c.get(ctx, path)
	if err != nil {
		return err
	}
	if code != 200 {
		return fmt.Errorf("%s: HTTP %d", path, code)
	}
	return json.Unmarshal(b, v)
}

// Exec runs a command in a service of the app (docker compose exec -T).
func (c *Ctx) Exec(ctx context.Context, user, service string, args ...string) (string, error) {
	return c.exec(ctx, user, service, args...)
}

// Adapter adapts one app. Every field is optional.
type Adapter struct {
	Name string
	// Basis: settings independent of single sign-on (language, telemetry …).
	Basis func(c *Ctx) map[string]string
	// CallbackPath is appended to Ctx.Base: the redirect URI of the app.
	CallbackPath string
	// SSOEnv: environment that connects the app to the portal.
	SSOEnv func(c *Ctx, s SSOInfo) map[string]string
	// SSOExec: set-up through the command line of the running app; must be
	// idempotent (check, then change).
	SSOExec func(ctx context.Context, c *Ctx, s SSOInfo) error
	// Haerten: environment that switches off registration (and, if lokalAus,
	// local sign-in); applied only after single sign-on was proven.
	Harden func(c *Ctx, s SSOInfo, localOff bool) map[string]string
	// Pruefen reads the public info endpoint of the app.
	Check func(ctx context.Context, c *Ctx) Finding
	// Bereit returns "" when the app is ready for the adaptation, else why not
	// (for example: set-up page not finished).
	Ready func(ctx context.Context, c *Ctx) string
}

var adapters = map[string]Adapter{}

func register(a Adapter) { adapters[a.Name] = a }

// Adapters lists the names of the built-in adapters.
func Adapters() []string {
	var n []string
	for k := range adapters {
		n = append(n, k)
	}
	sort.Strings(n)
	return n
}

// ---------------- manager side ----------------

// SSOClient is the registration of an app at the sign-in service.
type SSOClient struct {
	ID             string
	Name           string
	RedirectURIs   []string
	PostLogoutURIs []string
	AllowedGroups  []string
}

// SSOBackend connects the manager to the sign-in service of the portal
// (implemented by the root helper; replaceable in tests).
type SSOBackend interface {
	// Issuer is the address of the portal as OpenID provider ("" = off).
	Issuer() string
	// Ensure registers the client or updates its redirect URIs and returns
	// the secret (read from the secret file; created when missing).
	Ensure(ctx context.Context, c SSOClient) (string, error)
	// Remove deletes the client and its secret file.
	Remove(ctx context.Context, id string) error
}

// NachlaufOpts selects how a run behaves.
type PostRunOpts struct {
	Fresh    bool  // called by the installation
	LocalOff *bool // switch local sign-in off (true) or on again (false); nil = as remembered
	Enforce  bool
}

var postrunMu sync.Mutex // one run at a time (the root helper is a single process)

type runLog struct {
	st     *CustomizationState
	emit   func(string)
	secret string
}

func (l *runLog) line(f string, a ...any) {
	s := fmt.Sprintf(f, a...)
	if len(l.secret) >= 8 {
		s = strings.ReplaceAll(s, l.secret, "***")
	}
	l.st.Protocol = append(l.st.Protocol, time.Now().Format("15:04:05 ")+s)
	if len(l.st.Protocol) > 120 {
		l.st.Protocol = l.st.Protocol[len(l.st.Protocol)-120:]
	}
	if l.emit != nil {
		l.emit(s)
	}
}

func (l *runLog) step(name, status, text string) {
	l.st.Steps = append(l.st.Steps, Step{Name: name, Status: status, Text: text})
	l.line("[%s] %s %s", status, name, text)
}

// localURL is the address of the app from this host: its web port, or the
// internal port when the gateway is in front.
func (m *Manager) localURL(meta Meta, env map[string]string) string {
	if m.LocalURL != nil {
		return m.LocalURL(meta)
	}
	port := meta.WebPort
	if env["WEB_BIND"] != "" {
		if p, err := strconv.Atoi(env["WEB_PORT"]); err == nil && p > 0 {
			port = p
		}
	}
	return fmt.Sprintf("%s://127.0.0.1:%d", meta.WebScheme, port)
}

func (m *Manager) httpGet(ctx context.Context, rawurl string) (int, []byte, error) {
	if m.HTTPGet != nil {
		return m.HTTPGet(ctx, rawurl)
	}
	return defaultGet(ctx, rawurl)
}

func (m *Manager) pollEvery() time.Duration {
	if m.Poll > 0 {
		return m.Poll
	}
	return 2 * time.Second
}

func (m *Manager) waitTime() time.Duration {
	if m.Wait > 0 {
		return m.Wait
	}
	return 150 * time.Second
}

// run starts the docker (compose) command and returns its output.
func (m *Manager) run(ctx context.Context, dir string, args []string) (string, error) {
	if m.Exec != nil {
		return m.Exec(ctx, dir, args)
	}
	return defaultExec(ctx, dir, m.Env, args)
}

func (m *Manager) baseURL(t Template, env map[string]string) string {
	for _, k := range []string{"PUBLIC_URL", "BASE_URL"} {
		if v := strings.TrimRight(env[k], "/"); v != "" {
			return v
		}
	}
	ip := "127.0.0.1"
	if m.Host.LANIP != nil {
		if v, err := m.Host.LANIP(); err == nil {
			ip = v
		}
	}
	return fmt.Sprintf("%s://%s:%d", t.Meta.WebScheme, ip, t.Meta.WebPort)
}

func issuerHost(issuer string) string {
	u, err := url.Parse(issuer)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// ssoEndpoints fills the endpoints of the portal from its issuer.
func ssoEndpoints(issuer string) SSOInfo {
	return SSOInfo{Issuer: issuer, Host: issuerHost(issuer), Auth: issuer + "/oidc/authorize", Token: issuer + "/oidc/token",
		Userinfo: issuer + "/oidc/userinfo", JWKS: issuer + "/oidc/jwks", Logout: issuer + "/oidc/logout"}
}

// redirectURIs lists the callback addresses under which the app can be
// reached: the base URL, the host name, the name of the sign-in service.
func (m *Manager) redirectURIs(t Template, base, path string, https bool) []string {
	bu, _ := url.Parse(base)
	hosts := []string{}
	add := func(h string) {
		if h == "" {
			return
		}
		for _, x := range hosts {
			if x == h {
				return
			}
		}
		hosts = append(hosts, h)
	}
	if bu != nil {
		add(bu.Hostname())
	}
	if m.Host.Hostname != nil {
		if h, err := m.Host.Hostname(); err == nil {
			add(strings.ToLower(h))
		}
	}
	add(m.gatewayHost())
	var out []string
	seen := map[string]bool{}
	push := func(s string) {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	if base != "" {
		push(strings.TrimRight(base, "/") + path)
	}
	for _, h := range hosts {
		if https {
			push(fmt.Sprintf("https://%s:%d%s", h, t.Meta.WebPort, path))
		}
		push(fmt.Sprintf("%s://%s:%d%s", t.Meta.WebScheme, h, t.Meta.WebPort, path))
	}
	return out
}

func readFile(p string) []byte { b, _ := os.ReadFile(p); return b }

// envFileText renders the managed settings (sorted, single quotes where needed).
func envFileText(m map[string]string) (string, error) {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString("# Written by the nasportal customisation system (catalog postrun). Contains credentials.\n" +
		"# Manually changed values are overwritten on the next run; own settings belong in compose.yaml.\n")
	for _, k := range keys {
		v := m[k]
		if !envKeyRe.MatchString(k) || strings.ContainsAny(v, "\n\r$\\") {
			return "", fmt.Errorf("setting %s: name or value not allowed in an env file", k)
		}
		switch {
		case plainValue.MatchString(v):
		case !strings.Contains(v, "'"):
			v = "'" + v + "'"
		case !strings.Contains(v, `"`):
			v = `"` + v + `"`
		default:
			return "", fmt.Errorf("setting %s: value with both quote kinds", k)
		}
		b.WriteString(k + "=" + v + "\n")
	}
	return b.String(), nil
}

// ensureCompose brings compose.yaml to the template when the installed one
// predates the customisation system and has the same image.
func (m *Manager) ensureCompose(t Template, dir string, bs *onceBackup, l *runLog) error {
	p := filepath.Join(dir, "compose.yaml")
	cur := readFile(p)
	if strings.Contains(string(cur), EnvFile) && strings.Contains(string(cur), "SSO_HOST") && strings.Contains(string(cur), "WEB_PORT") {
		l.step("compose.yaml", "already", "liest "+EnvFile)
		return nil
	}
	want := "image: " + t.Meta.Image + "\n"
	if !strings.Contains(string(cur), want) {
		return fmt.Errorf("compose.yaml der Installation stammt aus einer anderen Version als die Vorlage (%s) und kennt %s nicht – erst aktualisieren (appupdate), dann Anpassung erneut ausführen", t.Meta.Image, EnvFile)
	}
	if _, err := bs.Save(p); err != nil {
		return err
	}
	if err := fsx.WriteFileAtomic(p, t.Compose, 0o644); err != nil {
		return err
	}
	l.step("compose.yaml", "ok", "durch die Vorlage ersetzt (gleiches Image, Sicherung angelegt)")
	return nil
}

// ensureEnv appends the variables of the template that .env lacks.
func (m *Manager) ensureEnv(t Template, dir string, env map[string]string, bs *onceBackup, l *runLog) (map[string]string, error) {
	var missing []EnvDef
	for _, e := range t.Meta.Env {
		if _, ok := env[e.Name]; !ok {
			missing = append(missing, e)
		}
	}
	if len(missing) == 0 {
		return env, nil
	}
	vals, err := m.Host.Values(Meta{ID: t.Meta.ID, Owner: t.Meta.Owner, Env: missing}, nil)
	if err != nil {
		return env, err
	}
	p := filepath.Join(dir, ".env")
	if _, err := bs.Save(p); err != nil {
		return env, err
	}
	txt := string(readFile(p))
	if !strings.HasSuffix(txt, "\n") && txt != "" {
		txt += "\n"
	}
	var names []string
	for _, e := range missing {
		v := vals[e.Name]
		if strings.ContainsAny(v, "\n\r'") {
			return env, fmt.Errorf("%s: value contains forbidden characters", e.Name)
		}
		if !plainValue.MatchString(v) {
			v = "'" + v + "'"
		}
		txt += e.Name + "=" + v + "\n"
		env[e.Name] = vals[e.Name]
		names = append(names, e.Name)
	}
	if err := fsx.WriteFileAtomic(p, []byte(txt), 0o600); err != nil {
		return env, err
	}
	l.step(".env", "ok", "ergänzt: "+strings.Join(names, ", "))
	return env, nil
}

func setEnvKey(text, key, val string) string {
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	done := false
	for i, ln := range lines {
		if k, _, ok := strings.Cut(ln, "="); ok && k == key {
			lines[i] = key + "=" + val
			done = true
		}
	}
	if !done {
		lines = append(lines, key+"="+val)
	}
	return strings.Join(lines, "\n") + "\n"
}

// waitApp waits until the web port answers (any status below 500).
func (m *Manager) waitApp(ctx context.Context, t Template, env map[string]string) error {
	limit := time.Now().Add(m.waitTime())
	u := m.localURL(t.Meta, env) + "/"
	var last error
	for {
		code, _, err := m.httpGet(ctx, u)
		if err == nil && code < 500 {
			return nil
		}
		if err == nil {
			err = fmt.Errorf("HTTP %d", code)
		}
		last = err
		if time.Now().After(limit) || ctx.Err() != nil {
			return fmt.Errorf("App antwortet nicht (%v)", last)
		}
		select {
		case <-ctx.Done():
		case <-time.After(m.pollEvery()):
		}
	}
}

// Nachlauf adapts one installed app (see the package comment). It returns
// the state it wrote; an error only for an invalid call (unknown or not
// installed app). Failures of the adaptation itself are in the state.
func (m *Manager) PostRun(ctx context.Context, id string, o PostRunOpts, emit func(string)) (*CustomizationState, error) {
	t, err := m.find(id)
	if err != nil {
		return nil, err
	}
	dir := m.Dir(id)
	mk := ReadMarker(dir)
	if mk == nil || mk.Removed {
		return nil, model.Errorf(model.KindNotFound, "%s is not installed", id)
	}
	postrunMu.Lock()
	defer postrunMu.Unlock()
	prev := ReadCustomization(dir)
	st := &CustomizationState{Adapter: t.Meta.Customization.Adapter, At: m.now().Unix(), Image: t.Meta.Image}
	if prev != nil {
		st.LocalOffWanted = prev.LocalOffWanted
	}
	l := &runLog{st: st, emit: emit}
	defer func() {
		b, _ := json.MarshalIndent(st, "", "  ")
		if err := fsx.WriteFileAtomic(filepath.Join(dir, CustomizationFile), append(b, '\n'), 0o644); err != nil {
			l.line("Zustand konnte nicht gespeichert werden: %v", err)
		}
	}()
	a := t.Meta.Customization
	if a.Adapter == "" {
		switch a.SSO {
		case "no":
			st.SSO, st.Text = "none", a.NoSSO
		case "manual":
			st.SSO, st.Text = "manual", a.NoSSO
		default:
			st.SSO = "local"
		}
		l.step("anpassung", "skipped", "für diese App ist keine Anpassung vorgesehen")
		return st, nil
	}
	ad := adapters[a.Adapter]
	fail := func(text string) (*CustomizationState, error) {
		st.SSO, st.Text = "incomplete", text
		l.line("Anpassung unvollständig: %s", text)
		return st, nil
	}
	bset, err := fsx.NewBackupSet(m.BackupDir, m.now())
	if err != nil {
		return fail("Sicherung nicht möglich: " + err.Error())
	}
	bs := &onceBackup{set: bset, done: map[string]bool{}}
	if err := m.ensureCompose(t, dir, bs, l); err != nil {
		l.step("compose.yaml", "error", err.Error())
		return fail(err.Error())
	}
	env := ParseEnv(readFile(filepath.Join(dir, ".env")))
	if env, err = m.ensureEnv(t, dir, env, bs, l); err != nil {
		l.step(".env", "error", err.Error())
		return fail(err.Error())
	}
	envPath := filepath.Join(dir, EnvFile)
	if _, err := os.Stat(envPath); err != nil {
		if err := fsx.WriteFileAtomic(envPath, []byte(""), 0o600); err != nil {
			return fail(err.Error())
		}
		l.step(EnvFile, "ok", "angelegt")
	}
	c := &Ctx{ID: id, Meta: t.Meta, Dir: dir, Env: env, Base: m.baseURL(t, env), Local: m.localURL(t.Meta, env), Fresh: o.Fresh, Enforce: o.Enforce}
	c.get = func(ctx context.Context, path string) (int, []byte, error) {
		cx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		return m.httpGet(cx, c.Local+path)
	}
	c.exec = func(ctx context.Context, user, service string, args ...string) (string, error) {
		cx, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
		pre := []string{"exec", "-T"}
		if user != "" {
			pre = append(pre, "-u", user)
		}
		return m.run(cx, dir, m.composeArgs(dir, id, append(append(pre, service), args...)...))
	}

	// preconditions: the app must run and answer
	if err := m.waitApp(ctx, t, m.appEnv(dir)); err != nil {
		l.step("App erreichbar", "error", err.Error())
		return fail("App nicht erreichbar: " + err.Error())
	}
	l.step("App erreichbar", "ok", c.Local)
	if ad.Ready != nil {
		if why := ad.Ready(ctx, c); why != "" {
			l.step("Voraussetzung", "error", why)
			return fail(why)
		}
	}

	var issuer string
	if m.SSO != nil {
		issuer = m.SSO.Issuer()
	}
	wantSSO := issuer != "" && (ad.SSOEnv != nil || ad.SSOExec != nil)
	localOff := st.LocalOffWanted
	if o.LocalOff != nil {
		localOff = *o.LocalOff
	} else if prev == nil && o.Fresh && a.LocalOff == "new" {
		localOff = true
	}
	st.LocalOffWanted = localOff

	base := map[string]string{}
	if ad.Basis != nil {
		base = ad.Basis(c)
	}
	stage0 := copyMap(base)
	var info SSOInfo
	hostWanted := env["SSO_HOST"]
	if wantSSO {
		info = ssoEndpoints(issuer)
		info.ClientID, info.Name = id, "Portal"
		info.Callback = c.Base + ad.CallbackPath
		secret, err := m.SSO.Ensure(ctx, SSOClient{ID: id, Name: t.Meta.Name,
			RedirectURIs: m.redirectURIs(t, c.Base, ad.CallbackPath, env["WEB_BIND"] != ""), AllowedGroups: []string{"administrators"},
			PostLogoutURIs: nil})
		if err != nil {
			l.step("Anmeldedienst", "error", err.Error())
			return fail("Anmeldedienst: " + err.Error())
		}
		info.Secret, l.secret = secret, secret
		l.step("Anmeldedienst", "ok", "Client "+id+" eingetragen")
		for k, v := range ad.ssoEnv(c, info) {
			stage0[k] = v
		}
		hostWanted = info.Host
	} else if issuer == "" && (ad.SSOEnv != nil || ad.SSOExec != nil) {
		l.step("Anmeldedienst", "skipped", "oidc.issuer ist nicht gesetzt: Anmeldedienst nicht eingerichtet")
	}
	if ad.Harden == nil {
		ad.Harden = func(*Ctx, SSOInfo, bool) map[string]string { return nil }
	}
	full := copyMap(stage0)
	if wantSSO {
		for k, v := range ad.Harden(c, info, localOff) {
			full[k] = v
		}
	}

	oldEnv, oldDotEnv := readFile(envPath), readFile(filepath.Join(dir, ".env"))
	rollback := func() {
		_ = fsx.WriteFileAtomic(envPath, oldEnv, 0o600)
		_ = fsx.WriteFileAtomic(filepath.Join(dir, ".env"), oldDotEnv, 0o600)
		if _, err := m.run(ctx, dir, m.composeArgs(dir, id, "up", "-d", "--quiet-pull")); err != nil {
			l.step("Rückfall", "error", err.Error())
			return
		}
		if err := m.waitApp(ctx, t, m.appEnv(dir)); err != nil {
			l.step("Rückfall", "error", err.Error())
			return
		}
		l.step("Rückfall", "ok", "vorherige Einstellungen wiederhergestellt, App läuft")
	}
	// apply writes the files and restarts the app only when something changed
	apply := func(name string, want map[string]string) (changed bool, err error) {
		txt, err := envFileText(want)
		if err != nil {
			return false, err
		}
		newDot := string(readFile(filepath.Join(dir, ".env")))
		if hostWanted != "" && env["SSO_HOST"] != hostWanted {
			newDot = setEnvKey(newDot, "SSO_HOST", hostWanted)
		}
		if txt == string(readFile(envPath)) && newDot == string(readFile(filepath.Join(dir, ".env"))) {
			l.step(name, "already", "Einstellungen sind schon so")
			return false, nil
		}
		if _, err := bs.Save(envPath); err != nil {
			return false, err
		}
		if _, err := bs.Save(filepath.Join(dir, ".env")); err != nil {
			return false, err
		}
		if err := fsx.WriteFileAtomic(envPath, []byte(txt), 0o600); err != nil {
			return false, err
		}
		if err := fsx.WriteFileAtomic(filepath.Join(dir, ".env"), []byte(newDot), 0o600); err != nil {
			return false, err
		}
		env["SSO_HOST"] = hostWanted
		l.line("starte %s mit neuen Einstellungen", id)
		if _, err := m.run(ctx, dir, m.composeArgs(dir, id, "up", "-d", "--quiet-pull")); err != nil {
			return true, fmt.Errorf("docker compose up: %w", err)
		}
		if err := m.waitApp(ctx, t, m.appEnv(dir)); err != nil {
			return true, err
		}
		l.step(name, "ok", "Einstellungen geschrieben, App neu gestartet")
		return true, nil
	}
	check := func() Finding {
		if ad.Check == nil {
			return Finding{SSOActive: true, RegistrationOff: true}
		}
		return ad.Check(ctx, c)
	}

	// stage 0: basis + single sign-on (local sign-in and registration as they were)
	cur := readFile(envPath)
	curFull, _ := envFileText(full)
	if string(cur) != curFull || hostWanted != env["SSO_HOST"] {
		if _, err := apply("Einstellungen", stage0); err != nil {
			l.step("Einstellungen", "error", err.Error())
			rollback()
			return fail("Die App lief mit den neuen Einstellungen nicht an; vorheriger Stand wiederhergestellt: " + err.Error())
		}
	}
	if wantSSO && ad.SSOExec != nil {
		if err := ad.SSOExec(ctx, c, info); err != nil {
			l.step("Anmeldung einrichten", "error", err.Error())
			return fail("Anmeldung konnte nicht eingerichtet werden: " + err.Error())
		}
		l.step("Anmeldung einrichten", "ok", "in der App eingetragen")
	}
	if !wantSSO {
		bf := check()
		st.RegistrationOff, st.LocalOff = bf.RegistrationOff, bf.LocalOff
		st.SSO = "local"
		switch {
		case issuer == "" && (ad.SSOEnv != nil || ad.SSOExec != nil):
			st.Text = "Anmeldedienst des Portals ist nicht eingerichtet (oidc.issuer); die App nutzt lokale Konten."
		default:
			st.Text = "Lokale Konten."
		}
		return st, nil
	}
	bf := check()
	if !bf.SSOActive {
		l.step("Prüfung", "error", bf.Text)
		if string(oldEnv) != string(readFile(envPath)) {
			rollback()
		}
		return fail("Anmeldung mit dem Portal ist in der App nicht aktiv: " + bf.Text)
	}
	l.step("Prüfung", "ok", "Anmeldung mit dem Portal ist in der App aktiv")
	st.SSO, st.RegistrationOff, st.LocalOff = "active", bf.RegistrationOff, bf.LocalOff

	// stage 1: close registration (and local sign-in on request)
	if len(full) != len(stage0) || !sameMap(full, stage0) {
		good := readFile(envPath)
		if _, err := apply("Absichern", full); err != nil {
			l.step("Absichern", "error", err.Error())
			_ = fsx.WriteFileAtomic(envPath, good, 0o600)
			if _, e2 := m.run(ctx, dir, m.composeArgs(dir, id, "up", "-d", "--quiet-pull")); e2 == nil {
				_ = m.waitApp(ctx, t, m.appEnv(dir))
			}
			st.Text = "Anmeldung mit dem Portal läuft; Registrierung/lokale Anmeldung konnten nicht abgeschaltet werden: " + err.Error()
			st.SSO = "incomplete"
			return st, nil
		}
		bf2 := check()
		if !bf2.SSOActive {
			l.step("Absichern", "error", "nach dem Absichern ist die Portal-Anmeldung nicht mehr aktiv: "+bf2.Text)
			_ = fsx.WriteFileAtomic(envPath, good, 0o600)
			if _, e2 := m.run(ctx, dir, m.composeArgs(dir, id, "up", "-d", "--quiet-pull")); e2 == nil {
				_ = m.waitApp(ctx, t, m.appEnv(dir))
			}
			st.SSO, st.Text = "incomplete", "Absichern zurückgenommen: "+bf2.Text
			return st, nil
		}
		st.RegistrationOff, st.LocalOff = bf2.RegistrationOff, bf2.LocalOff
	}
	st.Text = "Anmeldung mit dem Portal-Konto."
	if st.RegistrationOff {
		st.Text += " Registrierung ist abgeschaltet."
	}
	if st.LocalOff {
		st.Text += " Lokale Anmeldung ist abgeschaltet (Notzugang: siehe Dokumentation)."
	} else {
		st.Text += " Lokale Anmeldung bleibt als Notzugang."
	}
	return st, nil
}

func (a Adapter) ssoEnv(c *Ctx, s SSOInfo) map[string]string {
	if a.SSOEnv == nil {
		return nil
	}
	return a.SSOEnv(c, s)
}

func copyMap(m map[string]string) map[string]string {
	o := make(map[string]string, len(m))
	for k, v := range m {
		o[k] = v
	}
	return o
}

func sameMap(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// NachlaufJob is Nachlauf as a job runner; an unfinished adaptation is
// reported in the log but is not a failure of the job.
func (m *Manager) PostRunJob(ctx context.Context, id string, o PostRunOpts) (string, func(ctx context.Context, emit func(string)) error, error) {
	if _, err := m.find(id); err != nil {
		return "", nil, err
	}
	dir := m.Dir(id)
	if mk := ReadMarker(dir); mk == nil || mk.Removed {
		return "", nil, model.Errorf(model.KindNotFound, "%s is not installed", id)
	}
	return dir, func(ctx context.Context, emit func(string)) error {
		st, err := m.PostRun(ctx, id, o, emit)
		if err != nil {
			return err
		}
		emit("Ergebnis: " + st.SSO + " – " + st.Text)
		return nil
	}, nil
}

// NachlaufAlle runs the adaptation for every installed app that has one
// (after an update run, for example); an error in one app does not stop the others.
func (m *Manager) PostRunAll(ctx context.Context, emit func(string)) error {
	ts, _ := m.templates()
	var errs []error
	for _, t := range ts {
		mk := ReadMarker(m.Dir(t.Meta.ID))
		if mk == nil || mk.Removed || t.Meta.Customization == (Customization{}) {
			continue
		}
		emit("== " + t.Meta.ID)
		if _, err := m.PostRun(ctx, t.Meta.ID, PostRunOpts{}, emit); err != nil {
			errs = append(errs, err)
			emit("Fehler: " + err.Error())
		}
	}
	return errors.Join(errs...)
}

// onceBackup saves every file once per run (the set refuses a second copy).
type onceBackup struct {
	set  *fsx.BackupSet
	done map[string]bool
}

func (b *onceBackup) Save(p string) (string, error) {
	if b.done[p] {
		return "", nil
	}
	b.done[p] = true
	return b.set.Save(p)
}

// ParseAnpassungEnv reads anpassung.env (its names may contain lower case
// letters and dots, as in GITEA__service__X).
func ParseCustomizationEnv(data []byte) map[string]string {
	out := map[string]string{}
	for _, ln := range strings.Split(string(data), "\n") {
		ln = strings.TrimSpace(ln)
		k, v, ok := strings.Cut(ln, "=")
		if ln == "" || strings.HasPrefix(ln, "#") || !ok || !envKeyRe.MatchString(k) {
			continue
		}
		if len(v) >= 2 && (v[0] == '\'' && v[len(v)-1] == '\'' || v[0] == '"' && v[len(v)-1] == '"') {
			v = v[1 : len(v)-1]
		}
		out[k] = v
	}
	return out
}
