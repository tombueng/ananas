package priv

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"nasportal/internal/audit"
	"nasportal/internal/autoupdate"
	"nasportal/internal/config"
	"nasportal/internal/jobs"
	"nasportal/internal/model"
)

func auFixture(t *testing.T, root, rel, fixture string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "autoupdate", "testdata", fixture))
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// newAutoUpdate returns a helper client whose root is a temporary tree and whose programs are fake.
func newAutoUpdate(t *testing.T) (Client, *Direct, *audit.Log, string, *[]string) {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "root")
	cfg := config.Defaults()
	cfg.Admin.JobsDir = filepath.Join(dir, "jobs")
	auFixture(t, root, autoupdate.AppStatusFile, "app-update.json")
	auFixture(t, root, autoupdate.HAStatusFile, "ha-status.json")
	auFixture(t, root, autoupdate.HAScript, "ha-status.json") // any file: only its existence counts
	var mu sync.Mutex
	var calls []string
	d := NewDirect(cfg)
	d.autoUpd.tweak = func(s *autoupdate.Service) {
		s.Root = root
		s.Run = func(_ context.Context, _ string, name string, args ...string) (string, error) {
			mu.Lock()
			defer mu.Unlock()
			calls = append(calls, name+" "+strings.Join(args, " "))
			if name == "systemctl" && args[0] == "is-active" {
				return "inactive", model.Errorf(model.KindInternal, "exit 3")
			}
			return "", nil
		}
	}
	d.autoUpd.exec = func(argv ...string) jobs.Runner {
		return func(_ context.Context, emit func(string)) error {
			mu.Lock()
			calls = append(calls, "job "+strings.Join(argv, " "))
			mu.Unlock()
			emit("checked")
			return nil
		}
	}
	log := &audit.Log{Path: filepath.Join(dir, "audit.log")}
	return NewLocal(d, log), d, log, root, &calls
}

func TestAutoUpdateOpsRegistered(t *testing.T) {
	for op, mutating := range map[string]bool{"updates.auto_status": false, "updates.app_mode": true, "updates.ha_settings": true,
		"updates.ha_check": true, "updates.ha_run": true} {
		def, ok := adminOps[op]
		if !ok || def.mutating != mutating {
			t.Errorf("%s: registered=%v mutating=%v", op, ok, def.mutating)
		}
	}
}

func TestAutoUpdateThroughHelperWithAudit(t *testing.T) {
	c, _, log, root, calls := newAutoUpdate(t)
	ctx := WithActor(context.Background(), model.Actor{User: "alice", IP: "192.168.1.30"})

	st, err := c.AutoUpdateStatus(ctx)
	if err != nil || len(st.Apps.Projects) != 7 || !st.HA.Available || st.HA.Status == nil {
		t.Fatalf("status: %v %+v", err, st)
	}
	if err := c.AutoUpdateAppMode(ctx, "paperless", "auto"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(root, autoupdate.AppStateDir, autoupdate.ModesFile))
	if err != nil || !strings.Contains(string(b), `"paperless": "auto"`) {
		t.Fatalf("modes.json: %s %v", b, err)
	}
	if err := c.AutoUpdateHASettings(ctx, autoupdate.HASettings{Apps: true, Supervisor: true, Core: true, Time: "03:10", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := c.AutoUpdateHARun(ctx); err != nil {
		t.Fatal(err)
	}
	ref, err := c.AutoUpdateHACheck(ctx)
	if err != nil || ref.Job == "" {
		t.Fatalf("check: %v %+v", err, ref)
	}
	for i := 0; i < 300; i++ {
		if out, err := c.JobGet(ctx, ref.Job, 0); err == nil && out.Job.State != "running" {
			if out.Job.State != "done" && out.Job.State != "ok" {
				t.Logf("job state %s", out.Job.State)
			}
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(strings.Join(*calls, "\n"), "job /usr/local/sbin/ananas-ha-update --check") ||
		!strings.Contains(strings.Join(*calls, "\n"), "systemctl start --no-block -- ananas-ha-update.service") {
		t.Errorf("calls: %v", *calls)
	}

	// requests are refused with 400-type errors, and audited as errors; the read-only status is not audited
	if err := c.AutoUpdateAppMode(ctx, "../x", "auto"); model.KindOf(err) != model.KindInvalid {
		t.Errorf("bad project: %v", err)
	}
	if err := c.AutoUpdateAppMode(ctx, "paperless", "sometimes"); model.KindOf(err) != model.KindInvalid {
		t.Errorf("bad mode: %v", err)
	}
	if err := c.AutoUpdateAppMode(ctx, "not-in-status", "off"); model.KindOf(err) != model.KindInvalid {
		t.Errorf("unknown project: %v", err)
	}
	if err := c.AutoUpdateHASettings(ctx, autoupdate.HASettings{Time: "7:00"}); model.KindOf(err) != model.KindInvalid {
		t.Errorf("bad time: %v", err)
	}
	if err := c.call(ctx, "updates.ha_settings", Args{}, nil); model.KindOf(err) != model.KindInvalid {
		t.Errorf("missing settings: %v", err)
	}
	es, _ := log.Tail(50)
	var okN, errN int
	for _, e := range es {
		if e.Action == "updates.auto_status" {
			t.Error("status was audited")
		}
		if !strings.HasPrefix(e.Action, "updates.") {
			continue
		}
		if e.User != "alice" {
			t.Errorf("audit user: %+v", e)
		}
		if e.Result == "ok" {
			okN++
		} else {
			errN++
		}
	}
	if okN != 4 || errN != 5 {
		t.Errorf("audit: %d ok, %d errors: %+v", okN, errN, es)
	}
	// the mode file only has the one valid entry
	b, _ = os.ReadFile(filepath.Join(root, autoupdate.AppStateDir, autoupdate.ModesFile))
	if strings.Count(string(b), ":") != 1 {
		t.Errorf("modes.json: %s", b)
	}
}

func TestAutoUpdateWithoutScriptRefuses(t *testing.T) {
	c, d, _, root, _ := newAutoUpdate(t)
	_ = os.Remove(filepath.Join(root, autoupdate.HAScript))
	ctx := WithActor(context.Background(), model.Actor{User: "alice"})
	if _, err := c.AutoUpdateHACheck(ctx); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("check: %v", err)
	}
	if err := c.AutoUpdateHARun(ctx); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("run: %v", err)
	}
	if err := c.AutoUpdateHASettings(ctx, autoupdate.HASettings{Time: "03:40"}); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("settings: %v", err)
	}
	if st, _ := c.AutoUpdateStatus(ctx); st.HA.Available {
		t.Error("HA reported available without the script")
	}
	_ = d
}

func TestAutoUpdateHelperRefusesUnknownOperations(t *testing.T) {
	c, _, _, _, _ := newAutoUpdate(t)
	ctx := WithActor(context.Background(), model.Actor{User: "alice"})
	for _, op := range []string{"updates.install", "updates.app_update", "updates.ha_restore", "updates.auto_mode", "updates.ha_run_now"} {
		if err := c.call(ctx, op, Args{}, nil); model.KindOf(err) != model.KindInvalid {
			t.Errorf("%s: %v", op, err)
		}
	}
}
