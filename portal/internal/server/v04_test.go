package server

import (
	"bufio"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

func dump(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func waitJob(t *testing.T, c *client, id string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		_, m := c.do("GET", "/api/jobs/"+id, "", nil)
		if job, ok := m["job"].(map[string]any); ok && job["state"] != "running" {
			return m
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("job %s did not finish", id)
	return nil
}

func TestHistoryAndSystemInfo(t *testing.T) {
	ts, _ := newTestServer(t)
	c := &client{t: t, base: ts.URL}
	c.login("admin", "admin")
	r, m := c.do("GET", "/api/history?metric=cpu,temp&range=24h", "", nil)
	if r.StatusCode != 200 || m["resolution"].(float64) != 300 {
		t.Fatalf("history: %d %v", r.StatusCode, m["resolution"])
	}
	series := m["series"].(map[string]any)
	if pts := series["cpu"].([]any); len(pts) != 288 || series["temp.cpu"] == nil {
		t.Fatalf("series: %d %v", len(pts), len(series))
	}
	if r, m := c.do("GET", "/api/history?metric=fs&range=30d", "", nil); r.StatusCode != 200 || len(m["series"].(map[string]any)) != 2 {
		t.Fatalf("fs 30d: %d %v", r.StatusCode, m)
	}
	if r, _ := c.do("GET", "/api/history?metric=cpu&range=1y", "", nil); r.StatusCode != 400 {
		t.Fatalf("bad range: %d", r.StatusCode)
	}
	if r, m := c.do("GET", "/api/history", "", nil); r.StatusCode != 200 || m["metrics"] == nil || len(m["series"].([]any)) < 8 {
		t.Fatalf("list: %v", m)
	}
	r, m = c.do("GET", "/api/system/info", "", nil)
	if r.StatusCode != 200 || m["dmi"].(map[string]any)["product"] != "DS218+" || m["portal_version"] != "test" ||
		m["boot_attempt"].(map[string]any)["present"] != true {
		t.Fatalf("system info: %v", m)
	}
}

func TestTimeline(t *testing.T) {
	ts, _ := newTestServer(t)
	c := &client{t: t, base: ts.URL}
	bad := &client{t: t, base: ts.URL}
	bad.login("admin", "falsch")
	c.login("admin", "admin")
	r, m := c.do("GET", "/api/events?range=7d", "", nil)
	if r.StatusCode != 200 || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		t.Fatalf("timeline: %d %s", r.StatusCode, r.Header.Get("Content-Type"))
	}
	keys := map[string]int{}
	var last float64 = 1e18
	for _, e := range m["events"].([]any) {
		ev := e.(map[string]any)
		keys[ev["key"].(string)]++
		if ev["time"].(float64) > last {
			t.Fatal("not newest first")
		}
		last = ev["time"].(float64)
	}
	for _, k := range []string{"ev.boot", "ev.update", "ev.snapshots", "ev.login", "ev.login_failed", "ev.warning", "ev.container_died"} {
		if keys[k] == 0 {
			t.Errorf("missing %s in %v", k, keys)
		}
	}
	_, m = c.do("GET", "/api/timeline?range=24h&kind=login&fresh=1", "", nil)
	for _, e := range m["events"].([]any) {
		if e.(map[string]any)["kind"] != "login" {
			t.Fatalf("filter: %v", e)
		}
	}
	if r, _ := c.do("GET", "/api/events?range=1y", "", nil); r.StatusCode != 400 {
		t.Fatalf("bad range: %d", r.StatusCode)
	}
}

func TestNotifications(t *testing.T) {
	ts, _ := newTestServer(t)
	c := &client{t: t, base: ts.URL}
	c.login("admin", "admin")
	h := map[string]string{csrfHeader: c.csrf, "Origin": ts.URL}
	if r, m := c.do("GET", "/api/notifications", "", nil); r.StatusCode != 200 || m["available"] != true || len(m["checks"].([]any)) == 0 {
		t.Fatalf("status: %v", m)
	}
	r, m := c.do("GET", "/api/notifications/settings", "", nil)
	if r.StatusCode != 200 || m["channels"].(map[string]any)["ntfy"].(map[string]any)["token_set"] != false {
		t.Fatalf("settings: %v", m)
	}
	body := `{"ntfy":{"enabled":true,"url":"https://ntfy.sh","topic":"nas_x","tags":["nas"],"click":"","token":"tk_geheim"},
"mail":{"enabled":false,"host":"","port":587,"security":"","username":"","from":"","to":[]}}`
	r, m = c.do("POST", "/api/notifications/settings", body, h)
	ntfy := m["channels"].(map[string]any)["ntfy"].(map[string]any)
	if r.StatusCode != 200 || ntfy["token_set"] != true || ntfy["token"] != nil {
		t.Fatalf("save: %d %v", r.StatusCode, m)
	}
	bad := strings.Replace(body, `"topic":"nas_x"`, `"topic":"a/b"`, 1)
	if r, _ := c.do("POST", "/api/notifications/settings", bad, h); r.StatusCode != 400 {
		t.Fatalf("invalid topic: %d", r.StatusCode)
	}
	if r, m := c.do("POST", "/api/notifications/test", `{"channel":"ntfy"}`, h); r.StatusCode != 200 || m["ok"] != true {
		t.Fatalf("test: %v", m)
	}
	// the audit log must not contain the token
	_, m = c.do("GET", "/api/audit", "", nil)
	if s := dump(m); strings.Contains(s, "tk_geheim") || !strings.Contains(s, "melder.save") {
		t.Fatalf("audit: %s", s)
	}
}

func TestCatalog(t *testing.T) {
	ts, _ := newTestServer(t)
	c := &client{t: t, base: ts.URL}
	c.login("admin", "admin")
	h := map[string]string{csrfHeader: c.csrf, "Origin": ts.URL}
	r, m := c.do("GET", "/api/catalog", "", nil)
	apps := map[string]map[string]any{}
	for _, a := range m["apps"].([]any) {
		apps[a.(map[string]any)["id"].(string)] = a.(map[string]any)
	}
	if r.StatusCode != 200 || len(apps) < 77 || apps["uptime-kuma"]["installed"] != true ||
		len(apps["opencloud"]["conflicts"].([]any)) == 0 || apps["adguard-home"]["needs_ack"] != true {
		t.Fatalf("katalog: %d %d %v %v %v", r.StatusCode, len(apps), apps["uptime-kuma"]["installed"], apps["adguard-home"]["needs_ack"], apps["opencloud"])
	}
	if r, _ := c.do("POST", "/api/catalog/opencloud/install", `{}`, h); r.StatusCode != 409 {
		t.Fatalf("conflicting install: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/catalog/adguard-home/install", `{}`, h); r.StatusCode != 400 {
		t.Fatalf("install without acknowledgement: %d", r.StatusCode)
	}
	r, m = c.do("POST", "/api/catalog/jellyfin/install", `{}`, h)
	if r.StatusCode != 200 || m["job"] == "" {
		t.Fatalf("install: %d %v", r.StatusCode, m)
	}
	if out := waitJob(t, c, m["job"].(string)); !strings.Contains(dump(out["lines"]), "Jellyfin läuft") {
		t.Fatalf("job: %v", out)
	}
	_, m = c.do("GET", "/api/catalog", "", nil)
	for _, a := range m["apps"].([]any) {
		if app := a.(map[string]any); app["id"] == "jellyfin" && (app["installed"] != true || app["running"].(float64) != 1) {
			t.Fatalf("after install: %v", app)
		}
	}
	if r, _ := c.do("POST", "/api/catalog/jellyfin/remove", `{"delete_data":true,"confirm":"Jellyfin"}`, h); r.StatusCode != 400 {
		t.Fatalf("delete without exact id: %d", r.StatusCode)
	}
	r, m = c.do("POST", "/api/catalog/jellyfin/remove", `{"delete_data":true,"confirm":"jellyfin"}`, h)
	if r.StatusCode != 200 {
		t.Fatalf("remove: %d %v", r.StatusCode, m)
	}
	waitJob(t, c, m["job"].(string))
	if r, _ := c.do("POST", "/api/catalog/opencloud/remove", `{}`, h); r.StatusCode != 403 {
		t.Fatalf("foreign folder: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/catalog/jellyfin/install", `{}`, map[string]string{csrfHeader: c.csrf, "Origin": "https://evil.example"}); r.StatusCode != 403 {
		t.Fatalf("cross-site install: %d", r.StatusCode)
	}
}

type wsClient struct {
	conn net.Conn
	br   *bufio.Reader
}

func wsDial(t *testing.T, base, path, cookie, origin, proto string) (*wsClient, int) {
	t.Helper()
	conn, err := net.Dial("tcp", strings.TrimPrefix(base, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	req := "GET " + path + " HTTP/1.1\r\nHost: " + strings.TrimPrefix(base, "http://") + "\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n" +
		"Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\nCookie: " + cookieName + "=" + cookie + "\r\n"
	if origin != "" {
		req += "Origin: " + origin + "\r\n"
	}
	if proto != "" {
		req += "Sec-WebSocket-Protocol: " + proto + "\r\n"
	}
	conn.Write([]byte(req + "\r\n"))
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 101 {
		conn.Close()
		return nil, resp.StatusCode
	}
	return &wsClient{conn, br}, 101
}

func (c *wsClient) send(p []byte) {
	mask := make([]byte, 4)
	rand.Read(mask)
	hdr := []byte{0x82, 0x80 | byte(len(p))}
	m := make([]byte, len(p))
	for i := range p {
		m[i] = p[i] ^ mask[i%4]
	}
	c.conn.Write(append(append(hdr, mask...), m...))
}

// readUntil collects binary payloads until want appears.
func (c *wsClient) readUntil(t *testing.T, want string, minBytes int) []byte {
	t.Helper()
	var all []byte
	c.conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	for !strings.Contains(string(all), want) || len(all) < minBytes {
		var h [2]byte
		if _, err := io.ReadFull(c.br, h[:]); err != nil {
			t.Fatalf("read: %v (have %q)", err, all)
		}
		n := uint64(h[1] & 0x7f)
		if n == 126 {
			var b [2]byte
			io.ReadFull(c.br, b[:])
			n = uint64(binary.BigEndian.Uint16(b[:]))
		} else if n == 127 {
			var b [8]byte
			io.ReadFull(c.br, b[:])
			n = binary.BigEndian.Uint64(b[:])
		}
		p := make([]byte, n)
		io.ReadFull(c.br, p)
		if h[0]&0x0f == 0x2 {
			all = append(all, p...)
		}
	}
	return all
}

func TestConsoles(t *testing.T) {
	ts, _ := newTestServer(t)
	c := &client{t: t, base: ts.URL}
	c.login("admin", "admin")

	ws, code := wsDial(t, ts.URL, "/api/vms/homeassistant/serial", c.cookie, ts.URL, "")
	if code != 101 {
		t.Fatalf("serial: %d", code)
	}
	ws.readUntil(t, "login: ", 0)
	ws.send([]byte("root\r"))
	ws.readUntil(t, "Password: ", 0)
	ws.conn.Close()

	ws, code = wsDial(t, ts.URL, "/api/vms/homeassistant/vnc", c.cookie, ts.URL, "binary")
	if code != 101 {
		t.Fatalf("vnc: %d", code)
	}
	ws.readUntil(t, "RFB 003.008\n", 12)
	ws.send([]byte("RFB 003.008\n"))
	ws.readUntil(t, "\x01\x01", 2) // security types: None
	ws.conn.Close()

	for _, tc := range []struct {
		path, origin, cookie string
		want                 int
	}{
		{"/api/vms/debian-test/serial", ts.URL, c.cookie, 409},
		{"/api/vms/nope/vnc", ts.URL, c.cookie, 404},
		{"/api/vms/homeassistant/vnc", "https://evil.example", c.cookie, 403},
		{"/api/vms/homeassistant/serial", "", c.cookie, 403},
		{"/api/vms/homeassistant/serial", ts.URL, "invalid", 401},
	} {
		if _, code := wsDial(t, ts.URL, tc.path, tc.cookie, tc.origin, ""); code != tc.want {
			t.Errorf("%s origin=%q: %d, want %d", tc.path, tc.origin, code, tc.want)
		}
	}
	time.Sleep(100 * time.Millisecond)
	_, m := c.do("GET", "/api/audit", "", nil)
	if s := dump(m); !strings.Contains(s, "vm.serial") || !strings.Contains(s, "vm.display") {
		t.Fatalf("audit: %s", s)
	}
}
