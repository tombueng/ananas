package webpush

import (
	"context"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// browser plays the receiving side: a P-256 key and an auth secret.
type browser struct {
	priv *ecdh.PrivateKey
	auth []byte
}

func newBrowser(t *testing.T) browser {
	t.Helper()
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	a := make([]byte, 16)
	rand.Read(a)
	return browser{k, a}
}

func (b browser) sub(endpoint string) Subscription {
	return Subscription{Endpoint: endpoint, P256dh: b64.EncodeToString(b.priv.PublicKey().Bytes()), Auth: b64.EncodeToString(b.auth)}
}

// pushService is a fake push service: it checks VAPID and decrypts like the browser.
type pushService struct {
	t     *testing.T
	srv   *httptest.Server
	mu    sync.Mutex
	got   map[string][][]byte // path -> decrypted messages
	heads map[string]http.Header
	code  map[string]int // path -> status to answer
	brw   map[string]browser
}

func newPushService(t *testing.T) *pushService {
	p := &pushService{t: t, got: map[string][][]byte{}, heads: map[string]http.Header{}, code: map[string]int{}, brw: map[string]browser{}}
	p.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		defer p.mu.Unlock()
		if c := p.code[r.URL.Path]; c != 0 {
			w.WriteHeader(c)
			return
		}
		if r.Method != "POST" || r.Header.Get("Content-Encoding") != "aes128gcm" || r.Header.Get("TTL") == "" {
			w.WriteHeader(400)
			return
		}
		ep := "https://" + r.Host + r.URL.Path
		if _, err := VerifyVAPID(r.Header.Get("Authorization"), ep, time.Now()); err != nil {
			p.t.Errorf("vapid: %v", err)
			w.WriteHeader(403)
			return
		}
		body, _ := io.ReadAll(r.Body)
		b := p.brw[r.URL.Path]
		msg, err := Decrypt(body, b.priv, b.auth)
		if err != nil {
			p.t.Errorf("decrypt: %v", err)
			w.WriteHeader(400)
			return
		}
		p.got[r.URL.Path] = append(p.got[r.URL.Path], msg)
		p.heads[r.URL.Path] = r.Header.Clone()
		w.WriteHeader(201)
	}))
	t.Cleanup(p.srv.Close)
	return p
}

func (p *pushService) device(path string) (Subscription, browser) {
	b := newBrowser(p.t)
	p.brw[path] = b
	return b.sub(p.srv.URL + path), b
}

