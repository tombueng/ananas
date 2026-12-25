package auth

import (
	"strings"
	"testing"
	"time"

	"nasportal/internal/model"
)

// Reference hashes produced with libxcrypt (perl crypt()) on Ubuntu 26.04,
// so the pure-Go implementations are checked against the C library.
const (
	pw         = "Geheim-123"
	hashYes    = "$y$j9T$F5Jx5fExrKuPp53xLKQ..1$wGCVINBjyrK0/hjXMMZAA81cSePLPtk3vtvDi.gNoUB"
	hashSHA512 = "$6$Ds218PlusSalt$HvsouuWLZ1iYF848T/loOsFcueIBDinM/F64k1pCPYVQe880sfbp1oEE8HwRHXlnQEhZ2fu8LlXqD2H4OZIrf."
	hashSHA256 = "$5$rounds=10000$abcdefgh$g/VVwd22PZfjn8hap4V7D4MvHZBqTQ2xMqwXigxgyO5"
)

func TestVerifyPassword(t *testing.T) {
	for name, h := range map[string]string{"yescrypt": hashYes, "sha512": hashSHA512, "sha256": hashSHA256} {
		if !VerifyPassword(h, pw) {
			t.Errorf("%s: correct password rejected", name)
		}
		if VerifyPassword(h, pw+"x") {
			t.Errorf("%s: wrong password accepted", name)
		}
		if VerifyPassword(h, "") {
			t.Errorf("%s: empty password accepted", name)
		}
	}
	// glibc specification test vector
	if !VerifyPassword("$6$saltstring$svn8UoSVapNtMuq1ukKS4tPQd8iKwSMHWjl/O817G3uBnIFNjnQJuesI68u4OTLiBFdcbYEdFCoEOfaS35inz1", "Hello world!") {
		t.Error("sha512 spec vector rejected")
	}
	for _, h := range []string{"", "!", "*", "!" + hashSHA512, "$1$abc$def", "plain", "$y$jZZ$xx$yy"} {
		if VerifyPassword(h, pw) {
			t.Errorf("hash %q must never match", h)
		}
	}
}

func TestHashSHA512RoundTrip(t *testing.T) {
	h, err := HashSHA512("s3cret", "abcdefgh")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$6$abcdefgh$") || !VerifyPassword(h, "s3cret") {
		t.Fatalf("round trip failed: %s", h)
	}
}

func testFiles() MapFiles {
	return MapFiles{
		"shadow": []byte("root:!:20000:0:99999:7:::\n" +
			"alice:" + hashYes + ":20000:0:99999:7:::\n" +
			"svetlana:" + hashSHA512 + ":20000:0:99999:7:::\n" +
			"locked:!" + hashSHA512 + ":20000::::::\n"),
		"passwd": []byte("root:x:0:0:root:/root:/bin/bash\n" +
			"alice:x:1026:100::/home/alice:/bin/bash\n" +
			"svetlana:x:1027:100::/home/svetlana:/usr/sbin/nologin\n"),
		"group": []byte("root:x:0:\nusers:x:100:\nsudo:x:27:alice\nadministrators:x:101:a300,alice\n"),
	}
}

func TestAuthenticate(t *testing.T) {
	f := testFiles()
	acc, err := Authenticate(f, "alice", pw)
	if err != nil {
		t.Fatalf("alice: %v", err)
	}
	if strings.Join(acc.Groups, ",") != "users,sudo,administrators" {
		t.Errorf("groups: %v", acc.Groups)
	}
	if !InAnyGroup(acc.Groups, []string{"administrators", "sudo"}) {
		t.Error("alice should be admin")
	}
	acc, err = Authenticate(f, "svetlana", pw)
	if err != nil {
		t.Fatalf("svetlana: %v", err)
	}
	if InAnyGroup(acc.Groups, []string{"administrators", "sudo"}) {
		t.Error("svetlana must not be admin")
	}
	for _, c := range []struct{ user, pass string }{
		{"alice", "falsch"}, {"nobody", pw}, {"locked", pw}, {"root", ""},
		{"alice:x", pw}, {"../etc", pw}, {"", pw}, {"alice", strings.Repeat("a", 2000)},
	} {
		_, err := Authenticate(f, c.user, c.pass)
		if err == nil {
			t.Errorf("%q/%q: expected failure", c.user, c.pass)
		} else if model.KindOf(err) != model.KindDenied {
			t.Errorf("%q: kind %v", c.user, model.KindOf(err))
		}
	}
	if _, err := Authenticate(MapFiles{}, "alice", pw); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("missing shadow: got %v", err)
	}
}

