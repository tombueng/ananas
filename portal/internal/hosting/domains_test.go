package hosting

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"nasportal/internal/assistants"
	"nasportal/internal/model"
)

// domainRig adds the fake network and certbot to a rig and creates a site "blog" for tenant meier
// with the domain blog.example.net (not covered by the certificate of the fake gateway).
func domainRig(t *testing.T) (*rig, *FakeNet, *FakeCertbot) {
	t.Helper()
	r := newRig(t)
	n, cb := NewFakeNet(), NewFakeCertbot()
	n.IPs["blog.example.net"] = []string{"203.0.113.7"}
	cb.OnIssue = func(d string) { r.gw.AddCert(d) }
	r.gw.Strict = true
	r.svc.Net, r.svc.Certbot = n, cb
	r.svc.DomainSuffixes = []string{"example.net", "example.org"}
	r.must(anna, create("blog", "static", "blog.example.net"))
	return r, n, cb
}

func codes(rep DomainReport, level string) []string {
	var out []string
	for _, f := range rep.Findings {
		if f.Level == level {
			out = append(out, f.Code)
		}
	}
	return out
}

func has(rep DomainReport, code string) bool {
	for _, f := range rep.Findings {
		if f.Code == code {
			return true
		}
	}
	return false
}

func certReq(domain string, test bool) Request {
	r := Request{Action: ActDomainCert, ID: "blog", Domain: domain, Test: test}
	if !test {
		r.Confirm = domain
	}
	return r
}

func TestDomainCheckDNS(t *testing.T) {
	r, n, _ := domainRig(t)
	ctx := context.Background()
	check := func(domain string) DomainReport {
		t.Helper()
		rep, err := r.svc.DomainCheck(ctx, anna, "blog", domain)
		if err != nil {
			t.Fatal(err)
		}
		return rep
	}
	// resolves to the WAN address of the router
	rep := check("blog.example.net")
	if !rep.Ready || rep.DNS != "ok" || !has(rep, "dns_ok") || !has(rep, "port80_forwarded") || !has(rep, "email_known") {
		t.Errorf("clean case: %+v", rep)
	}
	// resolves elsewhere
	n.IPs["blog.example.net"] = []string{"198.51.100.9"}
	rep = check("blog.example.net")
	if rep.Ready || rep.DNS != "mismatch" || !has(rep, "dns_mismatch") {
		t.Errorf("wrong address: %+v", rep)
	}
	// does not resolve at all
	delete(n.IPs, "blog.example.net")
	rep = check("blog.example.net")
	if rep.Ready || rep.DNS != "none" || !has(rep, "dns_not_resolved") {
		t.Errorf("missing record: %+v", rep)
	}
	// CNAME to the name of the device counts as fine, also with another address
	n.CNAMEs["blog.example.net"] = "home.example.net"
	n.IPs["home.example.net"] = []string{"198.51.100.9"}
	rep = check("blog.example.net")
	if !rep.Ready || rep.DNS != "cname" || !has(rep, "dns_cname_ok") || !has(rep, "dns_cname_ip_differs") {
		t.Errorf("cname: %+v", rep)
	}
	// a CNAME to some other name is judged by the addresses
	n.CNAMEs["blog.example.net"] = "elsewhere.example.net"
	n.IPs["elsewhere.example.net"] = []string{"203.0.113.7"}
	if rep = check("blog.example.net"); !rep.Ready || rep.DNS != "ok" {
		t.Errorf("cname to the same address: %+v", rep)
	}
	// router unknown: only a warning, the name is still resolved
	delete(n.CNAMEs, "blog.example.net")
	n.IPs["blog.example.net"] = []string{"198.51.100.9"}
	n.Info = RouterInfo{}
	rep = check("blog.example.net")
	if !rep.Ready || !has(rep, "dns_router_unknown") || !has(rep, "port80_unknown") {
		t.Errorf("router unknown: %+v", rep)
	}
	// an AAAA record that is not an address of this device is a warning (Let's Encrypt prefers IPv6)
	n.Info = NewFakeNet().Info
	n.IPs["blog.example.net"] = []string{"203.0.113.7", "2001:db8::99"}
	if rep = check("blog.example.net"); !rep.Ready || !has(rep, "dns_aaaa_unverified") {
		t.Errorf("aaaa: %+v", rep)
	}
}

