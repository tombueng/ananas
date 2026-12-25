package webauthn

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nasportal/internal/model"
)

const (
	testRP     = "nas.example.org"
	testOrigin = "https://nas.example.org:5001"
)

// ---- a software authenticator ----

func cborHead(major byte, n int) []byte {
	switch {
	case n < 24:
		return []byte{major<<5 | byte(n)}
	case n < 256:
		return []byte{major<<5 | 24, byte(n)}
	default:
		return []byte{major<<5 | 25, byte(n >> 8), byte(n)}
	}
}
func cInt(n int) []byte {
	if n >= 0 {
		return cborHead(0, n)
	}
	return cborHead(1, -1-n)
}
func cBytes(b []byte) []byte { return append(cborHead(2, len(b)), b...) }
func cText(s string) []byte  { return append(cborHead(3, len(s)), s...) }
func cMap(kv ...[]byte) []byte {
	out := cborHead(5, len(kv)/2)
	for _, b := range kv {
		out = append(out, b...)
	}
	return out
}

type softAuth struct {
	t       *testing.T
	alg     int
	ec      *ecdsa.PrivateKey
	ed      ed25519.PrivateKey
	rsa     *rsa.PrivateKey
	credID  []byte
	count   uint32
	rp      string
	origin  string
	handle  []byte
	flags   byte // flags of the next response (UP always)
	fmtName string
}

