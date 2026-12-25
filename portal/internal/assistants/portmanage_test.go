package assistants

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"nasportal/internal/config"
)

const nas = "192.168.1.52"

var t0 = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

type pfEnv struct {
	m  *PortManager
	rt *MemRouter
	at time.Time
}

func newEnv(t *testing.T, fs ...config.PortForward) *pfEnv {
	t.Helper()
	e := &pfEnv{at: t0}
	e.rt = &MemRouter{WAN4: "87.182.225.31", WAN6: "2a02:810d::1", Now: func() time.Time { return e.at }}
	e.m = &PortManager{
		Cfg:       config.PortForwards{Enabled: true, Interval: 60, Forwards: fs, DDNSName: "home.example.org"},
		StatePath: filepath.Join(t.TempDir(), "pf.json"),
		Gateway:   "192.168.1.1",
		Resolver:  FakeResolver{"home.example.org": {"87.182.225.31"}},
		Open:      func() (Router, error) { return e.rt, nil },
		OwnIP:     func() string { return nas },
		Now:       func() time.Time { return e.at },
	}
	return e
}

func fwd(name, proto string, port int) config.PortForward {
	return config.PortForward{Name: name, Protocol: proto, External: port, Internal: port, Lease: 900}
}

func (e *pfEnv) put(proto string, port int, target string, lease int) {
	e.rt.Put(Share{External: port, Protocol: proto, Intern: port, Target: target, Active: true, Description: "x"}, lease)
}

func state(o ManagedOverview, name string) Managed {
	for _, f := range o.Forwards {
		if f.Name == name {
			return f
		}
	}
	return Managed{}
}

func TestOverviewStates(t *testing.T) {
	yes, no := true, false
	_ = yes
	until := fwd("old", "TCP", 6281)
	until.Until = "2026-11-30"
	off := fwd("off", "TCP", 2283)
	off.Enabled = &no
	e := newEnv(t, fwd("tunnel", "UDP", 51820), fwd("missing", "TCP", 8000), fwd("other", "TCP", 443), until, off)
	e.put("UDP", 51820, nas, 2700)
	e.put("TCP", 443, "192.168.1.48", 0) // another device
	e.put("TCP", 6281, nas, 0)           // should be gone
	e.put("TCP", 3478, "192.168.1.61", 0)
	o := e.m.Overview(context.Background())
	want := map[string]string{"tunnel": FwOK, "missing": FwMissing, "other": FwForeign, "old": FwExpired, "off": FwOff}
	for n, s := range want {
		if got := state(o, n).State; got != s {
			t.Errorf("%s: %s, want %s", n, got, s)
		}
	}
	if o.Problems != 3 { // missing, foreign, expired and still there
		t.Errorf("problems %d", o.Problems)
	}
	if len(o.Foreign) != 1 || o.Foreign[0].External != 3478 {
		t.Errorf("foreign %+v", o.Foreign)
	}
	if state(o, "other").Other != "192.168.1.48:443" {
		t.Errorf("other %+v", state(o, "other"))
	}
	if o.DDNS.Verdict != DDNSOK || o.ExternalIP != "87.182.225.31" || o.ExternalIP6 != "2a02:810d::1" {
		t.Errorf("wan/ddns %+v", o)
	}
	if w := e.rt.Writes(); len(w) != 0 {
		t.Errorf("overview wrote to the router: %v", w)
	}
}

func TestOverviewRouterDown(t *testing.T) {
	e := newEnv(t, fwd("tunnel", "UDP", 51820))
	e.rt.Down = true
	o := e.m.Overview(context.Background())
	if o.Reachable || state(o, "tunnel").State != FwUnknown || o.DDNS.Verdict != DDNSNoRouter {
		t.Errorf("%+v", o)
	}
	e.m.Open = func() (Router, error) { return nil, errors.New("no_gateway") }
	if o = e.m.Overview(context.Background()); o.Failure != "no_gateway" || o.Reachable {
		t.Errorf("%+v", o)
	}
}

// Existing productive forwards are never changed by looking or by the loop.
func TestProductiveForwardsUntouched(t *testing.T) {
	e := newEnv(t, fwd("tunnel", "UDP", 51820), fwd("auslosung", "TCP", 5020)) // no until, no auto_renew
	e.put("UDP", 51820, nas, 100)
	e.put("TCP", 5020, nas, 50)
	e.at = e.at.Add(2 * time.Hour) // leases ran out in between
	for i := 0; i < 3; i++ {
		e.m.Overview(context.Background())
		e.m.Maintain(context.Background())
	}
	if w := e.rt.Writes(); len(w) != 0 {
		t.Fatalf("router was written to: %v", w)
	}
}

