package priv

// App gateway (package gateway): services behind nginx with HTTPS, network
// filter and error pages. Helper operations (all audited):
//
//	gateway.list      services, defaults, availability, certificates
//	gateway.apply     create or change a service (gateway = {service, confirm_lockout})
//	gateway.remove    take a service out (apps go back to their direct port)
//	gateway.preview   the nginx file a service would get
//	gateway.test      check a service from the inside
//	gateway.defaults  save the defaults (gateway = defaults)
//	gateway.vmtargets VMs from libvirt with addresses and proposed web targets
//	gateway.import    read-only proposals from the existing nginx sites
//	gateway.direct    block direct access to VMs: action apply|confirm|revert (gateway.directpreview: read only)
//
// Catalogue apps are put behind the gateway by the catalogue itself
// (katalog.Manager.GatewayApply); here an app's target, port and kind never
// come from the caller.

import (
	"context"
	"encoding/json"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"nasportal/internal/catalog"
	"nasportal/internal/config"
	"nasportal/internal/gateway"
	"nasportal/internal/hosting"
	"nasportal/internal/model"
	"nasportal/internal/origin"
	"nasportal/internal/vms"
)

// GatewayService is a service as the page shows it.
type GatewayService struct {
	gateway.Service
	// Address users open, with {host} for the name they used
	URL string `json:"url"`
	// Cert: the certificate of the service (nil = none / not resolved)
	Cert *gateway.CertInfo `json:"cert,omitempty"`
	// Active: the nginx file exists
	Active bool `json:"active"`
	// PageState: what the error pages say right now (running, starting, stopped, port_closed, unknown)
	PageState string `json:"page_state,omitempty"`
}

// GatewayState is the answer of gateway.list.
type GatewayState struct {
	Availability gateway.Availability `json:"availability"`
	Host         string               `json:"host"`
	Defaults     gateway.Defaults     `json:"defaults"`
	Services     []GatewayService     `json:"services"`
	Certificates []gateway.CertInfo   `json:"certificates"`
	LAN          []string             `json:"lan"`
	Tunnel       []string             `json:"tunnel"`
}

// GatewayApplyArgs is the body of gateway.apply.
type GatewayApplyArgs struct {
	Service        gateway.Service `json:"service"`
	ConfirmLockout bool            `json:"confirm_lockout,omitempty"`
}

// GatewayBackend is implemented by the helper client, the root helper and the demo source.
type GatewayBackend interface {
	GatewayState(ctx context.Context) (GatewayState, error)
	GatewayApply(ctx context.Context, a GatewayApplyArgs) (GatewayState, error)
	GatewayRemove(ctx context.Context, id string) (GatewayState, error)
	GatewayPreview(ctx context.Context, s gateway.Service) (string, error)
	GatewayTest(ctx context.Context, id string) ([]gateway.Check, error)
	GatewayDefaults(ctx context.Context, d gateway.Defaults) (GatewayState, error)
	GatewayVMTargets(ctx context.Context) ([]gateway.VMTarget, error)
	GatewayImport(ctx context.Context) ([]gateway.ImportCandidate, error)
	// GatewayDirect: action is preview, apply, confirm or revert
	GatewayDirect(ctx context.Context, action string) (gateway.DirectStatus, error)
}

var (
	_ GatewayBackend = (*Direct)(nil)
	_ GatewayBackend = Client{}
)

func gwBackend(b Backend) (GatewayBackend, error) {
	if gb, ok := b.(GatewayBackend); ok {
		return gb, nil
	}
	return nil, model.Errorf(model.KindUnavailable, "the helper has no gateway")
}

