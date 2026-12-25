package server

import (
	"context"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"nasportal/internal/config"
	"nasportal/internal/mock"
)

func newRaidServer(t *testing.T, enabled bool) (*client, *mock.Source) {
	t.Helper()
	cfg, err := config.Parse(config.Example())
	if err != nil {
		t.Fatal(err)
	}
	cfg.StorageAssist.Enabled = enabled
	src := mock.New(cfg)
	src.SetStorageAssistPace(300*time.Millisecond, 1500*time.Millisecond)
	s := New(cfg, src, fstest.MapFS{"index.html": {Data: []byte("x")}}, Options{Version: "test"})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	s.Run(ctx)
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	c := &client{t: t, base: ts.URL}
	return c, src
}

func TestStorageAssistOffByDefault(t *testing.T) {
	c, _ := newRaidServer(t, false)
	if r, _ := c.do("GET", "/api/storage-assistant", "", nil); r.StatusCode != 401 {
		t.Fatalf("without session: %d", r.StatusCode)
	}
	c.login("admin", "admin")
	h := map[string]string{csrfHeader: c.csrf}
	r, m := c.do("GET", "/api/storage-assistant", "", nil)
	if r.StatusCode != 200 || m["enabled"] != false || m["stage"] != "disabled" || len(m["candidates"].([]any)) != 0 {
		t.Fatalf("status: %d %v", r.StatusCode, m)
	}
	for _, p := range []string{"prepare", "add", "balance", "cancel", "smart-test"} {
		if r, _ := c.do("POST", "/api/storage-assistant/"+p, `{"device":"/dev/sdb","confirm":"/dev/sdb S6PXNG0R123456E","confirm_backup":true}`, h); r.StatusCode != 503 {
			t.Errorf("%s while off: %d", p, r.StatusCode)
		}
	}
	if r, _ := c.do("GET", "/api/storage-assistant/plan?device=/dev/sdb", "", nil); r.StatusCode != 503 {
		t.Errorf("plan while off: %d", r.StatusCode)
	}
}

