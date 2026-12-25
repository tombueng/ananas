package priv

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"nasportal/internal/config"
	"nasportal/internal/memory"
	"nasportal/internal/model"
)

func TestMemoryOffRefusesEverything(t *testing.T) {
	cfg := config.Defaults()
	cfg.Helper.StateDir = t.TempDir()
	d := NewDirect(cfg)
	ctx := WithActor(context.Background(), model.Actor{User: "alice"})
	st, err := d.MemoryStatus(ctx)
	if err != nil || st.Enabled || len(st.Sysctl) != 0 {
		t.Errorf("status: %v %+v", err, st)
	}
	req := memory.Request{Sysctl: map[string]int64{"vm.swappiness": 10}}
	if _, err := d.MemoryPlan(ctx, req); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("plan: %v", err)
	}
	if _, err := d.MemoryApply(ctx, req, "vm.swappiness=10"); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("apply: %v", err)
	}
	if _, err := d.MemoryRevert(ctx, "x"); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("revert: %v", err)
	}
	for _, op := range []string{"memory.status", "memory.plan", "memory.apply", "memory.revert"} {
		if _, ok := adminOps[op]; !ok {
			t.Errorf("operation %s is not registered", op)
		}
	}
	if adminOps["memory.status"].mutating || adminOps["memory.plan"].mutating || !adminOps["memory.apply"].mutating || !adminOps["memory.revert"].mutating {
		t.Error("apply and revert are audited, status and plan are not")
	}
	// the same through the helper's dispatch: an operation of the table is refused as long as the switch is off
	if _, err := adminOps["memory.apply"].fn(ctx, d, Args{Memory: &MemoryArgs{Request: req, Confirm: "x"}}); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("dispatch: %v", err)
	}
}

func TestMemoryApplyAndRevertAsJobs(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Defaults()
	cfg.Memory.Enabled = true
	cfg.Helper.StateDir = filepath.Join(dir, "state")
	cfg.Admin.JobsDir = filepath.Join(dir, "jobs")
	root := filepath.Join(dir, "root")
	for k, v := range map[string]string{"proc/meminfo": "MemTotal: 4194304 kB\nMemAvailable: 2097152 kB\n", "proc/swaps": "Filename Type Size Used Priority\n",
		"proc/sys/vm/swappiness": "60\n"} {
		_ = os.MkdirAll(filepath.Dir(filepath.Join(root, k)), 0o755)
		if err := os.WriteFile(filepath.Join(root, k), []byte(v), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var mu sync.Mutex
	var calls []string
	d := NewDirect(cfg)
	d.mem.tweak = func(s *memory.Service) {
		s.Root = root
		fake := func(_ context.Context, _ string, name string, args ...string) (string, error) {
			mu.Lock()
			defer mu.Unlock()
			calls = append(calls, name+" "+strings.Join(args, " "))
			if name == "findmnt" {
				return "ext4", nil
			}
			return "", nil
		}
		s.Run, s.Priv = fake, fake
	}
	ctx := WithActor(context.Background(), model.Actor{User: "alice"})
	wait := func(ref model.JobRef) model.JobInfo {
		for i := 0; i < 300; i++ {
			if out, err := d.JobGet(ctx, ref.Job, 0); err == nil && out.Job.State != "running" {
				return out.Job
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("job did not end")
		return model.JobInfo{}
	}
	req := memory.Request{Sysctl: map[string]int64{"vm.swappiness": 10}}
	if _, err := d.MemoryApply(ctx, req, "wrong"); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("wrong confirmation: %v", err)
	}
	ref, err := d.MemoryApply(ctx, req, "vm.swappiness=10")
	if err != nil || ref.Job == "" {
		t.Fatalf("%v %+v", err, ref)
	}
	if j := wait(ref); j.State != "ok" || j.User != "alice" {
		t.Fatalf("job: %+v", j)
	}
	b, _ := os.ReadFile(filepath.Join(root, "etc/sysctl.d/91-ananas-memory.conf"))
	if !strings.Contains(string(b), "vm.swappiness = 10") {
		t.Errorf("file: %q", b)
	}
	mu.Lock()
	ok := false
	for _, c := range calls {
		ok = ok || c == "sysctl -w vm.swappiness=10"
	}
	mu.Unlock()
	if !ok {
		t.Errorf("calls: %v", calls)
	}
	st, _ := d.MemoryStatus(ctx)
	if !st.Enabled || st.Revert == nil || st.Revert.Title != "vm.swappiness=10" {
		t.Fatalf("status: %+v", st)
	}
	ref, err = d.MemoryRevert(ctx, st.Revert.Title)
	if err != nil {
		t.Fatal(err)
	}
	if j := wait(ref); j.State != "ok" {
		t.Fatalf("revert job: %+v", j)
	}
	if _, err := os.Stat(filepath.Join(root, "etc/sysctl.d/91-ananas-memory.conf")); err == nil {
		t.Error("the file remains after the undo")
	}
}
