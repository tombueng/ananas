package gateway

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"nasportal/internal/fsx"
)

// Manager writes, tests and removes the gateway files (root helper).
type Manager struct {
	SitesAvailable string // /etc/nginx/sites-available
	SitesEnabled   string // /etc/nginx/sites-enabled
	CertDir        string // /etc/letsencrypt/live (<name>/fullchain.pem)
	Env            Env
	Store          *Store
	// Nginx runs the nginx binary ("-t", "-s reload"); nil = nginx is not installed.
	Nginx func(ctx context.Context, args ...string) (string, error)
	Now   func() time.Time
	// HTTPGet fetches a URL (Test); replaceable in tests.
	HTTPGet func(ctx context.Context, url, serverName string) (int, error)
	// Probe dials a target ("host:port") and returns running | port_closed |
	// starting; nil = real dial. Replaceable in tests.
	Probe func(ctx context.Context, target string) string
	// Backing says whether the container / VM behind a service runs:
	// "running", "stopped" or "" (unknown); nil = not asked.
	Backing func(ctx context.Context, d Service) string
	// DirectFile holds the nft rules of "block direct access" (see directblock.go).
	DirectFile string
	Direct     DirectParams
	// Run executes a command (nft, systemd-run, systemctl); nil = not available.
	Run func(ctx context.Context, name string, args ...string) (string, error)
	// Listening says whether something accepts connections on a local port; nil = not checked.
	// "nginx -s reload" only sends a signal: a port held by another process still reports success.
	Listening func(ctx context.Context, port int) bool
	// ListenWait is how long Apply waits for the port after a reload (default 3 s).
	ListenWait time.Duration
}

// opMu serialises every operation that changes nginx files or firewall rules
// (the root helper handles each connection in its own goroutine, and each call
// builds a fresh Manager, so the lock has to be package-wide).
var opMu sync.Mutex

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

// Availability says whether the gateway can be used on this machine and why not.
type Availability struct {
	Nginx        bool   `json:"nginx"`
	Certificates int    `json:"certificates"`
	OK           bool   `json:"ok"`
	Reason       string `json:"reason,omitempty"`
}

// Available: nginx and its site folders exist and a valid certificate is there.
func (m *Manager) Available() Availability {
	a := Availability{}
	if st, err := os.Stat(m.SitesAvailable); m.Nginx != nil && m.SitesAvailable != "" && err == nil && st.IsDir() {
		a.Nginx = true
	}
	for _, c := range m.Certificates() {
		if c.Valid {
			a.Certificates++
		}
	}
	switch {
	case !a.Nginx:
		a.Reason = "nginx is not installed here"
	case a.Certificates == 0:
		a.Reason = "no valid certificate found in " + m.CertDir
	default:
		a.OK = true
	}
	return a
}

// CertInfo describes a certificate found on the machine.
type CertInfo struct {
	Path     string    `json:"path"`
	Names    []string  `json:"names"`
	NotAfter time.Time `json:"not_after"`
	Valid    bool      `json:"valid"`
}

// Certificates lists the certificates below CertDir (<name>/fullchain.pem).
func (m *Manager) Certificates() []CertInfo {
	var out []CertInfo
	if m.CertDir == "" {
		return nil
	}
	paths, _ := filepath.Glob(filepath.Join(m.CertDir, "*", "fullchain.pem"))
	for _, p := range paths {
		if ci, err := ReadCert(p, m.now()); err == nil {
			out = append(out, ci)
		}
	}
	return out
}

// ReadCert reads the first certificate of a PEM file.
func ReadCert(path string, now time.Time) (CertInfo, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return CertInfo{}, err
	}
	blk, _ := pem.Decode(b)
	if blk == nil {
		return CertInfo{}, errors.New("no PEM data")
	}
	c, err := x509.ParseCertificate(blk.Bytes)
	if err != nil {
		return CertInfo{}, err
	}
	names := append([]string{}, c.DNSNames...)
	if len(names) == 0 && c.Subject.CommonName != "" {
		names = []string{c.Subject.CommonName}
	}
	return CertInfo{Path: path, Names: names, NotAfter: c.NotAfter, Valid: now.After(c.NotBefore) && now.Before(c.NotAfter)}, nil
}

