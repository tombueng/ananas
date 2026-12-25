package hosting

// Domain assistant (docs/admin/hosting.md, "Domains und Zertifikate"): check
// whether a domain of a site can get a Let's Encrypt certificate here and,
// after an explicit confirmation, request it with the certbot of the device
// (http-01 through the webroot nginx already serves). Nothing is changed by
// the check. The findings are codes with arguments; the interface translates them.

import (
	"context"
	"fmt"
	"net"
	"sort"
	"strings"
	"time"

	"nasportal/internal/assistants"
	"nasportal/internal/model"
)

// Finding levels.
const (
	LvOK    = "ok"
	LvInfo  = "info"
	LvWarn  = "warn"
	LvError = "error" // a blocker: no certificate is requested
)

// Finding is one result of the domain check.
type Finding struct {
	Code  string         `json:"code"`
	Level string         `json:"level"`
	Args  map[string]any `json:"args,omitempty"`
}

// DomainReport is the answer of the domain check.
type DomainReport struct {
	Site   string `json:"site"`
	Domain string `json:"domain"`
	At     int64  `json:"time"`
	// Ready: a certificate can be requested now (no blocker, not covered yet).
	Ready bool `json:"ready"`
	// Covered: a valid certificate in the gateway already covers the name.
	Covered bool   `json:"covered"`
	Expires string `json:"expires,omitempty"`
	// Vhost: the gateway serves the site under this name.
	Vhost bool `json:"vhost"`
	// DNS summary: ok | cname | mismatch | none | unknown.
	DNS string `json:"dns"`
	// NeedEmail: certbot has no contact address; the page asks for one.
	NeedEmail bool      `json:"need_email"`
	Webroot   string    `json:"webroot,omitempty"`
	Findings  []Finding `json:"findings"`
}

func (r *DomainReport) add(level, code string, kv ...any) {
	f := Finding{Code: code, Level: level}
	for i := 0; i+1 < len(kv); i += 2 {
		if f.Args == nil {
			f.Args = map[string]any{}
		}
		f.Args[kv[i].(string)] = kv[i+1]
	}
	r.Findings = append(r.Findings, f)
}

func (r *DomainReport) blocked() bool {
	for _, f := range r.Findings {
		if f.Level == LvError {
			return true
		}
	}
	return false
}

// RouterInfo is what the router and the network of the device report.
type RouterInfo struct {
	// Reachable: the router answered (WAN addresses and forwards are known).
	Reachable  bool
	WAN4, WAN6 string
	Shares     []assistants.Share
	// Own addresses of this device (to recognise forwards to it).
	OwnIPv4, OwnIPv6 []string
}

// NetProbe is the network side of the check: router, resolver, own names.
// The real one is in package priv; tests use a fake.
type NetProbe interface {
	Router(ctx context.Context) RouterInfo
	// LookupIP resolves a name (follows CNAMEs); it is an assistants.IPResolver.
	LookupIP(ctx context.Context, network, host string) ([]net.IP, error)
	// LookupCNAME returns the canonical name (the name itself when there is no CNAME).
	LookupCNAME(ctx context.Context, host string) (string, error)
	// DeviceNames are names that stand for this device (the DDNS name, the gateway host).
	DeviceNames() []string
}

// internalTLDs cannot get a public certificate.
var internalTLDs = map[string]bool{"local": true, "localhost": true, "lan": true, "home": true, "internal": true, "intranet": true,
	"corp": true, "private": true, "test": true, "invalid": true, "example": true, "arpa": true, "localdomain": true, "box": true, "onion": true}

func lowerTrim(s string) string {
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(s), "."))
}

