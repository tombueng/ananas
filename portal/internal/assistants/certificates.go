// Package assistants holds data and checks of the guided assistants
// (certificates, port forwardings, backup partner, initial setup).
//
// Everything here is pure logic over files and program output whose locations
// come from outside (Places); the helper calls the root parts
// (internal/priv/assistants.go), the rest runs in the web process.
package assistants

import (
	"bufio"
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Warning levels by remaining days (30/14/7 days before expiry).
const (
	LevelOK       = "ok"
	LevelNote     = "notice"   // ≤ 30 days
	LevelWarning  = "warning"  // ≤ 14 days
	LevelCritical = "critical" // ≤ 7 days
	LevelExpired  = "expired"
	LevelFailure  = "error" // file missing or broken
)

// Level maps the remaining days to a warning level.
func Level(days int) string {
	switch {
	case days < 0:
		return LevelExpired
	case days <= 7:
		return LevelCritical
	case days <= 14:
		return LevelWarning
	case days <= 30:
		return LevelNote
	}
	return LevelOK
}

// RemainingDays: days remaining until notAfter (partial days do not count; negative = expired).
func RemainingDays(notAfter, now time.Time) int {
	d := notAfter.Sub(now)
	if d < 0 {
		return -1 - int((-d)/(24*time.Hour))
	}
	return int(d / (24 * time.Hour))
}

// Certificate describes a certificate file and who uses it.
type Certificate struct {
	ID          string   `json:"id"`     // short form of the path (stable)
	Source      string   `json:"source"` // portal, nginx, cockpit, letsencrypt, pulse
	File        string   `json:"file"`
	Key         string   `json:"key,omitempty"`
	Usage       []string `json:"usage"` // e.g. "nginx immich.conf :2283"
	Present     bool     `json:"present"`
	Failure     string   `json:"error,omitempty"`
	Name        string   `json:"name"`
	Names       []string `json:"names"`
	Issuer      string   `json:"issuer"`
	SelfSigned  bool     `json:"self_signed"`
	LetsEncrypt bool     `json:"letsencrypt"`
	From        int64    `json:"from"`
	To          int64    `json:"to"`
	Days        int      `json:"days"`
	Level       string   `json:"level"`
	Fingerprint string   `json:"fingerprint"`
	KeyType     string   `json:"key_type"`
	Chain       int      `json:"chain"` // certificates in the file
	Inactive    bool     `json:"inactive,omitempty"`
	Watched     bool     `json:"monitored"` // listed in nasmelder [checks.certificates] files
}

// ParsePEM reads all CERTIFICATE blocks; other blocks are skipped.
func ParsePEM(data []byte) ([]*x509.Certificate, error) {
	var out []*x509.Certificate
	rest := data
	for {
		var b *pem.Block
		b, rest = pem.Decode(rest)
		if b == nil {
			break
		}
		if b.Type != "CERTIFICATE" {
			continue
		}
		c, err := x509.ParseCertificate(b.Bytes)
		if err != nil {
			return nil, fmt.Errorf("certificate %d: %w", len(out)+1, err)
		}
		out = append(out, c)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no PEM certificate found")
	}
	return out, nil
}

// Fingerprint: SHA-256 of the DER data, hex with colons.
func Fingerprint(c *x509.Certificate) string {
	sum := sha256.Sum256(c.Raw)
	h := strings.ToUpper(hex.EncodeToString(sum[:]))
	var b strings.Builder
	for i := 0; i < len(h); i += 2 {
		if i > 0 {
			b.WriteByte(':')
		}
		b.WriteString(h[i : i+2])
	}
	return b.String()
}

// KeyType describes the public key ("ECDSA P-256", "RSA 2048").
func KeyType(pub any) string {
	switch k := pub.(type) {
	case *rsa.PublicKey:
		return "RSA " + strconv.Itoa(k.N.BitLen())
	case *ecdsa.PublicKey:
		return "ECDSA " + k.Curve.Params().Name
	case ed25519.PublicKey:
		return "Ed25519"
	}
	return "?"
}

func namesFrom(c *x509.Certificate) []string {
	n := append([]string{}, c.DNSNames...)
	for _, ip := range c.IPAddresses {
		n = append(n, ip.String())
	}
	if len(n) == 0 && c.Subject.CommonName != "" {
		n = append(n, c.Subject.CommonName)
	}
	return n
}

func issuerName(c *x509.Certificate) string {
	if c.Issuer.CommonName != "" {
		if len(c.Issuer.Organization) > 0 && !strings.Contains(c.Issuer.CommonName, c.Issuer.Organization[0]) {
			return c.Issuer.Organization[0] + " " + c.Issuer.CommonName
		}
		return c.Issuer.CommonName
	}
	if len(c.Issuer.Organization) > 0 {
		return c.Issuer.Organization[0]
	}
	return c.Issuer.String()
}

// Describe fills in the certificate details from the first certificate (leaf).
func Describe(z *Certificate, certs []*x509.Certificate, now time.Time) {
	c := certs[0]
	z.Present = true
	z.Names = namesFrom(c)
	z.Name = c.Subject.CommonName
	if z.Name == "" && len(z.Names) > 0 {
		z.Name = z.Names[0]
	}
	z.Issuer = issuerName(c)
	z.SelfSigned = bytes.Equal(c.RawIssuer, c.RawSubject) && c.CheckSignature(c.SignatureAlgorithm, c.RawTBSCertificate, c.Signature) == nil
	z.LetsEncrypt = strings.Contains(strings.Join(c.Issuer.Organization, " "), "Let's Encrypt")
	z.From, z.To = c.NotBefore.Unix(), c.NotAfter.Unix()
	z.Days = RemainingDays(c.NotAfter, now)
	z.Level = Level(z.Days)
	z.Fingerprint = Fingerprint(c)
	z.KeyType = KeyType(c.PublicKey)
	z.Chain = len(certs)
}

// LiesFile reads a certificate file (at most 1 MiB) and describes it.
func LiesFile(z *Certificate, now time.Time) {
	if z.ID == "" {
		z.ID = FileID(z.File)
	}
	if z.Usage == nil {
		z.Usage = []string{}
	}
	if z.Names == nil {
		z.Names = []string{}
	}
	data, err := readKlein(z.File, 1<<20)
	if err != nil {
		z.Level = LevelFailure
		if os.IsNotExist(err) {
			z.Failure = "missing"
		} else {
			z.Failure = err.Error()
		}
		return
	}
	certs, err := ParsePEM(data)
	if err != nil {
		z.Level, z.Failure = LevelFailure, err.Error()
		return
	}
	Describe(z, certs, now)
}

func readKlein(path string, max int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	if st.Size() > max {
		return nil, fmt.Errorf("%s is too large", path)
	}
	b := make([]byte, st.Size())
	n, err := f.Read(b)
	if err != nil && n == 0 && st.Size() > 0 {
		return nil, err
	}
	return b[:n], nil
}

// FileID: short, stable identifier of a path (for lists in the browser).
func FileID(p string) string {
	sum := sha256.Sum256([]byte(p))
	return hex.EncodeToString(sum[:6])
}

// ---------------- nginx ----------------

// NginxFund: one ssl_certificate entry of an nginx site.
type NginxFund struct {
	Site  string // file name in sites-enabled
	File  string
	Key   string
	Ports []int
}

var (
	nginxCertRe   = regexp.MustCompile(`^\s*ssl_certificate\s+("?)([^";\s]+)("?)\s*;`)
	nginxKeyRe    = regexp.MustCompile(`^\s*ssl_certificate_key\s+("?)([^";\s]+)("?)\s*;`)
	nginxListenRe = regexp.MustCompile(`^\s*listen\s+([^;]+);`)
	nginxPortRe   = regexp.MustCompile(`(?:^|:|\])(\d{1,5})$`)
)

// NginxSite reads a site file: per server block the certificates and the
// ports with ssl. Variables ($ssl_server_name) are skipped.
func NginxSite(name string, text string) []NginxFund {
	var out []NginxFund
	type block struct {
		ports       []int
		certs, keys []string
	}
	var cur *block
	depth, serverDepth := 0, -1
	flush := func() {
		if cur == nil {
			return
		}
		for i, c := range cur.certs {
			f := NginxFund{Site: name, File: c, Ports: cur.ports}
			if i < len(cur.keys) {
				f.Key = cur.keys[i]
			}
			out = append(out, f)
		}
		cur = nil
	}
	sc := bufio.NewScanner(strings.NewReader(text))
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "server") && strings.Contains(t, "{") && (len(t) == 6 || t[6] == ' ' || t[6] == '{') {
			flush()
			cur = &block{}
			serverDepth = depth
		}
		if cur != nil {
			if m := nginxCertRe.FindStringSubmatch(line); m != nil && !strings.HasPrefix(m[2], "$") {
				cur.certs = append(cur.certs, m[2])
			} else if m := nginxKeyRe.FindStringSubmatch(line); m != nil && !strings.HasPrefix(m[2], "$") {
				cur.keys = append(cur.keys, m[2])
			} else if m := nginxListenRe.FindStringSubmatch(line); m != nil {
				f := strings.Fields(m[1])
				ssl := false
				for _, x := range f[1:] {
					if x == "ssl" || x == "quic" {
						ssl = true
					}
				}
				if pm := nginxPortRe.FindStringSubmatch(f[0]); pm != nil && ssl {
					p, _ := strconv.Atoi(pm[1])
					if !containsInt(cur.ports, p) {
						cur.ports = append(cur.ports, p)
					}
				}
			}
		}
		depth += strings.Count(line, "{") - strings.Count(line, "}")
		if cur != nil && depth <= serverDepth {
			flush()
			serverDepth = -1
		}
	}
	flush()
	return out
}

