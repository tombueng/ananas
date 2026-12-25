package server

import "testing"

func TestPowerAPI(t *testing.T) {
	ts, _ := newTestServer(t)
	c := &client{t: t, base: ts.URL}
	if r, _ := c.do("GET", "/api/power", "", nil); r.StatusCode != 401 {
		t.Fatalf("without session: %d", r.StatusCode)
	}
	c.login("admin", "admin")
	h := map[string]string{csrfHeader: c.csrf}

	r, m := c.do("GET", "/api/power", "", nil)
	if r.StatusCode != 200 || m["device"] != "ds218plus" {
		t.Fatalf("status: %d %v", r.StatusCode, m)
	}
	est := m["estimate"].(map[string]any)
	if est["total_watts"].(float64) <= 0 || est["accuracy"] == "" {
		t.Fatalf("estimate: %v", est)
	}
	if len(m["consumers"].([]any)) == 0 || len(m["capabilities"].([]any)) != 12 || len(m["profiles"].([]any)) != 3 {
		t.Fatalf("lists: %v", m)
	}

	if r, _ := c.do("POST", "/api/power/profile", `{"profile":"saving"}`, nil); r.StatusCode != 403 {
		t.Fatalf("csrf: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/power/profile", `{"profile":"nope"}`, h); r.StatusCode != 404 {
		t.Fatalf("unknown profile: %d", r.StatusCode)
	}
	r, m = c.do("POST", "/api/power/profile", `{"profile":"saving","trial":true}`, h)
	if r.StatusCode != 200 {
		t.Fatalf("apply: %d %v", r.StatusCode, m)
	}
	pr := m["profile"].(map[string]any)
	if pr["active"] != "saving" || pr["pending"] != true {
		t.Fatalf("profile: %v", pr)
	}
	if r, _ := c.do("POST", "/api/power/profile", `{"profile":"balanced"}`, h); r.StatusCode != 409 {
		t.Fatalf("second profile while on trial: %d", r.StatusCode)
	}
	if r, m = c.do("POST", "/api/power/profile/confirm", `{}`, h); r.StatusCode != 200 || m["profile"].(map[string]any)["pending"] == true {
		t.Fatalf("confirm: %d %v", r.StatusCode, m)
	}
	if r, m = c.do("POST", "/api/power/profile/revert", `{}`, h); r.StatusCode != 200 {
		t.Fatalf("revert: %d", r.StatusCode)
	}

	if r, _ := c.do("POST", "/api/power/calibrate", `{"watts":9999}`, h); r.StatusCode != 400 {
		t.Fatalf("calibrate nonsense: %d", r.StatusCode)
	}
	if r, m = c.do("POST", "/api/power/calibrate", `{"watts":9.4}`, h); r.StatusCode != 200 || m["estimate"].(map[string]any)["calibrated"] != true {
		t.Fatalf("calibrate: %d %v", r.StatusCode, m)
	}
	if r, _ := c.do("POST", "/api/power/wol", `{"mode":"x"}`, h); r.StatusCode != 400 {
		t.Fatalf("wol mode: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/power/wol", `{"mode":"g"}`, h); r.StatusCode != 200 {
		t.Fatalf("wol: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/power/wake", `{}`, h); r.StatusCode != 400 {
		t.Fatalf("wake without target: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/power/wake", `{"mac":"zz"}`, h); r.StatusCode != 400 {
		t.Fatalf("wake bad mac: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/power/wake", `{"peer":"nas2"}`, h); r.StatusCode != 200 {
		t.Fatalf("wake: %d", r.StatusCode)
	}

	if r, _ := c.do("POST", "/api/power/sleep", `{"mode":"suspend","wake_in_minutes":60}`, h); r.StatusCode != 400 {
		t.Fatalf("sleep without confirmation: %d", r.StatusCode)
	}
	if r, m = c.do("POST", "/api/power/sleep", `{"mode":"suspend","wake_in_minutes":60,"confirm":true}`, h); r.StatusCode != 409 {
		t.Fatalf("sleep while something prevents it: %d %v", r.StatusCode, m)
	}
	if r, _ := c.do("POST", "/api/power/sleep-schedule", `{"mode":"suspend","calendar":"23:00","wake":"06:30"}`, h); r.StatusCode != 400 {
		t.Fatalf("schedule without confirmation: %d", r.StatusCode)
	}
	r, m = c.do("POST", "/api/power/sleep-schedule", `{"mode":"suspend","calendar":"23:00","wake":"06:30","confirm":true}`, h)
	if r.StatusCode != 200 || m["action"] != "sleep" {
		t.Fatalf("schedule: %d %v", r.StatusCode, m)
	}
}
