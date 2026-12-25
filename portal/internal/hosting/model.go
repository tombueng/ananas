// Package hosting is the "Websites" app (docs/admin/hosting.md): one small
// container per site from fixed templates (static, PHP, Python, Node, Java), its
// own Docker network, a vhost in the gateway, rolling updates inside a
// maintenance window and the rights of the tenant model.
//
// Everything is off unless [hosting] enabled = true. The Service runs in the
// root helper and checks the rights of the acting account itself, so a tenant
// user only reaches sites of the own tenant even if the web process is tricked.
package hosting

import (
	"fmt"
	"net/netip"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"nasportal/internal/model"
)

// System is the tenant name of sites that belong to the device level.
const System = "system"

// Site states.
const (
	StateCreating = "creating"
	StateRunning  = "running"
	StateStopped  = "stopped"
	StateUpdating = "updating"
	StateFailed   = "failed"
	StateDeleting = "deleting"
)

// Limits of one site; zero values are replaced by the defaults.
type Limits struct {
	RAMMB  int     `json:"ram_mb"`
	CPUs   float64 `json:"cpus"`
	DiskMB int     `json:"disk_mb"`
}

// DefaultLimits is what a new site gets.
var DefaultLimits = Limits{RAMMB: 256, CPUs: 0.5, DiskMB: 1024}

// UpdateInfo is the update state of a site.
type UpdateInfo struct {
	// LastCheck is when the last (automatic or manual) update run started, RFC 3339.
	LastCheck string `json:"last_check,omitempty"`
	// LastUpdate is when new images were last put into use.
	LastUpdate string `json:"last_update,omitempty"`
	// Result of the last run: ok (updated), current (nothing new), failed.
	Result string `json:"result,omitempty"`
	Error  string `json:"error,omitempty"`
	// Images are the image IDs in use (per service).
	Images map[string]string `json:"images,omitempty"`
}

// GatewayInfo says whether the domains are served by the gateway.
type GatewayInfo struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// Site is one website.
type Site struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Tenant  string `json:"tenant"` // tenant ID or "system"
	Owner   string `json:"owner"`  // Linux account the container runs as
	Runtime string `json:"runtime"`
	Version string `json:"version"`
	// Entry: Python "module:app", Node start command, Java jar or war name; empty = default.
	Entry   string            `json:"entry,omitempty"`
	Domains []string          `json:"domains"`
	Env     map[string]string `json:"env"`
	Limits  Limits            `json:"limits"`
	// Public: the domains answer from the internet (otherwise the home network only).
	Public bool   `json:"public"`
	State  string `json:"state"`
	// Error is the reason of state failed (or the last failed action).
	Error   string `json:"error,omitempty"`
	Created string `json:"created"`
	// Slot is the active compose project (a or b); Port the host port of its web container.
	Slot string `json:"slot"`
	Port int    `json:"port"`
	// UpdateWindow is "HH:MM-HH:MM"; empty = the default of the device.
	UpdateWindow string      `json:"update_window,omitempty"`
	Update       UpdateInfo  `json:"update"`
	Gateway      GatewayInfo `json:"gateway"`
	// Template the files were seeded from.
	Template string `json:"template,omitempty"`
	// Cron are the scheduled commands that run inside the container of the site (cron.go).
	Cron []CronJob `json:"cron"`
	// Databases of the site in the shared database servers (db.go); SFTP accounts (sftp.go).
	// Neither holds a secret: passwords are in the secret store of the helper.
	Databases []Database    `json:"databases"`
	SFTP      []SFTPAccount `json:"sftp"`
}

// TotalRAMMB is what the site reserves: PHP runs a small web server next to php-fpm.
func (s Site) TotalRAMMB() int {
	if s.Runtime == "php" {
		return s.Limits.RAMMB + phpWebRAMMB
	}
	return s.Limits.RAMMB
}

// TotalCPUPercent is the CPU share in percent of one core.
func (s Site) TotalCPUPercent() int {
	c := s.Limits.CPUs
	if s.Runtime == "php" {
		c += phpWebCPUs
	}
	return int(c*100 + 0.5)
}

const (
	phpWebRAMMB = 64
	phpWebCPUs  = 0.25
	// ContainerPort is the port every web container listens on.
	ContainerPort = 8080
)

// SlotOther returns the other slot.
func SlotOther(s string) string {
	if s == "a" {
		return "b"
	}
	return "a"
}

// Project is the compose project name of a slot.
func (s Site) Project(slot string) string { return "ws-" + s.ID + "-" + slot }

// Network is the Docker network of the site.
func (s Site) Network() string { return "ws-" + s.ID }

// DBNet is the private database network of the site: only the site's code container and the database
// server containers it uses are attached, so sites with a database cannot reach each other through it.
// The name has an underscore, which a site ID never has, so it cannot collide with another site's network.
func (s Site) DBNet() string { return "ws_" + s.ID + "_db" }

