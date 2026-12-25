package server

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"nasportal/internal/config"
	"nasportal/internal/mock"
	"nasportal/internal/webpush"
)

// fakePush is an in-memory push service: checks VAPID, decrypts like a browser, answers with the status set per endpoint path.
type fakePush struct {
	t    *testing.T
	mu   sync.Mutex
	got  map[string][]map[string]any
	code map[string]int
	brw  map[string]struct {
		priv *ecdh.PrivateKey
		auth []byte
	}
}

func newFakePush(t *testing.T) *fakePush {
	return &fakePush{t: t, got: map[string][]map[string]any{}, code: map[string]int{}, brw: map[string]struct {
		priv *ecdh.PrivateKey
		auth []byte
	}{}}
}

func (f *fakePush) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	rec := httptest.NewRecorder()
	path := r.URL.Path
	switch {
	case f.code[path] != 0:
		rec.WriteHeader(f.code[path])
	default:
		if _, err := webpush.VerifyVAPID(r.Header.Get("Authorization"), "https://"+r.URL.Host+path, time.Now()); err != nil {
			f.t.Errorf("vapid: %v", err)
			rec.WriteHeader(403)
			break
		}
		body, _ := io.ReadAll(r.Body)
		b := f.brw[path]
		msg, err := webpush.Decrypt(body, b.priv, b.auth)
		if err != nil {
			f.t.Errorf("decrypt: %v", err)
			rec.WriteHeader(400)
			break
		}
		var m map[string]any
		json.Unmarshal(msg, &m)
		f.got[path] = append(f.got[path], m)
		rec.WriteHeader(201)
	}
	res := rec.Result()
	res.Request = r
	return res, nil
}

// subscription makes a browser subscription JSON for path.
func (f *fakePush) subscription(path string, extra string) string {
	k, _ := ecdh.P256().GenerateKey(rand.Reader)
	a := make([]byte, 16)
	rand.Read(a)
	f.brw[path] = struct {
		priv *ecdh.PrivateKey
		auth []byte
	}{k, a}
	enc := base64.RawURLEncoding.EncodeToString
	return `{"endpoint":"https://push.example.net` + path + `","expirationTime":null,"keys":{"p256dh":"` + enc(k.PublicKey().Bytes()) + `","auth":"` + enc(a) + `"}` + extra + `}`
}

