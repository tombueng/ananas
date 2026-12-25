// Package oidc is a small OpenID Connect provider (authorization code flow)
// for the apps on the NAS: Immich, Arcane, Paperless-ngx and the like.
// The portal's own login (password, TOTP) authenticates the user; this
// package keeps the registered clients, issues single-use codes and access
// tokens (in memory only) and signs ID tokens with RS256.
//
// Features: exact redirect URI match (patterns only where the admin registers "*"),
// PKCE S256 (plain is refused), single-use codes with reuse detection,
// client_secret_basic/post, public clients with PKCE ("none"), nonce, auth_time,
// at_hash, RFC 9207 iss in the authorization response.
package oidc

import (
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"nasportal/internal/auth"
	"nasportal/internal/config"
)

var b64 = base64.RawURLEncoding

const (
	// CodeTTL is how long an authorization code can be redeemed.
	CodeTTL = 60 * time.Second
	// AccessTTL is the lifetime of access tokens.
	AccessTTL = time.Hour
	// IDTokenTTL is the lifetime of ID tokens.
	IDTokenTTL = time.Hour
	// MinSecretLen is the shortest accepted client secret.
	MinSecretLen = 16

	maxCodes  = 5000
	maxTokens = 20000
)

// Scopes the provider understands; other requested scopes are ignored.
var Scopes = []string{"openid", "profile", "email", "groups", "tenant"}

// Client is a registered app.
type Client struct {
	ID                     string
	Name                   string
	RedirectURIs           []string
	PostLogoutRedirectURIs []string
	AllowedGroups          []string
	AllowedUsers           []string
	AllowedTenants         []string // only members of these tenants (on top of groups/users); empty = no tenant rule
	MFA                    string
	MFAOrigins             []string
	RequirePKCE            bool // always true for public clients
	// Public: no secret; the token endpoint takes the client_id alone
	// (token_endpoint_auth_method "none"), PKCE S256 is required.
	Public bool
	Claims map[string]config.OIDCClaim

	secretSum [32]byte // SHA-256 of the secret
	usable    bool     // secret file read (public clients: always)
	redirects config.RedirectMatcher
	logouts   config.RedirectMatcher
}

// Usable reports whether the client secret could be read.
func (c *Client) Usable() bool { return c.usable }

// HasRedirectURI: exact, case-sensitive string comparison; patterns ("*",
// loopback without port) by the rules of config.ParseRedirectPattern.
func (c *Client) HasRedirectURI(u string) bool { return c.redirects.Match(u) }

// HasPostLogoutURI: like HasRedirectURI, for post_logout_redirect_uris.
func (c *Client) HasPostLogoutURI(u string) bool { return c.logouts.Match(u) }

// Allowed reports whether the user (login name, groups) may use the client:
// no restriction at all, or a listed user, or a member of a listed group.
func (c *Client) Allowed(login string, groups []string) bool {
	return c.AllowedIn(login, groups, "")
}

// AllowedIn is Allowed for an account that may belong to a tenant ("" = none). A client with
// allowed_tenants lets only members of those tenants in (the group/user rule applies as well);
// a tenant account never gets into an app that does not list its tenant.
func (c *Client) AllowedIn(login string, groups []string, tenant string) bool {
	// a tenant account may only use apps that name its tenant; nobody else gets into a tenant-restricted app
	if tenant != "" && !contains(c.AllowedTenants, tenant) {
		return false
	}
	if tenant == "" && len(c.AllowedTenants) > 0 {
		return false
	}
	if len(c.AllowedGroups) == 0 && len(c.AllowedUsers) == 0 {
		return true
	}
	for _, u := range c.AllowedUsers {
		if strings.EqualFold(u, login) {
			return true
		}
	}
	return len(c.AllowedGroups) > 0 && auth.InAnyGroup(groups, c.AllowedGroups)
}

