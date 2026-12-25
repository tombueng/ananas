package oidc

import (
	"crypto/rsa"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nasportal/internal/config"
)

func TestThumbprintRFC7638(t *testing.T) {
	// example key of RFC 7638 section 3.1
	n, _ := b64.DecodeString("0vx7agoebGcQSuuPiLJXZptN9nndrQmbXEps2aiAFbWhM78LhWx4cbbfAAtVT86zwu1RK7aPFFxuhDR1L6tSoc_BJECPebWKRXjBZCiFV4n3oknjhMstn64tZ_2W-5JsGY4Hc5n9yBXArwl93lqt7_RN5w6Cf0h4QyQ5v-65YGjQR0_FDW2QvzqY368QQMicAtaSqzs8KJZgnYb9c7d0zgdAZHzu6qMQvRL5hajrn1n91CbOpbISD08qNLyrdkt-bFTWhAI4vMQFh6WeZu0fM4lFd2NcRwr3XPksINHaQ-G_xBniIqbw0Ls1jF44-csFCur-kEgU8awapJzKnqDKgw")
	pub := &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: 65537}
	if got := Thumbprint(pub); got != "NzbLsXh8uDCcd-6MNwXF4W_7noWXFZAfHkxZsRGC9Xs" {
		t.Fatalf("thumbprint %s", got)
	}
}

func TestPKCES256(t *testing.T) {
	// RFC 7636 appendix B
	if got := S256("dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"); got != "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM" || !ValidChallenge(got) {
		t.Fatalf("S256 %s", got)
	}
	if ValidChallenge("kurz") || ValidChallenge(strings.Repeat("a", 42)+"=") {
		t.Error("malformed challenge accepted")
	}
}

func TestKeyFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "sub", "key.pem")
	k1, created, err := LoadOrCreateKey(p)
	if err != nil || !created || k1.Private.N.BitLen() != KeyBits {
		t.Fatalf("create: %v %v", created, err)
	}
	if st, _ := os.Stat(p); st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode())
	}
	k2, created, err := LoadOrCreateKey(p)
	if err != nil || created || k2.ID != k1.ID {
		t.Fatalf("reload: %v %v %s %s", created, err, k1.ID, k2.ID)
	}
	// too open: tightened
	os.Chmod(p, 0o644)
	if _, _, err := LoadOrCreateKey(p); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(p); st.Mode().Perm() != 0o600 {
		t.Errorf("not tightened: %v", st.Mode())
	}
	// never through a symlink, never a broken file
	link := filepath.Join(dir, "link.pem")
	os.Symlink(p, link)
	if _, _, err := LoadOrCreateKey(link); err == nil {
		t.Error("symlink accepted")
	}
	junk := filepath.Join(dir, "junk.pem")
	os.WriteFile(junk, []byte("no key"), 0o600)
	if _, _, err := LoadOrCreateKey(junk); err == nil {
		t.Error("junk accepted")
	}
	jwk := k1.PublicJWK()
	if jwk.Kty != "RSA" || jwk.Alg != "RS256" || jwk.Use != "sig" || jwk.Kid != k1.ID || jwk.E != "AQAB" {
		t.Errorf("jwk %+v", jwk)
	}
}

func newTestProvider(t *testing.T) *Provider {
	t.Helper()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.secret"), []byte("  geheimnis-mit-genug-zeichen \n"), 0o640)
	os.WriteFile(filepath.Join(dir, "kurz.secret"), []byte("kurz\n"), 0o640)
	os.WriteFile(filepath.Join(dir, "offen.secret"), []byte("geheimnis-mit-genug-zeichen\n"), 0o644)
	cfg := config.OIDC{Issuer: "https://nas.example.org", EmailDomain: "example.org", Clients: []config.OIDCClient{
		{ID: "a", SecretFile: filepath.Join(dir, "a.secret"), RedirectURIs: []string{"https://a.example/cb"}},
		{ID: "kurz", SecretFile: filepath.Join(dir, "kurz.secret"), RedirectURIs: []string{"https://k.example/cb"}},
		{ID: "offen", SecretFile: filepath.Join(dir, "offen.secret"), RedirectURIs: []string{"https://o.example/cb"}},
		{ID: "fehlt", SecretFile: filepath.Join(dir, "fehlt.secret"), RedirectURIs: []string{"https://f.example/cb"}},
	}}
	p, warn, err := New(cfg, filepath.Join(dir, "key.pem"))
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Join(warn, "\n")
	for _, w := range []string{"created OIDC signing key", "kurz", "readable by everybody", "fehlt"} {
		if !strings.Contains(all, w) {
			t.Errorf("warning %q missing in %s", w, all)
		}
	}
	if strings.Contains(all, "geheimnis") {
		t.Error("secret in a warning")
	}
	return p
}

