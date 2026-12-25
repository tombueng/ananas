package registry

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

func TestParse(t *testing.T) {
	for in, want := range map[string]Ref{
		"redis":                                    {Host: "registry-1.docker.io", Repo: "library/redis", Tag: "latest"},
		"redis:8.10.3-alpine":                      {Host: "registry-1.docker.io", Repo: "library/redis", Tag: "8.10.3-alpine"},
		"vaultwarden/server:1.37.5":                {Host: "registry-1.docker.io", Repo: "vaultwarden/server", Tag: "1.37.5"},
		"docker.io/valkey/valkey:9":                {Host: "registry-1.docker.io", Repo: "valkey/valkey", Tag: "9"},
		"ghcr.io/a/b:v1":                           {Host: "ghcr.io", Repo: "a/b", Tag: "v1"},
		"127.0.0.1:5000/x/y:2":                     {Host: "127.0.0.1:5000", Repo: "x/y", Tag: "2"},
		"localhost/x":                              {Host: "localhost", Repo: "x", Tag: "latest"},
		"ghcr.io/immich-app/postgres:14@sha256:ab": {Host: "ghcr.io", Repo: "immich-app/postgres", Tag: "14", Digest: "sha256:ab"},
	} {
		got, err := Parse(in)
		if err != nil || got != want {
			t.Errorf("%s: %+v %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "a b", "sha256:abc"} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// fakeRegistry serves an index with amd64, arm/v7 and an attestation, behind a token login.
func fakeRegistry(t *testing.T, tokens *int32) *httptest.Server {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/token":
			atomic.AddInt32(tokens, 1)
			if r.URL.Query().Get("scope") != "repository:app/web:pull" {
				http.Error(w, "scope", 400)
				return
			}
			json.NewEncoder(w).Encode(map[string]string{"token": "T"})
			return
		case strings.HasPrefix(r.URL.Path, "/v2/"):
			if r.Header.Get("Authorization") != "Bearer T" {
				w.Header().Set("Www-Authenticate", fmt.Sprintf(`Bearer realm="%s/token",service="reg"`, srv.URL))
				w.WriteHeader(401)
				return
			}
		}
		switch r.URL.Path {
		case "/v2/app/web/manifests/1.0":
			w.Header().Set("Content-Type", "application/vnd.oci.image.index.v1+json")
			w.Header().Set("Docker-Content-Digest", "sha256:index")
			if r.Method == "HEAD" {
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"manifests": []map[string]any{
				{"digest": "sha256:amd", "platform": map[string]string{"os": "linux", "architecture": "amd64"}},
				{"digest": "sha256:arm", "platform": map[string]string{"os": "linux", "architecture": "arm", "variant": "v7"}},
				{"digest": "sha256:att", "platform": map[string]string{"os": "unknown", "architecture": "unknown"}}}})
		case "/v2/app/web/manifests/sha256:amd":
			json.NewEncoder(w).Encode(map[string]any{"config": map[string]string{"digest": "sha256:cfgamd"}})
		case "/v2/app/web/manifests/sha256:arm":
			json.NewEncoder(w).Encode(map[string]any{"config": map[string]string{"digest": "sha256:cfgarm"}})
		case "/v2/app/web/blobs/sha256:cfgamd":
			fmt.Fprint(w, `{"created":"2026-11-20T10:00:00Z","architecture":"amd64","os":"linux"}`)
		case "/v2/app/web/blobs/sha256:cfgarm":
			fmt.Fprint(w, `{"created":"2026-11-19T10:00:00Z"}`)
		case "/v2/app/web/tags/list":
			if r.URL.Query().Get("last") == "" && r.URL.Query().Get("page") == "" {
				w.Header().Set("Link", `</v2/app/web/tags/list?n=1000&page=2>; rel="next"`)
				fmt.Fprint(w, `{"tags":["1.0","1.1"]}`)
			} else {
				fmt.Fprint(w, `{"tags":["latest"]}`)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestInspectAndDigest(t *testing.T) {
	var tokens int32
	srv := fakeRegistry(t, &tokens)
	host := strings.TrimPrefix(srv.URL, "http://")
	var c Client
	ctx := context.Background()
	d, err := c.Digest(ctx, host+"/app/web:1.0")
	if err != nil || d != "sha256:index" {
		t.Fatalf("digest %q %v", d, err)
	}
	info, err := c.Inspect(ctx, host+"/app/web:1.0", "linux/amd64")
	if err != nil {
		t.Fatal(err)
	}
	if info.Digest == "" || info.Created.Format("2006-01-02") != "2026-11-20" || strings.Join(info.Platforms, ",") != "linux/amd64,linux/arm/v7" {
		t.Errorf("%+v", info)
	}
	info, err = c.Inspect(ctx, host+"/app/web:1.0", "linux/arm/v7")
	if err != nil || info.Created.Format("2006-01-02") != "2026-11-19" {
		t.Errorf("arm: %+v %v", info, err)
	}
	if info, err = c.Inspect(ctx, host+"/app/web:1.0", "linux/riscv64"); err != nil || len(info.Platforms) != 2 || !info.Created.IsZero() {
		t.Errorf("missing platform: %+v %v", info, err)
	}
	if _, err := c.Digest(ctx, host+"/app/web:9.9"); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("missing tag: %v", err)
	}
	tags, err := c.Tags(ctx, host+"/app/web:1.0")
	if err != nil || strings.Join(tags, ",") != "1.0,1.1,latest" {
		t.Errorf("tags %v %v", tags, err)
	}
}

func TestPrivateRegistry(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Www-Authenticate", `Basic realm="x"`)
		w.WriteHeader(401)
	}))
	defer srv.Close()
	var c Client
	if _, err := c.Digest(context.Background(), strings.TrimPrefix(srv.URL, "http://")+"/a/b:1"); err == nil || !strings.Contains(err.Error(), "login") {
		t.Errorf("%v", err)
	}
}

func TestRealmAllowed(t *testing.T) {
	for _, c := range []struct {
		reg, realm string
		ok         bool
	}{
		{"registry-1.docker.io", "https://auth.docker.io/token", true},
		{"ghcr.io", "https://ghcr.io/token", true},
		{"lscr.io", "https://ghcr.io/token", true},
		{"registry.example.com", "https://auth.example.com/token", true},
		{"127.0.0.1:5000", "http://127.0.0.1:5000/token", true},
		{"registry-1.docker.io", "https://evil.example/token", false},
		{"registry-1.docker.io", "https://169.254.169.254/token", false},
		{"registry-1.docker.io", "http://127.0.0.1:80/token", false},
		{"registry.example.com", "https://192.168.1.1/token", false},
		{"registry.example.com", "https://auth.example.com:8443/token", false},
		{"registry.example.com", "http://auth.example.com/token", false},
		{"127.0.0.1:5000", "http://127.0.0.1:6000/token", false},
	} {
		u, err := url.Parse(c.realm)
		if err != nil {
			t.Fatal(err)
		}
		if got := realmAllowed(c.reg, u); got != c.ok {
			t.Errorf("%s -> %s: %v", c.reg, c.realm, got)
		}
	}
}

// A foreign realm must not be contacted at all, and redirects of the token request are not followed.
func TestForeignRealmNotContacted(t *testing.T) {
	var hits int32
	evil := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		json.NewEncoder(w).Encode(map[string]string{"token": "T"})
	}))
	defer evil.Close()
	reg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" { // redirect to another host
			http.Redirect(w, r, evil.URL+"/token", http.StatusFound)
			return
		}
		realm := evil.URL + "/token"
		if r.URL.Query().Get("via") != "" {
			realm = "http://" + r.Host + "/token"
		}
		w.Header().Set("Www-Authenticate", `Bearer realm="`+realm+`",service="x"`)
		w.WriteHeader(401)
	}))
	defer reg.Close()
	host := strings.TrimPrefix(reg.URL, "http://")
	var c Client
	if _, err := c.Digest(context.Background(), host+"/a/b:1"); err == nil {
		t.Error("foreign realm accepted")
	}
	s := &session{c: &c, ref: Ref{Host: host, Repo: "a/b"}}
	if err := s.login(context.Background(), `Bearer realm="`+reg.URL+`/token",service="x"`); err == nil {
		t.Error("redirect of the token request followed")
	}
	if hits != 0 {
		t.Errorf("foreign host contacted %d times", hits)
	}
}
