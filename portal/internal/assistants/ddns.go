package assistants

import (
	"context"
	"net"
	"net/netip"
	"sort"
	"strings"
	"time"
)

// Verdicts of the DDNS assistant.
const (
	DDNSOK          = "ok"           // the name points to the WAN IPv4
	DDNSNoName      = "no_name"      // no ddns_name configured
	DDNSNoRouter    = "no_router"    // router does not answer, WAN address unknown
	DDNSNoPublicV4  = "no_public_v4" // no WAN IPv4 (DS-Lite) or one that is not public (CGNAT)
	DDNSNotResolved = "not_resolved" // the name has no A/AAAA record
	DDNSMismatch    = "mismatch"     // the name points elsewhere
)

// DDNS: does the DDNS name (MyFRITZ or other DynDNS) point to the WAN address?
// Hints are codes; the web interface turns them into plain text.
type DDNS struct {
	Name     string   `json:"name"`
	WANv4    string   `json:"wan_ipv4,omitempty"`
	WANv6    string   `json:"wan_ipv6,omitempty"`
	A        []string `json:"a"`    // what DNS returns for the name
	AAAA     []string `json:"aaaa"` //
	V4       string   `json:"ipv4"` // match | mismatch | none | no_wan
	V6       string   `json:"ipv6"`
	Verdict  string   `json:"verdict"`
	Hints    []string `json:"hints"`
	Failure  string   `json:"error,omitempty"`
	CheckedA int64    `json:"time"`
}

// IPResolver is the part of net.Resolver the DDNS check needs.
type IPResolver interface {
	LookupIP(ctx context.Context, network, host string) ([]net.IP, error)
}

// CGNAT: 100.64.0.0/10 (shared address space of providers).
var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// PublicIPv4 tells whether s is a usable public IPv4 address.
func PublicIPv4(s string) bool {
	a, err := netip.ParseAddr(strings.TrimSpace(s))
	if err != nil || !a.Is4() {
		return false
	}
	return !(a.IsPrivate() || a.IsLoopback() || a.IsUnspecified() || a.IsLinkLocalUnicast() || a.IsMulticast() || cgnat.Contains(a))
}

func ipStrings(ips []net.IP, v6 bool) []string {
	out := []string{}
	for _, ip := range ips {
		if (ip.To4() == nil) == v6 {
			out = append(out, ip.String())
		}
	}
	sort.Strings(out)
	return out
}

func sameIP(a, b string) bool {
	x, e1 := netip.ParseAddr(a)
	y, e2 := netip.ParseAddr(b)
	return e1 == nil && e2 == nil && x.Unmap() == y.Unmap()
}

func contains(list []string, ip string) bool {
	for _, l := range list {
		if sameIP(l, ip) {
			return true
		}
	}
	return false
}

// CheckDDNS resolves the name and compares it with the WAN addresses. It
// changes nothing. routerOK = false: the router could not be asked.
func CheckDDNS(ctx context.Context, r IPResolver, name, wan4, wan6 string, routerOK bool, now time.Time) DDNS {
	d := DDNS{Name: strings.ToLower(strings.TrimSuffix(strings.TrimSpace(name), ".")), WANv4: wan4, WANv6: wan6,
		A: []string{}, AAAA: []string{}, Hints: []string{}, V4: "no_wan", V6: "no_wan", CheckedA: now.Unix()}
	if d.WANv4 == "0.0.0.0" {
		d.WANv4 = ""
	}
	if d.Name == "" {
		d.Verdict = DDNSNoName
		d.Hints = append(d.Hints, "set_name")
		return d
	}
	if r == nil {
		r = net.DefaultResolver
	}
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	ips, err := r.LookupIP(cctx, "ip", d.Name)
	if err != nil {
		if de, ok := err.(*net.DNSError); ok && de.IsNotFound {
			d.Failure = "not_found"
		} else {
			d.Failure = err.Error()
		}
	}
	d.A, d.AAAA = ipStrings(ips, false), ipStrings(ips, true)

	if d.WANv4 != "" {
		switch {
		case len(d.A) == 0:
			d.V4 = "none"
		case contains(d.A, d.WANv4):
			d.V4 = "match"
		default:
			d.V4 = "mismatch"
		}
	}
	if d.WANv6 != "" {
		switch {
		case len(d.AAAA) == 0:
			d.V6 = "none"
		case contains(d.AAAA, d.WANv6):
			d.V6 = "match"
		default:
			d.V6 = "mismatch"
		}
	}

	switch {
	case !routerOK:
		d.Verdict = DDNSNoRouter
		d.Hints = append(d.Hints, "router_unreachable")
	case !PublicIPv4(d.WANv4):
		d.Verdict = DDNSNoPublicV4
		if d.WANv4 == "" {
			d.Hints = append(d.Hints, "no_ipv4")
		} else {
			d.Hints = append(d.Hints, "cgnat")
		}
	case len(d.A) == 0 && len(d.AAAA) == 0:
		d.Verdict = DDNSNotResolved
		d.Hints = append(d.Hints, "not_resolved", "create_entry")
	case d.V4 == "match":
		d.Verdict = DDNSOK
		d.Hints = append(d.Hints, "ok")
	case d.V4 == "none":
		d.Verdict = DDNSMismatch
		d.Hints = append(d.Hints, "only_ipv6", "check_ddns_service")
	default:
		d.Verdict = DDNSMismatch
		d.Hints = append(d.Hints, "ipv4_differs", "check_ddns_service", "wait_ttl")
	}
	if d.V6 == "mismatch" && d.Verdict == DDNSOK {
		d.Hints = append(d.Hints, "ipv6_differs")
	}
	return d
}
