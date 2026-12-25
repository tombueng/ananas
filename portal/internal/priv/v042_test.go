package priv

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"nasportal/internal/config"
	"nasportal/internal/model"
)

type cmdRec struct {
	mu    sync.Mutex
	calls []string
}

func (r *cmdRec) run(_ context.Context, _ string, name string, args ...string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, name+" "+strings.Join(args, " "))
	if name == "systemd-analyze" {
		return "Normalized form: Sun *-*-* 05:00:00\n    Next elapse: Sun 2026-11-29 05:00:00 CET\n       (in UTC): Sun 2026-11-29 04:00:00 UTC\n", nil
	}
	return "", nil
}

func TestV042Registry(t *testing.T) {
	for op, mut := range map[string]bool{"docker.images": false, "energy.list": false, "energy.check": false, "energy.create": true,
		"energy.delete": true, "net.status": false, "net.preview": false, "net.apply": true, "net.confirm": true, "net.revert": true} {
		if def, ok := adminOps[op]; !ok || def.mutating != mut {
			t.Errorf("%s: registered=%v mutating=%v", op, ok, def.mutating)
		}
	}
}

func TestNetAndEnergyThroughHelper(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Defaults()
	cfg.Admin.JobsDir = filepath.Join(dir, "jobs")
	cfg.Admin.BackupDir = filepath.Join(dir, "backup")
	cfg.Server.StateDir = filepath.Join(dir, "state")
	cfg.Helper.StateDir = filepath.Join(dir, "helper")
	cfg.PowerSchedules.UnitDir = filepath.Join(dir, "units")
	os.MkdirAll(cfg.PowerSchedules.UnitDir, 0o755)
	netFile := filepath.Join(dir, "22-br0.network")
	os.WriteFile(netFile, []byte("[Match]\nName=br0\n\n[Network]\nAddress=192.168.1.52/24\nGateway=192.168.1.1\nDNS=192.168.1.1\n"), 0o644)
	cfg.NetworkSettings.NetworkFile, cfg.NetworkSettings.PortFiles = netFile, nil
	d := NewDirect(cfg)
	r := &cmdRec{}
	d.run = r.run
	c, log, path := startHelper04(t, d)
	ctx := WithActor(context.Background(), model.Actor{User: "alice", IP: "192.168.1.30"})

	st, err := c.NetStatus(ctx)
	if err != nil || !st.Editable || st.Current.Address != "192.168.1.52/24" {
		t.Fatalf("status %+v %v", st, err)
	}
	host, _ := os.Hostname()
	ns := model.NetSettings{Mode: "static", Address: "192.168.1.60/24", Gateway: "192.168.1.1", DNS: []string{"192.168.1.1"}, Hostname: host}
	if _, err := c.NetApply(ctx, model.NetSettings{Mode: "static", Address: "192.168.1.60/24", Gateway: "10.0.0.1", Hostname: host}); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("invalid gateway: %v", err)
	}
	res, err := c.NetApply(ctx, ns)
	if err != nil {
		t.Fatal(err)
	}
	if res.Pending.By != "alice" || res.Token == "" {
		t.Fatalf("apply %+v", res)
	}
	if b, _ := os.ReadFile(netFile); !strings.Contains(string(b), "Address=192.168.1.60/24") {
		t.Fatal("file not written")
	}
	if err := c.NetConfirm(ctx, res.Pending.ID, res.Token, "192.168.1.52"); model.KindOf(err) != model.KindDenied {
		t.Fatalf("old address: %v", err)
	}
	if err := c.NetConfirm(ctx, res.Pending.ID, res.Token, "192.168.1.60"); err != nil {
		t.Fatal(err)
	}

	if _, err := c.EnergyCreate(ctx, "reboot", "Sun 05:00", "Sonntags"); err != nil {
		t.Fatal(err)
	}
	e, err := c.EnergyList(ctx)
	if err != nil || len(e.Schedules) != 1 || e.Schedules[0].Calendar != "Sun 05:00" {
		t.Fatalf("energy %+v %v", e, err)
	}
	if err := c.EnergyDelete(ctx, e.Schedules[0].ID); err != nil {
		t.Fatal(err)
	}
	entries, _ := log.Tail(20)
	var acts []string
	for _, en := range entries {
		acts = append(acts, en.Action+":"+en.Result)
	}
	if strings.Join(acts, ",") != "net.apply:error,net.apply:ok,net.confirm:error,net.confirm:ok,energy.create:ok,energy.delete:ok" {
		t.Fatalf("audit %v", acts)
	}
	raw, _ := os.ReadFile(path)
	if strings.Contains(string(raw), res.Token) {
		t.Fatal("token in audit log")
	}
}
