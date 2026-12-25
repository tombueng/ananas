package server

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestPWAHeadersAndManifest(t *testing.T) {
	ts, _ := newTestServer(t)
	get := func(p string) (*http.Response, []byte) {
		r, err := http.Get(ts.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		return r, b
	}

	r, body := get("/manifest.webmanifest")
	if r.StatusCode != 200 || r.Header.Get("Content-Type") != "application/manifest+json" || r.Header.Get("Cache-Control") != "no-cache" {
		t.Fatalf("manifest: %d %v", r.StatusCode, r.Header)
	}
	var m struct {
		Icons []struct{ Sizes, Purpose string }
	}
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatal(err)
	}
	if raw["name"] == "" || raw["display"] != "standalone" || raw["start_url"] != "/" || raw["scope"] != "/" {
		t.Fatalf("manifest fields: %v", raw)
	}
	json.Unmarshal(body, &m)
	var any192, any512, maskable bool
	for _, ic := range m.Icons {
		any192 = any192 || ic.Sizes == "192x192" && ic.Purpose == "any"
		any512 = any512 || ic.Sizes == "512x512" && ic.Purpose == "any"
		maskable = maskable || ic.Purpose == "maskable"
	}
	if !any192 || !any512 || !maskable {
		t.Fatalf("icons: %s", body)
	}

	r, _ = get("/sw.js")
	if r.StatusCode != 200 || r.Header.Get("Cache-Control") != "no-cache" || !strings.Contains(r.Header.Get("Content-Type"), "javascript") {
		t.Fatalf("sw.js: %d %v", r.StatusCode, r.Header)
	}
	r, _ = get("/icons/icon-192.png")
	if r.StatusCode != 200 || r.Header.Get("Content-Type") != "image/png" || !strings.Contains(r.Header.Get("Cache-Control"), "max-age") {
		t.Fatalf("icon: %d %v", r.StatusCode, r.Header)
	}
	csp := r.Header.Get("Content-Security-Policy")
	if !strings.Contains(csp, "worker-src 'self'") || !strings.Contains(csp, "manifest-src 'self'") {
		t.Fatalf("csp: %s", csp)
	}
	if r, _ = get("/quick"); r.StatusCode != 200 || !strings.HasPrefix(r.Header.Get("Content-Type"), "text/html") {
		t.Fatalf("/quick: %d", r.StatusCode)
	}
}
