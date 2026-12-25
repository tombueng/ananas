package catalog

import (
	"encoding/hex"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"nasportal/internal/model"
)

// Listener is a bound socket from /proc/net.
type Listener struct {
	Proto string
	IP    net.IP
	Port  int
}

// parseHexAddr decodes "0100007F:1F90" (IPv4) or the 32-digit IPv6 form;
// the kernel prints each 32-bit word in host (little-endian) order.
func parseHexAddr(s string) (net.IP, int, bool) {
	a, p, ok := strings.Cut(s, ":")
	if !ok {
		return nil, 0, false
	}
	port, err := strconv.ParseUint(p, 16, 16)
	if err != nil {
		return nil, 0, false
	}
	raw, err := hex.DecodeString(a)
	if err != nil || (len(raw) != 4 && len(raw) != 16) {
		return nil, 0, false
	}
	ip := make(net.IP, len(raw))
	for w := 0; w < len(raw); w += 4 {
		ip[w], ip[w+1], ip[w+2], ip[w+3] = raw[w+3], raw[w+2], raw[w+1], raw[w]
	}
	return ip, int(port), true
}

// ParseProcNet reads one /proc/net/{tcp,tcp6,udp,udp6} file. TCP keeps
// LISTEN sockets, UDP all bound sockets that are not connected.
func ParseProcNet(data []byte, proto string) []Listener {
	var out []Listener
	for _, line := range strings.Split(string(data), "\n")[1:] {
		f := strings.Fields(line)
		if len(f) < 4 {
			continue
		}
		st := f[3]
		if proto == "tcp" && st != "0A" || proto == "udp" && st != "07" {
			continue
		}
		ip, port, ok := parseHexAddr(f[1])
		if !ok || port == 0 {
			continue
		}
		out = append(out, Listener{Proto: proto, IP: ip, Port: port})
	}
	return out
}

// Listeners reads all bound sockets below root ("/").
func Listeners(root string) []Listener {
	var out []Listener
	for _, f := range []struct{ file, proto string }{{"tcp", "tcp"}, {"tcp6", "tcp"}, {"udp", "udp"}, {"udp6", "udp"}} {
		if b, err := os.ReadFile(filepath.Join(root, "proc/net", f.file)); err == nil {
			out = append(out, ParseProcNet(b, f.proto)...)
		}
	}
	return out
}

// dockerPort parses "8096→8096/tcp" from model.Container.Ports.
func dockerPort(s string) (int, string, bool) {
	pub, rest, ok := strings.Cut(s, "→")
	if !ok {
		return 0, "", false
	}
	_, proto, _ := strings.Cut(rest, "/")
	n, err := strconv.Atoi(pub)
	return n, proto, err == nil
}

// Usage is everything that may occupy a port.
type Usage struct {
	Reserved   []int
	Listeners  []Listener
	Containers []model.Container
	Others     map[string][]Port // ports of other installed catalogue apps (even when stopped)
}

// Conflicts lists the ports of an app that are taken. values holds the
// .env values (for ports bound to a single address). Containers of the
// app's own compose project are ignored.
func Conflicts(m Meta, values map[string]string, u Usage) []string {
	seen := map[string]bool{}
	var out []string
	add := func(p Port, why string) {
		s := p.String() + " (" + why + ")"
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	for _, p := range m.PortList() {
		var bind net.IP
		if p.BindEnv != "" {
			bind = net.ParseIP(values[p.BindEnv])
		}
		for _, r := range u.Reserved {
			if r == p.Number {
				add(p, "reserved")
			}
		}
		for _, l := range u.Listeners {
			if l.Proto != p.Proto || l.Port != p.Number {
				continue
			}
			if bind == nil || l.IP.IsUnspecified() || l.IP.Equal(bind) {
				add(p, "in use by "+l.IP.String())
			}
		}
		for _, c := range u.Containers {
			if c.Project == m.ID {
				continue
			}
			for _, cp := range c.Ports {
				if n, proto, ok := dockerPort(cp); ok && n == p.Number && proto == p.Proto {
					add(p, "container "+c.Name)
				}
			}
		}
		for app, ports := range u.Others {
			if app == m.ID {
				continue
			}
			for _, op := range ports {
				if op.Number == p.Number && op.Proto == p.Proto {
					add(p, "app "+app)
				}
			}
		}
	}
	sort.Strings(out)
	if out == nil {
		out = []string{}
	}
	return out
}

func describe(conflicts []string) string {
	return fmt.Sprintf("ports already in use: %s", strings.Join(conflicts, ", "))
}
