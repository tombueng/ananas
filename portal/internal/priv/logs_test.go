package priv

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nasportal/internal/config"
	"nasportal/internal/logs"
	"nasportal/internal/model"
)

func TestLogsOpsAreRegistered(t *testing.T) {
	want := map[string]bool{"logs.sources": false, "logs.query": false, "logs.overview": false, "logs.health": false,
		"logs.plan": false, "logs.vacuum_plan": false, "logs.apply": true, "logs.revert": true, "logs.vacuum": true}
	for op, mutating := range want {
		def, ok := adminOps[op]
		if !ok {
			t.Errorf("operation %s is not registered", op)
			continue
		}
		if def.mutating != mutating {
			t.Errorf("%s: mutating = %v, want %v (apply, undo and vacuum are audited, reads are not)", op, def.mutating, mutating)
		}
	}
}

func logsDirect(t *testing.T, manage bool) (*Direct, string) {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Defaults()
	cfg.Logs.Manage = manage
	cfg.Helper.StateDir = filepath.Join(dir, "state")
	cfg.Admin.JobsDir = filepath.Join(dir, "jobs")
	cfg.Logs.SambaLog = ""
	d := NewDirect(cfg)
	root := filepath.Join(dir, "root")
	for k, v := range map[string]string{"etc/systemd/journald.conf": "[Journal]\nStorage=persistent\n"} {
		os.MkdirAll(filepath.Dir(filepath.Join(root, k)), 0o755)
		os.WriteFile(filepath.Join(root, k), []byte(v), 0o644)
	}
	os.MkdirAll(filepath.Join(root, "var/log/journal/abc"), 0o755)
	var calls []string
	d.run = func(_ context.Context, _ string, name string, args ...string) (string, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		return "", nil
	}
	d.logs.tweak = func(s *logs.Service, m *logs.Manager) {
		m.Root = root
		m.Run = d.run
		s.Sysadmin = func(u string) bool { return u == "alice" }
		s.Journal = func(context.Context, []string) ([]byte, error) { return nil, nil }
		s.Containers = func(context.Context) ([]string, error) { return []string{"web"}, nil }
		s.DockerLogs = func(context.Context, string, int) ([]string, error) { return []string{"2026-12-03T21:00:00Z up"}, nil }
	}
	_ = calls
	return d, root
}

func TestLogsOffByDefaultInTheHelper(t *testing.T) {
	d, root := logsDirect(t, false)
	ctx := WithActor(context.Background(), model.Actor{User: "alice"})
	// reading works
	src, err := d.LogsSources(ctx)
	if err != nil || !src.Admin || len(src.Sources) == 0 {
		t.Errorf("sources: %v %+v", err, src)
	}
	res, err := d.LogsQuery(ctx, logs.Query{Sources: []string{"container:web"}})
	if err != nil || len(res.Entries) != 1 {
		t.Errorf("query: %v %+v", err, res)
	}
	h, err := d.LogsHealth(ctx)
	if err != nil || h.Manage {
		t.Errorf("health: %v manage=%v", err, h.Manage)
	}
	// changing does not
	req := logs.Request{MaxUseMiB: 200}
	if _, err := d.LogsPlan(ctx, req); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("plan: %v", err)
	}
	if _, err := d.LogsApply(ctx, req, "x"); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("apply: %v", err)
	}
	if _, err := d.LogsRevert(ctx, "x"); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("revert: %v", err)
	}
	if _, err := d.LogsVacuumPlan(ctx, logs.VacuumRequest{SizeMiB: 100}); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("vacuum plan: %v", err)
	}
	if _, err := d.LogsVacuum(ctx, logs.VacuumRequest{SizeMiB: 100}, "x"); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("vacuum: %v", err)
	}
	// the same through the dispatch table
	for _, op := range []string{"logs.apply", "logs.revert", "logs.vacuum"} {
		if _, err := adminOps[op].fn(ctx, d, Args{Logs: &LogsArgs{Request: req, Vacuum: logs.VacuumRequest{SizeMiB: 100}, Confirm: "x"}}); model.KindOf(err) != model.KindUnavailable {
			t.Errorf("dispatch %s: %v", op, err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "etc/systemd/journald.conf.d/90-ananas.conf")); err == nil {
		t.Error("drop-in written")
	}
}

