package server

import (
	"testing"
	"time"
)

// The firewall guard routes against the demo source (in-memory guard with a pretend nft).
func TestGuardAPI(t *testing.T) {
	ts, s := newLoginServer(t)
	c := &client{t: t, base: ts.URL}
	if r, _ := c.do("GET", "/api/guard", "", nil); r.StatusCode != 401 {
		t.Fatalf("anonymous: %d", r.StatusCode)
	}
	c.login("admin", "admin")
	h := map[string]string{csrfHeader: c.csrf, "Origin": ts.URL}
	r, m := c.do("GET", "/api/guard", "", nil)
	bans, _ := m["bans"].([]any)
	if r.StatusCode != 200 || m["loaded"] != true || len(bans) < 2 || m["rules"] == "" {
		t.Fatalf("status %d %v", r.StatusCode, m)
	}
	n0 := len(bans)
	// needs the confirmation flag
	if r, _ := c.do("POST", "/api/guard/ban", `{"addr":"203.0.113.77","minutes":30}`, h); r.StatusCode != 400 {
		t.Fatalf("ban without confirm: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/guard/unban", `{"addr":"203.0.113.77"}`, h); r.StatusCode != 400 {
		t.Fatalf("unban without confirm: %d", r.StatusCode)
	}
	// the protected networks and bad input are refused
	for _, a := range []string{"192.168.1.20", "::ffff:192.168.1.20", "127.0.0.1", "10.213.218.2", "1.2.3.4; reboot", ""} {
		if r, _ := c.do("POST", "/api/guard/ban", `{"addr":"`+a+`","minutes":30,"confirm":true}`, h); r.StatusCode != 400 {
			t.Errorf("ban %q: %d", a, r.StatusCode)
		}
	}
	if r, m := c.do("POST", "/api/guard/ban", `{"addr":"203.0.113.77","minutes":30,"reason":"test","confirm":true}`, h); r.StatusCode != 200 || len(m["bans"].([]any)) != n0+1 {
		t.Fatalf("ban %d %v", r.StatusCode, m)
	}
	if r, m := c.do("POST", "/api/guard/unban", `{"addr":"203.0.113.77","confirm":true}`, h); r.StatusCode != 200 || len(m["bans"].([]any)) != n0 {
		t.Fatalf("unban %d %v", r.StatusCode, m)
	}
	body := `{"settings":{"login":true,"ssh":false,"threshold":4,"ssh_threshold":5,"window_minutes":30,"ban_minutes":15,"max_ban_hours":12}}`
	if r, m := c.do("POST", "/api/guard/settings", body, h); r.StatusCode != 200 || m["settings"].(map[string]any)["threshold"] != float64(4) {
		t.Fatalf("settings %d %v", r.StatusCode, m)
	}
	if r, _ := c.do("POST", "/api/guard/settings", `{"settings":{"threshold":0}}`, h); r.StatusCode != 400 {
		t.Fatalf("bad settings: %d", r.StatusCode)
	}
	if r, m := c.do("POST", "/api/guard/off", "{}", h); r.StatusCode != 200 || m["loaded"] != false || m["enabled"] != false {
		t.Fatalf("off %d %v", r.StatusCode, m)
	}
	if r, m := c.do("POST", "/api/guard/apply", "{}", h); r.StatusCode != 200 || m["pending"] != true || m["loaded"] != true {
		t.Fatalf("apply %d %v", r.StatusCode, m)
	}
	if r, m := c.do("POST", "/api/guard/revert", "{}", h); r.StatusCode != 200 || m["loaded"] != false {
		t.Fatalf("revert %d %v", r.StatusCode, m)
	}
	if r, _ := c.do("POST", "/api/guard/flush", "{}", h); r.StatusCode == 200 {
		t.Fatal("unknown action")
	}
	_ = s
}

// A login lockout of a client address reaches the guard; a home-network address never leads to a ban.
func TestLoginLockoutReachesGuard(t *testing.T) {
	ts, s := newLoginServer(t)
	c := &client{t: t, base: ts.URL}
	c.login("admin", "admin")
	for _, ip := range []string{"192.168.1.31", "::ffff:192.168.1.31", "203.0.113.88"} {
		for i := 0; i < 3; i++ { // three lockout events of the limiter
			s.ipLimit.Reset("ip:" + ip)
			for j := 0; j < s.cfg.Auth.MaxFailures; j++ {
				s.ipLimit.Attempt("ip:" + ip)
			}
			time.Sleep(30 * time.Millisecond) // the reports are asynchronous and limited in number
		}
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		_, m := c.do("GET", "/api/guard", "", nil)
		found, home := false, false
		for _, b := range m["bans"].([]any) {
			switch b.(map[string]any)["addr"] {
			case "203.0.113.88":
				found = true
			case "192.168.1.31":
				home = true
			}
		}
		if home {
			t.Fatal("home network banned")
		}
		if found {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("no ban for the locked out address: %v", m["bans"])
		}
		time.Sleep(50 * time.Millisecond)
	}
}