// AllowedStandard is the policy for a standard user (neither administrator nor tenant account).
// The app is CLOSED to them unless it names them in allowed_users or by a group in
// allowed_groups they really have; an empty list never means "everybody" here. Admin groups
// never count, and apps restricted to tenants are closed to them, too.
func (c *Client) AllowedStandard(login string, groups, adminGroups []string) bool {
	if len(c.AllowedTenants) > 0 {
		return false
	}
	for _, u := range c.AllowedUsers {
		if strings.EqualFold(u, login) {
			return true
		}
	}
	var have, want []string
	for _, g := range groups {
		if !contains(adminGroups, g) {
			have = append(have, g)
		}
	}
	for _, g := range c.AllowedGroups {
		if !contains(adminGroups, g) {
			want = append(want, g)
		}
	}
	return len(want) > 0 && auth.InAnyGroup(have, want)
}

// NamesStandardUsers reports whether the app lists anybody a standard user could be (a login or a
// group other than an admin group): the "may also be used by normal users" mark of the interface.
func (c *Client) NamesStandardUsers(adminGroups []string) bool {
	if len(c.AllowedTenants) > 0 {
		return false
	}
	if len(c.AllowedUsers) > 0 {
		return true
	}
	for _, g := range c.AllowedGroups {
		if !contains(adminGroups, g) {
			return true
		}
	}
	return false
}

// NeedsMFA reports whether signing in to the client from this origin class
// (lan, tunnel, internet) requires a second factor.
func (c *Client) NeedsMFA(originClass string) bool {
	switch c.MFA {
	case "always":
		return true
	case "from_origins":
		return contains(c.MFAOrigins, originClass)
	}
	return false
}

// HasSecondFactor tells from the amr values of a session whether a one-time
// code was entered or a passkey proved two factors ("mfa", RFC 8176: a
// passkey with user verification, or a passkey after the password). A trusted
// device does NOT count: it only replaces the code at the portal login, an app
// rule with mfa demands the real second factor.
func HasSecondFactor(amr []string) bool {
	return contains(amr, "otp") || contains(amr, "mfa")
}

// DisplayName is the name for pages and logs.
func (c *Client) DisplayName() string {
	if c.Name != "" {
		return c.Name
	}
	return c.ID
}

// Identity is what the provider learns about the user at login.
type Identity struct {
	Login    string   // Linux login name
	Name     string   // full name (GECOS) or ""
	Groups   []string // Unix groups
	AuthTime time.Time
	AMR      []string // how the portal login was done ("pwd", "otp", "trusted_device")
	// Tenant fields: empty for accounts without a tenant; the claims tenant, tenant_role and
	// permissions only exist for tenant accounts. Standard: a standard user (no administrator,
	// no tenant); such a code or token is checked against the policy again when used.
	Standard    bool
	Tenant      string
	TenantRole  string   // admin or user
	Permissions []string // hosting, files, apps, users
}

// Request is a validated authorization request.
type Request struct {
	ClientID    string
	RedirectURI string
	Nonce       string
	Challenge   string // PKCE S256 challenge, "" = none
	Scopes      []string
}

type grant struct {
	req     Request
	id      Identity
	expires time.Time // code can be redeemed until then
	keep    time.Time // record kept until then for reuse detection
	used    bool
	tokens  []string
}

type token struct {
	client  string
	scopes  []string
	id      Identity
	expires time.Time
}

// Provider is the OpenID Connect provider.
type Provider struct {
	Issuer string
	key    *Key
	// clients is replaced as a whole by SetClients (admin page, 0.7.x);
	// requests keep the *Client they looked up.
	clients     atomic.Pointer[map[string]*Client]
	emails      map[string]string
	emailDomain string

	mu     sync.Mutex
	now    func() time.Time
	codes  map[string]*grant
	tokens map[string]*token
}

