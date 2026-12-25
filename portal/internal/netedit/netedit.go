// Package netedit changes the IPv4 settings of the bridge in its systemd-networkd
// files (Address, Gateway, DNS, DHCP, MTUBytes) and nothing else. Files with layouts
// it does not understand ([Address]/[Route] sections, several addresses) are not editable.
package netedit

import (
	"fmt"
	"net/netip"
	"regexp"
	"strconv"
	"strings"

	"nasportal/internal/model"
)

type line struct {
	text    string
	section string // section the line belongs to ("" before the first header)
	key     string // key of a key=value line
	value   string
}

func parse(text string) []line {
	var out []line
	sec := ""
	for _, raw := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
		l := line{text: raw}
		t := strings.TrimSpace(raw)
		switch {
		case strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]"):
			sec = strings.TrimSpace(t[1 : len(t)-1])
		case t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, ";"):
		default:
			if k, v, ok := strings.Cut(t, "="); ok {
				l.key, l.value = strings.TrimSpace(k), strings.TrimSpace(v)
			}
		}
		l.section = sec
		out = append(out, l)
	}
	if text == "" {
		return nil
	}
	return out
}

func isIPv4Prefix(v string) bool {
	p, err := netip.ParsePrefix(v)
	return err == nil && p.Addr().Is4()
}

func isIPv4(v string) bool {
	a, err := netip.ParseAddr(v)
	return err == nil && a.Is4()
}

// Read extracts the settings of a .network file; ok=false means the
// layout is not supported for editing (reason says why).
func Read(text string) (s model.NetSettings, ok bool, reason string) {
	s.DNS = []string{}
	s.Mode = "static"
	addrs := 0
	for _, l := range parse(text) {
		switch l.section {
		case "Address", "Route", "RoutingPolicyRule":
			if l.key != "" {
				return s, false, "the file uses [" + l.section + "] sections – please edit it by hand"
			}
		case "Network":
			switch l.key {
			case "Address":
				if isIPv4Prefix(l.value) {
					addrs++
					s.Address = l.value
				}
			case "Gateway":
				if isIPv4(l.value) {
					s.Gateway = l.value
				}
			case "DNS":
				s.DNS = append(s.DNS, strings.Fields(l.value)...)
			case "DHCP":
				if l.value == "yes" || l.value == "ipv4" || l.value == "true" {
					s.Mode = "dhcp"
				}
			}
		case "Link":
			if l.key == "MTUBytes" {
				s.MTU, _ = strconv.Atoi(l.value)
			}
		}
	}
	if addrs > 1 {
		return s, false, "the file has several IPv4 addresses – please edit it by hand"
	}
	if s.Mode == "static" && s.Address == "" {
		return s, false, "neither DHCP nor a static IPv4 address found"
	}
	return s, true, ""
}

// ReadMTU returns MTUBytes of a port file.
func ReadMTU(text string) int {
	for _, l := range parse(text) {
		if l.section == "Link" && l.key == "MTUBytes" {
			n, _ := strconv.Atoi(l.value)
			return n
		}
	}
	return 0
}

// setSection removes the lines of one section for which drop returns true and inserts add
// where the first one was (or at the end of the settings). A missing section is appended.
func setSection(ls []line, section string, drop func(line) bool, add []string) []line {
	start, end := -1, len(ls)
	for i, l := range ls {
		t := strings.TrimSpace(l.text)
		isHeader := strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]")
		if isHeader && start >= 0 {
			end = i
			break
		}
		if isHeader && l.section == section {
			start = i
		}
	}
	if start < 0 {
		if len(add) == 0 {
			return ls
		}
		out := append([]line{}, ls...)
		if len(out) > 0 && strings.TrimSpace(out[len(out)-1].text) != "" {
			out = append(out, line{text: ""})
		}
		out = append(out, line{text: "[" + section + "]", section: section})
		for _, a := range add {
			out = append(out, line{text: a, section: section})
		}
		return out
	}
	var body []line
	insert := -1
	for i := start + 1; i < end; i++ {
		if ls[i].key != "" && drop(ls[i]) {
			if insert < 0 {
				insert = len(body)
			}
			continue
		}
		body = append(body, ls[i])
	}
	if insert < 0 { // after the last setting of the section
		insert = len(body)
		for insert > 0 && ls[start+insert].key == "" {
			insert--
		}
	}
	var adds []line
	for _, a := range add {
		adds = append(adds, line{text: a, section: section})
	}
	body = append(body[:insert], append(adds, body[insert:]...)...)
	out := append([]line{}, ls[:start+1]...)
	out = append(out, body...)
	return append(out, ls[end:]...)
}