// Covers reports whether the certificate is valid for host (wildcards: *.example.org covers a.example.org).
func (c CertInfo) Covers(host string) bool {
	host = strings.ToLower(host)
	for _, n := range c.Names {
		n = strings.ToLower(n)
		if n == host {
			return true
		}
		if strings.HasPrefix(n, "*.") {
			if i := strings.Index(host, "."); i > 0 && host[i+1:] == n[2:] {
				return true
			}
		}
	}
	return false
}

// ErrNoCertificate: no valid certificate covers the name; the service stays
// in port mode (or on its direct port) and the page says what is missing.
var ErrNoCertificate = errors.New("no valid certificate covers the name")

// Resolve turns Certificate "auto" into a path. Mode host needs a
// certificate that covers Host. Port mode takes one that covers Host, or the
// only valid one.
func (m *Manager) Resolve(d *Service) error {
	if d.Certificate != "" && d.Certificate != "auto" {
		return nil
	}
	certs := m.Certificates()
	for _, c := range certs {
		if c.Valid && d.Host != "" && c.Covers(d.Host) {
			d.Certificate = c.Path
			return nil
		}
	}
	if d.Mode != "host" {
		var valid []CertInfo
		for _, c := range certs {
			if c.Valid {
				valid = append(valid, c)
			}
		}
		if len(valid) >= 1 {
			d.Certificate = valid[0].Path
			return nil
		}
	}
	return fmt.Errorf("%w %q", ErrNoCertificate, d.Host)
}

// Preview renders the configuration without writing anything.
func (m *Manager) Preview(d Service) (string, error) {
	st, err := m.Store.Load()
	if err != nil {
		return "", err
	}
	if err := m.Resolve(&d); err != nil {
		return "", err
	}
	return Render(d, st.Defaults, m.Env)
}

// FileName is the name of the configuration file of a service.
func FileName(id string) string { return "ananas-gw-" + id + ".conf" }

