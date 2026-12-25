// Package mailcheck is the read-only readiness check for running a mail server on this device
// (docs/admin/mail.md). It answers one question honestly before anything is installed: what works
// from a private DSL line and what does not. It measures DNS records of the mail domain, the reverse
// DNS entry of the WAN address, outgoing port 25 (connect, read the banner, QUIT: nothing is sent),
// the port forwards of the router (read only) and a few block lists. Nothing is changed and no
// mail is sent. Every probe has its own time limit; an error or a timeout is "unknown", never "ok".
//
// The findings are codes with arguments; the interface translates them.
package mailcheck

import (
	"context"
	"errors"
	"fmt"
	"net"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"nasportal/internal/assistants"
	"nasportal/internal/model"
)

// Finding levels.
const (
	LvOK    = "ok"
	LvInfo  = "info"
	LvWarn  = "warn"
	LvError = "error"
)

// Finding groups (sections of the page).
const (
	GrDNS      = "dns"
	GrReverse  = "reverse"
	GrPort25   = "port25"
	GrBlocklst = "blocklist"
	GrSummary  = "summary"
)

// Finding is one result of the check.
type Finding struct {
	Group string         `json:"group"`
	Code  string         `json:"code"`
	Level string         `json:"level"`
	Args  map[string]any `json:"args,omitempty"`
}

// Record is a DNS entry the check recommends. Present: it exists already as recommended.
// Needs names a value only known later: "relay_include" (the SPF include of the relay
// provider) or "dkim_key" (the public key, shown by the mail server after the domain exists).
type Record struct {
	Purpose string `json:"purpose"` // mx | host | spf | dkim | dmarc
	Type    string `json:"type"`
	Name    string `json:"name"`
	Value   string `json:"value"`
	// Alt is the value for the other way of sending (direct instead of relay), SPF only.
	Alt     string `json:"alt,omitempty"`
	Needs   string `json:"needs,omitempty"`
	Present bool   `json:"present"`
}

// Verdict is the overall assessment in three steps.
type Verdict struct {
	// Receive: possible | steps_needed | unknown. Can mail for the domain arrive here?
	Receive        string   `json:"receive"`
	ReceiveMissing []string `json:"receive_missing"`
	// SendDirect: possible | not_recommended | unknown.
	SendDirect    string   `json:"send_direct"`
	SendDirectWhy []string `json:"send_direct_why"`
	// Relay: recommended | optional. Mailboxes stay on the device; only sending goes through the relay.
	Relay string `json:"relay"`
}

// Report is the answer of the check.
type Report struct {
	Domain string `json:"domain"`
	// Host is the mail host name the check used (own MX host or mail.<domain>).
	Host     string    `json:"host"`
	At       int64     `json:"time"`
	Router   bool      `json:"router"` // the router answered (WAN addresses and forwards are known)
	WAN4     string    `json:"wan4,omitempty"`
	WAN6     string    `json:"wan6,omitempty"`
	Verdict  Verdict   `json:"verdict"`
	Findings []Finding `json:"findings"`
	Records  []Record  `json:"records"`
}

// RouterInfo is what the router reports (read only).
type RouterInfo struct {
	Reachable  bool
	WAN4, WAN6 string
	Shares     []assistants.Share
	OwnIPv4    []string
}

// Resolver is the part of net.Resolver the check uses.
type Resolver interface {
	LookupMX(ctx context.Context, name string) ([]*net.MX, error)
	LookupTXT(ctx context.Context, name string) ([]string, error)
	LookupIP(ctx context.Context, network, host string) ([]net.IP, error)
	LookupAddr(ctx context.Context, addr string) ([]string, error)
}

// BlockList is one DNS block list.
type BlockList struct {
	Name string // shown name
	Zone string
}

// DefaultTargets are two neutral, large public mail hosts. Only a connection and the banner are
// read, then QUIT; nothing is sent.
var DefaultTargets = []string{"gmail-smtp-in.l.google.com:25", "mx01.mail.icloud.com:25"}

// DefaultLists are the block lists asked by default.
var DefaultLists = []BlockList{
	{"Spamhaus ZEN", "zen.spamhaus.org"},
	{"Barracuda", "b.barracudacentral.org"},
	{"SpamCop", "bl.spamcop.net"},
}

