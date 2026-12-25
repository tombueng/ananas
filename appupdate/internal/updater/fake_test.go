package updater

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"ananas-appupdate/internal/registry"
)

// fakeHost imitates docker, docker compose and btrfs. The commands are
// parsed as the real tool would receive them, so wrong arguments fail.
type fakeHost struct {
	t  *testing.T
	mu sync.Mutex

	containers []*Container
	images     map[string]*Image // by ID
	tags       map[string]string // ref → ID
	remote     map[string]fakeRemote
	mounts     map[string][]Mount // "project/service"
	broken     map[string]bool    // image ID → containers crash
	failPull   bool
	failSnap   bool
	failUp     int    // number of failing "up" calls
	upText     string // error text of a failing "up" (default "up failed")
	calls      []string
	onUp       func(project, service, image string)
	snapshots  []string
	seq        int
}

type fakeRemote struct {
	ID, Digest string
	Created    time.Time
	Env        []string
}

func newFake(t *testing.T) *fakeHost {
	return &fakeHost{t: t, images: map[string]*Image{}, tags: map[string]string{}, remote: map[string]fakeRemote{},
		mounts: map[string][]Mount{}, broken: map[string]bool{}}
}

// local adds an image that is already present.
func (f *fakeHost) local(ref, id, digest string, env ...string) {
	img := &Image{ID: id}
	img.Config.Env = env
	if digest != "" {
		img.RepoDigests = []string{strings.Split(ref, ":")[0] + "@" + digest}
	}
	f.images[id] = img
	f.tags[ref] = id
}

func (f *fakeHost) called(substr string) int {
	n := 0
	for _, c := range f.calls {
		if strings.Contains(c, substr) {
			n++
		}
	}
	return n
}

type fakeService struct {
	image string
	build bool
}

var (
	svcRe   = regexp.MustCompile(`^  ([A-Za-z0-9_-]+):\s*$`)
	imageRe = regexp.MustCompile(`^    image:\s*(\S+)`)
)

func readCompose(files []string) map[string]*fakeService {
	out := map[string]*fakeService{}
	for _, file := range files {
		b, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		var cur *fakeService
		for _, l := range strings.Split(string(b), "\n") {
			if m := svcRe.FindStringSubmatch(l); m != nil {
				if out[m[1]] == nil {
					out[m[1]] = &fakeService{}
				}
				cur = out[m[1]]
			} else if m := imageRe.FindStringSubmatch(l); m != nil && cur != nil {
				cur.image = m[1]
			} else if strings.HasPrefix(l, "    build:") && cur != nil {
				cur.build = true
			}
		}
	}
	return out
}

func (f *fakeHost) exec(ctx context.Context, argv ...string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, strings.Join(argv, " "))
	switch argv[0] {
	case "cp":
		return RealExec(ctx, argv...)
	case "btrfs":
		return f.btrfs(argv[1:])
	case "docker":
		return f.docker(argv[1:])
	}
	return nil, fmt.Errorf("unexpected command %v", argv)
}

func (f *fakeHost) btrfs(a []string) ([]byte, error) {
	switch {
	case len(a) == 5 && a[0] == "subvolume" && a[1] == "snapshot" && a[2] == "-r":
		if f.failSnap {
			return nil, fmt.Errorf("btrfs: no space left")
		}
		if _, err := os.Stat(a[4]); err == nil {
			return nil, fmt.Errorf("exists: %s", a[4])
		}
		f.snapshots = append(f.snapshots, a[4])
		return RealExec(context.Background(), "cp", "-a", a[3], a[4])
	case len(a) == 3 && a[0] == "subvolume" && a[1] == "delete":
		return nil, os.RemoveAll(a[2])
	}
	return nil, fmt.Errorf("unexpected btrfs %v", a)
}

