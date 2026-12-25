package gateway

// Read-only import of existing nginx sites: the importer parses the enabled
// site files and proposes gateway services; it never changes a file. Taking a
// proposal over goes through the normal "create service" API, and Apply
// refuses a port that another nginx site still serves.

import (
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Directive is one nginx directive; Block is nil for a simple one.
type Directive struct {
	Name  string
	Args  []string
	Block []Directive
}

// ParseNginx reads nginx configuration text (comments, quotes, nested
// blocks). Variables and includes are kept as plain words.
func ParseNginx(src string) ([]Directive, error) {
	toks, err := tokenize(src)
	if err != nil {
		return nil, err
	}
	pos := 0
	var parse func(top bool) ([]Directive, error)
	parse = func(top bool) ([]Directive, error) {
		var out []Directive
		for pos < len(toks) {
			t := toks[pos]
			switch t {
			case "}":
				if top {
					return nil, fmt.Errorf("unexpected }")
				}
				pos++
				return out, nil
			case ";", "{":
				return nil, fmt.Errorf("unexpected %s", t)
			}
			d := Directive{Name: t}
			pos++
			for pos < len(toks) && toks[pos] != ";" && toks[pos] != "{" && toks[pos] != "}" {
				d.Args = append(d.Args, toks[pos])
				pos++
			}
			if pos >= len(toks) {
				return nil, fmt.Errorf("unexpected end after %s", d.Name)
			}
			switch toks[pos] {
			case ";":
				pos++
			case "{":
				pos++
				b, err := parse(false)
				if err != nil {
					return nil, err
				}
				d.Block = append([]Directive{}, b...)
				if d.Block == nil {
					d.Block = []Directive{}
				}
			default:
				return nil, fmt.Errorf("missing ; after %s", d.Name)
			}
			out = append(out, d)
		}
		if !top {
			return nil, fmt.Errorf("missing }")
		}
		return out, nil
	}
	return parse(true)
}

func tokenize(s string) ([]string, error) {
	var toks []string
	i := 0
	for i < len(s) {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c == '#':
			for i < len(s) && s[i] != '\n' {
				i++
			}
		case c == ';' || c == '{' || c == '}':
			toks = append(toks, string(c))
			i++
		case c == '"' || c == '\'':
			j := i + 1
			var b strings.Builder
			for j < len(s) && s[j] != c {
				if s[j] == '\\' && j+1 < len(s) {
					j++
				}
				b.WriteByte(s[j])
				j++
			}
			if j >= len(s) {
				return nil, fmt.Errorf("unterminated quote")
			}
			toks = append(toks, b.String())
			i = j + 1
		default:
			j := i
			for j < len(s) && !strings.ContainsRune(" \t\r\n;{}", rune(s[j])) {
				j++
			}
			toks = append(toks, s[i:j])
			i = j
		}
	}
	return toks, nil
}

// ImportCandidate is one existing nginx site and what it would become.
type ImportCandidate struct {
	File          string   `json:"file"`
	Listen        []int    `json:"listen"`       // ports of the server block
	SSL           bool     `json:"ssl"`          // the site speaks HTTPS today
	ServerNames   []string `json:"server_names"` // without "_"
	ProxyPass     string   `json:"proxy_pass"`   // as written
	Importable    bool     `json:"importable"`
	Service       Service  `json:"service"`                  // the proposal (nothing is stored)
	Conflict      string   `json:"conflict,omitempty"`       // who serves the port now
	SuggestedPort int      `json:"suggested_port,omitempty"` // a free port when there is a conflict
	Already       bool     `json:"already"`                  // a gateway service with this ID or target exists
	Notes         []string `json:"notes,omitempty"`
}

// ImportEnv is what the importer needs to know about the machine.
type ImportEnv struct {
	Dirs        []string           // enabled-site folders to read (sites-enabled, conf.d)
	Services    map[string]Service // stored gateway services
	KnownVMs    map[string]string  // IP -> VM name (libvirt), optional
	Host        string             // name for the proposal
	Certificate string             // "auto" or a path
}

var nonID = regexp.MustCompile(`[^a-z0-9]+`)

// maxBaseID leaves room for a counter suffix ("-12") below the 32 characters of an id.
const maxBaseID = 29

func idFrom(s string) string {
	s = nonID.ReplaceAllString(strings.ToLower(s), "-")
	s = strings.Trim(s, "-")
	if len(s) > 32 {
		s = strings.Trim(s[:32], "-")
	}
	return s
}

type site struct {
	file string
	srv  Directive
	up   map[string]string
}

// loadSites parses the site files of the folders (symlinks resolved, each
// real file once) and returns their server blocks.
func loadSites(dirs []string) []site {
	var sites []site
	seen := map[string]bool{}
	for _, dir := range dirs {
		ents, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, en := range ents {
			real, err := filepath.EvalSymlinks(filepath.Join(dir, en.Name()))
			if err != nil || seen[real] {
				continue
			}
			if st, err := os.Stat(real); err != nil || st.IsDir() || st.Size() > 1<<20 {
				continue
			}
			seen[real] = true
			b, err := os.ReadFile(real)
			if err != nil {
				continue
			}
			ds, err := ParseNginx(string(b))
			if err != nil {
				continue
			}
			up := upstreams(ds)
			walkServers(ds, func(s Directive) { sites = append(sites, site{en.Name(), s, up}) })
		}
	}
	return sites
}