func join(ls []line) string {
	var b strings.Builder
	for _, l := range ls {
		b.WriteString(l.text)
		b.WriteByte('\n')
	}
	return b.String()
}

// Render writes s into the .network file text.
func Render(text string, s model.NetSettings) string {
	ls := parse(text)
	oldDHCP := ""
	for _, l := range ls {
		if l.section == "Network" && l.key == "DHCP" {
			oldDHCP = l.value
		}
	}
	var add []string
	switch s.Mode {
	case "dhcp":
		v := "ipv4"
		if oldDHCP == "ipv6" || oldDHCP == "yes" {
			v = "yes"
		}
		add = append(add, "DHCP="+v)
	default:
		if oldDHCP == "yes" || oldDHCP == "ipv6" {
			add = append(add, "DHCP=ipv6")
		}
		add = append(add, "Address="+s.Address, "Gateway="+s.Gateway)
	}
	for _, d := range s.DNS {
		add = append(add, "DNS="+d)
	}
	ls = setSection(ls, "Network", func(l line) bool {
		switch l.key {
		case "DHCP", "DNS":
			return true
		case "Address":
			return isIPv4Prefix(l.value)
		case "Gateway":
			return isIPv4(l.value)
		}
		return false
	}, add)
	return join(setMTU(ls, s.MTU))
}

func setMTU(ls []line, mtu int) []line {
	var add []string
	if mtu > 0 {
		add = []string{"MTUBytes=" + strconv.Itoa(mtu)}
	}
	return setSection(ls, "Link", func(l line) bool { return l.key == "MTUBytes" }, add)
}

// RenderMTU sets MTUBytes in a port file (bridge members need the same MTU).
func RenderMTU(text string, mtu int) string { return join(setMTU(parse(text), mtu)) }

// ---------------- validation ----------------

var hostnameRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// Validate checks and normalises the requested settings.
func Validate(s model.NetSettings) (model.NetSettings, error) {
	var errs []string
	bad := func(f string, a ...any) { errs = append(errs, fmt.Sprintf(f, a...)) }
	s.Hostname = strings.ToLower(strings.TrimSpace(s.Hostname))
	if !hostnameRe.MatchString(s.Hostname) {
		bad("hostname: 1–63 characters a–z, 0–9 and -, not starting or ending with -")
	}
	switch s.Mode {
	case "static":
		p, err := netip.ParsePrefix(strings.TrimSpace(s.Address))
		if err != nil || !p.Addr().Is4() {
			bad("address must be IPv4 with prefix length, e.g. 192.168.1.52/24")
			break
		}
		if p.Bits() < 8 || p.Bits() > 30 {
			bad("prefix length must be between 8 and 30")
			break
		}
		addr := p.Addr()
		netw := p.Masked().Addr()
		bcast := broadcast(p)
		if !addr.IsGlobalUnicast() || addr == netw || addr == bcast {
			bad("address %s is not a usable host address", addr)
		}
		gw, err := netip.ParseAddr(strings.TrimSpace(s.Gateway))
		switch {
		case err != nil || !gw.Is4():
			bad("gateway must be an IPv4 address")
		case !p.Contains(gw):
			bad("gateway %s is not in the network %s", gw, p.Masked())
		case gw == addr || gw == netw || gw == bcast || !gw.IsGlobalUnicast():
			bad("gateway %s is not a usable address in the network", gw)
		}
		s.Address = p.String()
		s.Gateway = gw.String()
	case "dhcp":
		if strings.TrimSpace(s.Address) != "" || strings.TrimSpace(s.Gateway) != "" {
			bad("with DHCP, address and gateway must be empty")
		}
		s.Address, s.Gateway = "", ""
	default:
		bad("mode must be static or dhcp")
	}
	if len(s.DNS) > 4 {
		bad("at most 4 DNS servers")
	}
	dns := []string{}
	seen := map[string]bool{}
	for _, d := range s.DNS {
		a, err := netip.ParseAddr(strings.TrimSpace(d))
		if err != nil || !a.IsGlobalUnicast() {
			bad("DNS server %q is not a usable IP address", d)
			continue
		}
		if !seen[a.String()] {
			seen[a.String()] = true
			dns = append(dns, a.String())
		}
	}
	s.DNS = dns
	if s.MTU != 0 && (s.MTU < 1280 || s.MTU > 9000) {
		bad("MTU must be between 1280 and 9000 (0 = default)")
	}
	if len(errs) > 0 {
		return s, model.Errorf(model.KindInvalid, "%s", strings.Join(errs, "; "))
	}
	return s, nil
}

