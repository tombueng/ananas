package priv

// Helper operations of the sign-in service page ("Anmeldedienst"): the apps
// (OpenID Connect clients) in [[oidc.clients]] of the configuration file.
//
//	oidc.clients.list    read the clients (never a secret)
//	oidc.client.create   add a client; a confidential one gets a new secret
//	oidc.client.update   change name, redirect URIs, public/confidential,
//	                     PKCE, allowed groups (claims and secret_file stay)
//	oidc.client.delete   remove a client and its secret file
//	oidc.client.secret   create a new secret
//
// The configuration is edited as text: only the client's [[oidc.clients]] block changes.
// The new text must pass config.Load, hold exactly the intended clients and leave every
// other setting unchanged before it atomically replaces the file; the old file and secret
// go into a backup set first. Secrets are written only below <config dir>/oidc as
// root:<helper.allowed_group> 0640, returned once to the caller, never audited.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/BurntSushi/toml"

	"nasportal/internal/auth"
	"nasportal/internal/config"
	"nasportal/internal/fsx"
	"nasportal/internal/model"
)

// OIDCClientSpec is what the admin page edits of a client.
type OIDCClientSpec struct {
	ID                     string   `json:"id"`
	Name                   string   `json:"name"`
	Public                 bool     `json:"public"`
	RequirePKCE            bool     `json:"require_pkce"`
	RedirectURIs           []string `json:"redirect_uris"`
	PostLogoutRedirectURIs []string `json:"post_logout_redirect_uris"`
	AllowedGroups          []string `json:"allowed_groups"`
	AllowedUsers           []string `json:"allowed_users"`
	// AllowedTenants: nil (key absent) keeps the stored list, [] clears it.
	AllowedTenants []string `json:"allowed_tenants"`
	MFA            string   `json:"mfa"`
	MFAOrigins     []string `json:"mfa_origins"`
}

// OIDCClientEntry is a configured client as the helper reports it: the
// configuration entry (secret_file is a path, not the secret) and whether
// the secret file is there.
type OIDCClientEntry struct {
	ID                     string                      `json:"id"`
	Name                   string                      `json:"name"`
	Public                 bool                        `json:"public"`
	RequirePKCE            bool                        `json:"require_pkce"`
	RedirectURIs           []string                    `json:"redirect_uris"`
	PostLogoutRedirectURIs []string                    `json:"post_logout_redirect_uris"`
	AllowedGroups          []string                    `json:"allowed_groups"`
	AllowedUsers           []string                    `json:"allowed_users"`
	AllowedTenants         []string                    `json:"allowed_tenants"`
	MFA                    string                      `json:"mfa"`
	MFAOrigins             []string                    `json:"mfa_origins"`
	SecretFile             string                      `json:"secret_file,omitempty"`
	Claims                 map[string]config.OIDCClaim `json:"claims,omitempty"`
	SecretOK               bool                        `json:"secret_ok"`
}

// Config returns the configuration entry.
func (e OIDCClientEntry) Config() config.OIDCClient {
	return config.OIDCClient{ID: e.ID, Name: e.Name, SecretFile: e.SecretFile, Public: e.Public,
		RedirectURIs: e.RedirectURIs, PostLogoutRedirectURIs: e.PostLogoutRedirectURIs,
		AllowedGroups: e.AllowedGroups, AllowedUsers: e.AllowedUsers, AllowedTenants: e.AllowedTenants, MFA: e.MFA, MFAOrigins: e.MFAOrigins, RequirePKCE: e.RequirePKCE, Claims: e.Claims}
}

// OIDCClientsState is the answer of every operation.
type OIDCClientsState struct {
	Issuer  string            `json:"issuer"`
	Clients []OIDCClientEntry `json:"clients"`
	// Secret is the new secret after create (confidential client), update
	// (public → confidential) and secret – shown once, stored nowhere else
	// than in the secret file.
	Secret string `json:"secret,omitempty"`
	// Problem: why the clients cannot be changed here (format of the file).
	Problem string `json:"problem,omitempty"`
}

// OIDCClientBackend are the privileged operations of the sign-in service page.
type OIDCClientBackend interface {
	OIDCClients(ctx context.Context) (OIDCClientsState, error)
	OIDCClientCreate(ctx context.Context, spec OIDCClientSpec) (OIDCClientsState, error)
	OIDCClientUpdate(ctx context.Context, spec OIDCClientSpec) (OIDCClientsState, error)
	OIDCClientDelete(ctx context.Context, id, confirm string) (OIDCClientsState, error)
	OIDCClientSecret(ctx context.Context, id string) (OIDCClientsState, error)
}

var (
	_ OIDCClientBackend = (*Direct)(nil)
	_ OIDCClientBackend = Client{}
)

func oidcBackend(b Backend) (OIDCClientBackend, error) {
	if ob, ok := b.(OIDCClientBackend); ok {
		return ob, nil
	}
	return nil, model.Errorf(model.KindUnavailable, "the helper cannot manage sign-in apps")
}

func init() {
	adminOps["oidc.clients.list"] = opDef{false, func(ctx context.Context, b Backend, a Args) (any, error) {
		ob, err := oidcBackend(b)
		if err != nil {
			return nil, err
		}
		return ob.OIDCClients(ctx)
	}}
	adminOps["oidc.client.create"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		ob, err := oidcBackend(b)
		if err != nil {
			return nil, err
		}
		if a.OIDCClient == nil {
			return nil, model.Errorf(model.KindInvalid, "missing client")
		}
		return ob.OIDCClientCreate(ctx, *a.OIDCClient)
	}}
	adminOps["oidc.client.update"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		ob, err := oidcBackend(b)
		if err != nil {
			return nil, err
		}
		if a.OIDCClient == nil {
			return nil, model.Errorf(model.KindInvalid, "missing client")
		}
		return ob.OIDCClientUpdate(ctx, *a.OIDCClient)
	}}
	adminOps["oidc.client.delete"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		ob, err := oidcBackend(b)
		if err != nil {
			return nil, err
		}
		return ob.OIDCClientDelete(ctx, a.ID, a.Confirm)
	}}
	adminOps["oidc.client.secret"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		ob, err := oidcBackend(b)
		if err != nil {
			return nil, err
		}
		return ob.OIDCClientSecret(ctx, a.ID)
	}}
}

