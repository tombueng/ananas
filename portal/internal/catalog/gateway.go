package catalog

// App gateway: with nginx and a certificate on the
// machine an app's web port is published on 127.0.0.1:<internal port> only
// (WEB_BIND/WEB_PORT in .env, read by compose.yaml) and nginx serves the
// public port with HTTPS, a network filter and error pages. Without nginx or
// certificate apps stay on direct HTTP on the web port.

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"nasportal/internal/fsx"
	"nasportal/internal/model"
)

// GatewayApp is what the gateway needs to know about an app.
type GatewayApp struct {
	ID, Name string
	Target   string // 127.0.0.1:<internal port>
	Scheme   string // http or https towards the app
	Port     int    // public HTTPS port (the web port of the template)
}

// GatewayBackend connects the manager to the gateway (the root helper).
type GatewayBackend interface {
	// Available: nginx and a valid certificate are there.
	Available() (ok bool, why string)
	// Host is the name of the HTTPS addresses.
	Host() string
	Apply(ctx context.Context, a GatewayApp) error
	Remove(ctx context.Context, id string) error
}

func (m *Manager) gatewayOK() bool {
	if m.Gateway == nil {
		return false
	}
	ok, _ := m.Gateway.Available()
	return ok
}

// gatewayURLKeys: the .env variables that hold the address users open.
func gatewayURLKeys(t Template) []string {
	var keys []string
	for _, e := range t.Meta.Env {
		if p, ok := strings.CutPrefix(e.Generate, "host_url:"); ok && p == strconv.Itoa(t.Meta.WebPort) {
			keys = append(keys, e.Name)
		}
		if p, ok := strings.CutPrefix(e.Generate, "https_url:"); ok && p == strconv.Itoa(t.Meta.WebPort) {
			keys = append(keys, e.Name)
		}
	}
	return keys
}

// addressKeys lists the .env variables that hold the address users open: the
// ones the template generates plus PUBLIC_URL when the template defines neither
// PUBLIC_URL nor BASE_URL. The single sign-on adapters take their addresses from it.
func (m *Manager) addressKeys(t Template, env map[string]string) []string {
	keys := gatewayURLKeys(t)
	// a PUBLIC_URL in .env of a template that does not define one is ours
	has := func(name string) bool {
		for _, k := range keys {
			if k == name {
				return true
			}
		}
		for _, e := range t.Meta.Env {
			if e.Name == name {
				return true
			}
		}
		return false
	}
	if !has("PUBLIC_URL") && !has("BASE_URL") {
		keys = append(keys, "PUBLIC_URL")
	}
	return keys
}

// internalPort picks the port the app listens on behind the gateway: its
// web port plus the offset, or the next free one.
func (m *Manager) internalPort(t Template, taken func(int) bool) (int, error) {
	off := m.PortOffset
	if off == 0 {
		off = 10000
	}
	for p := t.Meta.WebPort + off; p < 65535 && p < t.Meta.WebPort+off+200; p++ {
		if !taken(p) {
			return p, nil
		}
	}
	return 0, fmt.Errorf("no free internal port near %d", t.Meta.WebPort+off)
}

func (m *Manager) portTaken(ctx context.Context) func(int) bool {
	used := map[int]bool{}
	for _, l := range Listeners(m.Root) {
		used[l.Port] = true
	}
	for _, c := range m.containers(ctx) {
		for _, ps := range c.Ports {
			if n, _, ok := dockerPort(ps); ok {
				used[n] = true
			}
		}
	}
	for _, r := range m.Reserved {
		used[r] = true
	}
	// internal ports of other catalogue apps (stopped ones keep theirs)
	if ents, err := os.ReadDir(m.AppsDir); err == nil {
		for _, e := range ents {
			if b, err := os.ReadFile(filepath.Join(m.AppsDir, e.Name(), ".env")); err == nil {
				if p, err := strconv.Atoi(ParseEnv(b)["WEB_PORT"]); err == nil {
					used[p] = true
				}
			}
		}
	}
	return func(p int) bool { return used[p] }
}

