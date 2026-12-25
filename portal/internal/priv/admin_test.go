package priv

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"nasportal/internal/audit"
	"nasportal/internal/config"
	"nasportal/internal/model"
)

func TestAuditThroughHelper(t *testing.T) {
	cfg := config.Defaults()
	dir := t.TempDir()
	cfg.Hardware.CmdFile = filepath.Join(dir, "cmd")
	cfg.Admin.JobsDir = filepath.Join(dir, "jobs")
	log := &audit.Log{Path: filepath.Join(dir, "audit.log")}
	sock := filepath.Join(dir, "h.sock")
	ln, _, err := Listen(sock, "")
	if err != nil {
		t.Fatal(err)
	}
	srv := &Server{Backend: NewDirect(cfg), AllowGID: os.Getgid(), Audit: log}
	go srv.Serve(ln)
	defer ln.Close()
	c := Client{Socket: sock}
	ctx := WithActor(context.Background(), model.Actor{User: "alice", IP: "192.168.1.30"})

	if err := c.HardwareCommand(ctx, "fan 40"); err != nil {
		t.Fatal(err)
	}
	// wrong confirmation: refused before anything happens, but still audited
	if _, err := c.UserDelete(ctx, "svetlana", false, "Svetlana"); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("confirm: %v", err)
	}
	if err := c.UserPassword(ctx, "svetlana", "kurz"); err == nil {
		t.Fatal("short password accepted")
	}
	if err := c.TaskAction(ctx, "sshd.service", "run"); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("task: %v", err)
	}
	if _, err := c.StackAction(ctx, "../etc", "up"); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("stack: %v", err)
	}
	if _, err := c.SnapshotBrowse(ctx, "../../etc", ""); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("snapshot: %v", err)
	}
	entries, err := c.AuditTail(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	var acts []string
	for _, e := range entries {
		acts = append(acts, e.Action)
	}
	if strings.Join(acts, ",") != "hw.command,user.delete,user.password,task.action,stack.action" {
		t.Fatalf("audit entries: %v", acts)
	}
	if entries[0].Action != "hw.command" || entries[0].User != "alice" || entries[0].IP != "192.168.1.30" || entries[0].Result != "ok" {
		t.Fatalf("first entry: %+v", entries[0])
	}
	raw, _ := os.ReadFile(log.Path)
	if strings.Contains(string(raw), "kurz") {
		t.Fatal("password in audit log")
	}
	for _, e := range entries {
		if e.Action == "snapshot.browse" {
			t.Fatal("read-only operation audited")
		}
	}
}

func TestLocalClient(t *testing.T) {
	cfg := config.Defaults()
	cfg.Admin.JobsDir = filepath.Join(t.TempDir(), "jobs")
	log := &audit.Log{}
	c := NewLocal(NewDirect(cfg), log)
	ctx := WithActor(context.Background(), model.Actor{User: "carol"})
	if err := c.RebootTimeSet(ctx, "25:00"); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("reboot time: %v", err)
	}
	if es, _ := log.Tail(5); len(es) != 1 || es[0].User != "carol" || es[0].Result != "error" {
		t.Fatalf("local audit: %+v", es)
	}
	if err := c.call(ctx, "exec.anything", nil, nil); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("unknown op: %v", err)
	}
	jl, err := c.JobList(ctx)
	if err != nil || jl == nil {
		t.Fatalf("job list: %v %v", jl, err)
	}
}
