package tenant

import (
	"context"
	"testing"
	"time"

	"nasportal/internal/model"
)

func TestQuotaSync(t *testing.T) {
	s, h := setup(t)
	h.quota = map[string]int{} // quotas were off when the tenants were created
	res := mustApply(t, s, sysadmin, Request{Action: ActQuotaSync})
	if h.quota["meier"] != 20 || len(h.quota) != 1 || len(res.Warnings) != 0 {
		t.Fatalf("sync: %v %v", h.quota, res)
	}
	h.failQuota = true
	res = mustApply(t, s, sysadmin, Request{Action: ActQuotaSync})
	if len(res.Warnings) != 1 {
		t.Fatalf("warnings: %v", res.Warnings)
	}
	// only the device administrator
	for _, u := range []string{"meier.anna", "meier.ben", "alice", ""} {
		if _, err := s.Apply(context.Background(), model.Actor{User: u}, Request{Action: ActQuotaSync}); kindOf(err) != model.KindDenied {
			t.Errorf("%q: %v", u, err)
		}
	}
}

func TestFileRoot(t *testing.T) {
	s, _ := setup(t)
	st, _ := s.State()
	id, dir, ok, err := FileRoot(st, "/volume1/tenants", "meier.anna")
	if !ok || err != nil || id != "meier" || dir != "/volume1/tenants/meier" {
		t.Fatalf("anna: %q %q %v %v", id, dir, ok, err)
	}
	if _, _, ok, err := FileRoot(st, "/volume1/tenants/", "meier.ben"); !ok || err != nil {
		t.Errorf("ben (files): %v %v", ok, err)
	}
	if _, _, ok, _ := FileRoot(st, "/volume1/tenants", "alice"); ok {
		t.Error("a non-member is no tenant account")
	}
	// relative or empty base: refused, never joined to the working directory
	if _, _, ok, err := FileRoot(st, "tenants", "meier.anna"); !ok || kindOf(err) != model.KindUnavailable {
		t.Errorf("relative base: %v %v", ok, err)
	}
	// huber.hans is an admin (all permissions); a user without "files" is refused
	mustApply(t, s, sysadmin, Request{Action: ActUserCreate, Tenant: "huber", Name: "ida", Password: "geheim-geheim-4", Role: RoleUser})
	st, _ = s.State()
	if _, _, ok, err := FileRoot(st, "/volume1/tenants", "huber.ida"); !ok || kindOf(err) != model.KindDenied {
		t.Errorf("ida: %v %v", ok, err)
	}
	off := true
	mustApply(t, s, sysadmin, Request{Action: ActTenantUpdate, Tenant: "meier", Name: "Familie Meier", Disabled: &off})
	st, _ = s.State()
	if _, _, ok, err := FileRoot(st, "/volume1/tenants", "meier.anna"); !ok || kindOf(err) != model.KindDenied {
		t.Errorf("disabled tenant: %v %v", ok, err)
	}
}

func TestActivities(t *testing.T) {
	at := func(m int) string { return time.Date(2026, 12, 1, 10, m, 0, 0, time.UTC).Format(time.RFC3339) }
	entries := []model.AuditEntry{
		{Time: at(1), User: "meier.anna", Action: "tenant.apply", Tenant: "meier", Result: "ok",
			Params: map[string]any{"tenant": map[string]any{"action": "user.create", "name": "dora", "password": "***"}}},
		{Time: at(2), User: "meier.ben", Action: "file.delete", Tenant: "meier", Result: "ok", Params: map[string]any{"share": "mine", "paths": "a.txt, b.txt"}},
		{Time: at(3), User: "huber.hans", Action: "hosting.apply", Tenant: "huber", Result: "ok", Params: map[string]any{"hosting": map[string]any{"action": "site.create", "id": "shop"}}},
		{Time: at(4), User: "alice", Action: "tenant.apply", Tenant: "meier", ActingAs: "admin", Result: "error", Error: "nope",
			Params: map[string]any{"tenant": map[string]any{"action": "user.password", "name": "dora"}}},
		{Time: at(5), User: "alice", Action: "quota.enable", Result: "ok"}, // device level: never part of a tenant view
		{Time: at(6), User: "alice", Action: "tenant.enter", Tenant: "meier", ActingAs: "admin", Result: "ok"},
	}
	out, users := Activities(entries, ActivityFilter{Tenant: "meier", Hide: true})
	if len(out) != 4 || out[0].Action != "tenant.enter" || out[3].Action != "user.create" {
		t.Fatalf("%+v", out)
	}
	if out[3].Kind != "users" || out[3].Target != "dora" || out[1].Kind != "users" || !out[1].Device || out[1].User != "" || out[1].Error != "nope" {
		t.Fatalf("%+v", out)
	}
	if len(users) != 2 || users[0] != "meier.anna" || users[1] != "meier.ben" {
		t.Errorf("users %v (the acting administrator must not appear)", users)
	}
	if out, _ := Activities(entries, ActivityFilter{Tenant: "meier", Hide: true, User: "alice"}); len(out) != 0 {
		t.Errorf("the name of an acting administrator can be probed: %+v", out)
	}
	if out, _ := Activities(entries, ActivityFilter{Tenant: "meier", Kind: "files"}); len(out) != 1 || out[0].Target != "a.txt, b.txt" {
		t.Errorf("files: %+v", out)
	}
	if out, _ := Activities(entries, ActivityFilter{Tenant: "huber"}); len(out) != 1 || out[0].Kind != "sites" || out[0].Action != "site.create" || out[0].Target != "shop" {
		t.Errorf("huber: %+v", out)
	}
	if out, _ := Activities(entries, ActivityFilter{AllTenants: true}); len(out) != 5 {
		t.Errorf("all: %d", len(out))
	}
	from := time.Date(2026, 12, 1, 10, 3, 0, 0, time.UTC)
	if out, _ := Activities(entries, ActivityFilter{Tenant: "meier", From: from}); len(out) != 2 {
		t.Errorf("from: %+v", out)
	}
	if out, _ := Activities(entries, ActivityFilter{Tenant: "meier", To: from}); len(out) != 2 {
		t.Errorf("to: %+v", out)
	}
	if out, _ := Activities(nil, ActivityFilter{Tenant: "meier"}); out == nil || len(out) != 0 {
		t.Error("empty result must be an empty list")
	}
}
