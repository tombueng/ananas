package imageupdate

// Answers of a registry must not turn the update check into requests against
// private or local addresses.

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
)

func TestN6PrivateTargetsRefused(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++ }))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	c := &Client{Scheme: "http"} // guard on: 127.0.0.1 is not contacted
	_, err := c.Head(context.Background(), Ref{Registry: host, Repo: "a/b", Tag: "1"})
	if err == nil || !errors.Is(err, ErrUnknown) || !strings.Contains(err.Error(), "private/local") || hits != 0 {
		t.Fatalf("private registry contacted: %v (hits %d)", err, hits)
	}
	// a token realm pointing into the LAN is not contacted either
	if _, err := c.getToken(context.Background(), map[string]string{"realm": srv.URL + "/token"}, "a/b"); err == nil || hits != 0 {
		t.Fatalf("private realm contacted: %v", err)
	}
	// an explicitly configured local registry is allowed
	lc := &Client{Scheme: "http", LocalHosts: []string{host}}
	lc.Head(context.Background(), Ref{Registry: host, Repo: "a/b", Tag: "1"})
	if hits == 0 {
		t.Fatal("configured local registry not contacted")
	}
}

func TestN6Redirects(t *testing.T) {
	c := &Client{}
	req := func(u string) *http.Request { pu, _ := url.Parse(u); return &http.Request{URL: pu} }
	if err := c.checkRedirect(req("http://registry.example/x"), nil); err == nil {
		t.Error("redirect to http allowed")
	}
	if err := c.checkRedirect(req("https://registry.example/x"), make([]*http.Request, 3)); err == nil {
		t.Error("fourth redirect allowed")
	}
	if err := c.checkRedirect(req("https://registry.example/x"), make([]*http.Request, 1)); err != nil {
		t.Errorf("normal https redirect refused: %v", err)
	}
	for ip, public := range map[string]bool{"8.8.8.8": true, "2a00:1450::1": true, "192.168.1.1": false, "127.0.0.1": false,
		"10.1.2.3": false, "169.254.1.1": false, "100.64.0.1": false, "::1": false, "fd00::1": false, "fe80::1": false, "0.0.0.0": false,
		"::ffff:192.168.1.1": false} {
		if PublicIP(netip.MustParseAddr(ip)) != public {
			t.Errorf("%s: public=%v", ip, !public)
		}
	}
}
