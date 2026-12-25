package server

import (
	"context"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"nasportal/internal/config"
	"nasportal/internal/mock"
)

func TestChronikAPI(t *testing.T) {
	ts, srv := newTestServer(t)
	c := &client{t: t, base: ts.URL}
	for _, p := range []string{"backups", "updates", "tokens"} {
		if r, _ := c.do("GET", "/api/chronik/"+p, "", nil); r.StatusCode != 401 {
			t.Fatalf("%s without login: %d", p, r.StatusCode)
		}
	}
	c.login("admin", "admin")
	h := map[string]string{csrfHeader: c.csrf, "Origin": ts.URL}

	r, m := c.do("GET", "/api/chronik/backups", "", nil)
	jobs, _ := m["jobs"].([]any)
	if r.StatusCode != 200 || len(jobs) == 0 {
		t.Fatalf("sicherungen: %d %v", r.StatusCode, m)
	}
	job := jobs[0].(map[string]any)
	if job["state"] != "running" || job["current"] == nil || len(job["days"].([]any)) != 31 {
		t.Errorf("job: %v", job)
	}
	// amount, speed and limit of the demo job
	g := job["total"].(map[string]any)
	q, _ := job["sources"].([]any)
	tp, _ := job["rate"].(map[string]any)
	bb, _ := job["bandwidth"].(map[string]any)
	tv, _ := job["rate_history"].(map[string]any)
	if g["pass"] != true || g["expected_b"].(float64) <= g["backed_up_b"].(float64) || g["percent"] == nil || g["to_transfer_b_estimated"] == nil ||
		g["sources_total"].(float64) != float64(len(q)) || len(q) < 2 || tp["mean_bps"] == nil || tp["peak_bps"] == nil ||
		bb["throttle_bit_s"] == nil || bb["priority"].(map[string]any)["kind"] != "none" || tv == nil || len(tv["points"].([]any)) < 100 {
		t.Errorf("amount view: %v", job)
	}
	for _, p := range []string{"updates?limit=5", "series?prefix=proc.", "points?series=sys.cpu&series=sys.load1&from=1&step=0",
		"events?kind=update.&limit=3", "retention", "tokens"} {
		if r, m := c.do("GET", "/api/chronik/"+p, "", nil); r.StatusCode != 200 || m["available"] != nil {
			t.Errorf("%s: %d %v", p, r.StatusCode, m)
		}
	}
	for _, p := range []string{"points?series=a%20b", "points?from=x", "series?prefix=%3F", "updates?limit=-1"} {
		if r, _ := c.do("GET", "/api/chronik/"+p, "", nil); r.StatusCode != 400 {
			t.Errorf("%s: %d", p, r.StatusCode)
		}
	}
	if r, _ := c.do("GET", "/api/chronik/points/../tokens", "", nil); r.StatusCode == 500 {
		t.Errorf("path: %d", r.StatusCode)
	}

	// changes need the CSRF token and sane values
	body := `{"max_age_days":90,"max_size_bytes":1073741824}`
	if r, _ := c.do("PUT", "/api/chronik/retention", body, nil); r.StatusCode != 403 {
		t.Errorf("without CSRF: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/chronik/tokens", `{"name":"app"}`, nil); r.StatusCode != 403 {
		t.Errorf("token without CSRF: %d", r.StatusCode)
	}
	if r, _ := c.do("PUT", "/api/chronik/retention", `{"max_age_days":0,"max_size_bytes":1}`, h); r.StatusCode != 400 {
		t.Errorf("bounds: %d", r.StatusCode)
	}
	if r, m := c.do("PUT", "/api/chronik/retention", body, h); r.StatusCode != 200 || m["max_age_days"] != float64(90) {
		t.Errorf("put: %d %v", r.StatusCode, m)
	}
	if r, m := c.do("POST", "/api/chronik/tokens", `{"name":"waage"}`, h); r.StatusCode != 200 || m["token"] == "" {
		t.Errorf("token: %d %v", r.StatusCode, m)
	}
	if r, _ := c.do("POST", "/api/chronik/tokens", `{"name":"waage"}`, h); r.StatusCode != 409 {
		t.Errorf("duplicate token: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/chronik/tokens", `{"name":"../x"}`, h); r.StatusCode != 400 {
		t.Errorf("bad name: %d", r.StatusCode)
	}
	if r, _ := c.do("DELETE", "/api/chronik/tokens", `{"name":"waage"}`, h); r.StatusCode != 200 {
		t.Errorf("delete: %d", r.StatusCode)
	}

	// a session without the admin group may read, not change or list tokens
	srv.accounts.ttl = 1 << 62
	srv.cfg.Auth.AdminGroups = []string{"nobody-has-this"}
	for _, x := range [][3]string{{"GET", "tokens", ""}, {"PUT", "aufbewahrung", body}, {"POST", "tokens", `{"name":"x"}`}, {"DELETE", "tokens", `{"name":"x"}`}} {
		r, _ := c.do(x[0], "/api/chronik/"+x[1], x[2], h)
		if r.StatusCode != 403 && r.StatusCode != 401 {
			t.Errorf("%s %s without admin: %d", x[0], x[1], r.StatusCode)
		}
	}
}

// A missing service is a hint for reading, an error for changing.
func TestChronikMissing(t *testing.T) {
	cfg, err := config.Parse(config.Example())
	if err != nil {
		t.Fatal(err)
	}
	cfg.Chronik.Socket = ""
	s := New(cfg, mock.New(cfg), fstest.MapFS{}, Options{Version: "test"})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.Run(ctx)
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	c := &client{t: t, base: ts.URL}
	c.login("admin", "admin")
	r, m := c.do("GET", "/api/chronik/backups", "", nil)
	if r.StatusCode != 200 || m["available"] != false || m["reason"] != "off" {
		t.Errorf("get: %d %v", r.StatusCode, m)
	}
	h := map[string]string{csrfHeader: c.csrf, "Origin": ts.URL}
	if r, _ := c.do("PUT", "/api/chronik/retention", `{"max_age_days":90,"max_size_bytes":1073741824}`, h); r.StatusCode != 503 {
		t.Errorf("put: %d", r.StatusCode)
	}
	// the setup checklist keeps waiting for the off-site backup
	_, m = c.do("GET", "/api/getting-started", "", nil)
	for _, x := range m["items"].([]any) {
		if it := x.(map[string]any); it["id"] == "offsite_backup" && it["done"] != false {
			t.Errorf("sicherung_aussen: %v", it)
		}
	}
}

// Pausing and resuming a backup job: admins only, CSRF, state visible in the list.
func TestBackupPauseAPI(t *testing.T) {
	ts, srv := newTestServer(t)
	c := &client{t: t, base: ts.URL}
	if r, _ := c.do("POST", "/api/backup/nach-remote/pause", "", nil); r.StatusCode != 401 {
		t.Fatalf("without login: %d", r.StatusCode)
	}
	c.login("admin", "admin")
	h := map[string]string{csrfHeader: c.csrf, "Origin": ts.URL}
	if r, _ := c.do("POST", "/api/backup/nach-remote/pause", "", nil); r.StatusCode != 403 {
		t.Fatalf("without CSRF: %d", r.StatusCode)
	}
	state := func(name string) (string, map[string]any) {
		_, m := c.do("GET", "/api/chronik/backups", "", nil)
		for _, x := range m["jobs"].([]any) {
			if j := x.(map[string]any); j["name"] == name {
				return j["state"].(string), j
			}
		}
		t.Fatalf("job %s missing", name)
		return "", nil
	}
	if r, _ := c.do("POST", "/api/backup/nach-remote/pause", "", h); r.StatusCode != 200 {
		t.Fatalf("pause: %d", r.StatusCode)
	}
	z, j := state("nach-remote")
	a, _ := j["current"].(map[string]any)
	if z != "paused" || j["paused_since"] == nil || j["next"] != float64(0) || a == nil || a["source"] == "" || a["rate_bps"] != float64(0) {
		t.Fatalf("paused job: %v", j)
	}
	// the amount and speed stay visible, frozen at the pause
	if g, _ := j["total"].(map[string]any); g["pass"] != true || g["percent"] == nil || g["uploaded_b"].(float64) == 0 ||
		j["rate"].(map[string]any)["mean_bps"] == nil || j["bandwidth"] == nil {
		t.Fatalf("paused amount: %v", j)
	}
	if r, _ := c.do("POST", "/api/backup/nach-remote/resume", "", h); r.StatusCode != 200 {
		t.Fatalf("resume: %d", r.StatusCode)
	}
	if z, _ = state("nach-remote"); z != "running" {
		t.Fatalf("after resume: %s", z)
	}
	for path, want := range map[string]int{"/api/backup/gibt-es-nicht/pause": 404, "/api/backup/..%2Fetc/pause": 400,
		"/api/backup/Gross/pause": 400, "/api/backup/nach-remote/loeschen": 404} {
		if r, _ := c.do("POST", path, "", h); r.StatusCode != want {
			t.Errorf("%s: %d, want %d", path, r.StatusCode, want)
		}
	}
	srv.accounts.ttl = 1 << 62
	srv.cfg.Auth.AdminGroups = []string{"nobody-has-this"}
	if r, _ := c.do("POST", "/api/backup/nach-remote/pause", "", h); r.StatusCode != 403 && r.StatusCode != 401 {
		t.Errorf("without admin: %d", r.StatusCode)
	}
}
