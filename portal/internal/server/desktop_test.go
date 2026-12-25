package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"nasportal/internal/config"
)

func TestDesktopLayout(t *testing.T) {
	ts, _ := newTestServer(t)
	c := &client{t: t, base: ts.URL}
	if r, _ := c.do("GET", "/api/desktop", "", nil); r.StatusCode != 401 {
		t.Fatalf("without login: %d", r.StatusCode)
	}
	c.login("admin", "admin")
	h := map[string]string{csrfHeader: c.csrf, "Origin": ts.URL}
	if r, m := c.do("GET", "/api/desktop", "", nil); r.StatusCode != 200 || m["desktop"] != nil {
		t.Fatalf("empty: %d %v", r.StatusCode, m)
	}
	if r, _ := c.do("PUT", "/api/desktop", `{"v":1,"symbole":["files"]}`, h); r.StatusCode != 204 {
		t.Fatalf("store: %d", r.StatusCode)
	}
	r, m := c.do("GET", "/api/desktop", "", nil)
	d, _ := m["desktop"].(map[string]any)
	if r.StatusCode != 200 || d == nil || d["v"] != float64(1) {
		t.Fatalf("read back: %v", m)
	}
	for _, bad := range []string{`[1,2]`, `"x"`, `null`, `{`} {
		if r, _ := c.do("PUT", "/api/desktop", bad, h); r.StatusCode != 400 {
			t.Fatalf("%s: %d", bad, r.StatusCode)
		}
	}
	if r, _ := c.do("PUT", "/api/desktop", `{"a":"`+string(make([]byte, 70000))+`"}`, h); r.StatusCode != 413 && r.StatusCode != 400 {
		t.Fatalf("too large: %d", r.StatusCode)
	}
	if r, _ := c.do("PUT", "/api/desktop", `{"v":2}`, map[string]string{"Origin": "https://evil.example"}); r.StatusCode != 403 {
		t.Fatalf("csrf: %d", r.StatusCode)
	}
}

func TestFrameSrc(t *testing.T) {
	for in, want := range map[string]string{
		"nas.example.org:5001":   "; frame-src 'self' https://nas.example.org:*",
		"192.168.1.52:5001":      "; frame-src 'self' https://192.168.1.52:*",
		"[fe80::1]:5001":         "; frame-src 'self' https://[fe80::1]:*",
		"nas1":                   "; frame-src 'self' https://nas1:*",
		"evil;script-src *:5001": "; frame-src 'self'",
		"a b:5001":               "; frame-src 'self'",
		"":                       "; frame-src 'self'",
	} {
		if got := frameSrc(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestProcessSignal(t *testing.T) {
	ts, _ := newTestServer(t)
	c := &client{t: t, base: ts.URL}
	c.login("admin", "admin")
	h := map[string]string{csrfHeader: c.csrf, "Origin": ts.URL}
	if r, _ := c.do("POST", "/api/processes/812345/signal", `{"name":"immich","signal":"term"}`, h); r.StatusCode != 204 {
		t.Fatalf("term: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/processes/1/signal", `{"name":"systemd","signal":"kill"}`, h); r.StatusCode != 403 {
		t.Fatalf("pid 1: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/processes/abc/signal", `{"name":"x","signal":"term"}`, h); r.StatusCode != 400 {
		t.Fatalf("bad pid: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/processes/812345/signal", `{"name":"immich","signal":"term"}`, map[string]string{"Origin": "https://evil.example"}); r.StatusCode != 403 {
		t.Fatalf("csrf: %d", r.StatusCode)
	}
}

func TestEmbedHosts(t *testing.T) {
	got := embedHosts([]config.App{
		{Name: "HA", URL: "https://ha.example.org:8443/", Embed: true},
		{Name: "HA2", URL: "https://ha.example.org:8443/lovelace", Embed: true},
		{Name: "Dateien", URL: "https://{host}:5003/", Embed: true},
		{Name: "Paperless", URL: "http://nas1:8777/", Embed: true},
		{Name: "Tab", URL: "https://other.example/", Embed: false},
		{Name: "Bad", URL: "https://a b/", Embed: true},
	})
	if got != " https://ha.example.org:8443" {
		t.Fatalf("%q", got)
	}
}

// The file name belongs to exactly one account name.
func TestDesktopNamesDoNotCollide(t *testing.T) {
	seen := map[string]string{}
	for _, u := range []string{"acme-x.y", "acme.x-y", "acme-x-y", "ops-admin", "ops.admin", "ops_admin", "Ops-Admin", "alice", "alice_", strings.Repeat("a", 65), strings.Repeat("a", 66)} {
		n := desktopName(u)
		if n == "" || strings.ContainsAny(n, "/\\.") {
			t.Errorf("%q: %q", u, n)
		}
		if o, dup := seen[n]; dup {
			t.Errorf("%q and %q share %q", u, o, n)
		}
		seen[n] = u
	}
	if desktopName("") != "" {
		t.Error("empty name")
	}
}

func TestCopyOldDesktop(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "alice.json"), []byte(`{"v":1}`), 0o600)
	os.WriteFile(filepath.Join(dir, "ops-admin.json"), []byte(`{"v":2}`), 0o600)
	got := func(user string, accounts []string) string {
		nf := filepath.Join(dir, desktopName(user)+".json")
		os.Remove(nf)
		copyOldDesktop(dir, user, accounts, nf)
		b, _ := os.ReadFile(nf)
		return string(b)
	}
	if got("alice", []string{"alice", "anna"}) != `{"v":1}` {
		t.Error("unique account must get its old layout")
	}
	if _, err := os.Stat(filepath.Join(dir, "alice.json")); err != nil {
		t.Error("the old file must stay")
	}
	// two accounts share the slug "ops-admin": nobody gets the layout
	if got("ops-admin", []string{"ops-admin", "ops.admin"}) != "" || got("ops.admin", []string{"ops-admin", "ops.admin"}) != "" {
		t.Error("ambiguous layout was migrated")
	}
	// an account whose name is not its slug never gets a lossy file
	if got("ops_admin", []string{"ops_admin"}) != "" {
		t.Error("lossy slug migrated")
	}
	// unknown account / unknown list
	if got("alice", nil) != "" || got("alice", []string{"anna"}) != "" {
		t.Error("migrated without knowing the account")
	}
	// a broken old file is ignored
	os.WriteFile(filepath.Join(dir, "anna.json"), []byte(`{`), 0o600)
	if got("anna", []string{"anna"}) != "" {
		t.Error("broken file migrated")
	}
}
