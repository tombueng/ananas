// Package registry asks a container registry (distribution API v2) which
// digest a tag points to. Only manifests, tag lists and – for the build date –
// the small image configuration are fetched, never layers.
package registry

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
)

const accept = "application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json, " +
	"application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json"

const maxBody = 4 << 20

// Ref is a parsed image reference.
type Ref struct {
	Host   string // registry-1.docker.io, ghcr.io, 127.0.0.1:5000
	Repo   string // library/redis
	Tag    string // "latest" if none was given
	Digest string // "sha256:…" if pinned
}

// Parse splits "ghcr.io/a/b:1.0@sha256:…".
func Parse(s string) (Ref, error) {
	var r Ref
	if s == "" || strings.ContainsAny(s, " \t\n") || strings.HasPrefix(s, "sha256:") {
		return r, fmt.Errorf("invalid image reference %q", s)
	}
	s, r.Digest, _ = strings.Cut(s, "@")
	slash := strings.LastIndex(s, "/")
	if i := strings.LastIndex(s, ":"); i > slash {
		s, r.Tag = s[:i], s[i+1:]
	}
	if r.Tag == "" {
		r.Tag = "latest"
	}
	first, rest, ok := strings.Cut(s, "/")
	if ok && (strings.ContainsAny(first, ".:") || first == "localhost") {
		r.Host, r.Repo = first, rest
	} else {
		r.Host, r.Repo = "docker.io", s
	}
	if r.Host == "docker.io" || r.Host == "index.docker.io" || r.Host == "registry-1.docker.io" {
		r.Host = "registry-1.docker.io"
		if !strings.Contains(r.Repo, "/") {
			r.Repo = "library/" + r.Repo
		}
	}
	if r.Repo == "" {
		return r, fmt.Errorf("invalid image reference %q", s)
	}
	return r, nil
}

// Info describes what a tag currently points to.
type Info struct {
	Digest    string    // digest of the index or manifest (as in RepoDigests)
	Platforms []string  // "linux/amd64", "linux/arm/v7"
	Created   time.Time // build date of the image for Platform; zero if unknown
}

// Client talks to registries; the zero value works.
type Client struct {
	HTTP *http.Client
}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("too many redirects")
		}
		if via[0].URL.Scheme == "https" && req.URL.Scheme != "https" {
			return errors.New("redirect from https to http refused")
		}
		return nil
	}}
}

// noRedirect returns a copy of the client that never follows redirects
// (used for the token request, whose address comes from the registry).
func (c *Client) noRedirect() *http.Client {
	cp := *c.http()
	cp.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &cp
}

// tokenServices are well-known token endpoints used by registries that
// live under a different name (lscr.io -> ghcr.io, Docker Hub).
var tokenServices = map[string]bool{"auth.docker.io": true, "ghcr.io": true, "quay.io": true}

// realmAllowed limits where the token request of a registry may go: the
// registry host itself, a well-known token service, or a host that shares
// the registry's parent domain (registry.example.com -> auth.example.com).
// IP literals and other ports are refused unless it is the registry itself.
func realmAllowed(registryHost string, u *url.URL) bool {
	rh, rp, _ := strings.Cut(registryHost, ":")
	h := strings.ToLower(u.Hostname())
	rh = strings.ToLower(rh)
	if h == "" {
		return false
	}
	if h == rh {
		return u.Port() == rp || (u.Port() == "" && u.Scheme == "https" && rp == "443")
	}
	if u.Scheme != "https" || (u.Port() != "" && u.Port() != "443") {
		return false
	}
	if net.ParseIP(h) != nil || net.ParseIP(rh) != nil {
		return false
	}
	if tokenServices[h] {
		return true
	}
	if rh == "registry-1.docker.io" {
		return false
	}
	hp, rpar := parentDomain(h), parentDomain(rh)
	return hp != "" && hp == rpar
}

func parentDomain(h string) string {
	l := strings.Split(h, ".")
	if len(l) < 2 {
		return ""
	}
	return strings.Join(l[len(l)-2:], ".")
}

func scheme(host string) string {
	h, _, _ := strings.Cut(host, ":")
	if h == "127.0.0.1" || h == "localhost" {
		return "http" // like the Docker daemon, which allows this for loopback
	}
	return "https"
}

var paramRe = regexp.MustCompile(`(\w+)="([^"]*)"`)

type session struct {
	c     *Client
	ref   Ref
	token string
}

func (s *session) do(ctx context.Context, method, u, acc string) (*http.Response, error) {
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, method, u, nil)
		if err != nil {
			return nil, err
		}
		if acc != "" {
			req.Header.Set("Accept", acc)
		}
		req.Header.Set("User-Agent", "ananas-appupdate")
		if s.token != "" {
			req.Header.Set("Authorization", "Bearer "+s.token)
		}
		res, err := s.c.http().Do(req)
		if err != nil {
			return nil, err
		}
		if res.StatusCode == http.StatusUnauthorized && attempt == 0 {
			challenge := res.Header.Get("Www-Authenticate")
			res.Body.Close()
			if err := s.login(ctx, challenge); err != nil {
				return nil, err
			}
			continue
		}
		if res.StatusCode != http.StatusOK {
			res.Body.Close()
			return nil, fmt.Errorf("%s %s: %s", method, u, res.Status)
		}
		return res, nil
	}
}