func TestDomainCheckPort80(t *testing.T) {
	r, n, _ := domainRig(t)
	ctx := context.Background()
	n.Info.Shares = nil
	rep, _ := r.svc.DomainCheck(ctx, anna, "blog", "blog.example.net")
	if !has(rep, "port80_not_forwarded") || !rep.Ready {
		t.Errorf("no forward is a hint, not a blocker: %+v", rep)
	}
	n.Info.Shares = []assistants.Share{{Protocol: "TCP", External: 80, Intern: 80, Target: "192.168.1.99", Active: true}}
	if rep, _ = r.svc.DomainCheck(ctx, anna, "blog", "blog.example.net"); !has(rep, "port80_other_device") {
		t.Errorf("forward to another device: %+v", rep)
	}
}

func TestDomainCheckName(t *testing.T) {
	r, _, _ := domainRig(t)
	ctx := context.Background()
	for _, bad := range []string{"", "192.168.1.5", "localhost", "*.example.net", "nas.local", "printer.fritz.box", "a b.example.net", strings.Repeat("a", 250) + ".org"} {
		rep, err := r.svc.DomainCheck(ctx, anna, "blog", bad)
		if err != nil || rep.Ready || !has(rep, "name_invalid") {
			t.Errorf("%q: %v %+v", bad, err, rep)
		}
	}
	// valid, but not a domain of the site
	if rep, _ := r.svc.DomainCheck(ctx, anna, "blog", "other.example.net"); rep.Ready || !has(rep, "not_site_domain") {
		t.Errorf("foreign domain: %+v", rep)
	}
}

func TestDomainCheckCoveredNeedsNoCertificate(t *testing.T) {
	r, n, cb := domainRig(t)
	n.IPs["blog.example.org"] = []string{"203.0.113.7"}
	r.must(anna, Request{Action: ActSettings, ID: "blog", Domains: &[]string{"blog.example.org"}})
	rep, err := r.svc.DomainCheck(context.Background(), anna, "blog", "blog.example.org")
	if err != nil || !rep.Covered || rep.Ready || !has(rep, "covered") || rep.Expires == "" {
		t.Fatalf("%v %+v", err, rep)
	}
	out := r.must(anna, certReq("blog.example.org", false))
	if len(cb.Calls) != 0 || !strings.Contains(out, "nothing to request") {
		t.Errorf("certbot ran although the name is covered: %v\n%s", cb.Calls, out)
	}
}

func TestDomainCertificateRunsCertbotExactly(t *testing.T) {
	r, _, cb := domainRig(t)
	if _, ok := r.gw.Sites["blog"]; ok || r.site("blog").Gateway.OK {
		t.Fatal("the vhost exists before the certificate does")
	}
	out := r.must(anna, certReq("blog.example.net", false))
	if len(cb.Calls) != 1 {
		t.Fatalf("calls: %v\n%s", cb.Calls, out)
	}
	want := []string{"certonly", "--webroot", "-w", "/var/www/acme", "-d", "blog.example.net", "--non-interactive", "--agree-tos",
		"--keep-until-expiring", "--cert-name", "blog.example.net"}
	if !reflect.DeepEqual(cb.Calls[0], want) {
		t.Errorf("args\n got %v\nwant %v", cb.Calls[0], want)
	}
	// the vhost was written again and the record says so
	if _, ok := r.gw.Sites["blog"]; !ok || !r.site("blog").Gateway.OK {
		t.Errorf("gateway not updated: %+v %+v", r.gw.Sites, r.site("blog").Gateway)
	}
	if !strings.Contains(out, "gateway updated") {
		t.Errorf("log: %s", out)
	}
	if c := r.svc.Gateway.Cert("blog.example.net"); !c.OK {
		t.Error("the gateway does not see the certificate")
	}
}

