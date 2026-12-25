package config

// [auth] passkeys: the relying party of WebAuthn is derived from the
// configuration, never from a request.

import (
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
)

var rpIDRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)

// PasskeyRP returns the relying party ID and the allowed origins.
//
//	ID:      auth.passkey_rp_id, else the host of oidc.issuer, else gateway.host
//	origins: auth.passkey_origins, else the issuer and https://<id>[:port] of server.https
//
// Browsers accept only a registrable domain suffix of the page's host as ID,
// and never an IP address.
func (c Config) PasskeyRP() (string, []string, error) {
	id := strings.ToLower(strings.TrimSpace(c.Auth.PasskeyRPID))
	var issuerHost string
	if c.OIDC.Issuer != "" {
		if u, err := url.Parse(c.OIDC.Issuer); err == nil {
			issuerHost = u.Hostname()
		}
	}
	if id == "" {
		id = issuerHost
	}
	if id == "" {
		id = strings.ToLower(c.Gateway.Host)
	}
	if id == "" {
		return "", nil, fmt.Errorf("set auth.passkey_rp_id (a host name) or oidc.issuer")
	}
	if _, err := netip.ParseAddr(strings.Trim(id, "[]")); err == nil || !rpIDRe.MatchString(id) || len(id) > 253 {
		return "", nil, fmt.Errorf("%q is not usable as relying party ID (a host name, no IP address, no port)", id)
	}
	var origins []string
	add := func(o string) {
		for _, x := range origins {
			if x == o {
				return
			}
		}
		origins = append(origins, o)
	}
	if len(c.Auth.PasskeyOrigins) > 0 {
		for _, o := range c.Auth.PasskeyOrigins {
			if err := CheckIssuer(o); err != nil {
				return "", nil, fmt.Errorf("auth.passkey_origins: %q: %v", o, err)
			}
			u, _ := url.Parse(o)
			if h := u.Hostname(); h != id && !strings.HasSuffix(h, "."+id) {
				return "", nil, fmt.Errorf("auth.passkey_origins: %q does not belong to %q", o, id)
			}
			add(o)
		}
		return id, origins, nil
	}
	if c.OIDC.Issuer != "" && (issuerHost == id || strings.HasSuffix(issuerHost, "."+id)) {
		add(c.OIDC.Issuer)
	}
	if c.Server.HTTPS != "" {
		o := "https://" + id
		if _, port, err := net.SplitHostPort(c.Server.HTTPS); err == nil && port != "" && port != "443" {
			o += ":" + port
		}
		add(o)
	}
	if len(origins) == 0 {
		return "", nil, fmt.Errorf("no HTTPS origin: set server.https or auth.passkey_origins")
	}
	return id, origins, nil
}

// PasskeyName is the relying party name shown by authenticators.
func (c Config) PasskeyName(hostname string) string {
	switch {
	case c.Auth.PasskeyRPName != "":
		return c.Auth.PasskeyRPName
	case c.UI.Title != "":
		return c.UI.Title
	case hostname != "":
		return hostname
	}
	return "nasportal"
}

func (c *Config) validatePasskeys(add func(string, ...any)) {
	switch c.Auth.PasskeyUserVerification {
	case "", "preferred", "required":
	default:
		add("auth.passkey_user_verification must be \"preferred\" or \"required\"")
	}
	if len(c.Auth.PasskeyRPName) > 64 || strings.ContainsAny(c.Auth.PasskeyRPName, "\n\r") {
		add("auth.passkey_rp_name: at most 64 characters, one line")
	}
	if c.Auth.Passkeys {
		if _, _, err := c.PasskeyRP(); err != nil {
			add("auth.passkeys: %v", err)
		}
	}
}