func testKey(t *testing.T) *ecdsa.PrivateKey {
	k, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestKeyRoundTrip(t *testing.T) {
	k := testKey(t)
	pemb, err := EncodeKey(k)
	if err != nil {
		t.Fatal(err)
	}
	k2, err := ParseKey(pemb)
	if err != nil || !k.Equal(k2) {
		t.Fatalf("%v", err)
	}
	if pub := PublicKey(k); len(pub) != 87 { // 65 bytes base64url
		t.Fatalf("public key %q", pub)
	}
	if _, err := ParseKey([]byte("nope")); err == nil {
		t.Fatal("garbage accepted")
	}
}

func TestVAPID(t *testing.T) {
	k := testKey(t)
	now := time.Now()
	ep := "https://push.example.net/wpush/v2/abc"
	h, err := VAPIDHeader(k, "mailto:admin@example.org", ep, now)
	if err != nil {
		t.Fatal(err)
	}
	c, err := VerifyVAPID(h, ep, now)
	if err != nil || c["aud"] != "https://push.example.net" || c["sub"] != "mailto:admin@example.org" {
		t.Fatalf("%v %v", c, err)
	}
	if !strings.HasSuffix(h, "k="+PublicKey(k)) {
		t.Fatal("public key missing in the header")
	}
	if _, err := VerifyVAPID(h, "https://other.example.net/x", now); err == nil {
		t.Error("audience not checked")
	}
	if _, err := VerifyVAPID(h, ep, now.Add(13*time.Hour)); err == nil {
		t.Error("expiry not checked")
	}
	// tampered claims
	parts := strings.Split(strings.TrimPrefix(h, "vapid t="), ".")
	parts[1] = b64.EncodeToString([]byte(`{"aud":"https://push.example.net","exp":9999999999,"sub":"x"}`))
	bad := "vapid t=" + strings.Join(parts, ".")
	if _, err := VerifyVAPID(bad, ep, now); err == nil {
		t.Error("tampered token accepted")
	}
}

func TestEncryptErrors(t *testing.T) {
	b := newBrowser(t)
	sub := b.sub("https://x.example.net/a")
	if _, err := Encrypt(sub, nil, rand.Reader); err == nil {
		t.Error("empty payload")
	}
	if _, err := Encrypt(sub, make([]byte, MaxPayload+1), rand.Reader); err == nil {
		t.Error("too large")
	}
	for name, s := range map[string]Subscription{
		"p256dh": {Endpoint: sub.Endpoint, P256dh: "AAAA", Auth: sub.Auth},
		"auth":   {Endpoint: sub.Endpoint, P256dh: sub.P256dh, Auth: "AAAA"},
		"b64":    {Endpoint: sub.Endpoint, P256dh: "!!", Auth: sub.Auth},
	} {
		if _, err := Encrypt(s, []byte("x"), rand.Reader); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	// largest allowed message round-trips
	big := []byte(strings.Repeat("a", MaxPayload))
	body, err := Encrypt(sub, big, rand.Reader)
	if err != nil || len(body) > 4096 {
		t.Fatalf("%d %v", len(body), err)
	}
	if got, err := Decrypt(body, b.priv, b.auth); err != nil || string(got) != string(big) {
		t.Fatalf("%v", err)
	}
	// a flipped bit is detected
	body[len(body)-3] ^= 1
	if _, err := Decrypt(body, b.priv, b.auth); err == nil {
		t.Error("tampering not detected")
	}
}

func TestSend(t *testing.T) {
	p := newPushService(t)
	sub, _ := p.device("/ok")
	k := testKey(t)
	s := &Sender{Key: k, Subject: "mailto:a@example.org", TTL: time.Hour, Client: p.srv.Client()}
	if err := s.Send(context.Background(), sub, []byte(`{"t":"hi"}`), UrgencyHigh); err != nil {
		t.Fatal(err)
	}
	if string(p.got["/ok"][0]) != `{"t":"hi"}` {
		t.Fatalf("%q", p.got["/ok"])
	}
	h := p.heads["/ok"]
	if h.Get("TTL") != "3600" || h.Get("Urgency") != "high" || h.Get("Content-Type") != "application/octet-stream" {
		t.Fatalf("headers %v", h)
	}
	for code, want := range map[int]string{404: "gone", 410: "gone", 403: "403", 429: "429", 500: "500"} {
		p.code["/e"] = code
		sub2, _ := p.device("/e")
		err := s.Send(context.Background(), sub2, []byte("x"), "")
		if want == "gone" && !errors.Is(err, ErrGone) || want != "gone" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%d: %v", code, err)
		}
		if err != nil && strings.Contains(err.Error(), sub2.Endpoint) {
			t.Errorf("error leaks the endpoint: %v", err)
		}
	}
	// redirects are not followed
	p.code["/e"] = 0
}

func TestDefaultClientRefusesLocalAddresses(t *testing.T) {
	p := newPushService(t)
	sub, _ := p.device("/x") // 127.0.0.1
	s := &Sender{Key: testKey(t), Subject: "mailto:a@example.org"}
	err := s.Send(context.Background(), sub, []byte("x"), "")
	var ne *NetError
	if !errors.As(err, &ne) || !strings.Contains(err.Error(), "non-public") {
		t.Fatalf("%v", err)
	}
	if len(p.got["/x"]) != 0 {
		t.Fatal("message reached a loopback server")
	}
}

func TestValidEndpoint(t *testing.T) {
	for _, ep := range []string{
		"https://fcm.googleapis.com/fcm/send/abc",
		"https://updates.push.services.mozilla.com/wpush/v2/abc",
		"https://web.push.apple.com/QL1",
		"https://8.8.8.8/x",
	} {
		if err := ValidEndpoint(ep); err != nil {
			t.Errorf("%s: %v", ep, err)
		}
	}
	for _, ep := range []string{
		"", "http://fcm.googleapis.com/x", "https://localhost/x", "https://nas.local/x", "https://nas/x",
		"https://127.0.0.1/x", "https://192.168.1.1/x", "https://10.1.2.3/x", "https://[::1]/x", "https://[fe80::1]/x",
		"https://169.254.169.254/latest", "https://100.64.0.1/x", "https://user:pw@fcm.googleapis.com/x", "ftp://x.example.org/",
		"https://x.example.org/#frag", "https://" + strings.Repeat("a", 1100) + ".example.org/",
	} {
		if err := ValidEndpoint(ep); err == nil {
			t.Errorf("%q accepted", ep)
		}
	}
}

func TestStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "push", "devices.json")
	s := &Store{Path: path, MaxPerUser: 2}
	mk := func(user, ep string) Device {
		return Device{User: user, Endpoint: ep, P256dh: "p", Auth: "a", MinSeverity: "warn"}
	}
	d1, err := s.Upsert(mk("anna", "https://a.example.net/1"))
	if err != nil || d1.ID != DeviceID("https://a.example.net/1") || len(d1.ID) != 16 {
		t.Fatalf("%+v %v", d1, err)
	}
	s.Upsert(mk("anna", "https://a.example.net/2"))
	if _, err := s.Upsert(mk("anna", "https://a.example.net/3")); !errors.Is(err, ErrLimit) {
		t.Fatalf("limit: %v", err)
	}
	// same endpoint again: update, not a new device; error is cleared
	s.Record(d1.ID, "boom")
	again := mk("anna", "https://a.example.net/1")
	again.MinSeverity = "critical"
	d, err := s.Upsert(again)
	if err != nil || d.Created != d1.Created || d.MinSeverity != "critical" || d.LastError != "" {
		t.Fatalf("%+v %v", d, err)
	}
	if _, err := s.Upsert(mk("bert", "https://a.example.net/9")); err != nil {
		t.Fatal(err)
	}
	if n := len(s.List("anna")); n != 2 {
		t.Fatalf("anna: %d", n)
	}
	// file is private and survives a restart
	if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", st, err)
	}
	s2 := &Store{Path: path}
	if n := len(s2.List("")); n != 3 {
		t.Fatalf("reload: %d", n)
	}
	// a device can only be removed by its owner
	if ok, _ := s.Delete("bert", d1.ID); ok {
		t.Error("deleted a foreign device")
	}
	if ok, _ := s.Delete("anna", d1.ID); !ok {
		t.Error("own device not deleted")
	}
	s.DeleteUser("bert")
	if n := len(s.List("")); n != 1 {
		t.Fatalf("after delete: %d", n)
	}
	// the endpoint takes over a foreign owner when its keys are presented
	if d, _ := s.Upsert(mk("bert", "https://a.example.net/2")); d.User != "bert" {
		t.Fatalf("%+v", d)
	}
}

