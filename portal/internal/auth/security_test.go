package auth

// Security regression tests.

import (
	"strings"
	"testing"
	"time"

	"github.com/openwall/yescrypt-go"

	"nasportal/internal/model"
)

// An account expired via
// shadow field 8 (usermod -e 1, chage -E 0) or locked cannot log in.
func TestN1ExpiredAndLockedAccounts(t *testing.T) {
	h, _ := HashSHA512("geheim-geheim", "salzsalz")
	files := MapFiles{
		"shadow": []byte("anna:" + h + ":20000:0:99999:7::1:\n" + // expired since 1970-01-02
			"bert:" + h + ":20000:0:99999:7::99999:\n" + // expires in 2243
			"carl:!" + h + ":20000:0:99999:7:::\n" + // locked
			"dora:*:20000:0:99999:7:::\n"),
		"passwd": []byte("anna:x:1040:100::/h:/bin/sh\nbert:x:1041:100::/h:/bin/sh\ncarl:x:1042:100::/h:/bin/sh\ndora:x:1043:100::/h:/bin/sh\n"),
		"group":  []byte("users:x:100:\nadministrators:x:101:anna,bert,carl,dora\n"),
	}
	for _, u := range []string{"anna", "carl", "dora"} {
		if _, err := Authenticate(files, u, "geheim-geheim"); model.KindOf(err) != model.KindDenied {
			t.Errorf("%s logged in: %v", u, err)
		}
	}
	if _, err := Authenticate(files, "bert", "geheim-geheim"); err != nil {
		t.Errorf("account with a future expiry refused: %v", err)
	}
	st, _ := AccountStatus(files, "anna", time.Now())
	if !st.Exists || !st.Expired || st.Locked {
		t.Errorf("status anna %+v", st)
	}
	if st, _ := AccountStatus(files, "carl", time.Now()); !st.Locked {
		t.Errorf("status carl %+v", st)
	}
	if st, _ := AccountStatus(files, "nobody", time.Now()); st.Exists {
		t.Error("unknown account exists")
	}
}

// Unknown and locked users take
// about as long as existing ones, because the dummy uses the same
// algorithm and cost as the real hashes.
func TestN2EqualTiming(t *testing.T) {
	yh, err := yescrypt.Hash([]byte("richtig-richtig"), []byte("$y$j9T$7c0f3d9e1a2b4c5d6e7f80$"))
	if err != nil {
		t.Skipf("yescrypt not available: %v", err)
	}
	files := MapFiles{
		"shadow": []byte("alice:" + string(yh) + ":20000:0:99999:7:::\nlocked:!" + string(yh) + ":20000:0:99999:7:::\n"),
		"passwd": []byte("alice:x:1026:100::/h:/bin/bash\nlocked:x:1027:100::/h:/bin/bash\n"),
		"group":  []byte("users:x:100:\nadministrators:x:101:alice\n"),
	}
	if d := dummyFor(string(yh)); !strings.HasPrefix(d, "$y$j9T$") {
		t.Fatalf("dummy for yescrypt is %q", d)
	}
	measure := func(user string) time.Duration {
		var best time.Duration
		for i := 0; i < 5; i++ {
			s := time.Now()
			Authenticate(files, user, "falsch-falsch")
			if d := time.Since(s); best == 0 || d < best {
				best = d
			}
		}
		return best
	}
	known, unknown, locked := measure("alice"), measure("gibtesnicht"), measure("locked")
	for name, d := range map[string]time.Duration{"unknown": unknown, "locked": locked} {
		if f := float64(known) / float64(d); f > 3 || f < 1.0/3 {
			t.Errorf("%s user: %v against %v for an existing one (factor %.1f)", name, d, known, f)
		}
	}
}
