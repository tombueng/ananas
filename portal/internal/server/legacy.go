package server

// Compatibility for the old German API paths, query parameters and JSON field
// names; old paths get "Deprecation: true" and a successor Link header.

import (
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"nasportal/internal/legacyfields"
)

type legacyPattern struct {
	old, new []string // path segments; "{x}" matches any value
	oldPath  string
}

var legacyPatterns = func() []legacyPattern {
	var out []legacyPattern
	for _, r := range legacyRoutes {
		out = append(out, legacyPattern{old: strings.Split(r[0], "/"), new: strings.Split(r[1], "/"), oldPath: r[0]})
	}
	sort.SliceStable(out, func(i, j int) bool { return wildcards(out[i].old) < wildcards(out[j].old) })
	return out
}()

func wildcards(seg []string) int {
	n := 0
	for _, s := range seg {
		if strings.HasPrefix(s, "{") {
			n++
		}
	}
	return n
}

// legacyPath rewrites an old API path to the new one; escaped is r.URL.EscapedPath().
func legacyPath(escaped string) (newPath, oldPattern string, ok bool) {
	if !strings.HasPrefix(escaped, "/api/") {
		return "", "", false
	}
	seg := strings.Split(escaped, "/")
	for _, p := range legacyPatterns {
		if len(p.old) != len(seg) {
			continue
		}
		var caps []string // captured values, in order (the names may differ between old and new)
		match := true
		for i, o := range p.old {
			if strings.HasPrefix(o, "{") {
				if seg[i] == "" {
					match = false
					break
				}
				caps = append(caps, seg[i])
			} else if o != seg[i] {
				match = false
				break
			}
		}
		if !match {
			continue
		}
		out := make([]string, len(p.new))
		k := 0
		for i, n := range p.new {
			if strings.HasPrefix(n, "{") && k < len(caps) {
				out[i] = caps[k]
				k++
			} else {
				out[i] = n
			}
		}
		return strings.Join(out, "/"), p.oldPath, true
	}
	return "", "", false
}

// legacyQuery lists old query parameter names per path prefix.
var legacyQuery = []struct {
	prefix string
	names  map[string]string
}{
	{"/api/explorer/", map[string]string{"freigabe": "share", "pfad": "path", "ansicht": "view", "ersetzen": "replace"}},
	{"/api/auth/target", map[string]string{"ziel": "target"}},
	{"/api/auth/verify", map[string]string{"gruppe": "group"}},
	{"/api/assistants/dns", map[string]string{"ziel": "target"}},
	{"/api/chronik/", map[string]string{"von": "from", "bis": "to", "serie": "series", "schritt": "step", "art": "kind"}},
}

// legacyQueryRewrite renames old parameters; changed reports whether it did.
func legacyQueryRewrite(path string, q url.Values) (url.Values, bool) {
	changed := false
	for _, l := range legacyQuery {
		if !strings.HasPrefix(path, l.prefix) {
			continue
		}
		for old, nw := range l.names {
			if v, ok := q[old]; ok {
				if _, has := q[nw]; !has {
					q[nw] = v
				}
				delete(q, old)
				changed = true
			}
		}
	}
	return q, changed
}

// legacyAliases rewrites old paths and query names before routing and marks the answer deprecated.
func (s *Server) legacyAliases(next http.Handler) http.Handler {
	var once sync.Map
	note := func(old, nw string) {
		if _, seen := once.LoadOrStore(old, true); !seen && s.log != nil {
			s.log.Printf("deprecated API path %s used (now %s)", old, nw)
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			next.ServeHTTP(w, r)
			return
		}
		deprecated := ""
		if np, pat, ok := legacyPath(r.URL.EscapedPath()); ok {
			r2 := r.Clone(r.Context())
			u, err := url.Parse(np)
			if err == nil {
				r2.URL.Path, r2.URL.RawPath = u.Path, u.RawPath
				if u.RawPath == "" || u.RawPath == u.Path {
					r2.URL.RawPath = ""
				}
				r2.RequestURI = ""
				r = r2
				deprecated = np
				note(pat, np)
			}
		}
		if len(r.URL.RawQuery) > 0 {
			q := r.URL.Query()
			if q, changed := legacyQueryRewrite(r.URL.Path, q); changed {
				r2 := r.Clone(r.Context())
				r2.URL.RawQuery = q.Encode()
				r = r2
				if deprecated == "" {
					deprecated = r.URL.Path
					note("?"+r.URL.Path, r.URL.Path)
				}
			}
		}
		if deprecated != "" {
			w.Header().Set("Deprecation", "true")
			w.Header().Add("Link", "<"+deprecated+">; rel=\"successor-version\"")
		}
		next.ServeHTTP(w, r)
	})
}

// legacyBody replaces old field names in a JSON body; maps with arbitrary keys are never touched.
func legacyBody(body []byte) []byte {
	return legacyfields.TranslateJSON(body, "users", "benutzer", "values", "werte", "claims", "regeln", "rules")
}

func readAllLimited(r io.Reader, limit int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, io.ErrUnexpectedEOF
	}
	return b, nil
}

// stateFile returns dir/name; if only the old-named file exists it is copied
// first (the old file stays, so a downgrade finds its state).
func stateFile(dir, name, oldName string) string {
	p := filepath.Join(dir, name)
	if _, err := os.Stat(p); err == nil {
		return p
	}
	if b, err := os.ReadFile(filepath.Join(dir, oldName)); err == nil {
		_ = os.WriteFile(p, b, 0o600)
	}
	return p
}
