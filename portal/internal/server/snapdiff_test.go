package server

import (
	"strings"
	"testing"
	"time"
)

var snapdiffPatterns = []string{"GET /api/snapshots/changes", "GET /api/snapshots/changes/{to}", "POST /api/snapshots/changes/compute"}

func TestSnapdiffAPI(t *testing.T) {
	ts, _ := newTenantServer(t, true)
	anon := &client{t: t, base: ts.URL}
	if r, _ := anon.do("GET", "/api/snapshots/changes", "", nil); r.StatusCode != 401 {
		t.Fatalf("without session: %d", r.StatusCode)
	}
	adm := login(t, ts, "admin", "admin")
	r, m := adm.do("GET", "/api/snapshots/changes?group=share", "")
	if r.StatusCode != 200 {
		t.Fatalf("summary: %d %v", r.StatusCode, m)
	}
	g := m["groups"].([]any)[0].(map[string]any)
	pairs := g["pairs"].([]any)
	if g["group"] != "share" || g["total"].(float64) < 20 || len(pairs) != int(g["total"].(float64))+1 {
		t.Fatalf("group: %v", g)
	}
	newest := pairs[0].(map[string]any)
	sum := newest["summary"].(map[string]any)
	if newest["state"] != "ready" || sum["counts"].(map[string]any)["created"].(float64) != 3 || sum["items"] != nil {
		t.Fatalf("newest pair: %v", newest)
	}
	to := newest["to"].(string)

	r, m = adm.do("GET", "/api/snapshots/changes/"+to+"?kind=created&limit=2", "")
	if r.StatusCode != 200 || m["total"].(float64) != 3 || len(m["items"].([]any)) != 2 {
		t.Fatalf("detail: %d %v", r.StatusCode, m)
	}
	r, m = adm.do("GET", "/api/snapshots/changes/"+to+"?q=nichts-passt", "")
	if r.StatusCode != 200 || m["total"].(float64) != 0 {
		t.Errorf("search: %d %v", r.StatusCode, m)
	}
	var warn map[string]any
	for _, p := range pairs {
		if s, ok := p.(map[string]any)["summary"].(map[string]any); ok {
			for _, f := range s["flags"].([]any) {
				if f == "mass_delete" {
					warn = s
				}
			}
		}
	}
	if warn == nil {
		t.Error("the demo data has no mass deletion")
	}
	for _, bad := range []string{"..%2Fetc", "share", "nope.20261201T0100"} {
		if r, _ := adm.do("GET", "/api/snapshots/changes/"+bad, ""); r.StatusCode != 404 && r.StatusCode != 400 {
			t.Errorf("name %q: %d", bad, r.StatusCode)
		}
	}
	if r, _ := adm.do("GET", "/api/snapshots/changes?group=../etc", ""); r.StatusCode != 404 {
		t.Errorf("group: %d", r.StatusCode)
	}
	if r, _ := adm.do("GET", "/api/snapshots/changes/"+to+"?from=share.20200101T0000", ""); r.StatusCode != 400 {
		t.Errorf("from: %d", r.StatusCode)
	}
	r, m = adm.do("POST", "/api/snapshots/changes/compute", `{"group":"photo"}`)
	if r.StatusCode != 200 || m["groups"].([]any)[0].(map[string]any)["group"] != "photo" {
		t.Errorf("compute: %d %v", r.StatusCode, m)
	}
	if r, _ := adm.do("POST", "/api/snapshots/changes/compute", `{"group":"nope"}`); r.StatusCode != 404 {
		t.Errorf("compute unknown: %d", r.StatusCode)
	}
	if r, _ := adm.client.do("POST", "/api/snapshots/changes/compute", `{"group":"share"}`, nil); r.StatusCode != 403 {
		t.Errorf("without CSRF header: %d", r.StatusCode)
	}

	r, m = adm.do("GET", "/api/snapshots?changes=1", "")
	if r.StatusCode != 200 {
		t.Fatalf("list: %d", r.StatusCode)
	}
	var withChange, without int
	for _, gg := range m["groups"].([]any) {
		grp := gg.(map[string]any)
		if grp["changes"] == nil {
			t.Errorf("group %v has no progress", grp["name"])
		}
		for _, s := range grp["snapshots"].([]any) {
			if s.(map[string]any)["change"] != nil {
				withChange++
			} else {
				without++
			}
		}
	}
	if withChange == 0 || without != 0 {
		t.Errorf("changes in the list: %d with, %d without", withChange, without)
	}
	_, plain := adm.do("GET", "/api/snapshots", "")
	if plain["groups"].([]any)[0].(map[string]any)["snapshots"].([]any)[0].(map[string]any)["change"] != nil {
		t.Error("changes without asking")
	}
}

func TestSnapdiffProgressGrows(t *testing.T) {
	ts, _ := newTenantServer(t, true)
	adm := login(t, ts, "admin", "admin")
	computed := func() (float64, float64) {
		_, m := adm.do("GET", "/api/snapshots/changes?group=music", "")
		g := m["groups"].([]any)[0].(map[string]any)
		return g["computed"].(float64), g["total"].(float64)
	}
	c1, total := computed()
	time.Sleep(1700 * time.Millisecond)
	c2, _ := computed()
	if c1 >= total || c2 <= c1 {
		t.Errorf("progress %v -> %v of %v", c1, c2, total)
	}
}

func TestSnapdiffClosedToTenants(t *testing.T) {
	ts, s := newTenantServer(t, true)
	have := map[string]bool{}
	for _, p := range s.Routes() {
		have[p] = true
	}
	for _, p := range snapdiffPatterns {
		if !have[p] {
			t.Errorf("route %s is not registered", p)
		}
		if _, ok := tenantRoutes[p]; ok {
			t.Errorf("%s is on the tenant allow-list", p)
		}
	}
	for _, who := range []struct{ user, pw string }{{"meier.ben", pwBen}, {"meier.anna", pwAnna}} {
		c := login(t, ts, who.user, who.pw)
		for _, p := range snapdiffPatterns {
			m, path := pathOf(p)
			path = strings.ReplaceAll(path, "/x", "/share.20261201T0100")
			if r, _ := c.do(m, path, `{"group":"share"}`); r.StatusCode != 403 {
				t.Errorf("%s %s %s: %d", who.user, m, path, r.StatusCode)
			}
		}
		if r, _ := c.do("GET", "/api/snapshots?changes=1", ""); r.StatusCode != 403 {
			t.Errorf("%s list: %d", who.user, r.StatusCode)
		}
	}
	adm := login(t, ts, "admin", "admin")
	if r, _ := adm.do("POST", "/api/tenants/meier/enter", ""); r.StatusCode != 200 {
		t.Fatal("enter")
	}
	if r, _ := adm.do("GET", "/api/snapshots/changes", ""); r.StatusCode != 403 {
		t.Errorf("acting in a tenant: %d", r.StatusCode)
	}
}

func TestWithChangesDoesNotTouchTheCache(t *testing.T) {
	ts, _ := newTenantServer(t, true)
	adm := login(t, ts, "admin", "admin")
	adm.do("GET", "/api/snapshots?changes=1", "")
	_, plain := adm.do("GET", "/api/snapshots", "")
	for _, gg := range plain["groups"].([]any) {
		if gg.(map[string]any)["changes"] != nil {
			t.Error("progress leaked into the plain list")
		}
	}
}
