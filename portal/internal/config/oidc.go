package config

// [oidc] – the portal as OpenID Connect provider for other apps on the NAS
// Off while issuer is empty.

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
)

// OIDC configures the OpenID Connect provider.
type OIDC struct {
	// Issuer is the public base URL, e.g. "https://nas.example.org:5001"
	// (no path, no trailing slash). All URLs in the discovery document start
	// with it. "" = provider off.
	Issuer string `toml:"issuer"`
	// EmailDomain: users without an entry in Emails get <login>@<domain>.
	// "" = no email claim for them.
	EmailDomain string `toml:"email_domain"`
	// Emails overrides the address per login name.
	Emails map[string]string `toml:"emails"`
	// AllowStandardUsers (default false): regular accounts that are no administrator and no tenant
	// account ("standard users", UID 1000-59999) may sign in to apps with their NAS account - and only
	// to apps that name them (allowed_users, or an allowed_groups group they are in). It never gives
	// access to the portal itself. Off: only administrators (and tenant accounts) sign in.
	// Set in the configuration file only; the interface shows the state.
	AllowStandardUsers bool         `toml:"allow_standard_users"`
	Clients            []OIDCClient `toml:"clients"`
}

// Enabled reports whether the provider is switched on.
func (o OIDC) Enabled() bool { return o.Issuer != "" }

// oidcTenantRe: the shape of a tenant ID (internal/tenant.ValidID).
var oidcTenantRe = regexp.MustCompile(`^[a-z][a-z0-9-]{1,23}$`)

// OIDCClient is one registered app (relying party).
type OIDCClient struct {
	ID   string `toml:"id"`
	Name string `toml:"name"`
	// SecretFile holds the client secret (one line, root:nasportal 0640).
	// Not for public clients.
	SecretFile string `toml:"secret_file"`
	// Public: an app without a secret (command-line tool, app on a
	// computer or phone, development server). No secret_file, PKCE S256 is
	// required, the token endpoint takes its client_id without a secret
	// (token_endpoint_auth_method "none").
	Public bool `toml:"public"`
	// RedirectURIs are compared exactly, unless they contain "*" (patterns)
	// or are http loopback URIs without port (any port, RFC 8252
	// 7.3) – see ParseRedirectPattern.
	RedirectURIs           []string `toml:"redirect_uris"`
	PostLogoutRedirectURIs []string `toml:"post_logout_redirect_uris"`
	// AllowedGroups: the user must be in one of them; empty = every portal user.
	AllowedGroups []string `toml:"allowed_groups"`
	// AllowedUsers: single login names that may use the app in addition to
	// the groups. With groups and users both empty every portal user may.
	AllowedUsers []string `toml:"allowed_users"`
	// AllowedTenants: only members of these tenants may use the app. This is a
	// restriction on top of the group/user rule: with both set the user must be a member of a listed
	// tenant AND pass the group/user rule. Empty = no restriction by tenant. Device administrators belong
	// to no tenant, so a tenant-restricted app is closed to them too.
	AllowedTenants []string `toml:"allowed_tenants"`
	// MFA: "" or "never" (default), "always", or "from_origins" (second
	// factor needed when the sign-in comes from one of MFAOrigins:
	// lan, tunnel, internet).
	MFA        string   `toml:"mfa"`
	MFAOrigins []string `toml:"mfa_origins"`
	// RequirePKCE: the authorization request must carry an S256 code_challenge.
	// Always the case for public clients.
	RequirePKCE bool `toml:"require_pkce"`
	// Claims are extra claims for this app (id_token and userinfo).
	Claims map[string]OIDCClaim `toml:"claims"`
}

// OIDCClaim is an extra claim. Its value is the value of the first rule in
// ByGroup whose group the user is in, otherwise Default ("" = claim left out).
// Without rules it is a fixed value.
type OIDCClaim struct {
	Default string          `toml:"default"`
	ByGroup []OIDCClaimRule `toml:"by_group"`
}

// OIDCClaimRule maps group membership to a claim value.
type OIDCClaimRule struct {
	Group string `toml:"group"`
	Value string `toml:"value"`
}

// Value returns the claim value for a user with these groups ("" = none).
func (c OIDCClaim) Value(groups []string) string {
	for _, r := range c.ByGroup {
		for _, g := range groups {
			if g == r.Group {
				return r.Value
			}
		}
	}
	return c.Default
}

var (
	oidcClientIDRe  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
	oidcClaimNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.:-]{0,63}$`)
	domainRe        = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)
	uriSchemeRe     = regexp.MustCompile(`^[a-z][a-z0-9+.-]*$`)
	emailRe         = regexp.MustCompile(`^[^@\s"<>()\[\],;:\\]{1,64}@[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)
)

