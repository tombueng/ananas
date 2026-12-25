// Package gateway is the app gateway: one nginx server per service (app, VM,
// stack or plain address) with HTTPS, a network filter (home network only by
// default), rate limits, security headers, optional portal sign-in in front
// and designed error pages.
//
// The configuration file is rendered from a fixed template; the file name
// comes from the checked service ID only. Every change goes through
// "nginx -t" and a reload; when the test fails the previous file is restored.
//
// Modes: "port" = HTTPS on an own port; "host" = name based on port 443 (SNI)
// – only when a certificate covering the name is found.
package gateway

import (
	"fmt"
	"net/netip"
	"regexp"
	"sort"
	"strings"

	"nasportal/internal/origin"
)

// Networks selects who may reach a service. The default is the home network
// only; tunnel and internet are switches.
type Networks struct {
	LAN      bool     `json:"lan"`
	Tunnel   bool     `json:"tunnel"`
	Internet bool     `json:"internet"`
	Custom   []string `json:"custom,omitempty"` // more CIDR ranges
}

// DefaultNetworks is what a new service gets.
func DefaultNetworks() Networks { return Networks{LAN: true} }

// Service is one service behind the gateway.
type Service struct {
	Kind string `json:"kind"` // app | vm | stack | url
	ID   string `json:"id"`   // [a-z0-9-]{1,32}; apps: the catalogue id, VMs: vm-<name>
	Name string `json:"name"`
	Icon string `json:"icon,omitempty"`
	// Target is where nginx forwards to: 127.0.0.1:<internal port> for apps,
	// the address of the VM for VMs.
	Target string `json:"target"`
	Scheme string `json:"scheme"` // http or https towards the target (https: not verified, the target is local)
	Mode   string `json:"mode"`   // port (default) | host
	Port   int    `json:"port"`   // HTTPS port of the gateway (mode port)
	Host   string `json:"host,omitempty"`
	// Aliases are more names of the same service (mode host: further server_name entries;
	// websites of the hosting app with several domains).
	Aliases []string `json:"aliases,omitempty"`
	// Certificate: "auto" (find one that covers the name) or the path of fullchain.pem;
	// the key lies beside it as privkey.pem.
	Certificate string   `json:"certificate"`
	Networks    Networks `json:"networks"`
	Auth        bool     `json:"auth"` // portal sign-in in front (auth_request /api/auth/verify)
	RateLimit   int      `json:"rate_limit,omitempty"`
	MaxConns    int      `json:"max_conns,omitempty"`
	MaxUpload   string   `json:"max_upload,omitempty"` // "100m", "0" = unlimited
	TimeoutSec  int      `json:"timeout_sec,omitempty"`
	ErrorText   string   `json:"error_text,omitempty"`
	Enabled     bool     `json:"enabled"`
	PortalPort  int      `json:"portal_port,omitempty"`
	// BlockDirect: drop direct access to the web port(s) of the target from
	// other machines (nft, see directblock.go). Off by default; takes effect
	// only through an explicit "apply" of the rules (with fall-back timer).
	BlockDirect bool  `json:"block_direct,omitempty"`
	BlockPorts  []int `json:"block_ports,omitempty"` // more ports than the target's
}

// Defaults are the settings of all services that leave a value empty, and
// the definition of the networks (package herkunft).
type Defaults struct {
	RateLimit  int      `json:"rate_limit"`
	MaxConns   int      `json:"max_conns"`
	MaxUpload  string   `json:"max_upload"`
	TimeoutSec int      `json:"timeout_sec"`
	Networks   Networks `json:"networks"` // what a new service gets
}

// Env is the machine side of the rendering (not stored).
type Env struct {
	Nets         origin.Networks
	ErrorDir     string // where the error pages lie
	PortalVerify string // address of /api/auth/verify for auth_request
	LogDir       string
}

// FallbackDefaults are used when nothing is stored.
func FallbackDefaults() Defaults {
	return Defaults{RateLimit: 30, MaxConns: 40, MaxUpload: "512m", TimeoutSec: 3600, Networks: DefaultNetworks()}
}

var (
	idRe     = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)
	targetRe = regexp.MustCompile(`^[A-Za-z0-9.\-\[\]:]{1,100}$`)
	hostRe   = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)
	sizeRe   = regexp.MustCompile(`^[0-9]{1,6}[kKmMgG]?$`)
	certRe   = regexp.MustCompile(`^/[A-Za-z0-9._/@+-]{1,200}\.pem$`)
)