func TestWants(t *testing.T) {
	cases := []struct {
		min, sev string
		want     bool
	}{
		{"warn", "critical", true}, {"warn", "warn", true}, {"warn", "ok", true}, {"warn", "info", false},
		{"critical", "warn", false}, {"critical", "ok", false}, {"critical", "critical", true},
		{"info", "info", true}, {"", "info", false}, {"", "warn", true}, {"warn", "weird", false},
	}
	for _, c := range cases {
		if got := Wants(c.min, c.sev); got != c.want {
			t.Errorf("Wants(%q,%q)=%v", c.min, c.sev, got)
		}
	}
}

func TestPayloadOnlyTitleAndLevel(t *testing.T) {
	n := Notification{Title: strings.Repeat("ä", 300), Level: "warn", Check: "smart"}
	b := string(n.Payload(time.Unix(5, 0)))
	if !strings.Contains(b, `"l":"warn"`) || !strings.Contains(b, `"c":"smart"`) || !strings.Contains(b, `"n":5`) {
		t.Fatal(b)
	}
	var m map[string]any
	if err := jsonUnmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if got := len([]rune(m["t"].(string))); got != MaxTitle {
		t.Fatalf("title length %d", got)
	}
	if len(m) != 5 { // v, t, l, c, n
		t.Fatalf("unexpected fields: %v", m)
	}
}

