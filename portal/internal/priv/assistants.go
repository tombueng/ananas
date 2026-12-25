package priv

// Helper operations of the guided assistants: certificates (overview,
// Let's Encrypt renewal, installing an own certificate, monitoring by
// nasmelder), backup partner (WireGuard, Kopia) and the writing
// steps of the initial setup (device name/language in the portal
// configuration, time zone, maintenance window for reboots).
//
// All paths are fixed (assistPaths) or come from the helper's own
// configuration; only validated values come from the caller.

import (
	"context"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"nasportal/internal/assistants"
	"nasportal/internal/config"
	"nasportal/internal/fsx"
	"nasportal/internal/jobs"
	"nasportal/internal/model"
	"nasportal/internal/sysexec"
	"nasportal/internal/tlsutil"
)

// AssistantArgs: arguments of the assistant operations. Certificate and
// key travel together in Secret (the audit log redacts the
// key "secret"); Name names the certificate for the log.
type AssistantArgs struct {
	Secret  string   `json:"secret,omitempty"`
	Host    string   `json:"host,omitempty"`
	Name    string   `json:"name,omitempty"`
	Key     string   `json:"key,omitempty"`
	Value   string   `json:"value,omitempty"`
	Files   []string `json:"files,omitempty"`
	Enforce bool     `json:"enforce,omitempty"`
}

// AssistentPfade: feste Orte (Tests setzen eigene).
type AssistantPaths struct {
	Places     assistants.Places
	TLSDir     string // storage for an uploaded portal certificate without tls_cert
	AptConf    string
	AptConfDir string
	Restart    string // own file for the maintenance window
	Zoneinfo   string
	KopiaSpur  string
	PortalUnit string
	// Exec builds the runner for certbot (tests: fake)
	Exec func(argv ...string) jobs.Runner
}

var assistPaths = StandardAssistantPaths()

// StandardAssistentPfade: Debian-Pfade.
func StandardAssistantPaths() AssistantPaths {
	return AssistantPaths{Places: assistants.StandardPlaces(), TLSDir: "/etc/nasportal/tls",
		AptConf: "/etc/apt/apt.conf", AptConfDir: "/etc/apt/apt.conf.d", Restart: assistants.RestartFile,
		Zoneinfo: "/usr/share/zoneinfo", KopiaSpur: "/var/lib/kopia", PortalUnit: "nasportal.service",
		Exec: func(argv ...string) jobs.Runner { return jobs.Exec("", sysexec.Env, argv...) }}
}

// AssistantsBackend: the operations (Direct in the helper, Client in the web process).
type AssistantsBackend interface {
	AssistCertificates(ctx context.Context) (assistants.Overview, error)
	AssistCertificateRenew(ctx context.Context, name string, enforce bool) (model.JobRef, error)
	AssistCertificateInstall(ctx context.Context, pemText, host, name string) (assistants.Installed, error)
	AssistCertificatesWatch(ctx context.Context, files []string) error
	AssistPartner(ctx context.Context) (assistants.Partner, error)
	AssistUISet(ctx context.Context, key, value string) (assistants.Changed, error)
	AssistTimezone(ctx context.Context, zone string) error
	AssistRestartTime(ctx context.Context, hhmm string) error
}

func assistBackend(b Backend) (AssistantsBackend, error) {
	ab, ok := b.(AssistantsBackend)
	if !ok {
		return nil, model.Errorf(model.KindUnavailable, "assistants are not available in this helper")
	}
	return ab, nil
}

func assistArgs(a Args) AssistantArgs {
	if a.Assistant == nil {
		return AssistantArgs{}
	}
	return *a.Assistant
}