// checkDomain collects the findings; it changes nothing. test: the staging account counts.
func (s *Service) checkDomain(ctx context.Context, st State, site Site, domain, email string, test bool) DomainReport {
	rep := DomainReport{Site: site.ID, Domain: domain, At: s.now().Unix(), Findings: []Finding{}, DNS: "unknown"}
	// (a) the name
	d, err := NormalizeDomain(domain)
	if err == nil {
		domain = d
		rep.Domain = d
		if !assistants.ValidName(d) {
			err = model.Errorf(model.KindInvalid, "not a valid host name")
		} else if labels := strings.Split(d, "."); internalTLDs[labels[len(labels)-1]] {
			err = model.Errorf(model.KindInvalid, "an internal name (.%s) cannot get a certificate from a public authority", labels[len(labels)-1])
		}
	}
	if err != nil {
		rep.add(LvError, "name_invalid", "reason", err.Error())
		return rep
	}
	rep.add(LvOK, "name_ok")
	if !contains(site.Domains, domain) {
		rep.add(LvError, "not_site_domain")
		return rep
	}
	for _, o := range st.Sites {
		if o.ID != site.ID && contains(o.Domains, domain) {
			rep.add(LvError, "domain_taken", "site", o.ID)
			return rep
		}
	}
	// (d) already covered?
	if s.Gateway != nil {
		if c := s.Gateway.Cert(domain); c.OK {
			rep.Covered, rep.Expires = true, c.Expires
			rep.add(LvOK, "covered", "expires", c.Expires)
		}
	}
	// the vhost
	rep.Vhost = site.Gateway.OK
	if rep.Vhost {
		rep.add(LvOK, "vhost_active")
	} else if site.Slot != "" {
		rep.add(LvInfo, "vhost_missing", "error", site.Gateway.Error)
	}
	if site.Domains[0] != domain {
		rep.add(LvInfo, "alias_note", "first", site.Domains[0])
	}
	// (b) DNS and (c) port 80
	ri := RouterInfo{}
	if s.Net != nil {
		ri = s.Net.Router(ctx)
	}
	s.checkDNS(ctx, domain, ri, &rep)
	checkPort80(ri, &rep)
	if rep.Covered {
		return rep
	}
	// (e) certbot
	if s.Certbot == nil {
		rep.add(LvError, "certbot_missing")
		return rep
	}
	info := s.Certbot.Info(ctx, test)
	rep.Webroot = info.Webroot
	switch {
	case !info.Installed:
		rep.add(LvError, "certbot_missing")
	default:
		rep.add(LvOK, "certbot_ok")
		if !info.WebrootOK {
			rep.add(LvError, "webroot_missing", "path", info.Webroot)
		} else {
			rep.add(LvOK, "webroot_ok", "path", info.Webroot)
		}
		switch {
		case info.Email != "":
			rep.add(LvOK, "email_known")
		case email != "":
			rep.add(LvInfo, "email_given")
		default:
			rep.NeedEmail = true
			rep.add(LvError, "email_missing")
		}
		if info.Renewal == "" {
			rep.add(LvWarn, "renewal_missing")
		}
	}
	if s.Gateway != nil {
		if ok, why := s.Gateway.Available(); !ok {
			rep.add(LvInfo, "gateway_unavailable", "reason", why)
		}
	}
	rep.Ready = !rep.blocked()
	return rep
}

func (s *Service) checkDNS(ctx context.Context, domain string, ri RouterInfo, rep *DomainReport) {
	if s.Net == nil {
		rep.add(LvWarn, "dns_unknown")
		return
	}
	dd := assistants.CheckDDNS(ctx, s.Net, domain, ri.WAN4, ri.WAN6, ri.Reachable, s.now())
	cname, _ := s.Net.LookupCNAME(ctx, domain)
	cname = lowerTrim(cname)
	deviceCNAME := false
	if cname != "" && cname != domain {
		for _, n := range s.Net.DeviceNames() {
			if lowerTrim(n) == cname {
				deviceCNAME = true
			}
		}
	}
	resolved := append(append([]string{}, dd.A...), dd.AAAA...)
	switch {
	case len(resolved) == 0:
		rep.DNS = "none"
		rep.add(LvError, "dns_not_resolved", "failure", dd.Failure)
	case dd.Verdict == assistants.DDNSOK:
		rep.DNS = "ok"
		rep.add(LvOK, "dns_ok", "addresses", resolved)
	case deviceCNAME:
		rep.DNS = "cname"
		rep.add(LvOK, "dns_cname_ok", "cname", cname)
		if dd.V4 == "mismatch" {
			rep.add(LvWarn, "dns_cname_ip_differs", "resolved", dd.A, "wan", dd.WANv4)
		}
	case dd.Verdict == assistants.DDNSNoRouter:
		rep.add(LvWarn, "dns_router_unknown", "addresses", resolved)
	case dd.Verdict == assistants.DDNSNoPublicV4:
		rep.add(LvWarn, "dns_no_public_v4", "addresses", resolved, "wan", dd.WANv4)
	default:
		rep.DNS = "mismatch"
		rep.add(LvError, "dns_mismatch", "resolved", resolved, "expected", dd.WANv4)
	}
	// Let's Encrypt tries IPv6 first when an AAAA record exists
	if len(dd.AAAA) > 0 && rep.DNS != "mismatch" && rep.DNS != "none" {
		own := false
		for _, a := range dd.AAAA {
			for _, o := range ri.OwnIPv6 {
				if sameAddr(a, o) {
					own = true
				}
			}
		}
		if !own {
			rep.add(LvWarn, "dns_aaaa_unverified", "addresses", dd.AAAA)
		}
	}
}

