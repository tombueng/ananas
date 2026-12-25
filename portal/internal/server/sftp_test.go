package server

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"nasportal/internal/config"
	"nasportal/internal/mock"
)

func newSFTPServer(t *testing.T, on bool) *httptest.Server {
	t.Helper()
	t.Setenv("TMPDIR", t.TempDir())
	cfg, err := config.Parse(config.Example())
	if err != nil {
		t.Fatal(err)
	}
	cfg.Tenants.Enabled = true
	cfg.SFTP.Enabled = on
	static := fstest.MapFS{"index.html": {Data: []byte("<!doctype html><title>x</title>")}}
	s := New(cfg, mock.New(cfg), static, Options{Version: "test"})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	s.Run(ctx)
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return ts
}

const pubKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIIqI4910CfGV/VLbLTy6XXLKZwm/HZQSG/N0iAG0D29c phone"

func waitSFTPJob(t *testing.T, c *tclient, ref map[string]any) {
	t.Helper()
	for i := 0; i < 200; i++ {
		_, out := c.do("GET", "/api/jobs/"+ref["job"].(string), "")
		if j, ok := out["job"].(map[string]any); ok && j["state"] != "running" {
			if j["state"] != "ok" {
				t.Fatalf("job: %v", out)
			}
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("job did not end")
}

func TestSFTPAPI(t *testing.T) {
	ts := newSFTPServer(t, true)
	anon := &client{t: t, base: ts.URL}
	if r, _ := anon.do("GET", "/api/sftp", "", nil); r.StatusCode != 401 {
		t.Fatalf("without session: %d", r.StatusCode)
	}
	adm := login(t, ts, "admin", "admin")
	r, m := adm.do("GET", "/api/sftp", "")
	if r.StatusCode != 200 || m["enabled"] != true || m["port"].(float64) != 2023 {
		t.Fatalf("status: %d %v", r.StatusCode, m)
	}
	if _, meta := adm.do("GET", "/api/meta", ""); meta["capabilities"].(map[string]any)["sftp"] != true {
		t.Errorf("meta: %v", meta["capabilities"])
	}
	body := `{"action":"account_save","account":{"name":"anna","create":true,"active":true,"add_keys":["` + pubKey + `"],"grants":[{"share":"Fotos","path":"2024","write":true},{"share":"Dokumente"}]}}`
	r, m = adm.do("POST", "/api/sftp/plan", body)
	if r.StatusCode != 200 || m["ok"] != true || m["confirm"] != "save SFTP account anna" {
		t.Fatalf("plan: %d %v", r.StatusCode, m)
	}
	r, m = adm.do("POST", "/api/sftp/plan", `{"action":"account_save","account":{"name":"anna","create":true,"active":true,"add_keys":["`+pubKey+`"],"grants":[{"share":"VMs"}]}}`)
	if r.StatusCode != 200 || m["ok"] != false || len(m["blockers"].([]any)) == 0 {
		t.Fatalf("system folder: %d %v", r.StatusCode, m)
	}
	save := func(confirm string) (int, map[string]any) {
		r, m := adm.do("POST", "/api/sftp/accounts", `{"account":{"name":"anna","create":true,"active":true,"add_keys":["`+pubKey+`"],"grants":[{"share":"Fotos","path":"2024","write":true},{"share":"Dokumente"}]},"confirm":"`+confirm+`"}`)
		return r.StatusCode, m
	}
	if code, _ := save("nope"); code != 400 {
		t.Fatalf("wrong confirmation: %d", code)
	}
	code, m := save("save SFTP account anna")
	if code != 200 || m["job"] == nil || m["job"] == "" {
		t.Fatalf("save: %d %v", code, m)
	}
	waitSFTPJob(t, adm, m)
	_, st := adm.do("GET", "/api/sftp", "")
	accts := st["accounts"].([]any)
	if len(accts) != 1 {
		t.Fatalf("accounts: %v", st)
	}
	a := accts[0].(map[string]any)
	if a["state"] != "active" || len(a["keys"].([]any)) != 1 {
		t.Errorf("account: %v", a)
	}
	raw, _ := adm.raw("/api/sftp")
	buf := new(strings.Builder)
	b := make([]byte, 4096)
	for {
		n, err := raw.Body.Read(b)
		buf.Write(b[:n])
		if err != nil {
			break
		}
	}
	if strings.Contains(buf.String(), "AAAAC3NzaC1lZDI1NTE5AAAAIIqI4910CfGV") {
		t.Error("a public key is part of the status answer")
	}
	r, m = adm.do("POST", "/api/sftp/test", `{"name":"anna"}`)
	if r.StatusCode != 200 || len(m["mounts"].([]any)) != 2 {
		t.Fatalf("test: %d %v", r.StatusCode, m)
	}
	if r, _ := adm.do("GET", "/api/sftp/log", ""); r.StatusCode != 200 {
		t.Errorf("log: %d", r.StatusCode)
	}
	r, m = adm.do("POST", "/api/sftp/apply", `{"request":{"action":"service_on"},"confirm":"start SFTP access"}`)
	if r.StatusCode != 200 || m["job"] == nil {
		t.Fatalf("start: %d %v", r.StatusCode, m)
	}
	waitSFTPJob(t, adm, m)
	if _, st = adm.do("GET", "/api/sftp", ""); st["service"].(map[string]any)["active"] != "active" || st["connections"].(float64) != 1 {
		t.Errorf("after start: %v", st["service"])
	}
	if r, _ := adm.do("POST", "/api/sftp/revert", `{"confirm":"x"}`); r.StatusCode != 400 && r.StatusCode != 404 {
		t.Errorf("wrong undo: %d", r.StatusCode)
	}
	if r, _ := adm.client.do("POST", "/api/sftp/plan", `{}`, nil); r.StatusCode != 403 {
		t.Errorf("without CSRF header: %d", r.StatusCode)
	}
}

func TestSFTPOffAndTenants(t *testing.T) {
	ts := newSFTPServer(t, false)
	adm := login(t, ts, "admin", "admin")
	r, m := adm.do("GET", "/api/sftp", "")
	if r.StatusCode != 200 || m["enabled"] != false {
		t.Fatalf("off status: %d %v", r.StatusCode, m)
	}
	if _, meta := adm.do("GET", "/api/meta", ""); meta["capabilities"].(map[string]any)["sftp"] != false {
		t.Errorf("meta: %v", meta["capabilities"])
	}
	for _, p := range [][3]string{{"POST", "/api/sftp/plan", `{"action":"service_on"}`}, {"POST", "/api/sftp/test", `{"name":"anna"}`}, {"GET", "/api/sftp/log", ""},
		{"POST", "/api/sftp/apply", `{"request":{"action":"service_on"},"confirm":"x"}`}, {"POST", "/api/sftp/accounts", `{"account":{"name":"anna"},"confirm":"x"}`},
		{"POST", "/api/sftp/accounts/delete", `{"name":"anna","confirm":"x"}`}, {"POST", "/api/sftp/revert", `{"confirm":"x"}`}} {
		if r, _ := adm.do(p[0], p[1], p[2]); r.StatusCode != 503 {
			t.Errorf("%s %s while off: %d", p[0], p[1], r.StatusCode)
		}
	}
	anna := login(t, ts, "meier.anna", pwAnna)
	for _, p := range [][2]string{{"GET", "/api/sftp"}, {"GET", "/api/sftp/log"}, {"POST", "/api/sftp/plan"}, {"POST", "/api/sftp/test"}, {"POST", "/api/sftp/apply"},
		{"POST", "/api/sftp/accounts"}, {"POST", "/api/sftp/accounts/delete"}, {"POST", "/api/sftp/revert"}} {
		if r, _ := anna.do(p[0], p[1], "{}"); r.StatusCode != 403 {
			t.Errorf("tenant admin %s %s: %d", p[0], p[1], r.StatusCode)
		}
	}
	if r, _ := adm.do("POST", "/api/tenants/meier/enter", ""); r.StatusCode != 200 {
		t.Fatal("enter")
	}
	if r, _ := adm.do("GET", "/api/sftp", ""); r.StatusCode != 403 {
		t.Errorf("acting in a tenant: %d", r.StatusCode)
	}
}

func TestSFTPNotOnTenantAllowList(t *testing.T) {
	for _, p := range TenantRoutes() {
		if strings.Contains(p, "/api/sftp") {
			t.Errorf("tenant route %q", p)
		}
	}
}
