package imageupdate

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"nasportal/internal/model"
)

func TestParseRef(t *testing.T) {
	for in, want := range map[string]string{
		"nginx":                                         "registry-1.docker.io/library/nginx:latest",
		"louislam/uptime-kuma:2.5.12":                   "registry-1.docker.io/louislam/uptime-kuma:2.5.12",
		"docker.io/library/redis:7":                     "registry-1.docker.io/library/redis:7",
		"ghcr.io/immich-app/immich-server:release":      "ghcr.io/immich-app/immich-server:release",
		"lscr.io/linuxserver/jellyfin":                  "lscr.io/linuxserver/jellyfin:latest",
		"localhost:5000/app:1":                          "localhost:5000/app:1",
		"paperless-brother-scan:local":                  "registry-1.docker.io/library/paperless-brother-scan:local",
		"ghcr.io/x/y@sha256:" + strings.Repeat("a", 64): "ghcr.io/x/y@sha256:" + strings.Repeat("a", 64),
	} {
		r, err := ParseRef(in)
		if err != nil || r.String() != want {
			t.Errorf("%s: %s %v (want %s)", in, r, err, want)
		}
	}
	for _, bad := range []string{"", "sha256:abc", "a b"} {
		if _, err := ParseRef(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	r, _ := ParseRef("redis:7")
	if d, ok := SameRepo(r, "redis@sha256:abc"); !ok || d != "sha256:abc" {
		t.Error("same repo short form")
	}
	if _, ok := SameRepo(r, "ghcr.io/redis@sha256:abc"); ok {
		t.Error("other registry matched")
	}
}

func TestChallenge(t *testing.T) {
	ch, ok := parseChallenge(`Bearer realm="https://auth.docker.io/token",service="registry.docker.io",scope="repository:library/nginx:pull"`)
	if !ok || ch["realm"] != "https://auth.docker.io/token" || ch["scope"] != "repository:library/nginx:pull" {
		t.Fatalf("%v", ch)
	}
	if _, ok := parseChallenge(`Basic realm="x"`); ok {
		t.Fatal("basic accepted")
	}
}

var (
	cfgMulti = "sha256:" + strings.Repeat("c", 64) // config digest of the amd64 image of library/multi:1
	cfgPlain = "sha256:" + strings.Repeat("d", 64) // config digest of org/plain:2
)

// fake registry: token endpoint, a single-arch and a multi-arch image
type registry struct {
	srv   *httptest.Server
	heads int32
	index string
	amd64 string
	plain string
}

func newRegistry(t *testing.T) *registry {
	r := &registry{index: "sha256:" + strings.Repeat("1", 64), amd64: "sha256:" + strings.Repeat("2", 64),
		plain: "sha256:" + strings.Repeat("3", 64)}
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Query().Get("scope") == "" {
			http.Error(w, "scope", 400)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"token": "tok-" + req.URL.Query().Get("scope"), "expires_in": 300})
	})
	mux.HandleFunc("/v2/", func(w http.ResponseWriter, req *http.Request) {
		repo := strings.TrimPrefix(req.URL.Path, "/v2/")
		repo, tag, _ := strings.Cut(repo, "/manifests/")
		if !strings.HasPrefix(req.Header.Get("Authorization"), "Bearer tok-repository:"+repo+":pull") {
			w.Header().Set("WWW-Authenticate", `Bearer realm="`+r.srv.URL+`/token",service="test"`)
			w.WriteHeader(401)
			return
		}
		if req.Method == http.MethodHead {
			atomic.AddInt32(&r.heads, 1)
		}
		if repo == "org/private" { // Docker Hub style: unknown or private, even with a token
			w.WriteHeader(401)
			return
		}
		switch repo + ":" + tag {
		case "library/multi:" + r.amd64:
			w.Header().Set("Content-Type", "application/vnd.docker.distribution.manifest.v2+json")
			w.Header().Set("Docker-Content-Digest", r.amd64)
			if req.Method == http.MethodGet {
				json.NewEncoder(w).Encode(map[string]any{"config": map[string]string{"digest": cfgMulti}})
			}
		case "library/multi:1":
			w.Header().Set("Content-Type", "application/vnd.oci.image.index.v1+json")
			w.Header().Set("Docker-Content-Digest", r.index)
			if req.Method == http.MethodGet {
				json.NewEncoder(w).Encode(map[string]any{"manifests": []map[string]any{
					{"digest": "sha256:" + strings.Repeat("9", 64), "platform": map[string]string{"os": "linux", "architecture": "arm64"}},
					{"digest": r.amd64, "platform": map[string]string{"os": "linux", "architecture": "amd64"}}}})
			}
		case "org/plain:2":
			w.Header().Set("Content-Type", "application/vnd.docker.distribution.manifest.v2+json")
			w.Header().Set("Docker-Content-Digest", r.plain)
			if req.Method == http.MethodGet {
				json.NewEncoder(w).Encode(map[string]any{"config": map[string]string{"digest": cfgPlain}})
			}
		default:
			w.WriteHeader(404)
		}
	})
	r.srv = httptest.NewServer(mux)
	t.Cleanup(r.srv.Close)
	return r
}

