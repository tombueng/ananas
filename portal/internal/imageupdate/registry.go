// Package imageupdate finds newer versions of container images: for the tag a
// container uses it asks the registry for the current manifest digest (anonymous
// token, HEAD request – Docker Hub does not count HEAD against the pull limit) and
// compares it with the RepoDigests of the local image. Multi-arch indexes are
// resolved to the local platform when needed.
package imageupdate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Ref is a parsed image reference.
type Ref struct {
	Registry string // host for the API, e.g. registry-1.docker.io, ghcr.io
	Repo     string // library/nginx, louislam/uptime-kuma
	Tag      string
	Digest   string // set for references pinned with @sha256:…
}

func (r Ref) String() string {
	s := r.Registry + "/" + r.Repo
	if r.Tag != "" {
		s += ":" + r.Tag
	}
	if r.Digest != "" {
		s += "@" + r.Digest
	}
	return s
}

// ParseRef understands the forms docker accepts: nginx, user/app:tag,
// ghcr.io/org/app:tag, docker.io/library/x, host:5000/x@sha256:….
func ParseRef(s string) (Ref, error) {
	var r Ref
	if s == "" || strings.ContainsAny(s, " \t\n") || strings.HasPrefix(s, "sha256:") {
		return r, fmt.Errorf("not an image reference: %q", s)
	}
	if i := strings.Index(s, "@"); i >= 0 {
		r.Digest = s[i+1:]
		s = s[:i]
	}
	// tag: after the last ':' that comes after the last '/'
	if i := strings.LastIndex(s, ":"); i > strings.LastIndex(s, "/") {
		r.Tag = s[i+1:]
		s = s[:i]
	}
	first, rest, hasSlash := strings.Cut(s, "/")
	if hasSlash && (strings.ContainsAny(first, ".:") || first == "localhost") {
		r.Registry, r.Repo = first, rest
	} else {
		r.Registry, r.Repo = "docker.io", s
	}
	if r.Registry == "docker.io" || r.Registry == "index.docker.io" || r.Registry == "registry-1.docker.io" {
		r.Registry = "registry-1.docker.io"
		if !strings.Contains(r.Repo, "/") {
			r.Repo = "library/" + r.Repo
		}
	}
	if r.Tag == "" && r.Digest == "" {
		r.Tag = "latest"
	}
	if r.Repo == "" || strings.Contains(r.Repo, "//") {
		return Ref{}, fmt.Errorf("not an image reference: %q", s)
	}
	return r, nil
}

// SameRepo reports whether a RepoDigests entry ("ghcr.io/x/y@sha256:…")
// belongs to r, and returns its digest.
func SameRepo(r Ref, repoDigest string) (string, bool) {
	name, digest, ok := strings.Cut(repoDigest, "@")
	if !ok {
		return "", false
	}
	o, err := ParseRef(name)
	if err != nil {
		return "", false
	}
	return digest, o.Registry == r.Registry && o.Repo == r.Repo
}

// ---------------- registry client ----------------

const acceptManifests = "application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json, " +
	"application/vnd.docker.distribution.manifest.v2+json, application/vnd.oci.image.manifest.v1+json"

// ErrUnknown marks results that could not be determined (network, auth,
// unknown tag). They are shown as "unknown", not as errors.
var ErrUnknown = errors.New("unknown")

// ErrNotInRegistry: the registry does not know the repository or tag (or
// keeps it private). For images without registry digests this means the
// image was built locally.
var ErrNotInRegistry = errors.New("not in registry")

type unknownErr struct {
	msg      string
	notFound bool // 401/403 after a token, or 404
}

func (e unknownErr) Error() string { return e.msg }
func (e unknownErr) Is(target error) bool {
	return target == ErrUnknown || (e.notFound && target == ErrNotInRegistry)
}

func unknownf(f string, a ...any) error { return unknownErr{msg: fmt.Sprintf(f, a...)} }

