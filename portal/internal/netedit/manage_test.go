package netedit

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"nasportal/internal/config"
	"nasportal/internal/model"
)

type rec struct {
	mu    sync.Mutex
	calls []string
	fail  string
}

func (r *rec) run(_ context.Context, _ string, name string, args ...string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	c := name + " " + strings.Join(args, " ")
	r.calls = append(r.calls, c)
	if r.fail != "" && strings.Contains(c, r.fail) {
		return "failed", os.ErrPermission
	}
	return "", nil
}

func (r *rec) has(s string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, c := range r.calls {
		if strings.Contains(c, s) {
			return true
		}
	}
	return false
}

func setup(t *testing.T) (*Manager, *rec, string, *string) {
	dir := t.TempDir()
	netdir := filepath.Join(dir, "network")
	os.MkdirAll(netdir, 0o755)
	os.WriteFile(filepath.Join(netdir, "22-br0.network"), []byte(br0), 0o644)
	os.WriteFile(filepath.Join(netdir, "21-eth0.network"), []byte("[Match]\nName=eth0\n\n[Network]\nBridge=br0\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "hosts"), []byte("127.0.0.1 localhost\n127.0.1.1 nas1\n"), 0o644)
	host := "nas1"
	r := &rec{}
	now := time.Unix(1795842000, 0)
	m := &Manager{Cfg: config.NetworkSettings{Interface: "br0", NetworkFile: filepath.Join(netdir, "22-br0.network"),
		PortFiles: []string{filepath.Join(netdir, "21-eth0.network")}, ConfirmSeconds: 90, Notes: []string{"HA-VM und teddycloud an br0"}},
		StateFile: filepath.Join(dir, "state", "pending.json"), BackupDir: filepath.Join(dir, "backup"),
		AuditLog: filepath.Join(dir, "audit.log"), Hosts: filepath.Join(dir, "hosts"), Self: "/usr/bin/nasportal",
		ConfigPath: "/etc/nasportal/config.toml", Run: r.run,
		Now:         func() time.Time { return now },
		Hostname:    func() (string, error) { return host, nil },
		SetHostname: func(_ context.Context, n string) error { host = n; return nil },
		Attached: func(context.Context) []model.NetAttached {
			return []model.NetAttached{{Kind: "vm", Name: "homeassistant"}, {Kind: "container", Name: "teddycloud", Detail: "macvlan"}}
		},
		IfaceAddrs: func(string) []string { return []string{"192.168.1.77"} }}
	return m, r, dir, &host
}

var newSettings = model.NetSettings{Mode: "static", Address: "192.168.1.60/24", Gateway: "192.168.1.1",
	DNS: []string{"192.168.1.1"}, Hostname: "nas", MTU: 0}

func TestStatusPreview(t *testing.T) {
	m, _, _, _ := setup(t)
	c := m.Status(context.Background())
	if !c.Available || !c.Editable || c.Current.Address != "192.168.1.52/24" || c.Current.Hostname != "nas1" ||
		len(c.Notes) != 3 || len(c.Attached) != 2 || c.Pending != nil {
		t.Fatalf("status %+v", c)
	}
	pv, err := m.Preview(context.Background(), newSettings)
	if err != nil {
		t.Fatal(err)
	}
	if !pv.AddressChange || !pv.HostnameChange || len(pv.Files) != 3 || !pv.Files[0].Changed || pv.Files[1].Changed ||
		!strings.Contains(pv.Files[0].Diff, "-Address=192.168.1.52/24\n+Address=192.168.1.60/24") || len(pv.Warnings) < 2 {
		t.Fatalf("preview %+v", pv)
	}
	// nothing changed: still a valid preview
	same := c.Current
	if pv, err := m.Preview(context.Background(), same); err != nil || pv.Files[0].Changed {
		t.Fatalf("unchanged preview: %v", err)
	}
	if _, err := m.Apply(context.Background(), same, "admin"); model.KindOf(err) != model.KindConflict {
		t.Fatal("apply without change")
	}
}

func TestApplyConfirm(t *testing.T) {
	m, r, dir, host := setup(t)
	res, err := m.Apply(context.Background(), newSettings, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if res.Token == "" || res.Pending.NewAddress != "192.168.1.60" || res.Pending.Deadline != 1795842000+93 || *host != "nas" {
		t.Fatalf("apply %+v host %s", res, *host)
	}
	b, _ := os.ReadFile(m.Cfg.NetworkFile)
	hosts, _ := os.ReadFile(m.Hosts)
	if !strings.Contains(string(b), "Address=192.168.1.60/24") || !strings.Contains(string(hosts), "127.0.1.1\tnas") {
		t.Fatalf("files:\n%s\n%s", b, hosts)
	}
	if !r.has("systemd-run --unit=nasportal-net-rollback-"+res.Pending.ID) || !r.has("--on-active=93") ||
		!r.has("/usr/bin/nasportal net-rollback --config /etc/nasportal/config.toml "+res.Pending.ID) || !r.has("--on-active=3 -- networkctl reload") {
		t.Fatalf("calls %v", r.calls)
	}
	fi, _ := os.Stat(m.StateFile)
	if fi.Mode().Perm() != 0o600 {
		t.Fatal("state file mode")
	}
	if _, err := m.Apply(context.Background(), newSettings, "admin"); model.KindOf(err) != model.KindConflict {
		t.Fatal("second change while pending")
	}
	if c := m.Status(context.Background()); c.Pending == nil || c.Pending.ID != res.Pending.ID {
		t.Fatal("pending not shown")
	}
	ctx := context.Background()
	if err := m.Confirm(ctx, res.Pending.ID, "wrong", "192.168.1.60"); model.KindOf(err) != model.KindDenied {
		t.Fatal("wrong token")
	}
	if err := m.Confirm(ctx, res.Pending.ID, res.Token, "192.168.1.52"); model.KindOf(err) != model.KindDenied {
		t.Fatal("old address accepted")
	}
	if err := m.Confirm(ctx, res.Pending.ID, res.Token, "127.0.0.1"); model.KindOf(err) != model.KindDenied {
		t.Fatal("loopback accepted")
	}
	if err := m.Confirm(ctx, res.Pending.ID, res.Token, "::ffff:192.168.1.60"); err != nil {
		t.Fatal(err)
	}
	if !r.has("systemctl stop nasportal-net-rollback-" + res.Pending.ID + ".timer") {
		t.Fatal("timer not stopped")
	}
	if st, _ := LoadState(m.env()); st != nil {
		t.Fatal("state left")
	}
	_ = dir
}

func TestRollback(t *testing.T) {
	m, r, _, host := setup(t)
	res, err := m.Apply(context.Background(), newSettings, "admin")
	if err != nil {
		t.Fatal(err)
	}
	// the timer fires: same function as `nasportal net-rollback`
	if err := Rollback(context.Background(), r.run, m.env(), res.Pending.ID, m.SetHostname, "timer"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(m.Cfg.NetworkFile)
	hosts, _ := os.ReadFile(m.Hosts)
	if string(b) != br0 || !strings.Contains(string(hosts), "127.0.1.1 nas1") || *host != "nas1" {
		t.Fatalf("not restored:\n%s\n%s %s", b, hosts, *host)
	}
	a, _ := os.ReadFile(m.AuditLog)
	if !strings.Contains(string(a), `"action":"net.rollback"`) {
		t.Fatalf("audit %s", a)
	}
	if err := m.Confirm(context.Background(), res.Pending.ID, res.Token, "192.168.1.60"); model.KindOf(err) != model.KindNotFound {
		t.Fatal("confirm after rollback")
	}
	// deadline passed while nothing ran (reboot): recovered at helper start
	res, _ = m.Apply(context.Background(), newSettings, "admin")
	if did, err := RecoverOnStart(context.Background(), r.run, m.env(), time.Unix(res.Pending.Deadline-1, 0)); did || err != nil {
		t.Fatal("recovered too early")
	}
	if did, err := RecoverOnStart(context.Background(), r.run, m.env(), time.Unix(res.Pending.Deadline+5, 0)); !did || err != nil {
		t.Fatalf("recover %v %v", did, err)
	}
	if b, _ := os.ReadFile(m.Cfg.NetworkFile); string(b) != br0 {
		t.Fatal("not restored on start")
	}
}

func TestApplyFailures(t *testing.T) {
	m, r, _, _ := setup(t)
	r.fail = "nasportal-net-rollback"
	if _, err := m.Apply(context.Background(), newSettings, "admin"); err == nil || !strings.Contains(err.Error(), "nothing changed") {
		t.Fatalf("no timer: %v", err)
	}
	if b, _ := os.ReadFile(m.Cfg.NetworkFile); string(b) != br0 {
		t.Fatal("file changed without rollback timer")
	}
	r.fail = "nasportal-net-apply"
	if _, err := m.Apply(context.Background(), newSettings, "admin"); err == nil || !strings.Contains(err.Error(), "restored") {
		t.Fatalf("reload failure: %v", err)
	}
	if b, _ := os.ReadFile(m.Cfg.NetworkFile); string(b) != br0 {
		t.Fatal("not restored after failed reload scheduling")
	}
	// DHCP: confirmation from an address on the interface
	r.fail = ""
	res, err := m.Apply(context.Background(), model.NetSettings{Mode: "dhcp", Hostname: "nas1", DNS: []string{}}, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Confirm(context.Background(), res.Pending.ID, res.Token, "192.168.1.99"); model.KindOf(err) != model.KindDenied {
		t.Fatal("foreign address accepted for DHCP")
	}
	if err := m.Confirm(context.Background(), res.Pending.ID, res.Token, "192.168.1.77"); err != nil {
		t.Fatal(err)
	}
}
