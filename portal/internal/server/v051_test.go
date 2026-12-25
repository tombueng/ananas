package server

import (
	"strings"
	"testing"
)

func TestSetupChecklist(t *testing.T) {
	ts, _ := newTestServer(t)
	c := &client{t: t, base: ts.URL}
	c.login("admin", "admin")
	h := map[string]string{csrfHeader: c.csrf, "Origin": ts.URL}
	r, m := c.do("GET", "/api/getting-started", "", nil)
	if r.StatusCode != 200 || m["total"].(float64) != 9 {
		t.Fatalf("setup: %d %v", r.StatusCode, m)
	}
	items := map[string]map[string]any{}
	for _, x := range m["items"].([]any) {
		it := x.(map[string]any)
		items[it["id"].(string)] = it
		if it["title"] == "" || it["title_en"] == "" || it["key"] != "setup."+it["id"].(string) || it["checked"].(float64) == 0 {
			t.Errorf("incomplete item %v", it)
		}
	}
	host := strings.Split(strings.TrimPrefix(ts.URL, "http://"), ":")[0]
	if items["notifications"]["done"] != true || items["totp"]["done"] != false || items["dockge"]["unknown"] != true || items["arcane"]["done"] != true ||
		items["certificate"]["done"] != true || items["offsite_backup"]["done"] != true ||
		items["immich"]["link"] != "http://"+host+":2283/" || items["immich"]["external"] != true || items["totp"]["link"] != "/account" {
		t.Fatalf("items: %v", dump(items))
	}
	if r, _ := c.do("POST", "/api/getting-started/immich/hide", "{}", h); r.StatusCode != 200 {
		t.Fatalf("hide: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/getting-started/nope/hide", "{}", h); r.StatusCode != 404 {
		t.Fatalf("unknown id: %d", r.StatusCode)
	}
	_, m = c.do("GET", "/api/getting-started", "", nil)
	for _, x := range m["items"].([]any) {
		if it := x.(map[string]any); it["id"] == "immich" && it["hidden"] != true {
			t.Fatalf("not hidden: %v", it)
		}
	}
	if m["hidden"].(float64) != 1 {
		t.Fatalf("hidden count %v", m["hidden"])
	}
	c.do("POST", "/api/getting-started/immich/show", "{}", h)
	setupTOTP(t, c, h)
	_, m = c.do("GET", "/api/getting-started", "", nil)
	for _, x := range m["items"].([]any) {
		it := x.(map[string]any)
		if it["id"] == "totp" && it["done"] != true || it["id"] == "immich" && it["hidden"] != false {
			t.Fatalf("after setup: %v", it)
		}
	}
	if r, _ := c.do("POST", "/api/getting-started/immich/hide", "{}", nil); r.StatusCode != 403 {
		t.Fatalf("without CSRF: %d", r.StatusCode)
	}
}
