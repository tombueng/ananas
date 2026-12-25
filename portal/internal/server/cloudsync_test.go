package server

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"nasportal/internal/config"
	"nasportal/internal/mock"
)

func newCloudSyncServer(t *testing.T, on bool) *httptest.Server {
	t.Helper()
	t.Setenv("TMPDIR", t.TempDir())
	cfg, err := config.Parse(config.Example())
	if err != nil {
		t.Fatal(err)
	}
	cfg.Tenants.Enabled = true
	cfg.CloudSync.Enabled = on
	static := fstest.MapFS{"index.html": {Data: []byte("<!doctype html><title>x</title>")}}
	s := New(cfg, mock.New(cfg), static, Options{Version: "test"})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	s.Run(ctx)
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return ts
}

func TestCloudSyncAPI(t *testing.T) {
	ts := newCloudSyncServer(t, true)
	anon := &client{t: t, base: ts.URL}
	if r, _ := anon.do("GET", "/api/cloudsync", "", nil); r.StatusCode != 401 {
		t.Fatalf("without session: %d", r.StatusCode)
	}
	adm := login(t, ts, "admin", "admin")
	r, m := adm.do("GET", "/api/cloudsync", "")
	if r.StatusCode != 200 || m["enabled"] != true || m["ram_ok"] != true || len(m["types"].([]any)) != 7 || len(m["jobs"].([]any)) != 2 {
		t.Fatalf("status: %d %v", r.StatusCode, m)
	}
	if _, meta := adm.do("GET", "/api/meta", ""); meta["capabilities"].(map[string]any)["cloudsync"] != true {
		t.Errorf("meta: %v", meta["capabilities"])
	}
	// the answer holds no secret of the demo connections
	raw, body := adm.raw("/api/cloudsync")
	_ = raw
	for _, s := range []string{"K001demoApplicationKey", "demoSecretAccessKey", "AKIADEMO", "demoObscuredPassword"} {
		if strings.Contains(body, s) {
			t.Errorf("the status holds %q", s)
		}
	}
	// plan of a new connection: validation and the confirmation text
	r, m = adm.do("POST", "/api/cloudsync/plan", `{"request":{"action":"remote_save","remote":{"name":"B2","type":"b2","create":true}}}`)
	if r.StatusCode != 200 || m["ok"] != false || m["blockers"].([]any)[0].(map[string]any)["code"] != "name_invalid" {
		t.Fatalf("plan refused: %d %v", r.StatusCode, m)
	}
	req := `{"action":"remote_save","remote":{"name":"minio","type":"s3","create":true,"options":{"provider":"Minio","endpoint":"minio.example.org:9000"},"credentials":{"access_key_id":"minioadmin1","secret_access_key":"minio-secret-0123456789"}}}`
	r, m = adm.do("POST", "/api/cloudsync/plan", `{"request":`+req+`}`)
	if r.StatusCode != 200 || m["ok"] != true || m["confirm"] != "Create connection minio (s3)" {
		t.Fatalf("plan: %d %v", r.StatusCode, m)
	}
	if b := flattenStrings(m); strings.Contains(b, "minio-secret") {
		t.Error("the plan holds the secret")
	}
	if r, _ := adm.do("POST", "/api/cloudsync/apply", `{"request":`+req+`,"confirm":"nope"}`); r.StatusCode != 400 {
		t.Fatalf("wrong confirmation: %d", r.StatusCode)
	}
	r, m = adm.do("POST", "/api/cloudsync/apply", `{"request":`+req+`,"confirm":"Create connection minio (s3)"}`)
	if r.StatusCode != 200 || m["job"] == nil || m["job"] == "" {
		t.Fatalf("apply: %d %v", r.StatusCode, m)
	}
	waitSFTPJob(t, adm, m)
	_, body = adm.raw("/api/cloudsync")
	if !strings.Contains(body, `"minio"`) || strings.Contains(body, "minio-secret") || strings.Contains(body, "minioadmin1") {
		t.Errorf("status after save: %s", body)
	}
	// the job output has no secret either
	_, out := adm.raw("/api/jobs/" + m["job"].(string))
	if strings.Contains(out, "minio-secret") {
		t.Error("the job output holds the secret")
	}
	// connection test (the demo answers an error for broken-s3, with the message cleaned)
	r, m = adm.do("POST", "/api/cloudsync/test", `{"name":"broken-s3"}`)
	if r.StatusCode != 200 || m["ok"] != false || !strings.Contains(m["message"].(string), "SignatureDoesNotMatch") || strings.Contains(m["message"].(string), "demoSecretAccessKey") {
		t.Fatalf("test: %d %v", r.StatusCode, m)
	}
	r, m = adm.do("POST", "/api/cloudsync/test", `{"name":"b2-backup"}`)
	if r.StatusCode != 200 || m["ok"] != true || len(m["entries"].([]any)) != 3 {
		t.Fatalf("test ok: %d %v", r.StatusCode, m)
	}
	// the mirror job cannot be armed without a dry run, and cannot run
	for _, a := range []string{`{"action":"job_arm","name":"dokumente-spiegel"}`, `{"action":"job_run","name":"dokumente-spiegel"}`} {
		r, m = adm.do("POST", "/api/cloudsync/plan", `{"request":`+a+`}`)
		if r.StatusCode != 200 || m["ok"] != false {
			t.Errorf("%s: %d %v", a, r.StatusCode, m)
		}
	}
	if r, _ := adm.do("GET", "/api/cloudsync/dryrun?name=dokumente-spiegel", ""); r.StatusCode != 404 {
		t.Errorf("dry run result before any: %d", r.StatusCode)
	}
	if r, m := adm.do("GET", "/api/cloudsync/log?name=fotos-nach-b2", ""); r.StatusCode != 200 || len(m["lines"].([]any)) == 0 {
		t.Errorf("log: %d %v", r.StatusCode, m)
	}
	// CSRF
	if r, _ := adm.client.do("POST", "/api/cloudsync/plan", `{}`, nil); r.StatusCode != 403 {
		t.Errorf("without CSRF header: %d", r.StatusCode)
	}
}

