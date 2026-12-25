package mock

// Demo of the mail readiness check against a made-up network: by default a typical private
// DSL line (no reverse DNS, port 25 blocked, listed); a domain starting with "ready." shows
// everything in place.

import (
	"context"
	"net"
	"strings"
	"time"

	"nasportal/internal/assistants"
	"nasportal/internal/mailcheck"
	"nasportal/internal/priv"
)

var _ priv.MailBackend = (*Source)(nil)

type mockMailNet struct {
	ready  bool
	domain string
}

const mockWAN = "93.184.216.34"

func notFoundErr(n string) error {
	return &net.DNSError{Err: "no such host", Name: n, IsNotFound: true}
}

func (m mockMailNet) LookupMX(_ context.Context, name string) ([]*net.MX, error) {
	if m.ready {
		return []*net.MX{{Host: "mail." + name + ".", Pref: 10}}, nil
	}
	return nil, notFoundErr(name)
}

func (m mockMailNet) LookupTXT(_ context.Context, name string) ([]string, error) {
	if m.ready {
		switch {
		case strings.HasPrefix(name, "_dmarc."):
			return []string{"v=DMARC1; p=none"}, nil
		case strings.HasPrefix(name, "_"):
		case strings.Contains(name, "_domainkey"):
			return []string{"v=DKIM1; k=rsa; p=MIIBIjANBg"}, nil
		default:
			return []string{"v=spf1 include:_spf.relay.example ~all"}, nil
		}
	}
	return nil, notFoundErr(name)
}

func (m mockMailNet) LookupIP(_ context.Context, network, host string) ([]net.IP, error) {
	switch {
	case strings.HasSuffix(host, ".zen.spamhaus.org") && !m.ready:
		return []net.IP{net.ParseIP("127.0.0.10")}, nil
	case strings.HasPrefix(host, "mail.") && m.ready:
		return []net.IP{net.ParseIP(mockWAN)}, nil
	}
	return nil, notFoundErr(host)
}

func (m mockMailNet) LookupAddr(_ context.Context, addr string) ([]string, error) {
	if m.ready {
		return []string{"mail." + m.domain + "."}, nil
	}
	return []string{"p57b6e2ac.dip0.t-ipconnect.de."}, nil
}

func (s *Source) MailCheck(ctx context.Context, domain, selector string) (mailcheck.Report, error) {
	domain = strings.ToLower(strings.TrimSpace(domain))
	ready := strings.HasPrefix(domain, "ready.")
	svc := &mailcheck.Service{
		Net: mockMailNet{ready, strings.TrimSuffix(domain, ".")},
		Dial: func(_ context.Context, _, addr string) (net.Conn, error) {
			if !ready {
				return nil, &net.OpError{Op: "dial", Err: context.DeadlineExceeded}
			}
			c1, c2 := net.Pipe()
			go func() {
				_, _ = c2.Write([]byte("220 mx ready\r\n"))
				buf := make([]byte, 8)
				_ = c2.SetReadDeadline(time.Now().Add(time.Second))
				_, _ = c2.Read(buf)
				c2.Close()
			}()
			return c1, nil
		},
		Router: func(context.Context) mailcheck.RouterInfo {
			ri := mailcheck.RouterInfo{Reachable: true, WAN4: mockWAN, OwnIPv4: []string{"192.168.1.52"}}
			if ready {
				ri.Shares = []assistants.Share{{External: 25, Protocol: "TCP", Intern: 25, Target: "192.168.1.52", Active: true}}
			}
			return ri
		},
		DeviceNames: func() []string { return []string{"nas.example.org"} },
	}
	return svc.Check(ctx, domain, selector)
}
