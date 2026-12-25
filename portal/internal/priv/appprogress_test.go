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

type pFake struct {
	mu    sync.Mutex
	calls []string
}

func (f *pFake) run(_ context.Context, _ string, name string, args ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, name+" "+strings.Join(args, " "))
	q := args[len(args)-1]
	if strings.Contains(q, "smart_search") {
		return "5\n", nil
	}
	return "10\n", nil
}

func TestAppProgressOverHelper(t *testing.T) {
	def, ok := adminOps["app_progress.list"]
	if !ok || def.mutating {
		t.Fatalf("registered=%v mutating=%v", ok, def.mutating)
	}
	dir := t.TempDir()
	cfg := config.Defaults()
	cfg.Admin.AuditLog = filepath.Join(dir, "audit.log")
	cfg.Catalog.Dir = filepath.Join(dir, "none") // built-in templates
	d := NewDirect(cfg)
	f := &pFake{}
	running := true
	d.progress.run = f.run
	d.progress.containers = func(context.Context) ([]model.Container, error) {
		st := "exited"
		if running {
			st = "running"
		}
		return []model.Container{{Name: "immich_postgres", Project: "immich", State: st}}, nil
	}
	sock := filepath.Join(dir, "h.sock")
	ln, _, err := Listen(sock, "")
	if err != nil {
		t.Fatal(err)
	}
	go (&Server{Backend: d, AllowGID: os.Getgid(), Audit: &audit.Log{Path: cfg.Admin.AuditLog}}).Serve(ln)
	defer ln.Close()
	c := Client{Socket: sock}
	ctx := WithActor(context.Background(), model.Actor{User: "alice"})

	l, err := c.AppProgress(ctx)
	if err != nil || len(l.Apps) != 1 || l.Apps[0].App != "immich" || len(l.Apps[0].Counters) != 4 {
		t.Fatalf("%+v %v", l, err)
	}
	if got := l.Apps[0].Counters[3]; got.Value != 5 || got.Percent != 50 {
		t.Fatalf("clip: %+v", got)
	}
	for _, call := range f.calls {
		if !strings.HasPrefix(call, "docker exec -e PGOPTIONS=-c default_transaction_read_only=on immich_postgres psql -X -U postgres -d immich -At -c SELECT ") {
			t.Fatalf("command: %s", call)
		}
	}
	if b, _ := os.ReadFile(cfg.Admin.AuditLog); strings.Contains(string(b), "app_progress") {
		t.Error("read operation audited")
	}

	// container stopped: no answer, no query (fresh helper: no cache)
	d2 := NewDirect(cfg)
	running = false
	f.calls = nil
	d2.progress.run, d2.progress.containers = d.progress.run, d.progress.containers
	if l, err := d2.AppProgress(ctx); err != nil || len(l.Apps) != 0 || len(f.calls) != 0 {
		t.Fatalf("stopped: %+v %v %v", l, err, f.calls)
	}

	// switched off in the configuration
	cfg.AppProgress.Enabled = false
	running = true
	d3 := NewDirect(cfg)
	d3.progress.run, d3.progress.containers = d.progress.run, d.progress.containers
	if l, _ := d3.AppProgress(ctx); len(l.Apps) != 0 || len(f.calls) != 0 {
		t.Fatalf("disabled: %+v %v", l, f.calls)
	}
}
