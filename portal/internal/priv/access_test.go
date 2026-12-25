package priv

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"nasportal/internal/audit"
	"nasportal/internal/config"
	"nasportal/internal/model"
)

func TestAccessRuleFailsClosed(t *testing.T) {
	cfg := config.Defaults()
	cfg.Networks.LoginOriginFile = filepath.Join(t.TempDir(), "herkunft.json")
	d := NewDirect(cfg)
	if r := d.accessRule("anna"); r != nil {
		t.Fatalf("no entry must mean everything: %+v", r)
	}
	if err := d.accessStore().Set("anna", model.LoginRule{Allowed: []string{"lan"}, Exceptions: []string{}}); err != nil {
		t.Fatal(err)
	}
	if r := d.accessRule("anna"); r == nil || len(r.Allowed) != 1 {
		t.Fatalf("%+v", r)
	}
	os.WriteFile(cfg.Networks.LoginOriginFile, []byte("{kaputt"), 0o600)
	d = NewDirect(cfg)
	if r := d.accessRule("anna"); r == nil || len(r.Allowed) != 0 || len(r.Exceptions) != 0 {
		t.Fatalf("a damaged file must refuse sign-ins, not allow everything: %+v", r)
	}
}

func TestOriginAuditEntry(t *testing.T) {
	cfg := config.Defaults()
	cfg.Admin.AuditLog = filepath.Join(t.TempDir(), "audit.log")
	d := NewDirect(cfg)
	ctx := WithActor(context.Background(), model.Actor{User: "anna", IP: "203.0.113.111"})
	if err := d.OriginAudit(ctx, model.OriginEvent{Action: "rejected", User: "anna", IP: "203.0.113.111", Class: "internet", Reason: "x\ny"}); err != nil {
		t.Fatal(err)
	}
	if err := d.OriginAudit(ctx, model.OriginEvent{Action: "sonstwas"}); model.KindOf(err) != model.KindInvalid {
		t.Errorf("unknown action: %v", err)
	}
	b, _ := os.ReadFile(cfg.Admin.AuditLog)
	l := string(b)
	for _, want := range []string{`"action":"origin.rejected"`, `"user":"anna"`, `"class":"internet"`, `"address":"203.0.113.111"`} {
		if !strings.Contains(l, want) {
			t.Errorf("audit line lacks %s: %s", want, l)
		}
	}
	if strings.Contains(l, "\\n") {
		t.Errorf("line breaks must not get into the log: %s", l)
	}
	_ = audit.Log{}
}

func TestAccessOpsRegistered(t *testing.T) {
	have := map[string]bool{}
	for _, o := range Ops() {
		have[o] = true
	}
	for _, o := range []string{"origin.set", "origin.default", "origin.audit", "tunnel.status", "tunnel.preview",
		"tunnel.apply", "tunnel.confirm", "tunnel.revert", "tunnel.prepare"} {
		if !have[o] {
			t.Errorf("op %s missing", o)
		}
	}
	// changing operations are audited, the audit entry itself and reading are not
	for op, want := range map[string]bool{"origin.set": true, "origin.default": true, "tunnel.apply": true,
		"tunnel.confirm": true, "tunnel.revert": true, "tunnel.prepare": true, "origin.audit": false, "tunnel.status": false, "tunnel.preview": false} {
		if adminOps[op].mutating != want {
			t.Errorf("%s: mutating=%v, want %v", op, adminOps[op].mutating, want)
		}
	}
}
