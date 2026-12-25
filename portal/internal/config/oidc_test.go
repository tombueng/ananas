package config

import (
	"strings"
	"testing"
)

const oidcSample = `
[oidc]
issuer = "https://nas.example.org:5001"
email_domain = "example.org"
[oidc.emails]
alice = "alice@example.org"

[[oidc.clients]]
id = "immich"
name = "Immich"
secret_file = "/etc/nasportal/oidc/immich.secret"
redirect_uris = ["app.immich:///oauth-callback", "http://nas1:2283/auth/login", "http://192.168.1.52:2283/auth/login",
  "https://fotos.example.org/auth/login", "http://nas1.local:2283/auth/login", "http://nas1.fritz.box:2283/auth/login"]
post_logout_redirect_uris = ["http://nas1:2283/auth/login"]
allowed_groups = ["administrators"]
[oidc.clients.claims.immich_role]
default = "user"
by_group = [{ group = "administrators", value = "admin" }]

[[oidc.clients]]
id = "paperless"
secret_file = "/etc/nasportal/oidc/paperless.secret"
redirect_uris = ["http://nas1:8777/accounts/oidc/nasportal/login/callback/"]
require_pkce = true
`

func TestOIDCConfig(t *testing.T) {
	c, err := Parse([]byte(oidcSample))
	if err != nil {
		t.Fatal(err)
	}
	o := c.OIDC
	if !o.Enabled() || o.Emails["alice"] != "alice@example.org" || len(o.Clients) != 2 {
		t.Fatalf("parsed: %+v", o)
	}
	im := o.Clients[0]
	role := im.Claims["immich_role"]
	if im.ID != "immich" || len(im.RedirectURIs) != 6 || role.Default != "user" || len(role.ByGroup) != 1 {
		t.Fatalf("immich: %+v", im)
	}
	if role.Value([]string{"users", "administrators"}) != "admin" || role.Value([]string{"users"}) != "user" {
		t.Error("claim rule")
	}
	if !o.Clients[1].RequirePKCE || len(o.Clients[1].Claims) != 0 {
		t.Errorf("paperless: %+v", o.Clients[1])
	}
	// the shipped example keeps the provider off
	ex, err := Parse(Example())
	if err != nil || ex.OIDC.Enabled() {
		t.Fatalf("example: %v %+v", err, ex.OIDC)
	}
}

