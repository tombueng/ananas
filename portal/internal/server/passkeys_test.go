package server

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"nasportal/internal/config"
	"nasportal/internal/mock"
)

const (
	pkHost   = "nas.example.org:5001"
	pkOrigin = "https://nas.example.org:5001"
)

// pkAuth is a software authenticator (ES256) that builds the bytes a browser would hand over.
type pkAuth struct {
	t      *testing.T
	key    *ecdsa.PrivateKey
	credID []byte
	handle []byte
	count  uint32
	flags  byte
	origin string
}

func newPK(t *testing.T) *pkAuth {
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	id := make([]byte, 32)
	rand.Read(id)
	return &pkAuth{t: t, key: k, credID: id, flags: 0x01 | 0x04, origin: pkOrigin}
}

func pb64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }
func pun(s string) []byte  { b, _ := base64.RawURLEncoding.DecodeString(s); return b }

func ch(major byte, n int) []byte {
	switch {
	case n < 24:
		return []byte{major<<5 | byte(n)}
	case n < 256:
		return []byte{major<<5 | 24, byte(n)}
	}
	return []byte{major<<5 | 25, byte(n >> 8), byte(n)}
}
func cI(n int) []byte {
	if n >= 0 {
		return ch(0, n)
	}
	return ch(1, -1-n)
}
func cB(b []byte) []byte { return append(ch(2, len(b)), b...) }
func cT(s string) []byte { return append(ch(3, len(s)), s...) }
func cM(kv ...[]byte) []byte {
	out := ch(5, len(kv)/2)
	for _, b := range kv {
		out = append(out, b...)
	}
	return out
}

func (a *pkAuth) authData(attested bool) []byte {
	h := sha256.Sum256([]byte("nas.example.org"))
	fl := a.flags
	if attested {
		fl |= 0x40
	}
	out := append(h[:], fl)
	out = binary.BigEndian.AppendUint32(out, a.count)
	if attested {
		out = append(out, make([]byte, 16)...)
		out = binary.BigEndian.AppendUint16(out, uint16(len(a.credID)))
		out = append(out, a.credID...)
		x, y := a.key.X.FillBytes(make([]byte, 32)), a.key.Y.FillBytes(make([]byte, 32))
		out = append(out, cM(cI(1), cI(2), cI(3), cI(-7), cI(-1), cI(1), cI(-2), cB(x), cI(-3), cB(y))...)
	}
	return out
}

func (a *pkAuth) cd(typ, challenge string) []byte {
	b, _ := json.Marshal(map[string]any{"type": typ, "challenge": challenge, "origin": a.origin})
	return b
}

func (a *pkAuth) create(opts map[string]any, name string) string {
	a.handle = pun(opts["user"].(map[string]any)["id"].(string))
	att := cM(cT("fmt"), cT("none"), cT("attStmt"), cM(), cT("authData"), cB(a.authData(true)))
	b, _ := json.Marshal(map[string]any{"client_data_json": pb64(a.cd("webauthn.create", opts["challenge"].(string))),
		"attestation_object": pb64(att), "transports": []string{"internal"}, "name": name})
	return string(b)
}

