package gateway

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func vmSvc() Service {
	return Service{Kind: "vm", ID: "vm-homeassistant", Name: "HA", Target: "192.168.1.147:8123", Scheme: "http", Mode: "port", Port: 8124,
		Certificate: "/c/fullchain.pem", Networks: DefaultNetworks(), Enabled: true, BlockDirect: true}
}

func TestDirectBlockRules(t *testing.T) {
	p := DirectParams{Allow: []string{"192.168.1.52", "2001:db8::52", "10.0.0.0/8"}}
	got, err := DirectBlockRules([]Service{vmSvc()}, p)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"table inet gw_vm\ndelete table inet gw_vm\n", "table inet gw_vm {", "hook forward priority filter; policy accept;",
		`ip daddr 192.168.1.147 tcp dport { 8123 } ip saddr != { 10.0.0.0/8, 192.168.1.52 } drop comment "gw vm-homeassistant"`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "2001:db8") {
		t.Error("IPv6 source in an IPv4 rule")
	}
	// extra ports, IPv6 target, bridge family
	v := vmSvc()
	v.ID, v.Target, v.BlockPorts = "vm-x", "[2001:db8::147]:8080", []int{443, 8080}
	got, err = DirectBlockRules([]Service{v}, DirectParams{Family: "bridge", Table: "gw_b", Allow: p.Allow})
	if err != nil || !strings.Contains(got, `ip6 daddr 2001:db8::147 tcp dport { 443, 8080 } ip6 saddr != { 2001:db8::52 } drop`) || !strings.Contains(got, "table bridge gw_b {") {
		t.Fatalf("%v\n%s", err, got)
	}
	// default off, disabled, nothing selected: only the removal
	off := vmSvc()
	off.BlockDirect = false
	dis := vmSvc()
	dis.Enabled = false
	got, err = DirectBlockRules([]Service{off, dis}, p)
	if err != nil || strings.Contains(got, "chain") || !strings.Contains(got, "delete table inet gw_vm") {
		t.Fatalf("%v\n%s", err, got)
	}
}

func TestDirectBlockRefusals(t *testing.T) {
	for name, mod := range map[string]func(*Service, *DirectParams){
		"app":      func(s *Service, _ *DirectParams) { s.Kind = "app" },
		"hostname": func(s *Service, _ *DirectParams) { s.Target = "ha.local:8123" },
		"loopback": func(s *Service, _ *DirectParams) { s.Target = "127.0.0.1:8123" },
		"port":     func(s *Service, _ *DirectParams) { s.BlockPorts = []int{70000} },
		"family":   func(_ *Service, p *DirectParams) { p.Family = "ip; flush ruleset" },
		"table":    func(_ *Service, p *DirectParams) { p.Table = "x { }" },
		"allow":    func(_ *Service, p *DirectParams) { p.Allow = []string{"1.2.3.4; drop"} },
	} {
		s, p := vmSvc(), DirectParams{}
		mod(&s, &p)
		if _, err := DirectBlockRules([]Service{s}, p); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	s := vmSvc()
	s.Target = "ha.local:8123"
	if err := s.Validate(); err == nil {
		t.Error("Validate accepts a blocked hostname target")
	}
}

type fakeRun struct {
	calls []string
	fail  string
}

func (f *fakeRun) run(_ context.Context, name string, args ...string) (string, error) {
	c := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, c)
	if f.fail != "" && strings.HasPrefix(c, f.fail) {
		return "boom", errors.New("exit 1")
	}
	return "", nil
}

func TestDirectApplyConfirmRevert(t *testing.T) {
	m, cert := newMgr(t, &fakeNginx{})
	f := &fakeRun{}
	m.Run = f.run
	m.DirectFile = filepath.Join(filepath.Dir(m.Store.Path), "direct.nft")
	m.Direct = DirectParams{Allow: []string{"192.168.1.52"}}
	now := time.Now().Truncate(time.Second)
	m.Now = func() time.Time { return now }
	if err := m.Apply(context.Background(), svc(cert)); err != nil {
		t.Fatal(err)
	}
	v := vmSvc()
	v.Certificate = cert
	if err := m.Apply(context.Background(), v); err != nil {
		t.Fatal(err)
	}
	pv, err := m.DirectPreview()
	if err != nil || len(pv.Blocked) != 1 || pv.Blocked[0] != "vm-homeassistant 192.168.1.147:8123" || pv.Pending || len(f.calls) != 0 {
		t.Fatalf("%+v %v %v", pv, err, f.calls)
	}
	st, err := m.DirectApply(context.Background(), 90, "/usr/bin/nasportal", "/etc/nasportal/config.toml")
	if err != nil || !st.Pending || !st.Deadline.Equal(now.Add(90*time.Second)) {
		t.Fatalf("%+v %v", st, err)
	}
	// order: check, arm the timer, load
	want := []string{"nft -c -f " + m.DirectFile, "systemd-run --unit=nasportal-gw-direct-rollback --on-active=90", "nft -f " + m.DirectFile}
	if len(f.calls) != 3 {
		t.Fatalf("%v", f.calls)
	}
	for i, w := range want {
		if !strings.HasPrefix(f.calls[i], w) {
			t.Errorf("call %d = %q, want prefix %q", i, f.calls[i], w)
		}
	}
	if !strings.Contains(f.calls[1], "gateway direct-block revert --config /etc/nasportal/config.toml") {
		t.Errorf("timer command %q", f.calls[1])
	}
	if _, err := m.DirectApply(context.Background(), 90, "x", ""); err == nil {
		t.Error("second apply while pending")
	}
	f.calls = nil
	if st, err := m.DirectConfirm(context.Background()); err != nil || st.Pending || !st.Loaded {
		t.Fatalf("%+v %v", st, err)
	}
	if f.calls[0] != "systemctl stop nasportal-gw-direct-rollback.timer" {
		t.Fatalf("%v", f.calls)
	}
	// switching the service off and applying: table removed, no timer
	v.BlockDirect = false
	if err := m.Apply(context.Background(), v); err != nil {
		t.Fatal(err)
	}
	f.calls = nil
	st, err = m.DirectApply(context.Background(), 90, "/usr/bin/nasportal", "")
	if err != nil || st.Pending || st.Loaded || len(f.calls) != 1 || !strings.HasPrefix(f.calls[0], "nft -f ") {
		t.Fatalf("%+v %v %v", st, err, f.calls)
	}
	// a rejected rule set is never loaded and arms nothing
	v.BlockDirect = true
	_ = m.Apply(context.Background(), v)
	f.calls, f.fail = nil, "nft -c"
	if _, err := m.DirectApply(context.Background(), 90, "/usr/bin/nasportal", ""); err == nil || len(f.calls) != 1 {
		t.Fatalf("%v %v", err, f.calls)
	}
	// timer cannot be armed: nothing loaded
	f.calls, f.fail = nil, "systemd-run"
	if _, err := m.DirectApply(context.Background(), 90, "/usr/bin/nasportal", ""); err == nil {
		t.Fatal("expected failure")
	}
	for _, c := range f.calls {
		if strings.HasPrefix(c, "nft -f") {
			t.Fatal("loaded without a fall-back timer")
		}
	}
	// revert with nothing confirmed removes the table
	f.calls, f.fail = nil, ""
	if _, err := m.DirectRevert(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(m.DirectFile); err == nil {
		t.Error("rules file stays")
	}
}
