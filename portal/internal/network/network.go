// Package network describes interfaces, default routes and DNS from /sys,
// /proc, /etc/resolv.conf and systemd-networkd state files. No root needed,
// nothing is changed.
package network

import (
	"encoding/hex"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"nasportal/internal/linkspeed"
	"nasportal/internal/model"
)

// Reader reads below Root ("/" normally). Addrs is replaceable for tests.
type Reader struct {
	Root  string
	Hide  []string
	Addrs func(name string) []string
}

func New(root string, hide []string) *Reader {
	return &Reader{Root: root, Hide: hide, Addrs: systemAddrs}
}

func systemAddrs(name string) []string {
	ifc, err := net.InterfaceByName(name)
	if err != nil {
		return nil
	}
	as, err := ifc.Addrs()
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(as))
	for _, a := range as {
		out = append(out, a.String())
	}
	return out
}

func (r *Reader) read(rel string) string {
	b, err := os.ReadFile(filepath.Join(r.Root, rel))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func (r *Reader) exists(rel string) bool {
	_, err := os.Lstat(filepath.Join(r.Root, rel))
	return err == nil
}

func (r *Reader) hidden(name string) bool {
	for _, p := range r.Hide {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// Read collects everything for /api/network.
func (r *Reader) Read() model.Network {
	n := model.Network{Interfaces: []model.NetInterface{}}
	n.Hostname, _ = os.Hostname()
	if h := r.read("etc/hostname"); h != "" && n.Hostname == "" {
		n.Hostname = h
	}
	entries, _ := os.ReadDir(filepath.Join(r.Root, "sys/class/net"))
	for _, e := range entries {
		name := e.Name()
		if r.hidden(name) {
			continue
		}
		base := "sys/class/net/" + name + "/"
		i := model.NetInterface{Name: name, State: r.read(base + "operstate"), MAC: r.read(base + "address"),
			Carrier: r.read(base+"carrier") == "1", IPv4: []string{}, IPv6: []string{}}
		i.Index, _ = strconv.Atoi(r.read(base + "ifindex"))
		i.MTU, _ = strconv.Atoi(r.read(base + "mtu"))
		i.SpeedMbps = linkspeed.Mbps(r.Root, name)
		i.RXBytes, _ = strconv.ParseUint(r.read(base+"statistics/rx_bytes"), 10, 64)
		i.TXBytes, _ = strconv.ParseUint(r.read(base+"statistics/tx_bytes"), 10, 64)
		switch {
		case r.read(base+"type") == "772":
			i.Kind = "loopback"
		case r.exists(base + "bridge"):
			i.Kind = "bridge"
		case r.exists(base + "wireless"):
			i.Kind = "wireless"
		case r.exists(base + "device"):
			i.Kind = "ethernet"
		default:
			i.Kind = "virtual"
		}
		if r.exists(base + "brport") {
			if l, err := os.Readlink(filepath.Join(r.Root, base+"master")); err == nil {
				i.Master = filepath.Base(l)
			}
		}
		if i.Kind == "loopback" {
			continue
		}
		for _, a := range r.Addrs(name) {
			if strings.Contains(a, ":") {
				i.IPv6 = append(i.IPv6, a)
			} else {
				i.IPv4 = append(i.IPv4, a)
			}
		}
		if i.Index > 0 {
			i.NetworkFile = networkdFile(r.read("run/systemd/netif/links/" + strconv.Itoa(i.Index)))
		}
		n.Interfaces = append(n.Interfaces, i)
	}
	pos := map[string]int{}
	for idx, i := range n.Interfaces {
		pos[i.Name] = idx
	}
	for _, i := range n.Interfaces {
		if j, ok := pos[i.Master]; ok && i.Master != "" {
			n.Interfaces[j].Ports = append(n.Interfaces[j].Ports, i.Name)
		}
	}
	// bridges first, then their ports, then the rest
	sort.SliceStable(n.Interfaces, func(a, b int) bool { return order(n.Interfaces[a]) < order(n.Interfaces[b]) })
	n.Gateway4 = DefaultRoute4(r.read("proc/net/route"))
	n.Gateway6 = DefaultRoute6(r.read("proc/net/ipv6_route"))
	n.DNS = ParseResolv(r.read("etc/resolv.conf"))
	if n.DNS.Resolver == "systemd-resolved" {
		n.DNS.Upstream = ParseResolv(r.read("run/systemd/resolve/resolv.conf")).Servers
	}
	return n
}

func order(i model.NetInterface) string {
	switch {
	case i.Kind == "bridge":
		return "0" + i.Name
	case i.Master != "":
		return "0" + i.Master + "~" + i.Name
	case i.State == "up":
		return "1" + i.Name
	}
	return "2" + i.Name
}

func networkdFile(state string) string {
	for _, l := range strings.Split(state, "\n") {
		if v, ok := strings.CutPrefix(l, "NETWORK_FILE="); ok {
			return v
		}
	}
	return ""
}

// DefaultRoute4 finds the IPv4 default route with the lowest metric in /proc/net/route.
func DefaultRoute4(data string) *model.Route {
	var best *model.Route
	for _, line := range strings.Split(data, "\n")[1:] {
		f := strings.Fields(line)
		if len(f) < 8 || f[1] != "00000000" || f[7] != "00000000" {
			continue
		}
		gw, err := hex.DecodeString(f[2])
		if err != nil || len(gw) != 4 {
			continue
		}
		metric, _ := strconv.Atoi(f[6])
		rt := &model.Route{Gateway: net.IPv4(gw[3], gw[2], gw[1], gw[0]).String(), Dev: f[0], Metric: metric}
		if best == nil || rt.Metric < best.Metric {
			best = rt
		}
	}
	return best
}

// DefaultRoute6 finds the IPv6 default route (::/0 with a next hop) in /proc/net/ipv6_route.
func DefaultRoute6(data string) *model.Route {
	var best *model.Route
	zero := strings.Repeat("0", 32)
	for _, line := range strings.Split(data, "\n") {
		f := strings.Fields(line)
		if len(f) < 10 || f[0] != zero || f[1] != "00" || f[4] == zero || f[9] == "lo" {
			continue
		}
		b, err := hex.DecodeString(f[4])
		if err != nil || len(b) != 16 {
			continue
		}
		m, _ := strconv.ParseInt(f[5], 16, 64)
		rt := &model.Route{Gateway: net.IP(b).String(), Dev: f[9], Metric: int(m)}
		if best == nil || rt.Metric < best.Metric {
			best = rt
		}
	}
	return best
}

// ParseResolv reads nameserver and search lines.
func ParseResolv(data string) model.DNSInfo {
	d := model.DNSInfo{Servers: []string{}}
	for _, line := range strings.Split(data, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || strings.HasPrefix(f[0], "#") {
			continue
		}
		switch f[0] {
		case "nameserver":
			d.Servers = append(d.Servers, f[1])
			if f[1] == "127.0.0.53" || f[1] == "127.0.0.54" {
				d.Resolver = "systemd-resolved"
			}
		case "search", "domain":
			d.Search = append(d.Search, f[1:]...)
		}
	}
	return d
}
