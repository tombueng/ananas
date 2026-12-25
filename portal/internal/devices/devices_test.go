package devices

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStoreLifecycle(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "vertraute-geraete.json")
	s, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	s.SetClock(func() time.Time { return now })
	tok, d, ev, err := s.Add("anna", "Firefox · Linux", "192.0.2.7", "pw1", "totp1", 24*time.Hour)
	if err != nil || len(ev) != 0 || !ValidToken(tok) || d.Hash != HashToken(tok) || d.User != "anna" {
		t.Fatalf("add: %v %+v", err, d)
	}
	if got, ok := s.Find([]string{"x", tok}, "anna"); !ok || got.ID != d.ID {
		t.Fatal("find")
	}
	if _, ok := s.Find([]string{tok}, "bert"); ok {
		t.Fatal("token of anna found for bert")
	}
	// file: 0600, only the hash
	st, _ := os.Stat(p)
	raw, _ := os.ReadFile(p)
	if st.Mode().Perm() != 0o600 || strings.Contains(string(raw), tok) {
		t.Fatalf("file %v:\n%s", st.Mode(), raw)
	}
	// reload
	s2, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s2.Find([]string{tok}, "anna"); !ok {
		t.Fatal("lost on reload")
	}
	// touch, expiry, purge
	s.SetClock(func() time.Time { return now.Add(time.Hour) })
	s.Touch(d.ID, "192.0.2.8")
	if l := s.List("anna"); len(l) != 1 || l[0].LastIP != "192.0.2.8" || !l[0].LastUsed.Equal(now.Add(time.Hour)) {
		t.Fatalf("touch: %+v", l)
	}
	s.SetClock(func() time.Time { return now.Add(25 * time.Hour) })
	if _, ok := s.Find([]string{tok}, "anna"); ok {
		t.Fatal("expired found")
	}
	if gone, _ := s.Purge(); len(gone) != 1 || len(s.Users()) != 0 {
		t.Fatalf("purge: %v", gone)
	}
	s3, _ := Open(p)
	if len(s3.Users()) != 0 {
		t.Fatal("purge not saved")
	}
}

func TestStoreLimitsAndRemoval(t *testing.T) {
	s, _ := Open("")
	base := time.Now()
	var first string
	for i := 0; i < MaxPerUser+1; i++ {
		i := i
		s.SetClock(func() time.Time { return base.Add(time.Duration(i) * time.Minute) })
		tok, _, ev, _ := s.Add("anna", "x", "", "p", "t", time.Hour)
		if i == 0 {
			first = tok
		}
		if i == MaxPerUser && (len(ev) != 1 || ev[0].Hash != HashToken(first)) {
			t.Fatalf("eviction: %v", ev)
		}
	}
	if n := len(s.List("anna")); n != MaxPerUser {
		t.Fatalf("kept %d", n)
	}
	tok, d, _, _ := s.Add("bert", "y", "", "p", "t", time.Hour)
	if _, ok, _ := s.Remove("anna", d.ID); ok {
		t.Fatal("removed bert's device as anna")
	}
	if owners := s.Owners([]string{tok, "nix"}); owners[tok] != "bert" || len(owners) != 1 {
		t.Fatalf("owners: %v", owners)
	}
	gone, _ := s.RemoveIf("anna", func(d Device) bool { return true })
	if len(gone) != MaxPerUser || len(s.List("anna")) != 0 || len(s.List("bert")) != 1 {
		t.Fatal("remove if")
	}
}

func TestOpenBrokenFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "vertraute-geraete.json")
	os.WriteFile(p, []byte("{kaputt"), 0o644)
	s, err := Open(p)
	if err == nil || s == nil || len(s.Users()) != 0 {
		t.Fatalf("broken file: %v", err)
	}
	if m, _ := filepath.Glob(p + ".kaputt-*"); len(m) != 1 {
		t.Fatal("broken file not moved aside")
	}
	// too open: tightened
	os.WriteFile(p, []byte(`{"version":1,"devices":[]}`), 0o644)
	if _, err := Open(p); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(p); st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode())
	}
}

func TestLabel(t *testing.T) {
	for ua, want := range map[string]string{
		"Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0":                                                                  "Firefox · Linux",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/141.0.0.0 Safari/537.36":                         "Chrome · Windows",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/141.0.0.0 Safari/537.36 Edg/141.0.0.0":           "Edge · Windows",
		"Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1": "Safari · iPhone",
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Safari/605.1.15":                   "Safari · macOS",
		"Mozilla/5.0 (Linux; Android 15; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/141.0.0.0 Mobile Safari/537.36":                   "Chrome · Android",
		"curl/8.11.0": "curl",
		"":            "Browser",
	} {
		if got := Label(ua); got != want {
			t.Errorf("%q: %q, want %q", ua, got, want)
		}
	}
	if ValidToken("kurz") || ValidToken(strings.Repeat("a", 42)+".") || !ValidToken(strings.Repeat("a", 43)) {
		t.Error("ValidToken")
	}
}
