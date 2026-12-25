package assistants

import (
	"context"
	"errors"
	"net"
	"regexp"
	"strings"
	"time"
)

var hostnameRe = regexp.MustCompile(`^([A-Za-z0-9_]([A-Za-z0-9_-]{0,61}[A-Za-z0-9])?\.)+[A-Za-z]{2,63}$`)

// ValidName: fully qualified DNS name (at least one level below the TLD).
func ValidName(n string) bool {
	return len(n) <= 253 && hostnameRe.MatchString(strings.TrimSuffix(n, "."))
}

// DNSCheck: state of the DNS validation without an open port. The user creates
// a CNAME _acme-challenge.<name> once at their own DNS provider, pointing to
// a zone with an API (acme-dns, deSEC …).
type DNSCheck struct {
	Name    string   `json:"name"`
	Entry   string   `json:"entry"` // _acme-challenge.<name>
	Target  string   `json:"target,omitempty"`
	CNAME   string   `json:"cname,omitempty"` // what DNS returns
	TXT     []string `json:"txt"`
	Matches bool     `json:"matches"` // CNAME == target (or present, if there is no target)
	Failure string   `json:"error,omitempty"`
}

// Resolver is the part of net.Resolver that the check needs.
type Resolver interface {
	LookupCNAME(ctx context.Context, host string) (string, error)
	LookupTXT(ctx context.Context, host string) ([]string, error)
}

// CheckDNS queries CNAME and TXT of _acme-challenge.<name>.
func CheckDNS(ctx context.Context, r Resolver, name, target string) DNSCheck {
	name = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(name), "."))
	target = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(target), "."))
	p := DNSCheck{Name: name, Entry: "_acme-challenge." + name, Target: target, TXT: []string{}}
	if r == nil {
		r = net.DefaultResolver
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	cname, err := r.LookupCNAME(ctx, p.Entry)
	cname = strings.ToLower(strings.TrimSuffix(cname, "."))
	if err == nil && cname != p.Entry {
		p.CNAME = cname
	} else if err != nil {
		var de *net.DNSError
		if errors.As(err, &de) && de.IsNotFound {
			p.Failure = "not_found"
		} else {
			p.Failure = err.Error()
		}
	}
	if txt, err := r.LookupTXT(ctx, p.Entry); err == nil {
		p.TXT = txt
	}
	p.Matches = p.CNAME != "" && (target == "" || p.CNAME == target)
	return p
}