func notFoundf(f string, a ...any) error {
	return unknownErr{msg: fmt.Sprintf(f, a...), notFound: true}
}

// Client talks to registries anonymously.
type Client struct {
	HTTP *http.Client
	// Scheme is "https"; tests use "http".
	Scheme string
	// AllowPrivate switches off the SSRF guard (tests only).
	AllowPrivate bool
	// LocalHosts may resolve to private addresses (own registries in the LAN).
	LocalHosts []string

	httpOnce sync.Once
	guarded  *http.Client

	mu     sync.Mutex
	tokens map[string]token // realm|service|scope
}

type token struct {
	value string
	exp   time.Time
}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	c.httpOnce.Do(func() { c.guarded = c.newGuardedClient() })
	return c.guarded
}

// ---------------- SSRF guard ----------------

// The registry named in an image reference, its token endpoint (realm) and
// its redirects are chosen by others. The web process must not become a
// tool to probe the LAN or local services: connections go only to public
// addresses (plus configured local registries), redirects only to https and
// at most three times, without proxies.

var blockedNets = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("64:ff9b::/96"),
}

// PublicIP reports whether ip is a public unicast address.
func PublicIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return false
	}
	for _, n := range blockedNets {
		if n.Contains(ip) {
			return false
		}
	}
	return true
}

func (c *Client) localHost(host string) bool {
	for _, h := range c.LocalHosts {
		if hh, _, err := net.SplitHostPort(h); err == nil {
			h = hh
		}
		if strings.EqualFold(h, host) {
			return true
		}
	}
	return false
}

func (c *Client) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	allowAll := c.AllowPrivate || c.localHost(host)
	d := net.Dialer{Timeout: 10 * time.Second}
	var lastErr error = fmt.Errorf("%s: no public address", host)
	for _, ip := range ips {
		if !allowAll && !PublicIP(ip) {
			lastErr = fmt.Errorf("%s resolves to %s – private/local addresses are not contacted", host, ip)
			continue
		}
		conn, err := d.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	return nil, lastErr
}

func (c *Client) checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 3 {
		return errors.New("too many redirects")
	}
	if req.URL.Scheme != "https" && !(c.AllowPrivate && req.URL.Scheme == c.scheme()) {
		return fmt.Errorf("redirect to %s refused (https only)", req.URL.Scheme)
	}
	return nil
}

func (c *Client) newGuardedClient() *http.Client {
	tr := &http.Transport{DialContext: c.dial, Proxy: nil, TLSHandshakeTimeout: 10 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second, MaxIdleConns: 4, IdleConnTimeout: 30 * time.Second}
	return &http.Client{Timeout: 20 * time.Second, Transport: tr, CheckRedirect: c.checkRedirect}
}

func (c *Client) scheme() string {
	if c.Scheme != "" {
		return c.Scheme
	}
	return "https"
}

// parseChallenge reads `Bearer realm="…",service="…",scope="…"`.
func parseChallenge(h string) (map[string]string, bool) {
	scheme, rest, _ := strings.Cut(h, " ")
	if !strings.EqualFold(scheme, "Bearer") {
		return nil, false
	}
	out := map[string]string{}
	for rest != "" {
		k, v, ok := strings.Cut(rest, "=")
		if !ok {
			break
		}
		k = strings.TrimSpace(strings.TrimLeft(k, ","))
		v = strings.TrimSpace(v)
		if strings.HasPrefix(v, `"`) {
			end := strings.Index(v[1:], `"`)
			if end < 0 {
				break
			}
			out[k] = v[1 : end+1]
			rest = v[end+2:]
		} else {
			val, r, _ := strings.Cut(v, ",")
			out[k] = val
			rest = r
		}
	}
	return out, out["realm"] != ""
}