func TestOIDCConfigErrors(t *testing.T) {
	client := func(extra string) string {
		return "[oidc]\nissuer = \"https://nas.example.org\"\n[[oidc.clients]]\nid = \"app\"\nsecret_file = \"/etc/nasportal/oidc/app.secret\"\n" + extra
	}
	cases := map[string]string{
		"trailing slash":       "[oidc]\nissuer = \"https://nas.example.org/\"\n",
		"issuer path":          "[oidc]\nissuer = \"https://nas.example.org/sso\"\n",
		"issuer http":          "[oidc]\nissuer = \"http://nas.example.org\"\n",
		"issuer query":         "[oidc]\nissuer = \"https://nas.example.org?x=1\"\n",
		"issuer upper":         "[oidc]\nissuer = \"https://NAS.example.org\"\n",
		"unknown key":          "[oidc]\nissuer = \"\"\nclient = 1\n",
		"bad email domain":     "[oidc]\nemail_domain = \"Bad Domain\"\n",
		"bad email":            "[oidc.emails]\nalice = \"kein-at\"\n",
		"bad login":            "[oidc.emails]\n\"Tho mas\" = \"t@example.org\"\n",
		"no redirect":          client(""),
		"duplicate id":         client("redirect_uris = [\"https://a.example/cb\"]\n[[oidc.clients]]\nid = \"app\"\nsecret_file = \"/x\"\nredirect_uris = [\"https://a.example/cb\"]\n"),
		"bad id":               "[[oidc.clients]]\nid = \"a b\"\nsecret_file = \"/x\"\nredirect_uris = [\"https://a.example/cb\"]\n",
		"relative secret":      "[[oidc.clients]]\nid = \"a\"\nsecret_file = \"x\"\nredirect_uris = [\"https://a.example/cb\"]\n",
		"http public host":     client("redirect_uris = [\"http://fotos.example.org/cb\"]\n"),
		"http public ip":       client("redirect_uris = [\"http://8.8.8.8/cb\"]\n"),
		"fragment":             client("redirect_uris = [\"https://a.example/cb#x\"]\n"),
		"userinfo":             client("redirect_uris = [\"https://u@a.example/cb\"]\n"),
		"javascript":           client("redirect_uris = [\"javascript:alert(1)\"]\n"),
		"data":                 client("redirect_uris = [\"data:text/html,x\"]\n"),
		"dotless scheme":       client("redirect_uris = [\"myapp://cb\"]\n"),
		"relative redirect":    client("redirect_uris = [\"/cb\"]\n"),
		"space":                client("redirect_uris = [\"https://a.example/c b\"]\n"),
		"dup redirect":         client("redirect_uris = [\"https://a.example/cb\", \"https://a.example/cb\"]\n"),
		"bad logout uri":       client("redirect_uris = [\"https://a.example/cb\"]\npost_logout_redirect_uris = [\"http://evil.example/\"]\n"),
		"bad group":            client("redirect_uris = [\"https://a.example/cb\"]\nallowed_groups = [\"a b\"]\n"),
		"reserved claim":       client("redirect_uris = [\"https://a.example/cb\"]\n[oidc.clients.claims.sub]\ndefault = \"x\"\n"),
		"empty claim":          client("redirect_uris = [\"https://a.example/cb\"]\n[oidc.clients.claims.x]\n"),
		"claim rule no value":  client("redirect_uris = [\"https://a.example/cb\"]\n[oidc.clients.claims.x]\nby_group = [{ group = \"administrators\" }]\n"),
		"claim unknown key":    client("redirect_uris = [\"https://a.example/cb\"]\n[oidc.clients.claims.x]\nwert = \"y\"\n"),
		"client unknown key":   client("redirect_uris = [\"https://a.example/cb\"]\nsecret = \"inline\"\n"),
		"claim bad rule group": client("redirect_uris = [\"https://a.example/cb\"]\n[oidc.clients.claims.x]\nby_group = [{ group = \"a b\", value = \"y\" }]\n"),
	}
	for name, src := range cases {
		if _, err := Parse([]byte(src)); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
	// http is fine for loopback issuers (tests, development)
	if _, err := Parse([]byte("[oidc]\nissuer = \"http://127.0.0.1:5080\"\n")); err != nil {
		t.Errorf("loopback issuer: %v", err)
	}
	// clients without issuer: warning, not an error
	c, err := Parse([]byte("[[oidc.clients]]\nid = \"a\"\nsecret_file = \"/x\"\nredirect_uris = [\"https://a.example/cb\"]\n"))
	if err != nil || len(c.Warnings) == 0 || !strings.Contains(strings.Join(c.Warnings, " "), "issuer") {
		t.Errorf("no issuer: %v %v", err, c.Warnings)
	}
}

func TestCheckRedirectURI(t *testing.T) {
	good := []string{"https://a.example/cb", "https://a.example:8443/cb?x=1", "app.immich:///oauth-callback",
		"http://localhost:3000/cb", "http://127.0.0.1/cb", "http://[::1]:80/cb", "http://10.0.0.5/cb", "http://172.20.1.1/cb",
		"http://[fd00::52]:2283/cb", "http://nas.home.arpa/cb", "http://nas.internal/cb", "http://nas1/cb"}
	for _, u := range good {
		if err := CheckRedirectURI(u); err != nil {
			t.Errorf("%s: %v", u, err)
		}
	}
	bad := []string{"", "http://172.32.0.1/cb", "http://example.com/cb", "ftp://a.example/", "vbscript:x", "file:///etc/passwd",
		"https:///cb", "http://a.local\n/cb"}
	for _, u := range bad {
		if err := CheckRedirectURI(u); err == nil {
			t.Errorf("%q accepted", u)
		}
	}
}

const oidcPublicSample = `
[oidc]
issuer = "https://nas.example.org:5001"

[[oidc.clients]]
id = "projekte"
name = "Eigene Projekte"
public = true
redirect_uris = ["http://localhost/*", "http://127.0.0.1/*", "http://192.168.1.52:*/*", "http://nas1:*/*",
  "http://nas1.local:*/*", "https://nas.example.org:*/*", "https://*.nas.example.org:*/*"]
post_logout_redirect_uris = ["http://localhost/*", "https://*.nas.example.org:*/*"]
allowed_groups = ["administrators"]

[[oidc.clients]]
id = "cli"
public = true
redirect_uris = ["http://127.0.0.1/callback", "http://[::1]/callback"]
`

func TestOIDCPublicClientConfig(t *testing.T) {
	c, err := Parse([]byte(oidcPublicSample))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Warnings) != 0 {
		t.Errorf("warnings: %v", c.Warnings)
	}
	p := c.OIDC.Clients[0]
	if !p.Public || p.SecretFile != "" || len(p.RedirectURIs) != 7 || len(p.PostLogoutRedirectURIs) != 2 {
		t.Fatalf("projekte: %+v", p)
	}
	client := func(extra string) string {
		return "[oidc]\nissuer = \"https://nas.example.org\"\n[[oidc.clients]]\nid = \"app\"\n" + extra
	}
	for name, tc := range map[string]struct{ src, want string }{
		"public with secret":    {client("public = true\nsecret_file = \"/etc/nasportal/oidc/app.secret\"\nredirect_uris = [\"https://a.example/cb\"]\n"), "remove secret_file"},
		"no secret, not public": {client("redirect_uris = [\"https://a.example/cb\"]\n"), "public = true"},
		"star in host":          {client("public = true\nredirect_uris = [\"https://a.*.example.org/cb\"]\n"), "leftmost label"},
		"star in path":          {client("public = true\nredirect_uris = [\"https://a.example.org/*/cb\"]\n"), `"/*"`},
		"star tld":              {client("public = true\nredirect_uris = [\"https://*.de/cb\"]\n"), "at least two labels"},
		"http public pattern":   {client("public = true\nredirect_uris = [\"http://*.nas.example.org/*\"]\n"), "needs https"},
		"bad logout pattern":    {client("public = true\nredirect_uris = [\"https://a.example/cb\"]\npost_logout_redirect_uris = [\"https://*/\"]\n"), "post_logout_redirect_uris"},
		"public not a bool":     {client("public = \"ja\"\nredirect_uris = [\"https://a.example/cb\"]\n"), "public"},
	} {
		_, err := Parse([]byte(tc.src))
		if err == nil {
			t.Errorf("%s: expected error", name)
			continue
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v (want %q)", name, err, tc.want)
		}
	}
	// a loopback URI without port that is no valid pattern: still compared
	// exactly (as before), with a warning
	c, err = Parse([]byte(client("secret_file = \"/x\"\nredirect_uris = [\"http://localhost/c|b\"]\n")))
	if err != nil || len(c.Warnings) != 1 || !strings.Contains(c.Warnings[0], "compared exactly") {
		t.Errorf("loopback warning: %v %v", err, c.Warnings)
	}
}