func TestCheckerFlow(t *testing.T) {
	reg := newRegistry(t)
	host := strings.TrimPrefix(reg.srv.URL, "http://")
	old := "sha256:" + strings.Repeat("0", 64)
	infos := []model.ImageInfo{
		// multi-arch, RepoDigests holds the index digest → current
		{Container: "a", Project: "p1", Image: host + "/library/multi:1", RepoDigests: []string{host + "/library/multi@" + reg.index}, OS: "linux", Arch: "amd64", State: "running"},
		// multi-arch, RepoDigests holds the platform digest → current via index lookup
		{Container: "b", Project: "p1", Image: host + "/library/multi:1", RepoDigests: []string{host + "/library/multi@" + reg.amd64}, OS: "linux", Arch: "amd64", State: "running"},
		// plain image with an old digest → update
		{Container: "c", Project: "p2", Image: host + "/org/plain:2", RepoDigests: []string{host + "/org/plain@" + old}, OS: "linux", Arch: "amd64", State: "running"},
		// unknown tag → unknown
		{Container: "d", Image: host + "/org/plain:9", RepoDigests: []string{host + "/org/plain@" + old}, State: "running"},
		{Container: "e", Image: "ladebericht:latest", State: "running"},
		{Container: "f", Image: host + "/org/plain@" + old, RepoDigests: []string{host + "/org/plain@" + old}, State: "running"},
		{Container: "g", Image: "sha256:" + strings.Repeat("5", 64), State: "running"},
	}
	now := time.Unix(1795842000, 0)
	c := &Checker{Images: func(context.Context) ([]model.ImageInfo, error) { return infos, nil },
		Client: &Client{Scheme: "http", AllowPrivate: true}, StateFile: filepath.Join(t.TempDir(), "state.json"), Now: func() time.Time { return now }}
	if st := c.Status(context.Background()); st.Containers[0].Status != Pending {
		t.Fatalf("before check: %+v", st.Containers[0])
	}
	if err := c.Check(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	st := c.Status(context.Background())
	got := map[string]string{}
	for _, u := range st.Containers {
		got[u.Container] = u.Status
	}
	want := map[string]string{"a": Current, "b": Current, "c": Update, "d": Unknown, "e": Local, "f": Pinned, "g": Local}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: %s, want %s", k, got[k], v)
		}
	}
	if st.Counts[Update] != 1 || len(st.Stacks) != 2 || st.Stacks[1].Updates != 1 || st.LastCheck != now.Unix() {
		t.Fatalf("summary %+v", st)
	}
	det := c.Detections()
	if len(det) != 1 || det[0].Container != "c" || det[0].Digest != reg.plain {
		t.Fatalf("detections %+v", det)
	}
	// within the TTL nothing is asked again; the detection is not repeated
	heads := atomic.LoadInt32(&reg.heads)
	now = now.Add(2 * time.Hour)
	c.Check(context.Background(), false)
	if atomic.LoadInt32(&reg.heads) != heads+1 { // only the unknown one is retried after 1 h
		t.Fatalf("heads %d -> %d", heads, atomic.LoadInt32(&reg.heads))
	}
	if len(c.Detections()) != 1 {
		t.Fatal("detection repeated")
	}
	// state survives a restart
	c2 := &Checker{Images: c.Images, Client: &Client{Scheme: "http", AllowPrivate: true}, StateFile: c.StateFile, Now: c.Now}
	if st := c2.Status(context.Background()); st.Counts[Update] != 1 || len(c2.Detections()) != 1 {
		t.Fatalf("after reload %+v", st.Counts)
	}
	// after pulling the new image the update disappears
	infos[2].RepoDigests = []string{host + "/org/plain@" + reg.plain}
	now = now.Add(7 * time.Hour)
	c.Check(context.Background(), false)
	for _, u := range c.Status(context.Background()).Containers {
		if u.Container == "c" && (u.Status != Current || u.UpdateSince != 0) {
			t.Fatalf("after pull: %+v", u)
		}
	}
}

