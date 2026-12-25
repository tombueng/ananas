package linkspeed

import (
	"os"
	"path/filepath"
	"testing"
)

func iface(t *testing.T, root, name, speed string, extra ...string) {
	t.Helper()
	d := filepath.Join(root, "sys/class/net", name)
	for _, e := range extra {
		if err := os.MkdirAll(filepath.Join(d, e), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	os.MkdirAll(d, 0o755)
	if speed != "" {
		os.WriteFile(filepath.Join(d, "speed"), []byte(speed+"\n"), 0o644)
	}
}

func TestMbps(t *testing.T) {
	root := t.TempDir()
	// eth0 (1 Gbit/s) and a VM's vnet0 in br0; Docker bridge with veth only
	iface(t, root, "eth0", "1000", "device")
	iface(t, root, "vnet0", "10000")
	iface(t, root, "br0", "10000", "bridge", "brif/eth0", "brif/vnet0")
	iface(t, root, "veth1", "10000")
	iface(t, root, "br-docker", "10000", "bridge", "brif/veth1")
	iface(t, root, "eth0.10", "1000", "lower_eth0")
	iface(t, root, "wg0", "")
	iface(t, root, "eth1", "-1", "device")
	iface(t, root, "bond0", "2000", "bonding")
	for name, want := range map[string]int{
		"eth0": 1000, "br0": 1000, "vnet0": 0, "veth1": 0, "br-docker": 0,
		"eth0.10": 1000, "wg0": 0, "eth1": 0, "bond0": 2000, "fehlt": 0, "../x": 0,
	} {
		if got := Mbps(root, name); got != want {
			t.Errorf("%s: %d, want %d", name, got, want)
		}
	}
}
