package priv

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"nasportal/internal/audit"
	"nasportal/internal/config"
	"nasportal/internal/jobs"
	"nasportal/internal/model"
)

const vsDomXML = `<domain><devices><disk type='file' device='disk'><driver type='qcow2'/><source file='/img/ha.qcow2'/><target dev='vda'/></disk></devices></domain>`

type vsFake struct {
	mu    sync.Mutex
	calls []string
	state string
	snaps map[string]string
}

func (f *vsFake) run(_ context.Context, _ string, args ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, strings.Join(args, " "))
	switch args[0] {
	case "domstate":
		return f.state + "\n", nil
	case "dumpxml":
		return vsDomXML, nil
	case "list":
		return "ha\n", nil
	case "snapshot-list":
		var n []string
		for k := range f.snaps {
			n = append(n, k)
		}
		return strings.Join(n, "\n"), nil
	case "snapshot-dumpxml":
		return f.snaps[args[2]], nil
	case "snapshot-create-as":
		f.snaps[args[3]] = "<domainsnapshot><name>" + args[3] + "</name><state>shutoff</state><creationTime>5</creationTime></domainsnapshot>"
	case "shutdown":
		f.state = "shut off"
	}
	return "", nil
}

func TestVMSnapshotsOverHelper(t *testing.T) {
	for _, op := range []string{"vm.snapshots", "vm.snapshot_create", "vm.snapshot_delete", "vm.snapshot_settings", "vm.clone"} {
		def, ok := adminOps[op]
		if !ok || def.mutating != (op != "vm.snapshots") {
			t.Fatalf("%s: registered=%v mutating=%v", op, ok, def.mutating)
		}
	}
	dir := t.TempDir()
	cfg := config.Defaults()
	cfg.Admin.JobsDir = filepath.Join(dir, "jobs")
	cfg.Admin.AuditLog = filepath.Join(dir, "audit.log")
	cfg.Helper.StateDir = filepath.Join(dir, "state")
	cfg.Chronik.Socket = filepath.Join(dir, "chronik.sock")

	// history service: records the events
	var evMu sync.Mutex
	var events []map[string]any
	cl, err := net.Listen("unix", cfg.Chronik.Socket)
	if err != nil {
		t.Fatal(err)
	}
	hs := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var e map[string]any
		_ = json.NewDecoder(r.Body).Decode(&e)
		if r.Method == http.MethodPost && r.URL.Path == "/v1/events" {
			evMu.Lock()
			events = append(events, e)
			evMu.Unlock()
		}
		w.Write([]byte(`{"id":1}`))
	})}
	go hs.Serve(cl)
	defer hs.Close()

	d := NewDirect(cfg)
	f := &vsFake{state: "shut off", snaps: map[string]string{}}
	d.vmsnap.run = f.run
	var cloneArgv []string
	d.vmsnap.exec = func(argv ...string) jobs.Runner {
		cloneArgv = argv
		return func(context.Context, func(string)) error { return nil }
	}
	d.vmsnap.s = nil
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

	if err := c.VMSnapshotCreate(ctx, "ha", "vor-update", "Test"); err != nil {
		t.Fatal(err)
	}
	info, err := c.VMSnapshots(ctx, "ha")
	if err != nil || !info.Supported || len(info.Snapshots) != 1 || info.Snapshots[0].Name != "vor-update" || !info.CanClone && info.CloneReason != "no_tool" {
		t.Fatalf("%+v %v", info, err)
	}
	if err := c.VMSnapshotSettings(ctx, "ha", model.VMSnapshotSettings{AutoBeforeStop: true, Keep: 2}); err != nil {
		t.Fatal(err)
	}
	if err := c.VMSnapshotCreate(ctx, "ha", "../x", ""); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("name: %v", err)
	}
	if err := c.VMSnapshotSettings(ctx, "ha", model.VMSnapshotSettings{Keep: 99}); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("keep: %v", err)
	}

	// the switch turns a portal shutdown into shutdown + snapshot (in the background)
	f.mu.Lock()
	f.state = "running"
	f.mu.Unlock()
	if err := c.VMAction(ctx, "ha", "shutdown"); err != nil {
		t.Fatal(err)
	}
	d.snapper().Wait()
	f.mu.Lock()
	autos := 0
	for k := range f.snaps {
		if strings.HasPrefix(k, "auto-") {
			autos++
		}
	}
	f.mu.Unlock()
	if autos != 1 {
		t.Fatalf("automatic snapshots: %d (%v)", autos, f.calls)
	}

	// clone: validated, runs as job with fixed argv
	if cloneRef, err := c.VMClone(ctx, "ha", "ha-kopie"); err == nil {
		if cloneRef.Job == "" || strings.Join(cloneArgv, " ") != "virt-clone --connect qemu:///system --original ha --name ha-kopie --auto-clone" {
			t.Fatalf("clone: %+v %v", cloneRef, cloneArgv)
		}
	} else if model.KindOf(err) != model.KindUnavailable && model.KindOf(err) != model.KindInternal {
		t.Fatalf("clone: %v", err) // no virt-clone / no /img directory on the test machine is fine
	}

	// audit: the requests and the automatic ones
	b, _ := os.ReadFile(cfg.Admin.AuditLog)
	for _, want := range []string{`"vm.snapshot_create"`, `"vm.snapshot_settings"`, `"vm.snapshot_auto"`, `"alice"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("audit lacks %s:\n%s", want, b)
		}
	}
	// history events
	evMu.Lock()
	defer evMu.Unlock()
	kinds := ""
	for _, e := range events {
		kinds += e["kind"].(string) + ","
	}
	if !strings.Contains(kinds, "vm.snapshot.create") {
		t.Errorf("events: %s", kinds)
	}
	for _, c := range f.calls {
		if strings.Contains(c, "revert") || strings.Contains(c, "destroy") {
			t.Errorf("forbidden call %s", c)
		}
	}
}