func TestDomainCertificateWebrootAndEmailOfCertbot(t *testing.T) {
	r, _, cb := domainRig(t)
	cb.State.Webroot = "/srv/acme"
	cb.State.Account, cb.State.Email = false, "root@example.net" // no account on the server yet: the address of another account is used
	r.must(anna, certReq("blog.example.net", false))
	want := []string{"certonly", "--webroot", "-w", "/srv/acme", "-d", "blog.example.net", "--non-interactive", "--agree-tos",
		"--keep-until-expiring", "--cert-name", "blog.example.net", "--email", "root@example.net"}
	if !reflect.DeepEqual(cb.Calls[0], want) {
		t.Errorf("args\n got %v\nwant %v", cb.Calls[0], want)
	}
}

func TestDomainCertificateStagingDryRun(t *testing.T) {
	r, _, cb := domainRig(t)
	// no confirmation needed for a test; nothing is issued, the gateway stays as it is
	out := r.must(anna, certReq("blog.example.net", true))
	if len(cb.Calls) != 1 || cb.Calls[0][len(cb.Calls[0])-1] != "--dry-run" {
		t.Fatalf("calls: %v", cb.Calls)
	}
	if reflect.DeepEqual(cb.Tests, []bool{}) || !cb.Tests[len(cb.Tests)-1] {
		t.Errorf("the staging account was not asked for: %v", cb.Tests)
	}
	if r.gw.Cert("blog.example.net").OK {
		t.Error("a test issued a certificate")
	}
	if !strings.Contains(out, "nothing is issued") {
		t.Errorf("log: %s", out)
	}
	if _, ok := r.gw.Sites["blog"]; ok {
		t.Error("a test changed the gateway")
	}
}

func TestDomainCertificateNeedsConfirmation(t *testing.T) {
	r, _, cb := domainRig(t)
	for _, c := range []string{"", "blog", "BLOG.example.net.x"} {
		req := certReq("blog.example.net", false)
		req.Confirm = c
		if _, err := r.do(anna, req); model.KindOf(err) != model.KindInvalid {
			t.Errorf("confirm %q: %v", c, err)
		}
	}
	if len(cb.Calls) != 0 {
		t.Error("certbot ran without confirmation")
	}
	// a domain that is not on the site
	if _, err := r.do(anna, certReq("other.example.net", true)); model.KindOf(err) != model.KindInvalid {
		t.Errorf("foreign domain: %v", err)
	}
}

func TestDomainCertificateBlockedWithoutEmail(t *testing.T) {
	r, _, cb := domainRig(t)
	cb.State.Account, cb.State.Email = false, ""
	rep, _ := r.svc.DomainCheck(context.Background(), anna, "blog", "blog.example.net")
	if rep.Ready || !rep.NeedEmail || !has(rep, "email_missing") {
		t.Fatalf("%+v", rep)
	}
	out, err := r.do(anna, certReq("blog.example.net", false))
	if err == nil || !strings.Contains(err.Error(), "email_missing") || len(cb.Calls) != 0 {
		t.Fatalf("certbot ran without a contact address: %v %v\n%s", err, cb.Calls, out)
	}
	// the page asks and sends the address along: it goes to certbot only
	req := certReq("blog.example.net", false)
	req.Email = "me@example.net"
	r.must(anna, req)
	if len(cb.Calls) != 1 || !reflect.DeepEqual(cb.Calls[0][len(cb.Calls[0])-2:], []string{"--email", "me@example.net"}) {
		t.Errorf("calls: %v", cb.Calls)
	}
	raw, _ := os.ReadFile(filepath.Join(r.dir, "state", "sites.json"))
	if strings.Contains(string(raw), "me@example.net") {
		t.Error("the e-mail address was stored in sites.json")
	}
	// a bad address is refused up front
	req.Email = "-x@example.net"
	if _, err := r.do(anna, req); model.KindOf(err) != model.KindInvalid {
		t.Errorf("bad e-mail: %v", err)
	}
}