func TestClientsAndSecrets(t *testing.T) {
	p := newTestProvider(t)
	if p.Authenticate("a", "geheimnis-mit-genug-zeichen") == nil {
		t.Error("trimmed secret refused")
	}
	if p.Authenticate("a", "falsch", "") != nil || p.Authenticate("a") != nil || p.Authenticate("b", "geheimnis-mit-genug-zeichen") != nil {
		t.Error("wrong secret accepted")
	}
	if p.Authenticate("a", "falsch", "geheimnis-mit-genug-zeichen") == nil {
		t.Error("second candidate ignored")
	}
	if p.Client("kurz").Usable() || p.Client("fehlt").Usable() || !p.Client("offen").Usable() {
		t.Error("usable flags")
	}
	if p.Authenticate("fehlt", "") != nil {
		t.Error("client without secret authenticated")
	}
}

func TestCodesAndTokens(t *testing.T) {
	p := newTestProvider(t)
	now := time.Now()
	p.SetClock(func() time.Time { return now })
	id := Identity{Login: "Alice", Name: "Alice B.", Groups: []string{"administrators"}, AuthTime: now}
	req := Request{ClientID: "a", RedirectURI: "https://a.example/cb", Scopes: GrantedScopes([]string{"openid", "email", "offline_access", "email"})}
	if strings.Join(req.Scopes, " ") != "openid email" {
		t.Fatalf("scopes %v", req.Scopes)
	}
	code, err := p.IssueCode(req, id)
	if err != nil {
		t.Fatal(err)
	}
	tr, user, err := p.Redeem("a", code, "https://a.example/cb", "")
	if err != nil || user != "Alice" {
		t.Fatal(err)
	}
	claims, login, ok := p.UserInfo(tr.AccessToken)
	if !ok || login != "Alice" || claims["sub"] != "alice" || claims["email"] != "alice@example.org" || claims["name"] != nil {
		t.Fatalf("userinfo %v", claims)
	}
	// reuse revokes
	if _, _, err := p.Redeem("a", code, "https://a.example/cb", ""); err == nil || !err.(*GrantError).Reused {
		t.Fatalf("reuse: %v", err)
	}
	if _, _, ok := p.UserInfo(tr.AccessToken); ok {
		t.Error("token survived reuse")
	}
	// expiry and purge
	code2, _ := p.IssueCode(req, id)
	tr2, _, _ := p.Redeem("a", code2, "https://a.example/cb", "")
	p.SetClock(func() time.Time { return now.Add(AccessTTL + CodeTTL + time.Second) })
	if _, _, ok := p.UserInfo(tr2.AccessToken); ok {
		t.Error("expired token accepted")
	}
	p.Purge()
	if c, tk := p.Counts(); c != 0 || tk != 0 {
		t.Errorf("after purge: %d codes, %d tokens", c, tk)
	}
	// id_token_hint
	p.SetClock(time.Now)
	code3, _ := p.IssueCode(req, id)
	tr3, _, _ := p.Redeem("a", code3, "https://a.example/cb", "")
	if auds, err := p.HintClients(tr3.IDToken); err != nil || len(auds) != 1 || auds[0] != "a" {
		t.Errorf("hint: %v %v", auds, err)
	}
	other := newTestProvider(t)
	if _, err := other.HintClients(tr3.IDToken); err == nil {
		t.Error("foreign signature accepted")
	}
	// amr from the portal login
	code4, _ := p.IssueCode(req, Identity{Login: "Alice", AuthTime: now, AMR: []string{"pwd", "trusted_device"}})
	tr4, _, _ := p.Redeem("a", code4, "https://a.example/cb", "")
	c4, err := p.verify(tr4.IDToken)
	if err != nil || len(c4["amr"].([]any)) != 2 || c4["amr"].([]any)[1] != "trusted_device" {
		t.Errorf("amr: %v %v", c4["amr"], err)
	}
	if c3, _ := p.verify(tr3.IDToken); c3["amr"] != nil {
		t.Errorf("amr without login method: %v", c3["amr"])
	}
	if n := p.RevokeUser("Alice"); n != 2 {
		t.Errorf("revoked %d", n)
	}
}

