package source

// Assistants on the real device: root parts via the helper, the
// port forwardings (UPnP at the default gateway, listening ports) and the DNS
// check in the web process.

import (
	"context"
	"log"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"nasportal/internal/assistants"
	"nasportal/internal/model"
	"nasportal/internal/priv"
	"nasportal/internal/sysexec"
)

type liveAssistants struct {
	l *Live

	mu      sync.Mutex
	ports   *assistants.PortForwards
	portsAt time.Time
}

// portManager returns the manager of the wanted forwards (one per Live).
func (l *Live) portManager() *assistants.PortManager {
	l.pfOnce.Do(func() {
		cfg := l.cfg.PortForwards
		gw, _ := assistants.StandardGateway("/proc/net/route")
		state := ""
		if l.cfg.Server.StateDir != "" {
			state = filepath.Join(l.cfg.Server.StateDir, "port-forwards.json")
		}
		l.pf = &assistants.PortManager{Cfg: cfg, StatePath: state, Gateway: gw, Resolver: net.DefaultResolver, Logf: log.Printf,
			Open: func() (assistants.Router, error) {
				g, _, _, err := assistants.OpenGateway("/proc/net/route", nil)
				return g, err
			},
			OwnIP: func() string {
				_, dev := assistants.StandardGateway("/proc/net/route")
				return assistants.OwnIPv4On(dev)
			}}
	})
	return l.pf
}

func (a *liveAssistants) PortForwardsManaged(ctx context.Context) assistants.ManagedOverview {
	return a.l.portManager().Overview(ctx)
}

func (a *liveAssistants) PortForwardSwitch(ctx context.Context, req assistants.SwitchRequest) (assistants.ManagedOverview, error) {
	return a.l.portManager().Switch(ctx, req)
}

func (a *liveAssistants) PortForwardRenew(ctx context.Context, name string) (assistants.ManagedOverview, error) {
	return a.l.portManager().Renew(ctx, name)
}

var (
	assistOnce sync.Once
	assistInst map[*Live]*liveAssistants
	assistMu   sync.Mutex
)

// Assistants returns the source of the assistant pages.
func (l *Live) Assistants() assistants.Source {
	assistOnce.Do(func() { assistInst = map[*Live]*liveAssistants{} })
	assistMu.Lock()
	defer assistMu.Unlock()
	a, ok := assistInst[l]
	if !ok {
		a = &liveAssistants{l: l}
		assistInst[l] = a
	}
	return a
}

func (a *liveAssistants) helper() (priv.AssistantsBackend, error) {
	b, ok := a.l.priv.(priv.AssistantsBackend)
	if !ok {
		return nil, model.Errorf(model.KindUnavailable, "root helper does not offer the assistants")
	}
	return b, nil
}

func (a *liveAssistants) Certificates(ctx context.Context) (assistants.Overview, error) {
	h, err := a.helper()
	if err != nil {
		return assistants.Overview{}, err
	}
	return h.AssistCertificates(ctx)
}

func (a *liveAssistants) CertificateRenew(ctx context.Context, name string, enforce bool) (model.JobRef, error) {
	h, err := a.helper()
	if err != nil {
		return model.JobRef{}, err
	}
	return h.AssistCertificateRenew(ctx, name, enforce)
}

func (a *liveAssistants) CertificateInstall(ctx context.Context, cert, key string) (assistants.Installed, error) {
	h, err := a.helper()
	if err != nil {
		return assistants.Installed{}, err
	}
	p := assistants.CheckCertificate(cert, key, "", nil, time.Now())
	name := ""
	if p.Certificate != nil {
		name = p.Certificate.Name + " " + p.Certificate.Fingerprint
	}
	return h.AssistCertificateInstall(ctx, cert+"\n"+key, "", name)
}

func (a *liveAssistants) CertificatesWatch(ctx context.Context, files []string) error {
	h, err := a.helper()
	if err != nil {
		return err
	}
	return h.AssistCertificatesWatch(ctx, files)
}

func (a *liveAssistants) DNSCheck(ctx context.Context, name, target string) assistants.DNSCheck {
	return assistants.CheckDNS(ctx, net.DefaultResolver, name, target)
}

// PortForwards queries the Fritzbox at most every 15 s.
func (a *liveAssistants) PortForwards(ctx context.Context) assistants.PortForwards {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.ports != nil && time.Since(a.portsAt) < 15*time.Second {
		return *a.ports
	}
	p := assistants.LiesPortForwards(ctx, "/proc/net/route", "/proc/net", nil, time.Now())
	a.ports, a.portsAt = &p, time.Now()
	return p
}

func (a *liveAssistants) BackupPartner(ctx context.Context) (assistants.Partner, error) {
	h, err := a.helper()
	if err != nil {
		return assistants.Partner{}, err
	}
	return h.AssistPartner(ctx)
}

func (a *liveAssistants) Settings(context.Context) assistants.Settings {
	host, _ := os.Hostname()
	cfg := a.l.cfg
	return assistants.Settings{Title: cfg.UI.Title, Language: cfg.UI.Language, Hostname: host,
		Timezone: assistants.CurrentZone("/etc/localtime"),
		Restart:  assistants.LiesRestart("/etc/apt/apt.conf", "/etc/apt/apt.conf.d", assistants.RestartFile)}
}

func (a *liveAssistants) Timezones(ctx context.Context) []string {
	out, _ := sysexec.Run(ctx, "", "timedatectl", "list-timezones", "--no-pager")
	return assistants.Timezones(out, "/usr/share/zoneinfo")
}

func (a *liveAssistants) UISet(ctx context.Context, key, value string) (assistants.Changed, error) {
	h, err := a.helper()
	if err != nil {
		return assistants.Changed{}, err
	}
	return h.AssistUISet(ctx, key, value)
}

func (a *liveAssistants) TimezoneSet(ctx context.Context, zone string) error {
	h, err := a.helper()
	if err != nil {
		return err
	}
	return h.AssistTimezone(ctx, zone)
}

func (a *liveAssistants) RestartTimeSet(ctx context.Context, hhmm string) error {
	h, err := a.helper()
	if err != nil {
		return err
	}
	return h.AssistRestartTime(ctx, hhmm)
}
