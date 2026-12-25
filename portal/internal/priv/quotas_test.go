package priv

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"nasportal/internal/audit"
	"nasportal/internal/config"
	"nasportal/internal/model"
)

type qFake struct {
	mu      sync.Mutex
	calls   []string
	enabled bool
}

func (f *qFake) run(_ context.Context, _ string, name string, args ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	line := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, line)
	switch {
	case strings.HasPrefix(line, "btrfs quota status"):
		if f.enabled {
			return "Quota status:\t\tenabled\n", nil
		}
		return "ERROR: quotas not enabled", os.ErrInvalid
	case strings.HasPrefix(line, "btrfs quota enable"):
		f.enabled = true
	case strings.HasPrefix(line, "btrfs quota disable"):
		f.enabled = false
	case strings.HasPrefix(line, "btrfs quota rescan"):
		return "no rescan operation in progress", nil
	case strings.HasPrefix(line, "btrfs inspect-internal rootid"):
		return "256", nil
	case strings.HasPrefix(line, "btrfs qgroup show"):
		return "Qgroupid Rfer Excl Max_rfer Max_excl\n0/256 1000 1000 none none\n", nil
	}
	return "", nil
}

func TestQuotasOverHelper(t *testing.T) {
	for _, op := range []string{"quota.status", "quota.enable", "quota.disable", "quota.limit", "quota.unlimit"} {
		def, ok := adminOps[op]
		if !ok || def.mutating != (op != "quota.status") {
			t.Fatalf("%s: registered=%v mutating=%v", op, ok, def.mutating)
		}
	}
	dir := t.TempDir()
	photo := filepath.Join(dir, "photo")
	os.MkdirAll(photo, 0o755)
	smb := filepath.Join(dir, "smb.conf")
	os.WriteFile(smb, []byte("[global]\n   workgroup = X\n\n[photo]\n   path = "+photo+"\n"), 0o644)
	cfg := config.Defaults()
	cfg.Samba.Conf = smb
	cfg.Accounts.HomeBase = filepath.Join(dir, "homes")
	cfg.Admin.AuditLog = filepath.Join(dir, "audit.log")
	cfg.Helper.StateDir = filepath.Join(dir, "state")
	d := NewDirect(cfg)
	f := &qFake{}
	d.quota.run = f.run
	d.quota.fs = func(string) (*model.Filesystem, error) {
		return &model.Filesystem{Mount: "/volume1", FSType: "btrfs"}, nil
	}
	d.quota.subvol = func(p string) bool { return p == photo }
	// a resolved temp dir may differ (symlinked /tmp): use the real path as subvolume too
	if rp, err := filepath.EvalSymlinks(photo); err == nil {
		d.quota.subvol = func(p string) bool { return p == photo || p == rp }
	}

	sock := filepath.Join(dir, "h.sock")
	ln, _, err := Listen(sock, "")
	if err != nil {
		t.Fatal(err)
	}
	log := &audit.Log{Path: cfg.Admin.AuditLog}
	go (&Server{Backend: d, AllowGID: os.Getgid(), Audit: log}).Serve(ln)
	defer ln.Close()
	c := Client{Socket: sock}
	ctx := WithActor(context.Background(), model.Actor{User: "alice", IP: "192.168.1.30"})

	o, err := c.QuotaOverview(ctx)
	if err != nil || len(o.Targets) != 1 || o.Targets[0].Reason != "quota_disabled" || o.Mounts[0].Enabled {
		t.Fatalf("%+v %v", o, err)
	}
	if err := c.QuotaSetLimit(ctx, "share:photo", "10 GB", 0); model.KindOf(err) != model.KindConflict {
		t.Fatalf("limit with quotas off: %v", err)
	}
	if err := c.QuotaEnable(ctx, "/volume1", false); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("enable without confirmation: %v", err)
	}
	if err := c.QuotaEnable(ctx, "/volume1", true); err != nil {
		t.Fatal(err)
	}
	if err := c.QuotaSetLimit(ctx, "share:photo", "10 GB", 85); err != nil {
		t.Fatal(err)
	}
	if err := c.QuotaSetLimit(ctx, "share:photo", "10 MB", 0); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("bad size: %v", err)
	}
	if err := c.QuotaSetLimit(ctx, "../etc", "10 GB", 0); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("bad id: %v", err)
	}
	if err := c.QuotaRemoveLimit(ctx, "share:photo"); err != nil {
		t.Fatal(err)
	}
	// the undo: needs the confirmation, then quotas are off again
	if err := c.QuotaDisable(ctx, "/volume1", false); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("disable without confirmation: %v", err)
	}
	if err := c.QuotaDisable(ctx, "/volume1", true); err != nil {
		t.Fatal(err)
	}
	if err := c.QuotaDisable(ctx, "/volume1", true); model.KindOf(err) != model.KindConflict {
		t.Fatalf("disable twice: %v", err)
	}
	if err := c.QuotaDisable(ctx, "/etc", true); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("disable of a foreign mount: %v", err)
	}
	var limits []string
	for _, l := range f.calls {
		if strings.HasPrefix(l, "btrfs qgroup limit") || strings.HasPrefix(l, "btrfs quota enable") {
			limits = append(limits, l)
		}
	}
	if len(limits) != 3 || limits[0] != "btrfs quota enable -- /volume1" || !strings.HasPrefix(limits[1], "btrfs qgroup limit 10737418240 ") ||
		!strings.HasPrefix(limits[2], "btrfs qgroup limit none ") {
		t.Fatalf("btrfs calls: %v", limits)
	}
	b, _ := os.ReadFile(cfg.Admin.AuditLog)
	for _, want := range []string{`"action":"quota.enable"`, `"action":"quota.disable"`, `"action":"quota.limit"`, `"action":"quota.unlimit"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("audit log lacks %s:\n%s", want, b)
		}
	}
	if strings.Contains(string(b), `"action":"quota.status"`) {
		t.Error("read operation audited")
	}
}