// login fetches an anonymous pull token.
func (s *session) login(ctx context.Context, challenge string) error {
	if !strings.HasPrefix(strings.ToLower(challenge), "bearer ") {
		return errors.New("registry wants a login (private image?)")
	}
	p := map[string]string{}
	for _, m := range paramRe.FindAllStringSubmatch(challenge, -1) {
		p[m[1]] = m[2]
	}
	u, err := url.Parse(p["realm"])
	if err != nil || (u.Scheme != "https" && scheme(u.Host) != "http") {
		return fmt.Errorf("unusable token address %q", p["realm"])
	}
	if !realmAllowed(s.ref.Host, u) {
		return fmt.Errorf("token address %q does not belong to registry %s", p["realm"], s.ref.Host)
	}
	q := u.Query()
	if p["service"] != "" {
		q.Set("service", p["service"])
	}
	q.Set("scope", "repository:"+s.ref.Repo+":pull")
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "ananas-appupdate")
	res, err := s.c.noRedirect().Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("token: %s", res.Status)
	}
	var t struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, maxBody)).Decode(&t); err != nil {
		return err
	}
	if s.token = t.Token; s.token == "" {
		s.token = t.AccessToken
	}
	return nil
}

func (s *session) url(kind, what string) string {
	return fmt.Sprintf("%s://%s/v2/%s/%s/%s", scheme(s.ref.Host), s.ref.Host, s.ref.Repo, kind, what)
}

func (s *session) get(ctx context.Context, u string, v any) (digest string, err error) {
	res, err := s.do(ctx, "GET", u, accept)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, maxBody))
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:]), json.Unmarshal(b, v)
}

type platform struct {
	OS      string `json:"os"`
	Arch    string `json:"architecture"`
	Variant string `json:"variant"`
}

func (p platform) String() string {
	s := p.OS + "/" + p.Arch
	if p.Variant != "" && p.Arch == "arm" {
		s += "/" + p.Variant
	}
	return s
}

type manifest struct {
	Manifests []struct {
		Digest   string   `json:"digest"`
		Platform platform `json:"platform"`
	} `json:"manifests"`
	Config struct {
		Digest string `json:"digest"`
	} `json:"config"`
}

// Digest returns the digest a tag points to (HEAD, which Docker Hub does
// not count against its pull limit).
func (c *Client) Digest(ctx context.Context, image string) (string, error) {
	ref, err := Parse(image)
	if err != nil {
		return "", err
	}
	s := &session{c: c, ref: ref}
	res, err := s.do(ctx, "HEAD", s.url("manifests", ref.Tag), accept)
	if err != nil {
		return "", err
	}
	res.Body.Close()
	if d := res.Header.Get("Docker-Content-Digest"); d != "" {
		return d, nil
	}
	var m manifest
	return s.get(ctx, s.url("manifests", ref.Tag), &m)
}

// Inspect returns digest, platforms and the build date for wantPlatform
// ("linux/amd64", "linux/arm/v7").
func (c *Client) Inspect(ctx context.Context, image, wantPlatform string) (Info, error) {
	var info Info
	ref, err := Parse(image)
	if err != nil {
		return info, err
	}
	s := &session{c: c, ref: ref}
	what := ref.Tag
	if ref.Digest != "" {
		what = ref.Digest
	}
	var m manifest
	if info.Digest, err = s.get(ctx, s.url("manifests", what), &m); err != nil {
		return info, err
	}
	if len(m.Manifests) > 0 {
		child := ""
		for _, e := range m.Manifests {
			if e.Platform.OS == "unknown" || e.Platform.OS == "" {
				continue // attestations
			}
			p := e.Platform.String()
			info.Platforms = append(info.Platforms, p)
			if p == wantPlatform || (child == "" && strings.HasPrefix(p, wantPlatform+"/")) {
				child = e.Digest
			}
		}
		if child == "" {
			return info, nil
		}
		m = manifest{}
		if _, err := s.get(ctx, s.url("manifests", child), &m); err != nil {
			return info, err
		}
	}
	if m.Config.Digest == "" {
		return info, nil
	}
	var cfg struct {
		platform
		Created time.Time `json:"created"`
	}
	if _, err := s.get(ctx, s.url("blobs", m.Config.Digest), &cfg); err != nil {
		return info, nil // the date is only informative
	}
	info.Created = cfg.Created
	if len(info.Platforms) == 0 && cfg.OS != "" {
		info.Platforms = []string{cfg.platform.String()}
	}
	return info, nil
}

var linkRe = regexp.MustCompile(`<([^>]+)>;\s*rel="next"`)

// Tags lists all tags of a repository.
func (c *Client) Tags(ctx context.Context, image string) ([]string, error) {
	ref, err := Parse(image)
	if err != nil {
		return nil, err
	}
	s := &session{c: c, ref: ref}
	u := fmt.Sprintf("%s://%s/v2/%s/tags/list?n=1000", scheme(ref.Host), ref.Host, ref.Repo)
	var out []string
	for page := 0; u != "" && page < 100; page++ {
		res, err := s.do(ctx, "GET", u, "")
		if err != nil {
			return nil, err
		}
		var l struct {
			Tags []string `json:"tags"`
		}
		err = json.NewDecoder(io.LimitReader(res.Body, maxBody)).Decode(&l)
		next := linkRe.FindStringSubmatch(res.Header.Get("Link"))
		res.Body.Close()
		if err != nil {
			return nil, err
		}
		out = append(out, l.Tags...)
		u = ""
		if next != nil {
			base, _ := url.Parse(res.Request.URL.String())
			if n, err := base.Parse(next[1]); err == nil && n.Host == ref.Host {
				u = n.String()
			}
		}
	}
	sort.Strings(out)
	return out, nil
}
