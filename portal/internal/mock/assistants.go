package mock

// Demo data of the assistants: certificates, router port forwards and a backup tunnel.
// Nothing here touches the system the demo runs on.

import (
	"context"
	"slices"
	"sort"
	"sync"
	"time"

	"nasportal/internal/assistants"
	"nasportal/internal/config"
	"nasportal/internal/model"
)

type assistState struct {
	mu       sync.Mutex
	watched  map[string]bool
	portal   *assistants.Certificate // uploaded portal certificate
	title    string
	language string
	zone     string
	restart  string
	renewed  time.Time
}

var (
	assistMu     sync.Mutex
	assistStates = map[*Source]*assistState{}
)

func (s *Source) assist() *assistState {
	assistMu.Lock()
	defer assistMu.Unlock()
	st, ok := assistStates[s]
	if !ok {
		t := s.cfg.UI.Title
		if t == "" {
			t = "nas1"
		}
		st = &assistState{title: t, language: s.cfg.UI.Language, zone: "Europe/Berlin", restart: "04:30",
			watched: map[string]bool{
				"/etc/ssl/ha.example.org/rsa-fullchain.pem":           true,
				"/etc/ssl/ha.example.org/ecc-fullchain.pem":           true,
				"/etc/letsencrypt/live/nas.example.org/fullchain.pem": true,
			}}
		assistStates[s] = st
	}
	return st
}

// Assistants is the demo source of the assistant pages.
func (s *Source) Assistants() assistants.Source { return mockAssist{s} }

type mockAssist struct{ s *Source }

const (
	leFile   = "/etc/letsencrypt/live/nas.example.org/fullchain.pem"
	leIssuer = "Let's Encrypt E7"
	fpLE     = "4F:1A:9C:22:7B:03:E5:D1:88:6A:0F:42:B9:C7:13:5E:2D:90:AF:61:0C:7E:D4:38:95:B2:1F:6E:A0:3C:57:E9"
)

func mz(source, file, key string, use []string, name string, names []string, off string, from, to time.Time, now time.Time, fp, kind string) assistants.Certificate {
	z := assistants.Certificate{ID: assistants.FileID(file), Source: source, File: file, Key: key, Usage: use,
		Present: true, Name: name, Names: names, Issuer: off, From: from.Unix(), To: to.Unix(),
		Fingerprint: fp, KeyType: kind, Chain: 2}
	z.Days = assistants.RemainingDays(to, now)
	z.Level = assistants.Level(z.Days)
	z.LetsEncrypt = off == leIssuer
	return z
}