func flattenStrings(m map[string]any) string {
	var sb strings.Builder
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, e := range x {
				sb.WriteString(k + "=")
				walk(e)
			}
		case []any:
			for _, e := range x {
				walk(e)
			}
		case string:
			sb.WriteString(x + ";")
		}
	}
	walk(m)
	return sb.String()
}

func TestCloudSyncOffAndTenants(t *testing.T) {
	ts := newCloudSyncServer(t, false)
	adm := login(t, ts, "admin", "admin")
	r, m := adm.do("GET", "/api/cloudsync", "")
	if r.StatusCode != 200 || m["enabled"] != false {
		t.Fatalf("off status: %d %v", r.StatusCode, m)
	}
	if _, meta := adm.do("GET", "/api/meta", ""); meta["capabilities"].(map[string]any)["cloudsync"] != false {
		t.Errorf("meta: %v", meta["capabilities"])
	}
	for _, p := range [][3]string{{"POST", "/api/cloudsync/plan", `{"request":{"action":"job_run","name":"x1"}}`}, {"POST", "/api/cloudsync/apply", `{"request":{},"confirm":"x"}`},
		{"POST", "/api/cloudsync/test", `{"name":"b2-backup"}`}, {"GET", "/api/cloudsync/log?name=x1", ""}, {"GET", "/api/cloudsync/dryrun?name=x1", ""}} {
		if r, _ := adm.do(p[0], p[1], p[2]); r.StatusCode != 503 {
			t.Errorf("%s %s while off: %d", p[0], p[1], r.StatusCode)
		}
	}
	// tenant members never reach it, even a tenant administrator; neither does a sysadmin acting in a tenant
	anna := login(t, ts, "meier.anna", pwAnna)
	for _, p := range [][2]string{{"GET", "/api/cloudsync"}, {"GET", "/api/cloudsync/log"}, {"GET", "/api/cloudsync/dryrun"}, {"POST", "/api/cloudsync/plan"},
		{"POST", "/api/cloudsync/apply"}, {"POST", "/api/cloudsync/test"}} {
		if r, _ := anna.do(p[0], p[1], "{}"); r.StatusCode != 403 {
			t.Errorf("tenant admin %s %s: %d", p[0], p[1], r.StatusCode)
		}
	}
	if r, _ := adm.do("POST", "/api/tenants/meier/enter", ""); r.StatusCode != 200 {
		t.Fatal("enter")
	}
	if r, _ := adm.do("GET", "/api/cloudsync", ""); r.StatusCode != 403 {
		t.Errorf("acting in a tenant: %d", r.StatusCode)
	}
}

// With cloud sync switched on and a tenant, the tenant still gets 403 on a device where it is on.
func TestCloudSyncTenantForbiddenWhenOn(t *testing.T) {
	ts := newCloudSyncServer(t, true)
	anna := login(t, ts, "meier.anna", pwAnna)
	for _, p := range [][2]string{{"GET", "/api/cloudsync"}, {"POST", "/api/cloudsync/plan"}, {"POST", "/api/cloudsync/apply"}, {"POST", "/api/cloudsync/test"}} {
		if r, _ := anna.do(p[0], p[1], "{}"); r.StatusCode != 403 {
			t.Errorf("tenant admin %s %s: %d", p[0], p[1], r.StatusCode)
		}
	}
}
