package server

import "testing"

// Gateway routes against the demo source: login needed, shapes right, direct block walks apply -> confirm -> revert.
func TestGatewayVMTargetsImportAndDirectBlock(t *testing.T) {
	ts, _ := newLoginServer(t)
	c := &client{t: t, base: ts.URL}
	for _, p := range []string{"/api/gateway/vm-targets", "/api/gateway/import", "/api/gateway/direct-block"} {
		if r, _ := c.do("GET", p, "", nil); r.StatusCode != 401 {
			t.Fatalf("%s anonymous: %d", p, r.StatusCode)
		}
	}
	c.login("admin", "admin")
	h := map[string]string{csrfHeader: c.csrf, "Origin": ts.URL}
	r, m := c.do("GET", "/api/gateway/vm-targets", "", nil)
	vms, _ := m["vms"].([]any)
	if r.StatusCode != 200 || len(vms) == 0 || vms[0].(map[string]any)["id"] != "vm-homeassistant" {
		t.Fatalf("vm-targets %d %v", r.StatusCode, m)
	}
	r, m = c.do("GET", "/api/gateway/import", "", nil)
	cands, _ := m["candidates"].([]any)
	if r.StatusCode != 200 || len(cands) == 0 {
		t.Fatalf("import %d %v", r.StatusCode, m)
	}
	// switch the demo VM to "block direct access", then walk the flow
	body := `{"service":{"kind":"vm","id":"vm-homeassistant","name":"HA","target":"192.168.1.147:8123","scheme":"http","mode":"port","port":8124,"certificate":"auto","networks":{"lan":true},"enabled":true,"block_direct":true}}`
	if r, m := c.do("POST", "/api/gateway/services", body, h); r.StatusCode != 200 {
		t.Fatalf("services %d %v", r.StatusCode, m)
	}
	r, m = c.do("GET", "/api/gateway/direct-block", "", nil)
	if rules, _ := m["rules"].(string); r.StatusCode != 200 || rules == "" || m["pending"] != false {
		t.Fatalf("preview %d %v", r.StatusCode, m)
	}
	if r, _ := c.do("POST", "/api/gateway/direct-block/flush", "{}", h); r.StatusCode != 400 {
		t.Fatalf("unknown action: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/gateway/direct-block/confirm", "{}", h); r.StatusCode == 200 {
		t.Fatal("confirm without apply")
	}
	if r, m := c.do("POST", "/api/gateway/direct-block/apply", "{}", h); r.StatusCode != 200 || m["pending"] != true {
		t.Fatalf("apply %d %v", r.StatusCode, m)
	}
	if r, m := c.do("POST", "/api/gateway/direct-block/confirm", "{}", h); r.StatusCode != 200 || m["loaded"] != true {
		t.Fatalf("confirm %d %v", r.StatusCode, m)
	}
	if r, m := c.do("POST", "/api/gateway/direct-block/revert", "{}", h); r.StatusCode != 200 || m["loaded"] != false {
		t.Fatalf("revert %d %v", r.StatusCode, m)
	}
}