func (m mockAssist) Certificates(context.Context) (assistants.Overview, error) {
	st := m.s.assist()
	st.mu.Lock()
	defer st.mu.Unlock()
	now := time.Now()
	leTo := now.Add(88*24*time.Hour + 5*time.Hour)
	leFrom := leTo.Add(-90 * 24 * time.Hour)
	if !st.renewed.IsZero() {
		leFrom, leTo = st.renewed, st.renewed.Add(90*24*time.Hour)
	}
	disk := []string{"nas.example.org"}
	ha := []string{"ha.example.org"}
	list := []assistants.Certificate{
		mz("portal", "/etc/nasportal/tls/fullchain.pem", "/etc/nasportal/tls/privkey.pem", []string{"Portal :5001"},
			"nas.example.org", disk, leIssuer, leFrom, leTo, now, fpLE, "ECDSA P-256"),
		mz("nginx", "/etc/ssl/ha.example.org/ecc-fullchain.pem", "/etc/ssl/ha.example.org/ecc-key.pem",
			[]string{"nginx nas1.conf :443", "nginx nas1.conf :8443"}, "ha.example.org", ha, "Sectigo ECC Domain Validation Secure Server CA",
			now.Add(-320*24*time.Hour), now.Add(45*24*time.Hour), now, "9E:33:01:C8:5D:7A:42:B6:0E:F1:93:2C:88:D4:16:A7:3B:E0:59:C2:71:0D:8F:46:B3:A5:2E:97:1C:60:D8:4B", "ECDSA P-256"),
		mz("nginx", "/etc/ssl/ha.example.org/rsa-fullchain.pem", "/etc/ssl/ha.example.org/rsa-key.pem",
			[]string{"nginx nas1.conf :8443"}, "ha.example.org", ha, "Sectigo RSA Domain Validation Secure Server CA",
			now.Add(-353*24*time.Hour), now.Add(12*24*time.Hour+3*time.Hour), now, "C1:7F:28:9A:E4:05:B3:6D:12:8C:F0:57:A9:3E:D2:61:4B:0A:C8:95:2F:E3:76:1D:B8:40:9C:6A:E5:13:27:F8", "RSA 2048"),
		mz("nginx", leFile, "/etc/letsencrypt/live/nas.example.org/privkey.pem",
			[]string{"nginx arcane.conf :5002", "nginx cockpit.conf :9090", "nginx dateimanager.conf :5003", "nginx nas2.conf :5011", "nginx immich.conf :2283", "Let's Encrypt nas.example.org"},
			"nas.example.org", disk, leIssuer, leFrom, leTo, now, fpLE, "ECDSA P-256"),
		mz("cockpit", "/etc/cockpit/ws-certs.d/90-letsencrypt.cert", "/etc/cockpit/ws-certs.d/90-letsencrypt.key", []string{"Cockpit"},
			"nas.example.org", disk, leIssuer, leFrom, leTo, now, fpLE, "ECDSA P-256"),
	}
	self := mz("cockpit", "/etc/cockpit/ws-certs.d/0-self-signed.cert", "/etc/cockpit/ws-certs.d/0-self-signed.key", []string{"Cockpit (0-self-signed.cert)"},
		"nas1", []string{"nas1", "localhost"}, "nas1", now.Add(-2*24*time.Hour), now.Add(363*24*time.Hour), now,
		"0B:5E:77:A2:19:C4:3D:F8:60:2A:91:E7:4C:B5:08:D3:6F:12:AE:83:57:C9:2B:F4:1E:60:A7:3D:95:C8:04:7B", "RSA 2048")
	self.SelfSigned, self.Inactive, self.Chain = true, true, 1
	list = append(list, self)
	if st.portal != nil {
		list[0] = *st.portal
	}
	for i := range list {
		list[i].Watched = st.watched[list[i].File]
	}
	var watched []string
	for f := range st.watched {
		watched = append(watched, f)
	}
	sort.Strings(watched)
	le := assistants.LetsEncrypt{Present: true, Certbot: true, HookPort80: true,
		Hooks: map[string][]string{"pre": {"nas1-port80.sh"}, "post": {"nas1-port80.sh"}, "deploy": {"nas1.sh"}},
		Certificates: []assistants.LECert{{Name: "nas.example.org", Domains: disk, File: leFile, Authenticator: "webroot",
			Webroot: "/var/www/acme", KeyType: "ecdsa", To: leTo.Unix(), Days: assistants.RemainingDays(leTo, now),
			Level: assistants.Level(assistants.RemainingDays(leTo, now))}},
		Run: &assistants.LERun{At: now.Add(-11 * time.Hour).Unix(), OK: true, Message: ""}}
	if !st.renewed.IsZero() {
		le.Run.At = st.renewed.Unix()
	}
	return assistants.Overview{At: now.Unix(), Certificates: list, LetsEncrypt: le, Nginx: true, Cockpit: true,
		PortalFile: "/etc/nasportal/tls/fullchain.pem", LEDeployed: st.portal == nil,
		Pulse: assistants.Pulse{Present: true, Active: true, Files: watched, WarnDays: 21, CritDays: 7}}, nil
}

