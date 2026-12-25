// Package linkspeed reports the real link speed of a network interface.
//
// The kernel reports a made-up speed for virtual interfaces (bridges, veth,
// tap/vnet say 10000 Mbit/s). A bridge, VLAN or macvlan therefore takes the
// speed of its physical ports; other virtual interfaces have none (0).
package linkspeed

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Mbps returns the link speed of interface name in Mbit/s, or 0 if unknown.
// root is the file system root ("/" normally, a test directory in tests).
func Mbps(root, name string) int {
	return mbps(filepath.Join(root, "sys/class/net"), name, 0)
}

func mbps(net, name string, depth int) int {
	if depth > 4 || name == "" || strings.ContainsAny(name, "/") {
		return 0
	}
	dir := filepath.Join(net, name)
	switch {
	case exists(dir, "device"), exists(dir, "bonding"):
		// physical port, or a bond (the kernel sums its active ports)
		return speed(dir)
	case exists(dir, "bridge"):
		return bestPort(net, filepath.Join(dir, "brif"), "", depth)
	}
	// VLAN, macvlan & co.: the interface they sit on
	if n := bestPort(net, dir, "lower_", depth); n > 0 {
		return n
	}
	return 0
}

// besterPort: highest speed among the entries of dir (optionally only those
// starting with prefix, which is cut off to get the interface name).
func bestPort(net, dir, prefix string, depth int) int {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	best := 0
	for _, e := range entries {
		n, ok := strings.CutPrefix(e.Name(), prefix)
		if !ok || (prefix == "" && e.Name() == "") {
			continue
		}
		if s := mbps(net, n, depth+1); s > best {
			best = s
		}
	}
	return best
}

func speed(dir string) int {
	b, err := os.ReadFile(filepath.Join(dir, "speed"))
	if err != nil {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || n <= 0 || n == 65535 { // 65535 = SPEED_UNKNOWN on some drivers
		return 0
	}
	return n
}

func exists(dir, name string) bool {
	_, err := os.Lstat(filepath.Join(dir, name))
	return err == nil
}
