package mailcheck

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"nasportal/internal/assistants"
	"nasportal/internal/model"
)

// fakeNet answers from maps; a name in fail returns that error, a name that is missing is "not found".
type fakeNet struct {
	mx   map[string][]*net.MX
	txt  map[string][]string
	ips  map[string][]string
	addr map[string][]string
	fail map[string]error
}

func nf(name string) error { return &net.DNSError{Err: "no such host", Name: name, IsNotFound: true} }

func (f *fakeNet) err(n string) error { return f.fail[n] }

func (f *fakeNet) LookupMX(_ context.Context, n string) ([]*net.MX, error) {
	if e := f.err(n); e != nil {
		return nil, e
	}
	if v, ok := f.mx[n]; ok {
		return v, nil
	}
	return nil, nf(n)
}
func (f *fakeNet) LookupTXT(_ context.Context, n string) ([]string, error) {
	if e := f.err(n); e != nil {
		return nil, e
	}
	if v, ok := f.txt[n]; ok {
		return v, nil
	}
	return nil, nf(n)
}
func (f *fakeNet) LookupIP(_ context.Context, network, n string) ([]net.IP, error) {
	if e := f.err(n); e != nil {
		return nil, e
	}
	v, ok := f.ips[n]
	if !ok {
		return nil, nf(n)
	}
	var out []net.IP
	for _, s := range v {
		ip := net.ParseIP(s)
		if network == "ip4" && ip.To4() == nil {
			continue
		}
		out = append(out, ip)
	}
	if len(out) == 0 {
		return nil, nf(n)
	}
	return out, nil
}
func (f *fakeNet) LookupAddr(_ context.Context, a string) ([]string, error) {
	if e := f.err(a); e != nil {
		return nil, e
	}
	if v, ok := f.addr[a]; ok {
		return v, nil
	}
	return nil, nf(a)
}

// fakeDial: per target a greeting, an error or "hang" (blocks until the context ends).
type fakeDial map[string]string

func (d fakeDial) dial(ctx context.Context, _, addr string) (net.Conn, error) {
	g, ok := d[addr]
	switch {
	case !ok || g == "hang":
		<-ctx.Done()
		return nil, ctx.Err()
	case g == "refused":
		return nil, &net.OpError{Op: "dial", Err: errors.New("connection refused")}
	case g == "dns":
		return nil, &net.DNSError{Err: "no such host", Name: addr, IsNotFound: true}
	}
	c1, c2 := net.Pipe()
	go func() {
		defer c2.Close()
		if g != "silent" {
			_, _ = c2.Write([]byte(g))
		}
		buf := make([]byte, 16)
		_ = c2.SetReadDeadline(time.Now().Add(2 * time.Second))
		_, _ = c2.Read(buf)
	}()
	return c1, nil
}

const wan = "93.0.113.7"

func newSvc(n *fakeNet, d fakeDial, ri RouterInfo) *Service {
	return &Service{Net: n, Dial: d.dial, Router: func(context.Context) RouterInfo { return ri },
		Targets: []string{"a.example:25", "b.example:25"}, Timeout: 80 * time.Millisecond,
		DeviceNames: func() []string { return []string{"home.example.net"} },
		Now:         func() time.Time { return time.Unix(1000, 0) }}
}

func home() RouterInfo {
	return RouterInfo{Reachable: true, WAN4: wan, OwnIPv4: []string{"192.168.1.5"}}
}

func codes(r Report, group string) map[string]Finding {
	m := map[string]Finding{}
	for _, f := range r.Findings {
		if f.Group == group {
			m[f.Code] = f
		}
	}
	return m
}