func TestUnreachableIsUnknown(t *testing.T) {
	c := &Checker{Images: func(context.Context) ([]model.ImageInfo, error) {
		return []model.ImageInfo{{Container: "x", Image: "127.0.0.1:1/a/b:1", RepoDigests: []string{"127.0.0.1:1/a/b@sha256:" + strings.Repeat("0", 64)}}}, nil
	}, Client: &Client{Scheme: "http", HTTP: &http.Client{Timeout: time.Second}}}
	if err := c.Check(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	u := c.Status(context.Background()).Containers[0]
	if u.Status != Unknown || !strings.Contains(u.Reason, "not reachable") {
		t.Fatalf("%+v", u)
	}
	if _, err := (&Client{Scheme: "http", AllowPrivate: true}).Head(context.Background(), Ref{Registry: "127.0.0.1:1", Repo: "a", Tag: "b"}); !errors.Is(err, ErrUnknown) {
		t.Fatal("network error not marked unknown")
	}
}

// Images without RepoDigests (docker load, local tag): compared by image ID.
func TestCheckerWithoutRepoDigests(t *testing.T) {
	reg := newRegistry(t)
	host := strings.TrimPrefix(reg.srv.URL, "http://")
	other := "sha256:" + strings.Repeat("e", 64)
	infos := []model.ImageInfo{
		{Container: "loaded-current", Image: host + "/library/multi:1", ImageID: cfgMulti, OS: "linux", Arch: "amd64"},
		{Container: "loaded-old", Image: host + "/org/plain:2", ImageID: other, OS: "linux", Arch: "amd64"},
		{Container: "containerd-store", Image: host + "/library/multi:1", ImageID: reg.index, OS: "linux", Arch: "amd64", Variant: ""},
		{Container: "built-here", Image: host + "/library/brother-scan:local", ImageID: other, OS: "linux", Arch: "amd64"},
		{Container: "private-or-unknown", Image: host + "/org/private:1", ImageID: other, OS: "linux", Arch: "amd64"},
		// retagged: RepoDigests of another repository → also by image ID
		{Container: "retagged", Image: host + "/org/plain:2", ImageID: cfgPlain, RepoDigests: []string{"elsewhere/x@sha256:" + strings.Repeat("7", 64)}, OS: "linux", Arch: "amd64"},
	}
	c := &Checker{Images: func(context.Context) ([]model.ImageInfo, error) { return infos, nil }, Client: &Client{Scheme: "http", AllowPrivate: true}}
	if err := c.Check(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"loaded-current": Current, "loaded-old": Update, "containerd-store": Current,
		"built-here": Local, "private-or-unknown": Local, "retagged": Current}
	for _, u := range c.Status(context.Background()).Containers {
		if u.Status != want[u.Container] {
			t.Errorf("%s: %s (%s), want %s", u.Container, u.Status, u.Reason, want[u.Container])
		}
		if u.Container == "loaded-old" && (u.Method != "image_id" || u.LocalDigest != other || u.UpdateSince == 0) {
			t.Errorf("loaded-old: %+v", u)
		}
	}
	if d := c.Detections(); len(d) != 1 || d[0].Container != "loaded-old" {
		t.Fatalf("detections %+v", d)
	}
}

func TestMigrateOldState(t *testing.T) {
	f := filepath.Join(t.TempDir(), "image-updates.json")
	old := `{"version":1,"last_check":1795800000,"refs":{"org/plain:2":{"remote":"sha256:3","checked":1795800000,"update_since":1795700000,"update_key":"sha256:0"}},"detections":[]}`
	if err := os.WriteFile(f, []byte(old), 0o640); err != nil {
		t.Fatal(err)
	}
	infos := []model.ImageInfo{{Container: "c", Image: "org/plain:2", RepoDigests: []string{"org/plain@sha256:0"}}}
	c := &Checker{Images: func(context.Context) ([]model.ImageInfo, error) { return infos, nil }, StateFile: f,
		Now: func() time.Time { return time.Unix(1795801000, 0) }}
	u := c.Status(context.Background()).Containers[0]
	if u.Status != Update || u.UpdateSince != 1795700000 {
		t.Fatalf("migrated: %+v", u)
	}
}