func pushServer(t *testing.T, enabled bool) (*httptest.Server, *Server, *fakePush) {
	t.Helper()
	cfg, err := config.Parse(config.Example())
	if err != nil {
		t.Fatal(err)
	}
	cfg.Push.Enabled = enabled
	cfg.Push.Subject = "mailto:admin@example.org"
	cfg.Push.MaxDevicesPerUser = 3
	static := fstest.MapFS{"index.html": {Data: []byte("<!doctype html>")}}
	s := New(cfg, mock.New(cfg), static, Options{Version: "test"})
	f := newFakePush(t)
	if s.push != nil {
		s.push.client = &http.Client{Transport: f}
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	s.Run(ctx)
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return ts, s, f
}

func TestPushOffByDefault(t *testing.T) {
	ts, s, _ := pushServer(t, false)
	if s.push != nil {
		t.Fatal("push on by default")
	}
	c := &client{t: t, base: ts.URL}
	c.login("admin", "admin")
	h := map[string]string{csrfHeader: c.csrf}
	if r, m := c.do("GET", "/api/push/key", "", nil); r.StatusCode != 200 || m["enabled"] != false || m["public_key"] != nil {
		t.Fatalf("%d %v", r.StatusCode, m)
	}
	if r, _ := c.do("GET", "/api/push/subscriptions", "", nil); r.StatusCode != 409 {
		t.Fatalf("list: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/push/subscribe", `{}`, h); r.StatusCode != 409 {
		t.Fatalf("subscribe: %d", r.StatusCode)
	}
	if r, _ := (&client{t: t, base: ts.URL}).do("POST", "/api/push/hook", `{"severity":"critical","title":"x"}`, map[string]string{"Authorization": "Bearer demo-hook-token"}); r.StatusCode != 404 {
		t.Fatalf("hook: %d", r.StatusCode)
	}
	if r, _ := (&client{t: t, base: ts.URL}).do("GET", "/api/push/key", "", nil); r.StatusCode != 401 {
		t.Fatalf("key without session: %d", r.StatusCode)
	}
}

func TestPushFlow(t *testing.T) {
	ts, _, f := pushServer(t, true)
	c := &client{t: t, base: ts.URL}
	c.login("admin", "admin")
	h := map[string]string{csrfHeader: c.csrf, "User-Agent": "Mozilla/5.0 (Linux; Android 14) AppleWebKit/537.36 Chrome/126.0 Mobile Safari/537.36"}

	r, m := c.do("GET", "/api/push/key", "", nil)
	if r.StatusCode != 200 || m["enabled"] != true || len(m["public_key"].(string)) != 87 {
		t.Fatalf("key: %d %v", r.StatusCode, m)
	}
	if r, _ := c.do("POST", "/api/push/subscribe", f.subscription("/a", ""), nil); r.StatusCode != 403 {
		t.Fatalf("csrf: %d", r.StatusCode)
	}
	r, m = c.do("POST", "/api/push/subscribe", f.subscription("/a", `,"min_severity":"critical"`), h)
	dev, _ := m["device"].(map[string]any)
	if r.StatusCode != 200 || dev["min_severity"] != "critical" || dev["label"] != "Chrome, Android" || dev["service"] != "push.example.net" {
		t.Fatalf("subscribe: %d %v", r.StatusCode, m)
	}
	idA := dev["id"].(string)
	if idA != webpush.DeviceID("https://push.example.net/a") {
		t.Fatalf("id %s", idA)
	}
	if strings.Contains(m2s(m), "/a\"") || strings.Contains(m2s(m), "p256dh") {
		t.Fatalf("answer leaks the subscription: %v", m)
	}
	r, m = c.do("POST", "/api/push/subscribe", f.subscription("/b", ""), h)
	if r.StatusCode != 200 || m["device"].(map[string]any)["min_severity"] != "warn" {
		t.Fatalf("default level: %d %v", r.StatusCode, m)
	}
	r, m = c.do("POST", "/api/push/subscribe", f.subscription("/a", `,"min_severity":"info"`), h)
	if r.StatusCode != 200 || m["device"].(map[string]any)["min_severity"] != "info" {
		t.Fatalf("update: %d %v", r.StatusCode, m)
	}
	_, m = c.do("GET", "/api/push/subscriptions", "", nil)
	if len(m["devices"].([]any)) != 2 {
		t.Fatalf("list: %v", m)
	}

	for name, body := range map[string]string{
		"http":       strings.Replace(f.subscription("/c", ""), "https://", "http://", 1),
		"local":      strings.Replace(f.subscription("/c", ""), "push.example.net", "192.168.1.1", 1),
		"loopback":   strings.Replace(f.subscription("/c", ""), "push.example.net", "localhost", 1),
		"no keys":    `{"endpoint":"https://push.example.net/c"}`,
		"bad auth":   strings.Replace(f.subscription("/c", ""), `"auth":"`, `"auth":"AA`, 1),
		"level":      f.subscription("/c", `,"min_severity":"loud"`),
		"unknown":    f.subscription("/c", `,"evil":1`),
		"empty":      `{}`,
		"credential": strings.Replace(f.subscription("/c", ""), "https://", "https://u:p@", 1),
	} {
		if r, _ := c.do("POST", "/api/push/subscribe", body, h); r.StatusCode != 400 {
			t.Errorf("%s: %d", name, r.StatusCode)
		}
	}
	if r, _ := c.do("POST", "/api/push/subscribe", f.subscription("/c", ""), h); r.StatusCode != 200 {
		t.Fatalf("third: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/push/subscribe", f.subscription("/d", ""), h); r.StatusCode != 409 {
		t.Fatalf("fourth: %d", r.StatusCode)
	}

	r, m = c.do("POST", "/api/push/test", `{"id":"`+idA+`"}`, h)
	res, _ := m["results"].([]any)
	if r.StatusCode != 200 || len(res) != 1 || res[0].(map[string]any)["ok"] != true {
		t.Fatalf("test: %d %v", r.StatusCode, m)
	}
	if got := f.got["/a"]; len(got) != 1 || got[0]["x"] != true || got[0]["l"] != "info" || got[0]["t"] == "" {
		t.Fatalf("delivered: %v", f.got)
	}
	if r, _ := c.do("POST", "/api/push/test", `{}`, h); r.StatusCode != 429 {
		t.Fatalf("test spam: %d", r.StatusCode)
	}

	if r, _ := c.do("DELETE", "/api/push/subscriptions/"+idA, "", h); r.StatusCode != 200 {
		t.Fatalf("delete: %d", r.StatusCode)
	}
	if r, _ := c.do("DELETE", "/api/push/subscriptions/"+idA, "", h); r.StatusCode != 404 {
		t.Fatalf("delete again: %d", r.StatusCode)
	}
	if r, _ := c.do("DELETE", "/api/push/subscribe", `{"endpoint":"https://push.example.net/b"}`, h); r.StatusCode != 200 {
		t.Fatalf("delete by endpoint: %d", r.StatusCode)
	}
	if r, _ := c.do("DELETE", "/api/push/subscribe", `{"endpoint":"https://push.example.net/zzz"}`, h); r.StatusCode != 404 {
		t.Fatalf("delete unknown: %d", r.StatusCode)
	}
}

func m2s(m map[string]any) string { b, _ := json.Marshal(m); return string(b) }

func TestPushHook(t *testing.T) {
	ts, s, f := pushServer(t, true)
	c := &client{t: t, base: ts.URL}
	c.login("admin", "admin")
	h := map[string]string{csrfHeader: c.csrf}
	c.do("POST", "/api/push/subscribe", f.subscription("/warn", ""), h)                           // warn
	c.do("POST", "/api/push/subscribe", f.subscription("/crit", `,"min_severity":"critical"`), h) // critical only
	c.do("POST", "/api/push/subscribe", f.subscription("/gone", `,"min_severity":"info"`), h)     // push service says 410
	f.code["/gone"] = 410
	anon := &client{t: t, base: ts.URL}
	hook := func(token, body string) (*http.Response, map[string]any) {
		hd := map[string]string{}
		if token != "" {
			hd["Authorization"] = "Bearer " + token
		}
		return anon.do("POST", "/api/push/hook", body, hd)
	}
	if r, _ := hook("", `{"severity":"warn","title":"x"}`); r.StatusCode != 401 {
		t.Fatalf("no token: %d", r.StatusCode)
	}
	if r, _ := hook("wrong", `{"severity":"warn","title":"x"}`); r.StatusCode != 401 {
		t.Fatalf("wrong token: %d", r.StatusCode)
	}
	if r, _ := hook("demo-hook-token", `{"severity":"warn"`); r.StatusCode != 400 {
		t.Fatalf("bad json: %d", r.StatusCode)
	}
	body := `{"severity":"warn","title":"Füllstand /volume1 über 90 %","text":"SECRET-DETAIL /volume1/Privat/Steuer.pdf","host":"nas1","time":"2026-12-05T10:00:00+01:00","check":"filesystem"}`
	r, m := hook("demo-hook-token", body)
	if r.StatusCode != 200 || m["sent"] != float64(1) || m["removed"] != float64(1) || m["failed"] != float64(0) {
		t.Fatalf("hook: %d %v", r.StatusCode, m)
	}
	got := f.got["/warn"]
	if len(got) != 1 || got[0]["t"] != "nas1: Füllstand /volume1 über 90 %" || got[0]["l"] != "warn" || got[0]["c"] != "filesystem" {
		t.Fatalf("payload: %v", got)
	}
	if strings.Contains(m2s(got[0]), "SECRET") || len(got[0]) != 5 {
		t.Fatalf("the text leaked: %v", got[0])
	}
	if len(f.got["/crit"]) != 0 {
		t.Fatal("critical-only device got a warning")
	}
	_, m = c.do("GET", "/api/push/subscriptions", "", nil)
	if len(m["devices"].([]any)) != 2 {
		t.Fatalf("after 410: %v", m)
	}
	hook("demo-hook-token", `{"severity":"critical","title":"KRITISCH: Platte","check":"smart"}`)
	hook("demo-hook-token", `{"severity":"weird","title":"x"}`)
	if len(f.got["/crit"]) != 1 || len(f.got["/warn"]) != 2 {
		t.Fatalf("critical: %v", f.got)
	}
	f.code["/warn"] = 403
	r, m = hook("demo-hook-token", `{"severity":"critical","title":"x"}`)
	if r.StatusCode != 200 || m["failed"] != float64(1) || m["sent"] != float64(1) {
		t.Fatalf("failure: %d %v", r.StatusCode, m)
	}
	_, m = c.do("GET", "/api/push/subscriptions", "", nil)
	for _, d := range m["devices"].([]any) {
		dm := d.(map[string]any)
		if dm["label"] != nil && strings.Contains(m2s(dm), "https://") {
			t.Fatalf("error text leaks the endpoint: %v", dm)
		}
	}
	if r, _ := hook("demo-hook-token", `{"severity":"info","title":"neu","future_field":{"a":1}}`); r.StatusCode != 200 {
		t.Fatalf("unknown field: %d", r.StatusCode)
	}
	_ = s
}

func TestPushHookTokenFromFile(t *testing.T) {
	ts, s, f := pushServer(t, true)
	dir := t.TempDir()
	k, _ := webpush.GenerateKey()
	kb, _ := webpush.EncodeKey(k)
	s.cfg.Push.KeyFile = filepath.Join(dir, "key")
	s.cfg.Push.HookTokenFile = filepath.Join(dir, "token")
	os.WriteFile(s.cfg.Push.KeyFile, kb, 0o600)
	s.push.memKey, s.push.key = false, nil
	anon := &client{t: t, base: ts.URL}
	hook := func(tok string) int {
		r, _ := anon.do("POST", "/api/push/hook", `{"severity":"critical","title":"x"}`, map[string]string{"Authorization": "Bearer " + tok})
		return r.StatusCode
	}
	if c := hook("anything"); c != 503 {
		t.Fatalf("no token file: %d", c)
	}
	tok := strings.Repeat("ab", 32)
	os.WriteFile(s.cfg.Push.HookTokenFile, []byte(tok+"\n"), 0o600)
	if c := hook("wrong"); c != 401 {
		t.Fatalf("wrong: %d", c)
	}
	if c := hook(tok); c != 200 {
		t.Fatalf("right: %d", c)
	}
	c := &client{t: t, base: ts.URL}
	c.login("admin", "admin")
	if _, m := c.do("GET", "/api/push/key", "", nil); m["public_key"] != webpush.PublicKey(k) {
		t.Fatalf("%v", m)
	}
	s.push.key = nil
	os.WriteFile(s.cfg.Push.KeyFile, []byte("junk"), 0o600)
	if r, m := c.do("GET", "/api/push/key", "", nil); r.StatusCode != 503 || !strings.Contains(m2s(m), "push key not available") {
		t.Fatalf("junk key: %d %v", r.StatusCode, m)
	}
	_ = f
}

func TestRedirectHandlerWithHook(t *testing.T) {
	app := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	h := RedirectHandlerWith("5001", app)
	do := func(method, path, remote, xff string) int {
		r := httptest.NewRequest(method, path, nil)
		r.RemoteAddr = remote
		if xff != "" {
			r.Header.Set("X-Forwarded-For", xff)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	if c := do("POST", "/api/push/hook", "127.0.0.1:4000", ""); c != 204 {
		t.Fatalf("loopback hook: %d", c)
	}
	if c := do("POST", "/api/push/hook", "[::1]:4000", ""); c != 204 {
		t.Fatalf("loopback v6 hook: %d", c)
	}
	for name, c := range map[string]int{
		"lan":       do("POST", "/api/push/hook", "192.168.1.30:4000", ""),
		"forwarded": do("POST", "/api/push/hook", "127.0.0.1:4000", "203.0.113.5"),
		"get":       do("GET", "/api/push/hook", "127.0.0.1:4000", ""),
		"other":     do("POST", "/api/login", "127.0.0.1:4000", ""),
	} {
		if c != 301 {
			t.Errorf("%s: %d, want redirect", name, c)
		}
	}
}
