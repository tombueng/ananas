package priv

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"nasportal/internal/auth"
	"nasportal/internal/config"
	"nasportal/internal/model"
	"nasportal/internal/webauthn"
)

// a tiny ES256 software authenticator
type tkey struct {
	k      *ecdsa.PrivateKey
	id     []byte
	handle []byte
	count  uint32
}

func tb(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }
func tu(s string) []byte { b, _ := base64.RawURLEncoding.DecodeString(s); return b }
func thead(major byte, n int) []byte {
	if n < 24 {
		return []byte{major<<5 | byte(n)}
	}
	if n < 256 {
		return []byte{major<<5 | 24, byte(n)}
	}
	return []byte{major<<5 | 25, byte(n >> 8), byte(n)}
}
func tint(n int) []byte {
	if n >= 0 {
		return thead(0, n)
	}
	return thead(1, -1-n)
}
func tbytes(b []byte) []byte { return append(thead(2, len(b)), b...) }
func ttext(s string) []byte  { return append(thead(3, len(s)), s...) }

func (a *tkey) authData(attested bool) []byte {
	h := sha256.Sum256([]byte("nas.example.org"))
	fl := byte(0x05)
	if attested {
		fl |= 0x40
	}
	out := binary.BigEndian.AppendUint32(append(h[:], fl), a.count)
	if attested {
		out = append(out, make([]byte, 16)...)
		out = binary.BigEndian.AppendUint16(out, uint16(len(a.id)))
		out = append(out, a.id...)
		x, y := a.k.X.FillBytes(make([]byte, 32)), a.k.Y.FillBytes(make([]byte, 32))
		out = append(out, thead(5, 5)...)
		for _, p := range [][]byte{tint(1), tint(2), tint(3), tint(-7), tint(-1), tint(1), tint(-2), tbytes(x), tint(-3), tbytes(y)} {
			out = append(out, p...)
		}
	}
	return out
}

func (a *tkey) clientData(typ, ch string) []byte {
	b, _ := json.Marshal(map[string]any{"type": typ, "challenge": ch, "origin": "https://nas.example.org:5001"})
	return b
}