func init() {
	adminOps["gateway.list"] = opDef{false, func(ctx context.Context, b Backend, a Args) (any, error) {
		gb, err := gwBackend(b)
		if err != nil {
			return nil, err
		}
		return gb.GatewayState(ctx)
	}}
	adminOps["gateway.apply"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		gb, err := gwBackend(b)
		if err != nil {
			return nil, err
		}
		var v GatewayApplyArgs
		if json.Unmarshal(a.Gateway, &v) != nil {
			return nil, model.Errorf(model.KindInvalid, "missing service")
		}
		return gb.GatewayApply(ctx, v)
	}}
	adminOps["gateway.remove"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		gb, err := gwBackend(b)
		if err != nil {
			return nil, err
		}
		return gb.GatewayRemove(ctx, a.ID)
	}}
	adminOps["gateway.preview"] = opDef{false, func(ctx context.Context, b Backend, a Args) (any, error) {
		gb, err := gwBackend(b)
		if err != nil {
			return nil, err
		}
		var s gateway.Service
		if json.Unmarshal(a.Gateway, &s) != nil {
			return nil, model.Errorf(model.KindInvalid, "missing service")
		}
		txt, err := gb.GatewayPreview(ctx, s)
		return map[string]string{"config": txt}, err
	}}
	adminOps["gateway.test"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		gb, err := gwBackend(b)
		if err != nil {
			return nil, err
		}
		return gb.GatewayTest(ctx, a.ID)
	}}
	adminOps["gateway.vmtargets"] = opDef{false, func(ctx context.Context, b Backend, a Args) (any, error) {
		gb, err := gwBackend(b)
		if err != nil {
			return nil, err
		}
		return gb.GatewayVMTargets(ctx)
	}}
	adminOps["gateway.import"] = opDef{false, func(ctx context.Context, b Backend, a Args) (any, error) {
		gb, err := gwBackend(b)
		if err != nil {
			return nil, err
		}
		return gb.GatewayImport(ctx)
	}}
	adminOps["gateway.directpreview"] = opDef{false, func(ctx context.Context, b Backend, a Args) (any, error) {
		gb, err := gwBackend(b)
		if err != nil {
			return nil, err
		}
		return gb.GatewayDirect(ctx, "preview")
	}}
	adminOps["gateway.direct"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		gb, err := gwBackend(b)
		if err != nil {
			return nil, err
		}
		return gb.GatewayDirect(ctx, a.Action)
	}}
	adminOps["gateway.defaults"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		gb, err := gwBackend(b)
		if err != nil {
			return nil, err
		}
		var d gateway.Defaults
		if json.Unmarshal(a.Gateway, &d) != nil {
			return nil, model.Errorf(model.KindInvalid, "missing defaults")
		}
		return gb.GatewayDefaults(ctx, d)
	}}
}

func (c Client) GatewayVMTargets(ctx context.Context) ([]gateway.VMTarget, error) {
	return callT[[]gateway.VMTarget](c, ctx, "gateway.vmtargets", nil)
}
func (c Client) GatewayImport(ctx context.Context) ([]gateway.ImportCandidate, error) {
	return callT[[]gateway.ImportCandidate](c, ctx, "gateway.import", nil)
}
func (c Client) GatewayDirect(ctx context.Context, action string) (gateway.DirectStatus, error) {
	if action == "preview" {
		return callT[gateway.DirectStatus](c, ctx, "gateway.directpreview", nil)
	}
	return callT[gateway.DirectStatus](c, ctx, "gateway.direct", Args{Action: action})
}

func (c Client) GatewayState(ctx context.Context) (GatewayState, error) {
	return callT[GatewayState](c, ctx, "gateway.list", nil)
}
func (c Client) GatewayApply(ctx context.Context, a GatewayApplyArgs) (GatewayState, error) {
	b, _ := json.Marshal(a)
	return callT[GatewayState](c, ctx, "gateway.apply", Args{Gateway: b})
}
func (c Client) GatewayRemove(ctx context.Context, id string) (GatewayState, error) {
	return callT[GatewayState](c, ctx, "gateway.remove", Args{ID: id})
}
func (c Client) GatewayPreview(ctx context.Context, s gateway.Service) (string, error) {
	b, _ := json.Marshal(s)
	r, err := callT[map[string]string](c, ctx, "gateway.preview", Args{Gateway: b})
	return r["config"], err
}
func (c Client) GatewayTest(ctx context.Context, id string) ([]gateway.Check, error) {
	return callT[[]gateway.Check](c, ctx, "gateway.test", Args{ID: id})
}
func (c Client) GatewayDefaults(ctx context.Context, d gateway.Defaults) (GatewayState, error) {
	b, _ := json.Marshal(d)
	return callT[GatewayState](c, ctx, "gateway.defaults", Args{Gateway: b})
}

// ---------------- root helper ----------------