func TestDomainCertificateBlockedByDNSAndCertbot(t *testing.T) {
	r, n, cb := domainRig(t)
	n.IPs["blog.example.net"] = []string{"198.51.100.9"}
	if _, err := r.do(anna, certReq("blog.example.net", false)); err == nil || !strings.Contains(err.Error(), "dns_mismatch") {
		t.Errorf("%v", err)
	}
	n.IPs["blog.example.net"] = []string{"203.0.113.7"}
	cb.State.Installed = false
	rep, _ := r.svc.DomainCheck(context.Background(), anna, "blog", "blog.example.net")
	if rep.Ready || !has(rep, "certbot_missing") {
		t.Errorf("%+v", rep)
	}
	cb.State.Installed, cb.State.WebrootOK = true, false
	if rep, _ = r.svc.DomainCheck(context.Background(), anna, "blog", "blog.example.net"); rep.Ready || !has(rep, "webroot_missing") {
		t.Errorf("%+v", rep)
	}
	if len(cb.Calls) != 0 {
		t.Errorf("certbot ran: %v", cb.Calls)
	}
}

func TestDomainCertificateFailureShowsCertbotOutputAndStopsRepeats(t *testing.T) {
	r, _, cb := domainRig(t)
	cb.Err = errors.New("certbot failed (exit status 1): Some challenges have failed. | Timeout during connect (likely firewall problem)")
	cb.Output = []string{"Requesting a certificate for blog.example.net", "Detail: Timeout during connect (likely firewall problem)"}
	for i := 0; i < certFailLimit; i++ {
		out, err := r.do(anna, certReq("blog.example.net", false))
		if err == nil || !strings.Contains(err.Error(), "Timeout during connect") || !strings.Contains(out, "Timeout during connect") {
			t.Fatalf("run %d: %v\n%s", i, err, out)
		}
	}
	// the limit of failed validations is not tried again
	_, err := r.do(anna, certReq("blog.example.net", false))
	if err == nil || !strings.Contains(err.Error(), "limit") || len(cb.Calls) != certFailLimit {
		t.Errorf("%v calls=%d", err, len(cb.Calls))
	}
	// a test run is still possible
	cb.Err = nil
	r.must(anna, certReq("blog.example.net", true))
	if r.gw.Cert("blog.example.net").OK {
		t.Error("certificate after the test run")
	}
}

func TestDomainCertificateWarnsWithoutRenewal(t *testing.T) {
	r, _, cb := domainRig(t)
	cb.State.Renewal = ""
	if out := r.must(anna, certReq("blog.example.net", false)); !strings.Contains(out, "certbot.timer") {
		t.Errorf("no warning about renewal:\n%s", out)
	}
	rep, _ := r.svc.DomainCheck(context.Background(), anna, "blog", "blog.example.net")
	if rep.Covered != true {
		t.Fatal("covered after issuing")
	}
	cb.State.Renewal = ""
	r2, _, cb2 := domainRig(t)
	cb2.State.Renewal = ""
	rep, _ = r2.svc.DomainCheck(context.Background(), anna, "blog", "blog.example.net")
	if !has(rep, "renewal_missing") {
		t.Errorf("check: %+v", rep)
	}
}

