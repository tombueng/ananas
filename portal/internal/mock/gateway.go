package mock

import (
	"context"
	"sort"
	"sync"
	"time"

	"nasportal/internal/gateway"
	"nasportal/internal/model"
	"nasportal/internal/origin"
	"nasportal/internal/priv"
)

// Gateway demo: services in memory, a fake certificate, nothing is written.
type gwDemo struct {
	mu       sync.Mutex
	defaults gateway.Defaults
	services map[string]gateway.Service
	direct   gateway.DirectStatus // demo: rules are only rendered, never loaded
	loaded   bool
}

const demoCert = "/etc/letsencrypt/live/nas.example.org/fullchain.pem"

func (s *Source) gw() *gwDemo {
	s.gwOnce.Do(func() {
		s.gwData = &gwDemo{defaults: gateway.FallbackDefaults(), services: map[string]gateway.Service{
			"vm-homeassistant": {Kind: "vm", ID: "vm-homeassistant", Name: "Home Assistant", Target: "192.168.1.147:8123", Scheme: "http",
				Mode: "port", Port: 8124, Host: "nas.example.org", Certificate: demoCert, Networks: gateway.DefaultNetworks(), Enabled: true},
		}}
	})
	return s.gwData
}

func (s *Source) GatewayState(context.Context) (priv.GatewayState, error) {
	g := s.gw()
	g.mu.Lock()
	defer g.mu.Unlock()
	nets, _ := origin.Parse(nil, nil)
	ci := gateway.CertInfo{Path: demoCert, Names: []string{"nas.example.org", "*.nas.example.org"}, NotAfter: time.Now().Add(58 * 24 * time.Hour), Valid: true}
	st := priv.GatewayState{Availability: gateway.Availability{Nginx: true, Certificates: 1, OK: true}, Host: "nas.example.org",
		Defaults: g.defaults, Services: []priv.GatewayService{}, Certificates: []gateway.CertInfo{ci},
		LAN: nets.Prefixes(origin.LAN), Tunnel: nets.Prefixes(origin.Tunnel)}
	var ids []string
	for id := range g.services {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		v := g.services[id]
		gs := priv.GatewayService{Service: v, Active: v.Enabled, Cert: &ci, PageState: "running"}
		gs.URL = "https://{host}:" + itoa(v.Port) + "/"
		st.Services = append(st.Services, gs)
	}
	return st, nil
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}

func (s *Source) GatewayApply(ctx context.Context, a priv.GatewayApplyArgs) (priv.GatewayState, error) {
	v := a.Service
	if !gateway.ValidID(v.ID) {
		return priv.GatewayState{}, model.Errorf(model.KindInvalid, "invalid service id")
	}
	if v.Certificate == "" || v.Certificate == "auto" {
		v.Certificate = demoCert
	}
	if v.Scheme == "" {
		v.Scheme = "http"
	}
	if err := v.Validate(); err != nil {
		return priv.GatewayState{}, model.Errorf(model.KindInvalid, "%v", err)
	}
	if v.LocksOutHome() && !a.ConfirmLockout {
		return priv.GatewayState{}, model.Errorf(model.KindInvalid, "these networks do not include the home network; confirm_lockout is needed")
	}
	g := s.gw()
	g.mu.Lock()
	g.services[v.ID] = v
	g.mu.Unlock()
	return s.GatewayState(ctx)
}

func (s *Source) GatewayRemove(ctx context.Context, id string) (priv.GatewayState, error) {
	g := s.gw()
	g.mu.Lock()
	delete(g.services, id)
	g.mu.Unlock()
	return s.GatewayState(ctx)
}

func (s *Source) GatewayPreview(_ context.Context, v gateway.Service) (string, error) {
	if v.Certificate == "" || v.Certificate == "auto" {
		v.Certificate = demoCert
	}
	if v.Scheme == "" {
		v.Scheme = "http"
	}
	nets, _ := origin.Parse(nil, nil)
	txt, err := gateway.Render(v, s.gw().defaults, gateway.Env{Nets: nets, ErrorDir: "/var/lib/nasportal/gateway-pages"})
	if err != nil {
		return "", model.Errorf(model.KindInvalid, "%v", err)
	}
	return txt, nil
}

func (s *Source) GatewayTest(context.Context, string) ([]gateway.Check, error) {
	return []gateway.Check{{Name: "config", OK: true, Text: "ananas-gw-demo.conf"}, {Name: "target", OK: true, Text: "reachable (demo)"},
		{Name: "https", OK: true, Text: "port 8124"}, {Name: "certificate", OK: true, Text: "valid until in 58 days"}, {Name: "request", OK: true, Text: "HTTP 200"}}, nil
}

func (s *Source) GatewayDefaults(ctx context.Context, d gateway.Defaults) (priv.GatewayState, error) {
	g := s.gw()
	g.mu.Lock()
	g.defaults = d
	g.mu.Unlock()
	return s.GatewayState(ctx)
}

