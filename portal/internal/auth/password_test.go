package auth

import (
	"os"
	"testing"
	"time"
)

type mapFiles map[string]string

func (m mapFiles) ReadFile(name string) ([]byte, error) {
	if v, ok := m[name]; ok {
		return []byte(v), nil
	}
	return nil, os.ErrNotExist
}

// "Alice" logs in to the Linux account "alice".
func TestAuthenticateCaseInsensitiveUser(t *testing.T) {
	f := mapFiles{
		"shadow": "alice:$6$saltsalt$sfZR6YSW/Dp0uCiyF9fDipa6ORr5LVLOwXNgtzRlXXhkC7xA3w4zy97VIC3vL14AUXGJp3yBjZVztkdiBzJnX1:20784:0:99999:7:::\n",
		"passwd": "alice:x:1026:100:Alice:/home/alice:/bin/bash\n",
		"group":  "users:x:100:\nadministrators:x:1101:alice,carol\n",
	}
	for _, name := range []string{"alice", "Alice", "ALICE"} {
		acc, err := Authenticate(f, name, "geheim")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if acc.User != "alice" {
			t.Fatalf("%s: Konto %q, erwartet alice", name, acc.User)
		}
	}
	if _, err := Authenticate(f, "Alice", "falsch"); err == nil {
		t.Fatal("falsches Passwort angenommen")
	}
	if _, err := Authenticate(f, "Svetlana", "geheim"); err == nil {
		t.Fatal("unbekanntes Konto angenommen")
	}
}

func TestFullName(t *testing.T) {
	passwd := []byte("root:x:0:0:root:/root:/bin/bash\nalice:x:1026:100:Alice Büngener,Büro,,:/home/alice:/bin/bash\nanna:x:1027:100::/home/anna:/bin/bash\n")
	for user, want := range map[string]string{"alice": "Alice Büngener", "anna": "", "fehlt": "", "root": "root"} {
		if got := FullName(passwd, user); got != want {
			t.Errorf("%s: %q, want %q", user, got, want)
		}
	}
	st, err := AccountStatus(MapFiles{"passwd": passwd, "group": []byte("users:x:100:\n"),
		"shadow": []byte("alice:$6$x$y:20400:0:99999:7:::\n")}, "alice", time.Now())
	if err != nil || st.Name != "Alice Büngener" {
		t.Errorf("status: %+v %v", st, err)
	}
}

func TestUserUIDAndRegularUID(t *testing.T) {
	passwd := []byte("root:x:0:0:root:/root:/bin/bash\nanna:x:1100:100:Anna:/home/anna:/bin/bash\nbad:x:abc:100::/:/bin/false\n")
	for user, want := range map[string]int{"root": 0, "anna": 1100, "bad": 0, "nobody": 0} {
		if got := UserUID(passwd, user); got != want {
			t.Errorf("UserUID(%q)=%d want %d", user, got, want)
		}
	}
	for uid, want := range map[int]bool{0: false, 999: false, 1000: true, 1033: true, 59999: true, 60000: false, 64055: false, -1: false} {
		if RegularUID(uid) != want {
			t.Errorf("RegularUID(%d)=%v", uid, !want)
		}
	}
}