func TestLogsSettingsAreAdminOnly(t *testing.T) {
	d, _ := logsDirect(t, true)
	req := logs.Request{MaxUseMiB: 200}
	for _, who := range []model.Actor{{}, {User: "svetlana"}, {User: "meier.anna", Tenant: "meier"}, {User: "alice", Tenant: "meier", ActingAs: "admin"}} {
		ctx := WithActor(context.Background(), who)
		if _, err := d.LogsHealth(ctx); model.KindOf(err) != model.KindDenied {
			t.Errorf("%+v health: %v", who, err)
		}
		if _, err := d.LogsPlan(ctx, req); model.KindOf(err) != model.KindDenied {
			t.Errorf("%+v plan: %v", who, err)
		}
		if _, err := d.LogsApply(ctx, req, "x"); model.KindOf(err) != model.KindDenied {
			t.Errorf("%+v apply: %v", who, err)
		}
		if _, err := d.LogsRevert(ctx, "x"); model.KindOf(err) != model.KindDenied {
			t.Errorf("%+v revert: %v", who, err)
		}
		if _, err := d.LogsVacuum(ctx, logs.VacuumRequest{Days: 5}, "x"); model.KindOf(err) != model.KindDenied {
			t.Errorf("%+v vacuum: %v", who, err)
		}
		if _, err := d.LogsOverview(ctx); err == nil {
			t.Errorf("%+v overview", who)
		}
		if _, err := d.LogsQuery(ctx, logs.Query{Sources: []string{"container:web"}}); err == nil {
			t.Errorf("%+v read a container", who)
		}
	}
}

func TestLogsApplyAndRevertAsJobs(t *testing.T) {
	d, root := logsDirect(t, true)
	ctx := WithActor(context.Background(), model.Actor{User: "alice"})
	req := logs.Request{MaxUseMiB: 300, RetentionDays: 14}
	p, err := d.LogsPlan(ctx, req)
	if err != nil || !p.OK {
		t.Fatalf("plan: %v %+v", err, p)
	}
	if _, err := d.LogsApply(ctx, req, "wrong"); model.KindOf(err) != model.KindInvalid {
		t.Errorf("wrong confirmation: %v", err)
	}
	ref, err := d.LogsApply(ctx, req, p.Confirm)
	if err != nil {
		t.Fatal(err)
	}
	waitJob(t, d, ref.Job)
	f := filepath.Join(root, "etc/systemd/journald.conf.d/90-ananas.conf")
	if b, err := os.ReadFile(f); err != nil || !strings.Contains(string(b), "SystemMaxUse=300M") {
		t.Fatalf("drop-in: %v %q", err, b)
	}
	h, _ := d.LogsHealth(ctx)
	if h.Revert == nil || h.Revert.Title != p.Title || !h.Journal.Conf.Ours {
		t.Errorf("health: %+v", h)
	}
	ref, err = d.LogsRevert(ctx, p.Title)
	if err != nil {
		t.Fatal(err)
	}
	waitJob(t, d, ref.Job)
	if _, err := os.Stat(f); err == nil {
		t.Error("undo left the file")
	}
}

func waitJob(t *testing.T, d *Direct, id string) {
	t.Helper()
	for i := 0; i < 200; i++ {
		out, err := d.JobGet(context.Background(), id, 0)
		if err == nil && out.Job.State != "running" {
			if out.Job.State != "ok" {
				t.Fatalf("job %s: %s %v", id, out.Job.State, out.Lines)
			}
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("job did not finish")
}