func (m mockAssist) CertificateRenew(ctx context.Context, name string, enforce bool) (ref model.JobRef, err error) {
	defer func() {
		m.s.audit(ctx, "assist.cert_renew", map[string]any{"assistant": map[string]any{"name": name, "enforce": enforce}}, err, ref.Job)
	}()
	if name != "nas.example.org" {
		return model.JobRef{}, model.Errorf(model.KindNotFound, "no Let's Encrypt certificate %q", name)
	}
	lines := []string{
		"Saving debug log to /var/log/letsencrypt/letsencrypt.log",
		"",
		"- - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - -",
		"Processing /etc/letsencrypt/renewal/" + name + ".conf",
		"- - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - -",
	}
	if enforce {
		lines = append(lines, "Hook 'pre-hook' ran with output:", " IPv4: 80 offen (900 s)", " IPv6: 80 offen für 2003:e5:f71c:3b00::52 (900 s)",
			"Renewing an existing certificate for "+name, "Hook 'post-hook' ran with output:", " IPv4: 80 geschlossen", " IPv6: 80 geschlossen",
			"Hook 'deploy-hook' ran with output:", "",
			"Congratulations, all renewals succeeded: ", "  /etc/letsencrypt/live/"+name+"/fullchain.pem (success)")
	} else {
		lines = append(lines, "Certificate not yet due for renewal", "",
			"The following certificates are not due for renewal yet:",
			"  /etc/letsencrypt/live/"+name+"/fullchain.pem expires on "+time.Now().Add(88*24*time.Hour).Format("2006-01-02")+" (skipped)",
			"No renewals were attempted.")
	}
	run := fakeJob(lines, 220*time.Millisecond, "")
	if enforce {
		inner := run
		run = func(ctx context.Context, emit func(string)) error {
			if err := inner(ctx, emit); err != nil {
				return err
			}
			st := m.s.assist()
			st.mu.Lock()
			st.renewed = time.Now()
			st.mu.Unlock()
			return nil
		}
	}
	return m.s.start(ctx, "certbot", "Zertifikat erneuern: "+name, "certbot", run, "")
}

func (m mockAssist) CertificateInstall(ctx context.Context, cert, key string) (res assistants.Installed, err error) {
	defer func() {
		m.s.audit(ctx, "assist.cert_install", map[string]any{"assistant": map[string]any{"secret": "***"}}, err, "")
	}()
	p := assistants.CheckCertificate(cert, key, "", nil, time.Now())
	if !p.OK {
		var codes []string
		for _, pr := range p.Problems {
			if pr.Failure {
				codes = append(codes, pr.Code)
			}
		}
		return res, model.Errorf(model.KindInvalid, "certificate rejected: %v", codes)
	}
	z := *p.Certificate
	z.Source, z.File, z.Key = "portal", "/etc/nasportal/tls/fullchain.pem", "/etc/nasportal/tls/privkey.pem"
	z.ID, z.Usage = assistants.FileID(z.File), []string{"Portal :5001"}
	st := m.s.assist()
	st.mu.Lock()
	st.portal = &z
	st.mu.Unlock()
	return assistants.Installed{File: z.File, Key: z.Key, Backup: "/var/lib/nasportal-helper/backup/" + time.Now().Format("20060102T150405"),
		Restart: false, LEDeployed: true}, nil
}

func (m mockAssist) CertificatesWatch(ctx context.Context, files []string) (err error) {
	defer func() {
		m.s.audit(ctx, "assist.cert_watch", map[string]any{"assistant": map[string]any{"files": files}}, err, "")
	}()
	u, _ := m.Certificates(ctx)
	known := map[string]bool{}
	for _, z := range u.Certificates {
		known[z.File] = true
	}
	if len(files) == 0 {
		return model.Errorf(model.KindInvalid, "choose between 1 and 64 files")
	}
	for _, f := range files {
		if !known[f] {
			return model.Errorf(model.KindInvalid, "%q is not one of the certificates of this device", f)
		}
	}
	st := m.s.assist()
	st.mu.Lock()
	for _, f := range files {
		st.watched[f] = true
	}
	st.mu.Unlock()
	return nil
}

func (m mockAssist) DNSCheck(_ context.Context, name, target string) assistants.DNSCheck {
	p := assistants.DNSCheck{Name: name, Entry: "_acme-challenge." + name, Target: target, TXT: []string{}}
	if name == "nas.example.org" {
		p.CNAME = "f3c1e2d4-7a8b-4c5d-9e0f-1a2b3c4d5e6f.auth.acme-dns.io"
		p.TXT = []string{"Bk2m3v9XKq0rWfYc1Q7aLtN8sZpE4uHjD6gR5oIyT0w"}
		p.Matches = target == "" || target == p.CNAME
	} else {
		p.Failure = "not_found"
	}
	return p
}