// ValidID reports whether id can name a service (40 characters: sites of the hosting app are ws-<site id>).
func ValidID(id string) bool { return idRe.MatchString(id) }

// Validate checks a service; a valid one is safe to render. The certificate
// "auto" must be resolved by the caller first.
func (d Service) Validate() error {
	var errs []string
	bad := func(f string, a ...any) { errs = append(errs, fmt.Sprintf(f, a...)) }
	if !idRe.MatchString(d.ID) {
		bad("id %q", d.ID)
	}
	switch d.Kind {
	case "app", "vm", "stack", "url", "site":
	default:
		bad("kind %q", d.Kind)
	}
	if !targetRe.MatchString(d.Target) || !strings.Contains(d.Target, ":") {
		bad("target %q must be host:port", d.Target)
	}
	if d.Scheme != "http" && d.Scheme != "https" {
		bad("scheme must be http or https")
	}
	switch d.Mode {
	case "", "port":
		if d.Port < 1 || d.Port > 65535 {
			bad("port %d", d.Port)
		}
	case "host":
		if !hostRe.MatchString(d.Host) {
			bad("host %q", d.Host)
		}
	default:
		bad("mode %q", d.Mode)
	}
	if d.Host != "" && !hostRe.MatchString(d.Host) {
		bad("host %q", d.Host)
	}
	if len(d.Aliases) > 0 && d.Mode != "host" {
		bad("aliases need mode host")
	}
	if len(d.Aliases) > 20 {
		bad("at most 20 aliases")
	}
	for _, a := range d.Aliases {
		if !hostRe.MatchString(a) {
			bad("alias %q", a)
		}
	}
	if !certRe.MatchString(d.Certificate) {
		bad("certificate %q", d.Certificate)
	}
	if d.MaxUpload != "" && !sizeRe.MatchString(d.MaxUpload) {
		bad("max_upload %q", d.MaxUpload)
	}
	for _, c := range d.Networks.Custom {
		if _, err := netip.ParsePrefix(c); err != nil {
			bad("network %q", c)
		}
	}
	if d.BlockDirect {
		if d.Kind == "app" {
			bad("block_direct: catalogue apps are not reachable directly behind the gateway")
		} else if _, err := DirectPorts(d); err != nil {
			bad("block_direct: %v", err)
		}
		if len(d.BlockPorts) > 8 {
			bad("block_ports: at most 8")
		}
	}
	if d.RateLimit < 0 || d.MaxConns < 0 || d.TimeoutSec < 0 {
		bad("limits must not be negative")
	}
	if len(errs) > 0 {
		return fmt.Errorf("gateway %s: %s", d.ID, strings.Join(errs, "; "))
	}
	return nil
}

// Allowed returns the CIDR ranges the service accepts (sorted, unique); all
// = no filter. The home network includes the global IPv6 /64 of this machine
// (herkunft.Auto) so IPv6 clients of the home network are not locked out.
func (d Service) Allowed(e Env) (cidrs []string, all bool) {
	if d.Networks.Internet {
		return nil, true
	}
	set := map[string]bool{}
	if d.Networks.LAN {
		for _, p := range e.Nets.Prefixes(origin.LAN) {
			set[p] = true
		}
		for _, p := range origin.Auto() {
			set[p.String()] = true
		}
		set["127.0.0.0/8"], set["::1/128"] = true, true
	}
	if d.Networks.Tunnel {
		for _, p := range e.Nets.Prefixes(origin.Tunnel) {
			set[p] = true
		}
	}
	for _, c := range d.Networks.Custom {
		if p, err := netip.ParsePrefix(c); err == nil {
			set[p.Masked().String()] = true
		}
	}
	for c := range set {
		cidrs = append(cidrs, c)
	}
	sort.Strings(cidrs)
	return cidrs, false
}

// LocksOutHome: without the home network (and not open to the internet) the
// user may lock themselves out; the caller asks for an extra confirmation.
func (d Service) LocksOutHome() bool { return !d.Networks.Internet && !d.Networks.LAN }

func orInt(v, def int) int {
	if v > 0 {
		return v
	}
	return def
}

func orStr(v, def string) string {
	if v != "" {
		return v
	}
	return def
}