func TestDomainAssistantRights(t *testing.T) {
	r, _, cb := domainRig(t)
	ctx := context.Background()
	// another tenant sees nothing of the site
	if _, err := r.svc.DomainCheck(ctx, hans, "blog", "blog.example.net"); model.KindOf(err) != model.KindNotFound {
		t.Errorf("check as other tenant: %v", err)
	}
	if _, err := r.do(hans, certReq("blog.example.net", true)); model.KindOf(err) != model.KindNotFound {
		t.Errorf("certificate as other tenant: %v", err)
	}
	// a member without the permission is denied
	if _, err := r.svc.DomainCheck(ctx, cora, "blog", "blog.example.net"); model.KindOf(err) != model.KindDenied {
		t.Errorf("check without the permission: %v", err)
	}
	if _, err := r.do(cora, certReq("blog.example.net", true)); model.KindOf(err) != model.KindDenied {
		t.Errorf("certificate without the permission: %v", err)
	}
	// a member with the permission and the device administrator may
	if _, err := r.svc.DomainCheck(ctx, ben, "blog", "blog.example.net"); err != nil {
		t.Errorf("ben: %v", err)
	}
	r.must(sys, certReq("blog.example.net", true))
	// the device administrator who entered another tenant has no access to this one
	other := model.Actor{User: "admin", Tenant: "huber", ActingAs: "admin"}
	if _, err := r.svc.DomainCheck(ctx, other, "blog", "blog.example.net"); model.KindOf(err) != model.KindNotFound {
		t.Errorf("sysadmin in another tenant: %v", err)
	}
	if len(cb.Calls) != 1 {
		t.Errorf("certbot calls: %v", cb.Calls)
	}
}

func TestDomainOfAnotherSiteIsRefused(t *testing.T) {
	r, _, _ := domainRig(t)
	if _, err := r.do(hans, create("hans-site", "static", "blog.example.net")); model.KindOf(err) != model.KindConflict {
		// huber has no hosting permission problem: he is an admin
		t.Errorf("the same domain at another tenant: %v", err)
	}
	// even if a record slipped through, the check refuses to treat the name as this site's
	_ = r.svc.Store.Update(func(st *State) error {
		st.Sites = append(st.Sites, Site{ID: "intruder", Tenant: "huber", Domains: []string{"blog.example.net"}, Env: map[string]string{}})
		return nil
	})
	rep, _ := r.svc.DomainCheck(context.Background(), anna, "blog", "blog.example.net")
	if rep.Ready || !has(rep, "domain_taken") {
		t.Errorf("%+v", rep)
	}
}

func TestDomainCertificateOnlyOneAtATime(t *testing.T) {
	r, _, cb := domainRig(t)
	r.svc.certMu.Lock()
	defer r.svc.certMu.Unlock()
	if _, err := r.do(anna, certReq("blog.example.net", true)); model.KindOf(err) != model.KindBusy {
		t.Errorf("%v", err)
	}
	if len(cb.Calls) != 0 {
		t.Error("certbot ran twice at once")
	}
}

func TestTenantCertificateNeverTouchesTheRouterAndIsRateLimited(t *testing.T) {
	r, n, cb := domainRig(t)
	// the router does not forward port 80: a tenant account only gets the hint, certbot does not run
	n.Info.Shares = nil
	_, err := r.do(anna, certReq("blog.example.net", true))
	if err == nil || !strings.Contains(err.Error(), "main administrator") || len(cb.Calls) != 0 {
		t.Fatalf("tenant without forward: %v calls=%d", err, len(cb.Calls))
	}
	// the administrator may open it
	r.must(sys, certReq("blog.example.net", true))
	if len(cb.Opts) != 1 || !cb.Opts[0].OpenPort80 {
		t.Errorf("the administrator's run must be allowed to open port 80: %+v", cb.Opts)
	}
	// forwarded already (e.g. opened by the administrator in parallel): nobody touches it
	n.Info = NewFakeNet().Info
	r.must(sys, certReq("blog.example.net", true))
	r.must(anna, certReq("blog.example.net", true))
	for _, o := range cb.Opts[1:] {
		if o.OpenPort80 {
			t.Errorf("an open forward must be left alone: %+v", cb.Opts)
		}
	}
	// the rate limit per tenant and domain, tests included
	var limited bool
	for i := 0; i < certRunLimit+1; i++ {
		if _, err := r.do(anna, certReq("blog.example.net", true)); err != nil && strings.Contains(err.Error(), "per domain and hour") {
			limited = true
		}
	}
	if !limited {
		t.Error("a tenant account can run certificate tests without limit")
	}
	if _, err := r.do(sys, certReq("blog.example.net", true)); err != nil {
		t.Errorf("the administrator is not rate limited: %v", err)
	}
}