// ---------------- client (web process) ----------------

func (c Client) OIDCClients(ctx context.Context) (OIDCClientsState, error) {
	return callT[OIDCClientsState](c, ctx, "oidc.clients.list", nil)
}
func (c Client) OIDCClientCreate(ctx context.Context, spec OIDCClientSpec) (OIDCClientsState, error) {
	return callT[OIDCClientsState](c, ctx, "oidc.client.create", Args{OIDCClient: &spec})
}
func (c Client) OIDCClientUpdate(ctx context.Context, spec OIDCClientSpec) (OIDCClientsState, error) {
	return callT[OIDCClientsState](c, ctx, "oidc.client.update", Args{OIDCClient: &spec})
}
func (c Client) OIDCClientDelete(ctx context.Context, id, confirm string) (OIDCClientsState, error) {
	return callT[OIDCClientsState](c, ctx, "oidc.client.delete", Args{ID: id, Confirm: confirm})
}
func (c Client) OIDCClientSecret(ctx context.Context, id string) (OIDCClientsState, error) {
	return callT[OIDCClientsState](c, ctx, "oidc.client.secret", Args{ID: id})
}

// ---------------- validation ----------------

// Limits of one client.
const (
	MaxOIDCRedirectURIs = 50
	MaxOIDCGroups       = 32
)

var oidcGroupRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]{0,31}$`)

// oidcTenantIDRe is the shape of a tenant ID (tenant.ValidID).
var oidcTenantIDRe = regexp.MustCompile(`^[a-z][a-z0-9-]{1,23}$`)

// OIDCClientProblem is one invalid input; Index is the position in a list
// field, -1 for the whole field.
type OIDCClientProblem struct {
	Field string `json:"field"`
	Index int    `json:"index"`
	Msg   string `json:"msg"`
}

// ValidOIDCClientID reports whether id is a client ID (also a safe file name:
// no "/", never "." or "..").
func ValidOIDCClientID(id string) bool { return oidcClientRe.MatchString(id) }

// NewOIDCClient turns a spec into a configuration entry, keeping what the
// page does not edit (claims, secret_file) from old. A public client always
// requires PKCE.
func NewOIDCClient(spec OIDCClientSpec, old *config.OIDCClient) config.OIDCClient {
	cl := config.OIDCClient{ID: spec.ID, Name: spec.Name, Public: spec.Public, RequirePKCE: spec.RequirePKCE || spec.Public,
		RedirectURIs: spec.RedirectURIs, PostLogoutRedirectURIs: spec.PostLogoutRedirectURIs, AllowedGroups: spec.AllowedGroups,
		AllowedUsers: spec.AllowedUsers, AllowedTenants: spec.AllowedTenants, MFA: spec.MFA, MFAOrigins: spec.MFAOrigins}
	if old != nil {
		cl.Claims = old.Claims
		if spec.AllowedTenants == nil {
			cl.AllowedTenants = old.AllowedTenants
		}
		if !spec.Public {
			cl.SecretFile = old.SecretFile
		}
	}
	return normClient(cl)
}

// CheckOIDCClient validates a client entry with the rules of the
// configuration (config.CheckRedirectURI, patterns, group names) and the
// limits of the page. Duplicate IDs are the caller's business.
func CheckOIDCClient(cl config.OIDCClient) []OIDCClientProblem {
	var out []OIDCClientProblem
	add := func(field string, i int, format string, a ...any) {
		out = append(out, OIDCClientProblem{Field: field, Index: i, Msg: fmt.Sprintf(format, a...)})
	}
	if !ValidOIDCClientID(cl.ID) {
		add("id", -1, "1–64 characters A–Z a–z 0–9 _ . - (starting with a letter or digit)")
	}
	if len(cl.Name) > 64 || strings.ContainsFunc(cl.Name, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		add("name", -1, "at most 64 characters, no control characters")
	}
	uris := func(field string, list []string, required bool) {
		if required && len(list) == 0 {
			add(field, -1, "at least one address is needed")
		}
		if len(list) > MaxOIDCRedirectURIs {
			add(field, -1, "at most %d addresses", MaxOIDCRedirectURIs)
		}
		seen := map[string]bool{}
		for i, u := range list {
			// with "*" this is config.ParseRedirectPattern
			if err := config.CheckRedirectURI(u); err != nil {
				add(field, i, "%v", err)
			}
			if seen[u] {
				add(field, i, "listed twice")
			}
			seen[u] = true
		}
	}
	uris("redirect_uris", cl.RedirectURIs, true)
	uris("post_logout_redirect_uris", cl.PostLogoutRedirectURIs, false)
	if len(cl.AllowedGroups) > MaxOIDCGroups {
		add("allowed_groups", -1, "at most %d groups", MaxOIDCGroups)
	}
	seen := map[string]bool{}
	for i, g := range cl.AllowedGroups {
		if !oidcGroupRe.MatchString(g) {
			add("allowed_groups", i, "%q is not a group name", g)
		} else if seen[g] {
			add("allowed_groups", i, "listed twice")
		}
		seen[g] = true
	}
	if len(cl.AllowedUsers) > MaxOIDCGroups*4 {
		add("allowed_users", -1, "at most %d users", MaxOIDCGroups*4)
	}
	seenU := map[string]bool{}
	for i, u := range cl.AllowedUsers {
		if !oidcGroupRe.MatchString(u) {
			add("allowed_users", i, "%q is not a login name", u)
		} else if seenU[u] {
			add("allowed_users", i, "listed twice")
		}
		seenU[u] = true
	}
	if len(cl.AllowedTenants) > MaxOIDCGroups {
		add("allowed_tenants", -1, "at most %d tenants", MaxOIDCGroups)
	}
	seenT := map[string]bool{}
	for i, t := range cl.AllowedTenants {
		if !oidcTenantIDRe.MatchString(t) {
			add("allowed_tenants", i, "%q is not a tenant ID", t)
		} else if seenT[t] {
			add("allowed_tenants", i, "listed twice")
		}
		seenT[t] = true
	}
	switch cl.MFA {
	case "", "never", "always":
	case "from_origins":
		if len(cl.MFAOrigins) == 0 {
			add("mfa_origins", -1, "choose at least one origin")
		}
	default:
		add("mfa", -1, "must be never, always or from_origins")
	}
	for i, o := range cl.MFAOrigins {
		if o != "lan" && o != "tunnel" && o != "internet" {
			add("mfa_origins", i, "%q is not lan, tunnel or internet", o)
		}
	}
	if len(out) > 0 {
		return out
	}
	// the complete rules of the configuration, for anything not covered above
	c := config.Defaults()
	c.OIDC.Clients = []config.OIDCClient{cl}
	if !cl.Public && cl.SecretFile == "" {
		c.OIDC.Clients[0].SecretFile = "/etc/nasportal/oidc/" + cl.ID + ".secret" // assigned on save
	}
	if err := c.Validate(); err != nil {
		for _, e := range splitErrs(err) {
			add("", -1, "%s", stripWhere(e))
		}
	}
	return out
}

func splitErrs(err error) []string {
	if j, ok := err.(interface{ Unwrap() []error }); ok {
		var out []string
		for _, e := range j.Unwrap() {
			out = append(out, e.Error())
		}
		return out
	}
	return []string{err.Error()}
}

var whereRe = regexp.MustCompile(`^oidc\.clients\[\d+\]( \([^)]*\))?: `)

func stripWhere(s string) string { return whereRe.ReplaceAllString(s, "") }

// ProblemsError joins problems into one error (KindInvalid).
func ProblemsError(p []OIDCClientProblem) error {
	if len(p) == 0 {
		return nil
	}
	parts := make([]string, len(p))
	for i, x := range p {
		switch {
		case x.Field == "":
			parts[i] = x.Msg
		case x.Index >= 0:
			parts[i] = fmt.Sprintf("%s[%d]: %s", x.Field, x.Index, x.Msg)
		default:
			parts[i] = x.Field + ": " + x.Msg
		}
	}
	return model.Errorf(model.KindInvalid, "%s", strings.Join(parts, "; "))
}

// normClient: empty lists and maps as nil (that is how TOML decodes keys
// that are not there).
func normClient(c config.OIDCClient) config.OIDCClient {
	nz := func(l []string) []string {
		if len(l) == 0 {
			return nil
		}
		return append([]string(nil), l...)
	}
	c.RedirectURIs, c.PostLogoutRedirectURIs, c.AllowedGroups = nz(c.RedirectURIs), nz(c.PostLogoutRedirectURIs), nz(c.AllowedGroups)
	c.AllowedUsers, c.MFAOrigins, c.AllowedTenants = nz(c.AllowedUsers), nz(c.MFAOrigins), nz(c.AllowedTenants)
	if c.MFA == "never" {
		c.MFA = ""
	}
	if c.MFA != "from_origins" {
		c.MFAOrigins = nil
	}
	if len(c.Claims) == 0 {
		c.Claims = nil
	} else {
		m := make(map[string]config.OIDCClaim, len(c.Claims))
		for k, v := range c.Claims {
			if len(v.ByGroup) == 0 {
				v.ByGroup = nil
			}
			m[k] = v
		}
		c.Claims = m
	}
	return c
}

func sameClients(a, b []config.OIDCClient) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !reflect.DeepEqual(normClient(a[i]), normClient(b[i])) {
			return false
		}
	}
	return true
}

// ---------------- the configuration as text ----------------

// tomlLine classifies one line of the file.
type tomlLine int

const (
	lineOther   tomlLine = iota // key/value or the continuation of a multi-line value
	lineBlank                   // empty
	lineComment                 // comment only
	lineHeader                  // [table] or [[array of tables]]
)

type tomlHeader struct {
	line  int
	path  []string
	array bool
}

// scanTOML classifies the lines and finds the table headers. It knows the
// string forms and multi-line arrays, so a "[" inside a value is no header.
func scanTOML(lines []string) ([]tomlLine, []tomlHeader, error) {
	const (
		stNormal = iota
		stBasic
		stLiteral
		stMLBasic
		stMLLiteral
	)
	kinds := make([]tomlLine, len(lines))
	var heads []tomlHeader
	st, depth := stNormal, 0
	for n, raw := range lines {
		line := strings.TrimRight(raw, "\r")
		trim := strings.TrimSpace(line)
		if st == stNormal && depth == 0 {
			switch {
			case trim == "":
				kinds[n] = lineBlank
				continue
			case strings.HasPrefix(trim, "#"):
				kinds[n] = lineComment
				continue
			case strings.HasPrefix(trim, "["):
				path, array, err := parseTOMLHeader(trim)
				if err != nil {
					return nil, nil, fmt.Errorf("line %d: %v", n+1, err)
				}
				kinds[n] = lineHeader
				heads = append(heads, tomlHeader{line: n, path: path, array: array})
				continue
			}
		}
		kinds[n] = lineOther
		for i := 0; i < len(line); i++ {
			c := line[i]
			switch st {
			case stNormal:
				switch {
				case c == '#':
					i = len(line)
				case strings.HasPrefix(line[i:], `"""`):
					st, i = stMLBasic, i+2
				case strings.HasPrefix(line[i:], `'''`):
					st, i = stMLLiteral, i+2
				case c == '"':
					st = stBasic
				case c == '\'':
					st = stLiteral
				case c == '[' || c == '{':
					depth++
				case c == ']' || c == '}':
					depth--
				}
			case stBasic:
				if c == '\\' {
					i++
				} else if c == '"' {
					st = stNormal
				}
			case stLiteral:
				if c == '\'' {
					st = stNormal
				}
			case stMLBasic:
				if c == '\\' {
					i++
				} else if strings.HasPrefix(line[i:], `"""`) {
					st, i = stNormal, i+2
				}
			case stMLLiteral:
				if strings.HasPrefix(line[i:], `'''`) {
					st, i = stNormal, i+2
				}
			}
		}
		if st == stBasic || st == stLiteral { // single-line strings end with the line
			st = stNormal
		}
		if depth < 0 {
			return nil, nil, fmt.Errorf("line %d: unbalanced brackets", n+1)
		}
	}
	if st != stNormal || depth != 0 {
		return nil, nil, errors.New("unterminated value at the end of the file")
	}
	return kinds, heads, nil
}

// parseTOMLHeader splits "[a.b]" or "[[a."b.c"]]" into its key path.
func parseTOMLHeader(s string) ([]string, bool, error) {
	array := strings.HasPrefix(s, "[[")
	if array {
		s = s[2:]
	} else {
		s = s[1:]
	}
	var path []string
	i := 0
	skip := func() {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
	}
	for {
		skip()
		if i >= len(s) {
			return nil, false, errors.New("unterminated table header")
		}
		switch s[i] {
		case '"':
			j := i + 1
			var b strings.Builder
			for ; j < len(s) && s[j] != '"'; j++ {
				if s[j] == '\\' && j+1 < len(s) {
					j++
				}
				b.WriteByte(s[j])
			}
			if j >= len(s) {
				return nil, false, errors.New("unterminated key")
			}
			// keys with escapes are compared literally; ours never need them
			path, i = append(path, b.String()), j+1
		case '\'':
			j := strings.IndexByte(s[i+1:], '\'')
			if j < 0 {
				return nil, false, errors.New("unterminated key")
			}
			path, i = append(path, s[i+1:i+1+j]), i+j+2
		default:
			j := i
			for j < len(s) && (s[j] >= 'a' && s[j] <= 'z' || s[j] >= 'A' && s[j] <= 'Z' || s[j] >= '0' && s[j] <= '9' || s[j] == '_' || s[j] == '-') {
				j++
			}
			if j == i {
				return nil, false, fmt.Errorf("unexpected %q in table header", s[i])
			}
			path, i = append(path, s[i:j]), j
		}
		skip()
		if i >= len(s) {
			return nil, false, errors.New("unterminated table header")
		}
		if s[i] == '.' {
			i++
			continue
		}
		end := "]"
		if array {
			end = "]]"
		}
		if !strings.HasPrefix(s[i:], end) {
			return nil, false, errors.New("malformed table header")
		}
		rest := strings.TrimSpace(s[i+len(end):])
		if rest != "" && !strings.HasPrefix(rest, "#") {
			return nil, false, errors.New("text after the table header")
		}
		return path, array, nil
	}
}

// clientBlock is the [[oidc.clients]] block of one client: lines start to
// end (inclusive), with its sub-tables ([oidc.clients.claims.x]), without
// blank and comment lines at its end.
type clientBlock struct{ start, end int }

func isClientsPath(p []string) bool { return len(p) >= 2 && p[0] == "oidc" && p[1] == "clients" }

// oidcFile is the configuration file, read and checked.
type oidcFile struct {
	path   string
	data   []byte
	lines  []string
	cfg    config.Config
	blocks []clientBlock // one per client, in the order of cfg.OIDC.Clients
}

func readOIDCFile(path string) (*oidcFile, error) {
	st, err := os.Lstat(path)
	if err != nil {
		return nil, model.Errorf(model.KindUnavailable, "configuration: %v", err)
	}
	if !st.Mode().IsRegular() {
		return nil, model.Errorf(model.KindUnavailable, "configuration %s is not a regular file", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, model.Errorf(model.KindUnavailable, "configuration: %v", err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		return nil, model.Errorf(model.KindConflict, "the configuration file has errors – fix it first: %v", err)
	}
	f := &oidcFile{path: path, data: data, cfg: cfg, lines: strings.Split(string(data), "\n")}
	if strings.HasSuffix(string(data), "\n") {
		f.lines = f.lines[:len(f.lines)-1]
	}
	return f, nil
}

// locate finds the client blocks and checks that each decodes to the
// client of the same position in the configuration.
func (f *oidcFile) locate() error {
	kinds, heads, err := scanTOML(f.lines)
	if err != nil {
		return err
	}
	var blocks []clientBlock
	for hi, h := range heads {
		if !h.array || len(h.path) != 2 || !isClientsPath(h.path) {
			if isClientsPath(h.path) && len(h.path) == 2 {
				return errors.New("[oidc.clients] is not written as [[oidc.clients]]")
			}
			continue
		}
		next := len(f.lines)
		for _, h2 := range heads[hi+1:] {
			if !(len(h2.path) > 2 && isClientsPath(h2.path)) {
				next = h2.line
				break
			}
		}
		end := next - 1
		for end > h.line && kinds[end] != lineOther && kinds[end] != lineHeader {
			end--
		}
		blocks = append(blocks, clientBlock{h.line, end})
	}
	if len(blocks) != len(f.cfg.OIDC.Clients) {
		return fmt.Errorf("%d [[oidc.clients]] blocks, but %d clients in the configuration (clients defined in another form?)",
			len(blocks), len(f.cfg.OIDC.Clients))
	}
	for i, b := range blocks {
		var one struct {
			OIDC struct {
				Clients []config.OIDCClient `toml:"clients"`
			} `toml:"oidc"`
		}
		text := strings.Join(f.lines[b.start:b.end+1], "\n")
		if _, err := toml.Decode(text, &one); err != nil || len(one.OIDC.Clients) != 1 ||
			!sameClients(one.OIDC.Clients, f.cfg.OIDC.Clients[i:i+1]) {
			return fmt.Errorf("the block in line %d does not match client %q", b.start+1, f.cfg.OIDC.Clients[i].ID)
		}
	}
	f.blocks = blocks
	return nil
}

func (f *oidcFile) index(id string) int {
	for i, c := range f.cfg.OIDC.Clients {
		if c.ID == id {
			return i
		}
	}
	return -1
}

// tomlString quotes s as a TOML basic string.
func tomlString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\t':
			b.WriteString(`\t`)
		case '\r':
			b.WriteString(`\r`)
		default:
			if r < 0x20 || r == 0x7f {
				fmt.Fprintf(&b, `\u%04X`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

func tomlArray(key string, list []string, multiline bool) []string {
	if len(list) == 0 {
		return nil
	}
	q := make([]string, len(list))
	for i, s := range list {
		q[i] = tomlString(s)
	}
	if !multiline || len(list) == 1 {
		return []string{key + " = [" + strings.Join(q, ", ") + "]"}
	}
	out := []string{key + " = ["}
	for _, s := range q {
		out = append(out, "  "+s+",")
	}
	return append(out, "]")
}

// renderClient writes one [[oidc.clients]] block.
func renderClient(c config.OIDCClient) []string {
	out := []string{"[[oidc.clients]]", "id = " + tomlString(c.ID)}
	if c.Name != "" {
		out = append(out, "name = "+tomlString(c.Name))
	}
	if c.Public {
		out = append(out, "public = true")
	}
	if c.SecretFile != "" {
		out = append(out, "secret_file = "+tomlString(c.SecretFile))
	}
	out = append(out, tomlArray("redirect_uris", c.RedirectURIs, true)...)
	out = append(out, tomlArray("post_logout_redirect_uris", c.PostLogoutRedirectURIs, true)...)
	out = append(out, tomlArray("allowed_groups", c.AllowedGroups, false)...)
	out = append(out, tomlArray("allowed_users", c.AllowedUsers, false)...)
	out = append(out, tomlArray("allowed_tenants", c.AllowedTenants, false)...)
	if c.MFA != "" {
		out = append(out, "mfa = "+tomlString(c.MFA))
	}
	out = append(out, tomlArray("mfa_origins", c.MFAOrigins, false)...)
	if c.RequirePKCE {
		out = append(out, "require_pkce = true")
	}
	names := make([]string, 0, len(c.Claims))
	for n := range c.Claims {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		cv := c.Claims[n]
		out = append(out, "[oidc.clients.claims."+tomlString(n)+"]")
		if cv.Default != "" {
			out = append(out, "default = "+tomlString(cv.Default))
		}
		if len(cv.ByGroup) > 0 {
			rules := make([]string, len(cv.ByGroup))
			for i, r := range cv.ByGroup {
				rules[i] = "{ group = " + tomlString(r.Group) + ", value = " + tomlString(r.Value) + " }"
			}
			out = append(out, "by_group = ["+strings.Join(rules, ", ")+"]")
		}
	}
	return out
}

// withClient returns the file text with client i replaced (c != nil),
// removed (c == nil) or – for i == -1 – c added after the last client
// block (at the end of the file if there is none).
func (f *oidcFile) withClient(i int, c *config.OIDCClient) []byte {
	lines := append([]string(nil), f.lines...)
	var out []string
	switch {
	case i < 0:
		at := len(lines)
		if n := len(f.blocks); n > 0 {
			at = f.blocks[n-1].end + 1
		}
		out = append(out, lines[:at]...)
		if len(out) > 0 && strings.TrimSpace(out[len(out)-1]) != "" {
			out = append(out, "")
		}
		out = append(out, renderClient(*c)...)
		if at < len(lines) && strings.TrimSpace(lines[at]) != "" {
			out = append(out, "")
		}
		out = append(out, lines[at:]...)
	case c != nil:
		b := f.blocks[i]
		out = append(out, lines[:b.start]...)
		out = append(out, renderClient(*c)...)
		out = append(out, lines[b.end+1:]...)
	default:
		b := f.blocks[i]
		start := b.start
		// one of the blank lines around the block goes with it
		if start > 0 && strings.TrimSpace(lines[start-1]) == "" &&
			(b.end+1 >= len(lines) || strings.TrimSpace(lines[b.end+1]) == "") {
			start--
		}
		out = append(out, lines[:start]...)
		out = append(out, lines[b.end+1:]...)
	}
	return []byte(strings.Join(out, "\n") + "\n")
}

// ---------------- the store ----------------

// OIDCClientStore changes the clients in the configuration file.
type OIDCClientStore struct {
	ConfigPath string
	SecretDir  string // new secret files: <SecretDir>/<id>.secret
	BackupDir  string
	GID        int // group of secret files (helper.allowed_group); -1 = leave
	Now        func() time.Time
	NewSecret  func() string
}

// one change at a time, also across connections of the helper
var oidcStoreMu sync.Mutex

func (s *OIDCClientStore) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *OIDCClientStore) secret() string {
	if s.NewSecret != nil {
		return s.NewSecret()
	}
	return auth.RandomToken(32) // 43 characters base64url, as `nasportal oidc-client-secret`
}

func (s *OIDCClientStore) defaultSecretFile(id string) string {
	return filepath.Join(s.SecretDir, id+".secret")
}

// ownSecretFile: a secret file the page may delete – a regular file
// directly in SecretDir.
func (s *OIDCClientStore) ownSecretFile(p string) bool {
	if p == "" || s.SecretDir == "" || filepath.Dir(filepath.Clean(p)) != filepath.Clean(s.SecretDir) {
		return false
	}
	st, err := os.Lstat(p)
	return err == nil && st.Mode().IsRegular()
}

func secretPresent(p string) bool {
	if p == "" {
		return false
	}
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular() && st.Size() > 0
}

func (s *OIDCClientStore) state(cfg config.Config) OIDCClientsState {
	st := OIDCClientsState{Issuer: cfg.OIDC.Issuer, Clients: []OIDCClientEntry{}}
	for _, c := range cfg.OIDC.Clients {
		c = normClient(c)
		st.Clients = append(st.Clients, OIDCClientEntry{ID: c.ID, Name: c.Name, Public: c.Public, RequirePKCE: c.RequirePKCE || c.Public,
			RedirectURIs: c.RedirectURIs, PostLogoutRedirectURIs: c.PostLogoutRedirectURIs, AllowedGroups: c.AllowedGroups,
			AllowedUsers: c.AllowedUsers, AllowedTenants: c.AllowedTenants, MFA: c.MFA, MFAOrigins: c.MFAOrigins,
			SecretFile: c.SecretFile, Claims: c.Claims, SecretOK: c.Public || secretPresent(c.SecretFile)})
	}
	return st
}

// List reads the clients.
func (s *OIDCClientStore) List() (OIDCClientsState, error) {
	oidcStoreMu.Lock()
	defer oidcStoreMu.Unlock()
	f, err := readOIDCFile(s.ConfigPath)
	if err != nil {
		return OIDCClientsState{Clients: []OIDCClientEntry{}}, err
	}
	st := s.state(f.cfg)
	if err := f.locate(); err != nil {
		st.Problem = "cannot be changed here: " + err.Error()
	}
	return st, nil
}

func (s *OIDCClientStore) open() (*oidcFile, error) {
	f, err := readOIDCFile(s.ConfigPath)
	if err != nil {
		return nil, err
	}
	if err := f.locate(); err != nil {
		return nil, model.Errorf(model.KindConflict, "the apps in %s cannot be changed here (%v) – edit the file by hand", s.ConfigPath, err)
	}
	return f, nil
}

// Create adds a client.
func (s *OIDCClientStore) Create(spec OIDCClientSpec) (OIDCClientsState, error) {
	oidcStoreMu.Lock()
	defer oidcStoreMu.Unlock()
	f, err := s.open()
	if err != nil {
		return OIDCClientsState{}, err
	}
	if !ValidOIDCClientID(spec.ID) {
		return OIDCClientsState{}, model.Errorf(model.KindInvalid, "id: 1–64 characters A–Z a–z 0–9 _ . - (starting with a letter or digit)")
	}
	if f.index(spec.ID) >= 0 {
		return OIDCClientsState{}, model.Errorf(model.KindConflict, "an app with the id %q exists already", spec.ID)
	}
	cl := NewOIDCClient(spec, nil)
	var secret string
	if !cl.Public {
		cl.SecretFile = s.defaultSecretFile(cl.ID)
		secret = s.secret()
	}
	if err := ProblemsError(CheckOIDCClient(cl)); err != nil {
		return OIDCClientsState{}, err
	}
	want := append(append([]config.OIDCClient(nil), f.cfg.OIDC.Clients...), cl)
	ch := change{text: f.withClient(-1, &cl), clients: want}
	if secret != "" {
		ch.writes = []secretWrite{{cl.SecretFile, secret}}
	}
	if err := s.commit(f, ch); err != nil {
		return OIDCClientsState{}, err
	}
	return s.after(secret)
}

// Update changes a client. Claims and the secret file stay; a client that
// becomes confidential gets a new secret, one that becomes public loses it.
func (s *OIDCClientStore) Update(spec OIDCClientSpec) (OIDCClientsState, error) {
	oidcStoreMu.Lock()
	defer oidcStoreMu.Unlock()
	f, err := s.open()
	if err != nil {
		return OIDCClientsState{}, err
	}
	i := f.index(spec.ID)
	if i < 0 {
		return OIDCClientsState{}, model.Errorf(model.KindNotFound, "no app with the id %q", spec.ID)
	}
	old := f.cfg.OIDC.Clients[i]
	cl := NewOIDCClient(spec, &old)
	var secret string
	var removes []string
	switch {
	case !cl.Public && old.Public:
		cl.SecretFile = s.defaultSecretFile(cl.ID)
		secret = s.secret()
	case cl.Public && !old.Public && s.ownSecretFile(old.SecretFile):
		removes = []string{filepath.Clean(old.SecretFile)}
	}
	if err := ProblemsError(CheckOIDCClient(cl)); err != nil {
		return OIDCClientsState{}, err
	}
	want := append([]config.OIDCClient(nil), f.cfg.OIDC.Clients...)
	want[i] = cl
	ch := change{text: f.withClient(i, &cl), clients: want, removes: removes}
	if secret != "" {
		ch.writes = []secretWrite{{cl.SecretFile, secret}}
	}
	if err := s.commit(f, ch); err != nil {
		return OIDCClientsState{}, err
	}
	return s.after(secret)
}

// Delete removes a client; confirm must repeat its id.
func (s *OIDCClientStore) Delete(id, confirm string) (OIDCClientsState, error) {
	oidcStoreMu.Lock()
	defer oidcStoreMu.Unlock()
	if confirm != id {
		return OIDCClientsState{}, model.Errorf(model.KindInvalid, "confirm with the id of the app")
	}
	f, err := s.open()
	if err != nil {
		return OIDCClientsState{}, err
	}
	i := f.index(id)
	if i < 0 {
		return OIDCClientsState{}, model.Errorf(model.KindNotFound, "no app with the id %q", id)
	}
	old := f.cfg.OIDC.Clients[i]
	want := append(append([]config.OIDCClient(nil), f.cfg.OIDC.Clients[:i]...), f.cfg.OIDC.Clients[i+1:]...)
	ch := change{text: f.withClient(i, nil), clients: want}
	if !old.Public && s.ownSecretFile(old.SecretFile) {
		ch.removes = []string{filepath.Clean(old.SecretFile)}
	}
	if err := s.commit(f, ch); err != nil {
		return OIDCClientsState{}, err
	}
	return s.after("")
}

// NewClientSecret replaces the secret of a confidential client (written to
// its configured secret_file, which must be an absolute path).
func (s *OIDCClientStore) NewClientSecret(id string) (OIDCClientsState, error) {
	oidcStoreMu.Lock()
	defer oidcStoreMu.Unlock()
	f, err := readOIDCFile(s.ConfigPath)
	if err != nil {
		return OIDCClientsState{}, err
	}
	i := f.index(id)
	if i < 0 {
		return OIDCClientsState{}, model.Errorf(model.KindNotFound, "no app with the id %q", id)
	}
	cl := f.cfg.OIDC.Clients[i]
	if cl.Public {
		return OIDCClientsState{}, model.Errorf(model.KindInvalid, "app %q is public and has no secret", id)
	}
	p := filepath.Clean(cl.SecretFile)
	if !filepath.IsAbs(p) || p != cl.SecretFile {
		return OIDCClientsState{}, model.Errorf(model.KindConflict, "secret_file of %q is not a clean absolute path", id)
	}
	secret := s.secret()
	if err := s.commit(f, change{writes: []secretWrite{{p, secret}}}); err != nil {
		return OIDCClientsState{}, err
	}
	return s.after(secret)
}

func (s *OIDCClientStore) after(secret string) (OIDCClientsState, error) {
	cfg, err := config.Load(s.ConfigPath)
	if err != nil {
		return OIDCClientsState{}, err
	}
	st := s.state(cfg)
	st.Secret = secret
	return st, nil
}

type secretWrite struct{ path, value string }

type change struct {
	text    []byte              // new configuration; nil = unchanged
	clients []config.OIDCClient // the clients text must hold
	writes  []secretWrite
	removes []string // secret files to delete after the change
}

// commit: backup set, secret files, configuration (checked before it
// replaces the old one), then the files that are no longer needed. On an
// error everything written is put back.
func (s *OIDCClientStore) commit(f *oidcFile, ch change) error {
	if ch.text != nil && bytes.Equal(ch.text, f.data) {
		ch.text = nil
	}
	if ch.text != nil {
		// check before anything is touched; the same check runs again on the
		// file that replaces the configuration
		if err := checkCandidate(f, ch.text, ch.clients); err != nil {
			return err
		}
	}
	bs, err := fsx.NewBackupSet(s.BackupDir, s.now())
	if err != nil {
		return model.Errorf(model.KindInternal, "backup: %v", err)
	}
	if ch.text != nil {
		if _, err := bs.Save(f.path); err != nil {
			return model.Errorf(model.KindInternal, "backup: %v", err)
		}
	}
	existed := map[string]bool{}
	for _, p := range append(secretPaths(ch.writes), ch.removes...) {
		if _, err := os.Lstat(p); err == nil {
			existed[p] = true
			if _, err := bs.Save(p); err != nil {
				return model.Errorf(model.KindInternal, "backup: %v", err)
			}
		}
	}
	var written []string
	undo := func() {
		for _, p := range written {
			if existed[p] {
				if bs.Restore(p) == nil {
					s.secretOwner(p)
				}
			} else {
				_ = os.Remove(p)
			}
		}
	}
	for _, w := range ch.writes {
		if err := s.writeSecret(w.path, w.value); err != nil {
			undo()
			return model.Errorf(model.KindInternal, "secret file %s: %v", w.path, err)
		}
		written = append(written, w.path)
	}
	if ch.text != nil {
		if err := replaceChecked(f, ch.text, ch.clients); err != nil {
			undo()
			return err
		}
	}
	for _, p := range ch.removes {
		_ = os.Remove(p) // the copy stays in the backup set
	}
	return nil
}

func secretPaths(w []secretWrite) []string {
	out := make([]string, len(w))
	for i, x := range w {
		out[i] = x.path
	}
	return out
}

// checkFile loads a candidate file and compares it with the intention: the
// clients exactly as wanted, everything else as before.
func checkFile(f *oidcFile, path string, want []config.OIDCClient) error {
	nc, err := config.Load(path)
	if err != nil {
		return model.Errorf(model.KindInvalid, "the new configuration would be invalid: %v", err)
	}
	if !sameClients(nc.OIDC.Clients, want) {
		return model.Errorf(model.KindInternal, "the new configuration does not hold the intended apps – nothing changed")
	}
	a, b := f.cfg, nc
	a.OIDC.Clients, b.OIDC.Clients, a.Warnings, b.Warnings = nil, nil, nil, nil
	if !reflect.DeepEqual(a, b) {
		return model.Errorf(model.KindInternal, "the new configuration would change other settings – nothing changed")
	}
	return nil
}

// checkCandidate writes the text to a private temporary file next to the
// configuration and checks it.
func checkCandidate(f *oidcFile, text []byte, want []config.OIDCClient) error {
	tmp, err := os.CreateTemp(filepath.Dir(f.path), "."+filepath.Base(f.path)+".pruefen-*")
	if err != nil {
		return model.Errorf(model.KindInternal, "%v", err)
	}
	defer os.Remove(tmp.Name())
	_, werr := tmp.Write(text)
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return model.Errorf(model.KindInternal, "%v", werr)
	}
	return checkFile(f, tmp.Name(), want)
}

// replaceChecked writes the new configuration to a temporary file in the
// same directory, checks it with config.Load, gives it the owner and mode of
// the old file and renames it over the old one.
func replaceChecked(f *oidcFile, text []byte, want []config.OIDCClient) error {
	st, err := os.Lstat(f.path)
	if err != nil {
		return model.Errorf(model.KindInternal, "%v", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(f.path), "."+filepath.Base(f.path)+".neu-*")
	if err != nil {
		return model.Errorf(model.KindInternal, "%v", err)
	}
	name := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			os.Remove(name)
		}
	}()
	if _, err := tmp.Write(text); err != nil {
		tmp.Close()
		return model.Errorf(model.KindInternal, "%v", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return model.Errorf(model.KindInternal, "%v", err)
	}
	if err := tmp.Close(); err != nil {
		return model.Errorf(model.KindInternal, "%v", err)
	}
	if err := checkFile(f, name, want); err != nil {
		return err
	}
	if err := os.Chmod(name, st.Mode().Perm()); err != nil {
		return model.Errorf(model.KindInternal, "%v", err)
	}
	if sys, ok := st.Sys().(*syscall.Stat_t); ok && os.Geteuid() == 0 {
		if err := os.Lchown(name, int(sys.Uid), int(sys.Gid)); err != nil {
			return model.Errorf(model.KindInternal, "%v", err)
		}
	}
	if err := os.Rename(name, f.path); err != nil {
		return model.Errorf(model.KindInternal, "%v", err)
	}
	ok = true
	return nil
}

// secretOwner gives a secret file root:<group> 0640 (as root).
func (s *OIDCClientStore) secretOwner(p string) {
	if os.Geteuid() == 0 && s.GID >= 0 {
		_ = os.Lchown(p, 0, s.GID)
	}
	_ = os.Chmod(p, 0o640)
}

// writeSecret writes a secret file atomically, never through a symbolic
// link: temporary file (O_EXCL, O_NOFOLLOW), root:<group> 0640, rename.
func (s *OIDCClientStore) writeSecret(p, secret string) error {
	if strings.ContainsAny(secret, "\r\n") || len(secret) < 16 {
		return errors.New("unusable secret")
	}
	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	if dir == filepath.Clean(s.SecretDir) && os.Geteuid() == 0 && s.GID >= 0 {
		// the web service must reach the file: directory root:<group> 0750
		if st, err := os.Lstat(dir); err == nil && st.IsDir() {
			_ = os.Lchown(dir, 0, s.GID)
			_ = os.Chmod(dir, 0o750)
		}
	}
	if st, err := os.Lstat(p); err == nil && !st.Mode().IsRegular() {
		return fmt.Errorf("%s exists and is not a regular file", p)
	}
	tmp := filepath.Join(dir, "."+filepath.Base(p)+".neu-"+strconv.FormatInt(s.now().UnixNano(), 36))
	fd, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	_, werr := fd.WriteString(secret + "\n")
	if werr == nil && os.Geteuid() == 0 && s.GID >= 0 {
		werr = fd.Chown(0, s.GID)
	}
	if werr == nil {
		werr = fd.Chmod(0o640)
	}
	if werr == nil {
		werr = fd.Sync()
	}
	if cerr := fd.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Rename(tmp, p)
	}
	if werr != nil {
		os.Remove(tmp)
	}
	return werr
}

// ---------------- Direct (helper side) ----------------

func (d *Direct) oidcStore() *OIDCClientStore {
	p := d.ConfigPath
	if p == "" {
		p = config.DefaultPath
	}
	gid := -1
	if d.cfg.Helper.AllowedGroup != "" {
		if g, err := user.LookupGroup(d.cfg.Helper.AllowedGroup); err == nil {
			gid, _ = strconv.Atoi(g.Gid)
		}
	}
	return &OIDCClientStore{ConfigPath: p, SecretDir: filepath.Join(filepath.Dir(p), "oidc"),
		BackupDir: d.cfg.Admin.BackupDir, GID: gid}
}

func (d *Direct) OIDCClients(context.Context) (OIDCClientsState, error) { return d.oidcStore().List() }
func (d *Direct) OIDCClientCreate(_ context.Context, spec OIDCClientSpec) (OIDCClientsState, error) {
	return d.oidcStore().Create(spec)
}
func (d *Direct) OIDCClientUpdate(_ context.Context, spec OIDCClientSpec) (OIDCClientsState, error) {
	return d.oidcStore().Update(spec)
}
func (d *Direct) OIDCClientDelete(_ context.Context, id, confirm string) (OIDCClientsState, error) {
	return d.oidcStore().Delete(id, confirm)
}
func (d *Direct) OIDCClientSecret(_ context.Context, id string) (OIDCClientsState, error) {
	return d.oidcStore().NewClientSecret(id)
}
