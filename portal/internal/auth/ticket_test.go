package auth

import (
	"testing"
	"time"
)

func TestTickets(t *testing.T) {
	now := time.Unix(1795842000, 0)
	ts := NewTickets()
	ts.now = func() time.Time { return now }
	tok, exp := ts.Create("alice", []string{"administrators"}, "192.168.1.20", "")
	if exp.Sub(now) != 3*time.Minute {
		t.Fatal("ttl")
	}
	if _, ok := ts.Get(tok, "192.168.1.66"); ok {
		t.Fatal("other IP accepted")
	}
	if tk, ok := ts.Get(tok, "192.168.1.20"); !ok || tk.User != "alice" {
		t.Fatal("valid ticket refused")
	}
	for i := 0; i < TicketMaxAttempts; i++ {
		ts.Fail(tok)
	}
	if _, ok := ts.Get(tok, "192.168.1.20"); ok {
		t.Fatal("ticket survives too many attempts")
	}
	tok, _ = ts.Create("alice", nil, "::1", "")
	now = now.Add(3*time.Minute + time.Second)
	if _, ok := ts.Get(tok, "::1"); ok {
		t.Fatal("expired ticket accepted")
	}
}

func TestSetupOnlySessions(t *testing.T) {
	s := NewSessions(time.Hour, time.Hour)
	a := s.CreateWith("anna", nil, true)
	b := s.Create("bert", nil)
	s.FinishSetup("anna")
	if x, _ := s.Get(a.Token, false); x.SetupOnly {
		t.Fatal("setup flag not cleared")
	}
	if x, _ := s.Get(b.Token, false); x.SetupOnly {
		t.Fatal("normal session flagged")
	}
}