// ImportScan reads the site files and proposes services. Own files
// (ananas-gw-*) are skipped. Nothing is written.
func ImportScan(e ImportEnv) ([]ImportCandidate, error) {
	taken := map[int]string{} // port -> file (all sites, ours included)
	sites := loadSites(e.Dirs)
	for _, s := range sites {
		for _, l := range listenPorts(s.srv) {
			if _, ok := taken[l.port]; !ok {
				taken[l.port] = s.file
			}
		}
	}
	for _, sv := range e.Services {
		if sv.Mode != "host" && sv.Port > 0 {
			taken[sv.Port] = FileName(sv.ID)
		}
	}
	var out []ImportCandidate
	usedID := map[string]bool{}
	for id := range e.Services {
		usedID[id] = true
	}
	for _, s := range sites {
		if strings.HasPrefix(s.file, "ananas-gw-") {
			continue
		}
		c := ImportCandidate{File: s.file, Listen: []int{}, ServerNames: []string{}}
		ssl := false
		for _, l := range listenPorts(s.srv) {
			c.Listen = append(c.Listen, l.port)
			ssl = ssl || l.ssl
		}
		c.SSL = ssl
		for _, d := range s.srv.Block {
			if d.Name == "server_name" {
				for _, n := range d.Args {
					if n != "_" && n != "" {
						c.ServerNames = append(c.ServerNames, n)
					}
				}
			}
		}
		pass, cert := findProxy(s.srv), ""
		for _, d := range s.srv.Block {
			if d.Name == "ssl_certificate" && len(d.Args) == 1 {
				cert = d.Args[0]
			}
		}
		c.ProxyPass = pass
		if len(c.Listen) == 0 {
			c.Notes = append(c.Notes, "no listen port found")
		}
		host, port, scheme, err := resolveProxy(pass, s.up)
		switch {
		case pass == "":
			c.Notes = append(c.Notes, "no proxy_pass: not a reverse proxy, nothing to take over")
		case err != nil:
			c.Notes = append(c.Notes, err.Error())
		default:
			c.Importable = len(c.Listen) > 0
		}
		base := ""
		if len(c.ServerNames) > 0 {
			base = idFrom(strings.SplitN(c.ServerNames[0], ".", 2)[0])
		}
		if base == "" {
			base = idFrom(strings.TrimSuffix(s.file, filepath.Ext(s.file)))
		}
		if base == "" {
			base = "site"
		}
		kind := "url"
		if a, perr := netip.ParseAddr(host); perr == nil {
			if vm, ok := e.KnownVMs[a.String()]; ok {
				kind, base = "vm", "vm-"+idFrom(vm)
				base = strings.Trim(base[:min(len(base), maxBaseID)], "-")
			}
		}
		id := base
		for n := 2; usedID[id] && !alreadyHas(e.Services, id, host, port); n++ {
			sfx := fmt.Sprintf("-%d", n)
			id = strings.Trim(base[:min(len(base), 32-len(sfx))], "-") + sfx
		}
		c.Service = Service{Kind: kind, ID: id, Name: titleOf(id),
			Scheme: scheme, Mode: "port", Host: e.Host, Certificate: "auto", Networks: DefaultNetworks(), Enabled: true}
		if c.Importable {
			c.Service.Target = net.JoinHostPort(host, strconv.Itoa(port))
			c.Service.Port = c.Listen[0]
			for _, p := range c.Listen {
				if p != 80 {
					c.Service.Port = p
					break
				}
			}
			if cert != "" && certRe.MatchString(cert) {
				c.Service.Certificate = cert
			} else if e.Certificate != "" {
				c.Service.Certificate = e.Certificate
			}
			c.Already = alreadyHas(e.Services, id, host, port)
			if c.Already {
				c.Notes = append(c.Notes, "already a gateway service")
			}
			if !c.SSL {
				c.Notes = append(c.Notes, "served as plain HTTP today; behind the gateway the same port speaks HTTPS (bookmarks and apps must change)")
			}
			if !c.Already {
				c.Conflict = fmt.Sprintf("port %d is served by %s; turn that site off first or choose another port", c.Service.Port, s.file)
				for p := c.Service.Port + 1; p < 65536 && p < c.Service.Port+200; p++ {
					if _, ok := taken[p]; !ok {
						c.SuggestedPort = p
						break
					}
				}
			}
			if !c.Already {
				usedID[id] = true
			}
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Importable != out[j].Importable {
			return out[i].Importable
		}
		return out[i].File < out[j].File
	})
	return out, nil
}

func alreadyHas(svcs map[string]Service, id, host string, port int) bool {
	if s, ok := svcs[id]; ok && s.Target == net.JoinHostPort(host, strconv.Itoa(port)) {
		return true
	}
	for _, s := range svcs {
		if s.Target == net.JoinHostPort(host, strconv.Itoa(port)) {
			return true
		}
	}
	return false
}