// Service runs the check. All parts are replaceable (tests use fakes).
type Service struct {
	Net         Resolver
	Dial        func(ctx context.Context, network, addr string) (net.Conn, error)
	Router      func(ctx context.Context) RouterInfo
	DeviceNames func() []string
	Targets     []string
	Lists       []BlockList
	// Timeout is the limit of every single probe (default 5 s).
	Timeout time.Duration
	Now     func() time.Time
}

func (s *Service) timeout() time.Duration {
	if s.Timeout > 0 {
		return s.Timeout
	}
	return 5 * time.Second
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// ---------------------------------------------------------------- input validation

var (
	domainRe   = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)
	selectorRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,40}[a-z0-9])?$`)
)

// internalTLDs are never public mail domains.
var internalTLDs = map[string]bool{"local": true, "localhost": true, "lan": true, "home": true, "internal": true, "intranet": true,
	"corp": true, "private": true, "test": true, "invalid": true, "example": true, "arpa": true, "localdomain": true, "box": true,
	"onion": true, "fritz": true, "gateway": true}

// ValidDomain normalises and checks a mail domain: a public name with at least two labels, ASCII
// letters, digits and hyphens only. IP addresses, internal names, localhost and anything with
// special characters are refused.
func ValidDomain(in string) (string, error) {
	d := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(in), "."))
	bad := func(why string) (string, error) {
		return "", model.Errorf(model.KindInvalid, "not a usable mail domain: %s", why)
	}
	switch {
	case d == "":
		return bad("empty")
	case len(d) > 253:
		return bad("too long")
	case net.ParseIP(d) != nil || net.ParseIP(strings.Trim(d, "[]")) != nil:
		return bad("an IP address is not a domain")
	case !domainRe.MatchString(d):
		return bad("only letters, digits, hyphens and dots, at least two labels")
	}
	labels := strings.Split(d, ".")
	if internalTLDs[labels[len(labels)-1]] {
		return bad("an internal name (." + labels[len(labels)-1] + ") has no public mail")
	}
	return d, nil
}

// ValidSelector checks a DKIM selector ("" is allowed: not known yet).
func ValidSelector(in string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(in))
	if s == "" {
		return "", nil
	}
	if !selectorRe.MatchString(s) {
		return "", model.Errorf(model.KindInvalid, "not a valid DKIM selector")
	}
	return s, nil
}

// ---------------------------------------------------------------- helpers

func notFound(err error) bool {
	var de *net.DNSError
	return errors.As(err, &de) && de.IsNotFound
}

func (s *Service) ctx(parent context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(parent, s.timeout())
}

type collector struct {
	mu sync.Mutex
	fs []Finding
}

func (c *collector) add(group, level, code string, kv ...any) {
	f := Finding{Group: group, Code: code, Level: level}
	for i := 0; i+1 < len(kv); i += 2 {
		if f.Args == nil {
			f.Args = map[string]any{}
		}
		f.Args[kv[i].(string)] = kv[i+1]
	}
	c.mu.Lock()
	c.fs = append(c.fs, f)
	c.mu.Unlock()
}

func (c *collector) has(code string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, f := range c.fs {
		if f.Code == code {
			return true
		}
	}
	return false
}

func lowerTrim(s string) string {
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(s), "."))
}

func ipStrings(ips []net.IP) []string {
	out := []string{}
	for _, ip := range ips {
		out = append(out, ip.String())
	}
	sort.Strings(out)
	return out
}

func containsIP(list []string, want string) bool {
	w := net.ParseIP(want)
	if w == nil {
		return false
	}
	for _, x := range list {
		if ip := net.ParseIP(x); ip != nil && ip.Equal(w) {
			return true
		}
	}
	return false
}

// cgnat is 100.64.0.0/10 (carrier-grade NAT).
var cgnat = &net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}

func privateWAN(s string) bool {
	ip := net.ParseIP(s)
	return ip != nil && (ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || cgnat.Contains(ip))
}

// txtLookup returns the TXT records of a name: found | absent | unknown.
func (s *Service) txtLookup(ctx context.Context, name string) ([]string, string, error) {
	c, cancel := s.ctx(ctx)
	defer cancel()
	v, err := s.Net.LookupTXT(c, name)
	switch {
	case err == nil && len(v) > 0:
		return v, "found", nil
	case err == nil || notFound(err):
		return nil, "absent", nil
	}
	return nil, "unknown", err
}

func withPrefix(records []string, prefix string) []string {
	var out []string
	for _, r := range records {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(r)), prefix) {
			out = append(out, strings.TrimSpace(r))
		}
	}
	return out
}

// ---------------------------------------------------------------- the check

// Check runs all probes for a mail domain. selector is the DKIM selector, if already known.
func (s *Service) Check(ctx context.Context, domainIn, selectorIn string) (Report, error) {
	domain, err := ValidDomain(domainIn)
	if err != nil {
		return Report{}, err
	}
	selector, err := ValidSelector(selectorIn)
	if err != nil {
		return Report{}, err
	}
	rep := Report{Domain: domain, At: s.now().Unix(), Findings: []Finding{}, Records: []Record{}}
	col := &collector{}

	// stage 1: router and the DNS records of the domain
	var ri RouterInfo
	var mx mxResult
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		if s.Router != nil {
			c, cancel := context.WithTimeout(ctx, 2*s.timeout())
			defer cancel()
			ri = s.Router(c)
		}
	}()
	go func() {
		defer wg.Done()
		mx = s.lookupMX(ctx, domain)
	}()
	wg.Wait()
	if ri.Reachable {
		rep.Router, rep.WAN4, rep.WAN6 = true, ri.WAN4, ri.WAN6
	}

	// the mail host: an own MX host (one that resolves to this line) or mail.<domain>
	host := "mail." + domain
	mxOwn := false
	for _, h := range mx.hosts {
		addrs := s.resolveHost(ctx, h.name)
		if (rep.WAN4 != "" && containsIP(addrs, rep.WAN4)) || (rep.WAN6 != "" && containsIP(addrs, rep.WAN6)) {
			host, mxOwn = h.name, true
			break
		}
	}
	rep.Host = host

	// stage 2: everything else in parallel
	var ptr ptrResult
	var out out25Result
	var bl blResult
	wg.Add(5)
	go func() { defer wg.Done(); s.dnsRecords(ctx, col, domain, selector, host, &rep, ri, mx, mxOwn) }()
	go func() { defer wg.Done(); ptr = s.reverse(ctx, col, host, rep.WAN4, rep.WAN6, rep.Router) }()
	go func() { defer wg.Done(); out = s.outgoing25(ctx, col) }()
	go func() { defer wg.Done(); bl = s.blocklists(ctx, col, rep.WAN4, rep.Router) }()
	go func() { defer wg.Done(); s.incoming25(col, ri) }()
	wg.Wait()

	rep.Verdict = s.assess(col, &rep, mxOwn, ptr, out, bl)
	rep.Records = s.records(domain, host, selector, rep, ri, col)
	col.add(GrSummary, LvInfo, "wan_dynamic")
	rep.Findings = col.sorted()
	return rep, nil
}

// levelOrder puts what needs attention first inside a group.
var levelOrder = map[string]int{LvError: 0, LvWarn: 1, LvInfo: 2, LvOK: 3}

var groupOrder = map[string]int{GrDNS: 0, GrReverse: 1, GrPort25: 2, GrBlocklst: 3, GrSummary: 4}

func (c *collector) sorted() []Finding {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := append([]Finding{}, c.fs...)
	sort.SliceStable(out, func(i, j int) bool {
		if groupOrder[out[i].Group] != groupOrder[out[j].Group] {
			return groupOrder[out[i].Group] < groupOrder[out[j].Group]
		}
		if levelOrder[out[i].Level] != levelOrder[out[j].Level] {
			return levelOrder[out[i].Level] < levelOrder[out[j].Level]
		}
		return out[i].Code < out[j].Code
	})
	return out
}

// ---------------------------------------------------------------- DNS records

type mxHost struct {
	name string
	pref uint16
}

type mxResult struct {
	hosts []mxHost
	state string // found | absent | null | unknown
	err   error
}

func (s *Service) lookupMX(ctx context.Context, domain string) mxResult {
	c, cancel := s.ctx(ctx)
	defer cancel()
	recs, err := s.Net.LookupMX(c, domain)
	if err != nil && !notFound(err) {
		// Go reports a "null MX" (a single "." target) as an error on some versions
		return mxResult{state: "unknown", err: err}
	}
	var r mxResult
	for _, m := range recs {
		h := lowerTrim(m.Host)
		if h == "" {
			r.state = "null"
			continue
		}
		r.hosts = append(r.hosts, mxHost{h, m.Pref})
	}
	sort.SliceStable(r.hosts, func(i, j int) bool { return r.hosts[i].pref < r.hosts[j].pref })
	switch {
	case len(r.hosts) > 0:
		r.state = "found"
	case r.state == "":
		r.state = "absent"
	}
	return r
}

// resolveHost returns the addresses (IPv4 and IPv6) of a name; an error is an empty list.
func (s *Service) resolveHost(ctx context.Context, name string) []string {
	c, cancel := s.ctx(ctx)
	defer cancel()
	ips, err := s.Net.LookupIP(c, "ip", name)
	if err != nil {
		return nil
	}
	return ipStrings(ips)
}

func hostNames(h []mxHost) []string {
	out := []string{}
	for _, x := range h {
		out = append(out, x.name)
	}
	return out
}

func (s *Service) dnsRecords(ctx context.Context, col *collector, domain, selector, host string, rep *Report, ri RouterInfo, mx mxResult, mxOwn bool) {
	var wg sync.WaitGroup
	run := func(f func()) { wg.Add(1); go func() { defer wg.Done(); f() }() }

	// MX
	run(func() {
		switch {
		case mx.state == "unknown":
			col.add(GrDNS, LvInfo, "mx_unknown", "error", errText(mx.err))
		case mx.state == "null":
			col.add(GrDNS, LvInfo, "mx_null")
		case mx.state == "absent":
			col.add(GrDNS, LvInfo, "mx_missing", "host", host)
		case mxOwn:
			col.add(GrDNS, LvOK, "mx_ok", "hosts", hostNames(mx.hosts))
		case !rep.Router || rep.WAN4 == "":
			col.add(GrDNS, LvInfo, "mx_unverified", "hosts", hostNames(mx.hosts))
		default:
			own := false
			for _, h := range mx.hosts {
				if h.name == domain || strings.HasSuffix(h.name, "."+domain) {
					own = true
				}
			}
			if own {
				col.add(GrDNS, LvWarn, "mx_mismatch", "hosts", hostNames(mx.hosts), "wan", rep.WAN4)
			} else {
				col.add(GrDNS, LvWarn, "mx_foreign", "hosts", hostNames(mx.hosts))
			}
		}
	})
	// the mail host
	run(func() {
		c, cancel := s.ctx(ctx)
		defer cancel()
		ips, err := s.Net.LookupIP(c, "ip", host)
		addrs := ipStrings(ips)
		switch {
		case err != nil && !notFound(err):
			col.add(GrDNS, LvInfo, "host_unknown", "host", host, "error", errText(err))
		case len(addrs) == 0:
			col.add(GrDNS, LvWarn, "host_missing", "host", host)
		case !rep.Router:
			col.add(GrDNS, LvInfo, "host_unverified", "host", host, "addresses", addrs)
		case containsIP(addrs, rep.WAN4) || containsIP(addrs, rep.WAN6):
			col.add(GrDNS, LvOK, "host_ok", "host", host, "addresses", addrs)
		default:
			col.add(GrDNS, LvWarn, "host_mismatch", "host", host, "addresses", addrs, "wan", rep.WAN4)
		}
	})
	// SPF
	run(func() {
		txt, st, err := s.txtLookup(ctx, domain)
		if st == "unknown" {
			col.add(GrDNS, LvInfo, "spf_unknown", "error", errText(err))
			return
		}
		spf := withPrefix(txt, "v=spf1")
		switch {
		case len(spf) == 0:
			col.add(GrDNS, LvWarn, "spf_missing")
		case len(spf) > 1:
			col.add(GrDNS, LvError, "spf_multiple", "count", len(spf))
		case strings.Contains(" "+strings.ToLower(spf[0])+" ", " +all ") || strings.Contains(" "+strings.ToLower(spf[0])+" ", " ?all "):
			col.add(GrDNS, LvWarn, "spf_permissive", "record", spf[0])
		default:
			col.add(GrDNS, LvOK, "spf_ok", "record", spf[0])
		}
	})
	// DKIM
	run(func() {
		if selector == "" {
			col.add(GrDNS, LvInfo, "dkim_after_install")
			return
		}
		name := selector + "._domainkey." + domain
		txt, st, err := s.txtLookup(ctx, name)
		switch {
		case st == "unknown":
			col.add(GrDNS, LvInfo, "dkim_unknown", "selector", selector, "error", errText(err))
		case len(withPrefix(txt, "v=dkim1")) > 0 || (st == "found" && strings.Contains(strings.ToLower(strings.Join(txt, "")), "p=")):
			col.add(GrDNS, LvOK, "dkim_ok", "selector", selector)
		default:
			col.add(GrDNS, LvWarn, "dkim_missing", "selector", selector, "name", name)
		}
	})
	// DMARC
	run(func() {
		txt, st, err := s.txtLookup(ctx, "_dmarc."+domain)
		if st == "unknown" {
			col.add(GrDNS, LvInfo, "dmarc_unknown", "error", errText(err))
			return
		}
		d := withPrefix(txt, "v=dmarc1")
		if len(d) == 0 {
			col.add(GrDNS, LvWarn, "dmarc_missing")
			return
		}
		pol := "none"
		for _, part := range strings.Split(d[0], ";") {
			if k, v, ok := strings.Cut(strings.TrimSpace(part), "="); ok && strings.EqualFold(strings.TrimSpace(k), "p") {
				pol = strings.ToLower(strings.TrimSpace(v))
			}
		}
		if pol == "none" {
			col.add(GrDNS, LvInfo, "dmarc_none", "record", d[0])
		} else {
			col.add(GrDNS, LvOK, "dmarc_ok", "policy", pol, "record", d[0])
		}
	})
	// MTA-STS and TLS reporting: optional
	run(func() {
		txt, st, _ := s.txtLookup(ctx, "_mta-sts."+domain)
		switch {
		case len(withPrefix(txt, "v=stsv1")) > 0:
			col.add(GrDNS, LvOK, "mta_sts_ok")
		case st == "unknown":
			col.add(GrDNS, LvInfo, "mta_sts_unknown")
		default:
			col.add(GrDNS, LvInfo, "mta_sts_missing")
		}
	})
	run(func() {
		txt, st, _ := s.txtLookup(ctx, "_smtp._tls."+domain)
		switch {
		case len(withPrefix(txt, "v=tlsrptv1")) > 0:
			col.add(GrDNS, LvOK, "tls_rpt_ok")
		case st == "unknown":
			col.add(GrDNS, LvInfo, "tls_rpt_unknown")
		default:
			col.add(GrDNS, LvInfo, "tls_rpt_missing")
		}
	})
	wg.Wait()
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	var de *net.DNSError
	if errors.As(err, &de) {
		switch {
		case de.IsTimeout:
			return "timeout"
		case de.IsTemporary:
			return "temporary failure"
		}
		return de.Err
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	return err.Error()
}

// ---------------------------------------------------------------- reverse DNS

type ptrResult struct {
	state string // ok | bad | unknown
	why   string
}

// genericPTRWords mark the automatic names providers give to home lines.
var genericPTRWords = []string{"dip0", "dynamic", "dyn", "pool", "dsl", "ipconnect", "cable", "customer", "dhcp", "ppp", "broadband", "adsl", "cpe", "static-ip"}

func genericPTR(name, ip string) bool {
	n := strings.ToLower(name)
	for _, w := range genericPTRWords {
		if strings.Contains(n, w) {
			return true
		}
	}
	if p := net.ParseIP(ip); p != nil && p.To4() != nil {
		o := strings.Split(p.String(), ".")
		if strings.Contains(n, strings.Join(o, "-")) || strings.Contains(n, strings.Join(o, ".")) {
			return true
		}
	}
	return false
}

func (s *Service) reverse(ctx context.Context, col *collector, host, wan4, wan6 string, router bool) ptrResult {
	if !router || wan4 == "" {
		col.add(GrReverse, LvWarn, "wan_unknown")
		col.add(GrReverse, LvInfo, "ptr_unknown", "reason", "no_wan")
		return ptrResult{state: "unknown"}
	}
	if privateWAN(wan4) {
		col.add(GrReverse, LvError, "wan_private", "wan", wan4)
		return ptrResult{state: "bad", why: "wan_private"}
	}
	res := s.ptrOne(ctx, col, "ptr", host, wan4)
	if wan6 != "" {
		s.ptrOne(ctx, col, "ptr6", host, wan6)
	}
	return res
}

// ptrOne checks one address: the reverse name must be the mail host and the host must resolve back.
func (s *Service) ptrOne(ctx context.Context, col *collector, prefix, host, ip string) ptrResult {
	c, cancel := s.ctx(ctx)
	defer cancel()
	names, err := s.Net.LookupAddr(c, ip)
	lvBad := LvWarn
	if prefix == "ptr6" {
		lvBad = LvInfo
	}
	if err != nil && !notFound(err) {
		col.add(GrReverse, LvInfo, prefix+"_unknown", "wan", ip, "error", errText(err))
		return ptrResult{state: "unknown"}
	}
	var clean []string
	for _, n := range names {
		clean = append(clean, lowerTrim(n))
	}
	sort.Strings(clean)
	if len(clean) == 0 {
		col.add(GrReverse, lvBad, prefix+"_missing", "wan", ip, "host", host)
		return ptrResult{state: "bad", why: prefix + "_missing"}
	}
	for _, n := range clean {
		if n != host {
			continue
		}
		if containsIP(s.resolveHost(ctx, n), ip) {
			col.add(GrReverse, LvOK, prefix+"_ok", "wan", ip, "ptr", n)
			return ptrResult{state: "ok"}
		}
		col.add(GrReverse, lvBad, prefix+"_forward_mismatch", "wan", ip, "ptr", n)
		return ptrResult{state: "bad", why: prefix + "_forward_mismatch"}
	}
	col.add(GrReverse, lvBad, prefix+"_other", "wan", ip, "ptr", clean, "host", host, "generic", genericPTR(clean[0], ip))
	return ptrResult{state: "bad", why: prefix + "_other"}
}

// ---------------------------------------------------------------- port 25

type out25Result struct {
	open, rejected, blocked, unknown int
}

func (s *Service) outgoing25(ctx context.Context, col *collector) out25Result {
	targets := s.Targets
	if len(targets) == 0 {
		targets = DefaultTargets
	}
	var mu sync.Mutex
	var res out25Result
	var wg sync.WaitGroup
	for _, t := range targets {
		wg.Add(1)
		go func() {
			defer wg.Done()
			state, banner, reason := s.probe25(ctx, t)
			mu.Lock()
			defer mu.Unlock()
			switch state {
			case "open", "silent":
				res.open++
			case "rejected":
				res.open++ // the connection works; the target refuses this address
				res.rejected++
			case "blocked":
				res.blocked++
			default:
				res.unknown++
			}
			lv := map[string]string{"open": LvOK, "silent": LvInfo, "rejected": LvWarn, "blocked": LvWarn, "error": LvInfo}[state]
			args := []any{"target", t}
			if banner != "" {
				args = append(args, "banner", banner)
			}
			if reason != "" {
				args = append(args, "reason", reason)
			}
			col.add(GrPort25, lv, "out25_"+state, args...)
		}()
	}
	wg.Wait()
	return res
}

// probe25 connects, reads the greeting and quits. States: open (220), silent (connected, no
// greeting in time), rejected (connected, greeting is not 220), blocked (no connection), error
// (the name could not be resolved: unknown).
func (s *Service) probe25(ctx context.Context, target string) (state, banner, reason string) {
	c, cancel := s.ctx(ctx)
	defer cancel()
	dial := s.Dial
	if dial == nil {
		d := &net.Dialer{}
		dial = d.DialContext
	}
	conn, err := dial(c, "tcp", target)
	if err != nil {
		var de *net.DNSError
		switch {
		case errors.As(err, &de):
			return "error", "", "dns"
		case errors.Is(err, syscall.ECONNREFUSED):
			return "blocked", "", "refused"
		case errors.Is(err, context.DeadlineExceeded) || isTimeout(err):
			return "blocked", "", "timeout"
		}
		return "blocked", "", "unreachable"
	}
	defer conn.Close()
	if dl, ok := c.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	line, ok := readGreeting(conn)
	if !ok {
		return "silent", "", ""
	}
	if strings.HasPrefix(line, "220") {
		_, _ = conn.Write([]byte("QUIT\r\n"))
		return "open", "", ""
	}
	if len(line) > 120 {
		line = line[:120]
	}
	return "rejected", line, ""
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// readGreeting reads the first reply (multi-line replies "220-…" end with "220 …").
func readGreeting(conn net.Conn) (string, bool) {
	buf := make([]byte, 0, 512)
	one := make([]byte, 256)
	for len(buf) < 2048 {
		n, err := conn.Read(one)
		buf = append(buf, one[:n]...)
		lines := strings.Split(strings.ReplaceAll(string(buf), "\r", ""), "\n")
		for _, l := range lines {
			if len(l) >= 4 && l[3] == ' ' {
				return strings.TrimSpace(l), true
			}
		}
		if err != nil {
			if len(buf) > 0 {
				return strings.TrimSpace(lines[0]), true
			}
			return "", false
		}
	}
	return strings.TrimSpace(string(buf)), len(buf) > 0
}

// incoming25 only reads the forwards of the router; nothing connects from outside.
func (s *Service) incoming25(col *collector, ri RouterInfo) {
	col.add(GrPort25, LvInfo, "in25_note")
	if !ri.Reachable {
		col.add(GrPort25, LvInfo, "in25_unknown")
		return
	}
	for _, sh := range ri.Shares {
		if strings.EqualFold(sh.Protocol, "TCP") && sh.External == 25 && sh.Active {
			if containsIP(ri.OwnIPv4, sh.Target) {
				col.add(GrPort25, LvOK, "in25_forwarded", "internal", sh.Intern)
				return
			}
			col.add(GrPort25, LvWarn, "in25_other_device", "target", sh.Target)
			return
		}
	}
	col.add(GrPort25, LvInfo, "in25_not_forwarded")
}

// ---------------------------------------------------------------- block lists

type blResult struct {
	listed, unknown, clean int
	pbl                    bool
}

// reverseIPv4 turns 1.2.3.4 into 4.3.2.1.
func reverseIPv4(ip string) string {
	p := net.ParseIP(ip).To4()
	if p == nil {
		return ""
	}
	return fmt.Sprintf("%d.%d.%d.%d", p[3], p[2], p[1], p[0])
}

func (s *Service) blocklists(ctx context.Context, col *collector, wan4 string, router bool) blResult {
	lists := s.Lists
	if len(lists) == 0 {
		lists = DefaultLists
	}
	var res blResult
	rev := reverseIPv4(wan4)
	if !router || rev == "" {
		col.add(GrBlocklst, LvInfo, "dnsbl_unknown", "list", "", "reason", "no_wan")
		res.unknown = len(lists)
		return res
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, l := range lists {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, cancel := s.ctx(ctx)
			defer cancel()
			ips, err := s.Net.LookupIP(c, "ip4", rev+"."+l.Zone)
			mu.Lock()
			defer mu.Unlock()
			codes := ipStrings(ips)
			switch {
			case err != nil && !notFound(err):
				res.unknown++
				col.add(GrBlocklst, LvInfo, "dnsbl_unknown", "list", l.Name, "reason", errText(err))
			case err != nil || len(ips) == 0:
				res.clean++
				col.add(GrBlocklst, LvOK, "dnsbl_clean", "list", l.Name)
			case refusedAnswer(codes):
				// 127.255.255.x: the list refuses to answer this resolver (open resolver, quota): not a verdict
				res.unknown++
				col.add(GrBlocklst, LvInfo, "dnsbl_unknown", "list", l.Name, "reason", "refused")
			case onlyPBL(codes):
				res.listed++
				res.pbl = true
				col.add(GrBlocklst, LvWarn, "dnsbl_pbl", "list", l.Name, "codes", codes)
			default:
				res.listed++
				col.add(GrBlocklst, LvWarn, "dnsbl_listed", "list", l.Name, "codes", codes)
			}
		}()
	}
	wg.Wait()
	return res
}

func refusedAnswer(codes []string) bool {
	for _, c := range codes {
		if strings.HasPrefix(c, "127.255.255.") {
			return true
		}
	}
	return false
}

// onlyPBL: the Spamhaus Policy Block List (127.0.0.10 and .11) lists address ranges of home and
// dynamic lines that must not deliver mail directly.
func onlyPBL(codes []string) bool {
	if len(codes) == 0 {
		return false
	}
	for _, c := range codes {
		if c != "127.0.0.10" && c != "127.0.0.11" {
			return false
		}
	}
	return true
}

// ---------------------------------------------------------------- assessment

func (s *Service) assess(col *collector, rep *Report, mxOwn bool, ptr ptrResult, out out25Result, bl blResult) Verdict {
	v := Verdict{ReceiveMissing: []string{}, SendDirectWhy: []string{}}
	// receiving
	switch {
	case !rep.Router:
		v.Receive = "unknown"
	default:
		if privateWAN(rep.WAN4) {
			v.ReceiveMissing = append(v.ReceiveMissing, "wan_private")
		}
		if !mxOwn {
			v.ReceiveMissing = append(v.ReceiveMissing, "mx")
		}
		if !col.has("in25_forwarded") {
			v.ReceiveMissing = append(v.ReceiveMissing, "forward25")
		}
		v.Receive = "possible"
		if len(v.ReceiveMissing) > 0 {
			v.Receive = "steps_needed"
		}
	}
	// sending directly
	if ptr.state == "bad" {
		v.SendDirectWhy = append(v.SendDirectWhy, ptr.why)
	}
	if out.blocked > 0 && out.open == 0 {
		v.SendDirectWhy = append(v.SendDirectWhy, "out25_blocked")
	}
	if out.rejected > 0 {
		v.SendDirectWhy = append(v.SendDirectWhy, "out25_rejected")
	}
	if bl.pbl {
		v.SendDirectWhy = append(v.SendDirectWhy, "dnsbl_pbl")
	}
	if bl.listed > 0 && !(bl.pbl && bl.listed == 1) {
		v.SendDirectWhy = append(v.SendDirectWhy, "dnsbl_listed")
	}
	switch {
	case len(v.SendDirectWhy) > 0:
		v.SendDirect = "not_recommended"
	case ptr.state == "unknown" || out.open == 0 || bl.unknown > 0 || (bl.clean == 0):
		v.SendDirect = "unknown"
	default:
		v.SendDirect = "possible"
	}
	v.Relay = "recommended"
	if v.SendDirect == "possible" {
		v.Relay = "optional"
	}
	return v
}

// ---------------------------------------------------------------- recommended records

func (s *Service) records(domain, host, selector string, rep Report, ri RouterInfo, col *collector) []Record {
	has := func(code string) bool { return col.has(code) }
	var out []Record
	out = append(out, Record{Purpose: "mx", Type: "MX", Name: domain, Value: "10 " + host + ".", Present: has("mx_ok")})
	// the host: a CNAME to the dynamic DNS name when there is one, else the WAN address
	ddns := ""
	if s.DeviceNames != nil {
		for _, n := range s.DeviceNames() {
			if n = lowerTrim(n); strings.Contains(n, ".") && net.ParseIP(n) == nil {
				ddns = n
				break
			}
		}
	}
	switch {
	case ddns != "":
		out = append(out, Record{Purpose: "host", Type: "CNAME", Name: host, Value: ddns + ".", Present: has("host_ok")})
	case rep.WAN4 != "" && !privateWAN(rep.WAN4):
		out = append(out, Record{Purpose: "host", Type: "A", Name: host, Value: rep.WAN4, Present: has("host_ok")})
	default:
		out = append(out, Record{Purpose: "host", Type: "A", Name: host, Value: "", Needs: "wan", Present: has("host_ok")})
	}
	alt := "v=spf1 mx ~all"
	if rep.WAN4 != "" && !privateWAN(rep.WAN4) {
		alt = "v=spf1 mx ip4:" + rep.WAN4 + " ~all"
	}
	out = append(out, Record{Purpose: "spf", Type: "TXT", Name: domain, Value: "v=spf1 include:RELAY-SPF-DOMAIN ~all", Alt: alt, Needs: "relay_include", Present: has("spf_ok")})
	sel := selector
	if sel == "" {
		sel = "SELECTOR"
	}
	out = append(out, Record{Purpose: "dkim", Type: "TXT", Name: sel + "._domainkey." + domain, Value: "", Needs: "dkim_key", Present: has("dkim_ok")})
	out = append(out, Record{Purpose: "dmarc", Type: "TXT", Name: "_dmarc." + domain, Value: "v=DMARC1; p=none", Present: has("dmarc_ok") || has("dmarc_none")})
	return out
}
