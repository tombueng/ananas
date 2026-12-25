package priv

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"nasportal/internal/config"
	"nasportal/internal/model"
)

func startHelper(t *testing.T, b Backend, gid int) Client {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "h.sock")
	ln, _, err := Listen(sock, "")
	if err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(sock)
	if st.Mode().Perm() != 0o660 {
		t.Errorf("socket mode %v", st.Mode().Perm())
	}
	srv := &Server{Backend: b, AllowGID: gid}
	go srv.Serve(ln)
	t.Cleanup(func() { ln.Close() })
	return Client{Socket: sock}
}

func TestHelperRoundTrip(t *testing.T) {
	cfg := config.Defaults()
	dir := t.TempDir()
	cfg.Hardware.CmdFile = filepath.Join(dir, "cmd")
	cfg.Docker.Socket = filepath.Join(dir, "none.sock")
	d := NewDirect(cfg)
	c := startHelper(t, d, os.Getgid())
	ctx := context.Background()

	if err := c.HardwareCommand(ctx, "fan 33"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(cfg.Hardware.CmdFile); string(b) != "fan 33\n" {
		t.Fatalf("cmd file: %q", b)
	}
	os.Remove(cfg.Hardware.CmdFile)
	// validation happens in the helper again, kinds survive the socket
	if err := c.HardwareCommand(ctx, "fan 5"); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("expected invalid, got %v", err)
	}
	if err := c.DockerAction(ctx, "../x", "start"); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("expected invalid, got %v", err)
	}
	if _, err := c.DockerList(ctx); model.KindOf(err) != model.KindUnavailable {
		t.Fatalf("expected unavailable, got %v", err)
	}
	if _, err := c.SMART(ctx, "/dev/sda; reboot"); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("expected invalid, got %v", err)
	}
	if _, err := c.BtrfsUsage(ctx, "/etc"); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("expected invalid, got %v", err)
	}
	if err := c.VMAction(ctx, "ha", "destroy"); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("expected invalid, got %v", err)
	}
	// journal: only units from [services].units
	if _, err := c.Journal(ctx, "sshd.service", 10); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("journal of unlisted unit: %v", err)
	}
}

func TestHelperSnapshots(t *testing.T) {
	cfg := config.Defaults()
	cfg.Snapshots.Dir = t.TempDir()
	os.Mkdir(filepath.Join(cfg.Snapshots.Dir, "share.20261128T0400"), 0o755)
	c := startHelper(t, NewDirect(cfg), os.Getgid())
	l, err := c.SnapshotList(context.Background())
	if err != nil || len(l) != 1 || l[0] != "share.20261128T0400" {
		t.Fatalf("%v %v", l, err)
	}
	cfg.Snapshots.Dir = ""
	c2 := startHelper(t, NewDirect(cfg), os.Getgid())
	if _, err := c2.SnapshotList(context.Background()); model.KindOf(err) != model.KindUnavailable {
		t.Fatalf("unconfigured: %v", err)
	}
}

func TestHelperRejectsUnknownOpAndForeignPeers(t *testing.T) {
	c := startHelper(t, NewDirect(config.Defaults()), os.Getgid())
	if err := c.call(context.Background(), "exec", map[string]string{"cmd": "id"}, nil); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("unknown op: %v", err)
	}
	// raw garbage
	conn, err := net.Dial("unix", c.Socket)
	if err != nil {
		t.Fatal(err)
	}
	conn.Write([]byte("{not json\n"))
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	var r response
	if err := json.NewDecoder(conn).Decode(&r); err != nil || r.OK || r.Kind != model.KindInvalid {
		t.Fatalf("garbage: %+v %v", r, err)
	}
	conn.Close()

	if os.Getuid() == 0 {
		t.Skip("running as root: peer check always passes")
	}
	other := startHelper(t, NewDirect(config.Defaults()), os.Getgid()+12345)
	if err := other.HardwareCommand(context.Background(), "beep"); model.KindOf(err) != model.KindDenied {
		t.Fatalf("foreign gid must be denied, got %v", err)
	}
}

func TestClientWithoutHelper(t *testing.T) {
	c := Client{Socket: filepath.Join(t.TempDir(), "missing.sock")}
	if _, err := c.Updates(context.Background()); model.KindOf(err) != model.KindUnavailable {
		t.Fatalf("expected unavailable, got %v", err)
	}
}
