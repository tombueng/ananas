package priv

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nasportal/internal/audit"
	"nasportal/internal/cloudsync"
	"nasportal/internal/config"
	"nasportal/internal/model"
)

func TestCloudSyncOffRefusesEverything(t *testing.T) {
	cfg := config.Defaults()
	cfg.Helper.StateDir = t.TempDir()
	if cfg.CloudSync.Enabled {
		t.Fatal("cloud sync must be off by default")
	}
	d := NewDirect(cfg)
	ctx := WithActor(context.Background(), model.Actor{User: "alice"})
	st, err := d.CloudSyncStatus(ctx)
	if err != nil || st.Enabled || len(st.Remotes) != 0 || len(st.Jobs) != 0 {
		t.Errorf("status: %v %+v", err, st)
	}
	req := cloudsync.Request{Action: cloudsync.ActRemoteSave, Remote: &cloudsync.RemoteInput{Name: "b2", Type: "b2", Create: true,
		Credentials: map[string]string{"account": "x1234", "key": "y1234567"}}}
	if _, err := d.CloudSyncPlan(ctx, req); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("plan: %v", err)
	}
	if _, err := d.CloudSyncApply(ctx, req, "x"); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("apply: %v", err)
	}
	if _, err := d.CloudSyncTest(ctx, "b2"); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("test: %v", err)
	}
	if _, err := d.CloudSyncDryResult(ctx, "j"); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("dryrun: %v", err)
	}
	if _, err := d.CloudSyncLog(ctx, "j", ""); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("log: %v", err)
	}
	// through the helper's operation table, too
	for _, op := range []string{"cloudsync.plan", "cloudsync.apply", "cloudsync.test", "cloudsync.dryrun", "cloudsync.log"} {
		def, ok := adminOps[op]
		if !ok {
			t.Fatalf("operation %s is not registered", op)
		}
		if _, err := def.fn(ctx, d, Args{CloudSync: &CloudSyncArgs{Request: req, Name: "b2", Confirm: "x"}}); model.KindOf(err) != model.KindUnavailable {
			t.Errorf("%s while off: %v", op, err)
		}
	}
	// nothing was created
	if _, err := os.Stat(filepath.Join(cfg.Helper.StateDir, "cloudsync")); err == nil {
		t.Error("a state folder appeared although the function is off")
	}
	// audit: changes and the connection test are audited, reads are not
	for op, mut := range map[string]bool{"cloudsync.status": false, "cloudsync.plan": false, "cloudsync.dryrun": false, "cloudsync.log": false, "cloudsync.apply": true, "cloudsync.test": true} {
		if adminOps[op].mutating != mut {
			t.Errorf("%s mutating = %v", op, adminOps[op].mutating)
		}
	}
}

func TestCloudSyncApplyAsJobAndAuditMasksSecrets(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Defaults()
	cfg.CloudSync.Enabled = true
	cfg.Helper.StateDir = filepath.Join(dir, "state")
	cfg.Admin.JobsDir = filepath.Join(dir, "jobs")
	root := filepath.Join(dir, "root")
	for _, p := range []string{"usr/bin", "etc/ananas", "volume1/Fotos"} {
		_ = os.MkdirAll(filepath.Join(root, p), 0o755)
	}
	_ = os.WriteFile(filepath.Join(root, "usr/bin/rclone"), []byte("x"), 0o755)
	d := NewDirect(cfg)
	d.cloudSyncSt.tweak = func(s *cloudsync.Service) {
		s.Root = root
		s.StatusFile = ""
		s.RAMMB = func() int { return 8192 }
		s.Run = func(_ context.Context, _ string, name string, args ...string) (string, error) { return "", nil }
		s.Shares = func() ([]cloudsync.ShareDef, error) {
			return []cloudsync.ShareDef{{Name: "Fotos", Path: "/volume1/Fotos"}}, nil
		}
	}
	ctx := WithActor(context.Background(), model.Actor{User: "alice"})
	const key = "K001SuperSecretApplicationKey99"
	req := cloudsync.Request{Action: cloudsync.ActRemoteSave, Remote: &cloudsync.RemoteInput{Name: "b2", Type: "b2", Create: true,
		Credentials: map[string]string{"account": "0012345abc", "key": key}}}
	p, err := d.CloudSyncPlan(ctx, req)
	if err != nil || !p.OK || p.Confirm != "Create connection b2 (b2)" {
		t.Fatalf("plan: %v %+v", err, p)
	}
	if _, err := d.CloudSyncApply(ctx, req, "wrong"); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("wrong confirmation: %v", err)
	}
	ref, err := d.CloudSyncApply(ctx, req, p.Confirm)
	if err != nil || ref.Job == "" {
		t.Fatalf("apply: %v %+v", err, ref)
	}
	var job model.JobInfo
	var out model.JobOutput
	for i := 0; i < 300; i++ {
		if out, err = d.JobGet(ctx, ref.Job, 0); err == nil && out.Job.State != "running" {
			job = out.Job
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if job.State != "ok" || job.User != "alice" {
		t.Fatalf("job: %+v %v", job, err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "etc/ananas/rclone.conf")); !strings.Contains(string(b), key) {
		t.Errorf("rclone.conf: %s", b)
	}
	// nothing the job printed or the status shows contains the key
	ob, _ := json.Marshal(out)
	st, _ := d.CloudSyncStatus(ctx)
	sb, _ := json.Marshal(st)
	if strings.Contains(string(ob)+string(sb), key) {
		t.Error("the key is in the job output or the status")
	}
	if !st.Enabled || len(st.Remotes) != 1 || !st.Remotes[0].Has["key"] {
		t.Errorf("status: %+v", st.Remotes)
	}
	// the audit log: the request as the helper audits it (Args as JSON, cleaned by audit.Clean)
	raw, _ := json.Marshal(Args{CloudSync: &CloudSyncArgs{Request: req, Confirm: p.Confirm}})
	var params map[string]any
	_ = json.Unmarshal(raw, &params)
	cleaned, _ := json.Marshal(audit.Clean(params))
	if strings.Contains(string(cleaned), key) || strings.Contains(string(cleaned), "0012345abc") {
		t.Errorf("the audit entry holds a secret: %s", cleaned)
	}
	if !strings.Contains(string(cleaned), `"name":"b2"`) {
		t.Errorf("the audit entry lost the names: %s", cleaned)
	}
}