// Dir is the folder of the site (www, data, logs) below base.
func (s Site) Dir(sysBase, tenantBase string) string {
	if s.Tenant == System || s.Tenant == "" {
		return strings.TrimRight(sysBase, "/") + "/" + s.ID
	}
	return strings.TrimRight(tenantBase, "/") + "/" + s.Tenant + "/sites/" + s.ID
}

// GatewayID is the id of the site in the gateway.
func (s Site) GatewayID() string { return "ws-" + s.ID }

// ---------------- validation ----------------

var (
	idRe     = regexp.MustCompile(`^[a-z][a-z0-9-]{1,31}$`)
	labelRe  = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	tldRe    = regexp.MustCompile(`^[a-z]{2,24}$|^xn--[a-z0-9-]{2,59}$`)
	envKeyRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)
	windowRe = regexp.MustCompile(`^([01][0-9]|2[0-3]):([0-5][0-9])-([01][0-9]|2[0-3]):([0-5][0-9])$`)
	entryRe  = regexp.MustCompile(`^[A-Za-z0-9_./:@ =+,-]{0,120}$`)
	nameRe   = regexp.MustCompile(`^[^\x00-\x1f\x7f]{1,64}$`)
)

// MaxDomains per site, MaxEnv variables per site.
const (
	MaxDomains = 10
	MaxEnv     = 64
)

// reservedIDs cannot be site IDs (they would collide with gateway or docker names).
var reservedIDs = map[string]bool{"system": true, "portal": true, "nasportal": true, "default": true, "admin": true, "root": true,
	// "db" is the home network of the database servers (ws-db), "sftp" the SFTP container and network (ws-sftp);
	// the others are names of internal folders and helper containers (sites/, secrets, cron, SFTP build).
	"db": true, "sftp": true, "cron": true, "sftp-build": true, "sites": true, "secrets": true, "tmp": true}

// ValidID checks a site ID.
func ValidID(id string) error {
	if !idRe.MatchString(id) || strings.HasSuffix(id, "-") || strings.Contains(id, "--") {
		return model.Errorf(model.KindInvalid, "site ID must start with a lowercase letter and contain only a-z, 0-9 and - (2 to 32 characters, no -- and no trailing -)")
	}
	if reservedIDs[id] {
		return model.Errorf(model.KindInvalid, "site ID %q is reserved", id)
	}
	return nil
}

// ValidName checks the display name.
func ValidName(n string) error {
	if !nameRe.MatchString(strings.TrimSpace(n)) {
		return model.Errorf(model.KindInvalid, "name must have 1 to 64 characters without control characters")
	}
	return nil
}

// NormalizeDomain lowercases and checks one host name: at least two labels, ASCII
// (internationalised names as punycode), no wildcard, no IP address, no port.
func NormalizeDomain(d string) (string, error) {
	d = strings.ToLower(strings.TrimSpace(d))
	bad := func(why string) (string, error) {
		return "", model.Errorf(model.KindInvalid, "invalid domain %q: %s", d, why)
	}
	if d == "" {
		return bad("empty")
	}
	if len(d) > 253 {
		return bad("longer than 253 characters")
	}
	if _, err := netip.ParseAddr(strings.Trim(d, "[]")); err == nil {
		return bad("an IP address is not a domain")
	}
	if strings.ContainsAny(d, " /:*_@?#%\\") {
		return bad("only letters, digits, - and . are allowed")
	}
	labels := strings.Split(d, ".")
	if len(labels) < 2 {
		return bad("needs at least two parts, like example.org")
	}
	for _, l := range labels {
		if !labelRe.MatchString(l) {
			return bad("each part must have 1 to 63 letters, digits or -, not starting or ending with -")
		}
	}
	if !tldRe.MatchString(labels[len(labels)-1]) {
		return bad("the last part must be letters only (like org or de)")
	}
	return d, nil
}

