package config

import (
	"strings"
	"testing"
)

// the example client "projekte" of docs/admin/oidc.md
var projectsURIs = []string{"http://localhost/*", "http://127.0.0.1/*", "http://192.168.1.52:*/*", "http://nas1:*/*",
	"http://nas1.local:*/*", "https://nas.example.org:*/*", "https://*.nas.example.org:*/*"}

func TestRedirectPatternsValid(t *testing.T) {
	good := append([]string{
		"https://*.nas.example.org/cb",
		"https://*.a.b.example.org:8443/auth/callback",
		"http://*.nas1.local/*",
		"http://*.fritz.box/*", // every host below fritz.box is in the home network
		"http://*.nas.home.arpa:*/cb",
		"https://nas.example.org:*/callback",
		"https://nas.example.org/app/*",
		"https://nas.example.org/*",
		"https://nas.example.org:*",
		"https://nas.example.org:*/cb?mode=login",
		"http://[::1]:*/cb",
		"http://[fd00::52]:*/cb",
		"http://10.0.0.5:*/cb",
		"https://xn--bcher-kva.example.org:*/cb",
	}, projectsURIs...)
	for _, u := range good {
		if err := CheckRedirectURI(u); err != nil {
			t.Errorf("%s: %v", u, err)
		}
		if !IsRedirectPattern(u) {
			t.Errorf("%s: not seen as pattern", u)
		}
	}
}

func TestRedirectPatternsInvalid(t *testing.T) {
	bad := map[string]string{ // pattern → part of the error message
		"http://*.nas.example.org/*":                         "needs https",
		"http://*.example.org/cb":                            "needs https",
		"http://example.org:*/cb":                            "home network",
		"https://*.de/cb":                                    "at least two labels",
		"https://*.local/cb":                                 "at least two labels",
		"http://*.local/*":                                   "at least two labels",
		"https://*./cb":                                      "at least two labels",
		"https://*/cb":                                       "leftmost label",
		"https://a*.example.org/cb":                          "leftmost label",
		"https://*a.example.org/cb":                          "leftmost label",
		"https://a.*.example.org/cb":                         "leftmost label",
		"https://example.*.org/cb":                           "leftmost label",
		"https://example.org.*/cb":                           "leftmost label",
		"https://*.*.example.org/cb":                         "only once",
		"https://*.168.178.52/cb":                            "IP address",
		"https://*.10.0.0.5/cb":                              "IP address",
		"https://*.Example.org/cb":                           "lower case",
		"https://*.exam_ple.org/cb":                          "host name",
		"https://*.ex%41mple.org/cb":                         "percent",
		"https://example.org:8*/cb":                          `":*"`,
		"https://example.org:**/cb":                          `":*"`,
		"https://example.org:*8/cb":                          `":*"`,
		"https://*.example.org:0/cb":                         "1–65535",
		"https://*.example.org:99999/cb":                     "1–65535",
		"https://*.example.org:080/cb":                       "1–65535",
		"https://*.example.org:/cb":                          "1–65535",
		"https://example.org/*/cb":                           `"/*"`,
		"https://example.org/cb*":                            `"/*"`,
		"https://example.org/c*b":                            `"/*"`,
		"https://example.org/*/*":                            `"/*"`,
		"https://example.org/cb/**":                          `"/*"`,
		"https://example.org/cb?x=*":                         "query",
		"https://example.org:*/cb?x=%zz":                     "percent escape",
		"https://*.example.org/a/../cb/*":                    `".."`,
		"https://*.example.org/a/%2e%2e/*":                   `".."`,
		"https://*.example.org/./cb":                         `"."`,
		"https://*.example.org/a%2fb/*":                      `"/"`,
		"https://*.example.org/c\\b":                         "backslash",
		"https://*.example.org/c|b":                          "not allowed",
		"https://*.example.org/cb#x":                         "fragment",
		"https://u@*.example.org/cb":                         "user info",
		"https://u:p@example.org:*/cb":                       "user info",
		"app.immich:///*":                                    "http:// and https://",
		"*://example.org/cb":                                 "http:// and https://",
		"ftp://*.example.org/":                               "http:// and https://",
		"https:*.example.org/cb":                             "http:// and https://",
		"https://*.bücher.example.org/cb":                    "non-ASCII",
		"https://[::1:*/cb":                                  "bracket",
		"https://*.example.org/cb\t":                         "control",
		"https://*.example.org/" + strings.Repeat("a", 2000): "too long",
	}
	for u, want := range bad {
		err := CheckRedirectURI(u)
		if err == nil {
			t.Errorf("%q accepted", u)
			continue
		}
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%q: error %q does not mention %q", u, err, want)
		}
	}
}