func (m *Manager) publicURL(t Template, host string) string {
	scheme := "https"
	return fmt.Sprintf("%s://%s:%d", scheme, host, t.Meta.WebPort)
}

// gatewayValues returns the .env values for the published web port and the
// addresses: behind the gateway (on) or as shipped (off).
func (m *Manager) gatewayValues(ctx context.Context, t Template, env map[string]string, on bool) (map[string]string, error) {
	out := map[string]string{}
	if !on {
		out["WEB_BIND"], out["WEB_PORT"] = "", strconv.Itoa(t.Meta.WebPort)
		if m.Host.LANIP != nil {
			if ip, err := m.Host.LANIP(); err == nil {
				for _, k := range m.addressKeys(t, env) {
					out[k] = fmt.Sprintf("%s://%s:%d", t.Meta.WebScheme, ip, t.Meta.WebPort)
				}
			}
		}
		return out, nil
	}
	port := 0
	if env["WEB_BIND"] != "" {
		port, _ = strconv.Atoi(env["WEB_PORT"])
	}
	if port == 0 {
		var err error
		if port, err = m.internalPort(t, m.portTaken(ctx)); err != nil {
			return nil, err
		}
	}
	out["WEB_BIND"], out["WEB_PORT"] = "127.0.0.1:", strconv.Itoa(port)
	for _, k := range m.addressKeys(t, env) {
		out[k] = m.publicURL(t, m.Gateway.Host())
	}
	return out, nil
}

// setEnv writes values into .env (existing keys replaced, new ones appended).
func setEnvValues(dir string, vals map[string]string, bs *onceBackup) error {
	p := filepath.Join(dir, ".env")
	txt := string(readFile(p))
	for k, v := range vals {
		if !plainValue.MatchString(v) {
			return fmt.Errorf("%s: value not allowed", k)
		}
		txt = setEnvKey(txt, k, v)
	}
	if _, err := bs.Save(p); err != nil {
		return err
	}
	return fsx.WriteFileAtomic(p, []byte(txt), 0o600)
}

func (m *Manager) up(ctx context.Context, dir, id string) error {
	_, err := m.run(ctx, dir, m.composeArgs(dir, id, "up", "-d", "--quiet-pull"))
	return err
}

// gatewayEnable puts the gateway in front of an installed, running app:
// move the app to its internal port, write the nginx file once the app
// answers there, and go back to the direct port when anything fails.
func (m *Manager) gatewayEnable(ctx context.Context, t Template, dir string, bs *onceBackup, emit func(string)) error {
	if t.Meta.Service != nil {
		return model.Errorf(model.KindInvalid, "%s has no web interface; the gateway does not apply", t.Meta.Name)
	}
	id := t.Meta.ID
	say := func(f string, a ...any) {
		if emit != nil {
			emit(fmt.Sprintf(f, a...))
		}
	}
	env := ParseEnv(readFile(filepath.Join(dir, ".env")))
	old, _ := m.gatewayValues(ctx, t, env, false) // the safe state: the direct port
	want, err := m.gatewayValues(ctx, t, env, true)
	if err != nil {
		return err
	}
	same := true
	for k, v := range want {
		if env[k] != v {
			same = false
		}
	}
	back := func(why error) error {
		say("Gateway nicht eingerichtet, zurück zum direkten Port: %v", why)
		_ = m.Gateway.Remove(ctx, id)
		_ = setEnvValues(dir, old, bs)
		_ = m.up(ctx, dir, id)
		_ = m.waitApp(ctx, t, m.appEnv(dir))
		return why
	}
	if !same {
		say("App wird auf 127.0.0.1:%s gelegt / moving the app behind the gateway", want["WEB_PORT"])
		if err := setEnvValues(dir, want, bs); err != nil {
			return err
		}
		if err := m.up(ctx, dir, id); err != nil {
			return back(err)
		}
	}
	if err := m.waitApp(ctx, t, m.appEnv(dir)); err != nil {
		return back(err)
	}
	port, _ := strconv.Atoi(want["WEB_PORT"])
	if err := m.Gateway.Apply(ctx, GatewayApp{ID: id, Name: t.Meta.Name, Target: fmt.Sprintf("127.0.0.1:%d", port),
		Scheme: t.Meta.WebScheme, Port: t.Meta.WebPort}); err != nil {
		return back(err)
	}
	say("%s erreichbar unter %s / reachable at", t.Meta.Name, m.publicURL(t, m.Gateway.Host())+t.App().WebPath)
	return nil
}