func TestSwitchOnOffAndForeignProtection(t *testing.T) {
	e := newEnv(t, fwd("auslosung", "TCP", 5020), fwd("other", "TCP", 443))
	ctx := context.Background()
	on, off := true, false
	e.put("TCP", 443, "192.168.1.48", 0)

	o, err := e.m.Switch(ctx, SwitchRequest{Name: "auslosung", On: &on})
	if err != nil || state(o, "auslosung").State != FwOK {
		t.Fatalf("on: %v %+v", err, o)
	}
	if w := e.rt.Writes(); len(w) != 1 || w[0] != "add TCP/5020" {
		t.Fatalf("writes %v", w)
	}
	o, err = e.m.Switch(ctx, SwitchRequest{Name: "auslosung", On: &off})
	if err != nil || state(o, "auslosung").State != FwOff || state(o, "auslosung").Present {
		t.Fatalf("off: %v %+v", err, o)
	}
	// the switch survives a restart
	m2 := &PortManager{Cfg: e.m.Cfg, StatePath: e.m.StatePath, Open: e.m.Open, OwnIP: e.m.OwnIP, Now: e.m.Now}
	if s := state(m2.Overview(ctx), "auslosung"); s.State != FwOff || s.Switch {
		t.Errorf("reload %+v", s)
	}
	// foreign entry: neither created over nor deleted
	if _, err = e.m.Switch(ctx, SwitchRequest{Name: "other", On: &on}); !errors.Is(err, ErrConflict) {
		t.Errorf("conflict: %v", err)
	}
	if _, err = e.m.Switch(ctx, SwitchRequest{Name: "other", On: &off}); err != nil {
		t.Errorf("off foreign: %v", err)
	}
	if sh, _ := e.rt.Shares(ctx); len(sh) != 1 || sh[0].External != 443 {
		t.Errorf("foreign entry changed: %+v", sh)
	}
	// unknown name, disabled manager, router down leaves the switch alone
	if _, err = e.m.Switch(ctx, SwitchRequest{Name: "nope", On: &on}); !errors.Is(err, ErrUnknown) {
		t.Error(err)
	}
	e.rt.Down = true
	if _, err = e.m.Switch(ctx, SwitchRequest{Name: "auslosung", On: &on}); err == nil {
		t.Error("no error with router down")
	}
	e.rt.Down = false
	if s := state(e.m.Overview(ctx), "auslosung"); s.Switch {
		t.Error("switch changed although the router failed")
	}
	e.m.Cfg.Enabled = false
	if _, err = e.m.Switch(ctx, SwitchRequest{Name: "auslosung", On: &on}); !errors.Is(err, ErrDisabled) {
		t.Error(err)
	}
}

func TestUntilEndsForward(t *testing.T) {
	f := fwd("auslosung", "TCP", 5020)
	f.Until = "2026-12-25"
	f.Lease = 0
	e := newEnv(t, f)
	ctx := context.Background()
	on := true
	o, err := e.m.Switch(ctx, SwitchRequest{Name: "auslosung", On: &on})
	if err != nil || state(o, "auslosung").State != FwOK {
		t.Fatal(err, o)
	}
	// the lease never outlives the end date: 23 days minus the 12 hours of today
	sh, _ := e.rt.Shares(ctx)
	if want := int(time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC).Sub(t0).Seconds()); sh[0].RemainingTime != want {
		t.Errorf("lease %d, want %d", sh[0].RemainingTime, want)
	}
	// the whole 25th still counts
	e.at = time.Date(2026, 12, 25, 23, 0, 0, 0, time.UTC)
	if s := state(e.m.Overview(ctx), "auslosung"); s.State != FwOK {
		t.Errorf("25th: %+v", s)
	}
	e.at = time.Date(2026, 12, 26, 0, 0, 1, 0, time.UTC)
	e.put("TCP", 5020, nas, 0) // an external timer keeps it alive
	if s := state(e.m.Overview(ctx), "auslosung"); s.State != FwExpired || !s.Problem || !s.Present {
		t.Errorf("26th before the loop: %+v", s)
	}
	o = e.m.Maintain(ctx)
	if s := state(o, "auslosung"); s.State != FwExpired || s.Present || s.Problem {
		t.Errorf("26th after the loop: %+v", s)
	}
	if _, err := e.m.Switch(ctx, SwitchRequest{Name: "auslosung", On: &on}); !errors.Is(err, ErrExpired) {
		t.Errorf("on after end: %v", err)
	}
	if _, err := e.m.Renew(ctx, "auslosung"); !errors.Is(err, ErrExpired) {
		t.Errorf("renew after end: %v", err)
	}
	// extend: remove the end date
	none := ""
	if o, err = e.m.Switch(ctx, SwitchRequest{Name: "auslosung", Until: &none}); err != nil || state(o, "auslosung").State != FwMissing {
		t.Errorf("until removed: %v %+v", err, state(o, "auslosung"))
	}
	bad := "25.12.2026"
	if _, err = e.m.Switch(ctx, SwitchRequest{Name: "auslosung", Until: &bad}); !errors.Is(err, ErrBadUntil) {
		t.Error(err)
	}
}

