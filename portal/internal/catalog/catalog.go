// Package catalog installs apps from the catalogue: every template is a
// folder with meta.toml and compose.yaml. An installed app lives in
// <apps_dir>/<id>/ with compose.yaml, .env (generated secrets, mode 0600),
// its data folders and the marker file. Only folders with
// that marker are ever touched again (reinstall, removal, deletion).
package catalog

import (
	"bytes"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"nasportal/internal/appprogress"
	"nasportal/internal/model"
)

// MarkerFile marks folders created by the catalogue.
const MarkerFile = ".nasportal-catalog.json"

// OldMarkerFile is the legacy marker name; older ananas-appupdate versions read
// it, so the marker is written under both names.
const OldMarkerFile = ".nasportal-katalog.json"

// EnvDef describes one setting in .env.
type EnvDef struct {
	Name        string `toml:"name"`
	Description string `toml:"description"`
	Generate    string `toml:"generate"` // see Generators
	Default     string `toml:"default"`
	Show        bool   `toml:"show"` // print the value in the install log (initial passwords)
}

// Meta is meta.toml.
type Meta struct {
	ID            string `toml:"id"`
	Name          string `toml:"name"`
	Description   string `toml:"description"`
	DescriptionEN string `toml:"description_en"`
	// LongDescription(EN): free text for the detail view (paragraphs separated by blank lines)
	LongDescription   string `toml:"long_description"`
	LongDescriptionEN string `toml:"long_description_en"`
	Category          string `toml:"category"`
	// Synology names the product(s) this app replaces, e.g. "Cloud Sync" or
	// "Hyper Backup, Cloud Sync" (shown as a label and found by the catalogue search).
	Synology  string   `toml:"synology"`
	Image     string   `toml:"image"`
	License   string   `toml:"license"`
	Homepage  string   `toml:"homepage"`
	WebPort   int      `toml:"web_port"`
	WebPath   string   `toml:"web_path"`
	WebScheme string   `toml:"web_scheme"`
	MemoryMB  int      `toml:"memory_mb"`
	Ports     []string `toml:"ports"`   // "8096/tcp", "53/udp@DNS_BIND"
	Folders   []string `toml:"folders"` // created below the app folder
	Owner     string   `toml:"owner"`   // "uid:gid" of the data folders; "" = root
	Notice    string   `toml:"notice"`
	NoticeEN  string   `toml:"notice_en"`
	NeedsAck  bool     `toml:"needs_ack"`
	Env       []EnvDef `toml:"env"`
	// Arch lists the CPU architectures the image is published for: "amd64",
	// "arm64", "armv7". Empty = unknown (offered everywhere).
	Arch []string `toml:"arch"`
	// Backup tells the backup how to take a consistent copy of the app data.
	Backup Backup `toml:"backup"`
	// Anpassung is the optional customisation of the app to this NAS (single
	// sign-on with the portal, time zone, language, telemetry); see anpassung.go.
	Customization Customization `toml:"customization"`
	// Progress optionally names read-only database queries whose results the
	// portal shows as progress bars while the app runs (package appprogress).
	Progress *appprogress.Spec `toml:"progress"`
	// Service is set for apps without a web interface (game servers): the
	// catalogue shows the ports instead of a web link and never puts the app
	// behind the gateway. Such a template has no web_port and no web_scheme.
	Service *Service `toml:"service"`
	// TenantOK: the app may be offered to tenants (tenant.go). Validate refuses it on a template that
	// needs privileges, host paths, the Docker socket or more than the web port.
	TenantOK bool `toml:"tenant_ok"`
}

// Service is the optional [service] table: a network service that is not HTTP.
//
//	[service]
//	kind = "game"
//	[[service.ports]]
//	proto = "tcp"
//	port = 25565
//	hint = "Java-Edition"
//	hint_en = "Java Edition"
type Service struct {
	Kind  string        `toml:"kind"`
	Ports []ServicePort `toml:"ports"`
}

// ServicePort is one port players connect to. It must also be listed in ports.
type ServicePort struct {
	Proto  string `toml:"proto"`
	Port   int    `toml:"port"`
	Hint   string `toml:"hint"`
	HintEN string `toml:"hint_en"`
}

// ServiceKinds are the values of service.kind.
var ServiceKinds = []string{"game", "service"}

