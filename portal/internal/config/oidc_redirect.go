package config

// Patterns in redirect_uris and post_logout_redirect_uris. Entries
// without "*" are compared exactly; the exception are http
// loopback entries without a port, which accept every port (RFC 8252 7.3).
//
//	http://localhost/cb, http://127.0.0.1/cb, http://[::1]/cb   any port
//	https://nas.example.org:*/cb                              any port (or none)
//	https://*.nas.example.org/cb                              one or more labels in front
//	https://nas.example.org/app/*                             /app and everything below
//
// Scheme and query are always compared exactly. A requested URI is parsed strictly
// before matching: anything a browser or the app's server could read differently
// (user info, fragment, backslash, control/non-ASCII characters, unusual IP
// notations, "."/".." segments) is refused.

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

// RedirectPattern is a registered redirect URI with wildcards.
type RedirectPattern struct {
	scheme     string // "http" or "https"
	host       string // exact host, or the base domain after "*."
	subdomains bool   // "*.": one or more labels in front of host
	port       string // exact port, "" = none
	anyPort    bool   // ":*", or a loopback entry without port
	path       string // exact path, or the prefix in front of "/*"
	pathPrefix bool   // ends in "/*"
	query      string
	hasQuery   bool
}

// uriParts is a URI split into its pieces, nothing decoded.
type uriParts struct {
	scheme, host, port, path, query string
	hasPort, hasQuery               bool
}

var errUserInfo = errors.New("must not contain user info")

// IsRedirectPattern reports whether a registered URI is compared as a
// pattern: it contains "*" or is an http loopback URI without port.
func IsRedirectPattern(raw string) bool {
	return strings.Contains(raw, "*") || loopbackAnyPort(raw)
}

// loopbackAnyPort: http://localhost, http://127.0.0.1 or http://[::1]
// without port (RFC 8252 7.3).
func loopbackAnyPort(raw string) bool {
	for _, h := range []string{"http://localhost", "http://127.0.0.1", "http://[::1]"} {
		if rest, ok := strings.CutPrefix(raw, h); ok && (rest == "" || rest[0] == '/' || rest[0] == '?') {
			return true
		}
	}
	return false
}

// ParseRedirectPattern parses a registered redirect URI with wildcards:
//   - only http:// and https://
//   - host: lower case; "*." only as the whole leftmost label, followed by
//     at least two labels of a domain name (not an IP address)
//   - port: a number, ":*" (any port or none) or nothing
//   - path: "*" only at the end as "/*"
//   - query: no "*" (compared exactly)
//
// http is allowed only if every host the pattern can match is in the home
// network (for "*." the base domain decides), as for plain URIs.
func ParseRedirectPattern(raw string) (*RedirectPattern, error) {
	if !strings.HasPrefix(raw, "http://") && !strings.HasPrefix(raw, "https://") {
		return nil, errors.New(`patterns ("*") only for http:// and https://`)
	}
	if err := checkURIChars(raw); err != nil {
		return nil, err
	}
	u, err := splitURI(raw)
	if err != nil {
		return nil, err
	}
	p := &RedirectPattern{scheme: u.scheme, query: u.query, hasQuery: u.hasQuery}

	// host
	h := u.host
	if h != strings.ToLower(h) {
		return nil, errors.New("host name must be lower case in a pattern")
	}
	if base, ok := strings.CutPrefix(h, "*."); ok {
		if strings.Contains(base, "*") {
			return nil, errors.New(`"*" in the host only once, as the whole leftmost label (https://*.nas.example.org/…)`)
		}
		if !strings.Contains(base, ".") {
			return nil, fmt.Errorf(`"*." must be followed by at least two labels (*.nas.example.org, not *.%s)`, base)
		}
		if strings.HasPrefix(base, "[") || numericLabel(base[strings.LastIndexByte(base, '.')+1:]) {
			return nil, errors.New(`"*." only in front of a domain name, not an IP address`)
		}
		if err := checkHost(base); err != nil {
			return nil, err
		}
		p.host, p.subdomains = base, true
	} else if strings.Contains(h, "*") {
		return nil, errors.New(`"*" in the host only as the whole leftmost label (https://*.nas.example.org/…)`)
	} else {
		if err := checkHost(h); err != nil {
			return nil, err
		}
		p.host = h
	}

	// port
	switch {
	case u.port == "*":
		p.anyPort = true
	case strings.Contains(u.port, "*"):
		return nil, errors.New(`port wildcard only as ":*"`)
	case u.hasPort:
		if err := checkPort(u.port); err != nil {
			return nil, err
		}
		p.port = u.port
	case u.scheme == "http" && !p.subdomains && (h == "localhost" || h == "127.0.0.1" || h == "[::1]"):
		p.anyPort = true // RFC 8252 7.3
	}

	// path and query
	p.path = u.path
	if prefix, ok := strings.CutSuffix(u.path, "/*"); ok {
		p.path, p.pathPrefix = prefix, true
	}
	if strings.Contains(p.path, "*") {
		return nil, errors.New(`"*" in the path only at the end as "/*"`)
	}
	if err := checkPath(p.path); err != nil {
		return nil, err
	}
	if strings.Contains(u.query, "*") {
		return nil, errors.New(`no "*" in the query (it is compared exactly)`)
	}
	if err := checkQuery(u.query); err != nil {
		return nil, err
	}

	// http only for the home network – for "*." every host below the base
	// domain must be in it, i.e. the base domain decides
	if u.scheme == "http" {
		example := p.host
		if p.subdomains {
			example = "a." + p.host
		}
		if !homeNetworkHost(strings.Trim(example, "[]")) {
			if p.subdomains {
				return nil, fmt.Errorf(`http with "*." only below a home network domain (*.nas1.local, *.fritz.box, *.home.arpa, *.internal) – *.%s needs https`, p.host)
			}
			return nil, errHTTPHome
		}
	}
	return p, nil
}