// ReservedOIDCClaims cannot be set as extra claims: the provider fills them.
var ReservedOIDCClaims = map[string]bool{
	"iss": true, "sub": true, "aud": true, "exp": true, "iat": true, "nbf": true, "jti": true,
	"auth_time": true, "nonce": true, "azp": true, "at_hash": true, "c_hash": true, "acr": true,
	"amr": true, "sid": true, "scope": true, "client_id": true, "name": true, "preferred_username": true,
	"email": true, "email_verified": true, "groups": true,
}

func (c *Config) validateOIDC(add func(string, ...any)) {
	o := &c.OIDC
	if o.Issuer != "" {
		if err := CheckIssuer(o.Issuer); err != nil {
			add("oidc.issuer: %v", err)
		}
	} else if len(o.Clients) > 0 {
		c.Warnings = append(c.Warnings, "oidc: clients are configured but oidc.issuer is empty – single sign-on is off")
	}
	if o.EmailDomain != "" && !domainRe.MatchString(o.EmailDomain) {
		add("oidc.email_domain: %q is not a lower-case domain name", o.EmailDomain)
	}
	for login, addr := range o.Emails {
		if !userNameRe.MatchString(login) {
			add("oidc.emails: %q is not a login name (lower case)", login)
		}
		if len(addr) > 254 || !emailRe.MatchString(addr) {
			add("oidc.emails.%s: %q is not an email address (domain in lower case)", login, addr)
		}
	}
	ids := map[string]bool{}
	for i, cl := range o.Clients {
		where := fmt.Sprintf("oidc.clients[%d]", i)
		if !oidcClientIDRe.MatchString(cl.ID) {
			add("%s: id %q must be 1–64 characters A–Z a–z 0–9 _ . - (starting with a letter or digit)", where, cl.ID)
		} else {
			where = fmt.Sprintf("oidc.clients[%d] (%s)", i, cl.ID)
			if ids[cl.ID] {
				add("%s: duplicate id", where)
			}
			ids[cl.ID] = true
		}
		if len(cl.Name) > 64 || strings.ContainsFunc(cl.Name, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
			add("%s: name too long or with control characters", where)
		}
		switch {
		case cl.Public && cl.SecretFile != "":
			add("%s: public = true: remove secret_file (a public client has no secret)", where)
		case !cl.Public && (cl.SecretFile == "" || !filepath.IsAbs(cl.SecretFile)):
			add("%s: secret_file must be an absolute path (or public = true for an app without a secret)", where)
		}
		if len(cl.RedirectURIs) == 0 {
			add("%s: redirect_uris must not be empty", where)
		}
		checkURIs := func(key string, list []string) {
			seen := map[string]bool{}
			for _, u := range list {
				if err := CheckRedirectURI(u); err != nil {
					add("%s: %s: %q: %v", where, key, u, err)
				} else if IsRedirectPattern(u) {
					// a loopback URI without port that is no valid pattern stays an
					// exact entry
					if _, err := ParseRedirectPattern(u); err != nil {
						c.Warnings = append(c.Warnings, fmt.Sprintf("%s: %s: %q: compared exactly, not for every port: %v", where, key, u, err))
					}
				}
				if seen[u] {
					add("%s: %s: %q listed twice", where, key, u)
				}
				seen[u] = true
			}
		}
		checkURIs("redirect_uris", cl.RedirectURIs)
		checkURIs("post_logout_redirect_uris", cl.PostLogoutRedirectURIs)
		for _, g := range cl.AllowedGroups {
			if !groupRe.MatchString(g) {
				add("%s: allowed_groups: invalid group name %q", where, g)
			}
		}
		for _, u := range cl.AllowedUsers {
			if !groupRe.MatchString(u) {
				add("%s: allowed_users: invalid login name %q", where, u)
			}
		}
		for _, t := range cl.AllowedTenants {
			if !oidcTenantRe.MatchString(t) {
				add("%s: allowed_tenants: invalid tenant ID %q", where, t)
			}
		}
		switch cl.MFA {
		case "", "never", "always":
		case "from_origins":
			if len(cl.MFAOrigins) == 0 {
				add("%s: mfa = from_origins needs mfa_origins", where)
			}
		default:
			add("%s: mfa: %q is not never, always or from_origins", where, cl.MFA)
		}
		for _, o := range cl.MFAOrigins {
			if o != "lan" && o != "tunnel" && o != "internet" {
				add("%s: mfa_origins: %q is not lan, tunnel or internet", where, o)
			}
		}
		for name, cv := range cl.Claims {
			if !oidcClaimNameRe.MatchString(name) {
				add("%s: claims: invalid claim name %q", where, name)
				continue
			}
			if ReservedOIDCClaims[name] {
				add("%s: claims: %q is set by the portal itself", where, name)
			}
			if len(cv.Default) > 256 {
				add("%s: claims.%s: default too long", where, name)
			}
			if cv.Default == "" && len(cv.ByGroup) == 0 {
				add("%s: claims.%s: needs default or by_group", where, name)
			}
			for j, r := range cv.ByGroup {
				if !groupRe.MatchString(r.Group) {
					add("%s: claims.%s.by_group[%d]: invalid group name %q", where, name, j, r.Group)
				}
				if r.Value == "" || len(r.Value) > 256 {
					add("%s: claims.%s.by_group[%d]: value must be 1–256 characters", where, name, j)
				}
			}
		}
	}
}