type listenInfo struct {
	port int
	ssl  bool
}

func listenPorts(srv Directive) []listenInfo {
	var out []listenInfo
	seen := map[int]bool{}
	for _, d := range srv.Block {
		if d.Name != "listen" || len(d.Args) == 0 {
			continue
		}
		a := d.Args[0]
		if strings.HasPrefix(a, "unix:") {
			continue
		}
		ps := a
		if i := strings.LastIndex(a, ":"); i >= 0 {
			ps = a[i+1:]
		}
		n, err := strconv.Atoi(ps)
		if err != nil {
			continue
		}
		ssl := false
		for _, x := range d.Args[1:] {
			if x == "ssl" {
				ssl = true
			}
		}
		if n == 443 {
			ssl = true
		}
		if !seen[n] {
			seen[n] = true
			out = append(out, listenInfo{n, ssl})
		}
	}
	return out
}

func walkServers(ds []Directive, f func(Directive)) {
	for _, d := range ds {
		if d.Name == "server" && d.Block != nil {
			f(d)
			continue
		}
		if d.Block != nil {
			walkServers(d.Block, f)
		}
	}
}

func upstreams(ds []Directive) map[string]string {
	out := map[string]string{}
	var walk func([]Directive)
	walk = func(ds []Directive) {
		for _, d := range ds {
			if d.Name == "upstream" && len(d.Args) == 1 {
				for _, x := range d.Block {
					if x.Name == "server" && len(x.Args) > 0 {
						if _, ok := out[d.Args[0]]; !ok {
							out[d.Args[0]] = x.Args[0]
						}
					}
				}
			} else if d.Block != nil {
				walk(d.Block)
			}
		}
	}
	walk(ds)
	return out
}

// findProxy returns the proxy_pass of "location /" (or the first one found).
func findProxy(srv Directive) string {
	first := ""
	var walk func(ds []Directive, root bool) string
	walk = func(ds []Directive, root bool) string {
		for _, d := range ds {
			switch {
			case d.Name == "proxy_pass" && len(d.Args) == 1:
				if root {
					return d.Args[0]
				}
				if first == "" {
					first = d.Args[0]
				}
			case d.Name == "location" && d.Block != nil:
				isRoot := len(d.Args) == 1 && d.Args[0] == "/"
				if r := walk(d.Block, isRoot); r != "" {
					return r
				}
			case d.Block != nil && d.Name != "server":
				if r := walk(d.Block, false); r != "" {
					return r
				}
			}
		}
		return ""
	}
	if r := walk(srv.Block, false); r != "" {
		return r
	}
	return first
}

// resolveProxy splits a proxy_pass value into host, port and scheme.
func resolveProxy(pass string, up map[string]string) (host string, port int, scheme string, err error) {
	if pass == "" {
		return "", 0, "", fmt.Errorf("no proxy_pass")
	}
	if strings.Contains(pass, "$") {
		return "", 0, "", fmt.Errorf("proxy_pass %q uses a variable", pass)
	}
	if strings.HasPrefix(pass, "unix:") || strings.Contains(pass, "unix:") {
		return "", 0, "", fmt.Errorf("proxy_pass to a unix socket is not supported")
	}
	u, perr := url.Parse(pass)
	if perr != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", 0, "", fmt.Errorf("proxy_pass %q not understood", pass)
	}
	hp := u.Host
	if m, ok := up[hp]; ok {
		hp = m
	}
	h, ps, serr := net.SplitHostPort(hp)
	if serr != nil {
		h = strings.Trim(hp, "[]")
		ps = map[string]string{"http": "80", "https": "443"}[u.Scheme]
	}
	port, _ = strconv.Atoi(ps)
	if !targetRe.MatchString(net.JoinHostPort(h, ps)) || port < 1 {
		return "", 0, "", fmt.Errorf("proxy_pass %q: target not usable", pass)
	}
	if p := strings.Trim(u.Path, "/"); p != "" {
		return "", 0, "", fmt.Errorf("proxy_pass %q has a path prefix, which the gateway does not rewrite", pass)
	}
	return h, port, u.Scheme, nil
}

// ForeignPortUsers lists the sites (not ours) that listen on a port.
func ForeignPortUsers(dirs []string, port int) []string {
	var out []string
	seen := map[string]bool{}
	for _, st := range loadSites(dirs) {
		if strings.HasPrefix(st.file, "ananas-gw-") || seen[st.file] {
			continue
		}
		for _, l := range listenPorts(st.srv) {
			if l.port == port {
				seen[st.file] = true
				out = append(out, st.file)
			}
		}
	}
	return out
}

func titleOf(id string) string {
	id = strings.TrimPrefix(id, "vm-")
	var w []string
	for _, p := range strings.Split(id, "-") {
		if p != "" {
			w = append(w, strings.ToUpper(p[:1])+p[1:])
		}
	}
	return strings.Join(w, " ")
}
