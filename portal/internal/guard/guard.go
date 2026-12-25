// Package guard is the firewall with automatic ban after failed attempts.
//
// It owns one nft table, "inet ananas_guard", with the sets ban4/ban6 (timeout
// elements) and an input chain that lets never-banned sources (loopback, home and
// tunnel networks, this machine, "never_ban") and the emergency access ports
// (rescue SSH 2200, dropbear 2222, WireGuard 51820) through BEFORE it drops the
// ban sets. The rules are generated without running anything; Manager loads them
// with a fall-back timer (same pattern as gateway.DirectApply).
//
//	table inet ananas_guard
//	delete table inet ananas_guard
//	table inet ananas_guard {
//	    set never4 { ... }  set never6 { ... }
//	    set ban4 { type ipv4_addr; flags interval, timeout; }  set ban6 { ... }
//	    chain input {
//	        type filter hook input priority -10; policy accept;
//	        iifname "lo" accept
//	        ip saddr @never4 accept            (accept = leave THIS chain; other tables still apply)
//	        ip6 saddr @never6 accept
//	        tcp dport { 2200, 2222 } accept
//	        udp dport { 51820 } accept
//	        ip saddr @ban4 drop
//	        ip6 saddr @ban6 drop
//	    }
//	}
//
// Addresses are netip values everywhere; no shell string is ever built from
// user input, nft gets argument vectors. IPv4-mapped IPv6 addresses are
// unmapped before every comparison.
package guard

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Defaults of the settings (also the defaults of the configuration).
const (
	DefaultThreshold    = 3
	DefaultSSHThreshold = 5
	DefaultWindow       = 60
	DefaultBan          = 60
	DefaultMaxHours     = 24
)

// BuiltinNever can never be banned, whatever the configuration says.
var BuiltinNever = []string{"127.0.0.0/8", "::1/128", "fe80::/10"}

// BuiltinExemptTCP / BuiltinExemptUDP are the emergency accesses: rescue SSH,
// dropbear (initramfs unlock) and the WireGuard backup tunnel. Traffic to
// these ports is never dropped by the guard.
var (
	BuiltinExemptTCP = []int{2200, 2222}
	BuiltinExemptUDP = []int{51820}
)

var tableRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,31}$`)

// ParseTarget parses an address or a network. IPv4-mapped IPv6 becomes IPv4,
// networks are masked, a zone is dropped.
func ParseTarget(s string) (netip.Prefix, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return netip.Prefix{}, errors.New("empty address")
	}
	if strings.Contains(s, "/") {
		p, err := netip.ParsePrefix(s)
		if err != nil {
			return netip.Prefix{}, fmt.Errorf("%q is not an address or network", s)
		}
		return canonical(p)
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Prefix{}, fmt.Errorf("%q is not an address or network", s)
	}
	a = a.WithZone("").Unmap()
	return canonical(netip.PrefixFrom(a, a.BitLen()))
}

// canonical unmaps IPv4-mapped IPv6 and masks the network part.
func canonical(p netip.Prefix) (netip.Prefix, error) {
	a := p.Addr().WithZone("")
	bits := p.Bits()
	if a.Is4In6() {
		if bits < 96 {
			return netip.Prefix{}, fmt.Errorf("%s: IPv4-mapped network is too wide", p)
		}
		a, bits = a.Unmap(), bits-96
	}
	out, err := netip.PrefixFrom(a, bits).Masked(), error(nil)
	if !out.IsValid() {
		err = fmt.Errorf("%s is not a valid network", p)
	}
	return out, err
}

// ParseAddr parses a single address (unmapped).
func ParseAddr(s string) (netip.Addr, error) {
	a, err := netip.ParseAddr(strings.TrimSpace(s))
	if err != nil {
		return netip.Addr{}, fmt.Errorf("%q is not an address", s)
	}
	return a.WithZone("").Unmap(), nil
}

// NeverList parses the never-ban sources: the built-in ones, then the lists
// given. Entries that do not parse are returned in bad (ignored for the
// extras of the machine, an error for the configuration, see Validate).
// The result is sorted and without entries contained in others.
func NeverList(lists ...[]string) (never []netip.Prefix, bad []string) {
	var all []netip.Prefix
	for _, l := range append([][]string{BuiltinNever}, lists...) {
		for _, s := range l {
			p, err := ParseTarget(s)
			if err != nil {
				bad = append(bad, s)
				continue
			}
			all = append(all, p)
		}
	}
	return Compact(all), bad
}

// Compact sorts networks (IPv4 first, wide before narrow) and removes the
// ones that lie inside another; needed because nft interval sets must not overlap.
func Compact(in []netip.Prefix) []netip.Prefix {
	ps := append([]netip.Prefix(nil), in...)
	sort.Slice(ps, func(i, j int) bool {
		a, b := ps[i], ps[j]
		if a.Addr().Is4() != b.Addr().Is4() {
			return a.Addr().Is4()
		}
		if a.Bits() != b.Bits() {
			return a.Bits() < b.Bits()
		}
		return a.Addr().Less(b.Addr())
	})
	var out []netip.Prefix
	for _, p := range ps {
		covered := false
		for _, q := range out {
			if q.Addr().Is4() == p.Addr().Is4() && q.Bits() <= p.Bits() && q.Contains(p.Addr()) {
				covered = true
				break
			}
		}
		if !covered {
			out = append(out, p)
		}
	}
	return out
}

// Never reports whether a target overlaps a never-ban network. A network
// that merely touches a protected one is protected, too.
func Never(never []netip.Prefix, t netip.Prefix) bool {
	t, err := canonical(t)
	if err != nil {
		return true // cannot judge: do not ban
	}
	for _, p := range never {
		if p.Addr().Is4() == t.Addr().Is4() && p.Overlaps(t) {
			return true
		}
	}
	return false
}

// CheckBanTarget refuses targets that make no sense or are too wide.
func CheckBanTarget(t netip.Prefix) error {
	a := t.Addr()
	switch {
	case !t.IsValid(), a.IsUnspecified(), a.IsMulticast(), a.IsLoopback(), a.IsLinkLocalUnicast():
		return fmt.Errorf("%s cannot be banned", t)
	case a.Is4() && t.Bits() < 24, a.Is6() && t.Bits() < 64:
		return fmt.Errorf("%s: network too wide (IPv4 at least /24, IPv6 at least /64)", t)
	}
	return nil
}

// Settings are what the page edits (stored by the helper).
type Settings struct {
	Login         bool `json:"login"`          // source: lockouts of the portal login
	SSH           bool `json:"ssh"`            // source: failed sshd logins
	Threshold     int  `json:"threshold"`      // lockouts within WindowMinutes that lead to a ban
	SSHThreshold  int  `json:"ssh_threshold"`  // failed sshd logins within WindowMinutes
	WindowMinutes int  `json:"window_minutes"` // T
	BanMinutes    int  `json:"ban_minutes"`    // D (doubles per repeat)
	MaxBanHours   int  `json:"max_ban_hours"`  // upper limit of a ban
}

// Validate checks the ranges.
func (s Settings) Validate() error {
	chk := func(name string, v, lo, hi int) error {
		if v < lo || v > hi {
			return fmt.Errorf("%s must be between %d and %d", name, lo, hi)
		}
		return nil
	}
	for _, e := range []error{
		chk("threshold", s.Threshold, 1, 100), chk("ssh_threshold", s.SSHThreshold, 1, 1000),
		chk("window_minutes", s.WindowMinutes, 1, 10080), chk("ban_minutes", s.BanMinutes, 1, 10080),
		chk("max_ban_hours", s.MaxBanHours, 1, 720),
	} {
		if e != nil {
			return e
		}
	}
	if s.MaxBanHours*60 < s.BanMinutes {
		return errors.New("max_ban_hours is shorter than ban_minutes")
	}
	return nil
}

// Ban is one active ban.
type Ban struct {
	Addr    string    `json:"addr"` // address or network ("2001:db8::/64")
	Source  string    `json:"source"`
	Reason  string    `json:"reason"`
	Since   time.Time `json:"since"`
	Until   time.Time `json:"until"`
	Manual  bool      `json:"manual,omitempty"`
	Offence int       `json:"offence,omitempty"` // 1 = first ban of this address in the memory window
}

// BanView is a ban as the page shows it.
type BanView struct {
	Ban
	RemainingSeconds int `json:"remaining_seconds"`
}

// Event is one line of the log.
type Event struct {
	Time   time.Time `json:"time"`
	Kind   string    `json:"kind"` // ban, unban, expire, report, enable, confirm, revert, off, restore, settings, refused
	Addr   string    `json:"addr,omitempty"`
	Source string    `json:"source,omitempty"`
	Detail string    `json:"detail,omitempty"`
	Actor  string    `json:"actor,omitempty"`
}

// Params are the facts the rules are generated from.
type Params struct {
	Table     string
	Never     []netip.Prefix
	Bans      []Ban // only the active ones are written
	Now       time.Time
	ExemptTCP []int
	ExemptUDP []int
}

func ports(base, extra []int) []int {
	set := map[int]bool{}
	for _, p := range append(append([]int(nil), base...), extra...) {
		if p >= 1 && p <= 65535 {
			set[p] = true
		}
	}
	var out []int
	for p := range set {
		out = append(out, p)
	}
	sort.Ints(out)
	return out
}

func portList(ps []int) string {
	s := make([]string, len(ps))
	for i, p := range ps {
		s[i] = strconv.Itoa(p)
	}
	return strings.Join(s, ", ")
}

func elemString(p netip.Prefix) string {
	if p.Bits() == p.Addr().BitLen() {
		return p.Addr().String()
	}
	return p.String()
}

// Rules renders the nft file. It always contains the table (even without
// bans); Remove renders the file that deletes it. Nothing is executed.
func Rules(p Params) (string, error) {
	if !tableRe.MatchString(p.Table) {
		return "", fmt.Errorf("nft table %q", p.Table)
	}
	never := Compact(p.Never)
	tbl := "inet " + p.Table
	var b strings.Builder
	w := func(f string, a ...any) { fmt.Fprintf(&b, f+"\n", a...) }
	w("# Written by the nasportal firewall guard. Do not edit; nasportal guard off removes it.")
	w("table %s", tbl)
	w("delete table %s", tbl)
	w("table %s {", tbl)
	for _, v6 := range []bool{false, true} {
		fam, typ := "4", "ipv4_addr"
		if v6 {
			fam, typ = "6", "ipv6_addr"
		}
		var ne []string
		for _, n := range never {
			if n.Addr().Is6() == v6 {
				ne = append(ne, elemString(n))
			}
		}
		if len(ne) == 0 {
			w("    set never%s { type %s; flags interval; }", fam, typ)
		} else {
			w("    set never%s { type %s; flags interval; elements = { %s } }", fam, typ, strings.Join(ne, ", "))
		}
	}
	type entry struct {
		t     netip.Prefix
		until time.Time
	}
	var ents []entry
	for _, bn := range activeBans(p.Bans, p.Now) {
		t, err := ParseTarget(bn.Addr)
		if err != nil || Never(never, t) {
			continue // a stored ban that is protected now is not loaded
		}
		ents = append(ents, entry{t, bn.Until})
	}
	sort.Slice(ents, func(i, j int) bool { // wide before narrow: nft interval sets must not overlap
		a, c := ents[i].t, ents[j].t
		if a.Addr().Is4() != c.Addr().Is4() {
			return a.Addr().Is4()
		}
		if a.Bits() != c.Bits() {
			return a.Bits() < c.Bits()
		}
		return a.Addr().Less(c.Addr())
	})
	var kept []entry
	for _, e := range ents {
		in := false
		for _, k := range kept {
			if k.t.Addr().Is4() == e.t.Addr().Is4() && k.t.Contains(e.t.Addr()) {
				in = true
			}
		}
		if !in {
			kept = append(kept, e)
		}
	}
	for _, v6 := range []bool{false, true} {
		fam, typ := "4", "ipv4_addr"
		if v6 {
			fam, typ = "6", "ipv6_addr"
		}
		var be []string
		for _, e := range kept {
			if e.t.Addr().Is6() == v6 {
				be = append(be, fmt.Sprintf("%s timeout %ds", elemString(e.t), int(e.until.Sub(p.Now).Seconds())+1))
			}
		}
		if len(be) == 0 {
			w("    set ban%s { type %s; flags interval, timeout; }", fam, typ)
		} else {
			w("    set ban%s { type %s; flags interval, timeout; elements = { %s } }", fam, typ, strings.Join(be, ", "))
		}
	}
	w("    chain input {")
	w("        type filter hook input priority -10; policy accept;")
	w("        iifname \"lo\" accept")
	w("        ip saddr @never4 accept")
	w("        ip6 saddr @never6 accept")
	if t := ports(BuiltinExemptTCP, p.ExemptTCP); len(t) > 0 {
		w("        tcp dport { %s } accept", portList(t))
	}
	if u := ports(BuiltinExemptUDP, p.ExemptUDP); len(u) > 0 {
		w("        udp dport { %s } accept", portList(u))
	}
	w("        ip saddr @ban4 drop comment \"guard ban\"")
	w("        ip6 saddr @ban6 drop comment \"guard ban\"")
	w("    }")
	w("}")
	return b.String(), nil
}

// Remove renders the file that only deletes the table.
func Remove(table string) (string, error) {
	if !tableRe.MatchString(table) {
		return "", fmt.Errorf("nft table %q", table)
	}
	return fmt.Sprintf("table inet %s\ndelete table inet %s\n", table, table), nil
}

// activeBans: not expired, sorted by address, without overlaps (the wider ban wins).
func activeBans(in []Ban, now time.Time) []Ban {
	var out []Ban
	for _, b := range in {
		if b.Until.After(now) {
			out = append(out, b)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Addr < out[j].Addr })
	return out
}

// Duration of the n-th ban of an address: base, doubled for each repeat, at most max.
func Duration(base, max time.Duration, offence int) time.Duration {
	d := base
	for i := 1; i < offence && d < max; i++ {
		d *= 2
	}
	if d > max {
		d = max
	}
	return d
}
