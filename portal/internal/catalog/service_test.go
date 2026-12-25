package catalog

import (
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"nasportal/catalog"
)

const svcGood = `id = "x"
name = "X"
description = "d"
image = "a/b:1.0"
memory_mb = 512
ports = ["25565/tcp", "19132/udp"]

[service]
kind = "game"

[[service.ports]]
proto = "tcp"
port = 25565
hint = "Java"
hint_en = "Java"

[[service.ports]]
proto = "udp"
port = 19132
`
const svcCompose = "services:\n  x:\n    image: a/b:1.0\n    ports:\n      - \"25565:25565\"\n      - \"19132:19132/udp\"\n"

func loadSvc(meta string) ([]Template, []error) {
	return Load(fstest.MapFS{"x/meta.toml": {Data: []byte(meta)}, "x/compose.yaml": {Data: []byte(svcCompose)}})
}

func TestServiceTemplate(t *testing.T) {
	ts, errs := loadSvc(svcGood)
	if len(ts) != 1 {
		t.Fatalf("good service template rejected: %v", errs)
	}
	a := ts[0].App()
	if a.Service == nil || a.Service.Kind != "game" || len(a.Service.Ports) != 2 {
		t.Fatalf("service in API form: %+v", a.Service)
	}
	if a.WebPort != 0 || a.WebScheme != "" || a.WebPath != "" {
		t.Errorf("a service app has no web address: %d %q %q", a.WebPort, a.WebScheme, a.WebPath)
	}
	// no WEB_BIND/WEB_PORT in .env: the gateway never applies
	for _, e := range ts[0].Meta.Env {
		if e.Name == "WEB_BIND" || e.Name == "WEB_PORT" {
			t.Errorf("service app got %s", e.Name)
		}
	}
}

func TestServiceValidation(t *testing.T) {
	bad := map[string]string{
		"kind":         strings.Replace(svcGood, `kind = "game"`, `kind = "web"`, 1),
		"proto":        strings.Replace(svcGood, `proto = "tcp"`, `proto = "sctp"`, 1),
		"not in ports": strings.Replace(svcGood, `port = 25565`, `port = 25566`, 1),
		"out of range": strings.Replace(svcGood, `port = 19132`, `port = 70000`, 1),
		"no ports":     strings.Split(svcGood, "[[service.ports]]")[0],
		"hint newline": strings.Replace(svcGood, `hint = "Java"`, `hint = "a\nb"`, 1),
		"unknown key":  strings.Replace(svcGood, `kind = "game"`, "kind = \"game\"\nweb = true", 1),
		"duplicate":    svcGood + "\n[[service.ports]]\nproto = \"udp\"\nport = 19132\n",
		"adapter":      svcGood + "\n[customization]\nsso = \"yes\"\nadapter = \"vikunja\"\n",
	}
	bad["web port"] = strings.Replace(svcGood, "ports = [", "web_port = 25565\nweb_scheme = \"http\"\nports = [", 1)
	for name, m := range bad {
		if ts, errs := loadSvc(m); len(ts) != 0 || len(errs) == 0 {
			t.Errorf("%s: accepted", name)
		}
	}
	// without [service] a web port stays mandatory
	plain := strings.Split(svcGood, "[service]")[0]
	if ts, _ := loadSvc(plain); len(ts) != 0 {
		t.Error("a template without web_port and without [service] was accepted")
	}
}

// the embedded game servers: lower bounds only, no fixed counts
func TestEmbeddedServices(t *testing.T) {
	ts, errs := Load(catalog.Files)
	for _, e := range errs {
		t.Error(e)
	}
	games := 0
	seen := map[string]string{}
	for _, tp := range ts {
		m := tp.Meta
		if m.Service == nil {
			continue
		}
		if m.Service.Kind == "game" {
			games++
		}
		if m.LongDescription == "" || m.LongDescriptionEN == "" || m.NoticeEN == "" || m.Notice == "" {
			t.Errorf("%s: long description and notice (de, en) required", m.ID)
		}
		if m.Backup.IsZero() {
			t.Errorf("%s: backup recipe missing", m.ID)
		}
		for _, p := range m.Service.Ports {
			key := p.Proto + "/" + strconv.Itoa(p.Port)
			if other, dup := seen[key]; dup {
				t.Errorf("%s and %s share %s", m.ID, other, key)
			}
			seen[key] = m.ID
		}
	}
	if games < 5 {
		t.Errorf("only %d game servers in the catalogue", games)
	}
}