// Apply renders the service, writes the files, tests nginx and reloads. On
// any error everything is put back as it was and nginx keeps its running
// configuration. A disabled service has its files removed. The service is
// stored only when the files are in place.
func (m *Manager) Apply(ctx context.Context, d Service) error {
	opMu.Lock()
	defer opMu.Unlock()
	if err := d.Validate0(); err != nil {
		return err
	}
	if !m.Available().Nginx {
		return errors.New("nginx is not available on this machine; the service stays on its direct port")
	}
	if !d.Enabled {
		if err := m.removeFiles(ctx, d.ID); err != nil {
			return err
		}
		return m.Store.Update(func(s *State) error { s.Services[d.ID] = d; return nil })
	}
	st, err := m.Store.Load()
	if err != nil {
		return err
	}
	if err := m.Resolve(&d); err != nil {
		return err
	}
	if ci, err := ReadCert(d.Certificate, m.now()); err != nil || !ci.Valid {
		return fmt.Errorf("certificate %s is missing or expired – the service stays on its direct port", d.Certificate)
	}
	conf, err := Render(d, st.Defaults, m.Env)
	if err != nil {
		return err
	}
	pages, err := ErrorPages(d)
	if err != nil {
		return err
	}
	if d.Mode != "host" && m.SitesEnabled != "" {
		if users := ForeignPortUsers([]string{m.SitesEnabled}, d.Port); len(users) > 0 {
			return fmt.Errorf("port %d is already served by the nginx site %s; turn that site off first or choose another port", d.Port, strings.Join(users, ", "))
		}
	}
	avail := filepath.Join(m.SitesAvailable, FileName(d.ID))
	enabled := filepath.Join(m.SitesEnabled, FileName(d.ID))
	old, readErr := os.ReadFile(avail)
	_, linkErr := os.Lstat(enabled)
	hadLink := linkErr == nil
	restore := func() {
		if readErr == nil {
			_ = fsx.WriteFileAtomic(avail, old, 0o644)
		} else {
			_ = os.Remove(avail)
		}
		if !hadLink {
			_ = os.Remove(enabled)
		}
	}
	pageDir := filepath.Join(m.Env.ErrorDir, d.ID)
	if err := os.MkdirAll(pageDir, 0o755); err != nil {
		return err
	}
	for name, content := range pages {
		if err := fsx.WriteFileAtomic(filepath.Join(pageDir, name), []byte(content), 0o644); err != nil {
			return err
		}
	}
	_, _ = m.WriteState(d.ID, m.Observe(ctx, d))
	if readErr == nil && bytes.Equal(old, []byte(conf)) && hadLink {
		// nothing changed; still make sure the running configuration is sound
		if out, err := m.Nginx(ctx, "-t"); err != nil {
			return fmt.Errorf("nginx -t: %v: %s", err, strings.TrimSpace(out))
		}
		return m.Store.Update(func(s *State) error { s.Services[d.ID] = d; return nil })
	}
	if err := fsx.WriteFileAtomic(avail, []byte(conf), 0o644); err != nil {
		return err
	}
	if !hadLink {
		if err := os.Symlink(filepath.Join("..", filepath.Base(m.SitesAvailable), FileName(d.ID)), enabled); err != nil {
			restore()
			return err
		}
	}
	if out, err := m.Nginx(ctx, "-t"); err != nil {
		restore()
		return fmt.Errorf("nginx -t failed, file removed again: %v: %s", err, strings.TrimSpace(out))
	}
	if out, err := m.Nginx(ctx, "-s", "reload"); err != nil {
		restore()
		if _, e2 := m.Nginx(ctx, "-t"); e2 == nil {
			_, _ = m.Nginx(ctx, "-s", "reload")
		}
		return fmt.Errorf("nginx reload failed, previous state restored: %v: %s", err, strings.TrimSpace(out))
	}
	if m.Listening != nil && (d.Mode == "" || d.Mode == "port") && d.Port > 0 {
		wait := m.ListenWait
		if wait == 0 {
			wait = 3 * time.Second
		}
		up := false
		for end := time.Now().Add(wait); ; {
			if m.Listening(ctx, d.Port) {
				up = true
				break
			}
			if !time.Now().Before(end) || ctx.Err() != nil {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if !up {
			restore()
			if _, e2 := m.Nginx(ctx, "-t"); e2 == nil {
				_, _ = m.Nginx(ctx, "-s", "reload")
			}
			return fmt.Errorf("nginx reloaded but nothing listens on port %d (held by another process?), previous state restored", d.Port)
		}
	}
	return m.Store.Update(func(s *State) error { s.Services[d.ID] = d; return nil })
}

// Validate0 checks what can be checked before the certificate is resolved.
func (d Service) Validate0() error {
	c := d
	if c.Certificate == "" || c.Certificate == "auto" {
		c.Certificate = "/x.pem"
	}
	return c.Validate()
}

// Remove takes the service out completely (files and stored entry); idempotent.
func (m *Manager) Remove(ctx context.Context, id string) error {
	opMu.Lock()
	defer opMu.Unlock()
	if !ValidID(id) {
		return fmt.Errorf("invalid id %q", id)
	}
	if err := m.removeFiles(ctx, id); err != nil {
		return err
	}
	return m.Store.Update(func(s *State) error { delete(s.Services, id); return nil })
}

func (m *Manager) removeFiles(ctx context.Context, id string) error {
	if m.Nginx == nil || m.SitesAvailable == "" {
		return nil
	}
	avail := filepath.Join(m.SitesAvailable, FileName(id))
	enabled := filepath.Join(m.SitesEnabled, FileName(id))
	_, e1 := os.Lstat(avail)
	_, e2 := os.Lstat(enabled)
	if e1 != nil && e2 != nil {
		return nil
	}
	old, _ := os.ReadFile(avail)
	_ = os.Remove(enabled)
	_ = os.Remove(avail)
	if out, err := m.Nginx(ctx, "-t"); err != nil {
		// the test fails for another reason: put it back, do not make it worse
		_ = fsx.WriteFileAtomic(avail, old, 0o644)
		_ = os.Symlink(filepath.Join("..", filepath.Base(m.SitesAvailable), FileName(id)), enabled)
		return fmt.Errorf("nginx -t failed, state kept: %v: %s", err, strings.TrimSpace(out))
	}
	if out, err := m.Nginx(ctx, "-s", "reload"); err != nil {
		return fmt.Errorf("nginx reload: %v: %s", err, strings.TrimSpace(out))
	}
	_ = os.RemoveAll(filepath.Join(m.Env.ErrorDir, id))
	return nil
}

// Check is one line of a test.
type Check struct {
	Name string `json:"name"`
	OK   bool   `json:"ok"`
	Text string `json:"text,omitempty"`
}

// Test checks a stored service from the inside: file present, target
// answers, the HTTPS port presents the certificate of the name, a request
// through the gateway gets an answer.
func (m *Manager) Test(ctx context.Context, id string) ([]Check, error) {
	st, err := m.Store.Load()
	if err != nil {
		return nil, err
	}
	d, ok := st.Services[id]
	if !ok {
		return nil, fmt.Errorf("unknown service %q", id)
	}
	var out []Check
	add := func(name string, ok bool, f string, a ...any) {
		out = append(out, Check{name, ok, fmt.Sprintf(f, a...)})
	}
	if _, err := os.Lstat(filepath.Join(m.SitesEnabled, FileName(id))); err != nil {
		add("config", false, "%s", "no gateway file for "+id)
		return out, nil
	}
	add("config", true, "%s", FileName(id))
	c, err := net.DialTimeout("tcp", d.Target, 3*time.Second)
	if err != nil {
		add("target", false, "%s does not answer: %v", d.Target, err)
	} else {
		c.Close()
		add("target", true, "%s", d.Target)
	}
	port := d.Port
	if d.Mode == "host" {
		port = 443
	}
	sni := d.Host
	if sni == "" {
		sni = "localhost"
	}
	conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 3 * time.Second}, "tcp", fmt.Sprintf("127.0.0.1:%d", port),
		&tls.Config{ServerName: sni, InsecureSkipVerify: true}) //nolint:gosec // we only read the certificate
	if err != nil {
		add("https", false, "port %d: %v", port, err)
	} else {
		certs := conn.ConnectionState().PeerCertificates
		conn.Close()
		if len(certs) > 0 {
			left := int(certs[0].NotAfter.Sub(m.now()).Hours() / 24)
			add("certificate", left > 0 && (sni == "localhost" || certs[0].VerifyHostname(sni) == nil),
				"valid until %s (%d days)", certs[0].NotAfter.Format("2006-01-02"), left)
		}
		add("https", true, "port %d", port)
	}
	get := m.HTTPGet
	if get == nil {
		get = defaultGet
	}
	u := fmt.Sprintf("https://127.0.0.1:%d/", port)
	if code, err := get(ctx, u, sni); err != nil {
		add("request", false, "%v", err)
	} else {
		add("request", code < 500, "HTTP %d", code)
	}
	return out, nil
}

func defaultGet(ctx context.Context, url, serverName string) (int, error) {
	return httpGet(ctx, url, serverName)
}

// Import reads the existing nginx sites (read only) and proposes services.
// knownVMs maps VM addresses to their names (optional).
func (m *Manager) Import(knownVMs map[string]string, host string) ([]ImportCandidate, error) {
	st, err := m.Store.Load()
	if err != nil {
		return nil, err
	}
	cert := "auto"
	if d := (Service{Mode: "port", Host: host, Certificate: "auto"}); m.Resolve(&d) == nil {
		cert = d.Certificate
	}
	out, err := ImportScan(ImportEnv{Dirs: []string{m.SitesEnabled}, Services: st.Services, KnownVMs: knownVMs, Host: host, Certificate: cert})
	if out == nil {
		out = []ImportCandidate{}
	}
	return out, err
}