func (s *Service) errors(m Meta) []string {
	var errs []string
	ok := false
	for _, k := range ServiceKinds {
		ok = ok || s.Kind == k
	}
	if !ok {
		errs = append(errs, fmt.Sprintf("service.kind %q must be one of %s", s.Kind, strings.Join(ServiceKinds, ", ")))
	}
	if len(s.Ports) == 0 {
		errs = append(errs, "service.ports must not be empty")
	}
	if m.WebPort != 0 || m.WebScheme != "" || m.WebPath != "" {
		errs = append(errs, "an app with [service] has no web_port, web_scheme or web_path")
	}
	listed := map[string]bool{}
	for _, p := range m.PortList() {
		listed[p.String()] = true
	}
	seen := map[string]bool{}
	for _, p := range s.Ports {
		key := fmt.Sprintf("%d/%s", p.Port, p.Proto)
		switch {
		case p.Proto != "tcp" && p.Proto != "udp":
			errs = append(errs, fmt.Sprintf("service port %d: proto %q must be tcp or udp", p.Port, p.Proto))
		case p.Port < 1 || p.Port > 65535:
			errs = append(errs, fmt.Sprintf("service port %d out of range", p.Port))
		case seen[key]:
			errs = append(errs, fmt.Sprintf("service port %s twice", key))
		case !listed[key]:
			errs = append(errs, fmt.Sprintf("service port %s is not among ports", key))
		}
		seen[key] = true
		if strings.ContainsAny(p.Hint+p.HintEN, "\n\r") || len(p.Hint) > 200 || len(p.HintEN) > 200 {
			errs = append(errs, fmt.Sprintf("service port %s: hint must be one line of at most 200 characters", key))
		}
	}
	return errs
}

// Template is one catalogue entry.
type Template struct {
	Meta    Meta
	Compose []byte
}

// Port is a host port of an app; BindEnv names the .env variable holding
// the host address it binds to ("" = all addresses).
type Port struct {
	Number  int
	Proto   string
	BindEnv string
}

func (p Port) String() string { return fmt.Sprintf("%d/%s", p.Number, p.Proto) }

var (
	idRe     = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
	envRe    = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)
	portRe   = regexp.MustCompile(`^([0-9]{1,5})/(tcp|udp)(?:@([A-Z][A-Z0-9_]*))?$`)
	ownerRe  = regexp.MustCompile(`^[0-9]{1,10}:[0-9]{1,10}$`)
	imageRe  = regexp.MustCompile(`^[a-z0-9][a-z0-9./_-]*:[A-Za-z0-9._-]+$`)
	folderRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
)

// ValidID reports whether id can name an app.
func ValidID(id string) bool { return idRe.MatchString(id) }

// ParsePort parses "8096/tcp" or "53/udp@DNS_BIND".
func ParsePort(s string) (Port, error) {
	m := portRe.FindStringSubmatch(s)
	if m == nil {
		return Port{}, fmt.Errorf("port %q: expected <number>/tcp|udp[@VAR]", s)
	}
	n, _ := strconv.Atoi(m[1])
	if n < 1 || n > 65535 {
		return Port{}, fmt.Errorf("port %q out of range", s)
	}
	return Port{Number: n, Proto: m[2], BindEnv: m[3]}, nil
}

// Ports returns the parsed ports of a template.
func (m Meta) PortList() []Port {
	var out []Port
	for _, s := range m.Ports {
		if p, err := ParsePort(s); err == nil {
			out = append(out, p)
		}
	}
	return out
}