func TestRenewAndAutoRenew(t *testing.T) {
	f := fwd("tunnel", "UDP", 51820)
	f.Lease = 3600
	f.AutoRenew = true
	plain := fwd("plain", "TCP", 8000)
	e := newEnv(t, f, plain)
	ctx := context.Background()
	// missing: the loop creates the one with auto_renew, not the other one
	e.m.Maintain(ctx)
	if w := e.rt.Writes(); len(w) != 1 || w[0] != "add UDP/51820" {
		t.Fatalf("writes %v", w)
	}
	// still plenty of lease left: nothing
	e.at = e.at.Add(10 * time.Minute)
	e.m.Maintain(ctx)
	if len(e.rt.Writes()) != 1 {
		t.Fatalf("renewed too early: %v", e.rt.Writes())
	}
	// below a third of the lease: renew
	e.at = e.at.Add(40 * time.Minute)
	e.m.Maintain(ctx)
	if len(e.rt.Writes()) != 2 {
		t.Fatalf("not renewed: %v", e.rt.Writes())
	}
	// manual renew of the other one
	o, err := e.m.Renew(ctx, "plain")
	if err != nil || state(o, "plain").State != FwOK {
		t.Fatal(err, o)
	}
	off := false
	e.m.Switch(ctx, SwitchRequest{Name: "plain", On: &off})
	if _, err := e.m.Renew(ctx, "plain"); !errors.Is(err, ErrNotWanted) {
		t.Error(err)
	}
	if _, err := e.m.Renew(ctx, "nope"); !errors.Is(err, ErrUnknown) {
		t.Error(err)
	}
	e.put("TCP", 8000, "192.168.1.99", 0)
	on := true
	e.m.Switch(ctx, SwitchRequest{Name: "plain", On: &off})
	if _, err := e.m.Renew(ctx, "plain"); !errors.Is(err, ErrNotWanted) {
		t.Error(err)
	}
	e.m.switches["plain"] = switchState{On: &on}
	if _, err := e.m.Renew(ctx, "plain"); !errors.Is(err, ErrConflict) {
		t.Errorf("renew over foreign: %v", err)
	}
}

func TestPulseFile(t *testing.T) {
	e := newEnv(t, fwd("tunnel", "UDP", 51820), fwd("auslosung", "TCP", 5020))
	e.put("UDP", 51820, nas, 2000)
	p := ForwardsPulse(e.m.Overview(context.Background()))
	path := filepath.Join(t.TempDir(), "run", "portforwards.json")
	if err := WritePulse(path, p); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(path)
	if st.Mode().Perm() != 0o644 {
		t.Errorf("mode %v", st.Mode())
	}
	data, _ := os.ReadFile(path)
	var got map[string]any
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	fs := got["forwards"].([]any)
	if got["problem"] != true || got["problems"].(float64) != 1 || got["available"] != true || len(fs) != 2 ||
		fs[1].(map[string]any)["state"] != "missing" || got["ddns"].(map[string]any)["verdict"] != "ok" {
		t.Errorf("%s", data)
	}
	if err := WritePulse("", p); err != nil {
		t.Error(err)
	}
}

