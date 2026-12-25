package network

import (
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, rel)
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRead(t *testing.T) {
	root := t.TempDir()
	iface := func(name, idx, state, mac, speed string) {
		b := "sys/class/net/" + name + "/"
		write(t, root, b+"ifindex", idx)
		write(t, root, b+"operstate", state)
		write(t, root, b+"address", mac)
		write(t, root, b+"mtu", "1500")
		write(t, root, b+"speed", speed)
		write(t, root, b+"carrier", "1")
		write(t, root, b+"type", "1")
		write(t, root, b+"statistics/rx_bytes", "1000")
		write(t, root, b+"statistics/tx_bytes", "2000")
	}
	iface("br0", "3", "up", "00:11:32:aa:bb:cc", "-1")
	os.MkdirAll(filepath.Join(root, "sys/class/net/br0/bridge"), 0o755)
	iface("eth0", "2", "up", "00:11:32:aa:bb:cc", "1000")
	os.MkdirAll(filepath.Join(root, "sys/class/net/eth0/device"), 0o755)
	os.MkdirAll(filepath.Join(root, "sys/class/net/eth0/brport"), 0o755)
	os.Symlink("../br0", filepath.Join(root, "sys/class/net/eth0/master"))
	iface("lo", "1", "unknown", "00:00:00:00:00:00", "")
	write(t, root, "sys/class/net/lo/type", "772")
	iface("veth123", "9", "up", "aa", "10000")
	write(t, root, "run/systemd/netif/links/3", "ADMIN_STATE=configured\nNETWORK_FILE=/etc/systemd/network/20-br0.network\n")
	write(t, root, "proc/net/route", "Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\t\tMTU\tWindow\tIRTT\n"+
		"br0\t00000000\t0101A8C0\t0003\t0\t0\t425\t00000000\t0\t0\t0\n"+
		"br0\t0001A8C0\t00000000\t0001\t0\t0\t425\t00FFFFFF\t0\t0\t0\n")
	write(t, root, "proc/net/ipv6_route",
		"00000000000000000000000000000000 00 00000000000000000000000000000000 00 fe800000000000000000000000000001 00000400 00000001 00000000 00000003 br0\n"+
			"00000000000000000000000000000000 00 00000000000000000000000000000000 00 00000000000000000000000000000000 ffffffff 00000001 00000000 00200200 lo\n")
	write(t, root, "etc/resolv.conf", "# generated\nnameserver 127.0.0.53\noptions edns0\nsearch fritz.box\n")
	write(t, root, "run/systemd/resolve/resolv.conf", "nameserver 192.168.1.1\nnameserver fd00::1\n")

	r := New(root, []string{"veth"})
	r.Addrs = func(name string) []string {
		if name == "br0" {
			return []string{"192.168.1.52/24", "fe80::211:32ff:feaa:bbcc/64"}
		}
		return nil
	}
	n := r.Read()
	if len(n.Interfaces) != 2 {
		t.Fatalf("interfaces: %+v", n.Interfaces)
	}
	br, eth := n.Interfaces[0], n.Interfaces[1]
	if br.Name != "br0" || br.Kind != "bridge" || len(br.Ports) != 1 || br.Ports[0] != "eth0" || br.SpeedMbps != 0 ||
		br.NetworkFile != "/etc/systemd/network/20-br0.network" || br.IPv4[0] != "192.168.1.52/24" || len(br.IPv6) != 1 {
		t.Errorf("br0: %+v", br)
	}
	if eth.Name != "eth0" || eth.Kind != "ethernet" || eth.Master != "br0" || eth.SpeedMbps != 1000 || eth.RXBytes != 1000 {
		t.Errorf("eth0: %+v", eth)
	}
	if n.Gateway4 == nil || n.Gateway4.Gateway != "192.168.1.1" || n.Gateway4.Dev != "br0" || n.Gateway4.Metric != 425 {
		t.Errorf("gw4: %+v", n.Gateway4)
	}
	if n.Gateway6 == nil || n.Gateway6.Gateway != "fe80::1" || n.Gateway6.Dev != "br0" {
		t.Errorf("gw6: %+v", n.Gateway6)
	}
	if n.DNS.Resolver != "systemd-resolved" || n.DNS.Search[0] != "fritz.box" || len(n.DNS.Upstream) != 2 {
		t.Errorf("dns: %+v", n.DNS)
	}
}
