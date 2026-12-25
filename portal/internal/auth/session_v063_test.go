package auth

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSessionsRemember(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	s := NewSessions(60*time.Minute, 12*time.Hour)
	s.SetClock(func() time.Time { return now })
	// option off: remember is ignored
	if a := s.CreateLogin("alice", nil, false, true); a.Remember {
		t.Fatal("remember without SetRemember")
	}
	s.SetRemember(30*24*time.Hour, 365*24*time.Hour)
	if a := s.CreateLogin("alice", nil, true, true); a.Remember {
		t.Fatal("setup-only session must not be remembered")
	}
	short := s.CreateLogin("alice", nil, false, false)
	lang := s.CreateLogin("alice", nil, false, true)
	if !lang.Remember || lang.Expires.Sub(now) != 30*24*time.Hour {
		t.Fatalf("remembered session: %+v", lang)
	}
	now = now.Add(2 * time.Hour) // longer than session_idle_minutes
	if _, ok := s.Get(short.Token, false); ok {
		t.Fatal("normal session should have expired after the idle time")
	}
	// used every 29 days: stays logged in ...
	for i := 0; i < 12; i++ {
		now = now.Add(29 * 24 * time.Hour)
		if _, ok := s.Get(lang.Token, true); !ok {
			t.Fatalf("remembered session expired despite use (month %d)", i)
		}
	}
	// ... but not beyond remember_max_days
	now = now.Add(20 * 24 * time.Hour) // 368 days after the login
	if _, ok := s.Get(lang.Token, true); ok {
		t.Fatal("remembered session must end after remember_max_days")
	}
	// 31 days without use
	b := s.CreateLogin("a", nil, false, true)
	now = now.Add(31 * 24 * time.Hour)
	if _, ok := s.Get(b.Token, false); ok {
		t.Fatal("remembered session must end after remember_days without use")
	}
}

func TestSessionsPersist(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	clock := func() time.Time { return now }
	path := filepath.Join(t.TempDir(), "sitzungen.json")
	fresh := func() *Sessions {
		s := NewSessions(60*time.Minute, 12*time.Hour)
		s.SetClock(clock)
		s.SetRemember(30*24*time.Hour, 365*24*time.Hour)
		if err := s.Persist(path, func(err error) { t.Errorf("save: %v", err) }); err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := fresh()
	a := s.CreateLogin("alice", []string{"administrators"}, false, true, "pwd", "otp")
	b := s.CreateLogin("anna", []string{"administrators"}, false, false, "pwd")
	c := s.CreateLogin("alice", nil, false, true)
	s.Delete(c.Token)

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, tok := range []string{a.Token, b.Token, c.Token} {
		if strings.Contains(string(raw), tok) {
			t.Fatal("session token in the file")
		}
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", st.Mode().Perm())
	}

	// "restart"
	now = now.Add(30 * time.Minute)
	s2 := fresh()
	got, ok := s2.Get(a.Token, true)
	if !ok || got.User != "alice" || got.CSRF != a.CSRF || !got.Remember || got.Token != a.Token ||
		strings.Join(got.AMR, ",") != "pwd,otp" || got.Groups[0] != "administrators" {
		t.Fatalf("restored session: %v %+v", ok, got)
	}
	if _, ok := s2.Get(b.Token, false); !ok {
		t.Fatal("normal session lost across the restart")
	}
	if _, ok := s2.Get(c.Token, false); ok {
		t.Fatal("deleted session came back")
	}
	// password change etc. ends all sessions of the user, also in the file
	if n := s2.DeleteUser("alice", ""); n != 1 {
		t.Fatalf("DeleteUser: %d", n)
	}
	now = now.Add(2 * time.Hour) // b expires (idle 60 min)
	s3 := fresh()
	if s3.Count() != 0 {
		t.Fatalf("after DeleteUser and expiry: %d sessions", s3.Count())
	}

	// remember switched off meanwhile: restored with normal limits
	d := s3.CreateLogin("alice", nil, false, true)
	now = now.Add(3 * time.Hour)
	s4 := NewSessions(60*time.Minute, 12*time.Hour)
	s4.SetClock(clock)
	if err := s4.Persist(path, nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := s4.Get(d.Token, false); ok {
		t.Fatal("remember switched off: the session should follow the normal idle time")
	}

	// broken file: moved aside, empty store
	if err := os.WriteFile(path, []byte("{kaputt"), 0o600); err != nil {
		t.Fatal(err)
	}
	s5 := NewSessions(time.Hour, time.Hour)
	if err := s5.Persist(path, nil); err == nil {
		t.Fatal("broken file accepted")
	}
	if _, err := os.Stat(path + ".kaputt"); err != nil {
		t.Fatal("broken file not moved aside")
	}
}

func TestSessionsActivityWritesSeldom(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	path := filepath.Join(t.TempDir(), "sitzungen.json")
	s := NewSessions(60*time.Minute, 12*time.Hour)
	s.SetClock(func() time.Time { return now })
	if err := s.Persist(path, nil); err != nil {
		t.Fatal(err)
	}
	a := s.CreateLogin("alice", nil, false, false)
	st1, _ := os.Stat(path)
	now = now.Add(time.Minute)
	s.Get(a.Token, true)
	if st2, _ := os.Stat(path); !st2.ModTime().Equal(st1.ModTime()) {
		t.Fatal("activity within SaveEvery written at once")
	}
	now = now.Add(SaveEvery)
	s.Get(a.Token, true)
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), now.UTC().Format("2006-01-02T15:04")) && !strings.Contains(string(raw), now.Format("2006-01-02T15:04")) {
		t.Fatal("activity after SaveEvery not written")
	}
}