func (f *fakeHost) docker(a []string) ([]byte, error) {
	switch a[0] {
	case "ps":
		var ids []string
		proj := ""
		for i, x := range a {
			if x == "--filter" {
				proj = strings.TrimPrefix(a[i+1], "label=com.docker.compose.project=")
			}
		}
		for _, c := range f.containers {
			if proj == "" || c.Project() == proj {
				ids = append(ids, c.ID)
			}
		}
		return []byte(strings.Join(ids, "\n")), nil
	case "inspect":
		var out []Container
		for _, id := range a[3:] {
			for _, c := range f.containers {
				if c.ID == id {
					out = append(out, *c)
				}
			}
		}
		return json.Marshal(out)
	case "image":
		switch a[1] {
		case "inspect":
			id := a[2]
			if v, ok := f.tags[a[2]]; ok {
				id = v
			}
			img, ok := f.images[id]
			if !ok {
				return nil, fmt.Errorf("No such image: %s", a[2])
			}
			return json.Marshal([]*Image{img})
		case "tag":
			id, ok := f.tags[a[2]]
			if !ok {
				if _, ok2 := f.images[a[2]]; !ok2 {
					return nil, fmt.Errorf("No such image: %s", a[2])
				}
				id = a[2]
			}
			f.tags[a[3]] = id
			return nil, nil
		case "rm":
			delete(f.tags, a[2])
			return nil, nil
		}
	case "compose":
		return f.compose(a[1:])
	}
	return nil, fmt.Errorf("unexpected docker %v", a)
}

func (f *fakeHost) compose(a []string) ([]byte, error) {
	var project string
	var files []string
	i := 0
	for ; i < len(a); i += 2 {
		switch a[i] {
		case "-p":
			project = a[i+1]
		case "--project-directory", "--env-file":
		case "-f":
			files = append(files, a[i+1])
		default:
			goto done
		}
	}
done:
	cmd, rest := a[i], a[i+1:]
	defs := readCompose(files)
	switch cmd {
	case "config":
		m := map[string]map[string]any{}
		for n, s := range defs {
			m[n] = map[string]any{"image": s.image}
			if s.build {
				m[n]["build"] = map[string]any{"context": "."}
			}
		}
		return json.Marshal(map[string]any{"name": project, "services": m})
	case "pull":
		if f.failPull {
			return nil, fmt.Errorf("pull access denied")
		}
		for _, svc := range rest[1:] {
			r, ok := f.remote[defs[svc].image]
			if !ok {
				return nil, fmt.Errorf("manifest unknown: %s", defs[svc].image)
			}
			if _, ok := f.images[r.ID]; !ok {
				img := &Image{ID: r.ID}
				img.Config.Env = r.Env
				f.images[r.ID] = img
			}
			f.images[r.ID].RepoDigests = append(f.images[r.ID].RepoDigests, strings.Split(defs[svc].image, ":")[0]+"@"+r.Digest)
			f.tags[defs[svc].image] = r.ID
		}
		return nil, nil
	case "stop":
		for _, c := range f.containers {
			if c.Project() == project {
				c.State.Status = "exited"
			}
		}
		return nil, nil
	case "start":
		for _, svc := range rest {
			for _, c := range f.containers {
				if c.Project() == project && c.Service() == svc {
					f.behave(c)
				}
			}
		}
		return nil, nil
	case "up":
		if f.failUp > 0 {
			f.failUp--
			if f.upText != "" {
				return nil, fmt.Errorf("%s", f.upText)
			}
			return nil, fmt.Errorf("up failed")
		}
		force := false
		var svcs []string
		for _, x := range rest {
			switch {
			case x == "--force-recreate":
				force = true
			case strings.HasPrefix(x, "-") || x == "never":
			default:
				svcs = append(svcs, x)
			}
		}
		for _, svc := range svcs {
			id, ok := f.tags[defs[svc].image]
			if !ok {
				return nil, fmt.Errorf("image %s not found", defs[svc].image)
			}
			var cur *Container
			for _, c := range f.containers {
				if c.Project() == project && c.Service() == svc {
					cur = c
				}
			}
			if cur != nil && cur.Image == id && !force {
				f.behave(cur)
				continue
			}
			if cur == nil {
				f.seq++
				cur = &Container{ID: fmt.Sprintf("c%03d", f.seq), Name: "/" + project + "-" + svc + "-1"}
				cur.Config.Labels = map[string]string{"com.docker.compose.project": project, "com.docker.compose.service": svc}
				f.containers = append(f.containers, cur)
			}
			cur.Image, cur.Config.Image, cur.RestartCount = id, defs[svc].image, 0
			cur.Mounts = f.mounts[project+"/"+svc]
			if f.onUp != nil {
				f.onUp(project, svc, id)
			}
			f.behave(cur)
		}
		return nil, nil
	}
	return nil, fmt.Errorf("unexpected compose %v", a)
}