func (d *Direct) gatewayHost() string {
	if h := d.cfg.Gateway.Host; h != "" {
		return h
	}
	if u, err := url.Parse(d.cfg.OIDC.Issuer); err == nil {
		return u.Hostname()
	}
	return ""
}

func (d *Direct) gatewayMgr() *gateway.Manager {
	g := d.cfg.Gateway
	nets, _ := origin.Parse(d.cfg.Networks.LAN, d.cfg.Networks.Tunnel)
	m := &gateway.Manager{SitesAvailable: g.SitesAvailable, SitesEnabled: g.SitesEnabled, CertDir: g.CertDir,
		Env:   gateway.Env{Nets: nets, ErrorDir: g.PagesDir, LogDir: g.LogDir},
		Store: &gateway.Store{Path: g.State}}
	if g.SitesAvailable != "" && g.NginxBinary != "" {
		if bin, err := exec.LookPath(g.NginxBinary); err == nil {
			m.Nginx = func(ctx context.Context, args ...string) (string, error) {
				ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
				defer cancel()
				out, err := exec.CommandContext(ctx, bin, args...).CombinedOutput()
				return string(out), err
			}
		}
	}
	m.Probe = nil
	m.Listening = func(ctx context.Context, port int) bool {
		for _, h := range []string{"127.0.0.1", "::1"} {
			c, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "tcp", net.JoinHostPort(h, strconv.Itoa(port)))
			if err == nil {
				_ = c.Close()
				return true
			}
		}
		return false
	}
	m.Backing = d.gatewayBacking
	m.Run = d.gatewayRun
	m.DirectFile = g.DirectFile
	m.Direct = gateway.DirectParams{Family: g.DirectFamily, Table: g.DirectTable, Allow: append(localAddrs(), g.DirectAllow...)}
	return m
}

// backingTTL is how long the app and VM lists are reused: a gateway refresh asks once per service,
// and each answer would otherwise run a Docker query plus a port scan (or virsh) of its own.
const backingTTL = 3 * time.Second

type backingCache struct {
	mu   sync.Mutex
	at   time.Time // apps
	vmAt time.Time
	apps map[string]string // app id -> running | stopped | "" (not installed)
	vms  map[string]string // "vm-<name>" -> running | stopped
	vmOK bool
}

// gatewayBacking says whether the container (app) or VM behind a service runs.
func (d *Direct) gatewayBacking(ctx context.Context, s gateway.Service) string {
	if s.Kind == "site" && d.cfg.Hosting.Enabled {
		st, err := (&hosting.Store{Path: filepath.Join(d.cfg.Helper.StateDir, "hosting", "sites.json")}).Load()
		if err != nil {
			return ""
		}
		for _, x := range st.Sites {
			if x.GatewayID() == s.ID {
				switch x.State {
				case hosting.StateRunning, hosting.StateUpdating:
					return "running"
				case hosting.StateStopped:
					return "stopped"
				}
			}
		}
		return ""
	}
	if s.Kind != "app" && s.Kind != "vm" {
		return ""
	}
	c := &d.backing
	c.mu.Lock()
	defer c.mu.Unlock()
	if s.Kind == "app" && (c.apps == nil || time.Since(c.at) > backingTTL) {
		c.apps = map[string]string{}
		for _, a := range d.catalogMgr().State(ctx).Apps {
			switch {
			case !a.Installed:
			case a.Running > 0:
				c.apps[a.ID] = "running"
			default:
				c.apps[a.ID] = "stopped"
			}
		}
		c.at = time.Now()
	}
	if s.Kind == "vm" && (c.vms == nil || time.Since(c.vmAt) > backingTTL) {
		c.vms = map[string]string{}
		list, err := vms.List(ctx, d.cfg.VMs.URI)
		c.vmOK = err == nil
		for _, v := range list {
			if v.State == "running" {
				c.vms["vm-"+v.Name] = "running"
			} else {
				c.vms["vm-"+v.Name] = "stopped"
			}
		}
		c.vmAt = time.Now()
	}
	if s.Kind == "app" {
		return c.apps[s.ID]
	}
	if !c.vmOK {
		return ""
	}
	return c.vms[s.ID]
}

func (d *Direct) gatewayRun(ctx context.Context, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return d.run(ctx, "", name, args...)
}