func (c *Client) getToken(ctx context.Context, ch map[string]string, repo string) (string, error) {
	scope := ch["scope"]
	if scope == "" {
		scope = "repository:" + repo + ":pull"
	}
	key := ch["realm"] + "|" + ch["service"] + "|" + scope
	c.mu.Lock()
	if t, ok := c.tokens[key]; ok && time.Now().Before(t.exp) {
		c.mu.Unlock()
		return t.value, nil
	}
	c.mu.Unlock()
	u, err := url.Parse(ch["realm"])
	if err != nil || (u.Scheme != "https" && u.Scheme != c.scheme()) {
		return "", unknownf("token realm %q not usable", ch["realm"])
	}
	q := u.Query()
	if ch["service"] != "" {
		q.Set("service", ch["service"])
	}
	q.Set("scope", scope)
	u.RawQuery = q.Encode()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	resp, err := c.http().Do(req)
	if err != nil {
		return "", unknownf("token: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", unknownf("token: HTTP %d", resp.StatusCode)
	}
	var t struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&t); err != nil {
		return "", unknownf("token: %v", err)
	}
	v := t.Token
	if v == "" {
		v = t.AccessToken
	}
	if t.ExpiresIn <= 0 {
		t.ExpiresIn = 60
	}
	c.mu.Lock()
	if c.tokens == nil {
		c.tokens = map[string]token{}
	}
	c.tokens[key] = token{v, time.Now().Add(time.Duration(t.ExpiresIn-10) * time.Second)}
	c.mu.Unlock()
	return v, nil
}

// request sends a manifest request, fetching an anonymous token on 401.
func (c *Client) request(ctx context.Context, method string, r Ref, reference string) (*http.Response, error) {
	u := fmt.Sprintf("%s://%s/v2/%s/manifests/%s", c.scheme(), r.Registry, r.Repo, reference)
	do := func(tok string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, method, u, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", acceptManifests)
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		return c.http().Do(req)
	}
	resp, err := do("")
	if err != nil {
		return nil, unknownf("registry %s not reachable: %v", r.Registry, err)
	}
	if resp.StatusCode == http.StatusUnauthorized {
		ch, ok := parseChallenge(resp.Header.Get("WWW-Authenticate"))
		resp.Body.Close()
		if !ok {
			return nil, unknownf("registry %s needs a login", r.Registry)
		}
		tok, err := c.getToken(ctx, ch, r.Repo)
		if err != nil {
			return nil, err
		}
		if resp, err = do(tok); err != nil {
			return nil, unknownf("registry %s not reachable: %v", r.Registry, err)
		}
	}
	switch resp.StatusCode {
	case http.StatusOK:
		return resp, nil
	case http.StatusUnauthorized, http.StatusForbidden:
		// Docker Hub answers like this for repositories that do not exist
		resp.Body.Close()
		return nil, notFoundf("not in a public registry (private or unknown, HTTP %d)", resp.StatusCode)
	case http.StatusNotFound:
		resp.Body.Close()
		return nil, notFoundf("repository or tag not found in the registry")
	case http.StatusTooManyRequests:
		resp.Body.Close()
		return nil, unknownf("registry rate limit")
	}
	resp.Body.Close()
	return nil, unknownf("registry answered HTTP %d", resp.StatusCode)
}

// Remote is the registry's view of a tag.
type Remote struct {
	Digest    string
	MediaType string
}

// Head returns the digest of the tag (an index digest for multi-arch images).
func (c *Client) Head(ctx context.Context, r Ref) (Remote, error) {
	resp, err := c.request(ctx, http.MethodHead, r, r.Tag)
	if err != nil {
		return Remote{}, err
	}
	resp.Body.Close()
	d := resp.Header.Get("Docker-Content-Digest")
	if d == "" {
		// some registries omit the header on HEAD: fall back to GET
		resp, err = c.request(ctx, http.MethodGet, r, r.Tag)
		if err != nil {
			return Remote{}, err
		}
		resp.Body.Close()
		d = resp.Header.Get("Docker-Content-Digest")
	}
	if !strings.HasPrefix(d, "sha256:") {
		return Remote{}, unknownf("registry sent no digest")
	}
	mt, _, _ := strings.Cut(resp.Header.Get("Content-Type"), ";")
	return Remote{Digest: d, MediaType: strings.TrimSpace(mt)}, nil
}