func (m *Manager) appEnv(dir string) map[string]string {
	return ParseEnv(readFile(filepath.Join(dir, ".env")))
}

// GatewayApply (nasportal gateway apply <id>) puts the gateway in front of
// an installed catalogue app, or – when nginx or the certificate is gone –
// moves it back to its direct port. Idempotent.
func (m *Manager) GatewayApply(ctx context.Context, id string, emit func(string)) error {
	t, err := m.find(id)
	if err != nil {
		return err
	}
	dir := m.Dir(id)
	if mk := ReadMarker(dir); mk == nil || mk.Removed {
		return model.Errorf(model.KindNotFound, "%s is not installed", id)
	}
	if t.Meta.Service != nil {
		return model.Errorf(model.KindInvalid, "%s has no web interface; the gateway does not apply", t.Meta.Name)
	}
	if m.Gateway == nil {
		return model.Errorf(model.KindUnavailable, "the gateway is not configured")
	}
	postrunMu.Lock()
	defer postrunMu.Unlock()
	if ok, why := m.Gateway.Available(); !ok {
		return model.Errorf(model.KindUnavailable, "the gateway is not available (%s); %s stays on its direct port", why, t.Meta.Name)
	}
	bset, err := fsx.NewBackupSet(m.BackupDir, m.now())
	if err != nil {
		return err
	}
	bs := &onceBackup{set: bset, done: map[string]bool{}}
	l := &runLog{st: &CustomizationState{}, emit: emit}
	if err := m.ensureCompose(t, dir, bs, l); err != nil {
		return err
	}
	env := ParseEnv(readFile(filepath.Join(dir, ".env")))
	if _, err := m.ensureEnv(t, dir, env, bs, l); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(dir, EnvFile)); err != nil && t.Meta.Customization.Adapter != "" {
		_ = fsx.WriteFileAtomic(filepath.Join(dir, EnvFile), nil, 0o600)
	}
	return m.gatewayEnable(ctx, t, dir, bs, emit)
}

// GatewayDisable takes the gateway away from an app: nginx file removed,
// the app back on its direct port.
func (m *Manager) GatewayDisable(ctx context.Context, id string, emit func(string)) error {
	t, err := m.find(id)
	if err != nil {
		return err
	}
	dir := m.Dir(id)
	if mk := ReadMarker(dir); mk == nil || mk.Removed {
		return model.Errorf(model.KindNotFound, "%s is not installed", id)
	}
	postrunMu.Lock()
	defer postrunMu.Unlock()
	if m.Gateway != nil {
		if err := m.Gateway.Remove(ctx, id); err != nil {
			return err
		}
	}
	bset, err := fsx.NewBackupSet(m.BackupDir, m.now())
	if err != nil {
		return err
	}
	bs := &onceBackup{set: bset, done: map[string]bool{}}
	env := ParseEnv(readFile(filepath.Join(dir, ".env")))
	vals, _ := m.gatewayValues(ctx, t, env, false)
	if err := setEnvValues(dir, vals, bs); err != nil {
		return err
	}
	if err := m.up(ctx, dir, id); err != nil {
		return err
	}
	if emit != nil {
		emit(t.Meta.Name + " wieder auf dem direkten Port " + strconv.Itoa(t.Meta.WebPort))
	}
	return m.waitApp(ctx, t, m.appEnv(dir))
}

// gatewayHost returns the host name of the HTTPS addresses ("" = none).
func (m *Manager) gatewayHost() string {
	if m.Gateway == nil {
		return ""
	}
	return m.Gateway.Host()
}

func hostOf(u string) string {
	p, err := url.Parse(u)
	if err != nil {
		return ""
	}
	return p.Hostname()
}