func broadcast(p netip.Prefix) netip.Addr {
	a := p.Masked().Addr().As4()
	host := uint32(1)<<(32-p.Bits()) - 1
	v := uint32(a[0])<<24 | uint32(a[1])<<16 | uint32(a[2])<<8 | uint32(a[3])
	v |= host
	return netip.AddrFrom4([4]byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)})
}

// AddressIP returns the IP of a static setting ("" for DHCP).
func AddressIP(s model.NetSettings) string {
	if s.Mode != "static" {
		return ""
	}
	p, err := netip.ParsePrefix(s.Address)
	if err != nil {
		return ""
	}
	return p.Addr().String()
}

// ---------------- hosts ----------------

// RenderHosts replaces the old host name on 127.0.1.1 lines (Debian).
func RenderHosts(text, oldName, newName string) string {
	if oldName == newName || oldName == "" {
		return text
	}
	ls := strings.Split(text, "\n")
	for i, l := range ls {
		f := strings.Fields(l)
		if len(f) < 2 || f[0] != "127.0.1.1" {
			continue
		}
		for j := 1; j < len(f); j++ {
			if f[j] == oldName {
				f[j] = newName
			} else if strings.HasPrefix(f[j], oldName+".") {
				f[j] = newName + f[j][len(oldName):]
			}
		}
		ls[i] = strings.Join(f, "\t")
	}
	return strings.Join(ls, "\n")
}

// ---------------- diff ----------------

// Diff returns a unified-style diff of two small texts ("" if equal).
func Diff(file, a, b string) string {
	if a == b {
		return ""
	}
	x := strings.Split(strings.TrimRight(a, "\n"), "\n")
	y := strings.Split(strings.TrimRight(b, "\n"), "\n")
	if a == "" {
		x = nil
	}
	// longest common subsequence table
	n, m := len(x), len(y)
	lcs := make([][]int, n+1)
	for i := range lcs {
		lcs[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if x[i] == y[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else if lcs[i+1][j] >= lcs[i][j+1] {
				lcs[i][j] = lcs[i+1][j]
			} else {
				lcs[i][j] = lcs[i][j+1]
			}
		}
	}
	var out strings.Builder
	fmt.Fprintf(&out, "--- %s\n+++ %s (neu)\n", file, file)
	i, j := 0, 0
	for i < n || j < m {
		switch {
		case i < n && j < m && x[i] == y[j]:
			out.WriteString(" " + x[i] + "\n")
			i++
			j++
		case i < n && (j == m || lcs[i+1][j] >= lcs[i][j+1]):
			out.WriteString("-" + x[i] + "\n")
			i++
		default:
			out.WriteString("+" + y[j] + "\n")
			j++
		}
	}
	return out.String()
}
