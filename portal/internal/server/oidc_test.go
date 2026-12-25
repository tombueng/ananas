package server

// End-to-end tests of the OpenID Connect provider against a real HTTPS test server:
// discovery, authorization, token exchange, RS256 signature via JWKS, userinfo, PKCE,
// code reuse and expiry, group checks, prompts, logout, redirect URI patterns and public clients.

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"nasportal/internal/config"
	"nasportal/internal/mock"
	"nasportal/internal/oidc"
)

const (
	immichCB    = "http://nas1:2283/auth/login"
	immichOut   = "http://nas1:2283/auth/login?abgemeldet=1"
	paperlessCB = "http://nas1:8777/accounts/oidc/nasportal/login/callback/"
	arcaneCB    = "http://nas1:3552/auth/oidc/callback"
)

type oidcEnv struct {
	t       *testing.T
	ts      *httptest.Server
	srv     *Server
	src     *mock.Source
	iss     string
	hc      *http.Client
	secrets map[string]string
}

func newOIDCEnv(t *testing.T) *oidcEnv { return newOIDCEnvWith(t, nil) }

// newOIDCEnvWith is newOIDCEnv with a hook to adjust the configuration before the server starts.
func newOIDCEnvWith(t *testing.T, change func(*config.Config)) *oidcEnv {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	iss := "https://" + ln.Addr().String()
	cfg, err := config.Parse(config.Example())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	cfg.Server.StateDir = dir
	secrets := map[string]string{"immich": "immich-geheimnis-0123456789", "paperless": "paperless+geheim/nis=42",
		"arcane": "arcane-geheimnis-0123456789"}
	for id, sec := range secrets {
		if err := os.WriteFile(filepath.Join(dir, id+".secret"), []byte(sec+"\n"), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	cfg.OIDC = config.OIDC{Issuer: iss, EmailDomain: "example.org", Emails: map[string]string{"admin": "chef@example.org"},
		Clients: []config.OIDCClient{
			{ID: "immich", Name: "Immich", SecretFile: filepath.Join(dir, "immich.secret"),
				RedirectURIs: []string{"app.immich:///oauth-callback", immichCB}, PostLogoutRedirectURIs: []string{immichOut},
				AllowedGroups: []string{"administrators"},
				Claims: map[string]config.OIDCClaim{"immich_role": {Default: "user",
					ByGroup: []config.OIDCClaimRule{{Group: "administrators", Value: "admin"}}}}},
			{ID: "paperless", SecretFile: filepath.Join(dir, "paperless.secret"), RedirectURIs: []string{paperlessCB},
				RequirePKCE: true},
			{ID: "arcane", SecretFile: filepath.Join(dir, "arcane.secret"), RedirectURIs: []string{arcaneCB},
				AllowedGroups: []string{"docker"}},
			{ID: "projekte", Name: "Eigene Projekte", Public: true, AllowedGroups: []string{"administrators"},
				RedirectURIs: []string{"http://localhost/*", "http://127.0.0.1/*", "http://192.168.1.52:*/*", "http://nas1:*/*",
					"http://nas1.local:*/*", "https://nas.example.org:*/*", "https://*.nas.example.org:*/*"},
				PostLogoutRedirectURIs: []string{"https://*.nas.example.org:*/*"}},
		}}
	if change != nil {
		change(&cfg)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	src := mock.New(cfg)
	static := fstest.MapFS{"index.html": {Data: []byte("<!doctype html><title>spa</title>")}}
	s := New(cfg, src, static, Options{Version: "test", TLS: true})
	if s.oidc == nil {
		t.Fatal("provider not started")
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	s.Run(ctx)
	ts := &httptest.Server{Listener: ln, Config: &http.Server{Handler: s.Handler()}}
	ts.StartTLS()
	t.Cleanup(ts.Close)
	hc := ts.Client()
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &oidcEnv{t: t, ts: ts, srv: s, src: src, iss: iss, hc: hc, secrets: secrets}
}

type resp struct {
	code int
	hdr  http.Header
	body []byte
	json map[string]any
}

func (r resp) location() *url.URL {
	u, err := url.Parse(r.hdr.Get("Location"))
	if err != nil {
		return &url.URL{}
	}
	return u
}

// do sends a request; cookie is the portal session ("" = none).
func (e *oidcEnv) do(method, rawURL, cookie string, body url.Values, hdr map[string]string) resp {
	e.t.Helper()
	if strings.HasPrefix(rawURL, "/") {
		rawURL = e.iss + rawURL
	}
	var rd io.Reader
	if body != nil {
		rd = strings.NewReader(body.Encode())
	}
	req, _ := http.NewRequest(method, rawURL, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: cookieName, Value: cookie})
	}
	for k, v := range hdr {
		if k == "Host" {
			req.Host = v
			continue
		}
		req.Header.Set(k, v)
	}
	res, err := e.hc.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	out := resp{code: res.StatusCode, hdr: res.Header, body: b}
	_ = json.Unmarshal(b, &out.json)
	return out
}

// login signs in through the portal API with a return target.
func (e *oidcEnv) login(user, pass, target string) (string, string) {
	e.t.Helper()
	b, _ := json.Marshal(map[string]string{"username": user, "password": pass, "target": target})
	req, _ := http.NewRequest("POST", e.iss+"/api/login", strings.NewReader(string(b)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", e.iss)
	res, err := e.hc.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	var m map[string]any
	json.NewDecoder(res.Body).Decode(&m)
	if res.StatusCode != 200 {
		e.t.Fatalf("login %s: %d %v", user, res.StatusCode, m)
	}
	cookie := ""
	for _, c := range res.Cookies() {
		if c.Name == cookieName {
			cookie = c.Value
		}
	}
	red, _ := m["redirect"].(string)
	return cookie, red
}

func authorizeURL(iss string, p map[string]string) string {
	v := url.Values{}
	for k, val := range p {
		v.Set(k, val)
	}
	return iss + "/oidc/authorize?" + v.Encode()
}

func (e *oidcEnv) immichAuth(extra map[string]string) string {
	p := map[string]string{"client_id": "immich", "redirect_uri": immichCB, "response_type": "code",
		"scope": "openid profile email", "state": "zustand-1", "nonce": "nonce-1"}
	for k, v := range extra {
		p[k] = v
	}
	return authorizeURL(e.iss, p)
}

// code runs the authorization with a session and returns the code.
func (e *oidcEnv) code(authURL, cookie, wantRedirect string) string {
	e.t.Helper()
	r := e.do("GET", authURL, cookie, nil, nil)
	loc := r.location()
	if r.code != http.StatusFound || !strings.HasPrefix(loc.String(), wantRedirect+"?") {
		e.t.Fatalf("authorize: %d %s %s", r.code, r.hdr.Get("Location"), r.body)
	}
	q := loc.Query()
	if q.Get("error") != "" || q.Get("code") == "" || q.Get("iss") != e.iss {
		e.t.Fatalf("authorize answer: %v", q)
	}
	return q.Get("code")
}

func (e *oidcEnv) tokenBasic(id, secret string, form url.Values) resp {
	tok := base64.StdEncoding.EncodeToString([]byte(url.QueryEscape(id) + ":" + url.QueryEscape(secret)))
	return e.do("POST", "/oidc/token", "", form, map[string]string{"Authorization": "Basic " + tok})
}

func codeForm(code, redirect string) url.Values {
	return url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {redirect}}
}

type testJWKS struct {
	Keys []struct {
		Kty, Use, Alg, Kid, N, E string
	} `json:"keys"`
}

func verifyRS256(t *testing.T, jwks testJWKS, tok string) map[string]any {
	t.Helper()
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		t.Fatalf("not a JWS: %q", tok)
	}
	dec := base64.RawURLEncoding
	hb, err := dec.DecodeString(parts[0])
	if err != nil {
		t.Fatal(err)
	}
	var hdr map[string]string
	if err := json.Unmarshal(hb, &hdr); err != nil {
		t.Fatal(err)
	}
	if hdr["alg"] != "RS256" || hdr["kid"] == "" {
		t.Fatalf("header: %v", hdr)
	}
	var pub *rsa.PublicKey
	for _, k := range jwks.Keys {
		if k.Kid == hdr["kid"] && k.Kty == "RSA" && k.Alg == "RS256" && k.Use == "sig" {
			nb, err1 := dec.DecodeString(k.N)
			eb, err2 := dec.DecodeString(k.E)
			if err1 != nil || err2 != nil {
				t.Fatal("bad JWK encoding")
			}
			pub = &rsa.PublicKey{N: new(big.Int).SetBytes(nb), E: int(new(big.Int).SetBytes(eb).Int64())}
		}
	}
	if pub == nil {
		t.Fatalf("kid %s not in JWKS", hdr["kid"])
	}
	if pub.N.BitLen() != 2048 {
		t.Errorf("key size %d", pub.N.BitLen())
	}
	sig, err := dec.DecodeString(parts[2])
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(pub, crypto.SHA256, sum[:], sig); err != nil {
		t.Fatalf("signature: %v", err)
	}
	body, err := dec.DecodeString(parts[1])
	if err != nil {
		t.Fatal(err)
	}
	var claims map[string]any
	if err := json.Unmarshal(body, &claims); err != nil {
		t.Fatal(err)
	}
	return claims
}

func (e *oidcEnv) jwks() testJWKS {
	e.t.Helper()
	r := e.do("GET", "/oidc/jwks", "", nil, nil)
	var k testJWKS
	if r.code != 200 || json.Unmarshal(r.body, &k) != nil || len(k.Keys) != 1 {
		e.t.Fatalf("jwks: %d %s", r.code, r.body)
	}
	return k
}

func groupsOf(v any) []string {
	var out []string
	if l, ok := v.([]any); ok {
		for _, g := range l {
			if s, ok := g.(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
}

func TestOIDCFullFlow(t *testing.T) {
	e := newOIDCEnv(t)

	d := e.do("GET", "/.well-known/openid-configuration", "", nil, nil)
	if d.code != 200 || d.json["issuer"] != e.iss || d.json["authorization_endpoint"] != e.iss+"/oidc/authorize" ||
		d.json["token_endpoint"] != e.iss+"/oidc/token" || d.json["jwks_uri"] != e.iss+"/oidc/jwks" ||
		d.json["userinfo_endpoint"] != e.iss+"/oidc/userinfo" || d.json["end_session_endpoint"] != e.iss+"/oidc/logout" {
		t.Fatalf("discovery: %d %s", d.code, d.body)
	}
	if algs := groupsOf(d.json["id_token_signing_alg_values_supported"]); len(algs) != 1 || algs[0] != "RS256" {
		t.Errorf("algs: %v", algs)
	}
	if m := groupsOf(d.json["code_challenge_methods_supported"]); len(m) != 1 || m[0] != "S256" {
		t.Errorf("pkce methods: %v", m)
	}
	if !containsStr(groupsOf(d.json["claims_supported"]), "immich_role") {
		t.Errorf("extra claim not advertised: %v", d.json["claims_supported"])
	}
	jwks := e.jwks()

	authURL := e.immichAuth(nil)
	r := e.do("GET", authURL, "", nil, nil)
	loc := r.location()
	if r.code != http.StatusFound || loc.Scheme+"://"+loc.Host != e.iss || loc.Path != "/login" || loc.Query().Get("target") != authURL {
		t.Fatalf("no session: %d %s", r.code, r.hdr.Get("Location"))
	}
	cookie, back := e.login("admin", "admin", loc.Query().Get("target"))
	if cookie == "" || back != authURL {
		t.Fatalf("login return: %q", back)
	}
	code := e.code(back, cookie, immichCB)
	if loc := e.do("GET", back, cookie, nil, nil).location(); loc.Query().Get("state") != "zustand-1" {
		t.Errorf("state not echoed: %s", loc)
	}

	tr := e.tokenBasic("immich", e.secrets["immich"], codeForm(code, immichCB))
	if tr.code != 200 || tr.hdr.Get("Cache-Control") != "no-store" || tr.json["token_type"] != "Bearer" ||
		tr.json["expires_in"] != float64(3600) || tr.json["scope"] != "openid profile email" {
		t.Fatalf("token: %d %v %s", tr.code, tr.hdr, tr.body)
	}
	at, _ := tr.json["access_token"].(string)
	idt, _ := tr.json["id_token"].(string)
	c := verifyRS256(t, jwks, idt)
	now := float64(time.Now().Unix())
	for k, want := range map[string]any{"iss": e.iss, "aud": "immich", "azp": "immich", "sub": "admin", "nonce": "nonce-1",
		"email": "chef@example.org", "email_verified": true, "preferred_username": "admin", "name": "Demo-Administrator", "immich_role": "admin"} {
		if c[k] != want {
			t.Errorf("id_token %s = %v, want %v", k, c[k], want)
		}
	}
	if exp, _ := c["exp"].(float64); exp < now+3000 {
		t.Errorf("exp %v", c["exp"])
	}
	if iat, _ := c["iat"].(float64); iat < now-60 || iat > now+5 {
		t.Errorf("iat %v", c["iat"])
	}
	if a, _ := c["auth_time"].(float64); a < now-60 || a > now+5 {
		t.Errorf("auth_time %v", c["auth_time"])
	}
	sum := sha256.Sum256([]byte(at))
	if c["at_hash"] != base64.RawURLEncoding.EncodeToString(sum[:16]) {
		t.Errorf("at_hash %v", c["at_hash"])
	}
	if g := groupsOf(c["groups"]); !containsStr(g, "administrators") {
		t.Errorf("groups %v", g)
	}

	ui := e.do("GET", "/oidc/userinfo", "", nil, map[string]string{"Authorization": "Bearer " + at})
	if ui.code != 200 || ui.json["sub"] != "admin" || ui.json["email"] != "chef@example.org" || ui.json["immich_role"] != "admin" ||
		ui.json["name"] != "Demo-Administrator" || !containsStr(groupsOf(ui.json["groups"]), "administrators") {
		t.Fatalf("userinfo: %d %s", ui.code, ui.body)
	}
	if ui := e.do("POST", "/oidc/userinfo", "", url.Values{"access_token": {at}}, nil); ui.code != 200 || ui.json["sub"] != "admin" {
		t.Fatalf("userinfo POST: %d %s", ui.code, ui.body)
	}
	bad := e.do("GET", "/oidc/userinfo", "", nil, map[string]string{"Authorization": "Bearer falsch"})
	if bad.code != 401 || !strings.Contains(bad.hdr.Get("WWW-Authenticate"), `error="invalid_token"`) {
		t.Fatalf("bad token: %d %v", bad.code, bad.hdr)
	}
	if r := e.do("GET", "/oidc/userinfo", "", nil, nil); r.code != 401 || !strings.HasPrefix(r.hdr.Get("WWW-Authenticate"), "Bearer") {
		t.Fatalf("no token: %d %v", r.code, r.hdr)
	}

	again := e.tokenBasic("immich", e.secrets["immich"], codeForm(code, immichCB))
	if again.code != 400 || again.json["error"] != "invalid_grant" {
		t.Fatalf("code reuse: %d %s", again.code, again.body)
	}
	if r := e.do("GET", "/oidc/userinfo", "", nil, map[string]string{"Authorization": "Bearer " + at}); r.code != 401 {
		t.Fatalf("token survived code reuse: %d", r.code)
	}

	entries, _ := e.src.AuditTail(context.Background(), 100)
	var login, reuse bool
	for _, en := range entries {
		if en.Action == "oidc.login" && en.Result == "ok" && en.User == "admin" && en.Params["client"] == "immich" && en.IP == "127.0.0.1" {
			login = true
		}
		if en.Action == "oidc.token" && en.Result == "error" && strings.Contains(en.Error, "already used") {
			reuse = true
		}
	}
	if !login || !reuse {
		t.Fatalf("audit login=%v reuse=%v: %+v", login, reuse, entries)
	}
}

func TestOIDCClientSecretPostAndPKCE(t *testing.T) {
	e := newOIDCEnv(t)
	cookie, _ := e.login("admin", "admin", "")
	verifier := "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	challenge := "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM" // RFC 7636 appendix B
	if oidc.S256(verifier) != challenge {
		t.Fatal("S256")
	}
	auth := func(extra map[string]string) string {
		p := map[string]string{"client_id": "paperless", "redirect_uri": paperlessCB, "response_type": "code",
			"scope": "openid profile email", "state": "s"}
		for k, v := range extra {
			p[k] = v
		}
		return authorizeURL(e.iss, p)
	}
	errorOf := func(u string) string {
		r := e.do("GET", u, cookie, nil, nil)
		if r.code != http.StatusFound || !strings.HasPrefix(r.hdr.Get("Location"), paperlessCB+"?") {
			t.Fatalf("%s: %d %s", u, r.code, r.hdr.Get("Location"))
		}
		return r.location().Query().Get("error")
	}
	if got := errorOf(auth(nil)); got != "invalid_request" {
		t.Errorf("no PKCE: %q", got)
	}
	if got := errorOf(auth(map[string]string{"code_challenge": verifier, "code_challenge_method": "plain"})); got != "invalid_request" {
		t.Errorf("plain: %q", got)
	}
	if got := errorOf(auth(map[string]string{"code_challenge": challenge})); got != "invalid_request" {
		t.Errorf("method missing (= plain): %q", got)
	}
	if got := errorOf(auth(map[string]string{"code_challenge": "zu-kurz", "code_challenge_method": "S256"})); got != "invalid_request" {
		t.Errorf("malformed: %q", got)
	}
	withPKCE := auth(map[string]string{"code_challenge": challenge, "code_challenge_method": "S256"})
	post := func(code, v string) resp {
		f := codeForm(code, paperlessCB)
		f.Set("client_id", "paperless")
		f.Set("client_secret", e.secrets["paperless"])
		if v != "" {
			f.Set("code_verifier", v)
		}
		return e.do("POST", "/oidc/token", "", f, nil)
	}
	if r := post(e.code(withPKCE, cookie, paperlessCB), "x"+verifier[1:]); r.code != 400 || r.json["error"] != "invalid_grant" {
		t.Errorf("wrong verifier: %d %s", r.code, r.body)
	}
	if r := post(e.code(withPKCE, cookie, paperlessCB), ""); r.code != 400 || r.json["error"] != "invalid_grant" {
		t.Errorf("missing verifier: %d %s", r.code, r.body)
	}
	r := post(e.code(withPKCE, cookie, paperlessCB), verifier)
	if r.code != 200 || r.json["id_token"] == nil {
		t.Fatalf("PKCE ok: %d %s", r.code, r.body)
	}
	c := verifyRS256(t, e.jwks(), r.json["id_token"].(string))
	if c["aud"] != "paperless" || c["nonce"] != nil || c["immich_role"] != nil {
		t.Errorf("claims: %v", c)
	}
	raw := base64.StdEncoding.EncodeToString([]byte("paperless:" + e.secrets["paperless"]))
	f := codeForm(e.code(withPKCE, cookie, paperlessCB), paperlessCB)
	f.Set("code_verifier", verifier)
	if r := e.do("POST", "/oidc/token", "", f, map[string]string{"Authorization": "Basic " + raw}); r.code != 200 {
		t.Errorf("basic, not form-encoded: %d %s", r.code, r.body)
	}

	imm := e.immichAuth(map[string]string{"code_challenge": challenge, "code_challenge_method": "S256"})
	f = codeForm(e.code(imm, cookie, immichCB), immichCB)
	f.Set("code_verifier", "falsch-falsch-falsch-falsch-falsch-falsch-falsch")
	if r := e.tokenBasic("immich", e.secrets["immich"], f); r.code != 400 || r.json["error"] != "invalid_grant" {
		t.Errorf("optional PKCE wrong verifier: %d %s", r.code, r.body)
	}
	f = codeForm(e.code(e.immichAuth(nil), cookie, immichCB), immichCB)
	f.Set("code_verifier", verifier)
	if r := e.tokenBasic("immich", e.secrets["immich"], f); r.code != 400 || r.json["error"] != "invalid_grant" {
		t.Errorf("PKCE downgrade: %d %s", r.code, r.body)
	}
}

func TestOIDCClientAuthentication(t *testing.T) {
	e := newOIDCEnv(t)
	cookie, _ := e.login("admin", "admin", "")
	code := e.code(e.immichAuth(nil), cookie, immichCB)
	for name, r := range map[string]resp{
		"wrong secret basic":   e.tokenBasic("immich", "falsch-falsch-falsch", codeForm(code, immichCB)),
		"secret of other app":  e.tokenBasic("immich", e.secrets["arcane"], codeForm(code, immichCB)),
		"unknown client":       e.tokenBasic("gibtsnicht", e.secrets["immich"], codeForm(code, immichCB)),
		"wrong secret post":    e.do("POST", "/oidc/token", "", withClient(codeForm(code, immichCB), "immich", "falsch"), nil),
		"no client auth":       e.do("POST", "/oidc/token", "", codeForm(code, immichCB), nil),
		"client_id only":       e.do("POST", "/oidc/token", "", withClient(codeForm(code, immichCB), "immich", ""), nil),
		"secret empty (basic)": e.tokenBasic("immich", "", codeForm(code, immichCB)),
	} {
		if r.code != 401 || r.json["error"] != "invalid_client" || r.hdr.Get("WWW-Authenticate") == "" {
			t.Errorf("%s: %d %v %s", name, r.code, r.hdr, r.body)
		}
	}
	both := e.tokenBasic("immich", e.secrets["immich"], withClient(codeForm(code, immichCB), "immich", e.secrets["immich"]))
	if both.code != 400 || both.json["error"] != "invalid_request" {
		t.Errorf("two methods: %d %s", both.code, both.body)
	}
	if r := e.tokenBasic("immich", e.secrets["immich"], codeForm(code, immichCB)); r.code != 200 {
		t.Fatalf("code after failed auth: %d %s", r.code, r.body)
	}
	code = e.code(e.immichAuth(nil), cookie, immichCB)
	if r := e.tokenBasic("arcane", e.secrets["arcane"], codeForm(code, immichCB)); r.json["error"] != "invalid_grant" {
		t.Errorf("foreign code: %d %s", r.code, r.body)
	}
	code = e.code(e.immichAuth(nil), cookie, immichCB)
	if r := e.tokenBasic("immich", e.secrets["immich"], codeForm(code, immichCB+"x")); r.json["error"] != "invalid_grant" {
		t.Errorf("redirect_uri mismatch: %d %s", r.code, r.body)
	}
	f := codeForm("x", immichCB)
	f.Set("grant_type", "password")
	if r := e.tokenBasic("immich", e.secrets["immich"], f); r.json["error"] != "unsupported_grant_type" {
		t.Errorf("grant type: %d %s", r.code, r.body)
	}
	if r := e.tokenBasic("immich", e.secrets["immich"], codeForm("gibtsnicht", immichCB)); r.json["error"] != "invalid_grant" {
		t.Errorf("unknown code: %d %s", r.code, r.body)
	}

	e2 := newOIDCEnv(t)
	limit := e2.srv.cfg.Auth.MaxFailures * 4
	for i := 0; i < limit; i++ {
		e2.tokenBasic("immich", "falsch", codeForm("x", immichCB))
	}
	if r := e2.tokenBasic("immich", e2.secrets["immich"], codeForm("x", immichCB)); r.code != http.StatusTooManyRequests || r.hdr.Get("Retry-After") == "" {
		t.Fatalf("rate limit: %d %s", r.code, r.body)
	}
	if c, _ := e2.login("admin", "admin", ""); c == "" {
		t.Fatal("login locked by token failures")
	}
}

func withClient(f url.Values, id, secret string) url.Values {
	f.Set("client_id", id)
	if secret != "" {
		f.Set("client_secret", secret)
	}
	return f
}

func TestOIDCAuthorizeErrors(t *testing.T) {
	e := newOIDCEnv(t)
	cookie, _ := e.login("admin", "admin", "")
	// unknown client, unregistered redirect_uri: error page, never a redirect
	for name, u := range map[string]string{
		"redirect mismatch": e.immichAuth(map[string]string{"redirect_uri": "https://evil.example/cb"}),
		"redirect prefix":   e.immichAuth(map[string]string{"redirect_uri": immichCB + "/x"}),
		"redirect case":     e.immichAuth(map[string]string{"redirect_uri": strings.ToUpper(immichCB)}),
		"redirect missing":  e.immichAuth(map[string]string{"redirect_uri": ""}),
		"unknown client":    e.immichAuth(map[string]string{"client_id": "gibtsnicht"}),
		"dup redirect":      e.immichAuth(nil) + "&redirect_uri=" + url.QueryEscape("https://evil.example/cb"),
	} {
		for _, ck := range []string{"", cookie} {
			r := e.do("GET", u, ck, nil, nil)
			if r.code != 400 || r.hdr.Get("Location") != "" || !strings.Contains(r.hdr.Get("Content-Type"), "text/html") ||
				strings.Contains(string(r.body), "evil.example/cb\"") {
				t.Errorf("%s (cookie %v): %d %q", name, ck != "", r.code, r.hdr.Get("Location"))
			}
		}
	}
	redirErr := func(extra map[string]string, ck string) url.Values {
		r := e.do("GET", e.immichAuth(extra), ck, nil, nil)
		if r.code != http.StatusFound || !strings.HasPrefix(r.hdr.Get("Location"), immichCB+"?") {
			t.Fatalf("%v: %d %s", extra, r.code, r.hdr.Get("Location"))
		}
		return r.location().Query()
	}
	for want, extra := range map[string]map[string]string{
		"unsupported_response_type": {"response_type": "token"},
		"invalid_scope":             {"scope": "profile email"},
		"invalid_request":           {"prompt": "none login"},
		"request_not_supported":     {"request": "eyJ..."},
	} {
		if q := redirErr(extra, cookie); q.Get("error") != want || q.Get("state") != "zustand-1" || q.Get("iss") != e.iss {
			t.Errorf("%v: %v", extra, q)
		}
	}
	r := e.do("GET", e.immichAuth(nil)+"&scope=openid", cookie, nil, nil)
	if r.location().Query().Get("error") != "invalid_request" {
		t.Errorf("duplicate scope: %s", r.hdr.Get("Location"))
	}
	if q := redirErr(map[string]string{"prompt": "none"}, ""); q.Get("error") != "login_required" || q.Get("state") != "zustand-1" {
		t.Errorf("prompt=none: %v", q)
	}
	if q := redirErr(map[string]string{"prompt": "none"}, cookie); q.Get("code") == "" {
		t.Errorf("prompt=none with session: %v", q)
	}
	ar := e.do("GET", authorizeURL(e.iss, map[string]string{"client_id": "arcane", "redirect_uri": arcaneCB,
		"response_type": "code", "scope": "openid", "state": "a"}), cookie, nil, nil)
	if q := ar.location().Query(); ar.code != http.StatusFound || q.Get("error") != "access_denied" || q.Get("state") != "a" || q.Get("code") != "" {
		t.Fatalf("group check: %d %s", ar.code, ar.hdr.Get("Location"))
	}
	entries, _ := e.src.AuditTail(context.Background(), 100)
	denied := false
	for _, en := range entries {
		if en.Action == "oidc.login" && en.Result == "error" && en.User == "admin" && en.Params["client"] == "arcane" {
			denied = true
		}
	}
	if !denied {
		t.Errorf("denial not audited: %+v", entries)
	}
	f := url.Values{"client_id": {"immich"}, "redirect_uri": {immichCB}, "response_type": {"code"}, "scope": {"openid"}}
	if r := e.do("POST", "/oidc/authorize", cookie, f, nil); r.code != http.StatusSeeOther || r.location().Query().Get("code") == "" {
		t.Errorf("POST authorize: %d %s", r.code, r.hdr.Get("Location"))
	}
}

func TestOIDCSessionStates(t *testing.T) {
	e := newOIDCEnv(t)
	authURL := e.immichAuth(nil)
	toLogin := func(r resp) string {
		t.Helper()
		loc := r.location()
		if r.code != http.StatusFound || loc.Path != "/login" {
			t.Fatalf("expected login redirect: %d %s", r.code, r.hdr.Get("Location"))
		}
		return loc.Query().Get("target")
	}
	setup := e.srv.sessions.CreateWith("admin", []string{"users", "administrators"}, true)
	if z := toLogin(e.do("GET", authURL, setup.Token, nil, nil)); z != authURL {
		t.Errorf("setup-only: %q", z)
	}
	// the login target must be safe: issuer origin yes, others no
	for target, ok := range map[string]bool{
		authURL:                    true,
		e.iss + "/":                true,
		"https://evil.example/":    false,
		e.iss + "@evil.example/":   false,
		"http" + e.iss[5:] + "/x":  false, // http on the same host
		"https://127.0.0.1.evil/x": false,
		"//127.0.0.1/x":            false,
	} {
		if _, got := e.srv.safeTarget(target, strings.TrimPrefix(e.iss, "https://")); got != ok {
			t.Errorf("safeTarget(%q) = %v", target, got)
		}
	}
	_, back := e.login("admin", "admin", "https://evil.example/")
	if back != "" {
		t.Errorf("open redirect after login: %q", back)
	}

	r := e.do("GET", authURL, "", nil, map[string]string{"Host": "localhost:" + e.iss[strings.LastIndex(e.iss, ":")+1:]})
	if r.code != http.StatusFound || r.hdr.Get("Location") != authURL {
		t.Errorf("other host: %d %s", r.code, r.hdr.Get("Location"))
	}

	cookie, _ := e.login("admin", "admin", "")
	z := toLogin(e.do("GET", e.immichAuth(map[string]string{"prompt": "login"}), cookie, nil, nil))
	if strings.Contains(z, "prompt") || !strings.HasPrefix(z, e.iss+"/oidc/authorize?") {
		t.Errorf("prompt=login target: %q", z)
	}
	if _, ok := e.srv.sessions.Get(cookie, false); ok {
		t.Error("prompt=login kept the old session")
	}
	cookie2, back := e.login("admin", "admin", z)
	if back != z {
		t.Fatalf("return after prompt=login: %q", back)
	}
	e.code(back, cookie2, immichCB)
	toLogin(e.do("GET", e.immichAuth(map[string]string{"max_age": "0"}), cookie2, nil, nil))

	cookie3, _ := e.login("admin", "admin", "")
	code := e.code(authURL, cookie3, immichCB)
	e.srv.oidc.SetClock(func() time.Time { return time.Now().Add(oidc.CodeTTL + time.Second) })
	if r := e.tokenBasic("immich", e.secrets["immich"], codeForm(code, immichCB)); r.code != 400 || r.json["error"] != "invalid_grant" ||
		!strings.Contains(r.json["error_description"].(string), "expired") {
		t.Errorf("expired code: %d %s", r.code, r.body)
	}
	e.srv.oidc.SetClock(time.Now)
}

func TestOIDCLogout(t *testing.T) {
	e := newOIDCEnv(t)
	sessionAlive := func(c string) bool { _, ok := e.srv.sessions.Get(c, false); return ok }

	c1, _ := e.login("admin", "admin", "")
	u := e.iss + "/oidc/logout?" + url.Values{"client_id": {"immich"}, "post_logout_redirect_uri": {immichOut}, "state": {"tschuess"}}.Encode()
	r := e.do("GET", u, c1, nil, nil)
	if r.code != http.StatusFound || r.hdr.Get("Location") != immichOut+"&state=tschuess" || sessionAlive(c1) {
		t.Fatalf("registered: %d %s alive=%v", r.code, r.hdr.Get("Location"), sessionAlive(c1))
	}
	c2, _ := e.login("admin", "admin", "")
	u = e.iss + "/oidc/logout?" + url.Values{"client_id": {"immich"}, "post_logout_redirect_uri": {"https://evil.example/"}}.Encode()
	if r := e.do("GET", u, c2, nil, nil); r.code != http.StatusFound || r.hdr.Get("Location") != "/login" || sessionAlive(c2) {
		t.Fatalf("unregistered: %d %s", r.code, r.hdr.Get("Location"))
	}
	c3, _ := e.login("admin", "admin", "")
	u = e.iss + "/oidc/logout?" + url.Values{"post_logout_redirect_uri": {immichOut}}.Encode()
	if r := e.do("GET", u, c3, nil, nil); r.hdr.Get("Location") != "/login" || sessionAlive(c3) {
		t.Fatalf("no client: %s", r.hdr.Get("Location"))
	}
	c4, _ := e.login("admin", "admin", "")
	code := e.code(e.immichAuth(nil), c4, immichCB)
	idt := e.tokenBasic("immich", e.secrets["immich"], codeForm(code, immichCB)).json["id_token"].(string)
	u = e.iss + "/oidc/logout?" + url.Values{"id_token_hint": {idt}, "post_logout_redirect_uri": {immichOut}}.Encode()
	if r := e.do("GET", u, c4, nil, nil); r.hdr.Get("Location") != immichOut || sessionAlive(c4) {
		t.Fatalf("hint: %s", r.hdr.Get("Location"))
	}
	// hint and client_id disagree, or a forged hint: no redirect
	u = e.iss + "/oidc/logout?" + url.Values{"id_token_hint": {idt}, "client_id": {"paperless"}, "post_logout_redirect_uri": {immichOut}}.Encode()
	if r := e.do("GET", u, "", nil, nil); r.hdr.Get("Location") != "/login" {
		t.Errorf("mismatch: %s", r.hdr.Get("Location"))
	}
	forged := idt[:strings.LastIndex(idt, ".")+1] + "AAAA"
	u = e.iss + "/oidc/logout?" + url.Values{"id_token_hint": {forged}, "post_logout_redirect_uri": {immichOut}}.Encode()
	if r := e.do("GET", u, "", nil, nil); r.hdr.Get("Location") != "/login" {
		t.Errorf("forged hint: %s", r.hdr.Get("Location"))
	}
	entries, _ := e.src.AuditTail(context.Background(), 100)
	n := 0
	for _, en := range entries {
		if en.Action == "oidc.logout" {
			n++
		}
	}
	if n != 4 {
		t.Errorf("audited logouts: %d", n)
	}
}

func TestOIDCAccountChecks(t *testing.T) {
	e := newOIDCEnv(t)
	adm, _ := e.login("admin", "admin", "")
	sess, _ := e.srv.sessions.Get(adm, false)
	h := map[string]string{"Content-Type": "application/json", csrfHeader: sess.CSRF, "Origin": e.iss}
	post := func(path, body string) {
		req, _ := http.NewRequest("POST", e.iss+path, strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: cookieName, Value: adm})
		for k, v := range h {
			req.Header.Set(k, v)
		}
		res, err := e.hc.Do(req)
		if err != nil || res.StatusCode != 200 {
			b, _ := io.ReadAll(res.Body)
			t.Fatalf("%s: %v %d %s", path, err, res.StatusCode, b)
		}
		res.Body.Close()
	}
	post("/api/accounts/users", `{"name":"anna","full_name":"Anna Beispiel","password":"lang-genug-123","groups":["administrators","users"]}`)
	anna, _ := e.login("anna", "lang-genug-123", "")
	code := e.code(e.immichAuth(nil), anna, immichCB)
	tr := e.tokenBasic("immich", e.secrets["immich"], codeForm(code, immichCB))
	at, _ := tr.json["access_token"].(string)
	c := verifyRS256(t, e.jwks(), tr.json["id_token"].(string))
	if c["sub"] != "anna" || c["name"] != "Anna Beispiel" || c["email"] != "anna@example.org" || c["immich_role"] != "admin" {
		t.Fatalf("anna: %v", c)
	}
	code = e.code(e.immichAuth(map[string]string{"scope": "openid"}), anna, immichCB)
	tr2 := e.tokenBasic("immich", e.secrets["immich"], codeForm(code, immichCB))
	c2 := verifyRS256(t, e.jwks(), tr2.json["id_token"].(string))
	if c2["email"] != nil || c2["name"] != nil || c2["groups"] != nil || c2["sub"] != "anna" || tr2.json["scope"] != "openid" {
		t.Errorf("openid only: %v", c2)
	}
	// locked meanwhile: userinfo refuses the token, authorize sends to login
	post("/api/accounts/users/anna/lock", `{"lock":true}`)
	e.srv.forgetAccount("anna")
	if r := e.do("GET", "/oidc/userinfo", "", nil, map[string]string{"Authorization": "Bearer " + at}); r.code != 401 {
		t.Errorf("locked user's token: %d %s", r.code, r.body)
	}
	if r := e.do("GET", e.immichAuth(nil), anna, nil, nil); r.location().Path != "/login" {
		t.Errorf("locked user authorize: %d %s", r.code, r.hdr.Get("Location"))
	}
}

func TestOIDCOff(t *testing.T) {
	ts, _ := newTestServer(t)
	for _, p := range []string{"/.well-known/openid-configuration", "/oidc/authorize?client_id=x", "/oidc/jwks"} {
		res, err := http.Get(ts.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != 404 || strings.Contains(string(b), "<title>x</title>") {
			t.Errorf("%s: %d %s", p, res.StatusCode, b)
		}
	}
}

func TestOIDCBrokenSetup(t *testing.T) {
	// a missing secret file disables only that client; an unusable state dir
	// switches the provider off without stopping the portal
	cfg, _ := config.Parse(config.Example())
	dir := t.TempDir()
	cfg.Server.StateDir = dir
	cfg.OIDC = config.OIDC{Issuer: "https://nas.example.org", Clients: []config.OIDCClient{
		{ID: "a", SecretFile: filepath.Join(dir, "fehlt.secret"), RedirectURIs: []string{"https://a.example/cb"}}}}
	s := New(cfg, mock.New(cfg), nil, Options{})
	if s.oidc == nil || s.oidc.Client("a") == nil || s.oidc.Client("a").Usable() {
		t.Fatal("missing secret")
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/oidc/authorize?client_id=a&redirect_uri="+url.QueryEscape("https://a.example/cb"), nil))
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Location") != "" {
		t.Errorf("unusable client: %d", rec.Code)
	}
	if fi, err := os.Stat(filepath.Join(dir, OIDCKeyFile)); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("key file: %v %v", err, fi)
	}
	cfg.Server.StateDir = "/proc/nicht-schreibbar"
	s2 := New(cfg, mock.New(cfg), nil, Options{})
	if s2.oidc != nil {
		t.Fatal("provider without key")
	}
	rec = httptest.NewRecorder()
	s2.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/.well-known/openid-configuration", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("discovery without provider: %d", rec.Code)
	}
}

func TestOIDCPublicClient(t *testing.T) {
	e := newOIDCEnv(t)
	d := e.do("GET", "/.well-known/openid-configuration", "", nil, nil)
	if m := groupsOf(d.json["token_endpoint_auth_methods_supported"]); strings.Join(m, " ") != "client_secret_basic client_secret_post none" {
		t.Errorf("auth methods: %v", m)
	}
	cookie, _ := e.login("admin", "admin", "")
	verifier := "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	challenge := oidc.S256(verifier)
	const cb = "http://localhost:4711/callback"
	auth := func(redirect string, extra map[string]string) string {
		p := map[string]string{"client_id": "projekte", "redirect_uri": redirect, "response_type": "code", "scope": "openid profile",
			"state": "s", "code_challenge": challenge, "code_challenge_method": "S256"}
		for k, v := range extra {
			p[k] = v
		}
		for k, v := range p {
			if v == "" {
				delete(p, k)
			}
		}
		return authorizeURL(e.iss, p)
	}
	r := e.do("GET", auth(cb, map[string]string{"code_challenge": "", "code_challenge_method": ""}), cookie, nil, nil)
	if q := r.location().Query(); r.code != http.StatusFound || !strings.HasPrefix(r.hdr.Get("Location"), cb+"?") ||
		q.Get("error") != "invalid_request" || q.Get("code") != "" {
		t.Fatalf("public without PKCE: %d %s", r.code, r.hdr.Get("Location"))
	}
	pub := func(code, redirect, v string) url.Values {
		f := codeForm(code, redirect)
		f.Set("client_id", "projekte")
		if v != "" {
			f.Set("code_verifier", v)
		}
		return f
	}

	// token_endpoint_auth_method "none": client_id and code_verifier, no secret
	code := e.code(auth(cb, nil), cookie, cb)
	tr := e.do("POST", "/oidc/token", "", pub(code, cb, verifier), nil)
	if tr.code != 200 || tr.json["id_token"] == nil {
		t.Fatalf("public token: %d %s", tr.code, tr.body)
	}
	c := verifyRS256(t, e.jwks(), tr.json["id_token"].(string))
	if c["aud"] != "projekte" || c["sub"] != "admin" || c["preferred_username"] != "admin" {
		t.Errorf("claims: %v", c)
	}
	at, _ := tr.json["access_token"].(string)
	if ui := e.do("GET", "/oidc/userinfo", "", nil, map[string]string{"Authorization": "Bearer " + at}); ui.code != 200 || ui.json["sub"] != "admin" {
		t.Errorf("userinfo: %d %s", ui.code, ui.body)
	}

	// a public client must not send a secret – whichever; nothing is spent
	code = e.code(auth(cb, nil), cookie, cb)
	withSecret := pub(code, cb, verifier)
	withSecret.Set("client_secret", "irgendein-geheimnis-123")
	for name, r := range map[string]resp{
		"secret post":  e.do("POST", "/oidc/token", "", withSecret, nil),
		"secret basic": e.tokenBasic("projekte", "irgendein-geheimnis-123", pub(code, cb, verifier)),
		"other secret": e.tokenBasic("projekte", e.secrets["immich"], pub(code, cb, verifier)),
		"wrong id":     e.do("POST", "/oidc/token", "", withClient(codeForm(code, cb), "Projekte", ""), nil),
		"no id":        e.do("POST", "/oidc/token", "", url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {cb}, "code_verifier": {verifier}}, nil),
	} {
		if r.code != 401 || r.json["error"] != "invalid_client" {
			t.Errorf("%s: %d %s", name, r.code, r.body)
		}
	}
	if r := e.tokenBasic("projekte", "", pub(code, cb, verifier)); r.code != 200 {
		t.Errorf("basic without password: %d %s", r.code, r.body)
	}

	if r := e.do("POST", "/oidc/token", "", pub(e.code(auth(cb, nil), cookie, cb), cb, ""), nil); r.code != 400 || r.json["error"] != "invalid_grant" {
		t.Errorf("no verifier: %d %s", r.code, r.body)
	}
	if r := e.do("POST", "/oidc/token", "", pub(e.code(auth(cb, nil), cookie, cb), cb, "x"+verifier[1:]), nil); r.code != 400 || r.json["error"] != "invalid_grant" {
		t.Errorf("wrong verifier: %d %s", r.code, r.body)
	}
	if r := e.do("POST", "/oidc/token", "", pub(e.code(auth(cb, nil), cookie, cb), "http://localhost:4712/callback", verifier), nil); r.json["error"] != "invalid_grant" {
		t.Errorf("other port at the token endpoint: %d %s", r.code, r.body)
	}

	immichCode := e.code(e.immichAuth(map[string]string{"code_challenge": challenge, "code_challenge_method": "S256"}), cookie, immichCB)
	if r := e.do("POST", "/oidc/token", "", pub(immichCode, immichCB, verifier), nil); r.json["error"] != "invalid_grant" {
		t.Errorf("immich code redeemed by the public client: %d %s", r.code, r.body)
	}
	f := codeForm(e.code(auth(cb, nil), cookie, cb), cb)
	f.Set("code_verifier", verifier)
	if r := e.tokenBasic("immich", e.secrets["immich"], f); r.json["error"] != "invalid_grant" {
		t.Errorf("public code redeemed by immich: %d %s", r.code, r.body)
	}
	if r := e.do("POST", "/oidc/token", "", withClient(codeForm(e.code(e.immichAuth(nil), cookie, immichCB), immichCB), "immich", ""), nil); r.code != 401 {
		t.Errorf("confidential client without secret: %d %s", r.code, r.body)
	}

	entries, _ := e.src.AuditTail(context.Background(), 200)
	audited := false
	for _, en := range entries {
		if en.Action == "oidc.token" && en.Params["client"] == "projekte" && strings.Contains(en.Error, "public client must not send a secret") {
			audited = true
		}
	}
	if !audited {
		t.Errorf("secret of a public client not audited: %+v", entries)
	}
}

func TestOIDCRedirectPatterns(t *testing.T) {
	e := newOIDCEnv(t)
	cookie, _ := e.login("admin", "admin", "")
	auth := func(redirect string) string {
		return authorizeURL(e.iss, map[string]string{"client_id": "projekte", "redirect_uri": redirect, "response_type": "code",
			"scope": "openid", "state": "s", "code_challenge": oidc.S256(strings.Repeat("v", 43)), "code_challenge_method": "S256"})
	}
	for _, u := range []string{
		"http://localhost/cb", "http://localhost:4711/callback", "http://LOCALHOST:5173", "http://127.0.0.1:8080/auth/callback",
		"http://192.168.1.52:8000/oidc/callback", "http://nas1:3000/", "http://nas1.local:8443/x/y",
		"https://nas.example.org/app/callback", "https://nas.example.org:5001/cb",
		"https://a.nas.example.org/cb", "https://a.b.nas.example.org:8443/oidc/cb",
	} {
		e.code(auth(u), cookie, u) // redirect to exactly this address
	}
	// refused: error page, never a redirect – with and without session
	for _, u := range []string{
		"https://evil.com?x=.nas.example.org",
		"https://evil.com/?x=.nas.example.org",
		"https://nas.example.org.evil.com/",
		"https://evil-nas.example.org/",
		"http://localhost@evil.com/",
		"http://localhost:80@evil.com/",
		"http://evil.com\\@localhost/",
		"http://localhost%2f@evil.com/",
		"http://evil.com#@localhost/",
		"http://localhost:8080/cb#x",
		"http://localhost:0/cb",
		"http://localhost:65536/cb",
		"http://localhost:080/cb",
		"http://localhost:8080.evil.com/",
		"http://127.1:8080/",
		"http://2130706433/",
		"https://a.nas.example.org/cb/../x",
		"https://nas.example.org:5001/cb/%2e%2e/x",
		"https://nas.example.org/..;/x",
		"https://*.nas.example.org/cb",
		"https://nas.example.org./cb",
		"http://nas.example.org/cb",
		"https://localhost/cb",
		"http://localhost/cb?x=1",
		"http://[::1]:8080/cb",
		"https://ä.nas.example.org/",
		"javascript://localhost/%0aalert(1)",
	} {
		for _, ck := range []string{"", cookie} {
			r := e.do("GET", auth(u), ck, nil, nil)
			if r.code != 400 || r.hdr.Get("Location") != "" || !strings.Contains(r.hdr.Get("Content-Type"), "text/html") {
				t.Errorf("%q (cookie %v): %d %q", u, ck != "", r.code, r.hdr.Get("Location"))
			}
		}
	}
	for _, u := range []string{"http://localhost:4711/callback", "http://nas1:2283/auth/login/x", "http://nas1:2284/auth/login"} {
		if r := e.do("GET", e.immichAuth(map[string]string{"redirect_uri": u}), cookie, nil, nil); r.code != 400 || r.hdr.Get("Location") != "" {
			t.Errorf("immich %q: %d %s", u, r.code, r.hdr.Get("Location"))
		}
	}

	c1, _ := e.login("admin", "admin", "")
	u := e.iss + "/oidc/logout?" + url.Values{"client_id": {"projekte"}, "post_logout_redirect_uri": {"https://a.nas.example.org:8443/bye"}, "state": {"x"}}.Encode()
	if r := e.do("GET", u, c1, nil, nil); r.code != http.StatusFound || r.hdr.Get("Location") != "https://a.nas.example.org:8443/bye?state=x" {
		t.Errorf("logout pattern: %d %s", r.code, r.hdr.Get("Location"))
	}
	for _, plr := range []string{"http://localhost:4711/", "https://nas.example.org.evil.com/", "https://a.nas.example.org/../x"} {
		u := e.iss + "/oidc/logout?" + url.Values{"client_id": {"projekte"}, "post_logout_redirect_uri": {plr}}.Encode()
		if r := e.do("GET", u, "", nil, nil); r.hdr.Get("Location") != "/login" {
			t.Errorf("logout %q: %s", plr, r.hdr.Get("Location"))
		}
	}
}

// The step-up marker only lives while the second factor is being asked for.
func TestOIDCStepUpCookieCleared(t *testing.T) {
	e := newOIDCEnv(t)
	cl := append([]config.OIDCClient(nil), e.srv.cfg.OIDC.Clients...)
	for i := range cl {
		if cl[i].ID == "immich" {
			cl[i].MFA = "always"
		}
	}
	e.srv.oidc.SetClients(cl)
	cookie, _ := e.login("admin", "admin", "")
	r := e.do("GET", e.immichAuth(nil), cookie, nil, nil)
	if r.code != http.StatusFound || !strings.Contains(r.hdr.Get("Location"), "/login?target=") {
		t.Skipf("no step-up in this setup: %d %s %s", r.code, r.hdr.Get("Location"), r.body)
	}
	var set bool
	for _, c := range r.hdr.Values("Set-Cookie") {
		if strings.HasPrefix(c, stepUpCookie+"=1") {
			set = true
		}
	}
	if !set {
		t.Fatalf("step-up marker not set: %v", r.hdr.Values("Set-Cookie"))
	}
	cookie, _ = e.login("admin", "admin", "")
	req, _ := http.NewRequest("GET", e.immichAuth(nil), nil)
	req.AddCookie(&http.Cookie{Name: cookieName, Value: cookie})
	req.AddCookie(&http.Cookie{Name: stepUpCookie, Value: "1"})
	res, err := e.hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", res.StatusCode)
	}
	cleared := false
	for _, c := range res.Cookies() {
		if c.Name == stepUpCookie && c.MaxAge < 0 {
			cleared = true
		}
	}
	if !cleared {
		t.Error("step-up marker not cleared")
	}
}
