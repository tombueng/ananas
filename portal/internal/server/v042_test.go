package server

import (
	"os/exec"
	"strings"
	"testing"
)

func TestImageUpdatesRoutes(t *testing.T) {
	ts, _ := newTestServer(t)
	c := &client{t: t, base: ts.URL}
	c.login("admin", "admin")
	h := map[string]string{csrfHeader: c.csrf, "Origin": ts.URL}
	r, m := c.do("GET", "/api/updates/images", "", nil)
	counts := m["counts"].(map[string]any)
	if r.StatusCode != 200 || m["available"] != true || counts["update"] == nil || counts["local"] == nil || len(m["stacks"].([]any)) == 0 {
		t.Fatalf("images: %d %v", r.StatusCode, m)
	}
	if r, m := c.do("POST", "/api/updates/images/check", "{}", h); r.StatusCode != 200 || m["checking"] != true {
		t.Fatalf("check: %d %v", r.StatusCode, m["checking"])
	}
	_, m = c.do("GET", "/api/events?range=7d&kind=update&fresh=1", "", nil)
	if !strings.Contains(dump(m), `"key":"ev.image_update"`) {
		t.Fatalf("timeline: %s", dump(m))
	}
}

func TestEnergyRoutes(t *testing.T) {
	if _, err := exec.LookPath("systemd-analyze"); err != nil {
		t.Skip("systemd-analyze not available")
	}
	ts, _ := newTestServer(t)
	c := &client{t: t, base: ts.URL}
	c.login("admin", "admin")
	h := map[string]string{csrfHeader: c.csrf, "Origin": ts.URL}
	r, m := c.do("GET", "/api/power-schedules", "", nil)
	if r.StatusCode != 200 || len(m["schedules"].([]any)) != 1 || m["next"] == nil || m["wake"].(map[string]any)["available"] != false {
		t.Fatalf("list: %v", m)
	}
	if r, m := c.do("POST", "/api/power-schedules/check", `{"calendar":"Mon..Fri 04:30"}`, h); r.StatusCode != 200 || len(m["next"].([]any)) != 3 {
		t.Fatalf("check: %d %v", r.StatusCode, m)
	}
	if r, _ := c.do("POST", "/api/power-schedules/check", `{"calendar":"kaputt 99:99"}`, h); r.StatusCode != 400 {
		t.Fatalf("bad calendar: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/power-schedules", `{"action":"halt","calendar":"Sun 05:00"}`, h); r.StatusCode != 400 {
		t.Fatalf("bad action: %d", r.StatusCode)
	}
	r, m = c.do("POST", "/api/power-schedules", `{"action":"poweroff","calendar":"*-*-* 23:30","label":"Nachts aus"}`, h)
	if r.StatusCode != 200 || m["id"] == "" || m["next"] == nil {
		t.Fatalf("create: %d %v", r.StatusCode, m)
	}
	id := m["id"].(string)
	if r, _ := c.do("POST", "/api/power-schedules/"+id+"/delete", "{}", h); r.StatusCode != 200 {
		t.Fatalf("delete: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/power-schedules/"+id+"/delete", "{}", h); r.StatusCode != 404 {
		t.Fatalf("delete twice: %d", r.StatusCode)
	}
}

func TestNetworkRoutes(t *testing.T) {
	ts, _ := newTestServer(t)
	c := &client{t: t, base: ts.URL}
	c.login("admin", "admin")
	h := map[string]string{csrfHeader: c.csrf, "Origin": ts.URL}
	r, m := c.do("GET", "/api/network/settings", "", nil)
	cur := m["current"].(map[string]any)
	if r.StatusCode != 200 || m["editable"] != true || cur["address"] != "192.168.1.52/24" || len(m["notes"].([]any)) < 2 {
		t.Fatalf("status: %v", m)
	}
	body := `{"mode":"static","address":"192.168.1.60/24","gateway":"192.168.1.1","dns":["192.168.1.1"],"hostname":"nas1"}`
	r, m = c.do("POST", "/api/network/preview", body, h)
	if r.StatusCode != 200 || m["address_change"] != true || !strings.HasPrefix(m["new_url"].(string), "https://192.168.1.60:") ||
		!strings.Contains(dump(m["files"]), "+Address=192.168.1.60/24") {
		t.Fatalf("preview: %d %v", r.StatusCode, m)
	}
	if r, _ := c.do("POST", "/api/network/preview", strings.Replace(body, "192.168.1.1\"", "10.0.0.1\"", 1), h); r.StatusCode != 400 {
		t.Fatalf("gateway outside the network: %d", r.StatusCode)
	}
	r, m = c.do("POST", "/api/network/apply", body, h)
	if r.StatusCode != 200 || m["token"] == "" || !strings.HasPrefix(m["confirm_url"].(string), "https://192.168.1.60:") {
		t.Fatalf("apply: %d %v", r.StatusCode, m)
	}
	pending := m["pending"].(map[string]any)
	id, token := pending["id"].(string), m["token"].(string)
	if r, _ := c.do("POST", "/api/network/apply", body, h); r.StatusCode != 409 {
		t.Fatalf("second apply: %d", r.StatusCode)
	}
	if _, m := c.do("GET", "/api/network/settings", "", nil); m["pending"] == nil {
		t.Fatal("pending not shown")
	}
	anon := &client{t: t, base: ts.URL}
	if r, _ := anon.do("POST", "/api/network/confirm", `{"id":"`+id+`","token":"falsch"}`, map[string]string{"Origin": ts.URL}); r.StatusCode != 403 {
		t.Fatalf("wrong token: %d", r.StatusCode)
	}
	if r, _ := anon.do("POST", "/api/network/confirm", `{"id":"`+id+`","token":"`+token+`"}`, map[string]string{"Origin": "https://evil.example"}); r.StatusCode != 403 {
		t.Fatalf("cross-site confirm: %d", r.StatusCode)
	}
	if r, m := anon.do("POST", "/api/network/confirm", `{"id":"`+id+`","token":"`+token+`"}`, map[string]string{"Origin": ts.URL}); r.StatusCode != 200 {
		t.Fatalf("confirm: %d %v", r.StatusCode, m)
	}
	if _, m := c.do("GET", "/api/network/settings", "", nil); m["pending"] != nil || m["current"].(map[string]any)["address"] != "192.168.1.60/24" {
		t.Fatalf("after confirm: %v", m)
	}
	back := strings.Replace(body, "192.168.1.60", "192.168.1.52", 1)
	_, m = c.do("POST", "/api/network/apply", back, h)
	id = m["pending"].(map[string]any)["id"].(string)
	if r, _ := c.do("POST", "/api/network/revert", `{"id":"`+id+`"}`, h); r.StatusCode != 200 {
		t.Fatalf("revert: %d", r.StatusCode)
	}
	if _, m := c.do("GET", "/api/network/settings", "", nil); m["current"].(map[string]any)["address"] != "192.168.1.60/24" {
		t.Fatalf("after revert: %v", m["current"])
	}
	_, m = c.do("GET", "/api/audit", "", nil)
	if a := dump(m); !strings.Contains(a, `"action":"net.apply"`) || !strings.Contains(a, `"action":"net.confirm"`) || strings.Contains(a, token) {
		t.Fatalf("audit: %s", a)
	}
}