func newSoft(t *testing.T, alg int) *softAuth {
	a := &softAuth{t: t, alg: alg, rp: testRP, origin: testOrigin, flags: flagUP | flagUV, fmtName: "none"}
	a.credID = make([]byte, 32)
	rand.Read(a.credID)
	var err error
	switch alg {
	case AlgES256:
		a.ec, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	case AlgEdDSA:
		_, a.ed, err = ed25519.GenerateKey(rand.Reader)
	case AlgRS256:
		a.rsa, err = rsa.GenerateKey(rand.Reader, 2048)
	}
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func (a *softAuth) coseKey() []byte {
	switch a.alg {
	case AlgES256:
		x, y := a.ec.X.FillBytes(make([]byte, 32)), a.ec.Y.FillBytes(make([]byte, 32))
		return cMap(cInt(1), cInt(2), cInt(3), cInt(-7), cInt(-1), cInt(1), cInt(-2), cBytes(x), cInt(-3), cBytes(y))
	case AlgEdDSA:
		return cMap(cInt(1), cInt(1), cInt(3), cInt(-8), cInt(-1), cInt(6), cInt(-2), cBytes(a.ed.Public().(ed25519.PublicKey)))
	}
	e := []byte{1, 0, 1}
	return cMap(cInt(1), cInt(3), cInt(3), cInt(-257), cInt(-1), cBytes(a.rsa.N.Bytes()), cInt(-2), cBytes(e))
}

func (a *softAuth) sign(msg []byte) []byte {
	var sig []byte
	var err error
	h := sha256.Sum256(msg)
	switch a.alg {
	case AlgES256:
		sig, err = ecdsa.SignASN1(rand.Reader, a.ec, h[:])
	case AlgEdDSA:
		sig = ed25519.Sign(a.ed, msg)
	case AlgRS256:
		sig, err = rsa.SignPKCS1v15(nil, a.rsa, 5, h[:]) // crypto.SHA256 == 5
	}
	if err != nil {
		a.t.Fatal(err)
	}
	return sig
}

func (a *softAuth) clientData(typ, challenge string) []byte {
	b, _ := json.Marshal(map[string]any{"type": typ, "challenge": challenge, "origin": a.origin, "crossOrigin": false})
	return b
}

func (a *softAuth) authData(attested bool) []byte {
	h := sha256.Sum256([]byte(a.rp))
	flags := a.flags
	if attested {
		flags |= flagAT
	}
	out := append(h[:], flags)
	out = binary.BigEndian.AppendUint32(out, a.count)
	if attested {
		out = append(out, make([]byte, 16)...) // AAGUID
		out = binary.BigEndian.AppendUint16(out, uint16(len(a.credID)))
		out = append(out, a.credID...)
		out = append(out, a.coseKey()...)
	}
	return out
}

func (a *softAuth) create(o CreationOptions) RegistrationResponse {
	cd := a.clientData("webauthn.create", o.Challenge)
	att := cMap(cText("fmt"), cText(a.fmtName), cText("attStmt"), cMap(), cText("authData"), cBytes(a.authData(true)))
	return RegistrationResponse{ClientDataJSON: b64(cd), AttestationObject: b64(att), Transports: []string{"usb", "bogus"}}
}

func (a *softAuth) get(o RequestOptions) AssertionResponse {
	a.count++
	cd := a.clientData("webauthn.get", o.Challenge)
	ad := a.authData(false)
	h := sha256.Sum256(cd)
	r := AssertionResponse{ID: b64(a.credID), ClientDataJSON: b64(cd), AuthenticatorData: b64(ad),
		Signature: b64(a.sign(append(append([]byte(nil), ad...), h[:]...)))}
	if a.handle != nil {
		r.UserHandle = b64(a.handle)
	}
	return r
}

func newSvc(t *testing.T, uv string) *Service {
	dir := t.TempDir()
	return New(Config{RPID: testRP, RPName: "NAS", Origins: []string{testOrigin}, UV: uv}, &Store{Dir: filepath.Join(dir, "passkeys")})
}

func register(t *testing.T, s *Service, a *softAuth, user string) Credential {
	t.Helper()
	o, err := s.BeginRegistration(user, "")
	if err != nil {
		t.Fatal(err)
	}
	a.handle = mustB64(o.User.ID)
	c, err := s.FinishRegistration(user, a.create(o))
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	return c
}

func wantDenied(t *testing.T, err error, what string) {
	t.Helper()
	if err == nil || model.KindOf(err) != model.KindDenied {
		t.Fatalf("%s: want denied, got %v", what, err)
	}
}

// ---- tests ----

func TestRegisterAndLoginAllAlgorithms(t *testing.T) {
	for _, alg := range []int{AlgES256, AlgEdDSA, AlgRS256} {
		s := newSvc(t, "preferred")
		a := newSoft(t, alg)
		c := register(t, s, a, "alice")
		if c.Alg != alg || c.Name != "Passkey 1" || len(c.Transports) != 1 || !c.UV {
			t.Fatalf("alg %d: %+v", alg, c)
		}
		o, err := s.BeginLogin("alice")
		if err != nil || len(o.AllowCredentials) != 1 || o.AllowCredentials[0].ID != c.ID {
			t.Fatalf("login options: %+v %v", o, err)
		}
		res, err := s.FinishLogin("", a.get(o))
		if err != nil || res.User != "alice" || !res.UV {
			t.Fatalf("alg %d login: %+v %v", alg, res, err)
		}
	}
}

func TestDiscoverableLogin(t *testing.T) {
	s := newSvc(t, "preferred")
	a := newSoft(t, AlgES256)
	register(t, s, a, "alice")
	o, _ := s.BeginLogin("")
	if len(o.AllowCredentials) != 0 {
		t.Fatal("discoverable login must not list credentials")
	}
	res, err := s.FinishLogin("", a.get(o))
	if err != nil || res.User != "alice" {
		t.Fatalf("%+v %v", res, err)
	}
	// wrong user handle
	o, _ = s.BeginLogin("")
	r := a.get(o)
	r.UserHandle = b64([]byte("someone else"))
	_, err = s.FinishLogin("", r)
	wantDenied(t, err, "user handle")
}

func TestRegistrationRejections(t *testing.T) {
	s := newSvc(t, "preferred")
	cases := map[string]func(a *softAuth, o *CreationOptions){
		"wrong challenge": func(a *softAuth, o *CreationOptions) { o.Challenge = b64([]byte("not the one")) },
		"wrong origin":    func(a *softAuth, o *CreationOptions) { a.origin = "https://evil.example" },
		"wrong rp":        func(a *softAuth, o *CreationOptions) { a.rp = "evil.example" },
		"no presence":     func(a *softAuth, o *CreationOptions) { a.flags = flagUV },
		"fmt packed":      func(a *softAuth, o *CreationOptions) { a.fmtName = "packed" },
		"bs without be":   func(a *softAuth, o *CreationOptions) { a.flags = flagUP | flagBS },
	}
	for name, mut := range cases {
		a := newSoft(t, AlgES256)
		o, _ := s.BeginRegistration("alice", "")
		mut(a, &o)
		_, err := s.FinishRegistration("alice", a.create(o))
		wantDenied(t, err, name)
	}
	if n := s.Store.Count("alice"); n != 0 {
		t.Fatalf("%d credentials stored after rejections", n)
	}
}

func TestChallengeSingleUseAndExpiry(t *testing.T) {
	s := newSvc(t, "preferred")
	a := newSoft(t, AlgES256)
	o, _ := s.BeginRegistration("alice", "")
	r := a.create(o)
	if _, err := s.FinishRegistration("alice", r); err != nil {
		t.Fatal(err)
	}
	_, err := s.FinishRegistration("alice", r) // replay
	wantDenied(t, err, "registration replay")

	// challenge for another user
	o, _ = s.BeginRegistration("anna", "")
	_, err = s.FinishRegistration("alice", newSoft(t, AlgES256).create(o))
	wantDenied(t, err, "registration for other user")

	// expiry
	now := time.Now()
	s.Now = func() time.Time { return now }
	lo, _ := s.BeginLogin("alice")
	s.Now = func() time.Time { return now.Add(4 * time.Minute) }
	_, err = s.FinishLogin("", a.get(lo))
	wantDenied(t, err, "expired challenge")
}

func TestLoginReplayAndWrongSignature(t *testing.T) {
	s := newSvc(t, "preferred")
	a := newSoft(t, AlgES256)
	register(t, s, a, "alice")
	o, _ := s.BeginLogin("alice")
	r := a.get(o)
	if _, err := s.FinishLogin("", r); err != nil {
		t.Fatal(err)
	}
	_, err := s.FinishLogin("", r) // the same answer again
	wantDenied(t, err, "assertion replay")

	// signature of another key
	o, _ = s.BeginLogin("alice")
	b := newSoft(t, AlgES256)
	b.credID, b.count = a.credID, a.count
	_, err = s.FinishLogin("", b.get(o))
	wantDenied(t, err, "foreign key")

	// failed attempt burned the challenge
	_, err = s.FinishLogin("", a.get(o))
	wantDenied(t, err, "burned challenge")
}

func TestLoginWrongOriginChallengeAndUser(t *testing.T) {
	s := newSvc(t, "preferred")
	a := newSoft(t, AlgES256)
	register(t, s, a, "alice")
	o, _ := s.BeginLogin("alice")
	a.origin = "https://evil.example"
	_, err := s.FinishLogin("", a.get(o))
	wantDenied(t, err, "origin")
	a.origin = testOrigin

	o, _ = s.BeginLogin("alice")
	r := a.get(o)
	cd, _ := unb64(r.ClientDataJSON)
	r.ClientDataJSON = b64([]byte(strings.Replace(string(cd), o.Challenge, b64([]byte("other challenge xxxxxxxxxxxxxxxxxx")), 1)))
	_, err = s.FinishLogin("", r)
	wantDenied(t, err, "challenge")

	// second factor of another user than the ceremony was started for
	o, _ = s.BeginLogin("alice")
	_, err = s.FinishLogin("anna", a.get(o))
	wantDenied(t, err, "expected user")
	// ceremony for anna, passkey of alice
	o, _ = s.BeginLogin("anna")
	_, err = s.FinishLogin("", a.get(o))
	wantDenied(t, err, "other user's passkey")
	// ok with the right expectation
	o, _ = s.BeginLogin("alice")
	if _, err := s.FinishLogin("alice", a.get(o)); err != nil {
		t.Fatal(err)
	}
}

func TestCounter(t *testing.T) {
	s := newSvc(t, "preferred")
	a := newSoft(t, AlgES256)
	register(t, s, a, "alice")
	for i := 0; i < 3; i++ {
		o, _ := s.BeginLogin("alice")
		if _, err := s.FinishLogin("", a.get(o)); err != nil {
			t.Fatal(err)
		}
	}
	a.count = 1 // the clone is behind
	o, _ := s.BeginLogin("alice")
	_, err := s.FinishLogin("", a.get(o))
	wantDenied(t, err, "counter rollback")
	if err == nil || !strings.Contains(err.Error(), "counter") {
		t.Fatalf("reason: %v", err)
	}
	// an authenticator without counter (always 0) is fine
	s2 := newSvc(t, "preferred")
	b := newSoft(t, AlgES256)
	register(t, s2, b, "alice")
	for i := 0; i < 2; i++ {
		o, _ := s2.BeginLogin("alice")
		r := b.get(o)
		b.count = 0
		// rebuild with count 0: sign again
		cd, _ := unb64(r.ClientDataJSON)
		ad := b.authData(false)
		h := sha256.Sum256(cd)
		r.AuthenticatorData = b64(ad)
		r.Signature = b64(b.sign(append(append([]byte(nil), ad...), h[:]...)))
		if _, err := s2.FinishLogin("", r); err != nil {
			t.Fatalf("zero counter run %d: %v", i, err)
		}
	}
}

func TestUserVerificationRequired(t *testing.T) {
	s := newSvc(t, "required")
	a := newSoft(t, AlgES256)
	a.flags = flagUP
	o, _ := s.BeginRegistration("alice", "")
	_, err := s.FinishRegistration("alice", a.create(o))
	wantDenied(t, err, "registration without UV")
	a.flags = flagUP | flagUV
	register(t, s, a, "alice")
	a.flags = flagUP
	lo, _ := s.BeginLogin("alice")
	if lo.UserVerification != "required" {
		t.Fatal("options must ask for UV")
	}
	_, err = s.FinishLogin("", a.get(lo))
	wantDenied(t, err, "login without UV")
	// preferred: UV is reported, not demanded
	s2 := newSvc(t, "preferred")
	b := newSoft(t, AlgES256)
	b.flags = flagUP
	register(t, s2, b, "alice")
	lo, _ = s2.BeginLogin("alice")
	res, err := s2.FinishLogin("", b.get(lo))
	if err != nil || res.UV {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestDuplicateAndLimits(t *testing.T) {
	s := newSvc(t, "preferred")
	a := newSoft(t, AlgES256)
	register(t, s, a, "alice")
	// same credential for another user is refused
	o, _ := s.BeginRegistration("anna", "")
	_, err := s.FinishRegistration("anna", a.create(o))
	if model.KindOf(err) != model.KindConflict {
		t.Fatalf("duplicate: %v", err)
	}
	// existing credentials are excluded in the options
	o, _ = s.BeginRegistration("alice", "")
	if len(o.ExcludeCredentials) != 1 || o.Attestation != "none" || o.User.Name != "alice" || o.User.ID == "alice" {
		t.Fatalf("%+v", o)
	}
	for i := 1; i < MaxPasskeys; i++ {
		register(t, s, newSoft(t, AlgES256), "alice")
	}
	if _, err := s.BeginRegistration("alice", ""); model.KindOf(err) != model.KindConflict {
		t.Fatalf("limit: %v", err)
	}
}

func TestUnknownUserLooksLikeKnown(t *testing.T) {
	s := newSvc(t, "preferred")
	a, _ := s.BeginLogin("nobody")
	b, _ := s.BeginLogin("nobody")
	if len(a.AllowCredentials) != 1 || a.AllowCredentials[0].ID != b.AllowCredentials[0].ID {
		t.Fatal("the invented credential must be stable")
	}
	c, _ := s.BeginLogin("other")
	if c.AllowCredentials[0].ID == a.AllowCredentials[0].ID {
		t.Fatal("different names need different credentials")
	}
	if _, err := s.BeginLogin("../etc"); err == nil {
		t.Fatal("bad user name accepted")
	}
}

func TestStoreFilesAndRename(t *testing.T) {
	s := newSvc(t, "preferred")
	a := newSoft(t, AlgES256)
	c := register(t, s, a, "alice")
	p := filepath.Join(s.Store.Dir, "alice.json")
	st, err := os.Stat(p)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("file: %v %v", st, err)
	}
	if d, _ := os.Stat(s.Store.Dir); d.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode %v", d.Mode())
	}
	if err := s.Store.Rename("alice", c.ID, "  Laptop\n"); err != nil {
		t.Fatal(err)
	}
	l, _ := s.Store.List("alice")
	if l[0].Name != "Laptop" {
		t.Fatalf("%+v", l)
	}
	if err := s.Store.Rename("alice", c.ID, ""); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("empty name: %v", err)
	}
	if err := s.Store.Delete("alice", "nope"); model.KindOf(err) != model.KindNotFound {
		t.Fatalf("delete unknown: %v", err)
	}
	if err := s.Store.Delete("alice", c.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatal("the file must go with the last passkey")
	}
	// the handle is stable while a record exists
	h1 := register(t, s, newSoft(t, AlgES256), "alice")
	_ = h1
	h := s.Store.Handle("alice")
	register(t, s, newSoft(t, AlgES256), "alice")
	if s.Store.Handle("alice") != h || h == "" {
		t.Fatal("handle changed")
	}
}

