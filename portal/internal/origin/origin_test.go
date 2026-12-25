package origin

import (
	"net/netip"
	"testing"
)

func TestClass(t *testing.T) {
	n, err := Parse(nil, nil, netip.MustParsePrefix("2003:d8:9f10:5400::/64"))
	if err != nil {
		t.Fatal(err)
	}
	for ip, want := range map[string]Art{
		"192.168.1.30":             LAN,
		"10.213.218.2":             Tunnel, // private, but the tunnel wins
		"10.213.218.1":             Tunnel,
		"10.0.0.5":                 LAN,
		"172.19.0.3":               LAN, // Docker network
		"127.0.0.1":                LAN,
		"::1":                      LAN,
		"fe80::1%eth0":             LAN,
		"2003:d8:9f10:5400::1234":  LAN, // global address of the own /64
		"2003:d8:9f10:5401::1":     Internet,
		"203.0.113.111":            Internet,
		"::ffff:192.168.1.30":      LAN,
		"[::ffff:203.0.113.111]:5": Internet,
		"192.168.1.30:51234":       LAN,
		"unsinn":                   Internet,
	} {
		if got := n.ClassFrom(ip); got != want {
			t.Errorf("%s: %s, want %s", ip, got, want)
		}
	}
	if _, err := Parse([]string{"kein netz"}, nil); err == nil {
		t.Error("invalid network must be rejected")
	}
	if p := n.Prefixes(Tunnel); len(p) != 1 || p[0] != "10.213.218.0/30" {
		t.Errorf("%v", p)
	}
}
