package server

import (
	"bufio"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestAdminFlowsMock(t *testing.T) {
	ts, _ := newTestServer(t)
	c := &client{t: t, base: ts.URL}
	c.login("admin", "admin")
	h := map[string]string{csrfHeader: c.csrf, "Origin": ts.URL}
	post := func(path, body string) (*http.Response, map[string]any) {
		if body == "" {
			body = "{}"
		}
		return c.do("POST", path, body, h)
	}

	// accounts
	if r, m := c.do("GET", "/api/accounts", "", nil); r.StatusCode != 200 || m["me"] != "admin" || m["next_uid"].(float64) != 1033 {
		t.Fatalf("accounts: %d %v", r.StatusCode, m)
	}
	if r, _ := post("/api/accounts/users", `{"name":"anna","full_name":"Anna","password":"lang-genug-123","groups":["familie"],"ssh":false}`); r.StatusCode != 200 {
		t.Fatalf("create user: %d", r.StatusCode)
	}
	if r, _ := post("/api/accounts/users", `{"name":"bert","password":"kurz"}`); r.StatusCode != 400 {
		t.Fatalf("weak password: %d", r.StatusCode)
	}
	if r, m := post("/api/accounts/users/admin/lock", `{"lock":true}`); r.StatusCode != 403 {
		t.Fatalf("self lock must be refused: %d %v", r.StatusCode, m)
	}
	if r, _ := post("/api/accounts/users/anna/delete", `{"confirm":"Anna"}`); r.StatusCode != 400 {
		t.Fatalf("wrong confirmation: %d", r.StatusCode)
	}
	if r, _ := post("/api/accounts/users/anna/delete", `{"confirm":"anna"}`); r.StatusCode != 200 {
		t.Fatalf("delete: %d", r.StatusCode)
	}
	// without CSRF nothing happens
	if r, _ := c.do("POST", "/api/accounts/groups", `{"name":"x"}`, nil); r.StatusCode != 403 {
		t.Fatalf("csrf: %d", r.StatusCode)
	}

	// shares: management needs the migration first
	if r, _ := post("/api/shares/create", `{"spec":{"name":"fotos","browseable":true}}`); r.StatusCode != 400 {
		t.Fatalf("create before migration: %d", r.StatusCode)
	}
	if r, _ := post("/api/shares/migrate", ""); r.StatusCode != 200 {
		t.Fatalf("migrate: %d", r.StatusCode)
	}
	if r, m := post("/api/shares/create", `{"spec":{"name":"fotos","comment":"Fotos","browseable":true,"shadow_copy":true},"acl":[{"type":"group","name":"familie","perm":"rw"}]}`); r.StatusCode != 200 {
		t.Fatalf("create share: %d %v", r.StatusCode, m)
	}
	if r, m := post("/api/shares/fotos/update", `{"spec":{"name":"fotos","comment":"Bilder","browseable":false,"recycle":true}}`); r.StatusCode != 200 {
		t.Fatalf("update share: %d %v", r.StatusCode, m)
	}
	_, sh := c.do("GET", "/api/shares", "", nil)
	found := false
	for _, x := range sh["shares"].([]any) {
		m := x.(map[string]any)
		if m["name"] == "fotos" {
			found = true
			if m["comment"] != "Bilder" || m["browseable"] != false || m["recycle"] != true || m["shadow_copy"] != false {
				t.Fatalf("fotos: %v", m)
			}
		}
	}
	if !found {
		t.Fatal("new share not listed")
	}
	if r, _ := post("/api/shares/homes/remove", ""); r.StatusCode != 403 {
		t.Fatalf("remove homes: %d", r.StatusCode)
	}
	r, m := post("/api/shares/share/acl", `{"acl":[{"type":"group","name":"users","perm":"rw"}],"recursive":true}`)
	if r.StatusCode != 200 || m["job"] == "" {
		t.Fatalf("acl job: %d %v", r.StatusCode, m)
	}
	job := m["job"].(string)

	// job events stream until done
	req, _ := http.NewRequest("GET", ts.URL+"/api/jobs/"+job+"/events", nil)
	req.Header.Set("Cookie", cookieName+"="+c.cookie)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		lines := 0
		for sc.Scan() {
			if strings.HasPrefix(sc.Text(), "event: lines") {
				lines++
			}
			if strings.HasPrefix(sc.Text(), "event: done") {
				done <- "ok"
				return
			}
		}
		done <- "eof"
	}()
	select {
	case v := <-done:
		if v != "ok" {
			t.Fatal("stream ended without done")
		}
	case <-time.After(15 * time.Second):
		t.Fatal("job stream did not finish")
	}
	resp.Body.Close()

	// snapshots
	if r, _ := c.do("GET", "/api/snapshots/browse?snapshot=../etc&path=", "", nil); r.StatusCode != 400 {
		t.Fatalf("bad snapshot: %d", r.StatusCode)
	}
	// tasks, system, stacks, storage
	if r, _ := post("/api/tasks/ssh.service/run", ""); r.StatusCode != 400 {
		t.Fatalf("task not in list: %d", r.StatusCode)
	}
	if r, _ := post("/api/tasks/btrbk.timer/run", ""); r.StatusCode != 200 {
		t.Fatalf("task run: %d", r.StatusCode)
	}
	if r, _ := post("/api/system/reboot-time", `{"time":"25:00"}`); r.StatusCode != 400 {
		t.Fatalf("bad time: %d", r.StatusCode)
	}
	if r, _ := post("/api/system/power", `{"action":"halt"}`); r.StatusCode != 400 {
		t.Fatalf("bad power action: %d", r.StatusCode)
	}
	if r, m := c.do("GET", "/api/stacks", "", nil); r.StatusCode != 200 || len(m["stacks"].([]any)) < 5 {
		t.Fatalf("stacks: %d %v", r.StatusCode, m)
	}
	if r, _ := post("/api/stacks/paperless/rm", ""); r.StatusCode != 400 {
		t.Fatalf("stack rm: %d", r.StatusCode)
	}
	if r, _ := post("/api/storage/smart-test", `{"device":"/dev/sda1","kind":"short"}`); r.StatusCode != 400 {
		t.Fatalf("smart partition: %d", r.StatusCode)
	}

	// change log: actions above are there, passwords are not
	r, m = c.do("GET", "/api/audit?lines=100", "", nil)
	if r.StatusCode != 200 {
		t.Fatal(r.StatusCode)
	}
	entries := m["entries"].([]any)
	if len(entries) < 10 {
		t.Fatalf("audit entries: %d", len(entries))
	}
	for _, e := range entries {
		em := e.(map[string]any)
		if em["user"] != "admin" {
			t.Fatalf("audit user: %v", em)
		}
		if strings.Contains(strings.ToLower(strings.Join([]string{toString(em["params"])}, "")), "lang-genug") {
			t.Fatal("password in audit log")
		}
	}
}

func toString(v any) string {
	if m, ok := v.(map[string]any); ok {
		var b strings.Builder
		for k, x := range m {
			b.WriteString(k + "=" + toString(x) + ";")
		}
		return b.String()
	}
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}