// localAddrs are the addresses of this machine: they keep access to a
// blocked VM (nginx talks to the VM from one of them).
func localAddrs() []string {
	var out []string
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if ipn, ok := a.(*net.IPNet); ok && !ipn.IP.IsLoopback() && !ipn.IP.IsLinkLocalUnicast() {
			out = append(out, ipn.IP.String())
		}
	}
	return out
}

func portOf(listen string) int {
	n, _ := strconv.Atoi(config.ListenPort(listen))
	return n
}

func fileExists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

func (d *Direct) gatewayState(ctx context.Context) (GatewayState, error) {
	m := d.gatewayMgr()
	st, err := m.Store.Load()
	if err != nil {
		return GatewayState{}, err
	}
	nets, _ := origin.Parse(d.cfg.Networks.LAN, d.cfg.Networks.Tunnel)
	out := GatewayState{Availability: m.Available(), Host: d.gatewayHost(), Defaults: st.Defaults, Services: []GatewayService{},
		Certificates: m.Certificates(), LAN: nets.Prefixes(origin.LAN), Tunnel: nets.Prefixes(origin.Tunnel)}
	if out.Certificates == nil {
		out.Certificates = []gateway.CertInfo{}
	}
	if out.Availability.Nginx {
		// keep the state files of the error pages current (cheap: a dial per service)
		_, _ = m.RefreshStates(ctx)
	}
	for _, s := range st.List() {
		gs := GatewayService{Service: s}
		if s.Mode == "host" {
			gs.URL = "https://" + s.Host + "/"
		} else {
			gs.URL = "https://{host}:" + strconv.Itoa(s.Port) + "/"
		}
		if ci, err := gateway.ReadCert(s.Certificate, time.Now()); err == nil {
			gs.Cert = &ci
		}
		gs.PageState = m.ReadState(s.ID).State
		gs.Active = fileExists(m.SitesEnabled + "/" + gateway.FileName(s.ID))
		out.Services = append(out.Services, gs)
	}
	return out, nil
}

func (d *Direct) GatewayState(ctx context.Context) (GatewayState, error) { return d.gatewayState(ctx) }

// vmAddrs maps the addresses of the running VMs to their names.
func (d *Direct) vmAddrs(ctx context.Context) (list []model.VM, addrs map[string][]string) {
	addrs = map[string][]string{}
	list, err := vms.List(ctx, d.cfg.VMs.URI)
	if err != nil {
		return nil, addrs
	}
	for _, v := range list {
		if v.State != "running" {
			continue
		}
		if a, err := vms.Addresses(ctx, d.cfg.VMs.URI, v.Name); err == nil {
			addrs[v.Name] = a
		}
	}
	return list, addrs
}

// GatewayVMTargets lists the VMs of libvirt with their addresses and the web
// interfaces found on them (the usual ports are asked).
func (d *Direct) GatewayVMTargets(ctx context.Context) ([]gateway.VMTarget, error) {
	list, addrs := d.vmAddrs(ctx)
	st, err := d.gatewayMgr().Store.Load()
	if err != nil {
		return nil, err
	}
	out := []gateway.VMTarget{}
	for _, v := range list {
		t := gateway.VMTarget{Name: v.Name, ID: "vm-" + strings.ToLower(v.Name), State: v.State, Addresses: addrs[v.Name], Suggestions: []gateway.Suggestion{}}
		if t.Addresses == nil {
			t.Addresses = []string{}
		}
		if !gateway.ValidID(t.ID) {
			continue // the name cannot be a service ID
		}
		t.InGateway = st.Services[t.ID].ID != ""
		t.Suggestions = gateway.SuggestTargets(ctx, t.Addresses, gateway.DialProbe)
		out = append(out, t)
	}
	return out, nil
}

// GatewayImport proposes services for the existing nginx sites (read only).
func (d *Direct) GatewayImport(ctx context.Context) ([]gateway.ImportCandidate, error) {
	_, addrs := d.vmAddrs(ctx)
	known := map[string]string{}
	for name, as := range addrs {
		for _, a := range as {
			known[a] = name
		}
	}
	return d.gatewayMgr().Import(known, d.gatewayHost())
}