func (m mockAssist) PortForwards(context.Context) assistants.PortForwards {
	now := time.Now()
	lease := 2700 - int(now.Unix()%1200)
	fs := []assistants.Share{
		{External: 51820, Protocol: "UDP", Intern: 51820, Target: "192.168.1.52", Active: true, Description: "Sicherungstunnel.Remote", RemainingTime: lease},
		{External: 6281, Protocol: "TCP", Intern: 6281, Target: "192.168.1.52", Active: true, Description: "Hyper Backup Vault"},
		{External: 8443, Protocol: "TCP", Intern: 8443, Target: "192.168.1.52", Active: true, Description: "nas1 8443"},
		{External: 443, Protocol: "TCP", Intern: 443, Target: "192.168.1.48", Active: true, Description: "fritzbox-2 https"},
		{External: 3478, Protocol: "UDP", Intern: 3478, Target: "192.168.1.61", Active: true, Description: "Teams", RemainingTime: 3400},
	}
	ports := []assistants.Port{
		{Port: 22, Protocol: "TCP", Service: "SSH"}, {Port: 80, Protocol: "TCP", Service: "HTTP (nginx)"},
		{Port: 443, Protocol: "TCP", Service: "HTTPS (nginx)"}, {Port: 445, Protocol: "TCP", Service: "Samba"},
		{Port: 2283, Protocol: "TCP", Service: "Immich"}, {Port: 5000, Protocol: "TCP", Service: "Portal (HTTP)"},
		{Port: 5001, Protocol: "TCP", Service: "Portal"}, {Port: 5002, Protocol: "TCP", Service: "Arcane"},
		{Port: 5003, Protocol: "TCP", Service: "Dateimanager"}, {Port: 8443, Protocol: "TCP", Service: "Home Assistant (HTTPS)"},
		{Port: 9089, Protocol: "TCP", Local: true}, {Port: 9090, Protocol: "TCP", Service: "Cockpit"},
		{Port: 5353, Protocol: "UDP", Service: "mDNS"}, {Port: 51820, Protocol: "UDP", Service: "WireGuard"},
	}
	own := []string{"192.168.1.52", "172.17.0.1"}
	assistants.Classify(fs, own, ports)
	return assistants.PortForwards{At: now.Unix(), Gateway: "192.168.1.1", Cut: "br0", Reachable: true,
		ExternalIP: "87.182.225.31", Line: &assistants.Line{Kind: "DSL", Up: 41349000, Down: 180159000, Status: "Up"},
		Shares: fs, OwnIPs: own, Listening: ports}
}

func (m mockAssist) BackupPartner(context.Context) (assistants.Partner, error) {
	now := time.Now()
	start := now.Add(-(9*time.Hour + 14*time.Minute))
	up := now.Unix() - start.Unix()
	tun := assistants.Tunnel{Name: "wg-remote", Key: "AbCdEfGhIjKlMnOpQrStUvWxYz0123456789ABCDEF0=", Port: 51820, Throttle: "tbf 20Mbit",
		Peers: []assistants.Peer{{Key: "3AzQNWqV4httbLdUMCZXDIpQrWrGCfhI7OkiipKu21s=", Endpoint: "91.64.130.17:59794",
			Networks: []string{"10.213.218.2/32"}, Handshake: now.Unix() - 37 - now.Unix()%60, Received: 39576103796 + up*1200,
			Sent: 79094947396 + up*2_400_000, Keepalive: 0, Connected: true}}}
	units := []assistants.Unit{
		{Name: "kopia-nach-remote.service", Description: "Sicherung nach-remote (Kopia nach 10.213.218.2)", Active: "activating", Below: "start", Result: "success", Start: start.Unix()},
		{Name: "kopia-nach-remote.timer", Description: "Sicherung nach-remote täglich", Active: "active", Below: "waiting",
			Next: assistNext(now, 1, 43).Unix()},
		{Name: "kopia-nach-remote-pruefen.service", Description: "Sicherung nach-remote prüfen (Stichprobe)", Active: "inactive", Below: "dead"},
		{Name: "kopia-nach-remote-pruefen.timer", Description: "Sicherung nach-remote wöchentlich prüfen", Active: "active", Below: "waiting",
			Next: assistNext(now, 5, 11).Add(5 * 24 * time.Hour).Unix()},
	}
	p := assistants.Partner{At: now.Unix(), WireGuard: true, Tunnel: []assistants.Tunnel{tun}, Failure: []string{},
		Jobs: assistants.Jobs(units, "/nonexistent/mock-kopia", now),
		Services: []assistants.Unit{
			{Name: "tunnel-drossel@wg-remote.timer", Description: "Drossel für den Sicherungstunnel wg-remote prüfen", Active: "active", Below: "waiting",
				Next: now.Add(3 * time.Minute).Unix(), Last: now.Add(-2 * time.Minute).Unix()},
			{Name: "tunnel-remote-firewall.service", Description: "Firewall für den Sicherungstunnel Remote", Active: "active", Below: "exited", Result: "success"},
			{Name: "tunnel-remote-upnp.timer", Description: "UPnP-Portfreigabe für den Sicherungstunnel Remote erneuern", Active: "active", Below: "waiting",
				Next: now.Add(11 * time.Minute).Unix(), Last: now.Add(-9 * time.Minute).Unix()},
		}}
	return p, nil
}

