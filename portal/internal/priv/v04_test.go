package priv

import (
	"bytes"
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nasportal/internal/audit"
	"nasportal/internal/auth"
	"nasportal/internal/config"
	"nasportal/internal/model"
)

func startHelper04(t *testing.T, b Backend) (Client, *audit.Log, string) {
	t.Helper()
	dir := t.TempDir()
	log := &audit.Log{Path: filepath.Join(dir, "audit.log")}
	sock := filepath.Join(dir, "h.sock")
	ln, _, err := Listen(sock, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go (&Server{Backend: b, AllowGID: os.Getgid(), Audit: log}).Serve(ln)
	return Client{Socket: sock}, log, log.Path
}

func TestLoginAudit(t *testing.T) {
	cfg := config.Defaults()
	cfg.Admin.JobsDir = filepath.Join(t.TempDir(), "jobs")
	d := NewDirect(cfg)
	h, _ := auth.HashSHA512("richtig-geheim", "abcdefgh")
	d.files = auth.MapFiles{
		"shadow": []byte("admin:" + h + ":20400:0:99999:7:::\ngast:" + h + ":20400:0:99999:7:::\n"),
		"passwd": []byte("admin:x:1026:100::/home/admin:/bin/bash\ngast:x:1027:100::/home/gast:/bin/bash\n"),
		"group":  []byte("users:x:100:\nadministrators:x:101:admin\n"),
	}
	c, log, path := startHelper04(t, d)
	ctx := func(u string) context.Context {
		return WithActor(context.Background(), model.Actor{User: u, IP: "192.168.1.30"})
	}
	if _, err := c.Authenticate(ctx("admin"), "admin", "richtig-geheim"); err != nil {
		t.Fatal(err)
	}
	c.Authenticate(ctx("admin"), "admin", "falsch-geraten")
	c.Authenticate(ctx("gast"), "gast", "richtig-geheim") // valid password, but no admin
	c.Authenticate(ctx("x\x1b[31mevil"), "x\x1b[31mevil", "pw")
	entries, _ := log.Tail(10)
	var got []string
	for _, e := range entries {
		got = append(got, e.Action+":"+e.User+":"+e.Result+":"+e.IP)
	}
	want := "login:admin:ok:192.168.1.30,login:admin:error:192.168.1.30,login:gast:error:192.168.1.30,login:<ungültig>:error:192.168.1.30"
	if strings.Join(got, ",") != want {
		t.Fatalf("entries:\n%s\nwant\n%s", strings.Join(got, ","), want)
	}
	if !strings.Contains(entries[2].Error, "admin group") {
		t.Errorf("not-admin reason: %q", entries[2].Error)
	}
	raw, _ := os.ReadFile(path)
	if bytes.Contains(raw, []byte("richtig-geheim")) || bytes.Contains(raw, []byte("falsch-geraten")) || bytes.Contains(raw, []byte{0x1b}) {
		t.Fatalf("audit log leaks: %s", raw)
	}
}

// serialBackend replaces the virsh console with an upper-casing echo.
type serialBackend struct{ *Direct }

func (serialBackend) VMSerial(_ context.Context, name string) (io.ReadWriteCloser, error) {
	if name != "homeassistant" {
		return nil, model.Errorf(model.KindNotFound, "failed to get domain '%s'", name)
	}
	a, b := net.Pipe()
	go func() {
		defer b.Close()
		b.Write([]byte("login: "))
		buf := make([]byte, 64)
		for {
			n, err := b.Read(buf)
			if err != nil {
				return
			}
			b.Write(bytes.ToUpper(buf[:n]))
		}
	}()
	return a, nil
}

func TestSerialStream(t *testing.T) {
	cfg := config.Defaults()
	cfg.Admin.JobsDir = filepath.Join(t.TempDir(), "jobs")
	c, log, _ := startHelper04(t, serialBackend{NewDirect(cfg)})
	ctx := WithActor(context.Background(), model.Actor{User: "alice", IP: "192.168.1.30"})
	rw, err := c.VMSerial(ctx, "homeassistant")
	if err != nil {
		t.Fatal(err)
	}
	read := func(want string) {
		buf := make([]byte, 0, 64)
		tmp := make([]byte, 64)
		deadline := time.Now().Add(3 * time.Second)
		for !strings.Contains(string(buf), want) && time.Now().Before(deadline) {
			n, err := rw.Read(tmp)
			if err != nil {
				t.Fatalf("read: %v (%q)", err, buf)
			}
			buf = append(buf, tmp[:n]...)
		}
		if !strings.Contains(string(buf), want) {
			t.Fatalf("got %q, want %q", buf, want)
		}
	}
	read("login: ")
	rw.Write([]byte("root\n"))
	read("ROOT\n")
	rw.Close()
	if _, err := c.VMSerial(ctx, "nope"); model.KindOf(err) != model.KindNotFound {
		t.Fatalf("unknown VM: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	entries, _ := log.Tail(10)
	if len(entries) != 2 || entries[0].Action != OpVMSerial || entries[0].User != "alice" || entries[1].Result != "error" {
		t.Fatalf("audit: %+v", entries)
	}
	// a normal call of the stream operation is not possible
	if err := c.call(ctx, OpVMSerial+"x", Args{Name: "homeassistant"}, nil); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("unknown op: %v", err)
	}
}

func TestV04Registry(t *testing.T) {
	for op, mut := range map[string]bool{"events.system": false, "system.dmi": false, "vm.display": true,
		"melder.settings": false, "melder.save": true, "melder.test": true,
		"catalog.list": false, "catalog.install": true, "catalog.remove": true} {
		def, ok := adminOps[op]
		if !ok || def.mutating != mut {
			t.Errorf("%s: registered=%v mutating=%v, want %v", op, ok, def.mutating, mut)
		}
	}
	cfg := config.Defaults()
	cfg.Admin.JobsDir = filepath.Join(t.TempDir(), "jobs")
	cfg.Catalog.AppsDir = filepath.Join(t.TempDir(), "apps")
	c, log, _ := startHelper04(t, NewDirect(cfg))
	ctx := WithActor(context.Background(), model.Actor{User: "alice"})
	if _, err := c.CatalogInstall(ctx, "../../etc", false); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("path id: %v", err)
	}
	if _, err := c.CatalogRemove(ctx, "jellyfin", true, "x", false); model.KindOf(err) != model.KindNotFound {
		t.Fatalf("remove missing: %v", err)
	}
	if err := c.call(ctx, "melder.save", Args{}, nil); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("melder.save without channels: %v", err)
	}
	if _, err := c.VMDisplay(ctx, "bad name;rm"); err == nil {
		t.Fatal("bad VM name accepted")
	}
	k, err := c.CatalogState(ctx)
	if err != nil || len(k.Apps) < 57 {
		t.Fatalf("katalog via helper: %v %d", err, len(k.Apps))
	}
	entries, _ := log.Tail(10)
	var acts []string
	for _, e := range entries {
		acts = append(acts, e.Action)
	}
	if strings.Join(acts, ",") != "catalog.install,catalog.remove,melder.save,vm.display" {
		t.Fatalf("audited: %v", acts)
	}
}
