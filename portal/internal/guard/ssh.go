package guard

import (
	"net/netip"
	"regexp"
	"strings"
)

var sshFromRe = regexp.MustCompile(`\bfrom ([0-9A-Fa-f:.]+) port [0-9]+`)

// ParseSSHFailure extracts the client address from an sshd line about a
// failed login ("Failed password for … from 1.2.3.4 port 5 ssh2",
// "Invalid user x from …", "authentication failure"/"maximum authentication
// attempts exceeded … from …"). The LAST "from <addr> port <n>" counts: a user
// name chosen by the attacker can contain such text, the real address
// comes after it.
func ParseSSHFailure(line string) (netip.Addr, bool) {
	if !(strings.Contains(line, "Failed password") || strings.Contains(line, "Failed publickey") ||
		strings.Contains(line, "Invalid user") || strings.Contains(line, "maximum authentication attempts exceeded") ||
		strings.Contains(line, "authentication failure")) {
		return netip.Addr{}, false
	}
	all := sshFromRe.FindAllStringSubmatch(line, -1)
	if len(all) == 0 {
		return netip.Addr{}, false
	}
	a, err := netip.ParseAddr(all[len(all)-1][1])
	if err != nil {
		return netip.Addr{}, false
	}
	return a.Unmap(), true
}
