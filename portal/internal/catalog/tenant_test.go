package catalog

import (
	"sort"
	"strings"
	"testing"

	"nasportal/catalog"
	"nasportal/internal/model"
)

const okCompose = `services:
  memos:
    image: ghcr.io/usememos/memos:26.11.3
    restart: unless-stopped
    ports:
      - "${WEB_BIND}${WEB_PORT}:5230"
    volumes:
      - ./data:/var/opt/memos
    mem_limit: 384m
`

func TestTenantProblems(t *testing.T) {
	if p := TenantProblems([]byte(okCompose)); len(p) != 0 {
		t.Fatalf("a plain template has problems: %v", p)
	}
	bad := map[string]string{
		"privileged":    "    privileged: true\n",
		"docker socket": "    volumes:\n      - /var/run/docker.sock:/var/run/docker.sock\n",
		"host network":  "    network_mode: host\n",
		"capability":    "    cap_add:\n      - NET_ADMIN\n",
		"device":        "    devices:\n      - /dev/dri:/dev/dri\n",
		"host path":     "    volumes:\n      - /volume1/photo:/photos\n",
		"env host path": "    volumes:\n      - ${DATA_DIR}:/srv\n",
		"parent folder": "    volumes:\n      - ../other:/x\n",
		"bind syntax":   "    volumes:\n      - type: bind\n        source: /etc\n",
		"extra port":    "    ports:\n      - \"53:53/udp\"\n",
		"root user":     "    user: \"0:0\"\n",
		"extra hosts":   "    extra_hosts:\n      - \"host.docker.internal:host-gateway\"\n",
		"pid":           "    pid: host\n",
		"build":         "    build: .\n",
	}
	for name, add := range bad {
		compose := okCompose + add
		if strings.HasPrefix(add, "    volumes:") || strings.HasPrefix(add, "    ports:") {
			// a second key of the same name: replace the harmless one
			compose = strings.Replace(okCompose, "    volumes:\n      - ./data:/var/opt/memos\n", "", 1) + add
			if strings.HasPrefix(add, "    ports:") {
				compose = okCompose + add
			}
		}
		if p := TenantProblems([]byte(compose)); len(p) == 0 {
			t.Errorf("%s: not detected\n%s", name, compose)
		}
	}
	// named volumes and comments are fine
	named := strings.Replace(okCompose, "./data:/var/opt/memos", "memos-data:/var/opt/memos # data", 1)
	if p := TenantProblems([]byte(named)); len(p) != 0 {
		t.Errorf("named volume: %v", p)
	}
}

// The apps that tenants may be offered. Adding one is a decision: it must be listed here, and
// Validate checks the compose file against TenantProblems on every load.
func TestTenantAppAllowList(t *testing.T) {
	ts, errs := Load(catalog.Files)
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	var got []string
	for _, tt := range ts {
		if tt.Meta.TenantOK {
			got = append(got, tt.Meta.ID)
			if p := tt.tenantErrors(); len(p) != 0 {
				t.Errorf("%s: %v", tt.Meta.ID, p)
			}
		}
	}
	sort.Strings(got)
	want := "bytestash cyberchef drawio memos privatebin trilium"
	if strings.Join(got, " ") != want {
		t.Errorf("tenant_ok apps: %v, want %s", got, want)
	}
	var all []model.CatalogApp
	for _, tt := range ts {
		a := tt.App()
		a.RunsHere = true
		all = append(all, a)
	}
	apps := TenantAppsOf(all)
	if len(apps) != 6 {
		t.Fatalf("TenantAppsOf: %d", len(apps))
	}
	for _, a := range apps {
		if a.Installable || a.Status != "available" || a.Name == "" {
			t.Errorf("%+v", a)
		}
	}
}

// tenant_ok on a template that breaks the rules makes the template invalid (it is not offered at all).
func TestTenantOKIsValidated(t *testing.T) {
	ts, _ := Load(catalog.Files)
	var memos Template
	for _, x := range ts {
		if x.Meta.ID == "memos" {
			memos = x
		}
	}
	memos.Compose = append(append([]byte{}, memos.Compose...), []byte("    privileged: true\n")...)
	if err := memos.Validate("memos"); err == nil || !strings.Contains(err.Error(), "tenant_ok") {
		t.Errorf("privileged template with tenant_ok accepted: %v", err)
	}
	memos.Meta.TenantOK = false
	if err := memos.Validate("memos"); err != nil && strings.Contains(err.Error(), "tenant_ok") {
		t.Errorf("tenant rules applied without tenant_ok: %v", err)
	}
}
