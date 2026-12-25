// Package origin decides where a connection comes from: the home network (lan), the
// backup tunnel (tunnel) or the internet. It is the one definition used by the login
// rules, the app gateway and the tunnel exposure.
//
// Order: tunnel first (also a private range), then lan, the rest is the internet.
// Loopback and the Docker bridges count as lan (apps call the portal from containers).
package origin

import (
	"fmt"
	"net"
	"net/netip"
	"sort"
	"strings"
)

// Art is the class of an origin.
type Art string

const (
	LAN      Art = "lan"
	Tunnel   Art = "tunnel"
	Internet Art = "internet"
)

// Alle in the order shown to the user.
var All = []Art{LAN, Tunnel, Internet}

// Gueltig reports whether a is one of the three classes.
func (a Art) Valid() bool { return a == LAN || a == Tunnel || a == Internet }

// StandardLAN: private and local ranges; the tunnel range is excluded by deciding on the
// tunnel first.
var StandardLAN = []string{"127.0.0.0/8", "::1/128", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16", "fc00::/7", "fe80::/10"}

// StandardTunnel: the backup tunnel between the two sites.
var StandardTunnel = []string{"10.213.218.0/30"}

// Netze holds the prefixes of the two private classes.
type Networks struct {
	lan, tunnel []netip.Prefix
}

func parseList(l []string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, s := range l {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if !strings.Contains(s, "/") { // single address
			a, err := netip.ParseAddr(s)
			if err != nil {
				return nil, fmt.Errorf("network %q: %w", s, err)
			}
			out = append(out, netip.PrefixFrom(a, a.BitLen()))
			continue
		}
		p, err := netip.ParsePrefix(s)
		if err != nil {
			return nil, fmt.Errorf("network %q: %w", s, err)
		}
		out = append(out, p.Masked())
	}
	return out, nil
}

// Parse builds Netze from CIDR lists; empty lists mean the defaults. extraLAN
// are additional prefixes of the machine's own networks (Auto).
func Parse(lan, tunnel []string, extraLAN ...netip.Prefix) (Networks, error) {
	if len(lan) == 0 {
		lan = StandardLAN
	}
	if len(tunnel) == 0 {
		tunnel = StandardTunnel
	}
	var n Networks
	var err error
	if n.lan, err = parseList(lan); err != nil {
		return n, err
	}
	if n.tunnel, err = parseList(tunnel); err != nil {
		return n, err
	}
	n.lan = append(n.lan, extraLAN...)
	return n, nil
}

// Klasse classifies an address (IPv4 inside IPv6 is unwrapped).
func (n Networks) Class(a netip.Addr) Art {
	a = a.Unmap().WithZone("")
	for _, p := range n.tunnel {
		if p.Contains(a) {
			return Tunnel
		}
	}
	if a.IsLoopback() {
		return LAN
	}
	for _, p := range n.lan {
		if p.Contains(a) {
			return LAN
		}
	}
	return Internet
}

// KlasseVon classifies "ip" or "ip:port"/"[ip]:port"; an unreadable address is the internet (the strictest class).
func (n Networks) ClassFrom(s string) Art {
	if h, _, err := net.SplitHostPort(s); err == nil {
		s = h
	}
	s = strings.Trim(s, "[]")
	if i := strings.IndexByte(s, '%'); i >= 0 {
		s = s[:i]
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return Internet
	}
	return n.Class(a)
}

// Prefixe returns the prefixes of a class as strings (for nginx allow lines, sorted).
func (n Networks) Prefixes(a Art) []string {
	var l []netip.Prefix
	switch a {
	case LAN:
		l = n.lan
	case Tunnel:
		l = n.tunnel
	}
	out := make([]string, 0, len(l))
	for _, p := range l {
		out = append(out, p.String())
	}
	sort.Strings(out)
	return out
}

// Auto returns the global (non-private) prefixes of this machine's own interfaces: an IPv6
// client of the home network comes from the provider-assigned /64. Tunnel interfaces (wg*)
// and Docker bridges are left out.
func Auto() []netip.Prefix {
	var out []netip.Prefix
	ifs, _ := net.Interfaces()
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagUp == 0 || strings.HasPrefix(ifc.Name, "wg") || strings.HasPrefix(ifc.Name, "docker") ||
			strings.HasPrefix(ifc.Name, "br-") || strings.HasPrefix(ifc.Name, "veth") || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, ad := range addrs {
			p, err := netip.ParsePrefix(ad.String())
			if err != nil || !p.Addr().Is6() || !p.Addr().IsGlobalUnicast() || p.Addr().IsPrivate() {
				continue
			}
			out = append(out, p.Masked())
		}
	}
	return out
}