// GatewayDirect: preview, apply (with fall-back timer), confirm, revert.
func (d *Direct) GatewayDirect(ctx context.Context, action string) (gateway.DirectStatus, error) {
	m := d.gatewayMgr()
	var st gateway.DirectStatus
	var err error
	switch action {
	case "preview":
		st, err = m.DirectPreview()
	case "apply":
		self, e := os.Executable()
		if e != nil {
			self = "/usr/bin/nasportal"
		}
		st, err = m.DirectApply(ctx, 90, self, d.ConfigPath)
	case "confirm":
		st, err = m.DirectConfirm(ctx)
	case "revert":
		st, err = m.DirectRevert(ctx)
	default:
		return st, model.Errorf(model.KindInvalid, "unknown action %q", action)
	}
	if err != nil {
		return st, model.Errorf(model.KindInvalid, "%v", err)
	}
	return st, nil
}

func (d *Direct) GatewayApply(ctx context.Context, a GatewayApplyArgs) (GatewayState, error) {
	m := d.gatewayMgr()
	s := a.Service
	if !gateway.ValidID(s.ID) {
		return GatewayState{}, model.Errorf(model.KindInvalid, "invalid service id")
	}
	st, err := m.Store.Load()
	if err != nil {
		return GatewayState{}, err
	}
	old, exists := st.Services[s.ID]
	switch {
	case s.Kind == "app" && !exists:
		// the catalogue moves the app behind nginx (same as: nasportal gateway apply <id>); the settings follow below
		if err := d.GatewayApplyApp(ctx, s.ID, nil); err != nil {
			return GatewayState{}, err
		}
		if st, err = m.Store.Load(); err != nil {
			return GatewayState{}, err
		}
		if old, exists = st.Services[s.ID]; !exists {
			return GatewayState{}, model.Errorf(model.KindInvalid, "the app is not behind the gateway")
		}
		s.Kind, s.Target, s.Scheme, s.Port, s.Name, s.Enabled = old.Kind, old.Target, old.Scheme, old.Port, old.Name, true
	case exists && old.Kind == "app":
		// what only the catalogue knows stays as it is
		s.Kind, s.Target, s.Scheme, s.Port, s.Name = old.Kind, old.Target, old.Scheme, old.Port, old.Name
		s.Enabled = true
		if s.Mode == "host" {
			return GatewayState{}, model.Errorf(model.KindInvalid, "host mode for catalogue apps is not built (the app's own address would have to change)")
		}
	case exists && old.Kind == "site":
		// websites: the hosting app owns target, names and mode; only limits and networks can change here
		s.Kind, s.Target, s.Scheme, s.Mode, s.Port, s.Name, s.Host, s.Aliases, s.Certificate = old.Kind, old.Target, old.Scheme, old.Mode, old.Port, old.Name, old.Host, old.Aliases, "auto"
		s.Enabled = true
	case s.Kind == "site":
		return GatewayState{}, model.Errorf(model.KindInvalid, "websites are created in the Websites app")
	case s.Kind == "app":
		return GatewayState{}, model.Errorf(model.KindInvalid, "invalid kind")
	}
	if s.Scheme == "" {
		s.Scheme = "http"
	}
	if s.Certificate == "" {
		s.Certificate = "auto"
	}
	if s.Mode == "" {
		s.Mode = "port"
	}
	s.PortalPort = portOf(d.cfg.Server.HTTPS)
	if s.LocksOutHome() && !a.ConfirmLockout {
		return GatewayState{}, model.Errorf(model.KindInvalid, "these networks do not include the home network; confirm_lockout is needed")
	}
	if err := m.Apply(ctx, s); err != nil {
		if strings.Contains(err.Error(), gateway.ErrNoCertificate.Error()) {
			return GatewayState{}, model.Errorf(model.KindUnavailable, "%v", err)
		}
		return GatewayState{}, model.Errorf(model.KindInvalid, "%v", err)
	}
	return d.gatewayState(ctx)
}