func TestSessions(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	s := NewSessions(30*time.Minute, 2*time.Hour)
	s.now = func() time.Time { return now }
	sess := s.Create("alice", []string{"sudo"})
	if len(sess.Token) < 40 || len(sess.CSRF) < 30 || sess.Token == sess.CSRF {
		t.Fatalf("weak tokens: %q %q", sess.Token, sess.CSRF)
	}
	if _, ok := s.Get(sess.Token, false); !ok {
		t.Fatal("fresh session not found")
	}
	if _, ok := s.Get("nope", true); ok {
		t.Fatal("unknown token accepted")
	}
	// activity keeps it alive ...
	for i := 0; i < 3; i++ {
		now = now.Add(25 * time.Minute)
		if _, ok := s.Get(sess.Token, true); !ok {
			t.Fatalf("session expired despite activity (step %d)", i)
		}
	}
	// ... but not beyond the hard limit
	now = now.Add(50 * time.Minute) // 125 min after creation, idle 50 > 30
	if _, ok := s.Get(sess.Token, true); ok {
		t.Fatal("session should have expired")
	}
	// idle timeout without touch
	b := s.Create("a", nil)
	now = now.Add(31 * time.Minute)
	if _, ok := s.Get(b.Token, false); ok {
		t.Fatal("idle session should have expired")
	}
	c := s.Create("c", nil)
	s.Delete(c.Token)
	if _, ok := s.Get(c.Token, false); ok {
		t.Fatal("deleted session still valid")
	}
	if !CheckCSRF(*sess, sess.CSRF) || CheckCSRF(*sess, "") || CheckCSRF(*sess, sess.Token) {
		t.Fatal("CSRF check wrong")
	}
}

func TestLimiter(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	l := NewLimiter(3, 10*time.Minute)
	l.now = func() time.Time { return now }
	for i := 0; i < 2; i++ {
		if ok, _ := l.Allow("1.2.3.4"); !ok {
			t.Fatal("blocked too early")
		}
		if l.Fail("1.2.3.4") {
			t.Fatal("blocked after", i+1)
		}
	}
	if !l.Fail("1.2.3.4") {
		t.Fatal("third failure must block")
	}
	ok, wait := l.Allow("1.2.3.4")
	if ok || wait != 10*time.Minute {
		t.Fatalf("expected block for 10m, got %v %v", ok, wait)
	}
	if ok, _ := l.Allow("5.6.7.8"); !ok {
		t.Fatal("other key blocked")
	}
	now = now.Add(10*time.Minute + time.Second)
	if ok, _ := l.Allow("1.2.3.4"); !ok {
		t.Fatal("block did not expire")
	}
	// failures spread over more than the window do not add up
	l.Fail("x")
	now = now.Add(6 * time.Minute)
	l.Fail("x")
	now = now.Add(6 * time.Minute)
	if l.Fail("x") {
		t.Fatal("old failures counted")
	}
	l.Reset("x")
	if ok, _ := l.Allow("x"); !ok {
		t.Fatal("reset failed")
	}
}

func TestLimiterOnBlock(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	l := NewLimiter(3, 10*time.Minute)
	l.now = func() time.Time { return now }
	var got []string
	l.OnBlock = func(k string) { got = append(got, k) }
	l.Fail("a")
	l.Attempt("a")
	if len(got) != 0 {
		t.Fatal("event before the block")
	}
	l.Attempt("a") // third counted attempt: the lockout event
	if len(got) != 1 || got[0] != "a" {
		t.Fatalf("events: %v", got)
	}
	l.Attempt("a") // refused while blocked: no new event
	if len(got) != 1 {
		t.Fatalf("events: %v", got)
	}
}

func TestLimiterRefundKeepsOtherFailures(t *testing.T) {
	l := NewLimiter(3, time.Minute)
	l.Attempt("ip") // failure 1
	l.Attempt("ip") // failure 2
	l.Attempt("ip") // a sign-in that succeeds is counted first (and reaches the limit) ...
	l.Refund("ip")  // ... and taken back, with the block it caused
	if ok, _ := l.Allow("ip"); !ok {
		t.Fatal("the successful attempt blocked its own IP")
	}
	if ok, _ := l.Attempt("ip"); !ok { // failure 3: counted, blocks the following ones
		t.Fatal("blocked too early")
	}
	if ok, _ := l.Attempt("ip"); ok {
		t.Fatal("the refund erased more than the own attempt")
	}
	l.Refund("none") // unknown key: no effect
}
