package catalog

import (
	"strings"
	"testing"

	"nasportal/catalog"
)

// The mail server template is deliberately conservative: nothing mail-related is reachable from
// outside the home network, port 25 is never published, secrets are generated, the data folders
// are backed up with the service stopped.
func TestStalwartTemplate(t *testing.T) {
	ts, errs := Load(catalog.Files)
	for _, e := range errs {
		t.Error(e)
	}
	var tp *Template
	for i := range ts {
		if ts[i].Meta.ID == "stalwart" {
			tp = &ts[i]
		}
	}
	if tp == nil {
		t.Fatal("stalwart is not in the catalogue")
	}
	m := tp.Meta
	if !strings.HasPrefix(m.Image, "stalwartlabs/stalwart:v") || strings.HasSuffix(m.Image, ":latest") {
		t.Errorf("image %s", m.Image)
	}
	if m.RunsOn("armv7") || !m.RunsOn("amd64") {
		t.Errorf("arch %v", m.Arch)
	}
	if m.DescriptionEN == "" || m.LongDescription == "" || m.LongDescriptionEN == "" || m.NoticeEN == "" || !m.NeedsAck {
		t.Error("texts (de and en) and the acknowledgement are required")
	}
	// ports: web (gateway), IMAPS and submission bound to the LAN address; never 25
	bound := map[int]string{}
	for _, p := range m.PortList() {
		bound[p.Number] = p.BindEnv
		if p.Number == 25 || p.Number == 143 || p.Number == 110 {
			t.Errorf("port %d must not be published", p.Number)
		}
	}
	for _, p := range []int{993, 587, 465} {
		if bound[p] != "LAN_BIND" {
			t.Errorf("port %d is bound to %q, want LAN_BIND", p, bound[p])
		}
	}
	c := string(tp.Compose)
	for _, s := range []string{`"${LAN_BIND}:993:993/tcp"`, `"${LAN_BIND}:587:587/tcp"`, `"${LAN_BIND}:465:465/tcp"`, `"${WEB_BIND}${WEB_PORT}:8080"`, "mem_limit: 768m"} {
		if !strings.Contains(c, s) {
			t.Errorf("compose.yaml lacks %s", s)
		}
	}
	for _, line := range strings.Split(c, "\n") {
		l := strings.TrimSpace(line)
		if strings.HasPrefix(l, "- \"") && strings.Contains(l, ":25:") {
			t.Errorf("port 25 published: %s", l)
		}
	}
	// every writable folder is listed, so backup and restore points see it
	if strings.Join(m.Folders, ",") != "config,data" || !strings.Contains(c, "./config:/etc/stalwart") || !strings.Contains(c, "./data:/var/lib/stalwart") {
		t.Errorf("folders %v", m.Folders)
	}
	if m.Backup.Quiesce != "stop" {
		t.Errorf("backup quiesce %q", m.Backup.Quiesce)
	}
	// the administrator password is generated and shown once
	var pw *EnvDef
	for i := range m.Env {
		if m.Env[i].Name == "ADMIN_PASSWORD" {
			pw = &m.Env[i]
		}
	}
	if pw == nil || pw.Generate != "password" || !pw.Show || !strings.Contains(c, "admin:${ADMIN_PASSWORD}") {
		t.Errorf("admin password: %+v", pw)
	}
	if m.Customization.SSO != "manual" || m.TenantOK {
		t.Error("sso must be documented as manual, no tenant offer")
	}
}