// New builds the provider from the configuration: loads or creates the signing key at
// keyPath and reads the client secrets. A client whose secret cannot be read stays
// registered but unusable (warning).
func New(cfg config.OIDC, keyPath string) (*Provider, []string, error) {
	if cfg.Issuer == "" {
		return nil, nil, errors.New("oidc.issuer is empty")
	}
	var warn []string
	key, created, err := LoadOrCreateKey(keyPath)
	if err != nil {
		return nil, nil, fmt.Errorf("signing key %s: %w", keyPath, err)
	}
	if created {
		warn = append(warn, fmt.Sprintf("created OIDC signing key %s (kid %s)", keyPath, key.ID))
	}
	p := &Provider{Issuer: cfg.Issuer, key: key, emails: map[string]string{},
		emailDomain: cfg.EmailDomain, now: time.Now, codes: map[string]*grant{}, tokens: map[string]*token{}}
	for k, v := range cfg.Emails {
		p.emails[strings.ToLower(k)] = v
	}
	m, cw := buildClients(cfg.Clients)
	warn = append(warn, cw...)
	p.clients.Store(&m)
	return p, warn, nil
}

// buildClients turns the configured clients into provider clients and
// reads their secrets. A client whose secret cannot be read stays
// registered but unusable (warning).
func buildClients(list []config.OIDCClient) (map[string]*Client, []string) {
	var warn []string
	m := make(map[string]*Client, len(list))
	for _, cc := range list {
		cl := &Client{ID: cc.ID, Name: cc.Name, RedirectURIs: cc.RedirectURIs, PostLogoutRedirectURIs: cc.PostLogoutRedirectURIs,
			AllowedGroups: cc.AllowedGroups, AllowedUsers: cc.AllowedUsers, AllowedTenants: cc.AllowedTenants, MFA: cc.MFA, MFAOrigins: cc.MFAOrigins, RequirePKCE: cc.RequirePKCE || cc.Public, Public: cc.Public, Claims: cc.Claims}
		var errs, errs2 []error
		cl.redirects, errs = config.NewRedirectMatcher(cc.RedirectURIs)
		cl.logouts, errs2 = config.NewRedirectMatcher(cc.PostLogoutRedirectURIs)
		for _, e := range append(errs, errs2...) {
			warn = append(warn, fmt.Sprintf("oidc client %s: pattern ignored: %v", cc.ID, e))
		}
		m[cl.ID] = cl
		if cc.Public {
			cl.usable = true
			continue
		}
		secret, w, err := readSecret(cc.SecretFile)
		if w != "" {
			warn = append(warn, fmt.Sprintf("oidc client %s: %s", cc.ID, w))
		}
		if err != nil {
			warn = append(warn, fmt.Sprintf("oidc client %s: secret %s: %v – client disabled", cc.ID, cc.SecretFile, err))
		} else {
			cl.secretSum, cl.usable = sha256.Sum256(secret), true
		}
	}
	return m, warn
}

// policyChanged: the access rules of a client became different (who may use
// it, which second factor it demands). Order and duplicates do not matter.
func policyChanged(o, n *Client) bool {
	return o.MFA != n.MFA || !sameSet(o.AllowedGroups, n.AllowedGroups) ||
		!sameSet(o.AllowedUsers, n.AllowedUsers) || !sameSet(o.AllowedTenants, n.AllowedTenants) || !sameSet(o.MFAOrigins, n.MFAOrigins)
}

func sameSet(a, b []string) bool {
	in := map[string]bool{}
	for _, x := range a {
		in[x] = true
	}
	out := map[string]bool{}
	for _, x := range b {
		out[x] = true
	}
	if len(in) != len(out) {
		return false
	}
	for x := range in {
		if !out[x] {
			return false
		}
	}
	return true
}

// SetClients replaces the registered clients while the provider runs and re-reads secrets.
// Codes and tokens of clients that are gone or whose secret, kind or access policy changed
// are dropped; the others stay valid.
func (p *Provider) SetClients(list []config.OIDCClient) []string {
	m, warn := buildClients(list)
	p.mu.Lock()
	defer p.mu.Unlock()
	old := p.clientMap()
	p.clients.Store(&m)
	stale := map[string]bool{}
	for id, o := range old {
		n := m[id]
		if n == nil || n.secretSum != o.secretSum || n.Public != o.Public || n.usable != o.usable || policyChanged(o, n) {
			stale[id] = true
		}
	}
	if len(stale) == 0 {
		return warn
	}
	for k, g := range p.codes {
		if stale[g.req.ClientID] {
			delete(p.codes, k)
		}
	}
	for k, t := range p.tokens {
		if stale[t.client] {
			delete(p.tokens, k)
		}
	}
	return warn
}