// the typical home line: no PTR (generic name), port 25 closed, Spamhaus PBL
func TestHomeScenario(t *testing.T) {
	n := &fakeNet{
		ips:  map[string][]string{"7.113.0.93.zen.spamhaus.org": {"127.0.0.10"}},
		addr: map[string][]string{wan: {"p5b.dip0.t-ipconnect.de."}},
	}
	s := newSvc(n, fakeDial{"a.example:25": "hang", "b.example:25": "refused"}, home())
	r, err := s.Check(context.Background(), "Example.ORG.", "")
	if err != nil {
		t.Fatal(err)
	}
	if r.Domain != "example.org" || r.Host != "mail.example.org" || r.WAN4 != wan {
		t.Fatalf("%+v", r)
	}
	if r.Verdict.SendDirect != "not_recommended" || r.Verdict.Relay != "recommended" || r.Verdict.Receive != "steps_needed" {
		t.Fatalf("verdict %+v", r.Verdict)
	}
	why := strings.Join(r.Verdict.SendDirectWhy, ",")
	for _, w := range []string{"ptr_other", "out25_blocked", "dnsbl_pbl"} {
		if !strings.Contains(why, w) {
			t.Errorf("missing reason %s in %s", w, why)
		}
	}
	rev := codes(r, GrReverse)
	if f, ok := rev["ptr_other"]; !ok || f.Args["generic"] != true {
		t.Errorf("ptr_other %+v", rev)
	}
	p := codes(r, GrPort25)
	if p["out25_blocked"].Args["reason"] == nil || p["in25_not_forwarded"].Code == "" || p["in25_note"].Code == "" {
		t.Errorf("port25 %+v", p)
	}
	if codes(r, GrBlocklst)["dnsbl_pbl"].Code == "" || codes(r, GrBlocklst)["dnsbl_clean"].Code == "" {
		t.Errorf("blocklists %+v", codes(r, GrBlocklst))
	}
	d := codes(r, GrDNS)
	for _, c := range []string{"mx_missing", "host_missing", "spf_missing", "dmarc_missing", "dkim_after_install", "mta_sts_missing", "tls_rpt_missing"} {
		if d[c].Code == "" {
			t.Errorf("dns %s missing: %v", c, d)
		}
	}
	// the recommended records
	byP := map[string]Record{}
	for _, rc := range r.Records {
		byP[rc.Purpose] = rc
	}
	if byP["mx"].Value != "10 mail.example.org." || byP["host"].Type != "CNAME" || byP["host"].Value != "home.example.net." ||
		byP["dmarc"].Value != "v=DMARC1; p=none" || byP["spf"].Needs != "relay_include" || byP["spf"].Alt != "v=spf1 mx ip4:"+wan+" ~all" || byP["dkim"].Needs != "dkim_key" {
		t.Errorf("records %+v", r.Records)
	}
	for _, rc := range r.Records {
		if rc.Present {
			t.Errorf("%s should not be present", rc.Purpose)
		}
	}
}

func TestEverythingFine(t *testing.T) {
	n := &fakeNet{
		mx: map[string][]*net.MX{"example.org": {{Host: "mail.example.org.", Pref: 10}}},
		txt: map[string][]string{"example.org": {"v=spf1 include:relay.example ~all"}, "_dmarc.example.org": {"v=DMARC1; p=quarantine"}, "sel._domainkey.example.org": {"v=DKIM1; k=rsa; p=AAAA"},
			"_mta-sts.example.org": {"v=STSv1; id=1"}, "_smtp._tls.example.org": {"v=TLSRPTv1; rua=mailto:x@example.org"}},
		ips:  map[string][]string{"mail.example.org": {wan}},
		addr: map[string][]string{wan: {"mail.example.org."}},
	}
	ri := home()
	ri.Shares = []assistants.Share{{External: 25, Protocol: "TCP", Intern: 25, Target: "192.168.1.5", Active: true}}
	s := newSvc(n, fakeDial{"a.example:25": "220 hi\r\n", "b.example:25": "220-x\r\n220 y\r\n"}, ri)
	r, err := s.Check(context.Background(), "example.org", "sel")
	if err != nil {
		t.Fatal(err)
	}
	if r.Verdict.Receive != "possible" || r.Verdict.SendDirect != "possible" || r.Verdict.Relay != "optional" {
		t.Fatalf("verdict %+v", r.Verdict)
	}
	for _, f := range r.Findings {
		if f.Level == LvWarn || f.Level == LvError {
			t.Errorf("unexpected %s %s", f.Level, f.Code)
		}
	}
	for _, rc := range r.Records {
		if !rc.Present {
			t.Errorf("record %s should be present", rc.Purpose)
		}
	}
	if r.Records[0].Value != "10 mail.example.org." {
		t.Errorf("%v", r.Records[0])
	}
}

// every error or timeout means unknown, never ok
func TestUnknownIsNotOK(t *testing.T) {
	boom := &net.DNSError{Err: "server misbehaving", Name: "x", IsTemporary: true}
	n := &fakeNet{fail: map[string]error{
		"example.org": boom, "_dmarc.example.org": boom, "mail.example.org": boom, wan: boom,
		"7.113.0.93.zen.spamhaus.org": boom, "7.113.0.93.b.barracudacentral.org": boom, "7.113.0.93.bl.spamcop.net": boom,
	}}
	// MX of the domain also fails (the key is the same name as the SPF lookup)
	s := newSvc(n, fakeDial{"a.example:25": "dns", "b.example:25": "hang"}, home())
	r, err := s.Check(context.Background(), "example.org", "")
	if err != nil {
		t.Fatal(err)
	}
	if r.Verdict.SendDirect == "possible" {
		t.Fatalf("unknown must not be ok: %+v", r.Verdict)
	}
	d, rev, bl := codes(r, GrDNS), codes(r, GrReverse), codes(r, GrBlocklst)
	for _, c := range []string{"mx_unknown", "spf_unknown", "dmarc_unknown", "host_unknown"} {
		if d[c].Code == "" {
			t.Errorf("want %s: %v", c, d)
		}
	}
	if rev["ptr_unknown"].Code == "" {
		t.Errorf("ptr: %v", rev)
	}
	if len(bl) != 1 || bl["dnsbl_unknown"].Code == "" {
		t.Errorf("bl: %v", bl)
	}
	// a name that cannot be resolved is not a blocked port
	if codes(r, GrPort25)["out25_error"].Code == "" {
		t.Errorf("port: %v", codes(r, GrPort25))
	}
}

