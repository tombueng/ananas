package totp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nasportal/internal/model"
)

// RFC 6238, appendix B (SHA1, 8 digits, T0 = 0, X = 30).
func TestRFC6238Vectors(t *testing.T) {
	secret := []byte("12345678901234567890")
	for _, v := range []struct {
		unix int64
		code string
	}{
		{59, "94287082"}, {1111111109, "07081804"}, {1111111111, "14050471"},
		{1234567890, "89005924"}, {2000000000, "69279037"}, {20000000000, "65353130"},
	} {
		if got := HOTP(secret, uint64(Step(v.unix)), 8); got != v.code {
			t.Errorf("T=%d: %s, want %s", v.unix, got, v.code)
		}
	}
	// RFC 4226 appendix D (HOTP, 6 digits)
	for i, want := range []string{"755224", "287082", "359152", "969429", "338314", "254676", "287922", "162583", "399871", "520489"} {
		if got := HOTP(secret, uint64(i), 6); got != want {
			t.Errorf("HOTP %d: %s, want %s", i, got, want)
		}
	}
}

func TestVerifyWindowAndReplay(t *testing.T) {
	secret := []byte("12345678901234567890")
	now := int64(1795842000)
	cur := Step(now)
	for _, d := range []int64{-1, 0, 1} {
		if step, ok := Verify(secret, Code(secret, cur+d), now, 0); !ok || step != cur+d {
			t.Errorf("offset %d refused", d)
		}
	}
	for _, d := range []int64{-2, 2} {
		if _, ok := Verify(secret, Code(secret, cur+d), now, 0); ok {
			t.Errorf("offset %d accepted", d)
		}
	}
	if _, ok := Verify(secret, Code(secret, cur), now, cur); ok {
		t.Error("same step accepted twice")
	}
	if _, ok := Verify(secret, Code(secret, cur-1), now, cur); ok {
		t.Error("older step accepted after a newer one")
	}
	if _, ok := Verify(secret, "12345", now, 0); ok {
		t.Error("short code")
	}
	c := Code(secret, cur)
	if _, ok := Verify(secret, c[:3]+" "+c[3:], now, 0); !ok {
		t.Error("code with space refused")
	}
}

func TestURIAndQR(t *testing.T) {
	secret := []byte("12345678901234567890")
	u := URI("nas1", "alice", secret)
	if !strings.HasPrefix(u, "otpauth://totp/nas1:alice?") || !strings.Contains(u, "secret=GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ") ||
		!strings.Contains(u, "period=30") || !strings.Contains(u, "digits=6") {
		t.Fatalf("uri %s", u)
	}
	svg, err := QRSVG(u)
	if err != nil || !strings.HasPrefix(svg, "<svg ") || !strings.Contains(svg, `<path fill="#000" d="M`) || len(svg) > 20000 {
		t.Fatalf("svg (%d bytes): %v", len(svg), err)
	}
	b, _ := DecodeSecret("gezd gnbv gy3t qojq gezd gnbv gy3t qojq")
	if string(b) != string(secret) {
		t.Fatal("decode")
	}
}

func TestRecoveryCodes(t *testing.T) {
	codes := NewRecoveryCodes(10)
	seen := map[string]bool{}
	for _, c := range codes {
		if len(c) != 11 || c[5] != '-' || seen[c] {
			t.Fatalf("code %q", c)
		}
		seen[c] = true
	}
	if HashRecovery("s", codes[0]) != HashRecovery("s", strings.ToUpper(strings.ReplaceAll(codes[0], "-", " "))) {
		t.Error("normalisation")
	}
}

func TestStoreFlow(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "totp")
	now := time.Unix(1795842000, 0)
	s := &Store{Dir: dir, Now: func() time.Time { return now }}
	if _, err := s.Start("../root", "x"); model.KindOf(err) != model.KindInvalid {
		t.Fatal("bad user accepted")
	}
	st, err := s.Start("alice", "nas1")
	if err != nil {
		t.Fatal(err)
	}
	if s.Enabled("alice") {
		t.Fatal("enabled before confirmation")
	}
	secret, _ := DecodeSecret(st.Secret)
	fi, _ := os.Stat(filepath.Join(dir, "alice.json"))
	di, _ := os.Stat(dir)
	if fi.Mode().Perm() != 0o600 || di.Mode().Perm() != 0o700 {
		t.Fatalf("modes %v %v", fi.Mode(), di.Mode())
	}
	if _, err := s.Confirm("alice", "000000"); model.KindOf(err) != model.KindDenied {
		t.Fatalf("wrong confirm code: %v", err)
	}
	conf, err := s.Confirm("alice", Code(secret, Step(now.Unix())))
	if err != nil || len(conf.RecoveryCodes) != 10 {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "alice.json"))
	if strings.Contains(string(raw), conf.RecoveryCodes[0]) || strings.Contains(string(raw), "pending") {
		t.Fatal("recovery code stored in clear text or pending left")
	}
	if !s.Enabled("alice") {
		t.Fatal("not enabled")
	}
	if _, err := s.Start("alice", "x"); model.KindOf(err) != model.KindConflict {
		t.Fatal("restart while enabled")
	}
	// the code used for confirmation cannot be used again
	if _, err := s.Verify("alice", Code(secret, Step(now.Unix()))); model.KindOf(err) != model.KindDenied {
		t.Fatalf("replay: %v", err)
	}
	now = now.Add(30 * time.Second)
	res, err := s.Verify("alice", Code(secret, Step(now.Unix())))
	if err != nil || res.Factor != "totp" || res.RecoveryLeft != 10 {
		t.Fatalf("verify: %+v %v", res, err)
	}
	res, err = s.Verify("alice", strings.ToUpper(conf.RecoveryCodes[3]))
	if err != nil || res.Factor != "recovery" || res.RecoveryLeft != 9 {
		t.Fatalf("recovery: %+v %v", res, err)
	}
	if _, err := s.Verify("alice", conf.RecoveryCodes[3]); model.KindOf(err) != model.KindDenied {
		t.Fatal("recovery code used twice")
	}
	if st, _ := s.Status("alice"); !st.Enabled || st.RecoveryLeft != 9 || st.Pending {
		t.Fatalf("status %+v", st)
	}
	// throttling: 4 more wrong codes (1 above) reach the limit
	for i := 0; i < 4; i++ {
		s.Verify("alice", "999999")
	}
	now = now.Add(30 * time.Second)
	if _, err := s.Verify("alice", Code(secret, Step(now.Unix()))); model.KindOf(err) != model.KindBusy {
		t.Fatalf("not throttled: %v", err)
	}
	now = now.Add(6 * time.Minute)
	if err := s.Disable("alice", Code(secret, Step(now.Unix()))); err != nil {
		t.Fatal(err)
	}
	if s.Enabled("alice") {
		t.Fatal("still enabled")
	}
	if _, err := os.Stat(filepath.Join(dir, "alice.json")); !os.IsNotExist(err) {
		t.Fatal("record not removed")
	}
}

func TestPendingExpires(t *testing.T) {
	now := time.Unix(1795842000, 0)
	s := &Store{Now: func() time.Time { return now }}
	st, _ := s.Start("anna", "nas")
	secret, _ := DecodeSecret(st.Secret)
	now = now.Add(11 * time.Minute)
	if _, err := s.Confirm("anna", Code(secret, Step(now.Unix()))); model.KindOf(err) != model.KindConflict {
		t.Fatalf("expired setup confirmed: %v", err)
	}
}