func containsInt(l []int, v int) bool {
	for _, x := range l {
		if x == v {
			return true
		}
	}
	return false
}

// NginxDir reads all sites in dir (symlinks are followed). If dir is missing,
// the result is empty.
func NginxDir(dir string) []NginxFund {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []NginxFund
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		data, err := readKlein(filepath.Join(dir, e.Name()), 1<<20)
		if err != nil {
			continue
		}
		out = append(out, NginxSite(e.Name(), string(data))...)
	}
	return out
}

// ---------------- Cockpit ----------------

// CockpitFiles: the .cert files in ws-certs.d; Cockpit takes the
// alphabetically last one (the others count as inactive).
func CockpitFiles(dir string) (active string, all []string) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return "", nil
	}
	for _, e := range ents {
		if strings.HasSuffix(e.Name(), ".cert") && !e.IsDir() {
			all = append(all, filepath.Join(dir, e.Name()))
		}
	}
	sort.Strings(all)
	if len(all) > 0 {
		active = all[len(all)-1]
	}
	return active, all
}

// ---------------- Inventory ----------------

// Places: where the certificates are. Empty fields are skipped.
type Places struct {
	PortalCert, PortalKey string
	PortalPort            string // display, e.g. ":5001"
	Nginx                 string // /etc/nginx/sites-enabled
	Cockpit               string // /etc/cockpit/ws-certs.d
	LetsEncrypt           string // /etc/letsencrypt
	LELog                 string // /var/log/letsencrypt/letsencrypt.log
	Melder                string // /etc/nasmelder/config.toml
	Certbot               string // program, "" = look it up
}

