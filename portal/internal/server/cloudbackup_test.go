package server

import (
	"strings"
	"testing"
)

func TestCloudBackupAPI(t *testing.T) {
	ts, _ := newTestServer(t)
	c := &client{t: t, base: ts.URL}
	if r, _ := c.do("GET", "/api/cloud-backup", "", nil); r.StatusCode != 401 {
		t.Fatalf("without session: %d", r.StatusCode)
	}
	c.login("admin", "admin")
	h := map[string]string{csrfHeader: c.csrf}

	r, m := c.do("GET", "/api/cloud-backup", "", nil)
	if r.StatusCode != 200 || m["configured"] == true || len(m["candidates"].([]any)) == 0 || m["job"] != "cloud" {
		t.Fatalf("overview: %d %v", r.StatusCode, m)
	}
	const bodyTpl = `{"settings":{"provider":"b2","region":"us-west-004","bucket":"BUCKET","sources":["/volume1/homes"]},"credentials":{"access_key":"KEY","secret_key":"SECRETKEY-abcdef0123456789"}}`
	body := func(bucket, key string) string {
		return strings.NewReplacer("BUCKET", bucket, `"KEY"`, `"`+key+`"`).Replace(bodyTpl)
	}
	if r, _ := c.do("POST", "/api/cloud-backup/test", body("nas-backup", "KEYID0001"), nil); r.StatusCode != 403 {
		t.Fatalf("csrf: %d", r.StatusCode)
	}
	r, m = c.do("POST", "/api/cloud-backup/test", body("nas-backup", "KEYID0001"), h)
	if r.StatusCode != 200 || m["result"] != "new" || r.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("test: %d %v %v", r.StatusCode, m, r.Header)
	}
	if _, m = c.do("POST", "/api/cloud-backup/test", body("no-such-bucket", "KEYID0001"), h); m["result"] != "bucket" {
		t.Fatalf("bucket: %v", m)
	}
	if _, m = c.do("POST", "/api/cloud-backup/test", body("nas-backup", "BADKEY"), h); m["result"] != "auth" {
		t.Fatalf("auth: %v", m)
	}
	if r, _ := c.do("POST", "/api/cloud-backup/test", strings.Replace(body("nas-backup", "KEYID0001"), `"b2"`, `"b2","endpoint":"http://x.example.org"`, 1), h); r.StatusCode != 400 {
		t.Fatalf("http endpoint: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/cloud-backup/setup", body("Bad/Bucket", "KEYID0001"), h); r.StatusCode != 400 {
		t.Fatalf("bucket name: %d", r.StatusCode)
	}
	r, m = c.do("POST", "/api/cloud-backup/setup", body("nas-backup", "KEYID0001"), h)
	if r.StatusCode != 200 || m["state"] != "created" || m["repo_password"] == "" || r.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("setup: %d %v", r.StatusCode, m)
	}
	r, m = c.do("GET", "/api/cloud-backup", "", nil)
	if m["configured"] != true || strings.Contains(toJSON(m), "SECRETKEY") || strings.Contains(toJSON(m), "KEYID0001") {
		t.Fatalf("overview after setup: %v", m)
	}
	if r, _ := c.do("POST", "/api/cloud-backup/sizes", `{"paths":["/volume1/homes"]}`, h); r.StatusCode != 200 {
		t.Fatalf("sizes: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/cloud-backup/sizes", `{"paths":["/etc"]}`, h); r.StatusCode != 400 {
		t.Fatalf("sizes outside: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/cloud-backup/run", `{}`, h); r.StatusCode != 200 {
		t.Fatalf("run: %d", r.StatusCode)
	}
	if r, _ := c.do("POST", "/api/cloud-backup/disable", `{"forget":false}`, h); r.StatusCode != 200 {
		t.Fatalf("disable: %d", r.StatusCode)
	}
	if _, m = c.do("GET", "/api/cloud-backup", "", nil); m["configured"] == true {
		t.Fatalf("still configured: %v", m)
	}
}