func TestPort25States(t *testing.T) {
	cases := []struct {
		greet, state string
	}{
		{"220 ok\r\n", "out25_open"},
		{"554 your address is listed\r\n", "out25_rejected"},
		{"silent", "out25_silent"},
		{"refused", "out25_blocked"},
		{"hang", "out25_blocked"},
		{"dns", "out25_error"},
	}
	for _, c := range cases {
		s := newSvc(&fakeNet{}, fakeDial{"a.example:25": c.greet}, home())
		s.Targets = []string{"a.example:25"}
		col := &collector{}
		s.outgoing25(context.Background(), col)
		if len(col.fs) != 1 || col.fs[0].Code != c.state {
			t.Errorf("%q: %+v", c.greet, col.fs)
		}
	}
	// a rejected greeting is a reason against direct sending, a silent connect is not
	n := &fakeNet{}
	r, _ := newSvc(n, fakeDial{"a.example:25": "554 no\r\n", "b.example:25": "220 ok\r\n"}, home()).Check(context.Background(), "example.org", "")
	if !strings.Contains(strings.Join(r.Verdict.SendDirectWhy, ","), "out25_rejected") {
		t.Errorf("%v", r.Verdict)
	}
}

func TestDNSBLAnswers(t *testing.T) {
	n := &fakeNet{ips: map[string][]string{
		"7.113.0.93.zen.spamhaus.org":       {"127.255.255.254"}, // refused: not a verdict
		"7.113.0.93.b.barracudacentral.org": {"127.0.0.2"},
	}}
	r, _ := newSvc(n, fakeDial{}, home()).Check(context.Background(), "example.org", "")
	bl := codes(r, GrBlocklst)
	if bl["dnsbl_listed"].Args["list"] != "Barracuda" || bl["dnsbl_unknown"].Args["reason"] != "refused" || bl["dnsbl_clean"].Args["list"] != "SpamCop" {
		t.Errorf("%v", bl)
	}
	if len(bl) != 3 {
		t.Errorf("%v", bl)
	}
}

func TestPTRForwardMismatchAndPrivateWAN(t *testing.T) {
	n := &fakeNet{addr: map[string][]string{wan: {"mail.example.org"}}, ips: map[string][]string{"mail.example.org": {"203.0.113.9"}}}
	r, _ := newSvc(n, fakeDial{}, home()).Check(context.Background(), "example.org", "")
	if codes(r, GrReverse)["ptr_forward_mismatch"].Code == "" {
		t.Errorf("%v", codes(r, GrReverse))
	}
	ri := RouterInfo{Reachable: true, WAN4: "100.64.1.2"}
	r, _ = newSvc(&fakeNet{}, fakeDial{}, ri).Check(context.Background(), "example.org", "")
	if codes(r, GrReverse)["wan_private"].Level != LvError || r.Verdict.Receive != "steps_needed" || r.Verdict.SendDirect != "not_recommended" {
		t.Errorf("%v %+v", codes(r, GrReverse), r.Verdict)
	}
	// no router: nothing about the WAN is claimed
	r, _ = newSvc(&fakeNet{}, fakeDial{}, RouterInfo{}).Check(context.Background(), "example.org", "")
	if r.Verdict.Receive != "unknown" || r.Verdict.SendDirect == "possible" || codes(r, GrReverse)["wan_unknown"].Code == "" || r.WAN4 != "" {
		t.Errorf("%+v", r.Verdict)
	}
}