func TestServiceNotify(t *testing.T) {
	p := newPushService(t)
	st := &Store{}
	k := testKey(t)
	add := func(user, path, min string) Device {
		sub, _ := p.device(path)
		d, err := st.Upsert(Device{User: user, Endpoint: sub.Endpoint, P256dh: sub.P256dh, Auth: sub.Auth, MinSeverity: min})
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	dWarn := add("anna", "/warn", "warn")
	dCrit := add("anna", "/crit", "critical")
	dGone := add("bert", "/gone", "info")
	add("bert", "/fail", "info")
	p.code["/gone"] = 410
	p.code["/fail"] = 403
	svc := &Service{Store: st, Subject: "mailto:a@example.org",
		Key: func(context.Context) (*ecdsa.PrivateKey, error) { return k, nil },
		Sender: func(key *ecdsa.PrivateKey) *Sender {
			return &Sender{Key: key, Subject: "mailto:a@example.org", Client: p.srv.Client()}
		}}

	res, err := svc.Notify(context.Background(), Notification{Title: "Warnung: Platte", Level: "warn", Check: "smart"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]Result{}
	for _, r := range res {
		by[r.ID] = r
	}
	if len(res) != 3 { // /crit does not want "warn"
		t.Fatalf("%+v", res)
	}
	if !by[dWarn.ID].OK || by[dCrit.ID].ID != "" || !by[dGone.ID].Removed {
		t.Fatalf("%+v", by)
	}
	if len(p.got["/crit"]) != 0 || len(p.got["/warn"]) != 1 {
		t.Fatalf("delivered: %v", p.got)
	}
	// gone device deleted, failing one kept with the error, good one marked
	if len(st.List("bert")) != 1 || st.List("bert")[0].LastError == "" || st.List("anna")[0].LastOK == 0 {
		t.Fatalf("%+v", st.List(""))
	}
	if strings.Contains(st.List("bert")[0].LastError, "https://") {
		t.Fatal("error text holds a URL")
	}
	// test message goes to the picked device regardless of its level
	res, _ = svc.Notify(context.Background(), Notification{Title: "Test", Level: "info", Test: true}, func(d Device) bool { return d.ID == dCrit.ID })
	if len(res) != 1 || !res[0].OK || len(p.got["/crit"]) != 1 || p.heads["/crit"].Get("Urgency") != "high" {
		t.Fatalf("%+v %v", res, p.got)
	}
	// key problem
	svc.Key = func(context.Context) (*ecdsa.PrivateKey, error) { return nil, errors.New("no key") }
	if _, err := svc.Notify(context.Background(), Notification{Level: "critical"}, nil); err == nil {
		t.Fatal("key error swallowed")
	}
}

func TestServiceRetriesServerErrorsOnce(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	refuse := false
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		n, ref := calls, refuse
		mu.Unlock()
		if ref {
			w.WriteHeader(403)
			return
		}
		if n == 1 {
			w.WriteHeader(503)
			return
		}
		w.WriteHeader(201)
	}))
	defer srv.Close()
	b := newBrowser(t)
	sub := b.sub(srv.URL + "/x")
	st := &Store{}
	st.Upsert(Device{User: "u", Endpoint: sub.Endpoint, P256dh: sub.P256dh, Auth: sub.Auth, MinSeverity: "info"})
	k := testKey(t)
	svc := &Service{Store: st, Key: func(context.Context) (*ecdsa.PrivateKey, error) { return k, nil },
		Sender: func(key *ecdsa.PrivateKey) *Sender {
			return &Sender{Key: key, Subject: "mailto:a@example.org", Client: srv.Client()}
		}}
	res, _ := svc.Notify(context.Background(), Notification{Title: "x", Level: "warn"}, nil)
	if len(res) != 1 || !res[0].OK || calls != 2 {
		t.Fatalf("%+v calls=%d", res, calls)
	}
	// a refusal (403) is not retried
	mu.Lock()
	calls, refuse = 0, true
	mu.Unlock()
	res, _ = svc.Notify(context.Background(), Notification{Title: "x", Level: "warn"}, nil)
	if res[0].OK || calls != 1 {
		t.Fatalf("%+v calls=%d", res, calls)
	}
}

func jsonUnmarshal(s string, v any) error { return json.Unmarshal([]byte(s), v) }