func TestRedirectMatcher(t *testing.T) {
	m, errs := NewRedirectMatcher([]string{
		"https://a.example/cb", // exact, as before
		"http://localhost:3000/exact",
		"http://127.0.0.1/callback", // loopback without port: any port (RFC 8252 7.3)
		"http://[::1]/cb6",
		"https://*.app.example.org/cb",
		"https://nas.example.org:*/callback",
		"https://web.example.org/auth/*",
		"https://q.example.org:*/cb?mode=login",
	})
	proj, errs2 := NewRedirectMatcher(projectsURIs)
	if len(errs)+len(errs2) > 0 {
		t.Fatal(errs, errs2)
	}
	mYes := []string{
		// exact
		"https://a.example/cb",
		"http://localhost:3000/exact",
		// loopback without port, any port
		"http://127.0.0.1/callback",
		"http://127.0.0.1:50123/callback",
		"http://[::1]:8080/cb6",
		"http://[::1]/cb6",
		// port wildcard (also without port)
		"https://nas.example.org:5001/callback",
		"https://nas.example.org/callback",
		// host wildcard
		"https://x.app.example.org/cb",
		"https://x.y.app.example.org/cb",
		// path prefix
		"https://web.example.org/auth",
		"https://web.example.org/auth/",
		"https://web.example.org/auth/cb",
		"https://web.example.org/auth/a/b%20c",
		"https://web.example.org/auth/@me;v=1",
		// query compared exactly
		"https://q.example.org:8443/cb?mode=login",
	}
	mNo := []string{
		// exact entries stay exact
		"https://A.example/cb",
		"https://a.example/cb/",
		"https://a.example:443/cb",
		"http://localhost:3001/exact",
		"http://localhost/exact",
		"http://localhost:3000/exact/x",
		// loopback: host and path exact
		"http://127.0.0.1:50123/callback/x",
		"http://127.0.0.1:50123/other?callback",
		"http://localhost:50123/callback",
		"http://localhost:50123/cb6",
		"http://[0:0:0:0:0:0:0:1]:8080/cb6", // not canonical
		"http://[::1]:8080/x",
		"https://127.0.0.1/callback",
		// host wildcard: not the bare domain, port and path exact
		"https://app.example.org/cb",
		"https://x.app.example.org:8443/cb",
		"https://x.app.example.org/cb/",
		"https://x.app.example.org/cbx",
		"https://x.app.example.org.evil.com/cb",
		"https://xapp.example.org/cb",
		// port wildcard: path exact
		"https://nas.example.org:5001/callback/",
		"https://nas.example.org:5001/callback/x",
		"http://nas.example.org/callback",
		// query
		"https://q.example.org/cb",
		"https://q.example.org/cb?mode=login&x=1",
		"https://q.example.org/cb?mode=Login",
		"https://q.example.org/cb?mode=login#x",
		// path prefix: segment boundary, no way out
		"https://web.example.org/authx",
		"https://web.example.org/auth/../admin",
		"https://web.example.org/auth/./x",
		"https://web.example.org/auth/%2e%2e/admin",
		"https://web.example.org/auth/.%2E/admin",
		"https://web.example.org/auth/%2E./admin",
		"https://web.example.org/auth/..;/admin",
		"https://web.example.org/auth%2f..%2fadmin",
		"https://web.example.org/auth/a%5c..%5cadmin",
		"https://web.example.org/auth/%00",
		"https://web.example.org/auth\\..\\admin",
		"https://web.example.org/",
		"https://web.example.org",
	}
	projYes := []string{
		"http://localhost/x",
		"http://localhost:4711/callback",
		"http://localhost:5173",
		"http://LOCALHOST:5173/cb", // host compared in lower case
		"http://127.0.0.1:8080/auth/callback",
		"http://localhost:3001/exact",
		// port wildcard (also without port)
		"http://192.168.1.52:8000/oidc/callback",
		"http://192.168.1.52/cb",
		"http://nas1:3000/",
		"http://nas1.local:8443/x/y",
		"https://nas.example.org/app/callback",
		"https://nas.example.org:5001/cb",
		"https://nas.example.org:5001",
		// host wildcard: one or more labels
		"https://a.nas.example.org/cb",
		"https://a.b.nas.example.org:8443/cb",
		"https://xn--bcher-kva.nas.example.org/cb",
		"https://A.Nas.Example.Org/cb",
	}
	projNo := []string{
		"https://localhost/cb", // scheme exact
		"https://127.0.0.1:8443/x",
		"HTTP://localhost/cb",
		"http://[::1]:8080/cb", // not registered
		"http://nas.example.org/cb",
		"http://a.nas.example.org/cb",
		"https://nas1:5001/cb",
		"http://192.168.1.53:8000/cb",
		"http://nas1.fritz.box:8000/cb",
		// query must be equal (patterns have none)
		"http://127.0.0.1:8080/auth/callback?x=1",
		"https://nas.example.org/cb?",
		"https://a.nas.example.org/cb?code=x",
	}
	// refused by both
	no := []string{
		// break-outs of the host
		"https://evil.com?x=.nas.example.org",
		"https://evil.com/?x=.nas.example.org",
		"https://evil.com/.nas.example.org",
		"https://nas.example.org.evil.com/",
		"https://a.nas.example.org.evil.com/",
		"https://evil-nas.example.org/",
		"https://evilnas.example.org/",
		"https://.nas.example.org/",
		"https://a..nas.example.org/",
		"https://nas.example.org./",
		"https://a.nas.example.org./cb",
		"https://*.nas.example.org/cb",
		"https://*.app.example.org/cb",
		"http://nas1.evil.com/",
		"http://nas12:80/",
		// user info, backslash, encodings
		"http://localhost@evil.com/",
		"http://localhost:80@evil.com/",
		"http://u:p@localhost:80/",
		"http://evil.com\\@localhost/",
		"http://localhost\\@evil.com/",
		"http://localhost:80\\evil.com/",
		"http://localhost%2f@evil.com/",
		"http://localhost%2eevil.com/",
		"http://evil.com%23.nas.example.org/",
		"http://evil.com#@localhost/",
		"http://localhost:8080/cb#x",
		"https://a.nas.example.org/cb#",
		"https://ä.nas.example.org/",
		"https://a.nas.example.org/ä",
		"http://localhost/c b",
		"http://localhost/c\tb",
		"http://local\nhost/cb",
		"http://localhost/cb\r\n",
		"http://localhost/cb%zz",
		"http://localhost/cb%2",
		"http://localhost/cb?x=%zz",
		"http://localhost/cb<script>",
		"http://localhost/cb?a[]=1",
		// port tricks
		"http://localhost:0/cb",
		"http://localhost:65536/cb",
		"http://localhost:080/cb",
		"http://localhost:+80/cb",
		"http://localhost:-1/cb",
		"http://localhost:/cb",
		"http://localhost:80:90/cb",
		"http://localhost:8080.evil.com/",
		"http://localhost:8080evil.com/",
		"http://192.168.1.52:99999/cb",
		// IP notations a browser reads differently
		"http://127.1:8080/",
		"http://0x7f.0.0.1/",
		"http://0x7f000001/",
		"http://2130706433/",
		"http://127.000.000.001/",
		"http://192.168.1.052:80/",
		"http://[::ffff:192.168.1.52]:80/",
		"http://[fe80::1%25eth0]:80/",
		// path break-outs
		"https://a.nas.example.org/cb/../x",
		"https://a.nas.example.org/cb/%2e%2e/x",
		"http://127.0.0.1:8080/callback/../x",
		"https://a.nas.example.org/..",
		"http://localhost:8080/cb/..",
		// not absolute, other schemes
		"//localhost/cb",
		"/cb",
		"http:/localhost/cb",
		"http:localhost/cb",
		"javascript:alert(1)//localhost/",
		"javascript://localhost/%0aalert(1)",
		"data:text/html,http://localhost/",
		"",
	}
	check := func(name string, m RedirectMatcher, list []string, want bool) {
		for _, u := range list {
			if m.Match(u) != want {
				t.Errorf("%s: %q: %v", name, u, !want)
			}
		}
	}
	check("specific", m, mYes, true)
	check("specific", m, mNo, false)
	check("specific", m, no, false)
	check("projekte", proj, projYes, true)
	check("projekte", proj, projNo, false)
	check("projekte", proj, no, false)
}

func TestRedirectMatcherInvalidEntries(t *testing.T) {
	// unchecked configuration: invalid patterns are left out, a loopback
	// entry that is no valid pattern is still compared exactly
	m, errs := NewRedirectMatcher([]string{"https://*.de/cb", "http://*.example.org/*", "http://localhost/c|b", "https://ok.example/cb"})
	if len(errs) != 3 {
		t.Fatalf("errors: %v", errs)
	}
	for u, want := range map[string]bool{
		"https://x.de/cb": false, "https://*.de/cb": false, "http://a.example.org/x": false,
		"http://localhost/c|b": true, "http://localhost:8080/c|b": false, "https://ok.example/cb": true,
	} {
		if m.Match(u) != want {
			t.Errorf("%q: %v", u, !want)
		}
	}
}
