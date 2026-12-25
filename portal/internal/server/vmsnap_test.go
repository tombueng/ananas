package server

import "testing"

func TestVMSnapshotAPI(t *testing.T) {
	ts, _ := newTestServer(t)
	c := &client{t: t, base: ts.URL}
	if r, _ := c.do("GET", "/api/vms/homeassistant/snapshots", "", nil); r.StatusCode != 401 {
		t.Fatalf("without session: %d", r.StatusCode)
	}
	c.login("admin", "admin")
	h := map[string]string{csrfHeader: c.csrf}

	r, m := c.do("GET", "/api/vms/homeassistant/snapshots", "", nil)
	if r.StatusCode != 200 || m["supported"] != true || len(m["snapshots"].([]any)) != 2 {
		t.Fatalf("list: %d %v", r.StatusCode, m)
	}
	if r, m := c.do("GET", "/api/vms/debian-test/snapshots", "", nil); r.StatusCode != 200 || m["supported"] != false || m["reason"] != "not_qcow2" {
		t.Fatalf("raw: %d %v", r.StatusCode, m)
	}
	if r, _ := c.do("GET", "/api/vms/nope/snapshots", "", nil); r.StatusCode != 404 {
		t.Fatalf("unknown vm: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/vms/homeassistant/snapshots", `{"name":"x"}`, h); r.StatusCode != 409 {
		t.Fatalf("running create: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/vms/homeassistant/snapshots", `{"name":"../x"}`, h); r.StatusCode != 400 {
		t.Fatalf("bad name: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/vms/homeassistant/snapshots", `{"name":"x"}`, nil); r.StatusCode != 403 {
		t.Fatalf("csrf: %d", r.StatusCode)
	}
	if r, _ := c.do("PUT", "/api/vms/homeassistant/snapshot-settings", `{"auto_before_stop":true,"keep":0}`, h); r.StatusCode != 400 {
		t.Fatalf("keep 0: %d", r.StatusCode)
	}
	if r, _ := c.do("PUT", "/api/vms/homeassistant/snapshot-settings", `{"auto_before_stop":true,"keep":2}`, h); r.StatusCode != 200 {
		t.Fatalf("settings: %d", r.StatusCode)
	}
	if _, m := c.do("GET", "/api/vms/homeassistant/snapshots", "", nil); m["settings"].(map[string]any)["keep"] != float64(2) {
		t.Fatalf("settings not kept: %v", m)
	}
	if r, _ := c.do("POST", "/api/vms/debian-test/snapshots", `{"name":"x"}`, h); r.StatusCode != 400 {
		t.Fatalf("raw create: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/vms/debian-test/clone", `{"name":"debian-kopie"}`, h); r.StatusCode != 200 {
		t.Fatalf("clone: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/vms/debian-test/clone", `{"name":"homeassistant"}`, h); r.StatusCode != 409 {
		t.Fatalf("clone name exists: %d", r.StatusCode)
	}
	for _, p := range []string{"/api/vms/homeassistant/snapshots/vor-haos-17/revert", "/api/vms/homeassistant/revert"} {
		if r, _ := c.do("POST", p, "", h); r.StatusCode == 200 {
			t.Fatalf("%s must not exist", p)
		}
	}
}
