package priv

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"nasportal/internal/config"
	"nasportal/internal/model"
)

func TestOIDCAudit(t *testing.T) {
	cfg := config.Defaults()
	cfg.Admin.AuditLog = filepath.Join(t.TempDir(), "audit.log")
	d := NewDirect(cfg)
	ctx := WithActor(context.Background(), model.Actor{User: "anna", IP: "192.0.2.7"})
	if err := d.OIDCAudit(ctx, model.OIDCEvent{Action: "login", Client: "immich", User: "anna"}); err != nil {
		t.Fatal(err)
	}
	if err := d.OIDCAudit(ctx, model.OIDCEvent{Action: "token", Client: "x y\n", Error: strings.Repeat("e\n", 400)}); err != nil {
		t.Fatal(err)
	}
	if err := d.OIDCAudit(ctx, model.OIDCEvent{Action: "user.delete"}); err == nil {
		t.Error("foreign action accepted")
	}
	b, _ := os.ReadFile(cfg.Admin.AuditLog)
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], `"action":"oidc.login"`) || !strings.Contains(lines[0], `"ip":"192.0.2.7"`) ||
		!strings.Contains(lines[1], `"result":"error"`) || !strings.Contains(lines[1], "ungültig") || len(lines[1]) > 1200 {
		t.Fatalf("audit log:\n%s", b)
	}
	// through the wire format as well
	s := &Server{Backend: d, AllowGID: -1}
	if _, err := s.dispatch(ctx, request{Op: "oidc.audit", Args: []byte(`{"oidc_event":{"action":"logout","client":"immich","user":"anna"}}`)}, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := s.dispatch(ctx, request{Op: "oidc.audit", Args: []byte(`{}`)}, 1); err == nil {
		t.Error("missing event accepted")
	}
}

func TestDeviceAudit(t *testing.T) {
	cfg := config.Defaults()
	cfg.Admin.AuditLog = filepath.Join(t.TempDir(), "audit.log")
	d := NewDirect(cfg)
	ctx := WithActor(context.Background(), model.Actor{User: "admin", IP: "192.0.2.9"})
	if err := d.DeviceAudit(ctx, model.DeviceEvent{Action: "removed", User: "anna", ID: "abc_DEF-1", Label: "Firefox · Linux\n", Reason: "Passwort geändert"}); err != nil {
		t.Fatal(err)
	}
	if err := d.DeviceAudit(ctx, model.DeviceEvent{Action: "login"}); err == nil {
		t.Error("foreign action accepted")
	}
	s := &Server{Backend: d, AllowGID: -1}
	if _, err := s.dispatch(ctx, request{Op: "device.audit", Args: []byte(`{"device_event":{"action":"trusted","user":"anna","id":"x/../y"}}`)}, 1); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(cfg.Admin.AuditLog)
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], `"action":"device.removed"`) || !strings.Contains(lines[0], `"user":"admin"`) ||
		!strings.Contains(lines[0], `"reason":"Passwort geändert"`) || strings.Contains(lines[0], `\n`) ||
		!strings.Contains(lines[1], `"action":"device.trusted"`) || strings.Contains(lines[1], `"id"`) {
		t.Fatalf("audit log:\n%s", b)
	}
}