func assistNext(now time.Time, h, m int) time.Time {
	t := time.Date(now.Year(), now.Month(), now.Day(), h, m, 0, 0, now.Location())
	if !t.After(now) {
		t = t.Add(24 * time.Hour)
	}
	return t
}

func (m mockAssist) Settings(context.Context) assistants.Settings {
	st := m.s.assist()
	st.mu.Lock()
	defer st.mu.Unlock()
	return assistants.Settings{Title: st.title, Language: st.language, Hostname: "nas1", Timezone: st.zone,
		Restart: assistants.Restart{At: st.restart, Automatic: true, Source: assistants.RestartFile,
			File: assistants.RestartFile, Present: true}}
}

var mockZones = []string{"America/New_York", "Asia/Tokyo", "Europe/Amsterdam", "Europe/Berlin", "Europe/Brussels", "Europe/London",
	"Europe/Paris", "Europe/Rome", "Europe/Vienna", "Europe/Zurich", "UTC"}

func (m mockAssist) Timezones(context.Context) []string { return slices.Clone(mockZones) }

func (m mockAssist) UISet(ctx context.Context, key, value string) (g assistants.Changed, err error) {
	defer func() {
		m.s.audit(ctx, "assist.ui_set", map[string]any{"assistant": map[string]any{"key": key, "value": value}}, err, "")
	}()
	st := m.s.assist()
	switch key {
	case "title":
		if !assistants.ValidTitle(value) {
			return g, model.Errorf(model.KindInvalid, "device name: 1–40 characters, no control characters, no leading or trailing spaces")
		}
		st.mu.Lock()
		st.title = value
		st.mu.Unlock()
	case "language":
		if value != "de" && value != "en" {
			return g, model.Errorf(model.KindInvalid, "language must be de or en")
		}
		st.mu.Lock()
		st.language = value
		st.mu.Unlock()
	default:
		return g, model.Errorf(model.KindInvalid, "only title and language can be changed here")
	}
	return assistants.Changed{File: "/etc/nasportal/config.toml", Backup: "/var/lib/nasportal-helper/backup/" + time.Now().Format("20060102T150405")}, nil
}

func (m mockAssist) TimezoneSet(ctx context.Context, zone string) (err error) {
	defer func() {
		m.s.audit(ctx, "assist.timezone", map[string]any{"assistant": map[string]any{"value": zone}}, err, "")
	}()
	if !slices.Contains(mockZones, zone) {
		return model.Errorf(model.KindInvalid, "unknown time zone %q", zone)
	}
	st := m.s.assist()
	st.mu.Lock()
	st.zone = zone
	st.mu.Unlock()
	return nil
}