func TestStorageAssistFlow(t *testing.T) {
	c, _ := newRaidServer(t, true)
	c.login("admin", "admin")
	h := map[string]string{csrfHeader: c.csrf}
	const conf = "/dev/sdb S6PXNG0R123456E"

	_, m := c.do("GET", "/api/storage-assistant", "", nil)
	if m["enabled"] != true || m["stage"] != "ready_to_prepare" || m["available"] != true {
		t.Fatalf("status: %v", m)
	}
	r, pl := c.do("GET", "/api/storage-assistant/plan?device=/dev/sdb", "", nil)
	if r.StatusCode != 200 || pl["allowed"] != true || pl["confirm"] != conf || len(pl["steps"].([]any)) != 7 {
		t.Fatalf("plan: %d %v", r.StatusCode, pl)
	}
	if r, _ := c.do("GET", "/api/storage-assistant/plan?device=/dev/sdb;reboot", "", nil); r.StatusCode != 400 {
		t.Errorf("injection: %d", r.StatusCode)
	}
	if r, p := c.do("GET", "/api/storage-assistant/plan?device=/dev/sda", "", nil); r.StatusCode != 200 || p["allowed"] != false {
		t.Errorf("system disk: %d %v", r.StatusCode, p)
	}
	body := `{"device":"/dev/sdb","confirm":"` + conf + `"}`
	if r, _ := c.do("POST", "/api/storage-assistant/prepare", body, nil); r.StatusCode != 403 {
		t.Fatalf("csrf: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/storage-assistant/prepare", `{"device":"/dev/sdb","confirm":"/dev/sdb nope"}`, h); r.StatusCode != 400 {
		t.Fatalf("wrong serial: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/storage-assistant/prepare", `{"device":"/dev/sda","confirm":"/dev/sda S6PXNG0R654321A"}`, h); r.StatusCode != 409 {
		t.Fatalf("system disk: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/storage-assistant/prepare", `{"device":"/dev/sdb","confirm":"`+conf+`","x":1}`, h); r.StatusCode != 400 {
		t.Fatalf("unknown field: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/storage-assistant/smart-test", `{"device":"/dev/sdb"}`, h); r.StatusCode != 200 {
		t.Fatalf("smart test: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/storage-assistant/prepare", body, h); r.StatusCode != 200 {
		t.Fatalf("prepare: %d", r.StatusCode)
	}
	if _, m = c.do("GET", "/api/storage-assistant", "", nil); m["stage"] != "ready_to_add" || m["prepared"] == nil {
		t.Fatalf("after prepare: %v", m)
	}
	if r, _ := c.do("POST", "/api/storage-assistant/add", `{"device":"/dev/sdb","confirm":"`+conf+`"}`, h); r.StatusCode != 409 {
		t.Fatalf("add without crypttab: %d", r.StatusCode)
	}
	time.Sleep(400 * time.Millisecond)
	if r, _ := c.do("POST", "/api/storage-assistant/add", `{"device":"/dev/sdb","confirm":"wrong"}`, h); r.StatusCode != 400 {
		t.Fatalf("add wrong confirm: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/storage-assistant/add", `{"device":"/dev/sdb","confirm":"`+conf+`"}`, h); r.StatusCode != 200 {
		t.Fatalf("add: %d", r.StatusCode)
	}
	if _, m = c.do("GET", "/api/storage-assistant", "", nil); m["stage"] != "ready_to_balance" || m["level"] != "warning" {
		t.Fatalf("after add: %v", m)
	}
	r, ref := c.do("POST", "/api/storage-assistant/balance", `{"device":"/dev/sdb","confirm":"`+conf+`"}`, h)
	if r.StatusCode != 200 || ref["job"] == nil {
		t.Fatalf("balance: %d %v", r.StatusCode, ref)
	}
	if r, _ := c.do("POST", "/api/storage-assistant/balance", `{"device":"/dev/sdb","confirm":"`+conf+`"}`, h); r.StatusCode != 409 {
		t.Fatalf("second balance: %d", r.StatusCode)
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if _, m = c.do("GET", "/api/storage-assistant", "", nil); m["stage"] == "done" {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if m["stage"] != "done" || m["redundant"] != true || m["level"] != "ok" {
		t.Fatalf("after balance: %v", m)
	}
	if _, j := c.do("GET", "/api/jobs/"+ref["job"].(string), "", nil); j["job"].(map[string]any)["state"] != "ok" {
		t.Fatalf("job: %v", j)
	}
	_, a := c.do("GET", "/api/audit?lines=100", "", nil)
	raw := fmt.Sprint(a["entries"])
	for _, want := range []string{"storage_assist.prepare", "storage_assist.add", "storage_assist.balance"} {
		if !strings.Contains(raw, want) {
			t.Errorf("audit lacks %s", want)
		}
	}
	if r, _ := c.do("POST", "/api/storage-assistant/cancel", `{}`, h); r.StatusCode != 409 {
		t.Fatalf("cancel without balance: %d", r.StatusCode)
	}
}

func TestStorageAssistCancel(t *testing.T) {
	c, src := newRaidServer(t, true)
	src.SetStorageAssistPace(50*time.Millisecond, time.Minute)
	c.login("admin", "admin")
	h := map[string]string{csrfHeader: c.csrf}
	const conf = "/dev/sdb S6PXNG0R123456E"
	body := `{"device":"/dev/sdb","confirm":"` + conf + `"}`
	for _, p := range []string{"prepare"} {
		if r, _ := c.do("POST", "/api/storage-assistant/"+p, body, h); r.StatusCode != 200 {
			t.Fatalf("%s: %d", p, r.StatusCode)
		}
	}
	time.Sleep(120 * time.Millisecond)
	if r, _ := c.do("POST", "/api/storage-assistant/add", body, h); r.StatusCode != 200 {
		t.Fatalf("add: %d", r.StatusCode)
	}
	r, ref := c.do("POST", "/api/storage-assistant/balance", body, h)
	if r.StatusCode != 200 {
		t.Fatalf("balance: %d", r.StatusCode)
	}
	time.Sleep(700 * time.Millisecond)
	if _, m := c.do("GET", "/api/storage-assistant", "", nil); m["stage"] != "balancing" {
		t.Fatalf("not balancing: %v", m)
	}
	if r, _ := c.do("POST", "/api/storage-assistant/cancel", `{}`, h); r.StatusCode != 200 {
		t.Fatalf("cancel: %d", r.StatusCode)
	}
	deadline := time.Now().Add(5 * time.Second)
	var j map[string]any
	for time.Now().Before(deadline) {
		if _, j = c.do("GET", "/api/jobs/"+ref["job"].(string), "", nil); j["job"] != nil && j["job"].(map[string]any)["state"] != "running" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	job, _ := j["job"].(map[string]any)
	if job == nil || job["state"] != "failed" || !strings.Contains(job["error"].(string), "cancelled") {
		t.Fatalf("job after cancel: %v", j)
	}
	if _, m := c.do("GET", "/api/storage-assistant", "", nil); m["stage"] != "ready_to_balance" {
		t.Fatalf("after cancel: %v", m)
	}
}