// IsIndex reports whether a media type is a multi-arch index.
func IsIndex(mt string) bool {
	return mt == "application/vnd.oci.image.index.v1+json" || mt == "application/vnd.docker.distribution.manifest.list.v2+json"
}

// PlatformDigest loads the index and returns the manifest digest for a platform.
func (c *Client) PlatformDigest(ctx context.Context, r Ref, osName, arch, variant string) (string, error) {
	resp, err := c.request(ctx, http.MethodGet, r, r.Tag)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var idx struct {
		Manifests []struct {
			Digest   string `json:"digest"`
			Platform struct {
				OS           string `json:"os"`
				Architecture string `json:"architecture"`
				Variant      string `json:"variant"`
			} `json:"platform"`
		} `json:"manifests"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&idx); err != nil {
		return "", unknownf("index unreadable: %v", err)
	}
	for _, m := range idx.Manifests {
		p := m.Platform
		if p.OS == osName && p.Architecture == arch && (variant == "" || p.Variant == variant) {
			return m.Digest, nil
		}
	}
	return "", unknownf("no %s/%s image in the index", osName, arch)
}

// Manifests are the digests that may equal a local image ID: the config
// digest (classic Docker image store), the platform manifest and the
// index (containerd image store).
type Manifests struct {
	Index    string // "" for single-platform images
	Manifest string
	Config   string
}

// ConfigDigest resolves the tag to the manifest of a platform and reads its
// config digest – for images without RepoDigests (docker load, local tag).
func (c *Client) ConfigDigest(ctx context.Context, r Ref, osName, arch, variant string) (Manifests, error) {
	var m Manifests
	resp, err := c.request(ctx, http.MethodGet, r, r.Tag)
	if err != nil {
		return m, err
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	resp.Body.Close()
	if err != nil {
		return m, unknownf("manifest: %v", err)
	}
	digest := resp.Header.Get("Docker-Content-Digest")
	mt, _, _ := strings.Cut(resp.Header.Get("Content-Type"), ";")
	if IsIndex(strings.TrimSpace(mt)) {
		m.Index = digest
		if osName == "" {
			osName = "linux"
		}
		if arch == "" {
			arch = "amd64"
		}
		var idx struct {
			Manifests []struct {
				Digest   string `json:"digest"`
				Platform struct {
					OS           string `json:"os"`
					Architecture string `json:"architecture"`
					Variant      string `json:"variant"`
				} `json:"platform"`
			} `json:"manifests"`
		}
		if err := json.Unmarshal(body, &idx); err != nil {
			return m, unknownf("index unreadable: %v", err)
		}
		for _, e := range idx.Manifests {
			if e.Platform.OS == osName && e.Platform.Architecture == arch && (variant == "" || e.Platform.Variant == variant) {
				m.Manifest = e.Digest
				break
			}
		}
		if m.Manifest == "" {
			return m, unknownf("no %s/%s image in the index", osName, arch)
		}
		resp, err = c.request(ctx, http.MethodGet, r, m.Manifest)
		if err != nil {
			return m, err
		}
		body, err = io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		if err != nil {
			return m, unknownf("manifest: %v", err)
		}
	} else {
		m.Manifest = digest
	}
	var man struct {
		Config struct {
			Digest string `json:"digest"`
		} `json:"config"`
	}
	if err := json.Unmarshal(body, &man); err != nil || !strings.HasPrefix(man.Config.Digest, "sha256:") {
		return m, unknownf("manifest without config digest")
	}
	m.Config = man.Config.Digest
	return m, nil
}
