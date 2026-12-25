package netedit

import (
	"strings"
	"testing"

	"nasportal/internal/model"
)

const br0 = `# Brücke für NAS, HA-VM und macvlan
[Match]
Name=br0

[Network]
Address=192.168.1.52/24
Gateway=192.168.1.1
DNS=192.168.1.1
Address=fd00::52/64
IPv6AcceptRA=yes
LinkLocalAddressing=yes

[DHCPv4]
UseDomains=yes
`

func TestReadRender(t *testing.T) {
	s, ok, reason := Read(br0)
	if !ok || s.Mode != "static" || s.Address != "192.168.1.52/24" || s.Gateway != "192.168.1.1" || len(s.DNS) != 1 {
		t.Fatalf("read: %+v %v %s", s, ok, reason)
	}
	n := model.NetSettings{Mode: "static", Address: "192.168.1.60/24", Gateway: "192.168.1.1",
		DNS: []string{"192.168.1.1", "9.9.9.9"}, Hostname: "nas", MTU: 9000}
	out := Render(br0, n)
	for _, want := range []string{"# Brücke für NAS", "Name=br0", "Address=192.168.1.60/24\nGateway=192.168.1.1\nDNS=192.168.1.1\nDNS=9.9.9.9\n",
		"Address=fd00::52/64", "IPv6AcceptRA=yes", "[DHCPv4]\nUseDomains=yes", "[Link]\nMTUBytes=9000"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	if strings.Contains(out, "192.168.1.52") {
		t.Error("old address left")
	}
	back, ok, _ := Read(out)
	if !ok || back.Address != n.Address || back.MTU != 9000 || len(back.DNS) != 2 {
		t.Fatalf("round trip %+v", back)
	}
	// idempotent
	if Render(out, n) != out {
		t.Error("render not idempotent")
	}
	// DHCP and back
	d := Render(br0, model.NetSettings{Mode: "dhcp", DNS: []string{}})
	if ds, _, _ := Read(d); ds.Mode != "dhcp" || strings.Contains(d, "Address=192.168.1.52") || !strings.Contains(d, "Address=fd00::52/64") {
		t.Fatalf("dhcp:\n%s", d)
	}
	// MTU removed again
	if strings.Contains(Render(out, model.NetSettings{Mode: "static", Address: "192.168.1.60/24", Gateway: "192.168.1.1"}), "MTUBytes") {
		t.Error("MTU not removed")
	}
	if got := RenderMTU("[Match]\nName=eth0\n\n[Network]\nBridge=br0\n", 9000); !strings.Contains(got, "[Link]\nMTUBytes=9000\n") || ReadMTU(got) != 9000 {
		t.Errorf("port file:\n%s", got)
	}
}

func TestReadUnsupported(t *testing.T) {
	for _, txt := range []string{
		"[Network]\nDHCP=no\n[Address]\nAddress=192.168.1.52/24\n",
		"[Network]\nAddress=192.168.1.52/24\nAddress=10.0.0.2/8\n",
		"[Network]\nDHCP=no\n",
		"[Network]\nAddress=192.168.1.52/24\n[Route]\nGateway=192.168.1.1\n",
	} {
		if _, ok, reason := Read(txt); ok || reason == "" {
			t.Errorf("accepted:\n%s", txt)
		}
	}
}

func TestValidate(t *testing.T) {
	good := model.NetSettings{Mode: "static", Address: "192.168.1.52/24", Gateway: "192.168.1.1", DNS: []string{"192.168.1.1", "2a00:1::1"}, Hostname: "NAS1"}
	n, err := Validate(good)
	if err != nil || n.Hostname != "nas1" {
		t.Fatalf("%v %+v", err, n)
	}
	bad := []model.NetSettings{
		{Mode: "static", Address: "192.168.1.52", Gateway: "192.168.1.1", Hostname: "nas"},      // no prefix
		{Mode: "static", Address: "192.168.1.0/24", Gateway: "192.168.1.1", Hostname: "nas"},    // network address
		{Mode: "static", Address: "192.168.1.255/24", Gateway: "192.168.1.1", Hostname: "nas"},  // broadcast
		{Mode: "static", Address: "192.168.1.52/24", Gateway: "192.168.179.1", Hostname: "nas"}, // gateway outside
		{Mode: "static", Address: "192.168.1.52/24", Gateway: "192.168.1.52", Hostname: "nas"},  // gateway = address
		{Mode: "static", Address: "192.168.1.52/24", Gateway: "", Hostname: "nas"},              // no gateway
		{Mode: "static", Address: "", Gateway: "192.168.1.1", Hostname: "nas"},                  // no address
		{Mode: "static", Address: "127.0.0.2/8", Gateway: "127.0.0.1", Hostname: "nas"},         // loopback
		{Mode: "static", Address: "192.168.1.52/31", Gateway: "192.168.1.53", Hostname: "nas"},  // /31
		{Mode: "static", Address: "fd00::2/64", Gateway: "fd00::1", Hostname: "nas"},            // IPv6
		{Mode: "dhcp", Address: "192.168.1.52/24", Hostname: "nas"},                             // address with DHCP
		{Mode: "static", Address: "192.168.1.52/24", Gateway: "192.168.1.1", Hostname: "-nas"},  // hostname
		{Mode: "static", Address: "192.168.1.52/24", Gateway: "192.168.1.1", Hostname: "n_a s"}, // hostname
		{Mode: "static", Address: "192.168.1.52/24", Gateway: "192.168.1.1", Hostname: "nas", MTU: 100},
		{Mode: "static", Address: "192.168.1.52/24", Gateway: "192.168.1.1", Hostname: "nas", DNS: []string{"x"}},
		{Mode: "static", Address: "192.168.1.52/24", Gateway: "192.168.1.1", Hostname: "nas", DNS: []string{"127.0.0.53"}},
		{Mode: "manual", Hostname: "nas"},
	}
	for i, b := range bad {
		if _, err := Validate(b); model.KindOf(err) != model.KindInvalid {
			t.Errorf("case %d accepted: %+v", i, b)
		}
	}
	if _, err := Validate(model.NetSettings{Mode: "dhcp", Hostname: "nas"}); err != nil {
		t.Fatal(err)
	}
}

func TestHostsAndDiff(t *testing.T) {
	h := "127.0.0.1\tlocalhost\n127.0.1.1\tnas1.fritz.box nas1\n::1 localhost ip6-localhost\n"
	got := RenderHosts(h, "nas1", "nas")
	if !strings.Contains(got, "127.0.1.1\tnas.fritz.box\tnas\n") || !strings.Contains(got, "127.0.0.1\tlocalhost") {
		t.Fatalf("hosts:\n%s", got)
	}
	d := Diff("22-br0.network", "a\nb\nc\n", "a\nx\nc\nd\n")
	if !strings.Contains(d, "-b\n+x\n c\n+d\n") || Diff("f", "x\n", "x\n") != "" {
		t.Fatalf("diff:\n%s", d)
	}
}