// StandardPlaces: Debian paths.
func StandardPlaces() Places {
	return Places{Nginx: "/etc/nginx/sites-enabled", Cockpit: "/etc/cockpit/ws-certs.d", LetsEncrypt: "/etc/letsencrypt",
		LELog: "/var/log/letsencrypt/letsencrypt.log", Melder: "/etc/nasmelder/config.toml"}
}

// Overview: all certificates of the device.
type Overview struct {
	At           int64         `json:"time"`
	Certificates []Certificate `json:"certificates"`
	LetsEncrypt  LetsEncrypt   `json:"letsencrypt"`
	Pulse        Pulse         `json:"pulse"`
	Nginx        bool          `json:"nginx"`   // sites-enabled present
	Cockpit      bool          `json:"cockpit"` // ws-certs.d present
	PortalFile   string        `json:"portal_file"`
	// LEDeployed: the Let's Encrypt deploy hook writes the portal files
	// (an uploaded certificate would be replaced at the next renewal)
	LEDeployed bool `json:"le_deployed"`
}

// Pulse: certificate check of nasmelder.
type Pulse struct {
	Present  bool     `json:"present"`
	Active   bool     `json:"active"`
	Files    []string `json:"files"`
	WarnDays int      `json:"warn_days"`
	CritDays int      `json:"critical_days"`
	Failure  string   `json:"error,omitempty"`
}

