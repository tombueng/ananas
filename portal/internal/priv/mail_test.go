package priv

import (
	"context"
	"testing"
	"time"

	"nasportal/internal/config"
	"nasportal/internal/model"
)

func TestMailOperationIsReadOnlyAndValidates(t *testing.T) {
	op, ok := adminOps["mail.check"]
	if !ok || op.mutating {
		t.Fatalf("mail.check registered=%v mutating=%v", ok, op.mutating)
	}
	cfg := config.Defaults()
	cfg.Helper.StateDir = t.TempDir()
	d := NewDirect(cfg)
	ctx := WithActor(context.Background(), model.Actor{User: "alice"})
	// the domain is validated in the helper before any query is made
	for _, bad := range []string{"", "localhost", "127.0.0.1", "nas.local", "a;b.example.org"} {
		if _, err := op.fn(ctx, d, Args{Mail: &MailArgs{Domain: bad}}); model.KindOf(err) != model.KindInvalid {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if _, err := op.fn(ctx, d, Args{}); model.KindOf(err) != model.KindInvalid {
		t.Errorf("no arguments: %v", err)
	}
}

func TestMailCheckIsRateLimited(t *testing.T) {
	cfg := config.Defaults()
	cfg.Helper.StateDir = t.TempDir()
	d := NewDirect(cfg)
	now := time.Now()
	for i := 0; i < mailChecksPerMinute; i++ {
		if !d.mailAllow(now) {
			t.Fatalf("call %d must pass", i)
		}
	}
	if d.mailAllow(now.Add(30 * time.Second)) {
		t.Error("the eleventh call within a minute must be refused")
	}
	if !d.mailAllow(now.Add(61 * time.Second)) {
		t.Error("a minute later it works again")
	}
}
