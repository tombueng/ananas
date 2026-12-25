package priv

// Mail readiness check (package mailcheck, docs/admin/mail.md). Helper operation:
//
//	mail.check   read only: DNS records of the mail domain, reverse DNS of the WAN address, outgoing
//	             port 25 (connect, read the banner, QUIT), router forwards, block lists
//	             (name = domain, mail.selector = DKIM selector, optional)
//
// Nothing is changed and nothing is sent. The helper makes the queries itself because it reads the
// router (UPnP) as the other assistants do; the domain is validated again here.

import (
	"context"
	"net"
	"time"

	"nasportal/internal/mailcheck"
	"nasportal/internal/model"
)

// MailArgs is the argument object of the mail operations.
type MailArgs struct {
	Domain   string `json:"domain"`
	Selector string `json:"selector,omitempty"`
}

// MailBackend is implemented by the helper client, the root helper and the demo source.
type MailBackend interface {
	MailCheck(ctx context.Context, domain, selector string) (mailcheck.Report, error)
}

var (
	_ MailBackend = (*Direct)(nil)
	_ MailBackend = Client{}
)

func (d *Direct) mailService() *mailcheck.Service {
	n := hostingNet{d}
	return &mailcheck.Service{
		Net: net.DefaultResolver,
		Router: func(ctx context.Context) mailcheck.RouterInfo {
			ri := n.Router(ctx)
			return mailcheck.RouterInfo{Reachable: ri.Reachable, WAN4: ri.WAN4, WAN6: ri.WAN6, Shares: ri.Shares, OwnIPv4: ri.OwnIPv4}
		},
		DeviceNames: n.DeviceNames,
	}
}

// mailChecksPerMinute limits the mail check: every call makes DNS queries, connects to port 25 of a remote
// server and asks block lists, so it must not be a tool for hammering other people's services.
const mailChecksPerMinute = 10

// mailAllow records a check and says whether it may run.
func (d *Direct) mailAllow(now time.Time) bool {
	d.mailMu.Lock()
	defer d.mailMu.Unlock()
	recent := d.mailChecks[:0]
	for _, t := range d.mailChecks {
		if now.Sub(t) < time.Minute {
			recent = append(recent, t)
		}
	}
	d.mailChecks = recent
	if len(recent) >= mailChecksPerMinute {
		return false
	}
	d.mailChecks = append(d.mailChecks, now)
	return true
}

func (d *Direct) MailCheck(ctx context.Context, domain, selector string) (mailcheck.Report, error) {
	if !d.mailAllow(time.Now()) {
		return mailcheck.Report{}, model.Errorf(model.KindBusy, "too many mail checks: wait a minute (at most %d per minute)", mailChecksPerMinute)
	}
	svc := d.mailService()
	if d.mailTweak != nil {
		d.mailTweak(svc)
	}
	return svc.Check(ctx, domain, selector)
}

func init() {
	adminOps["mail.check"] = opDef{false, func(ctx context.Context, b Backend, a Args) (any, error) {
		mb, ok := b.(MailBackend)
		if !ok {
			return nil, model.Errorf(model.KindUnavailable, "the helper cannot run the mail check")
		}
		var m MailArgs
		if a.Mail != nil {
			m = *a.Mail
		}
		return mb.MailCheck(ctx, m.Domain, m.Selector)
	}}
}

func (c Client) MailCheck(ctx context.Context, domain, selector string) (mailcheck.Report, error) {
	return callT[mailcheck.Report](c, ctx, "mail.check", Args{Mail: &MailArgs{Domain: domain, Selector: selector}})
}