func TestDDNS(t *testing.T) {
	ctx := context.Background()
	r := FakeResolver{"home.example.org": {"87.182.225.31", "2a02:810d::1"}, "old.example.org": {"1.2.3.4"}, "v6.example.org": {"2a02:810d::1"}}
	cases := []struct {
		name, v4, v6 string
		ok           bool
		verdict, v4s string
		hint         string
	}{
		{"home.example.org", "87.182.225.31", "2a02:810d::1", true, DDNSOK, "match", "ok"},
		{"old.example.org", "87.182.225.31", "", true, DDNSMismatch, "mismatch", "ipv4_differs"},
		{"v6.example.org", "87.182.225.31", "2a02:810d::1", true, DDNSMismatch, "none", "only_ipv6"},
		{"gone.example.org", "87.182.225.31", "", true, DDNSNotResolved, "none", "create_entry"},
		{"", "87.182.225.31", "", true, DDNSNoName, "no_wan", "set_name"},
		{"home.example.org", "100.70.1.2", "", true, DDNSNoPublicV4, "mismatch", "cgnat"},
		{"home.example.org", "0.0.0.0", "", true, DDNSNoPublicV4, "no_wan", "no_ipv4"},
		{"home.example.org", "", "", false, DDNSNoRouter, "no_wan", "router_unreachable"},
	}
	for _, c := range cases {
		d := CheckDDNS(ctx, r, c.name, c.v4, c.v6, c.ok, t0)
		if d.Verdict != c.verdict || d.V4 != c.v4s || !slices.Contains(d.Hints, c.hint) {
			t.Errorf("%+v -> %+v", c, d)
		}
	}
	d := CheckDDNS(ctx, FakeResolver{"home.example.org": {"87.182.225.31", "2a02:aaaa::1"}}, "home.example.org", "87.182.225.31", "2a02:810d::1", true, t0)
	if d.Verdict != DDNSOK || d.V6 != "mismatch" || !slices.Contains(d.Hints, "ipv6_differs") {
		t.Errorf("v6 mismatch %+v", d)
	}
	for ip, want := range map[string]bool{"87.182.225.31": true, "192.168.1.1": false, "100.64.0.1": false, "10.1.2.3": false, "2a02::1": false, "x": false} {
		if PublicIPv4(ip) != want {
			t.Errorf("PublicIPv4(%s)", ip)
		}
	}
}

// SOAP writing: what the router receives (simulated, local).
func TestIGDWrite(t *testing.T) {
	var bodies, actions []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(b))
		a := r.Header.Get("SOAPAction")
		actions = append(actions, a)
		switch {
		case strings.HasSuffix(a, "#DeletePortMapping\""):
			w.WriteHeader(500)
			io.WriteString(w, strings.Replace(fbFehler713, "713", "714", 1))
		case strings.HasSuffix(a, "#X_AVM_DE_GetExternalIPv6Address\""):
			io.WriteString(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:X_AVM_DE_GetExternalIPv6AddressResponse xmlns:u="urn:schemas-upnp-org:service:WANIPConnection:1"><NewExternalIPv6Address>2a02:810d::1</NewExternalIPv6Address></u:X_AVM_DE_GetExternalIPv6AddressResponse></s:Body></s:Envelope>`)
		default:
			io.WriteString(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:AddPortMappingResponse xmlns:u="urn:schemas-upnp-org:service:WANIPConnection:1"/></s:Body></s:Envelope>`)
		}
	}))
	defer ts.Close()
	g := IGD{Basis: ts.URL}
	ctx := context.Background()
	if err := g.AddMapping(ctx, Share{External: 5020, Protocol: "tcp", Intern: 5020, Target: nas, Description: "Auslosung <1>"}, 900); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"<NewExternalPort>5020</NewExternalPort>", "<NewProtocol>TCP</NewProtocol>", "<NewInternalClient>192.168.1.52</NewInternalClient>",
		"<NewEnabled>1</NewEnabled>", "Auslosung &lt;1&gt;", "<NewLeaseDuration>900</NewLeaseDuration>"} {
		if !strings.Contains(bodies[0], want) {
			t.Errorf("AddPortMapping lacks %s:\n%s", want, bodies[0])
		}
	}
	if err := g.DeleteMapping(ctx, "TCP", 5020); err != nil { // 714 = already gone
		t.Errorf("delete: %v", err)
	}
	if ip, err := g.ExternalIPv6(ctx); err != nil || ip != "2a02:810d::1" {
		t.Error(ip, err)
	}
	if !strings.HasSuffix(actions[0], "#AddPortMapping\"") {
		t.Error(actions)
	}
}