func TestPasskeysThroughHelper(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Defaults()
	cfg.Admin.JobsDir = filepath.Join(dir, "jobs")
	cfg.Auth.TOTPDir = filepath.Join(dir, "totp")
	h, _ := auth.HashSHA512("richtig-geheim", "abcdefgh")
	files := auth.MapFiles{
		"shadow": []byte("alice:" + h + ":20400:0:99999:7:::\n"),
		"passwd": []byte("alice:x:1026:100::/home/alice:/bin/bash\n"),
		"group":  []byte("users:x:100:\nadministrators:x:101:alice\n"),
	}
	ctx := WithActor(context.Background(), model.Actor{User: "alice", IP: "192.168.1.30"})

	// off by default: nothing changes, nothing is possible
	d := NewDirect(cfg)
	d.files = files
	c, _, _ := startHelper04(t, d)
	if l, err := c.PasskeyList(ctx, "alice"); err != nil || l.Enabled || len(l.Passkeys) != 0 {
		t.Fatalf("list off: %+v %v", l, err)
	}
	if _, err := c.PasskeyRegStart(ctx, "alice", ""); model.KindOf(err) != model.KindUnavailable {
		t.Fatalf("register while off: %v", err)
	}
	if _, err := c.PasskeyLoginStart(ctx, ""); model.KindOf(err) != model.KindUnavailable {
		t.Fatalf("login while off: %v", err)
	}

	cfg.Auth.Passkeys = true
	cfg.Auth.PasskeyRPID = "nas.example.org"
	cfg.Auth.PasskeyOrigins = []string{"https://nas.example.org:5001"}
	d = NewDirect(cfg)
	d.files = files
	c, log, path := startHelper04(t, d)
	if _, err := c.PasskeyRegStart(ctx, "nobody", ""); model.KindOf(err) != model.KindNotFound {
		t.Fatalf("unknown user: %v", err)
	}
	opts, err := c.PasskeyRegStart(ctx, "alice", "")
	if err != nil || opts.RP.ID != "nas.example.org" {
		t.Fatalf("start: %+v %v", opts, err)
	}
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	id := make([]byte, 32)
	rand.Read(id)
	a := &tkey{k: k, id: id, handle: tu(opts.User.ID)}
	att := append(thead(5, 3), ttext("fmt")...)
	att = append(att, ttext("none")...)
	att = append(att, ttext("attStmt")...)
	att = append(att, thead(5, 0)...)
	att = append(att, ttext("authData")...)
	att = append(att, tbytes(a.authData(true))...)
	reg := webauthn.RegistrationResponse{ClientDataJSON: tb(a.clientData("webauthn.create", opts.Challenge)),
		AttestationObject: tb(att), Name: "Laptop"}
	p, err := c.PasskeyRegFinish(ctx, "alice", reg)
	if err != nil || p.Name != "Laptop" {
		t.Fatalf("finish: %+v %v", p, err)
	}
	fi, err := os.Stat(filepath.Join(cfg.Auth.TOTPDir, "passkeys", "alice.json"))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("record: %v %v", fi, err)
	}
	if di, _ := os.Stat(filepath.Join(cfg.Auth.TOTPDir, "passkeys")); di.Mode().Perm() != 0o700 {
		t.Fatalf("folder mode %v", di.Mode())
	}
	acc, err := c.Authenticate(ctx, "alice", "richtig-geheim")
	if err != nil || !acc.Passkeys || acc.TOTP {
		t.Fatalf("auth: %+v %v", acc, err)
	}

	// login
	ro, err := c.PasskeyLoginStart(ctx, "alice")
	if err != nil || len(ro.AllowCredentials) != 1 {
		t.Fatalf("login start: %+v %v", ro, err)
	}
	a.count++
	cd := a.clientData("webauthn.get", ro.Challenge)
	ad := a.authData(false)
	ch := sha256.Sum256(cd)
	sh := sha256.Sum256(append(append([]byte(nil), ad...), ch[:]...))
	sig, _ := ecdsa.SignASN1(rand.Reader, k, sh[:])
	as := webauthn.AssertionResponse{ID: tb(id), ClientDataJSON: tb(cd), AuthenticatorData: tb(ad), Signature: tb(sig), UserHandle: tb(a.handle)}
	res, err := c.PasskeyLoginFinish(ctx, "", as)
	if err != nil || res.User != "alice" || !res.UV {
		t.Fatalf("login: %+v %v", res, err)
	}
	if _, err := c.PasskeyLoginFinish(ctx, "", as); model.KindOf(err) != model.KindDenied {
		t.Fatalf("replay: %v", err)
	}

	// delete: password checked when given
	if err := c.PasskeyDelete(ctx, "alice", p.ID, "falsch"); model.KindOf(err) != model.KindDenied {
		t.Fatalf("wrong password: %v", err)
	}
	if err := c.PasskeyDelete(ctx, "alice", p.ID, "richtig-geheim"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(cfg.Auth.TOTPDir, "passkeys", "alice.json")); !os.IsNotExist(err) {
		t.Fatal("record left behind")
	}

	entries, _ := log.Tail(30)
	var acts []string
	for _, e := range entries {
		acts = append(acts, e.Action+":"+e.Result)
	}
	// start operations and the list are not audited
	want := "passkey.add:ok,login.password:ok,login:ok,login:error,passkey.remove:error,passkey.remove:ok"
	if strings.Contains(strings.Join(acts, ","), "passkey.add:error") || !strings.Contains(strings.Join(acts, ","), "passkey.add:ok") {
		t.Fatalf("audit: %v (want like %s)", acts, want)
	}
	raw, _ := os.ReadFile(path)
	for _, leak := range []string{"richtig-geheim", tb(att), tb(sig), tb(cd), "client_data"} {
		if strings.Contains(string(raw), leak) {
			t.Fatalf("audit leaks %q", leak)
		}
	}
}