func (m mockAssist) RestartTimeSet(ctx context.Context, hhmm string) (err error) {
	defer func() {
		m.s.audit(ctx, "assist.reboot_time", map[string]any{"assistant": map[string]any{"value": hhmm}}, err, "")
	}()
	if !assistants.ValidAt(hhmm) {
		return model.Errorf(model.KindInvalid, "time must be HH:MM (00:00–23:59)")
	}
	st := m.s.assist()
	st.mu.Lock()
	st.restart = hhmm
	st.mu.Unlock()
	return nil
}

// ---- managed port forwards (demo: in-memory router, fake DNS)

var (
	pfMu   sync.Mutex
	pfMgrs = map[*Source]*assistants.PortManager{}
)

func (s *Source) portManager() *assistants.PortManager {
	pfMu.Lock()
	defer pfMu.Unlock()
	if m, ok := pfMgrs[s]; ok {
		return m
	}
	rt := &assistants.MemRouter{WAN4: "87.182.225.31", WAN6: "2a02:810d:1234:5600:3a10:d5ff:fe00:1"}
	nas := "192.168.1.52"
	for _, e := range []struct {
		sh    assistants.Share
		lease int
	}{
		{assistants.Share{External: 51820, Protocol: "UDP", Intern: 51820, Target: nas, Active: true, Description: "Sicherungstunnel.Remote"}, 2700},
		{assistants.Share{External: 5020, Protocol: "TCP", Intern: 5020, Target: nas, Active: true, Description: "Auslosung"}, 900},
		{assistants.Share{External: 6281, Protocol: "TCP", Intern: 6281, Target: nas, Active: true, Description: "Hyper Backup Vault"}, 0},
		{assistants.Share{External: 443, Protocol: "TCP", Intern: 443, Target: "192.168.1.48", Active: true, Description: "fritzbox-2 https"}, 0},
		{assistants.Share{External: 3478, Protocol: "UDP", Intern: 3478, Target: "192.168.1.61", Active: true, Description: "Teams"}, 3400},
	} {
		rt.Put(e.sh, e.lease)
	}
	off := false
	cfg := s.cfg.PortForwards
	if len(cfg.Forwards) == 0 {
		cfg.Enabled = true
		cfg.DDNSName = "home.example.org"
		cfg.Forwards = []config.PortForward{
			{Name: "tunnel", Protocol: "UDP", External: 51820, Internal: 51820, Description: "Sicherungstunnel.Remote", Lease: 3600, AutoRenew: true},
			{Name: "auslosung", Protocol: "TCP", External: 5020, Internal: 5020, Description: "Auslosung", Lease: 900, Until: "2026-12-25"},
			{Name: "teddycloud", Protocol: "TCP", External: 8000, Internal: 8000, Description: "teddycloud", Lease: 3600},
			{Name: "immich", Protocol: "TCP", External: 2283, Internal: 2283, Description: "Immich", Lease: 3600, Enabled: &off},
			{Name: "hyperbackup", Protocol: "TCP", External: 6281, Internal: 6281, Description: "Hyper Backup Vault", Until: "2026-11-30"},
		}
	}
	m := &assistants.PortManager{Cfg: cfg, Gateway: "192.168.1.1", Resolver: assistants.FakeResolver{"home.example.org": {"87.182.225.31"}},
		Open:  func() (assistants.Router, error) { return rt, nil },
		OwnIP: func() string { return nas }}
	pfMgrs[s] = m
	return m
}

func (m mockAssist) PortForwardsManaged(ctx context.Context) assistants.ManagedOverview {
	return m.s.portManager().Overview(ctx)
}

func (m mockAssist) PortForwardSwitch(ctx context.Context, req assistants.SwitchRequest) (o assistants.ManagedOverview, err error) {
	defer func() {
		m.s.audit(ctx, "assist.port_forward_switch", map[string]any{"assistant": map[string]any{"name": req.Name}}, err, "")
	}()
	return m.s.portManager().Switch(ctx, req)
}

func (m mockAssist) PortForwardRenew(ctx context.Context, name string) (o assistants.ManagedOverview, err error) {
	defer func() {
		m.s.audit(ctx, "assist.port_forward_renew", map[string]any{"assistant": map[string]any{"name": name}}, err, "")
	}()
	return m.s.portManager().Renew(ctx, name)
}