func TestMXCases(t *testing.T) {
	// foreign provider
	n := &fakeNet{mx: map[string][]*net.MX{"example.org": {{Host: "mx.provider.example.", Pref: 5}}}, ips: map[string][]string{"mx.provider.example": {"198.51.100.1"}}}
	r, _ := newSvc(n, fakeDial{}, home()).Check(context.Background(), "example.org", "")
	if codes(r, GrDNS)["mx_foreign"].Code == "" {
		t.Errorf("%v", codes(r, GrDNS))
	}
	// own name, wrong address (DDNS lag)
	n = &fakeNet{mx: map[string][]*net.MX{"example.org": {{Host: "mail.example.org.", Pref: 10}}}, ips: map[string][]string{"mail.example.org": {"198.51.100.1"}}}
	r, _ = newSvc(n, fakeDial{}, home()).Check(context.Background(), "example.org", "")
	if codes(r, GrDNS)["mx_mismatch"].Code == "" || codes(r, GrDNS)["host_mismatch"].Code == "" {
		t.Errorf("%v", codes(r, GrDNS))
	}
	// null MX
	n = &fakeNet{mx: map[string][]*net.MX{"example.org": {{Host: ".", Pref: 0}}}}
	r, _ = newSvc(n, fakeDial{}, home()).Check(context.Background(), "example.org", "")
	if codes(r, GrDNS)["mx_null"].Code == "" {
		t.Errorf("%v", codes(r, GrDNS))
	}
}

func TestSPFCases(t *testing.T) {
	for txt, want := range map[string]string{
		"v=spf1 +all":                      "spf_permissive",
		"v=spf1 ?all":                      "spf_permissive",
		"v=spf1 mx -all":                   "spf_ok",
		"v=spf1 mx -all|v=spf1 a ~all":     "spf_multiple",
		"google-site-verification=abc":     "spf_missing",
		"v=spf1 include:_spf.example ~all": "spf_ok",
	} {
		n := &fakeNet{txt: map[string][]string{"example.org": strings.Split(txt, "|")}}
		r, _ := newSvc(n, fakeDial{}, home()).Check(context.Background(), "example.org", "")
		if codes(r, GrDNS)[want].Code == "" {
			t.Errorf("%s: want %s, got %v", txt, want, codes(r, GrDNS))
		}
	}
	// DKIM selector present but no key
	r, _ := newSvc(&fakeNet{}, fakeDial{}, home()).Check(context.Background(), "example.org", "s1")
	if codes(r, GrDNS)["dkim_missing"].Args["name"] != "s1._domainkey.example.org" {
		t.Errorf("%v", codes(r, GrDNS))
	}
}

func TestValidDomain(t *testing.T) {
	for _, ok := range []string{"example.org", "Mail.Example.ORG.", "a-b.example.co.uk", " example.de "} {
		if _, err := ValidDomain(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "localhost", "example", "192.168.1.1", "1.2.3.4", "::1", "[::1]", "fritz.box", "nas.local", "x.lan", "home.arpa", "a b.example.org",
		"exa_mple.org", "example.org/x", "user@example.org", "example.org:25", "-a.example.org", "a..example.org", "bücher.de", "example.123", strings.Repeat("a", 64) + ".org",
		"example.org;rm", "*.example.org", "example.invalid", "x.internal"} {
		_, err := ValidDomain(bad)
		if err == nil {
			t.Errorf("%q must be refused", bad)
		} else if model.KindOf(err) != model.KindInvalid {
			t.Errorf("%q: kind %v", bad, model.KindOf(err))
		}
	}
	if _, err := ValidSelector("a_b"); err == nil {
		t.Error("selector with underscore")
	}
	if s, err := ValidSelector(" Default "); err != nil || s != "default" {
		t.Errorf("%q %v", s, err)
	}
	if _, err := newSvc(&fakeNet{}, fakeDial{}, home()).Check(context.Background(), "127.0.0.1", ""); err == nil {
		t.Error("IP accepted by Check")
	}
}

// the check never connects anywhere but the configured targets
func TestOnlyConfiguredTargetsAreDialled(t *testing.T) {
	var seen []string
	s := newSvc(&fakeNet{mx: map[string][]*net.MX{"example.org": {{Host: "evil.example.org.", Pref: 1}}}}, fakeDial{}, home())
	s.Dial = func(_ context.Context, _, addr string) (net.Conn, error) {
		seen = append(seen, addr)
		return nil, errors.New("no")
	}
	if _, err := s.Check(context.Background(), "example.org", ""); err != nil {
		t.Fatal(err)
	}
	for _, a := range seen {
		if a != "a.example:25" && a != "b.example:25" {
			t.Errorf("dialled %s", a)
		}
	}
	if len(DefaultTargets) != 2 {
		t.Error("default targets")
	}
}

func TestTimeoutBound(t *testing.T) {
	s := newSvc(&fakeNet{}, fakeDial{}, home()) // both targets hang
	start := time.Now()
	if _, err := s.Check(context.Background(), "example.org", ""); err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > 3*time.Second {
		t.Errorf("took %v", time.Since(start))
	}
}