// NormalizeDomains checks a list, removes duplicates and keeps the order.
func NormalizeDomains(in []string) ([]string, error) {
	out := []string{}
	seen := map[string]bool{}
	for _, d := range in {
		n, err := NormalizeDomain(d)
		if err != nil {
			return nil, err
		}
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	if len(out) > MaxDomains {
		return nil, model.Errorf(model.KindInvalid, "at most %d domains per site", MaxDomains)
	}
	return out, nil
}

// reservedEnv are names the templates set themselves or that change how a program loads code.
var reservedEnv = map[string]bool{"PATH": true, "HOME": true, "USER": true, "PORT": true, "TMPDIR": true, "PWD": true,
	"SHELL": true, "HOSTNAME": true, "LD_PRELOAD": true, "LD_LIBRARY_PATH": true, "JAVA_TOOL_OPTIONS": true,
	"JDK_JAVA_OPTIONS": true, "NODE_OPTIONS": true, "PYTHONPATH": true, "PYTHONHOME": true, "PHPRC": true,
	"PHP_INI_SCAN_DIR": true, "NODE_PATH": true}

// ValidEnv checks environment variables.
func ValidEnv(env map[string]string) error {
	if len(env) > MaxEnv {
		return model.Errorf(model.KindInvalid, "at most %d environment variables", MaxEnv)
	}
	for k, v := range env {
		if !envKeyRe.MatchString(k) {
			return model.Errorf(model.KindInvalid, "invalid variable name %q (letters, digits and _, not starting with a digit)", k)
		}
		if reservedEnv[strings.ToUpper(k)] || strings.HasPrefix(strings.ToUpper(k), "HOSTING_") || strings.HasPrefix(strings.ToUpper(k), "LD_") {
			return model.Errorf(model.KindInvalid, "variable %s is set by the template and cannot be changed", k)
		}
		if len(v) > 4096 || strings.ContainsAny(v, "\x00\r\n") {
			return model.Errorf(model.KindInvalid, "value of %s is too long (4096) or contains a line break", k)
		}
	}
	return nil
}

// Validate fills defaults and checks the limits.
func (l *Limits) Validate() error {
	if l.RAMMB == 0 {
		l.RAMMB = DefaultLimits.RAMMB
	}
	if l.CPUs == 0 {
		l.CPUs = DefaultLimits.CPUs
	}
	if l.DiskMB == 0 {
		l.DiskMB = DefaultLimits.DiskMB
	}
	if l.RAMMB < 32 || l.RAMMB > 65536 {
		return model.Errorf(model.KindInvalid, "ram_mb must be between 32 and 65536")
	}
	if l.CPUs < 0.1 || l.CPUs > 16 {
		return model.Errorf(model.KindInvalid, "cpus must be between 0.1 and 16")
	}
	l.CPUs = float64(int(l.CPUs*100+0.5)) / 100
	if l.DiskMB < 16 || l.DiskMB > 100_000_000 {
		return model.Errorf(model.KindInvalid, "disk_mb must be between 16 and 100000000")
	}
	return nil
}

// ValidEntry checks the free "entry" setting (module, command or file name).
func ValidEntry(rt, e string) error {
	if e == "" {
		return nil
	}
	if !entryRe.MatchString(e) || strings.HasPrefix(e, "-") {
		return model.Errorf(model.KindInvalid, "invalid entry %q", e)
	}
	switch rt {
	case "python":
		if !regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.]*:[A-Za-z_][A-Za-z0-9_]*$`).MatchString(e) {
			return model.Errorf(model.KindInvalid, "Python entry must look like module:app")
		}
	case "java":
		if !regexp.MustCompile(`^[A-Za-z0-9_.-]+\.(jar|war)$`).MatchString(e) {
			return model.Errorf(model.KindInvalid, "Java entry must be the name of a .jar or .war file")
		}
	case "node":
		// a script file or an npm script: "server.js", "npm run start"
		if !regexp.MustCompile(`^(npm (run )?[A-Za-z0-9:_-]{1,40}|[A-Za-z0-9_./-]+\.(c|m)?js)$`).MatchString(e) {
			return model.Errorf(model.KindInvalid, "Node entry must be a script (server.js) or an npm script (npm run start)")
		}
	default:
		return model.Errorf(model.KindInvalid, "the %s runtime has no entry setting", rt)
	}
	return nil
}

// Window is a daily maintenance window in minutes since midnight; it may wrap over midnight.
type Window struct{ From, To int }

// ParseWindow parses "HH:MM-HH:MM". The window must be at least 30 minutes
// and shorter than 24 hours: it can be moved, not switched off.
func ParseWindow(s string) (Window, error) {
	m := windowRe.FindStringSubmatch(s)
	if m == nil {
		return Window{}, model.Errorf(model.KindInvalid, "update window must look like 03:00-05:00")
	}
	n := func(x string) int { v, _ := strconv.Atoi(x); return v }
	w := Window{From: n(m[1])*60 + n(m[2]), To: n(m[3])*60 + n(m[4])}
	if w.From == w.To || w.Length() < 30 {
		return Window{}, model.Errorf(model.KindInvalid, "the update window must be at least 30 minutes long (it can be moved but not switched off)")
	}
	return w, nil
}

// Length of the window in minutes.
func (w Window) Length() int {
	d := w.To - w.From
	if d <= 0 {
		d += 24 * 60
	}
	return d
}

// Contains reports whether t (local time) is inside the window.
func (w Window) Contains(t time.Time) bool {
	m := t.Hour()*60 + t.Minute()
	off := m - w.From
	if off < 0 {
		off += 24 * 60
	}
	return off < w.Length()
}

func (w Window) String() string {
	return fmt.Sprintf("%02d:%02d-%02d:%02d", w.From/60, w.From%60, w.To/60, w.To%60)
}

// ---------------- helpers ----------------

func sortedKeys(m map[string]string) []string {
	k := make([]string, 0, len(m))
	for x := range m {
		k = append(k, x)
	}
	sort.Strings(k)
	return k
}

func nowRFC(t time.Time) string { return t.UTC().Format(time.RFC3339) }