// CheckIssuer accepts https://host[:port] without path, query, fragment,
// user info or trailing slash. http is accepted only for loopback hosts
// (development, tests).
func CheckIssuer(raw string) error {
	if strings.HasSuffix(raw, "/") {
		return fmt.Errorf("no trailing slash: %q", raw)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	if u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" ||
		strings.ContainsAny(raw, "?#") {
		return fmt.Errorf("must be https://host[:port] without path, query or fragment")
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !loopbackHost(u.Hostname()) {
			return fmt.Errorf("must use https (http only for localhost)")
		}
	default:
		return fmt.Errorf("must use https")
	}
	if u.Hostname() != strings.ToLower(u.Hostname()) {
		return fmt.Errorf("host name must be lower case")
	}
	return nil
}

var errHTTPHome = errors.New("http only for hosts in the home network (name without dot, .local, .fritz.box, .home.arpa, .internal, private IP) – use https")

// CheckRedirectURI applies the rules for registered redirect URIs:
//   - https with a host: always
//   - http: only for hosts in the home network – names without a dot,
//     localhost, *.local, *.fritz.box, *.home.arpa, *.internal, loopback and
//     private IP addresses (RFC 1918, fc00::/7, link-local)
//   - private-use schemes of mobile apps (RFC 8252 7.1) in reverse domain
//     notation, e.g. app.immich:///oauth-callback
//   - with "*": a pattern, see ParseRedirectPattern
//
// Never a fragment, user info or control characters.
func CheckRedirectURI(raw string) error {
	if raw == "" || len(raw) > 2000 {
		return fmt.Errorf("empty or too long")
	}
	if strings.ContainsFunc(raw, func(r rune) bool { return r <= 0x20 || r == 0x7f }) {
		return fmt.Errorf("contains spaces or control characters")
	}
	if strings.Contains(raw, "#") {
		return fmt.Errorf("must not contain a fragment")
	}
	if strings.Contains(raw, "*") {
		_, err := ParseRedirectPattern(raw)
		return err
	}
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	if u.User != nil {
		return errUserInfo
	}
	switch u.Scheme {
	case "https":
		if u.Host == "" || u.Hostname() == "" {
			return fmt.Errorf("missing host")
		}
	case "http":
		if u.Host == "" || u.Hostname() == "" {
			return fmt.Errorf("missing host")
		}
		if !homeNetworkHost(u.Hostname()) {
			return errHTTPHome
		}
	case "":
		return fmt.Errorf("must be an absolute URI")
	default:
		if !uriSchemeRe.MatchString(u.Scheme) || !strings.Contains(u.Scheme, ".") {
			return fmt.Errorf("scheme %q: other schemes than http(s) must be private-use schemes in reverse domain notation (e.g. app.immich)", u.Scheme)
		}
	}
	return nil
}

func loopbackHost(h string) bool {
	if strings.EqualFold(h, "localhost") {
		return true
	}
	a, err := netip.ParseAddr(h)
	return err == nil && a.Unmap().IsLoopback()
}

func homeNetworkHost(h string) bool {
	if a, err := netip.ParseAddr(h); err == nil {
		a = a.Unmap()
		return a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast()
	}
	h = strings.ToLower(strings.TrimSuffix(h, "."))
	if h == "" {
		return false
	}
	if !strings.Contains(h, ".") {
		return true // nas1, localhost
	}
	for _, suf := range []string{".local", ".fritz.box", ".home.arpa", ".internal"} {
		if strings.HasSuffix(h, suf) {
			return true
		}
	}
	return false
}