// get answers a request; extra goes into the JSON body (ticket, remember …).
func (a *pkAuth) get(opts map[string]any, extra map[string]any) string {
	a.count++
	cd := a.cd("webauthn.get", opts["challenge"].(string))
	ad := a.authData(false)
	h := sha256.Sum256(cd)
	sh := sha256.Sum256(append(append([]byte(nil), ad...), h[:]...))
	sig, _ := ecdsa.SignASN1(rand.Reader, a.key, sh[:])
	m := map[string]any{"id": pb64(a.credID), "client_data_json": pb64(cd), "authenticator_data": pb64(ad), "signature": pb64(sig)}
	if a.handle != nil {
		m["user_handle"] = pb64(a.handle)
	}
	for k, v := range extra {
		m[k] = v
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func newPasskeyServer(t *testing.T) (string, *Server) {
	return newTestServerPK(t, func(c *config.Config) {
		c.Auth.Passkeys = true
		c.Auth.PasskeyRPID = "nas.example.org"
		c.Auth.PasskeyOrigins = []string{pkOrigin}
	})
}

func TestPasskeysOffByDefault(t *testing.T) {
	ts, _ := newTestServer(t)
	c := &client{t: t, base: ts.URL}
	if _, m := c.do("GET", "/api/meta", "", nil); m["passkeys"] != false || m["passkeys_enabled"] != false {
		t.Fatalf("meta: %v", m)
	}
	c.login("admin", "admin")
	h := map[string]string{csrfHeader: c.csrf, "Origin": ts.URL}
	if r, m := c.do("GET", "/api/account/passkeys", "", nil); r.StatusCode != 200 || m["enabled"] != false {
		t.Fatalf("list: %d %v", r.StatusCode, m)
	}
	if r, m := c.do("POST", "/api/account/passkeys/register/start", "{}", h); r.StatusCode != 404 || m["code"] != "passkeys_off" {
		t.Fatalf("register: %d %v", r.StatusCode, m)
	}
	c2 := &client{t: t, base: ts.URL}
	if r, m := c2.do("POST", "/api/login/passkey/start", "{}", nil); r.StatusCode != 404 || m["code"] != "passkeys_off" {
		t.Fatalf("login start: %d %v", r.StatusCode, m)
	}
	if r, _ := c2.do("POST", "/api/login/passkey/finish", "{}", nil); r.StatusCode != 404 {
		t.Fatalf("login finish: %d", r.StatusCode)
	}
	if r, m := c2.login("admin", "admin"); r.StatusCode != 200 || m["totp_required"] != nil || m["csrf"] == nil {
		t.Fatalf("login: %d %v", r.StatusCode, m)
	}
}

func TestPasskeyFlows(t *testing.T) {
	url, s := newPasskeyServer(t)
	hostH := map[string]string{"Host": pkHost}
	c := &client{t: t, base: url}
	if _, m := c.do("GET", "/api/meta", "", hostH); m["passkeys"] != true || m["passkey_rp"] != "nas.example.org" {
		t.Fatalf("meta here: %v", m)
	}
	if _, m := c.do("GET", "/api/meta", "", nil); m["passkeys"] != false || m["passkeys_enabled"] != true {
		t.Fatalf("meta elsewhere: %v", m)
	}
	c.login("admin", "admin")
	h := map[string]string{csrfHeader: c.csrf, "Origin": url}

	a := newPK(t)
	_, opts := c.do("POST", "/api/account/passkeys/register/start", "{}", h)
	if opts["attestation"] != "none" || opts["challenge"] == nil || opts["user"].(map[string]any)["name"] != "admin" {
		t.Fatalf("options: %v", opts)
	}
	bad := newPK(t)
	bad.origin = "https://evil.example"
	if r, m := c.do("POST", "/api/account/passkeys/register/finish", bad.create(opts, "x"), h); r.StatusCode != 400 || m["code"] != "bad_passkey" {
		t.Fatalf("wrong origin: %d %v", r.StatusCode, m)
	}
	_, opts = c.do("POST", "/api/account/passkeys/register/start", "{}", h)
	r, m := c.do("POST", "/api/account/passkeys/register/finish", a.create(opts, "Laptop"), h)
	if r.StatusCode != 200 || m["name"] != "Laptop" {
		t.Fatalf("register: %d %v", r.StatusCode, m)
	}
	if r, _ := c.do("POST", "/api/account/passkeys/register/finish", a.create(opts, "Laptop"), h); r.StatusCode == 200 {
		t.Fatal("registration replay accepted")
	}
	_, l := c.do("GET", "/api/account/passkeys", "", nil)
	list := l["passkeys"].([]any)
	if len(list) != 1 || l["enabled"] != true || l["password_required"] != nil {
		t.Fatalf("list: %v", l)
	}
	id := list[0].(map[string]any)["id"].(string)
	if r, _ := c.do("POST", "/api/account/passkeys/"+id+"/rename", `{"name":"Büro-PC"}`, h); r.StatusCode != 200 {
		t.Fatalf("rename: %d", r.StatusCode)
	}

	c2 := &client{t: t, base: url}
	r, m = c2.do("POST", "/api/login", `{"username":"admin","password":"admin"}`, hostH)
	ticket, _ := m["ticket"].(string)
	if r.StatusCode != 200 || m["totp_required"] != true || ticket == "" || c2.cookie != "" ||
		dump(m["methods"]) != `["passkey"]` {
		t.Fatalf("password step: %d %v", r.StatusCode, m)
	}
	if _, m := (&client{t: t, base: url}).do("POST", "/api/login", `{"username":"admin","password":"admin"}`, nil); m["ticket"] == nil ||
		dump(m["methods"]) != `[]` || m["passkey_rp"] != "nas.example.org" || m["csrf"] != nil {
		t.Fatalf("password step without passkey address: %v", m)
	}
	_, so := c2.do("POST", "/api/login/passkey/start", `{"ticket":"`+ticket+`"}`, hostH)
	if len(so["allowCredentials"].([]any)) != 1 {
		t.Fatalf("start with ticket: %v", so)
	}
	if r, m := c2.do("POST", "/api/login/passkey/finish", a.get(so, map[string]any{"ticket": "nope"}), hostH); r.StatusCode != 401 || m["code"] != "ticket_invalid" {
		t.Fatalf("bad ticket: %d %v", r.StatusCode, m)
	}
	a.flags = 0x01 // no user verification: fine as second factor
	r, m = c2.do("POST", "/api/login/passkey/finish", a.get(so, map[string]any{"ticket": ticket}), hostH)
	if r.StatusCode != 200 || m["factor"] != "passkey" || m["csrf"] == nil {
		t.Fatalf("second factor: %d %v", r.StatusCode, m)
	}
	tok := ""
	for _, ck := range r.Cookies() {
		if ck.Name == cookieName {
			tok = ck.Value
		}
	}
	if sess, ok := s.sessions.Get(tok, false); !ok || strings.Join(sess.AMR, ",") != "pwd,hwk,user,mfa" {
		t.Fatalf("session amr: %+v", sess)
	}
	if r, _ := c2.do("POST", "/api/login/passkey/finish", a.get(so, map[string]any{"ticket": ticket}), hostH); r.StatusCode != 401 {
		t.Fatalf("ticket reused: %d", r.StatusCode)
	}

	c3 := &client{t: t, base: url}
	_, so = c3.do("POST", "/api/login/passkey/start", `{}`, hostH)
	if len(so["allowCredentials"].([]any)) != 0 {
		t.Fatalf("discoverable start: %v", so)
	}
	a.flags = 0x01
	if r, m := c3.do("POST", "/api/login/passkey/finish", a.get(so, nil), hostH); r.StatusCode != 401 || m["code"] != "passkey_needs_uv" {
		t.Fatalf("passwordless without UV: %d %v", r.StatusCode, m)
	}
	s.ipLimit.Reset("ip:127.0.0.1") // successes no longer reset the IP counter (P1-2); the test made many failures
	_, so = c3.do("POST", "/api/login/passkey/start", `{"username":"admin"}`, hostH)
	a.flags = 0x05
	body := a.get(so, map[string]any{"remember": false})
	r, m = c3.do("POST", "/api/login/passkey/finish", body, hostH)
	if r.StatusCode != 200 || m["user"] != "admin" || m["factor"] != "passkey" {
		t.Fatalf("passwordless: %d %v", r.StatusCode, m)
	}
	for _, ck := range r.Cookies() {
		if ck.Name == cookieName {
			tok = ck.Value
		}
	}
	if sess, _ := s.sessions.Get(tok, false); strings.Join(sess.AMR, ",") != "hwk,user,mfa" || sess.SetupOnly {
		t.Fatalf("passwordless session: %+v", sess)
	}
	if r, m := c3.do("POST", "/api/login/passkey/finish", body, hostH); r.StatusCode != 401 || m["code"] != "bad_passkey" {
		t.Fatalf("replay: %d %v", r.StatusCode, m)
	}
	_, so = c3.do("POST", "/api/login/passkey/start", `{}`, hostH)
	a.origin = "https://evil.example"
	if r, m := c3.do("POST", "/api/login/passkey/finish", a.get(so, nil), hostH); r.StatusCode != 401 || m["code"] != "bad_passkey" {
		t.Fatalf("origin: %d %v", r.StatusCode, m)
	}
	a.origin = pkOrigin
	_, so = c3.do("POST", "/api/login/passkey/start", `{}`, hostH)
	a.count = 0
	if r, m := c3.do("POST", "/api/login/passkey/finish", a.get(so, nil), hostH); r.StatusCode != 401 || m["code"] != "bad_passkey" {
		t.Fatalf("counter: %d %v", r.StatusCode, m)
	}
	if r, _ := c3.do("POST", "/api/login/passkey/start", `{}`, map[string]string{"Origin": "https://evil.example"}); r.StatusCode != 403 {
		t.Fatalf("cross-site start: %d", r.StatusCode)
	}
	if _, m := c3.do("POST", "/api/login/passkey/start", `{"username":"nobody"}`, hostH); len(m["allowCredentials"].([]any)) != 1 {
		t.Fatalf("unknown name: %v", m)
	}

	_, au := c.do("GET", "/api/audit", "", nil)
	d := dump(au)
	if !strings.Contains(d, `"factor":"passkey"`) || !strings.Contains(d, `"action":"passkey.add"`) ||
		strings.Contains(d, "client_data") || strings.Contains(d, `"signature"`) {
		t.Fatalf("audit: %s", d)
	}

	if r, _ := c.do("POST", "/api/account/passkeys/"+id+"/remove", `{"password":"falsch"}`, h); r.StatusCode != 403 {
		t.Fatalf("wrong password: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/account/passkeys/"+id+"/remove", `{}`, h); r.StatusCode != 200 {
		t.Fatalf("remove: %d", r.StatusCode)
	}
	if _, l := c.do("GET", "/api/account/passkeys", "", nil); len(l["passkeys"].([]any)) != 0 {
		t.Fatalf("after remove: %v", l)
	}
	s.ipLimit.Reset("ip:127.0.0.1")
	if r, m := (&client{t: t, base: url}).login("admin", "admin"); r.StatusCode != 200 || m["csrf"] == nil {
		t.Fatalf("password only: %d %v", r.StatusCode, m)
	}
}

func TestPasskeyFailuresAreLimited(t *testing.T) {
	url, _ := newPasskeyServer(t)
	c := &client{t: t, base: url}
	var last int
	for i := 0; i < 6; i++ {
		r, _ := c.do("POST", "/api/login/passkey/finish",
			`{"id":"AAAA","client_data_json":"AAAA","authenticator_data":"AAAA","signature":"AAAA"}`, map[string]string{"Host": pkHost})
		last = r.StatusCode
	}
	if last != 429 {
		t.Fatalf("after many failures: %d", last)
	}
}

func newTestServerPK(t *testing.T, mutate func(*config.Config)) (string, *Server) {
	t.Helper()
	cfg, err := config.Parse(config.Example())
	if err != nil {
		t.Fatal(err)
	}
	cfg.Auth.MaxFailures = 3
	mutate(&cfg)
	s := New(cfg, mock.New(cfg), fstest.MapFS{"index.html": {Data: []byte("x")}}, Options{Version: "test"})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	s.Run(ctx)
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return ts.URL, s
}

// A stolen session must not add a passkey (a way in without the password) or remove one.
func TestPasskeyNeedsPasswordWhenLoginIsOld(t *testing.T) {
	url, s := newPasskeyServer(t)
	s.sessions.SetClock(func() time.Time { return time.Now().Add(-10 * time.Minute) })
	c := &client{t: t, base: url}
	c.login("admin", "admin")
	h := map[string]string{csrfHeader: c.csrf, "Origin": url}
	if _, l := c.do("GET", "/api/account/passkeys", "", nil); l["password_required"] != true {
		t.Fatalf("list: %v", l)
	}
	if r, m := c.do("POST", "/api/account/passkeys/register/start", "{}", h); r.StatusCode != 403 || m["code"] != "password_required" {
		t.Fatalf("no password: %d %v", r.StatusCode, m)
	}
	if r, _ := c.do("POST", "/api/account/passkeys/register/start", `{"password":"falsch"}`, h); r.StatusCode != 403 {
		t.Fatalf("wrong password: %d", r.StatusCode)
	}
	r, opts := c.do("POST", "/api/account/passkeys/register/start", `{"password":"admin"}`, h)
	if r.StatusCode != 200 || opts["challenge"] == nil {
		t.Fatalf("with password: %d %v", r.StatusCode, opts)
	}
	a := newPK(t)
	if r, m := c.do("POST", "/api/account/passkeys/register/finish", a.create(opts, "Laptop"), h); r.StatusCode != 200 {
		t.Fatalf("finish: %d %v", r.StatusCode, m)
	}
	_, l := c.do("GET", "/api/account/passkeys", "", nil)
	id := l["passkeys"].([]any)[0].(map[string]any)["id"].(string)
	if r, m := c.do("POST", "/api/account/passkeys/"+id+"/remove", `{}`, h); r.StatusCode != 403 || m["code"] != "password_required" {
		t.Fatalf("remove without password: %d %v", r.StatusCode, m)
	}
	if r, _ := c.do("POST", "/api/account/passkeys/"+id+"/remove", `{"password":"admin"}`, h); r.StatusCode != 200 {
		t.Fatalf("remove with password: %d", r.StatusCode)
	}
}
