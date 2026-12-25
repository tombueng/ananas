package hosting

// The real certbot side of the domain assistant: what the local certbot knows
// (account contact, webroot, renewal timer) and running it. Everything is read
// from certbot's own files; nothing is stored by the portal.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"nasportal/internal/assistants"
)

// CertbotInfo is what is known about the local certbot.
type CertbotInfo struct {
	Installed bool
	// Account says that an ACME account exists for the server that is used (production,
	// or staging for a test); Email is its contact address, or the one of another account.
	Account bool
	Email   string
	// Webroot is the folder nginx serves /.well-known/acme-challenge/ from.
	Webroot   string
	WebrootOK bool
	// Renewal is "timer", "cron" or "" (nothing renews certificates automatically).
	Renewal string
}

// RunOpts say what a certbot run may do to the router.
type RunOpts struct {
	// OpenPort80 lets the run open the router forward for port 80 for the challenge and close it afterwards
	// (only the device administrator may; it needs the port80 script). Without it nothing is touched.
	OpenPort80 bool
}

// Certbot is the certificate client.
type Certbot interface {
	// Info looks at the installation; test asks about the staging account.
	Info(ctx context.Context, test bool) CertbotInfo
	// Run runs certbot with args and reports its output lines. The error carries the last lines.
	Run(ctx context.Context, args []string, opts RunOpts, emit func(string)) error
}

// Standard places.
const (
	DefaultWebroot = "/var/www/acme"
	prodServerDir  = "acme-v02.api.letsencrypt.org"
	stageServerDir = "acme-staging-v02.api.letsencrypt.org"
)

// OSCertbot runs the certbot program of the device.
type OSCertbot struct {
	// Bin is the program; empty = the first of the usual places that exists.
	Bin string
	// LEDir is /etc/letsencrypt.
	LEDir string
	// NginxDirs are searched for the acme-challenge location (sites-enabled, conf.d).
	NginxDirs []string
	// Systemctl asks systemd ("is-enabled certbot.timer"); nil = the real one.
	Systemctl func(ctx context.Context, args ...string) (string, error)
	// CronFiles are checked for a certbot job when there is no timer.
	CronFiles []string
	Env       []string
	// Timeout of one run; 0 = 10 minutes.
	Timeout time.Duration
	// Port80Script opens/closes the router forward for the challenge ("auf 80 <s>", "zu 80");
	// empty or missing = nothing is done.
	Port80Script string
}

// NewOSCertbot returns the certbot of the usual places.
func NewOSCertbot(env []string) *OSCertbot {
	return &OSCertbot{LEDir: "/etc/letsencrypt", NginxDirs: []string{"/etc/nginx/sites-enabled", "/etc/nginx/conf.d"},
		CronFiles: []string{"/etc/cron.d/certbot"}, Env: env, Port80Script: DefaultPort80Script}
}

func (c *OSCertbot) bin() string {
	if c.Bin != "" {
		if fileExists(c.Bin) {
			return c.Bin
		}
		return ""
	}
	for _, p := range []string{"/usr/bin/certbot", "/usr/local/bin/certbot", "/snap/bin/certbot"} {
		if fileExists(p) {
			return p
		}
	}
	return ""
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

var webrootPathRe = regexp.MustCompile(`^/[A-Za-z0-9._/-]{1,200}$`)

// ValidWebroot accepts an absolute path of plain characters (it ends up as an argument to certbot).
func ValidWebroot(p string) bool {
	return webrootPathRe.MatchString(p) && !strings.Contains(p, "..") && !strings.Contains(p, "//")
}

// Info looks at certbot's files.
func (c *OSCertbot) Info(ctx context.Context, test bool) CertbotInfo {
	in := CertbotInfo{Installed: c.bin() != ""}
	prod, stage := c.accountEmail(prodServerDir), c.accountEmail(stageServerDir)
	want, other := prod, stage
	if test {
		want, other = stage, prod
	}
	in.Account, in.Email = want.exists, want.email
	if in.Email == "" {
		in.Email = other.email
	}
	in.Webroot = c.webroot()
	if st, err := os.Stat(in.Webroot); err == nil && st.IsDir() {
		in.WebrootOK = true
	}
	in.Renewal = c.renewal(ctx)
	return in
}

type account struct {
	exists bool
	email  string
}

// accountEmail reads the contact of the ACME account of one server directory.
func (c *OSCertbot) accountEmail(server string) account {
	var a account
	files, _ := filepath.Glob(filepath.Join(c.LEDir, "accounts", server, "directory", "*", "regr.json"))
	for _, f := range files {
		a.exists = true
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var regr struct {
			Body struct {
				Contact []string `json:"contact"`
			} `json:"body"`
		}
		if json.Unmarshal(b, &regr) != nil {
			continue
		}
		for _, ct := range regr.Body.Contact {
			if e, ok := strings.CutPrefix(ct, "mailto:"); ok && ValidEmail(e) {
				a.email = e
				return a
			}
		}
	}
	return a
}

// webroot: the path of an existing webroot lineage, else the one of the nginx location, else the standard.
func (c *OSCertbot) webroot() string {
	ents, _ := os.ReadDir(filepath.Join(c.LEDir, "renewal"))
	for _, e := range ents {
		if !strings.HasSuffix(e.Name(), ".conf") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(c.LEDir, "renewal", e.Name()))
		if err != nil {
			continue
		}
		conf := assistants.RenewalConf(string(b))
		if conf["authenticator"] != "webroot" && conf["webroot_path"] == "" {
			continue
		}
		if p := strings.TrimSpace(strings.Split(conf["webroot_path"], ",")[0]); ValidWebroot(p) {
			return p
		}
	}
	if p := c.nginxWebroot(); p != "" {
		return p
	}
	return DefaultWebroot
}

