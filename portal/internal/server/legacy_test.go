package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func concrete(p string) string {
	for strings.Contains(p, "{") {
		i := strings.Index(p, "{")
		j := strings.Index(p, "}")
		p = p[:i] + "abc" + p[j+1:]
	}
	return p
}

// Every old path is rewritten to its new path with the captured values kept.
func TestLegacyPathRewrite(t *testing.T) {
	if len(legacyRoutes) < 70 {
		t.Fatalf("only %d alias routes", len(legacyRoutes))
	}
	for _, r := range legacyRoutes {
		t.Run(r[0], func(t *testing.T) {
			got, _, ok := legacyPath(concrete(r[0]))
			if !ok || got != concrete(r[1]) {
				t.Fatalf("%s -> %q (%v), want %q", r[0], got, ok, concrete(r[1]))
			}
			if _, _, ok := legacyPath(concrete(r[1])); ok {
				t.Fatalf("new path %s is treated as old", r[1])
			}
		})
	}
	if _, _, ok := legacyPath("/api/session"); ok {
		t.Fatal("unchanged path rewritten")
	}
}

// Each alias reaches the same handler as the new path and is marked deprecated.
func TestLegacyAliasesReachTheSameHandler(t *testing.T) {
	ts, _ := newTestServer(t)
	c := &client{t: t, base: ts.URL}
	c.login("admin", "admin")
	send := func(method, p string) (*http.Response, string) {
		req, _ := http.NewRequest(method, ts.URL+p, strings.NewReader("{}"))
		req.Header.Set("Cookie", c.cookie)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(csrfHeader, c.csrf)
		req.Header.Set("Origin", ts.URL)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b := make([]byte, 400)
		n, _ := resp.Body.Read(b)
		return resp, string(b[:n])
	}
	for _, r := range legacyRoutes {
		for _, method := range []string{"GET", "POST"} {
			t.Run(method+" "+r[0], func(t *testing.T) {
				old, _ := send(method, concrete(r[0]))
				nw, _ := send(method, concrete(r[1]))
				if old.StatusCode != nw.StatusCode {
					t.Fatalf("old %d, new %d", old.StatusCode, nw.StatusCode)
				}
				if old.Header.Get("Deprecation") != "true" || !strings.Contains(old.Header.Get("Link"), "successor-version") {
					t.Fatalf("headers %v", old.Header)
				}
				if nw.Header.Get("Deprecation") != "" {
					t.Fatalf("new path marked deprecated")
				}
			})
		}
	}
}

func TestLegacyQueryNames(t *testing.T) {
	q := url.Values{"freigabe": {"a"}, "pfad": {"b"}, "ansicht": {"klein"}}
	q, ok := legacyQueryRewrite("/api/explorer/file", q)
	if !ok || q.Get("share") != "a" || q.Get("path") != "b" || q.Get("view") != "klein" || q.Get("pfad") != "" {
		t.Fatalf("%v", q)
	}
	q, _ = legacyQueryRewrite("/api/explorer/list", url.Values{"share": {"n"}, "freigabe": {"o"}})
	if q.Get("share") != "n" {
		t.Fatalf("%v", q)
	}
	q, ok = legacyQueryRewrite("/api/chronik/points", url.Values{"serie": {"x"}, "von": {"1"}, "schritt": {"60"}})
	if !ok || q.Get("series") != "x" || q.Get("from") != "1" || q.Get("step") != "60" {
		t.Fatalf("%v", q)
	}
	if _, ok := legacyQueryRewrite("/api/auth/verify", url.Values{"gruppe": {"g"}}); !ok {
		t.Fatal("verify?gruppe")
	}
	if _, ok := legacyQueryRewrite("/api/session", url.Values{"pfad": {"x"}}); ok {
		t.Fatal("unrelated path rewritten")
	}
}

func TestLegacyRequestsOverHTTP(t *testing.T) {
	ts, _ := newTestServer(t)
	c := &client{t: t, base: ts.URL}
	c.login("admin", "admin")
	h := map[string]string{csrfHeader: c.csrf, "Origin": ts.URL}
	if r, _ := c.do("GET", "/api/explorer/liste?freigabe=share&pfad=", "", nil); r.StatusCode != 200 || r.Header.Get("Deprecation") != "true" {
		t.Fatalf("old explorer list: %d %v", r.StatusCode, r.Header)
	}
	if r, m := c.do("POST", "/api/tunnelzugang/vorschau", `{"stufe":"nur_sicherung"}`, h); r.StatusCode >= 500 || r.Header.Get("Deprecation") != "true" {
		t.Fatalf("old tunnel preview: %d %v", r.StatusCode, m)
	}
	r, m := c.do("POST", "/api/tunnel-access/preview", `{"level":"alles"}`, h)
	if r.StatusCode != 200 || m["level"] != "all" {
		t.Fatalf("old level name: %d %v", r.StatusCode, m)
	}
}

func TestLegacyBodyKeysAreTranslated(t *testing.T) {
	in := `{"benutzer":{"neu":{"erlaubt":["lan"],"ausnahmen":[]}},"vorgabe":null}`
	out := string(legacyBody([]byte(in)))
	for _, want := range []string{`"users"`, `"neu"`, `"allowed"`, `"exceptions"`, `"default"`} {
		if !strings.Contains(out, want) {
			t.Fatalf("%s lacks %s", out, want)
		}
	}
	if strings.Contains(out, `"erlaubt"`) || strings.Contains(out, `"ausnahmen"`) {
		t.Fatalf("not translated: %s", out)
	}
}

// The trusted-device cookie's old name is still read and expired when the new one is written.
func TestTrustedDeviceCookieOldName(t *testing.T) {
	tok := strings.Repeat("A", 43)
	for _, secure := range []bool{false, true} {
		s := &Server{}
		s.opt.SecureCookie = secure
		oldName, newName := "nasportal_geraet", "nasportal_device"
		if secure {
			oldName, newName = "__Host-"+oldName, "__Host-"+newName
		}
		r := httptest.NewRequest("GET", "/", nil)
		r.AddCookie(&http.Cookie{Name: oldName, Value: tok})
		if got := s.trustTokens(r); len(got) != 1 || got[0] != tok {
			t.Fatalf("secure=%v: old cookie not read: %v", secure, got)
		}
		w := httptest.NewRecorder()
		s.writeTrustCookie(w, []string{tok})
		var set, expired bool
		for _, c := range w.Result().Cookies() {
			if c.Name == newName && c.Value == tok {
				set = true
			}
			if c.Name == oldName && c.MaxAge < 0 {
				expired = true
			}
		}
		if !set || !expired {
			t.Fatalf("secure=%v: new cookie set=%v old expired=%v", secure, set, expired)
		}
	}
}

func TestStateFileTakesOverTheOldOne(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "sitzungen.json"), []byte(`{"a":1}`), 0o600)
	p := stateFile(dir, "sessions.json", "sitzungen.json")
	b, err := os.ReadFile(p)
	if err != nil || string(b) != `{"a":1}` {
		t.Fatalf("%s %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "sitzungen.json")); err != nil {
		t.Fatal("the old file must stay")
	}
	os.WriteFile(p, []byte(`{"b":2}`), 0o600)
	stateFile(dir, "sessions.json", "sitzungen.json")
	if b, _ := os.ReadFile(p); string(b) != `{"b":2}` {
		t.Fatal("the new file must not be overwritten")
	}
}