func TestPublicClientAndPatterns(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.secret"), []byte("geheimnis-mit-genug-zeichen\n"), 0o640)
	cfg := config.OIDC{Issuer: "https://nas.example.org", Clients: []config.OIDCClient{
		{ID: "a", SecretFile: filepath.Join(dir, "a.secret"), RedirectURIs: []string{"https://a.example/cb"}},
		{ID: "pub", Public: true, RedirectURIs: []string{"http://localhost/*", "https://*.apps.example.org:*/cb", "https://*.de/x"},
			PostLogoutRedirectURIs: []string{"https://*.apps.example.org/*"}},
	}}
	p, warn, err := New(cfg, filepath.Join(dir, "key.pem"))
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Join(warn, "\n")
	if !strings.Contains(all, "oidc client pub: pattern ignored") || strings.Contains(all, "secret") {
		t.Errorf("warnings: %s", all)
	}
	pub := p.Client("pub")
	if !pub.Public || !pub.Usable() || !pub.RequirePKCE || p.Client("a").Public {
		t.Fatalf("public client: %+v", pub)
	}
	// never with a secret, the confidential client never without one
	for _, s := range [][]string{nil, {""}, {"geheimnis-mit-genug-zeichen"}, {"irgendwas-irgendwas"}} {
		if p.Authenticate("pub", s...) != nil {
			t.Errorf("public client authenticated with %q", s)
		}
	}
	if p.AuthenticatePublic("pub") != pub || p.AuthenticatePublic("a") != nil || p.AuthenticatePublic("") != nil ||
		p.AuthenticatePublic("gibtsnicht") != nil || p.Authenticate("a", "geheimnis-mit-genug-zeichen") == nil {
		t.Error("AuthenticatePublic")
	}
	for u, want := range map[string]bool{
		"http://localhost:4711/cb": true, "http://localhost/": true, "https://x.apps.example.org:8443/cb": true,
		"https://apps.example.org/cb": false, "https://x.apps.example.org/cb/x": false, "https://x.de/x": false,
		"http://localhost@evil.example/": false, "https://a.example/cb": false,
	} {
		if pub.HasRedirectURI(u) != want {
			t.Errorf("HasRedirectURI(%q) = %v", u, !want)
		}
	}
	if !pub.HasPostLogoutURI("https://x.apps.example.org/bye") || pub.HasPostLogoutURI("http://localhost:4711/") ||
		!p.Client("a").HasRedirectURI("https://a.example/cb") || p.Client("a").HasRedirectURI("https://a.example/cb/") {
		t.Error("logout / exact")
	}
	// tokens for a public client only with PKCE
	id := Identity{Login: "alice", AuthTime: time.Now()}
	code, _ := p.IssueCode(Request{ClientID: "pub", RedirectURI: "http://localhost:4711/cb", Scopes: []string{"openid"}}, id)
	if _, _, err := p.Redeem("pub", code, "http://localhost:4711/cb", ""); err == nil || !strings.Contains(err.Error(), "PKCE") {
		t.Errorf("public without PKCE: %v", err)
	}
	verifier := strings.Repeat("v", 43)
	code, _ = p.IssueCode(Request{ClientID: "pub", RedirectURI: "http://localhost:4711/cb", Challenge: S256(verifier), Scopes: []string{"openid"}}, id)
	if tr, _, err := p.Redeem("pub", code, "http://localhost:4711/cb", verifier); err != nil || tr.IDToken == "" {
		t.Errorf("public with PKCE: %v", err)
	}
	if m := p.Discovery()["token_endpoint_auth_methods_supported"].([]string); strings.Join(m, " ") != "client_secret_basic client_secret_post none" {
		t.Errorf("auth methods %v", m)
	}
}