var acmeLocationRe = regexp.MustCompile(`(?s)location\s+(?:\^~\s+)?/\.well-known/acme-challenge/?\s*\{[^}]*?\broot\s+([^;\s]+)\s*;`)

func (c *OSCertbot) nginxWebroot() string {
	for _, dir := range c.NginxDirs {
		files, _ := filepath.Glob(filepath.Join(dir, "*"))
		for _, f := range files {
			b, err := os.ReadFile(f)
			if err != nil || len(b) > 1<<20 {
				continue
			}
			if m := acmeLocationRe.FindSubmatch(b); m != nil && ValidWebroot(string(m[1])) {
				return string(m[1])
			}
		}
	}
	return ""
}

func (c *OSCertbot) renewal(ctx context.Context) string {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	sc := c.Systemctl
	if sc == nil {
		sc = func(ctx context.Context, args ...string) (string, error) {
			out, err := exec.CommandContext(ctx, "systemctl", args...).Output()
			return strings.TrimSpace(string(out)), err
		}
	}
	if out, _ := sc(ctx, "is-enabled", "certbot.timer"); out == "enabled" {
		return "timer"
	}
	for _, f := range c.CronFiles {
		if b, err := os.ReadFile(f); err == nil && strings.Contains(string(b), "certbot") {
			return "cron"
		}
	}
	return ""
}

// DefaultPort80Script opens and closes the router forward for port 80.
const DefaultPort80Script = "/usr/local/sbin/ds218plus-portfreigabe"

// port80Script is the script to call, or "" when the device has none.
func (c *OSCertbot) port80Script() string {
	if c.Port80Script == "" {
		return ""
	}
	if st, err := os.Stat(c.Port80Script); err == nil && !st.IsDir() {
		return c.Port80Script
	}
	return ""
}

// Run runs certbot and streams its output.
func (c *OSCertbot) Run(ctx context.Context, args []string, opts RunOpts, emit func(string)) error {
	bin := c.bin()
	if bin == "" {
		return errors.New("certbot is not installed")
	}
	to := c.Timeout
	if to == 0 {
		to = 10 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, to)
	defer cancel()
	// HTTP-01 needs port 80 from outside; the router forward is only open while the
	// challenge runs (same helper that the certbot renewal hooks use).
	if sc := c.port80Script(); sc != "" && opts.OpenPort80 {
		emit("opening port 80 on the router for the challenge")
		if out, err := exec.CommandContext(ctx, sc, "auf", "80", "900").CombinedOutput(); err != nil {
			emit("warning: could not open port 80: " + strings.TrimSpace(string(out)))
		}
		defer func() {
			_ = exec.Command(sc, "zu", "80").Run()
		}()
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = c.Env
	pr, pw, err := os.Pipe()
	if err != nil {
		return err
	}
	cmd.Stdout, cmd.Stderr = pw, pw
	if err := cmd.Start(); err != nil {
		pr.Close()
		pw.Close()
		return err
	}
	pw.Close()
	var last []string
	sc := bufio.NewScanner(pr)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		l := strings.TrimRight(sc.Text(), "\r ")
		if l == "" {
			continue
		}
		emit(l)
		last = append(last, l)
		if len(last) > 8 {
			last = last[1:]
		}
	}
	pr.Close()
	if err := cmd.Wait(); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("certbot did not finish in %s", to)
		}
		return fmt.Errorf("certbot failed (%v): %s", err, strings.Join(last, " | "))
	}
	return nil
}

var emailRe = regexp.MustCompile(`^[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)+$`)

// ValidEmail is a plain check of a contact address (it becomes an argument to certbot).
func ValidEmail(e string) bool {
	return len(e) <= 254 && emailRe.MatchString(e) && !strings.HasPrefix(e, "-")
}