// match compares a strictly parsed request with the pattern.
func (p *RedirectPattern) match(r uriParts) bool {
	if r.scheme != p.scheme || r.hasQuery != p.hasQuery || r.query != p.query {
		return false
	}
	if p.subdomains {
		// the request host is a valid host name, so the part in front of
		// ".<base>" consists of complete, non-empty labels
		if !strings.HasSuffix(r.host, "."+p.host) {
			return false
		}
	} else if r.host != p.host {
		return false
	}
	if !p.anyPort && r.port != p.port {
		return false
	}
	if p.pathPrefix {
		return r.path == p.path || strings.HasPrefix(r.path, p.path+"/")
	}
	return r.path == p.path
}

// parseRedirectRequest parses a requested redirect URI for the comparison
// with patterns: http(s) only, the checks of checkURIChars, splitURI,
// checkHost, checkPort, checkPath and checkQuery, and net/url must read it
// the same way. The host is lower-cased.
func parseRedirectRequest(raw string) (uriParts, error) {
	if err := checkURIChars(raw); err != nil {
		return uriParts{}, err
	}
	r, err := splitURI(raw)
	if err != nil {
		return uriParts{}, err
	}
	if r.scheme != "http" && r.scheme != "https" {
		return uriParts{}, errors.New("not http(s)")
	}
	r.host = strings.ToLower(r.host)
	if err := checkHost(r.host); err != nil {
		return uriParts{}, err
	}
	if r.hasPort {
		if err := checkPort(r.port); err != nil {
			return uriParts{}, err
		}
	}
	if err := checkPath(r.path); err != nil {
		return uriParts{}, err
	}
	if err := checkQuery(r.query); err != nil {
		return uriParts{}, err
	}
	// second opinion
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != r.scheme || u.Opaque != "" || u.User != nil || u.Fragment != "" ||
		strings.ToLower(u.Hostname()) != strings.Trim(r.host, "[]") || u.Port() != r.port ||
		u.RawQuery != r.query || (u.RawQuery != "" || u.ForceQuery) != r.hasQuery {
		return uriParts{}, errors.New("ambiguous URI")
	}
	return r, nil
}

// RedirectMatcher decides whether a requested URI is one of the registered
// redirect URIs: exact string comparison for entries without "*", the
// pattern rules for the others (and for loopback entries without port).
type RedirectMatcher struct {
	exact    []string
	patterns []*RedirectPattern
}

// NewRedirectMatcher compiles a list of registered URIs. Invalid patterns
// are left out and returned as errors (the configuration check refuses
// them anyway); a loopback entry that is not a valid pattern is still
// compared exactly.
func NewRedirectMatcher(list []string) (RedirectMatcher, []error) {
	var m RedirectMatcher
	var errs []error
	for _, raw := range list {
		if !strings.Contains(raw, "*") {
			m.exact = append(m.exact, raw)
		}
		if !IsRedirectPattern(raw) {
			continue
		}
		p, err := ParseRedirectPattern(raw)
		if err != nil {
			errs = append(errs, fmt.Errorf("%q: %v", raw, err))
			continue
		}
		m.patterns = append(m.patterns, p)
	}
	return m, errs
}

// Match reports whether the requested URI is registered.
func (m RedirectMatcher) Match(raw string) bool {
	if raw == "" {
		return false
	}
	for _, e := range m.exact {
		if e == raw {
			return true
		}
	}
	if len(m.patterns) == 0 {
		return false
	}
	r, err := parseRedirectRequest(raw)
	if err != nil {
		return false
	}
	for _, p := range m.patterns {
		if p.match(r) {
			return true
		}
	}
	return false
}

// checkURIChars: not too long, only the characters RFC 3986 allows
// (letters, digits, -._~ :/?@ !$&'()*+,;= %, brackets for IPv6), so no
// spaces, control or non-ASCII characters, no backslash, no fragment.
func checkURIChars(raw string) error {
	if raw == "" || len(raw) > 2000 {
		return errors.New("empty or too long")
	}
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		switch {
		case c <= 0x20 || c == 0x7f:
			return errors.New("contains spaces or control characters")
		case c >= 0x80:
			return errors.New("contains non-ASCII characters (use the xn-- form or percent escapes)")
		case c == '#':
			return errors.New("must not contain a fragment")
		case c == '\\':
			return errors.New("must not contain a backslash")
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9':
		case strings.IndexByte("-._~:/?@!$&'()*+,;=%[]", c) >= 0:
		default:
			return fmt.Errorf("character %q not allowed (percent-encode it)", c)
		}
	}
	return nil
}

