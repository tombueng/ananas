package priv

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"nasportal/internal/config"
	"nasportal/internal/guard"
	"nasportal/internal/model"
)

// guardFake records every program call; nothing real runs.
type guardFake struct {
	mu    sync.Mutex
	calls []string
	files map[string]bool
}

func (g *guardFake) run(_ context.Context, _ string, name string, args ...string) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls = append(g.calls, name+" "+strings.Join(args, " "))
	if name == "nft" && len(args) > 0 && args[0] == "list" {
		return "", errors.New("no such table")
	}
	return "", nil
}

func (g *guardFake) has(sub string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, c := range g.calls {
		if strings.Contains(c, sub) {
			return true
		}
	}
	return false
}

func guardDirect(t *testing.T) (*Direct, *guardFake) {
	cfg := config.Defaults()
	cfg.Helper.StateDir = t.TempDir()
	cfg.Guard.StatusFile = ""
	cfg.Networks.LAN = []string{"192.168.1.0/24"}
	cfg.Networks.Tunnel = []string{"10.213.218.0/24"}
	f := &guardFake{}
	return &Direct{cfg: cfg, run: f.run, ConfigPath: "/etc/nasportal/config.toml"}, f
}

func TestGuardDirectWholeWay(t *testing.T) {
	d, f := guardDirect(t)
	ctx := context.Background()
	// off: reports and manual bans do nothing / are refused, no nft call at all
	if err := d.GuardReport(ctx, "login", "203.0.113.9", "x"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.GuardBan(ctx, "203.0.113.9", 10, ""); err == nil {
		t.Error("ban while off")
	}
	if f.has("add element") {
		t.Fatal("nothing may be banned while the guard is off")
	}
	if _, err := d.GuardAction(ctx, "apply"); err != nil {
		t.Fatal(err)
	}
	if !f.has("nft -c -f") || !f.has("systemd-run --unit=nasportal-guard-rollback --on-active=90") || !f.has("guard revert --config /etc/nasportal/config.toml") {
		t.Errorf("calls: %v", f.calls)
	}
	if _, err := d.GuardAction(ctx, "confirm"); err != nil {
		t.Fatal(err)
	}
	// never_ban: the configured networks, also written IPv4-mapped
	for _, ip := range []string{"192.168.1.20", "::ffff:192.168.1.20", "10.213.218.2", "::ffff:10.213.218.2", "127.0.0.1"} {
		if _, err := d.GuardBan(ctx, ip, 10, ""); err == nil {
			t.Errorf("ban of %s accepted", ip)
		}
		for i := 0; i < 5; i++ {
			_ = d.GuardReport(ctx, "login", ip, "")
		}
	}
	if f.has("add element") {
		t.Errorf("protected source reached nft: %v", f.calls)
	}
	for i := 0; i < 3; i++ {
		if err := d.GuardReport(ctx, "login", "203.0.113.9", "login lockout"); err != nil {
			t.Fatal(err)
		}
	}
	if !f.has("nft add element inet ananas_guard ban4 { 203.0.113.9 timeout 3600s }") {
		t.Errorf("calls: %v", f.calls)
	}
	// validation of the arguments
	for _, bad := range []string{"1.2.3.4; reboot", "$(id)", "1.2.3.4 -j DROP", ""} {
		if _, err := d.GuardBan(ctx, bad, 10, ""); model.KindOf(err) != model.KindInvalid {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if err := d.GuardReport(ctx, "nginx", "203.0.113.9", ""); model.KindOf(err) != model.KindInvalid {
		t.Errorf("unknown source: %v", err)
	}
	if _, err := d.GuardAction(ctx, "flush"); model.KindOf(err) != model.KindInvalid {
		t.Errorf("unknown action: %v", err)
	}
	st, err := d.GuardStatus(ctx)
	if err != nil || len(st.Bans) != 1 || len(st.NeverBan) == 0 {
		t.Fatalf("%+v %v", st, err)
	}
	if _, err := d.GuardAction(ctx, "off"); err != nil {
		t.Fatal(err)
	}
	if !f.has("nft -f ") {
		t.Error(f.calls)
	}
}

func TestGuardOpsRegistered(t *testing.T) {
	for _, op := range []string{"guard.status", "guard.settings", "guard.action", "guard.ban", "guard.unban", "guard.report"} {
		if _, ok := adminOps[op]; !ok {
			t.Errorf("%s not registered", op)
		}
	}
	for _, op := range []string{"guard.settings", "guard.action", "guard.ban", "guard.unban"} {
		if !adminOps[op].mutating {
			t.Errorf("%s must be audited", op)
		}
	}
	var _ guard.Settings
}