func TestLocalhostOrigin(t *testing.T) {
	c := Config{AllowLocalhost: true}
	for o, want := range map[string]bool{"https://localhost:5001": true, "http://localhost:5000": true, "http://localhost": true,
		"https://localhost.evil.com": false, "http://localhost:5000/x": false, "ftp://localhost": false, "https://sub.localhost": false} {
		if c.originOK(o) != want {
			t.Errorf("%s: want %v", o, want)
		}
	}
	if (Config{Origins: []string{testOrigin}}).originOK("http://localhost:5000") {
		t.Fatal("localhost only on request")
	}
}

func TestCBORHostile(t *testing.T) {
	bad := [][]byte{
		{}, {0x1f}, {0xbf}, {0x5f}, {0x81}, {0xa1, 0x01},
		{0x59, 0xff, 0xff},             // byte string longer than the input
		{0xc0, 0x00},                   // tag
		{0xfb, 0, 0, 0, 0, 0, 0, 0, 0}, // float
		{0xa2, 0x01, 0x00, 0x01, 0x00}, // duplicate keys
		{0xa1, 0x41, 0x00, 0x00},       // byte string key
	}
	for _, b := range bad {
		if _, _, err := cborDecode(b); err == nil {
			t.Errorf("accepted %x", b)
		}
	}
	deep := strings.Repeat("\x81", 20) + "\x00"
	if _, _, err := cborDecode([]byte(deep)); err == nil {
		t.Error("deep nesting accepted")
	}
	// keys that are not on the curve, wrong sizes
	x := make([]byte, 32)
	k := cMap(cInt(1), cInt(2), cInt(3), cInt(-7), cInt(-1), cInt(1), cInt(-2), cBytes(x), cInt(-3), cBytes(x))
	if _, err := parseCOSEKey(k); err == nil {
		t.Error("point off the curve accepted")
	}
	if _, err := parseCOSEKey(cMap(cInt(1), cInt(2), cInt(3), cInt(-36))); err == nil {
		t.Error("unsupported algorithm accepted")
	}
}

func FuzzAttestation(f *testing.F) {
	f.Add([]byte{0xa3, 0x63, 'f', 'm', 't', 0x64, 'n', 'o', 'n', 'e'})
	f.Fuzz(func(t *testing.T, b []byte) {
		cborDecode(b)
		parseCOSEKeyPrefix(b)
	})
}