// splitURI splits scheme://host[:port][/path][?query] without decoding.
func splitURI(raw string) (uriParts, error) {
	var u uriParts
	scheme, rest, ok := strings.Cut(raw, "://")
	if !ok || scheme == "" {
		return u, errors.New("must be an absolute URI (scheme://host/…)")
	}
	u.scheme = scheme
	auth := rest
	if i := strings.IndexAny(rest, "/?"); i >= 0 {
		auth, rest = rest[:i], rest[i:]
	} else {
		rest = ""
	}
	if strings.Contains(auth, "@") {
		return u, errUserInfo
	}
	if strings.Contains(auth, "%") {
		return u, errors.New("no percent escapes in the host")
	}
	if strings.HasPrefix(auth, "[") {
		i := strings.IndexByte(auth, ']')
		if i < 0 {
			return u, errors.New("IPv6 address without closing bracket")
		}
		u.host, auth = auth[:i+1], auth[i+1:]
		if auth != "" {
			if auth[0] != ':' {
				return u, errors.New("unexpected characters after the IPv6 address")
			}
			u.port, u.hasPort = auth[1:], true
		}
	} else {
		u.host, u.port, u.hasPort = strings.Cut(auth, ":")
	}
	if u.host == "" {
		return u, errors.New("missing host")
	}
	u.path, u.query, u.hasQuery = strings.Cut(rest, "?")
	return u, nil
}

// checkHost accepts a lower-case host name, an IPv4 address in the usual
// form a.b.c.d or an IPv6 address in brackets (canonical form, no zone).
// Notations that a browser reads as another address (0x7f.1, 127.1,
// 2130706433, 010.0.0.1) are refused.
func checkHost(h string) error {
	if strings.HasPrefix(h, "[") || strings.HasSuffix(h, "]") {
		a, err := netip.ParseAddr(strings.TrimSuffix(strings.TrimPrefix(h, "["), "]"))
		if err != nil || !a.Is6() || a.Zone() != "" || "["+a.String()+"]" != h {
			return fmt.Errorf("host %s: IPv6 address only in brackets and canonical form, e.g. [::1]", h)
		}
		return nil
	}
	if strings.ContainsAny(h, "[]") || len(h) > 253 || !domainRe.MatchString(h) {
		return fmt.Errorf("host %q is not a lower-case host name or IP address", h)
	}
	if numericLabel(h[strings.LastIndexByte(h, '.')+1:]) {
		if a, err := netip.ParseAddr(h); err != nil || !a.Is4() || a.String() != h {
			return fmt.Errorf("host %q: IPv4 address only in the usual form a.b.c.d", h)
		}
	}
	return nil
}

// numericLabel: browsers read a host whose last label is a number (decimal
// or 0x…) as an IPv4 address.
func numericLabel(l string) bool {
	if strings.HasPrefix(l, "0x") {
		return true
	}
	for i := 0; i < len(l); i++ {
		if l[i] < '0' || l[i] > '9' {
			return false
		}
	}
	return l != ""
}

// checkPort: 1–65535 without sign or leading zeros.
func checkPort(p string) error {
	n, err := strconv.Atoi(p)
	if err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != p {
		return fmt.Errorf("port %q is not a number 1–65535", p)
	}
	return nil
}

// checkPath: empty or starting with "/", valid percent escapes, no segment
// that a browser or server reads as "." or ".." (also %2e, "..;"), no
// encoded "/", "\" or control characters.
func checkPath(p string) error {
	if p == "" {
		return nil
	}
	if p[0] != '/' {
		return errors.New("path must start with /")
	}
	if strings.ContainsAny(p, "[]") {
		return errors.New(`"[" and "]" only around an IPv6 address`)
	}
	for _, seg := range strings.Split(p[1:], "/") {
		d, err := url.PathUnescape(seg)
		if err != nil {
			return errors.New("invalid percent escape in the path")
		}
		if strings.ContainsFunc(d, func(r rune) bool { return r == '/' || r == '\\' || r < 0x20 || r == 0x7f }) {
			return errors.New(`encoded "/", "\" or control character in the path`)
		}
		if s, _, _ := strings.Cut(d, ";"); s == "." || s == ".." {
			return errors.New(`"." or ".." segment in the path`)
		}
	}
	return nil
}

// checkQuery: valid percent escapes, no brackets.
func checkQuery(q string) error {
	if strings.ContainsAny(q, "[]") {
		return errors.New(`"[" and "]" only around an IPv6 address`)
	}
	for i := 0; i < len(q); i++ {
		if q[i] == '%' && (i+2 >= len(q) || !isHex(q[i+1]) || !isHex(q[i+2])) {
			return errors.New("invalid percent escape in the query")
		}
	}
	return nil
}

func isHex(c byte) bool {
	return '0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F'
}