func init() {
	reg := func(name string, mutating bool, fn func(ctx context.Context, b AssistantsBackend, a AssistantArgs) (any, error)) {
		adminOps[name] = opDef{mutating, func(ctx context.Context, b Backend, a Args) (any, error) {
			ab, err := assistBackend(b)
			if err != nil {
				return nil, err
			}
			return fn(ctx, ab, assistArgs(a))
		}}
	}
	reg("assist.cert_list", false, func(ctx context.Context, b AssistantsBackend, a AssistantArgs) (any, error) {
		return b.AssistCertificates(ctx)
	})
	reg("assist.cert_renew", true, func(ctx context.Context, b AssistantsBackend, a AssistantArgs) (any, error) {
		return b.AssistCertificateRenew(ctx, a.Name, a.Enforce)
	})
	reg("assist.cert_install", true, func(ctx context.Context, b AssistantsBackend, a AssistantArgs) (any, error) {
		return b.AssistCertificateInstall(ctx, a.Secret, a.Host, a.Name)
	})
	reg("assist.cert_watch", true, func(ctx context.Context, b AssistantsBackend, a AssistantArgs) (any, error) {
		return none(b.AssistCertificatesWatch(ctx, a.Files))
	})
	reg("assist.partner", false, func(ctx context.Context, b AssistantsBackend, a AssistantArgs) (any, error) {
		return b.AssistPartner(ctx)
	})
	reg("assist.ui_set", true, func(ctx context.Context, b AssistantsBackend, a AssistantArgs) (any, error) {
		return b.AssistUISet(ctx, a.Key, a.Value)
	})
	reg("assist.timezone", true, func(ctx context.Context, b AssistantsBackend, a AssistantArgs) (any, error) {
		return none(b.AssistTimezone(ctx, a.Value))
	})
	reg("assist.reboot_time", true, func(ctx context.Context, b AssistantsBackend, a AssistantArgs) (any, error) {
		return none(b.AssistRestartTime(ctx, a.Value))
	})
}

// ---------------- Client ----------------

func (c Client) AssistCertificates(ctx context.Context) (assistants.Overview, error) {
	return callT[assistants.Overview](c, ctx, "assist.cert_list", nil)
}
func (c Client) AssistCertificateRenew(ctx context.Context, name string, enforce bool) (model.JobRef, error) {
	return callT[model.JobRef](c, ctx, "assist.cert_renew", Args{Assistant: &AssistantArgs{Name: name, Enforce: enforce}})
}
func (c Client) AssistCertificateInstall(ctx context.Context, pemText, host, name string) (assistants.Installed, error) {
	return callT[assistants.Installed](c, ctx, "assist.cert_install", Args{Assistant: &AssistantArgs{Secret: pemText, Host: host, Name: name}})
}
func (c Client) AssistCertificatesWatch(ctx context.Context, files []string) error {
	return c.call(ctx, "assist.cert_watch", Args{Assistant: &AssistantArgs{Files: files}}, nil)
}
func (c Client) AssistPartner(ctx context.Context) (assistants.Partner, error) {
	return callT[assistants.Partner](c, ctx, "assist.partner", nil)
}
func (c Client) AssistUISet(ctx context.Context, key, value string) (assistants.Changed, error) {
	return callT[assistants.Changed](c, ctx, "assist.ui_set", Args{Assistant: &AssistantArgs{Key: key, Value: value}})
}
func (c Client) AssistTimezone(ctx context.Context, zone string) error {
	return c.call(ctx, "assist.timezone", Args{Assistant: &AssistantArgs{Value: zone}}, nil)
}
func (c Client) AssistRestartTime(ctx context.Context, hhmm string) error {
	return c.call(ctx, "assist.reboot_time", Args{Assistant: &AssistantArgs{Value: hhmm}}, nil)
}

// ---------------- Direct ----------------

// currentConfig re-reads the configuration file (an installed
// certificate may have set tls_cert); without a file, the one loaded at start.
func (d *Direct) currentConfig() config.Config {
	if d.ConfigPath != "" {
		if c, err := config.Load(d.ConfigPath); err == nil {
			return c
		}
	}
	return d.cfg
}

func (d *Direct) certPlaces(cfg config.Config) assistants.Places {
	o := assistPaths.Places
	o.PortalCert, o.PortalKey, o.PortalPort = cfg.Server.TLSCert, cfg.Server.TLSKey, cfg.Server.HTTPS
	if o.PortalCert == "" && cfg.Server.HTTPS != "" && cfg.Server.StateDir != "" {
		o.PortalCert, o.PortalKey = filepath.Join(cfg.Server.StateDir, "cert.pem"), filepath.Join(cfg.Server.StateDir, "key.pem")
	}
	o.Melder = cfg.Melder.Config
	return o
}

func (d *Direct) pulseCert() assistants.Pulse {
	p := assistants.Pulse{Files: []string{}}
	cc, err := d.melderMgr().CertCheck()
	if err != nil {
		if model.KindOf(err) != model.KindUnavailable {
			p.Present, p.Failure = true, err.Error()
		}
		return p
	}
	p.Present, p.Active, p.Files, p.WarnDays, p.CritDays = true, cc.Enabled, cc.Files, cc.WarnDays, cc.CritDays
	return p
}