// GatewayVMTargets: demo VMs with a guessed address and web interface.
func (s *Source) GatewayVMTargets(context.Context) ([]gateway.VMTarget, error) {
	g := s.gw()
	g.mu.Lock()
	_, have := g.services["vm-homeassistant"]
	g.mu.Unlock()
	return []gateway.VMTarget{
		{Name: "homeassistant", ID: "vm-homeassistant", State: "running", Addresses: []string{"192.168.1.147"}, InGateway: have,
			Suggestions: []gateway.Suggestion{{Target: "192.168.1.147:8123", Scheme: "http", Open: true}}},
		{Name: "debian-test", ID: "vm-debian-test", State: "running", Addresses: []string{"192.168.1.160"},
			Suggestions: []gateway.Suggestion{{Target: "192.168.1.160:80", Scheme: "http", Open: true}, {Target: "192.168.1.160:443", Scheme: "https", Open: true}}},
		{Name: "windows11", ID: "vm-windows11", State: "shut off", Addresses: []string{}, Suggestions: []gateway.Suggestion{}},
	}, nil
}

// GatewayImport: demo proposals for existing nginx sites.
func (s *Source) GatewayImport(context.Context) ([]gateway.ImportCandidate, error) {
	mk := func(file, id, name, kind, target string, port int, ssl bool, notes ...string) gateway.ImportCandidate {
		c := gateway.ImportCandidate{File: file, Listen: []int{port}, SSL: ssl, ServerNames: []string{"nas.example.org"}, ProxyPass: "http://" + target,
			Importable: true, Notes: notes, Conflict: "port " + itoa(port) + " is served by " + file + "; turn that site off first or choose another port", SuggestedPort: port + 1,
			Service: gateway.Service{Kind: kind, ID: id, Name: name, Target: target, Scheme: "http", Mode: "port", Port: port, Host: "nas.example.org",
				Certificate: demoCert, Networks: gateway.DefaultNetworks(), Enabled: true}}
		return c
	}
	g := s.gw()
	g.mu.Lock()
	defer g.mu.Unlock()
	out := []gateway.ImportCandidate{
		mk("paperless.conf", "paperless", "Paperless", "url", "127.0.0.1:8000", 8778, true),
		mk("ha-window.conf", "vm-homeassistant", "Homeassistant", "vm", "192.168.1.147:8123", 8124, true),
		mk("arcane.conf", "arcane", "Arcane", "url", "127.0.0.1:3552", 8777, false, "served as plain HTTP today; behind the gateway the same port speaks HTTPS (bookmarks and apps must change)"),
		{File: "cockpit.conf", Listen: []int{9091}, SSL: true, ServerNames: []string{}, ProxyPass: "https://127.0.0.1:9090/machines",
			Notes: []string{`proxy_pass "https://127.0.0.1:9090/machines" has a path prefix, which the gateway does not rewrite`}},
	}
	for i, c := range out {
		for _, sv := range g.services {
			if sv.Target == c.Service.Target && c.Importable {
				out[i].Already, out[i].Conflict, out[i].SuggestedPort = true, "", 0
			}
		}
	}
	return out, nil
}

// GatewayDirect: the rules are rendered from the demo services; nothing is loaded anywhere.
func (s *Source) GatewayDirect(_ context.Context, action string) (gateway.DirectStatus, error) {
	g := s.gw()
	g.mu.Lock()
	defer g.mu.Unlock()
	var svcs []gateway.Service
	for _, v := range g.services {
		svcs = append(svcs, v)
	}
	rules, err := gateway.DirectBlockRules(svcs, gateway.DirectParams{Allow: []string{"192.168.1.52"}})
	if err != nil {
		return gateway.DirectStatus{}, model.Errorf(model.KindInvalid, "%v", err)
	}
	st := gateway.DirectStatus{Rules: rules, Blocked: []string{}}
	for _, v := range svcs {
		if v.BlockDirect && v.Enabled {
			st.Blocked = append(st.Blocked, v.ID+" "+v.Target)
		}
	}
	switch action {
	case "preview":
	case "apply":
		if g.direct.Pending {
			return gateway.DirectStatus{}, model.Errorf(model.KindInvalid, "a change is waiting for confirmation; confirm or revert it first")
		}
		g.direct.Pending, g.direct.Deadline = len(st.Blocked) > 0, time.Now().Add(90*time.Second)
		if len(st.Blocked) == 0 {
			g.loaded = false
		}
	case "confirm":
		if !g.direct.Pending {
			return gateway.DirectStatus{}, model.Errorf(model.KindInvalid, "nothing is waiting for confirmation")
		}
		g.direct.Pending, g.loaded = false, true
	case "revert":
		g.direct.Pending, g.loaded = false, false
	default:
		return gateway.DirectStatus{}, model.Errorf(model.KindInvalid, "unknown action %q", action)
	}
	st.Pending, st.Deadline, st.Loaded = g.direct.Pending, g.direct.Deadline, g.loaded
	return st, nil
}

var _ priv.GatewayBackend = (*Source)(nil)