func (d *Direct) GatewayRemove(ctx context.Context, id string) (GatewayState, error) {
	m := d.gatewayMgr()
	st, err := m.Store.Load()
	if err != nil {
		return GatewayState{}, err
	}
	if s, ok := st.Services[id]; ok && s.Kind == "site" {
		return GatewayState{}, model.Errorf(model.KindInvalid, "websites are managed in the Websites app: remove the domains there")
	}
	if s, ok := st.Services[id]; ok && s.Kind == "app" {
		m := d.catalogMgr()
		if err := m.GatewayDisable(ctx, id, nil); err != nil {
			return GatewayState{}, err
		}
		_, _ = m.PostRun(ctx, id, catalog.PostRunOpts{}, nil)
		return d.gatewayState(ctx)
	}
	if err := m.Remove(ctx, id); err != nil {
		return GatewayState{}, model.Errorf(model.KindInvalid, "%v", err)
	}
	return d.gatewayState(ctx)
}

func (d *Direct) GatewayPreview(_ context.Context, s gateway.Service) (string, error) {
	if s.Certificate == "" {
		s.Certificate = "auto"
	}
	if s.Scheme == "" {
		s.Scheme = "http"
	}
	s.PortalPort = portOf(d.cfg.Server.HTTPS)
	txt, err := d.gatewayMgr().Preview(s)
	if err != nil {
		return "", model.Errorf(model.KindInvalid, "%v", err)
	}
	return txt, nil
}

func (d *Direct) GatewayTest(ctx context.Context, id string) ([]gateway.Check, error) {
	return d.gatewayMgr().Test(ctx, id)
}

func (d *Direct) GatewayDefaults(ctx context.Context, def gateway.Defaults) (GatewayState, error) {
	if def.RateLimit < 1 || def.RateLimit > 10000 || def.MaxConns < 1 || def.MaxConns > 10000 || def.TimeoutSec < 5 || def.TimeoutSec > 86400 {
		return GatewayState{}, model.Errorf(model.KindInvalid, "limits out of range")
	}
	if def.MaxUpload == "" {
		def.MaxUpload = "512m"
	}
	if err := (gateway.Service{Kind: "url", ID: "x", Target: "a:1", Scheme: "http", Port: 1, Certificate: "/x.pem", MaxUpload: def.MaxUpload, Networks: def.Networks}).Validate(); err != nil {
		return GatewayState{}, model.Errorf(model.KindInvalid, "%v", err)
	}
	m := d.gatewayMgr()
	if err := m.Store.Update(func(s *gateway.State) error { s.Defaults = def; return nil }); err != nil {
		return GatewayState{}, err
	}
	return d.gatewayState(ctx)
}

// katalogGateway connects the catalogue manager to the gateway.
type catalogGateway struct{ d *Direct }

func (k catalogGateway) Available() (bool, string) {
	a := k.d.gatewayMgr().Available()
	return a.OK, a.Reason
}
func (k catalogGateway) Host() string { return k.d.gatewayHost() }

// Apply keeps what the operator chose (networks, limits) and updates the
// target; a new app gets the defaults (home network only).
func (k catalogGateway) Apply(ctx context.Context, a catalog.GatewayApp) error {
	m := k.d.gatewayMgr()
	st, err := m.Store.Load()
	if err != nil {
		return err
	}
	s, ok := st.Services[a.ID]
	if !ok {
		s = gateway.Service{Kind: "app", ID: a.ID, Mode: "port", Certificate: "auto", Networks: st.Defaults.Networks}
	}
	s.Kind, s.Name, s.Target, s.Scheme, s.Port, s.Host, s.Enabled = "app", a.Name, a.Target, a.Scheme, a.Port, k.d.gatewayHost(), true
	s.Mode = "port"
	s.PortalPort = portOf(k.d.cfg.Server.HTTPS)
	return m.Apply(ctx, s)
}
func (k catalogGateway) Remove(ctx context.Context, id string) error {
	return k.d.gatewayMgr().Remove(ctx, id)
}

// GatewayApplyApp is the command line side: nasportal gateway apply <id>.
func (d *Direct) GatewayApplyApp(ctx context.Context, id string, emit func(string)) error {
	m := d.catalogMgr()
	if err := m.GatewayApply(ctx, id, emit); err != nil {
		return err
	}
	// the addresses changed: sign-in service entries and settings follow
	_, _ = m.PostRun(ctx, id, catalog.PostRunOpts{}, emit)
	return nil
}

// GatewayManager returns the manager (command line).
func (d *Direct) GatewayManager() *gateway.Manager { return d.gatewayMgr() }