// AssistCertificates: all certificates of the device (also reads the Let's Encrypt
// files readable by root only; keys are never read).
func (d *Direct) AssistCertificates(context.Context) (assistants.Overview, error) {
	return assistants.Inventory(d.certPlaces(d.currentConfig()), d.pulseCert(), time.Now()), nil
}

func certbotDa() bool {
	for _, p := range []string{"/usr/bin/certbot", "/usr/local/bin/certbot", "/snap/bin/certbot"} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return true
		}
	}
	_, err := exec.LookPath("certbot")
	return err == nil
}

// AssistCertificateRenew starts `certbot renew` for one lineage as its
// own systemd unit (outside the helper's sandbox; the hooks briefly open
// port 80 via UPnP and distribute the new certificate).
func (d *Direct) AssistCertificateRenew(ctx context.Context, name string, enforce bool) (model.JobRef, error) {
	if !assistants.ValidLEName(name) {
		return model.JobRef{}, model.Errorf(model.KindInvalid, "invalid certificate name")
	}
	le := assistPaths.Places.LetsEncrypt
	if _, err := os.Stat(filepath.Join(le, "renewal", name+".conf")); err != nil {
		return model.JobRef{}, model.Errorf(model.KindNotFound, "no Let's Encrypt certificate %q", name)
	}
	if assistPaths.Places.Certbot == "" && !certbotDa() {
		return model.JobRef{}, model.Errorf(model.KindUnavailable, "certbot is not installed")
	}
	id := time.Now().Format("20060102-150405")
	argv := []string{"systemd-run", "--unit=nasportal-certbot-" + id, "--description=nasportal: Zertifikat erneuern (" + name + ")",
		"--collect", "--wait", "--pipe", "--quiet", "--", "certbot", "renew", "--non-interactive", "--no-random-sleep-on-renew",
		"--cert-name", name}
	if enforce {
		argv = append(argv, "--force-renewal")
	}
	return d.startJob(ctx, "certbot", "Zertifikat erneuern: "+name, "certbot", assistPaths.Exec(argv...), "")
}

// portalRestart restarts the portal within a few seconds (the response
// reaches the browser beforehand).
func (d *Direct) portalRestart(ctx context.Context) bool {
	unit := "nasportal-neustart-" + time.Now().Format("20060102-150405")
	_, err := d.run(ctx, "", "systemd-run", "--on-active=3", "--unit="+unit, "--collect",
		"--description=nasportal: restart after settings change", "systemctl", "try-restart", assistPaths.PortalUnit)
	return err == nil
}