// Validate checks a template for consistency.
func (t Template) Validate(dir string) error {
	m := t.Meta
	var errs []string
	bad := func(f string, a ...any) { errs = append(errs, fmt.Sprintf(f, a...)) }
	if !idRe.MatchString(m.ID) || m.ID != dir {
		bad("id %q must match the folder name %q", m.ID, dir)
	}
	if m.Name == "" || m.Description == "" {
		bad("name and description are required")
	}
	if !imageRe.MatchString(m.Image) || strings.HasSuffix(m.Image, ":latest") {
		bad("image %q must have a fixed version tag", m.Image)
	}
	if !bytes.Contains(t.Compose, []byte("image: "+m.Image+"\n")) {
		bad("compose.yaml does not use image %s", m.Image)
	}
	if m.Service == nil && m.WebScheme != "http" && m.WebScheme != "https" {
		bad("web_scheme must be http or https")
	}
	if m.Service != nil {
		for _, e := range m.Service.errors(m) {
			bad("%s", e)
		}
		if m.Customization.Adapter != "" {
			bad("an app with [service] cannot have a customization adapter")
		}
	}
	webOK := false
	vars := map[string]bool{}
	for _, e := range m.Env {
		if !envRe.MatchString(e.Name) || vars[e.Name] {
			bad("env %q: invalid or duplicate name", e.Name)
		}
		vars[e.Name] = true
		if e.Generate != "" {
			if err := checkGenerator(e.Generate); err != nil {
				bad("env %s: %v", e.Name, err)
			}
		} else if strings.ContainsAny(e.Default, "\n\r'") {
			bad("env %s: default contains forbidden characters", e.Name)
		}
	}
	if len(m.Ports) == 0 {
		bad("ports must not be empty")
	}
	for _, s := range m.Ports {
		p, err := ParsePort(s)
		if err != nil {
			bad("%v", err)
			continue
		}
		if p.Number == m.WebPort && p.Proto == "tcp" {
			webOK = true
		}
		if p.BindEnv != "" && !vars[p.BindEnv] {
			bad("port %s binds to undefined variable %s", s, p.BindEnv)
		}
		viaGateway := p.Number == m.WebPort && bytes.Contains(t.Compose, []byte(`"${WEB_BIND}${WEB_PORT}:`))
		if !viaGateway && !bytes.Contains(t.Compose, []byte(fmt.Sprintf(`:%d:`, p.Number))) && !bytes.Contains(t.Compose, []byte(fmt.Sprintf(`"%d:`, p.Number))) {
			bad("port %s is not published in compose.yaml", s)
		}
	}
	if !webOK && m.Service == nil {
		bad("web_port %d is not among the tcp ports", m.WebPort)
	}
	for _, f := range m.Folders {
		if !folderRe.MatchString(f) || f == "." || f == ".." {
			bad("folder %q must be a simple name", f)
		}
	}
	if m.Owner != "" && !ownerRe.MatchString(m.Owner) {
		bad("owner %q must be uid:gid", m.Owner)
	}
	// every ${VAR} in compose.yaml must be defined in meta.toml
	for _, mm := range regexp.MustCompile(`\$\{([A-Za-z0-9_]+)\}`).FindAllSubmatch(t.Compose, -1) {
		if !vars[string(mm[1])] {
			bad("compose.yaml uses ${%s}, which meta.toml does not define", mm[1])
		}
	}
	for _, e := range t.tenantErrors() {
		bad("%s", e)
	}
	for _, e := range m.archErrors() {
		bad("%s", e)
	}
	for _, e := range m.Backup.errors(t.Compose) {
		bad("%s", e)
	}
	for _, e := range t.customizationErrors() {
		bad("%s", e)
	}
	if m.Progress != nil {
		for _, e := range m.Progress.Errors() {
			bad("%s", e)
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("template %s: %s", dir, strings.Join(errs, "; "))
	}
	return nil
}

// Load reads all templates of a file system (one folder per app). Broken
// templates are skipped and reported.
func Load(fsys fs.FS) ([]Template, []error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, []error{err}
	}
	var out []Template
	var errs []error
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		metaB, err := fs.ReadFile(fsys, path.Join(e.Name(), "meta.toml"))
		if err != nil {
			continue // not a template folder
		}
		comp, err := fs.ReadFile(fsys, path.Join(e.Name(), "compose.yaml"))
		if err != nil {
			errs = append(errs, fmt.Errorf("template %s: compose.yaml missing", e.Name()))
			continue
		}
		m, err := decodeMeta(metaB)
		if err != nil {
			errs = append(errs, fmt.Errorf("template %s: meta.toml: %v", e.Name(), err))
			continue
		}
		t := Template{Meta: m, Compose: comp}
		t.Meta.addCustomizationEnv()
		if err := t.Validate(e.Name()); err != nil {
			errs = append(errs, err)
			continue
		}
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Meta.Name < out[j].Meta.Name })
	return out, errs
}

// App converts a template to the API form (without installation state).
func (t Template) App() model.CatalogApp {
	m := t.Meta
	a := model.CatalogApp{ID: m.ID, Name: m.Name, Description: m.Description, DescriptionEN: m.DescriptionEN,
		LongDescription: m.LongDescription, LongDescriptionEN: m.LongDescriptionEN,
		Category: m.Category, Synology: m.Synology, Image: m.Image, WebPort: m.WebPort, WebPath: m.WebPath, WebScheme: m.WebScheme,
		MemoryMB: m.MemoryMB, License: m.License, Homepage: m.Homepage, Notice: m.Notice, NoticeEN: m.NoticeEN,
		NeedsAck: m.NeedsAck, TenantOK: m.TenantOK, SSOSupport: m.Customization.SSO, NoSSO: m.Customization.NoSSO, NoSSOEN: m.Customization.NoSSOEN,
		NoticeSSO: m.Customization.NoticeSSO, NoticeSSOEN: m.Customization.NoticeSSOEN, Folders: append([]string{}, m.Folders...), Conflicts: []string{}, Ports: []string{}}
	if a.WebPath == "" && m.Service == nil {
		a.WebPath = "/"
	}
	a.Arch = append([]string{}, m.Arch...)
	if m.Service != nil {
		a.Service = &model.CatalogService{Kind: m.Service.Kind, Ports: []model.CatalogServicePort{}}
		for _, p := range m.Service.Ports {
			a.Service.Ports = append(a.Service.Ports, model.CatalogServicePort{Proto: p.Proto, Port: p.Port, Hint: p.Hint, HintEN: p.HintEN})
		}
		a.WebScheme, a.WebPath = "", ""
	}
	a.Backup = m.Backup.api()
	for _, p := range m.PortList() {
		a.Ports = append(a.Ports, p.String())
	}
	for _, e := range m.Env {
		a.Env = append(a.Env, model.CatalogEnv{Name: e.Name, Description: e.Description, Generated: e.Generate != "",
			Default: e.Default})
	}
	if a.Env == nil {
		a.Env = []model.CatalogEnv{}
	}
	return a
}