func (f *fakeHost) behave(c *Container) {
	if f.broken[c.Image] {
		c.State.Status = "running"
		c.State.Health = &struct{ Status string }{"unhealthy"}
		return
	}
	c.State.Status, c.State.Health = "running", &struct{ Status string }{"healthy"}
}

// addContainer creates a running container of a project.
func (f *fakeHost) addContainer(project, service, ref string, mounts ...Mount) {
	f.seq++
	c := &Container{ID: fmt.Sprintf("c%03d", f.seq), Name: "/" + project + "-" + service + "-1", Image: f.tags[ref]}
	c.Config.Image = ref
	c.Config.Labels = map[string]string{"com.docker.compose.project": project, "com.docker.compose.service": service}
	c.Mounts = mounts
	f.mounts[project+"/"+service] = mounts
	f.behave(c)
	f.containers = append(f.containers, c)
}

func (f *fakeHost) container(project, service string) Container {
	for _, c := range f.containers {
		if c.Project() == project && c.Service() == service {
			return *c
		}
	}
	f.t.Fatalf("no container %s/%s", project, service)
	return Container{}
}

// fakeFS: everything below root is one btrfs subvolume "docker" on the mount "volume1".
type fakeFS struct {
	root   string
	noBtrf bool
}

func (f fakeFS) Subvolume(p string) (string, error) {
	if f.noBtrf || !under(p, f.root) {
		return "", fmt.Errorf("%s liegt nicht auf Btrfs", p)
	}
	return f.root, nil
}
func (f fakeFS) MountPoint(string) (string, error) { return filepath.Dir(f.root), nil }
func (f fakeFS) CheckInside(string) error          { return nil }

type fakeRegistry struct {
	h *fakeHost
}

func (r fakeRegistry) Digest(_ context.Context, ref string) (string, error) {
	x, ok := r.h.remote[ref]
	if !ok {
		return "", fmt.Errorf("manifest unknown")
	}
	return x.Digest, nil
}

func (r fakeRegistry) Inspect(_ context.Context, ref, _ string) (registry.Info, error) {
	x, ok := r.h.remote[ref]
	if !ok {
		return registry.Info{}, fmt.Errorf("manifest unknown")
	}
	return registry.Info{Digest: x.Digest, Created: x.Created}, nil
}

// chronik is a fake event receiver on a Unix socket.
type chronik struct {
	mu     sync.Mutex
	Events []Event
	fail   bool
}

func startChronik(t *testing.T, dir string) (*chronik, string) {
	c := &chronik{}
	sock := filepath.Join(dir, "api.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.mu.Lock()
		defer c.mu.Unlock()
		var e Event
		if r.URL.Path != "/v1/events" || r.Method != "POST" || json.NewDecoder(r.Body).Decode(&e) != nil || c.fail {
			http.Error(w, `{"error":"no"}`, 500)
			return
		}
		c.Events = append(c.Events, e)
		w.WriteHeader(201)
	})}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
	return c, sock
}

func (c *chronik) results() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var s []string
	for _, e := range c.Events {
		s = append(s, e.Data.Name+"/"+e.Data.Service+":"+e.Data.Result)
	}
	return strings.Join(s, ",")
}

var _ = exec.Command