// AssistCertificateInstall checks certificate, chain and key and makes
// them the portal certificate. The old files go into a backup set;
// if the new pair cannot be loaded, it is rolled back.
func (d *Direct) AssistCertificateInstall(ctx context.Context, pemText, host, _ string) (assistants.Installed, error) {
	now := time.Now()
	p := assistants.CheckCertificate(pemText, "", host, nil, now)
	if !p.OK {
		var codes []string
		for _, pr := range p.Problems {
			if pr.Failure {
				codes = append(codes, pr.Code)
			}
		}
		return assistants.Installed{}, model.Errorf(model.KindInvalid, "certificate rejected: %s", strings.Join(codes, ", "))
	}
	cfg := d.currentConfig()
	certPath, keyPath := cfg.Server.TLSCert, cfg.Server.TLSKey
	newConfig := certPath == ""
	if newConfig {
		if d.ConfigPath == "" {
			return assistants.Installed{}, model.Errorf(model.KindUnavailable, "the portal uses a self-signed certificate and the configuration file is unknown")
		}
		certPath, keyPath = filepath.Join(assistPaths.TLSDir, "fullchain.pem"), filepath.Join(assistPaths.TLSDir, "privkey.pem")
	}
	gid := -1
	if g := d.cfg.Helper.AllowedGroup; g != "" {
		grp, err := user.LookupGroup(g)
		if err != nil {
			return assistants.Installed{}, model.Errorf(model.KindInternal, "group %q: %v", g, err)
		}
		gid, _ = strconv.Atoi(grp.Gid)
	}
	bs, err := fsx.NewBackupSet(d.cfg.Admin.BackupDir, now)
	if err != nil {
		return assistants.Installed{}, err
	}
	existed := map[string]bool{}
	for _, f := range []string{certPath, keyPath} {
		saved, err := bs.Save(f)
		if err != nil {
			return assistants.Installed{}, err
		}
		existed[f] = saved != ""
	}
	restore := func() {
		for _, f := range []string{certPath, keyPath} {
			if existed[f] {
				_ = bs.Restore(f)
			} else {
				_ = os.Remove(f)
			}
		}
	}
	if err := os.MkdirAll(filepath.Dir(certPath), 0o750); err != nil {
		return assistants.Installed{}, err
	}
	write := func(path string, data []byte, mode os.FileMode) error {
		if err := fsx.WriteFileAtomic(path, data, mode); err != nil {
			return err
		}
		if err := os.Chmod(path, mode); err != nil {
			return err
		}
		if gid >= 0 && os.Geteuid() == 0 {
			return os.Chown(path, 0, gid)
		}
		return nil
	}
	if err := write(keyPath, p.KeyPEM, 0o640); err != nil {
		restore()
		return assistants.Installed{}, err
	}
	if err := write(certPath, p.CertPEM, 0o644); err != nil {
		restore()
		return assistants.Installed{}, err
	}
	if _, _, err := tlsutil.Load(certPath, keyPath); err != nil {
		restore()
		return assistants.Installed{}, model.Errorf(model.KindInternal, "new certificate does not load, previous one restored: %v", err)
	}
	res := assistants.Installed{File: certPath, Key: keyPath, Backup: bs.Dir}
	if newConfig {
		if _, err := d.configChange(ctx, bs, [][3]string{
			{"server", "tls_cert", assistants.TOMLString(certPath)},
			{"server", "tls_key", assistants.TOMLString(keyPath)},
		}, func(c config.Config) bool { return c.Server.TLSCert == certPath && c.Server.TLSKey == keyPath }); err != nil {
			restore()
			return assistants.Installed{}, err
		}
	}
	le := assistants.LiesLetsEncrypt(assistPaths.Places, now)
	res.LEDeployed = le.HookDeployed(certPath)
	res.Restart = d.portalRestart(ctx)
	return res, nil
}

// configChange changes lines of the portal configuration: check beforehand
// (config.Parse and check), back up, write, verify with config.Load,
// roll back on error. bs nil = own backup set.
func (d *Direct) configChange(_ context.Context, bs *fsx.BackupSet, edits [][3]string, check func(config.Config) bool) (assistants.Changed, error) {
	path := d.ConfigPath
	if path == "" {
		return assistants.Changed{}, model.Errorf(model.KindUnavailable, "the configuration file of the portal is unknown")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return assistants.Changed{}, err
	}
	text := string(data)
	for _, e := range edits {
		if text, err = assistants.SetTOMLValue(text, e[0], e[1], e[2]); err != nil {
			return assistants.Changed{}, model.Errorf(model.KindConflict, "%v", err)
		}
	}
	if text == string(data) {
		return assistants.Changed{File: path}, nil
	}
	parsed, err := config.Parse([]byte(text))
	if err != nil {
		return assistants.Changed{}, model.Errorf(model.KindInvalid, "changed configuration is invalid: %v", err)
	}
	if !check(parsed) {
		return assistants.Changed{}, model.Errorf(model.KindInternal, "changed configuration differs from the request")
	}
	if bs == nil {
		if bs, err = fsx.NewBackupSet(d.cfg.Admin.BackupDir, time.Now()); err != nil {
			return assistants.Changed{}, err
		}
	}
	if _, err := bs.Save(path); err != nil {
		return assistants.Changed{}, err
	}
	if err := fsx.WriteFileAtomic(path, []byte(text), 0o640); err != nil {
		return assistants.Changed{}, err
	}
	if c, err := config.Load(path); err != nil || !check(c) {
		_ = bs.Restore(path)
		if err == nil {
			err = model.Errorf(model.KindInternal, "written configuration differs from the request")
		}
		return assistants.Changed{}, model.Errorf(model.KindInternal, "configuration check failed, previous file restored: %v", err)
	}
	return assistants.Changed{File: path, Backup: bs.Dir}, nil
}