// Inventory collects the certificates. pulse are the files from
// [checks.certificates] (files additionally listed there appear as source
// "pulse").
func Inventory(o Places, pulse Pulse, now time.Time) Overview {
	u := Overview{At: now.Unix(), Pulse: pulse, PortalFile: o.PortalCert}
	byPath := map[string]*Certificate{}
	var order []string
	add := func(source, file, key, usage string, inactive bool) {
		if file == "" {
			return
		}
		file = filepath.Clean(file)
		z, ok := byPath[file]
		if !ok {
			z = &Certificate{Source: source, File: file, Key: key, Usage: []string{}, Inactive: inactive}
			byPath[file] = z
			order = append(order, file)
		} else if z.Inactive && !inactive {
			z.Inactive = false
		}
		if usage != "" && !containsStr(z.Usage, usage) {
			z.Usage = append(z.Usage, usage)
		}
	}
	if o.PortalCert != "" {
		add("portal", o.PortalCert, o.PortalKey, "Portal "+o.PortalPort, false)
	}
	if o.Nginx != "" {
		if st, err := os.Stat(o.Nginx); err == nil && st.IsDir() {
			u.Nginx = true
		}
		for _, f := range NginxDir(o.Nginx) {
			v := "nginx " + f.Site
			for _, p := range f.Ports {
				v += " :" + strconv.Itoa(p)
			}
			add("nginx", f.File, f.Key, v, false)
		}
	}
	if o.Cockpit != "" {
		active, all := CockpitFiles(o.Cockpit)
		if st, err := os.Stat(o.Cockpit); err == nil && st.IsDir() {
			u.Cockpit = true
		}
		for _, f := range all {
			v := "Cockpit"
			if f != active {
				v = "Cockpit (" + filepathBase(f) + ")"
			}
			add("cockpit", f, strings.TrimSuffix(f, ".cert")+".key", v, f != active)
		}
	}
	if o.LetsEncrypt != "" {
		u.LetsEncrypt = LiesLetsEncrypt(o, now)
		for _, c := range u.LetsEncrypt.Certificates {
			add("letsencrypt", c.File, filepath.Join(filepath.Dir(c.File), "privkey.pem"), "Let's Encrypt "+c.Name, false)
		}
		u.LEDeployed = o.PortalCert != "" && u.LetsEncrypt.HookDeployed(o.PortalCert)
	}
	for _, f := range pulse.Files {
		add("pulse", f, "", "", false)
	}
	watched := map[string]bool{}
	for _, f := range pulse.Files {
		watched[filepath.Clean(f)] = true
	}
	for _, p := range order {
		z := byPath[p]
		LiesFile(z, now)
		z.Watched = watched[p]
		u.Certificates = append(u.Certificates, *z)
	}
	if u.Certificates == nil {
		u.Certificates = []Certificate{}
	}
	return u
}

func filepathBase(p string) string { return filepath.Base(p) }

func containsStr(l []string, v string) bool {
	for _, x := range l {
		if x == v {
			return true
		}
	}
	return false
}

// ---------------- Let's Encrypt ----------------

// LECert: one certificate lineage of certbot.
type LECert struct {
	Name          string   `json:"name"`
	Domains       []string `json:"domains"`
	File          string   `json:"file"` // live/<name>/fullchain.pem
	Authenticator string   `json:"authenticator"`
	Webroot       string   `json:"webroot,omitempty"`
	Staging       bool     `json:"staging"`
	KeyType       string   `json:"key_type,omitempty"`
	To            int64    `json:"to"`
	Days          int      `json:"days"`
	Level         string   `json:"level"`
	Failure       string   `json:"error,omitempty"`
}

// LERun: last certbot run from letsencrypt.log.
type LERun struct {
	At      int64  `json:"time"`
	OK      bool   `json:"ok"`
	Message string `json:"message,omitempty"`
}

type LetsEncrypt struct {
	Present      bool                `json:"present"` // /etc/letsencrypt exists
	Certbot      bool                `json:"certbot"` // program installed
	Certificates []LECert            `json:"certificates"`
	Hooks        map[string][]string `json:"hooks"` // pre/post/deploy → file names
	HookPort80   bool                `json:"hook_port80"`
	Run          *LERun              `json:"run,omitempty"`
	hookText     string
}

// HookDeployed: a deploy hook names the file (i.e. copies it there).
func (l LetsEncrypt) HookDeployed(file string) bool {
	return file != "" && strings.Contains(l.hookText, file)
}

var leNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,252}$`)

// ValidLEName: name of a certbot lineage (directory under live/).
func ValidLEName(n string) bool { return leNameRe.MatchString(n) && !strings.Contains(n, "..") }

// RenewalConf reads the keys of a renewal/<name>.conf (INI, flat).
func RenewalConf(text string) map[string]string {
	m := map[string]string{}
	section := ""
	for _, l := range strings.Split(text, "\n") {
		t := strings.TrimSpace(l)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		if strings.HasPrefix(t, "[") {
			section = strings.Trim(t, "[]")
			continue
		}
		k, v, ok := strings.Cut(t, "=")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if section == "renewalparams" || section == "" {
			m[k] = v
		} else if section == "[webroot_map]" || section == "webroot_map" {
			m["webroot_map."+k] = v
		}
	}
	return m
}

// LiesLetsEncrypt: lineages, hooks and the last run.
func LiesLetsEncrypt(o Places, now time.Time) LetsEncrypt {
	l := LetsEncrypt{Hooks: map[string][]string{}, Certificates: []LECert{}}
	if st, err := os.Stat(o.LetsEncrypt); err != nil || !st.IsDir() {
		return l
	}
	l.Present = true
	l.Certbot = o.Certbot != "" && fileExists(o.Certbot)
	if o.Certbot == "" {
		for _, p := range []string{"/usr/bin/certbot", "/usr/local/bin/certbot", "/snap/bin/certbot"} {
			if fileExists(p) {
				l.Certbot = true
			}
		}
	}
	ents, _ := os.ReadDir(filepath.Join(o.LetsEncrypt, "renewal"))
	for _, e := range ents {
		name, ok := strings.CutSuffix(e.Name(), ".conf")
		if !ok || !ValidLEName(name) {
			continue
		}
		c := LECert{Name: name, Domains: []string{}, File: filepath.Join(o.LetsEncrypt, "live", name, "fullchain.pem")}
		if data, err := readKlein(filepath.Join(o.LetsEncrypt, "renewal", e.Name()), 64<<10); err == nil {
			conf := RenewalConf(string(data))
			c.Authenticator = conf["authenticator"]
			c.KeyType = conf["key_type"]
			c.Staging = strings.Contains(conf["server"], "staging")
			c.Webroot = strings.TrimSuffix(conf["webroot_path"], ",")
			if f := conf["fullchain"]; f != "" {
				c.File = f
			}
		}
		z := Certificate{File: c.File}
		LiesFile(&z, now)
		if z.Present {
			c.Domains, c.To, c.Days, c.Level = z.Names, z.To, z.Days, z.Level
		} else {
			c.Level, c.Failure = LevelFailure, z.Failure
		}
		l.Certificates = append(l.Certificates, c)
	}
	var hookText strings.Builder
	for _, kind := range []string{"pre", "post", "deploy"} {
		hs, _ := os.ReadDir(filepath.Join(o.LetsEncrypt, "renewal-hooks", kind))
		names := []string{}
		for _, h := range hs {
			if h.IsDir() {
				continue
			}
			names = append(names, h.Name())
			if data, err := readKlein(filepath.Join(o.LetsEncrypt, "renewal-hooks", kind, h.Name()), 64<<10); err == nil {
				hookText.Write(data)
				if kind == "pre" && strings.Contains(string(data), " 80") {
					l.HookPort80 = true
				}
			}
		}
		l.Hooks[kind] = names
	}
	l.hookText = hookText.String()
	if o.LELog != "" {
		l.Run = LastRun(o.LELog)
	}
	return l
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

var (
	leLogTime = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}),\d+:`)
	// "1 renew failure(s), 0 parse failure(s)"; "no renewal failures" is success
	leFailRe = regexp.MustCompile(`[1-9]\d* renew failure`)
)

// LastRun evaluates the end of letsencrypt.log (certbot rewrites
// the file on every run): time of the last line, success if no
// line contains ERROR/"failed".
func LastRun(path string) *LERun {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil
	}
	// only the last 256 KiB
	if st.Size() > 256<<10 {
		f.Seek(st.Size()-256<<10, 0)
	}
	run := &LERun{OK: true, At: st.ModTime().Unix()}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		l := sc.Text()
		if m := leLogTime.FindStringSubmatch(l); m != nil {
			if t, err := time.ParseInLocation("2006-01-02 15:04:05", m[1], time.Local); err == nil {
				run.At = t.Unix()
			}
		}
		if strings.Contains(l, ":ERROR:") || strings.Contains(l, "All renewals failed") || leFailRe.MatchString(l) {
			run.OK = false
			if run.Message != "" && !strings.Contains(l, ":ERROR:") {
				continue
			}
			msg := l
			if i := strings.Index(l, ":ERROR:"); i >= 0 {
				msg = l[i+7:]
			}
			if _, after, ok := strings.Cut(msg, ":"); ok && strings.Contains(msg, "certbot") {
				msg = after
			}
			if len(msg) > 300 {
				msg = msg[:300] + "…"
			}
			run.Message = strings.TrimSpace(msg)
		}
	}
	return run
}