func sameAddr(a, b string) bool {
	x, y := net.ParseIP(a), net.ParseIP(b)
	return x != nil && y != nil && x.Equal(y)
}

// checkPort80 only reads the forwards of the router; nothing connects from outside.
func checkPort80(ri RouterInfo, rep *DomainReport) {
	if !ri.Reachable {
		rep.add(LvInfo, "port80_unknown")
		return
	}
	for _, sh := range ri.Shares {
		if strings.EqualFold(sh.Protocol, "TCP") && sh.External == 80 && sh.Active {
			for _, o := range ri.OwnIPv4 {
				if o == sh.Target {
					rep.add(LvOK, "port80_forwarded", "internal", sh.Intern)
					return
				}
			}
			rep.add(LvWarn, "port80_other_device", "target", sh.Target)
			return
		}
	}
	rep.add(LvWarn, "port80_not_forwarded")
}

// certbotArgs builds the call exactly as documented; test is a dry run against the staging server.
func certbotArgs(webroot, domain string, test bool, email string) []string {
	args := []string{"certonly", "--webroot", "-w", webroot, "-d", domain, "--non-interactive", "--agree-tos", "--keep-until-expiring", "--cert-name", domain}
	if email != "" {
		args = append(args, "--email", email)
	}
	if test {
		args = append(args, "--dry-run")
	}
	return args
}

// DomainCheck is the read-only check of one domain of a site.
func (s *Service) DomainCheck(ctx context.Context, actor model.Actor, id, domain string) (DomainReport, error) {
	a, err := s.accessOf(actor)
	if err != nil {
		return DomainReport{}, err
	}
	site, st, err := s.siteFor(a, id)
	if err != nil {
		return DomainReport{}, err
	}
	return s.checkDomain(ctx, st, site, strings.ToLower(strings.TrimSpace(domain)), "", false), nil
}

func (s *Service) prepareDomainCert(a access, r Request) (Plan, error) {
	cur, _, err := s.siteFor(a, r.ID)
	if err != nil {
		return Plan{}, err
	}
	domain, err := NormalizeDomain(r.Domain)
	if err != nil {
		return Plan{}, err
	}
	if !contains(cur.Domains, domain) {
		return Plan{}, model.Errorf(model.KindInvalid, "%s is not a domain of the site %s: save the domain first", domain, cur.ID)
	}
	if cur.State == StateCreating || cur.State == StateUpdating || cur.State == StateDeleting {
		return Plan{}, model.Errorf(model.KindBusy, "the site is busy (%s)", cur.State)
	}
	if r.Email != "" && !ValidEmail(r.Email) {
		return Plan{}, model.Errorf(model.KindInvalid, "the contact e-mail address is not valid")
	}
	if !r.Test && r.Confirm != domain {
		return Plan{}, model.Errorf(model.KindInvalid, "type the domain (%s) to confirm the request", domain)
	}
	id, test, email := cur.ID, r.Test, r.Email
	admin := a.sysadmin
	// a tenant account may only run so often per domain (tests count too): every run asks the router for port 80
	// and Let's Encrypt for a validation
	limitKey := cur.Tenant + "/" + domain
	if !admin {
		if until, stop := s.certRunLimit(limitKey, false); stop {
			return Plan{}, model.Errorf(model.KindBusy, "at most %d certificate runs (tests included) per domain and hour: try again at %s", certRunLimit, until.Local().Format("15:04"))
		}
	}
	title := "Website " + id + ": certificate for " + domain
	if test {
		title += " (test)"
	}
	return Plan{Title: title, Lock: "hosting:" + id, Target: id,
		Run: func(ctx context.Context, emit func(string)) error {
			return s.issueCertificate(ctx, emit, id, domain, test, email, admin, limitKey)
		}}, nil
}