func (p *Provider) clientMap() map[string]*Client {
	if m := p.clients.Load(); m != nil {
		return *m
	}
	return nil
}

// readSecret reads a secret file: one line, surrounding white space removed.
func readSecret(path string) ([]byte, string, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, "", err
	}
	if !st.Mode().IsRegular() || st.Size() > 4096 {
		return nil, "", errors.New("not a small regular file")
	}
	warn := ""
	if st.Mode().Perm()&0o007 != 0 {
		warn = fmt.Sprintf("%s is readable by everybody – use root:nasportal 0640", path)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, warn, err
	}
	s := strings.TrimSpace(string(b))
	if strings.ContainsAny(s, "\r\n") {
		return nil, warn, errors.New("more than one line")
	}
	if len(s) < MinSecretLen {
		return nil, warn, fmt.Errorf("shorter than %d characters", MinSecretLen)
	}
	return []byte(s), warn, nil
}

// SetClock replaces the clock (tests).
func (p *Provider) SetClock(now func() time.Time) {
	p.mu.Lock()
	p.now = now
	p.mu.Unlock()
}

// Key returns the signing key.
func (p *Provider) Key() *Key { return p.key }

// Client returns a registered client or nil.
func (p *Provider) Client(id string) *Client {
	if id == "" {
		return nil
	}
	return p.clientMap()[id]
}