// AssistCertificatesWatch adds files to the certificate check of
// nasmelder. Only files from the own overview are allowed.
func (d *Direct) AssistCertificatesWatch(ctx context.Context, files []string) error {
	if len(files) == 0 || len(files) > 64 {
		return model.Errorf(model.KindInvalid, "choose between 1 and 64 files")
	}
	u, _ := d.AssistCertificates(ctx)
	known := map[string]bool{}
	for _, z := range u.Certificates {
		if z.Present {
			known[z.File] = true
		}
	}
	for _, f := range files {
		if !known[filepath.Clean(f)] {
			return model.Errorf(model.KindInvalid, "%q is not one of the certificates of this device", f)
		}
	}
	return d.melderMgr().WatchCerts(ctx, files)
}

// AssistPartner: tunnels and backup jobs (wg show needs root).
func (d *Direct) AssistPartner(ctx context.Context) (assistants.Partner, error) {
	return assistants.LiesPartner(ctx, d.run, assistPaths.KopiaSpur, time.Now()), nil
}

// AssistUISet changes [ui] title (device name) or [ui] language and
// restarts the portal.
func (d *Direct) AssistUISet(ctx context.Context, key, value string) (assistants.Changed, error) {
	var check func(config.Config) bool
	switch key {
	case "title":
		if !assistants.ValidTitle(value) {
			return assistants.Changed{}, model.Errorf(model.KindInvalid, "device name: 1–40 characters, no control characters, no leading or trailing spaces")
		}
		check = func(c config.Config) bool { return c.UI.Title == value }
	case "language":
		if value != "de" && value != "en" {
			return assistants.Changed{}, model.Errorf(model.KindInvalid, "language must be de or en")
		}
		check = func(c config.Config) bool { return c.UI.Language == value }
	default:
		return assistants.Changed{}, model.Errorf(model.KindInvalid, "only title and language can be changed here")
	}
	g, err := d.configChange(ctx, nil, [][3]string{{"ui", key, assistants.TOMLString(value)}}, check)
	if err == nil && g.Backup != "" {
		g.Restart = d.portalRestart(ctx)
	}
	return g, err
}

// AssistTimezone sets the time zone via timedatectl.
func (d *Direct) AssistTimezone(ctx context.Context, zone string) error {
	if !assistants.ValidZone(assistPaths.Zoneinfo, zone) {
		return model.Errorf(model.KindInvalid, "unknown time zone %q", zone)
	}
	if out, err := d.run(ctx, "", "timedatectl", "set-timezone", zone); err != nil {
		return model.Errorf(model.KindInternal, "timedatectl: %s", out)
	}
	out, err := d.run(ctx, "", "timedatectl", "show", "-p", "Timezone", "--value")
	if err != nil || strings.TrimSpace(out) != zone {
		return model.Errorf(model.KindInternal, "time zone is %q after the change", strings.TrimSpace(out))
	}
	return nil
}

// AssistRestartTime writes the maintenance window to the own apt file
// and verifies with apt-config that it takes effect (no later file overrides it).
func (d *Direct) AssistRestartTime(ctx context.Context, hhmm string) error {
	if !assistants.ValidAt(hhmm) {
		return model.Errorf(model.KindInvalid, "time must be HH:MM (00:00–23:59)")
	}
	file := assistPaths.Restart
	alt, err := os.ReadFile(file)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	bs, err := fsx.NewBackupSet(d.cfg.Admin.BackupDir, time.Now())
	if err != nil {
		return err
	}
	saved, err := bs.Save(file)
	if err != nil {
		return err
	}
	restore := func() {
		if saved != "" {
			_ = bs.Restore(file)
		} else {
			_ = os.Remove(file)
		}
	}
	if err := fsx.WriteFileAtomic(file, []byte(assistants.RestartText(string(alt), hhmm)), 0o644); err != nil {
		return err
	}
	n := assistants.LiesRestart(assistPaths.AptConf, assistPaths.AptConfDir, file)
	if n.At != hhmm {
		restore()
		return model.Errorf(model.KindConflict, "%s sets a different time (%s) and wins – change it there", n.Source, n.At)
	}
	out, err := d.run(ctx, "", "apt-config", "dump", "Unattended-Upgrade")
	if err != nil || !strings.Contains(out, `Unattended-Upgrade::Automatic-Reboot-Time "`+hhmm+`";`) {
		restore()
		if err == nil {
			err = model.Errorf(model.KindInternal, "apt-config does not report the new time")
		}
		return model.Errorf(model.KindInternal, "apt-config check failed, previous file restored: %v", err)
	}
	return nil
}