// Let's Encrypt allows five failed validations per name and hour; we stop earlier.
const (
	certFailLimit  = 3
	certFailWindow = time.Hour
	// certRunLimit is the number of certificate runs (tests included) a tenant may start per domain and hour.
	certRunLimit = 5
)

// certRunLimit counts the runs of a tenant+domain in the last hour; note records one more.
func (s *Service) certRunLimit(key string, note bool) (time.Time, bool) {
	s.certRunMu.Lock()
	defer s.certRunMu.Unlock()
	now := s.now()
	var recent []time.Time
	for _, t := range s.certRuns[key] {
		if now.Sub(t) < certFailWindow {
			recent = append(recent, t)
		}
	}
	if note {
		recent = append(recent, now)
	}
	if s.certRuns == nil {
		s.certRuns = map[string][]time.Time{}
	}
	s.certRuns[key] = recent
	if !note && len(recent) >= certRunLimit {
		return recent[0].Add(certFailWindow), true
	}
	return time.Time{}, false
}

func (s *Service) throttle(domain string) (time.Time, bool) {
	now := s.now()
	var recent []time.Time
	for _, t := range s.certFails[domain] {
		if now.Sub(t) < certFailWindow {
			recent = append(recent, t)
		}
	}
	if s.certFails == nil {
		s.certFails = map[string][]time.Time{}
	}
	s.certFails[domain] = recent
	if len(recent) >= certFailLimit {
		return recent[0].Add(certFailWindow), true
	}
	return time.Time{}, false
}

func (s *Service) noteFail(domain string) {
	if s.certFails == nil {
		s.certFails = map[string][]time.Time{}
	}
	s.certFails[domain] = append(s.certFails[domain], s.now())
}

func levelWord(l string) string {
	switch l {
	case LvError:
		return "problem"
	case LvWarn:
		return "warning"
	}
	return l
}

