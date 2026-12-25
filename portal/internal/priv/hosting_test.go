package priv

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"nasportal/internal/config"
	"nasportal/internal/hosting"
	"nasportal/internal/model"
	"nasportal/internal/tenant"
)

func TestHostingOffAnswersUnavailable(t *testing.T) {
	cfg := config.Defaults()
	cfg.Helper.StateDir = t.TempDir()
	d := NewDirect(cfg)
	ctx := WithActor(context.Background(), model.Actor{User: "alice"})
	if _, err := d.HostingList(ctx); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("list: %v", err)
	}
	if _, err := d.HostingApply(ctx, hosting.Request{Action: hosting.ActCreate, ID: "x1", Runtime: "static"}); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("apply: %v", err)
	}
	for _, op := range []string{"hosting.list", "hosting.get", "hosting.apply", "hosting.logs", "hosting.stats", "hosting.domain_check",
		"hosting.domain_certificate", "hosting.cron_runs"} {
		if _, ok := adminOps[op]; !ok {
			t.Errorf("operation %s is not registered", op)
		}
	}
	if !adminOps["hosting.apply"].mutating || !adminOps["hosting.domain_certificate"].mutating {
		t.Error("changing operations are audited")
	}
	for _, op := range []string{"hosting.list", "hosting.get", "hosting.logs", "hosting.stats", "hosting.domain_check", "hosting.cron_runs"} {
		if adminOps[op].mutating {
			t.Errorf("%s only reads", op)
		}
	}
	if _, err := d.HostingDomainCheck(ctx, "x1", "a.example.org"); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("domain check: %v", err)
	}
	if _, err := d.HostingCronRuns(ctx, "x1"); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("cron runs: %v", err)
	}
}

// The helper starts the job through the same Service path: create, then a rolling update, with the
// fake engine and gateway, through Direct.HostingApply and the job manager.
func TestHostingApplyStartsJob(t *testing.T) {
	cfg := config.Defaults()
	dir := t.TempDir()
	cfg.Hosting.Enabled = true
	cfg.Helper.StateDir = filepath.Join(dir, "state")
	cfg.Admin.JobsDir = filepath.Join(dir, "jobs")
	d := NewDirect(cfg)
	eng := hosting.NewFakeEngine()
	d.hosting.svc = &hosting.Service{
		Config: hosting.Config{StateDir: filepath.Join(dir, "h"), SysBase: filepath.Join(dir, "sites"), PortMin: 18000, PortMax: 18010,
			HealthTimeout: 2 * time.Second, PollEvery: time.Millisecond},
		Store: &hosting.Store{}, Engine: eng, Gateway: hosting.NewFakeGateway(), Host: hosting.NoopHost{}, Auth: hostingTestAuth{}}
	ctx := WithActor(context.Background(), model.Actor{User: "alice"})
	ref, err := d.HostingApply(ctx, hosting.Request{Action: hosting.ActCreate, ID: "blog", Runtime: "static", Domains: &[]string{"blog.example.org"}})
	if err != nil || ref.Job == "" || ref.Target != "blog" {
		t.Fatalf("%v %+v", err, ref)
	}
	for i := 0; i < 200; i++ {
		if out, err := d.JobGet(ctx, ref.Job, 0); err == nil && out.Job.State != "running" {
			if out.Job.State != "ok" {
				t.Fatalf("job: %+v", out.Job)
			}
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	ov, err := d.HostingList(ctx)
	if err != nil || len(ov.Sites) != 1 || ov.Sites[0].State != hosting.StateRunning {
		t.Fatalf("%v %+v", err, ov.Sites)
	}
	if _, err := d.HostingGet(ctx, "other"); model.KindOf(err) != model.KindNotFound {
		t.Errorf("%v", err)
	}
}

type hostingTestAuth struct{}

func (hostingTestAuth) IsSysadmin(u string) bool { return u == "alice" }
func (hostingTestAuth) Tenants() (tenant.State, error) {
	return tenant.State{}, nil
}

// The certificate operation always runs the certificate action, whatever the request says.
func TestHostingDomainCertificateFixesTheAction(t *testing.T) {
	cfg := config.Defaults()
	dir := t.TempDir()
	cfg.Hosting.Enabled = true
	cfg.Helper.StateDir = filepath.Join(dir, "state")
	cfg.Admin.JobsDir = filepath.Join(dir, "jobs")
	d := NewDirect(cfg)
	eng, gw, cb := hosting.NewFakeEngine(), hosting.NewFakeGateway(), hosting.NewFakeCertbot()
	n := hosting.NewFakeNet()
	n.IPs["blog.example.net"] = []string{"203.0.113.7"}
	d.hosting.svc = &hosting.Service{
		Config: hosting.Config{StateDir: filepath.Join(dir, "h"), SysBase: filepath.Join(dir, "sites"), PortMin: 18000, PortMax: 18010,
			HealthTimeout: 2 * time.Second, PollEvery: time.Millisecond},
		Store: &hosting.Store{}, Engine: eng, Gateway: gw, Host: hosting.NoopHost{}, Auth: hostingTestAuth{}, Net: n, Certbot: cb}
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
	ref, err := d.HostingApply(ctx, hosting.Request{Action: hosting.ActCreate, ID: "blog", Runtime: "static", Domains: &[]string{"blog.example.net"}})
	if err != nil {
		t.Fatal(err)
	}
	wait(ref)
	// a delete smuggled through the certificate operation is not a delete
	if _, err := d.HostingDomainCertificate(ctx, hosting.Request{Action: hosting.ActDelete, ID: "blog", Confirm: "blog", Domain: "blog.example.net"}); model.KindOf(err) != model.KindInvalid {
		t.Errorf("a wrong confirmation must stop the request: %v", err)
	}
	if ov, _ := d.HostingList(ctx); len(ov.Sites) != 1 {
		t.Fatalf("the site is gone: %+v", ov.Sites)
	}
	rep, err := d.HostingDomainCheck(ctx, "blog", "blog.example.net")
	if err != nil || !rep.Ready {
		t.Fatalf("%v %+v", err, rep)
	}
	ref, err = d.HostingDomainCertificate(ctx, hosting.Request{ID: "blog", Domain: "blog.example.net", Test: true})
	if err != nil {
		t.Fatal(err)
	}
	if j := wait(ref); j.State != "ok" {
		t.Fatalf("%+v", j)
	}
	if len(cb.Calls) != 1 || cb.Calls[0][len(cb.Calls[0])-1] != "--dry-run" {
		t.Errorf("calls: %v", cb.Calls)
	}
	if runs, err := d.HostingCronRuns(ctx, "blog"); err != nil || len(runs) != 0 {
		t.Errorf("%v %v", err, runs)
	}
}