// Clients lists the registered clients, sorted by ID.
func (p *Provider) Clients() []*Client {
	m := p.clientMap()
	out := make([]*Client, 0, len(m))
	for _, c := range m {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

var dummySum = sha256.Sum256([]byte("nasportal-oidc-dummy-secret"))

// Authenticate checks a client secret in constant time (compared as SHA-256 sums, so not
// even the length leaks). Several candidates may be given (Basic auth with and without
// form decoding). Public clients never authenticate with a secret.
func (p *Provider) Authenticate(id string, secrets ...string) *Client {
	cl := p.clientMap()[id]
	want := dummySum
	if cl != nil && cl.usable && !cl.Public {
		want = cl.secretSum
	}
	ok := 0
	for _, s := range secrets {
		if s == "" {
			continue
		}
		got := sha256.Sum256([]byte(s))
		ok |= subtle.ConstantTimeCompare(got[:], want[:])
	}
	if ok != 1 || cl == nil || !cl.usable || cl.Public {
		return nil
	}
	return cl
}

// AuthenticatePublic returns the public client with this ID
// (token_endpoint_auth_method "none"); nil for unknown and confidential
// clients.
func (p *Provider) AuthenticatePublic(id string) *Client {
	cl := p.Client(id)
	if cl == nil || !cl.Public || !cl.usable {
		return nil
	}
	return cl
}

// GrantedScopes keeps the supported scopes of a request, in request order.
func GrantedScopes(requested []string) []string {
	var out []string
	for _, s := range requested {
		if contains(Scopes, s) && !contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

var (
	challengeRe = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
	verifierRe  = regexp.MustCompile(`^[A-Za-z0-9._~-]{43,128}$`)
)

// ValidChallenge checks the form of an S256 code_challenge.
func ValidChallenge(s string) bool { return challengeRe.MatchString(s) }

// S256 returns the PKCE S256 challenge of a verifier.
func S256(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return b64.EncodeToString(sum[:])
}

// IssueCode stores a new authorization code.
func (p *Provider) IssueCode(req Request, id Identity) (string, error) {
	code := auth.RandomToken(32)
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	p.purgeLocked(now)
	if len(p.codes) >= maxCodes {
		return "", errors.New("too many open authorization codes")
	}
	id.Groups = append([]string{}, id.Groups...)
	id.AMR = append([]string(nil), id.AMR...)
	id.Permissions = append([]string(nil), id.Permissions...)
	req.Scopes = append([]string{}, req.Scopes...)
	p.codes[code] = &grant{req: req, id: id, expires: now.Add(CodeTTL), keep: now.Add(CodeTTL + AccessTTL)}
	return code, nil
}

// TokenResponse is the JSON answer of the token endpoint.
type TokenResponse struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	ExpiresIn   int    `json:"expires_in"`
	IDToken     string `json:"id_token"`
	Scope       string `json:"scope"`
}

// GrantError is a failed code redemption (always error "invalid_grant").
type GrantError struct {
	Desc   string
	Reused bool   // the code had been redeemed before: its tokens are revoked
	User   string // owner of the code, if known
}

func (e *GrantError) Error() string { return e.Desc }

// Redeem exchanges a code for tokens. The code is spent by the first
// attempt, successful or not; presenting it again revokes the access tokens
// issued for it.
func (p *Provider) Redeem(clientID, code, redirectURI, verifier string) (*TokenResponse, string, error) {
	p.mu.Lock()
	now := p.now()
	g := p.codes[code]
	if code == "" || g == nil {
		p.mu.Unlock()
		return nil, "", &GrantError{Desc: "unknown or expired code"}
	}
	user := g.id.Login
	if g.used {
		for _, t := range g.tokens {
			delete(p.tokens, t)
		}
		n := len(g.tokens)
		g.tokens = nil
		p.mu.Unlock()
		return nil, user, &GrantError{Desc: fmt.Sprintf("code was already used (%d token(s) revoked)", n), Reused: true, User: user}
	}
	g.used = true
	fail := func(desc string) (*TokenResponse, string, error) {
		p.mu.Unlock()
		return nil, user, &GrantError{Desc: desc, User: user}
	}
	switch {
	case !now.Before(g.expires):
		return fail("code expired")
	case subtle.ConstantTimeCompare([]byte(g.req.ClientID), []byte(clientID)) != 1:
		return fail("code was issued to another client")
	case redirectURI != g.req.RedirectURI:
		return fail("redirect_uri does not match the authorization request")
	case g.req.Challenge == "" && p.clientMap()[clientID] != nil && p.clientMap()[clientID].Public:
		// cannot happen (authorize requires PKCE of public clients) – but a
		// public client must never get tokens without it
		return fail("public client without PKCE")
	case g.req.Challenge != "" && verifier == "":
		return fail("code_verifier missing")
	case g.req.Challenge != "" && (!verifierRe.MatchString(verifier) ||
		subtle.ConstantTimeCompare([]byte(S256(verifier)), []byte(g.req.Challenge)) != 1):
		return fail("code_verifier does not match the code_challenge")
	case g.req.Challenge == "" && verifier != "":
		// RFC 9700 2.1.1: no PKCE downgrade
		return fail("code_verifier sent, but the authorization request had no code_challenge")
	}
	if len(p.tokens) >= maxTokens {
		p.purgeLocked(now)
		if len(p.tokens) >= maxTokens {
			return fail("too many access tokens – try again later")
		}
	}
	at := auth.RandomToken(32)
	p.tokens[at] = &token{client: clientID, scopes: g.req.Scopes, id: g.id, expires: now.Add(AccessTTL)}
	g.tokens = append(g.tokens, at)
	req, id := g.req, g.id
	p.mu.Unlock()

	cl := p.clientMap()[clientID]
	claims := p.userClaims(cl, req.Scopes, id)
	claims["iss"] = p.Issuer
	claims["aud"] = clientID
	claims["azp"] = clientID
	claims["iat"] = now.Unix()
	claims["exp"] = now.Add(IDTokenTTL).Unix()
	claims["auth_time"] = id.AuthTime.Unix()
	if req.Nonce != "" {
		claims["nonce"] = req.Nonce
	}
	if len(id.AMR) > 0 {
		claims["amr"] = id.AMR
	}
	sum := sha256.Sum256([]byte(at))
	claims["at_hash"] = b64.EncodeToString(sum[:16])
	idt, err := p.key.Sign(claims)
	if err != nil {
		return nil, user, err
	}
	return &TokenResponse{AccessToken: at, TokenType: "Bearer", ExpiresIn: int(AccessTTL.Seconds()), IDToken: idt,
		Scope: strings.Join(req.Scopes, " ")}, user, nil
}

// UserInfo returns the claims and the login name for a valid access token.
func (p *Provider) UserInfo(accessToken string) (map[string]any, string, bool) {
	if accessToken == "" {
		return nil, "", false
	}
	p.mu.Lock()
	t := p.tokens[accessToken]
	if t != nil && !p.now().Before(t.expires) {
		delete(p.tokens, accessToken)
		t = nil
	}
	p.mu.Unlock()
	if t == nil {
		return nil, "", false
	}
	return p.userClaims(p.clientMap()[t.client], t.scopes, t.id), t.id.Login, true
}

// PeekCode returns the identity and the client of an open code without redeeming it (the server
// checks standard users against the policy again before the token endpoint issues anything).
func (p *Provider) PeekCode(code string) (Identity, string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	g := p.codes[code]
	if code == "" || g == nil || g.used || !p.now().Before(g.expires) {
		return Identity{}, "", false
	}
	id := g.id
	id.Groups = append([]string(nil), id.Groups...)
	return id, g.req.ClientID, true
}

// SpendCode makes a code unusable and revokes the tokens issued for it.
func (p *Provider) SpendCode(code string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if g := p.codes[code]; g != nil {
		g.used = true
		for _, t := range g.tokens {
			delete(p.tokens, t)
		}
		g.tokens = nil
	}
}

// TokenIdentity returns the identity and the client of a valid access token.
func (p *Provider) TokenIdentity(accessToken string) (Identity, string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	t := p.tokens[accessToken]
	if accessToken == "" || t == nil || !p.now().Before(t.expires) {
		return Identity{}, "", false
	}
	id := t.id
	id.Groups = append([]string(nil), id.Groups...)
	return id, t.client, true
}

// Subject is the "sub" claim of a login name.
func Subject(login string) string { return strings.ToLower(login) }

// Email returns the address of a login ("" = none).
func (p *Provider) Email(login string) string {
	l := strings.ToLower(login)
	if e, ok := p.emails[l]; ok {
		return e
	}
	if p.emailDomain != "" {
		return l + "@" + p.emailDomain
	}
	return ""
}

// userClaims: sub always; profile → preferred_username, name; email →
// email, email_verified; profile or groups → groups; then the client's
// extra claims.
func (p *Provider) userClaims(cl *Client, scopes []string, id Identity) map[string]any {
	c := map[string]any{"sub": Subject(id.Login)}
	if contains(scopes, "profile") {
		c["preferred_username"] = id.Login
		name := id.Name
		if name == "" {
			name = id.Login
		}
		c["name"] = name
	}
	if contains(scopes, "email") {
		if e := p.Email(id.Login); e != "" {
			c["email"] = e
			c["email_verified"] = true
		}
	}
	if contains(scopes, "profile") || contains(scopes, "groups") {
		g := append([]string{}, id.Groups...)
		c["groups"] = g
	}
	// tenant accounts only: older tokens and every non-tenant account stay exactly as they were
	if id.Tenant != "" && (contains(scopes, "profile") || contains(scopes, "groups") || contains(scopes, "tenant")) {
		c["tenant"] = id.Tenant
		c["tenant_role"] = id.TenantRole
		perms := append([]string{}, id.Permissions...)
		c["permissions"] = perms
	}
	if cl != nil {
		for name, rule := range cl.Claims {
			if v := rule.Value(id.Groups); v != "" {
				c[name] = v
			}
		}
	}
	return c
}

// RevokeUser drops all access tokens of a login (after a logout).
func (p *Provider) RevokeUser(login string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for k, t := range p.tokens {
		if t.id.Login == login {
			delete(p.tokens, k)
			n++
		}
	}
	return n
}

// Purge removes expired codes and tokens.
func (p *Provider) Purge() {
	p.mu.Lock()
	p.purgeLocked(p.now())
	p.mu.Unlock()
}

func (p *Provider) purgeLocked(now time.Time) {
	for k, g := range p.codes {
		if !now.Before(g.keep) {
			delete(p.codes, k)
		}
	}
	for k, t := range p.tokens {
		if !now.Before(t.expires) {
			delete(p.tokens, k)
		}
	}
}

// Counts returns the number of stored codes and tokens (tests, status).
func (p *Provider) Counts() (codes, tokens int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.codes), len(p.tokens)
}

// HintClients verifies an id_token_hint (signature and issuer; an expired
// hint is fine) and returns its audience and authorized party.
func (p *Provider) HintClients(idToken string) ([]string, error) {
	claims, err := p.verify(idToken)
	if err != nil {
		return nil, err
	}
	var out []string
	switch a := claims["aud"].(type) {
	case string:
		out = append(out, a)
	case []any:
		for _, v := range a {
			if s, ok := v.(string); ok {
				out = append(out, s)
			}
		}
	}
	if azp, ok := claims["azp"].(string); ok && !contains(out, azp) {
		out = append(out, azp)
	}
	return out, nil
}

// verify checks a token this provider signed.
func (p *Provider) verify(tok string) (map[string]any, error) {
	parts := strings.Split(tok, ".")
	if len(tok) > 16<<10 || len(parts) != 3 {
		return nil, errors.New("not a JWS")
	}
	hb, err := b64.DecodeString(parts[0])
	if err != nil {
		return nil, errors.New("bad header")
	}
	var hdr struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	if json.Unmarshal(hb, &hdr) != nil || hdr.Alg != "RS256" || (hdr.Kid != "" && hdr.Kid != p.key.ID) {
		return nil, errors.New("unexpected algorithm or key")
	}
	sig, err := b64.DecodeString(parts[2])
	if err != nil {
		return nil, errors.New("bad signature encoding")
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(&p.key.Private.PublicKey, crypto.SHA256, sum[:], sig); err != nil {
		return nil, errors.New("bad signature")
	}
	body, err := b64.DecodeString(parts[1])
	if err != nil {
		return nil, errors.New("bad claims")
	}
	var claims map[string]any
	if err := json.Unmarshal(body, &claims); err != nil {
		return nil, errors.New("bad claims")
	}
	if iss, _ := claims["iss"].(string); iss != p.Issuer {
		return nil, errors.New("foreign issuer")
	}
	return claims, nil
}

// Discovery is the document at /.well-known/openid-configuration.
func (p *Provider) Discovery() map[string]any {
	claims := []string{"sub", "iss", "aud", "exp", "iat", "auth_time", "nonce", "azp", "at_hash", "amr",
		"name", "preferred_username", "email", "email_verified", "groups", "tenant", "tenant_role", "permissions"}
	for _, cl := range p.Clients() {
		for name := range cl.Claims {
			if !contains(claims, name) {
				claims = append(claims, name)
			}
		}
	}
	return map[string]any{
		"issuer":                                         p.Issuer,
		"authorization_endpoint":                         p.Issuer + "/oidc/authorize",
		"token_endpoint":                                 p.Issuer + "/oidc/token",
		"userinfo_endpoint":                              p.Issuer + "/oidc/userinfo",
		"jwks_uri":                                       p.Issuer + "/oidc/jwks",
		"end_session_endpoint":                           p.Issuer + "/oidc/logout",
		"response_types_supported":                       []string{"code"},
		"response_modes_supported":                       []string{"query"},
		"grant_types_supported":                          []string{"authorization_code"},
		"subject_types_supported":                        []string{"public"},
		"id_token_signing_alg_values_supported":          []string{"RS256"},
		"token_endpoint_auth_methods_supported":          []string{"client_secret_basic", "client_secret_post", "none"},
		"scopes_supported":                               Scopes,
		"claims_supported":                               claims,
		"code_challenge_methods_supported":               []string{"S256"},
		"prompt_values_supported":                        []string{"none", "login"},
		"authorization_response_iss_parameter_supported": true,
		"claims_parameter_supported":                     false,
		"request_parameter_supported":                    false,
		"request_uri_parameter_supported":                false,
	}
}

// JWKS is the document at /oidc/jwks.
func (p *Provider) JWKS() map[string]any {
	return map[string]any{"keys": []JWK{p.key.PublicJWK()}}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