func (f Finding) line() string {
	l := levelWord(f.Level) + ": " + f.Code
	if len(f.Args) > 0 {
		keys := make([]string, 0, len(f.Args))
		for k := range f.Args {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var p []string
		for _, k := range keys {
			p = append(p, fmt.Sprintf("%s=%v", k, f.Args[k]))
		}
		l += " (" + strings.Join(p, ", ") + ")"
	}
	return l
}

// issueCertificate is the job: check again, then run certbot (only when the check is clean).
func (s *Service) issueCertificate(ctx context.Context, emit func(string), id, domain string, test bool, email string, admin bool, limitKey string) error {
	if !s.certMu.TryLock() {
		return model.Errorf(model.KindBusy, "another certificate request is running")
	}
	defer s.certMu.Unlock()
	site, err := s.get(id)
	if err != nil {
		return err
	}
	st, err := s.Store.Load()
	if err != nil {
		return err
	}
	emit("checking " + domain)
	rep := s.checkDomain(ctx, st, site, domain, email, test)
	var problems []string
	for _, f := range rep.Findings {
		emit(f.line())
		if f.Level == LvError {
			problems = append(problems, f.Code)
		}
	}
	if len(problems) > 0 {
		return model.Errorf(model.KindInvalid, "the check found problems, no certificate was requested: %s", strings.Join(problems, ", "))
	}
	if rep.Covered {
		emit("a valid certificate already covers " + domain + ": nothing to request")
		if test {
			return nil
		}
		return s.publishAfterCertificate(ctx, emit, id, domain)
	}
	if s.Certbot == nil {
		return model.Errorf(model.KindUnavailable, "certbot is not available")
	}
	if !test {
		if until, stop := s.throttle(domain); stop {
			return model.Errorf(model.KindBusy, "%d requests for %s failed within the last hour: waiting until %s to stay clear of the Let's Encrypt limit. Fix the cause and run a test first",
				certFailLimit, domain, until.Local().Format("15:04"))
		}
	}
	// Port 80 on the router: only the device administrator opens it, and only when it is not open already
	// (then we leave it as it is, also afterwards). A tenant account only checks.
	opts := RunOpts{}
	switch {
	case reportHas(rep, "port80_forwarded"):
		emit("port 80 is already forwarded: the router is left as it is")
	case admin:
		opts.OpenPort80 = true
	case reportHas(rep, "port80_not_forwarded"):
		return model.Errorf(model.KindUnavailable, "port 80 is not forwarded to this device: the main administrator has to open it (this run only checked); then run again")
	default:
		emit("port 80 cannot be checked and is not opened for tenant accounts")
	}
	if !admin {
		if until, stop := s.certRunLimit(limitKey, false); stop {
			return model.Errorf(model.KindBusy, "at most %d certificate runs (tests included) per domain and hour: try again at %s", certRunLimit, until.Local().Format("15:04"))
		}
		s.certRunLimit(limitKey, true)
	}
	info := s.Certbot.Info(ctx, test)
	pass := ""
	if !info.Account || info.Email == "" {
		pass = info.Email
		if pass == "" {
			pass = email
		}
	}
	args := certbotArgs(info.Webroot, domain, test, pass)
	shown := append([]string(nil), args...)
	emit("running: certbot " + strings.Join(shown, " "))
	if test {
		emit("test run: the staging server of Let's Encrypt is used, nothing is issued or saved")
	}
	if err := s.Certbot.Run(ctx, args, opts, emit); err != nil {
		if !test {
			s.noteFail(domain)
		}
		return err
	}
	if test {
		emit("the test run succeeded: " + domain + " can get a certificate; run it again without the test option")
		return nil
	}
	emit("certificate for " + domain + " issued")
	if info.Renewal == "" {
		emit("warning: no certbot timer or cron job renews certificates; enable it with: systemctl enable --now certbot.timer")
	}
	return s.publishAfterCertificate(ctx, emit, id, domain)
}

// publishAfterCertificate lets the gateway use the new certificate: it writes the vhost again.
func (s *Service) publishAfterCertificate(ctx context.Context, emit func(string), id, domain string) error {
	if s.Gateway == nil {
		return nil
	}
	site, err := s.get(id)
	if err != nil {
		return err
	}
	if !s.Gateway.Cert(domain).OK {
		emit("warning: the gateway does not see a valid certificate for " + domain + " (gateway cert_dir)")
	}
	if site.Slot == "" || site.Port == 0 || len(site.Domains) == 0 {
		emit("the site has no running version yet: the gateway entry follows when it starts")
		return nil
	}
	gw := s.applyGateway(ctx, emit, site)
	s.set(id, func(x *Site) { x.Gateway = gw })
	if !gw.OK {
		return model.Errorf(model.KindUnavailable, "the certificate is in place, but the gateway could not publish the site: %s", gw.Error)
	}
	return nil
}

// applyGateway writes the vhost of the site and reports the result.
func (s *Service) applyGateway(ctx context.Context, emit func(string), site Site) GatewayInfo {
	if ok, why := s.Gateway.Available(); !ok {
		emit("gateway not available: " + why)
		return GatewayInfo{Error: why}
	}
	if err := s.Gateway.Apply(ctx, GatewaySite{ID: site.ID, Name: site.Name, Hosts: site.Domains,
		Target: fmt.Sprintf("127.0.0.1:%d", site.Port), Public: site.Public}); err != nil {
		emit("gateway: " + err.Error())
		return GatewayInfo{Error: err.Error()}
	}
	emit("gateway updated")
	return GatewayInfo{OK: true}
}

func reportHas(rep DomainReport, code string) bool {
	for _, f := range rep.Findings {
		if f.Code == code {
			return true
		}
	}
	return false
}
