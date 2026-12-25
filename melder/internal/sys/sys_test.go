package sys

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRealRun(t *testing.T) {
	r := Real{}
	out, err := r.Run(context.Background(), "sh", "-c", "echo $LC_ALL; echo fehler >&2; exit 3")
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(out.Stdout)) != "C" || out.Stderr != "fehler" || out.ExitCode != 3 {
		t.Errorf("%+v", out)
	}
	if _, err := r.Run(context.Background(), "gibt-es-nicht-nasmelder"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing program: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := r.Run(ctx, "sleep", "5"); err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Errorf("timeout: %v", err)
	}
}

func TestLimitedBuffer(t *testing.T) {
	b := &limitedBuffer{max: 5}
	n, _ := b.Write([]byte("abc"))
	b.Write([]byte("defgh"))
	if n != 3 || b.buf.String() != "abcde" {
		t.Errorf("%q", b.buf.String())
	}
}

func TestRealStatfsAndFiles(t *testing.T) {
	u, err := Real{}.Statfs("/")
	if err != nil || u.Total == 0 || u.UsedPercent() <= 0 || u.UsedPercent() > 100 {
		t.Errorf("statfs: %+v %v", u, err)
	}
	if _, err := (Real{}).ReadFile("/nonexistent/x"); !errors.Is(err, fs.ErrNotExist) {
		t.Error(err)
	}
}

func TestRealDockerGet(t *testing.T) {
	dir, err := os.MkdirTemp("", "d")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "docker.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/containers/json" && r.URL.Query().Get("all") == "1" {
			w.Write([]byte(`[]`))
			return
		}
		http.Error(w, `{"message":"page not found"}`, http.StatusNotFound)
	})}
	go srv.Serve(ln)
	defer srv.Close()
	b, err := Real{}.DockerGet(context.Background(), sock, "/containers/json?all=1")
	if err != nil || string(b) != "[]" {
		t.Errorf("%q %v", b, err)
	}
	if _, err := (Real{}).DockerGet(context.Background(), sock, "/nope"); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("404: %v", err)
	}
	if _, err := (Real{}).DockerGet(context.Background(), filepath.Join(dir, "fehlt.sock"), "/x"); err == nil {
		t.Error("missing socket")
	}
}

func TestFake(t *testing.T) {
	f, err := LoadFake("../../testdata")
	if err != nil {
		t.Fatal(err)
	}
	if f.Now().IsZero() || f.Now().Format(time.RFC3339) != "2026-11-28T10:00:00+01:00" {
		t.Errorf("now %v", f.Now())
	}
	out, err := f.Run(context.Background(), "virsh", "-c", "qemu:///system", "list", "--all", "--name")
	if err != nil || string(out.Stdout) != "homeassistant\n\n" {
		t.Errorf("%q %v", out.Stdout, err)
	}
	if _, err := f.Run(context.Background(), "rm", "-rf", "/"); err == nil {
		t.Error("unknown command accepted")
	}
	if len(f.Calls()) != 2 {
		t.Errorf("calls %v", f.Calls())
	}
	st, err := f.Stat("/volume1/.snapshots/homes.20261128T0900")
	if err != nil || !st.IsDir() {
		t.Errorf("entry of listed dir: %v %v", st, err)
	}
	st, err = f.Stat("/run/reboot-required")
	if err != nil || st.ModTime().Hour() != 6 {
		t.Errorf("mtime: %v %v", st, err)
	}
	if _, err := f.Stat("/nichts"); !errors.Is(err, fs.ErrNotExist) {
		t.Error(err)
	}
	es, err := f.ReadDir("/var/lib/apt/lists")
	if err != nil || len(es) != 7 || es[0].Name() != "auxfiles" || !es[0].IsDir() {
		t.Errorf("readdir: %v %v", es, err)
	}
	if _, err := f.DockerGet(context.Background(), "/var/run/docker.sock", "/containers/json?all=1"); err != nil {
		t.Error(err)
	}
	empty := &Fake{}
	if _, err := empty.DockerGet(context.Background(), "/s", "/x"); err == nil {
		t.Error("docker without data")
	}
	bad := t.TempDir()
	os.WriteFile(filepath.Join(bad, "system.toml"), []byte("now = 2026-11-28T10:00:00Z\nunbekannt = 1\n"), 0o644)
	if _, err := LoadFake(bad); err == nil || !strings.Contains(err.Error(), "unknown key") {
		t.Errorf("unknown key: %v", err)
	}
}

func TestIsolatedCommand(t *testing.T) {
	name, args := IsolatedCommand("/usr/bin/apt-get", []string{"-s", "dist-upgrade"})
	got := name + " " + strings.Join(args, " ")
	want := "systemd-run --scope --quiet --collect --property=MemoryMax=512M --description=nasmelder: /usr/bin/apt-get -- /usr/bin/apt-get -s dist-upgrade"
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	// A missing program is reported as missing even when isolated.
	r := Real{Isolate: map[string]bool{"gibt-es-nicht-nasmelder": true}}
	if _, err := r.Run(context.Background(), "gibt-es-nicht-nasmelder"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing isolated program: %v", err)
	}
}

func TestEvalSymlinks(t *testing.T) {
	f := &Fake{Links: map[string]string{"/volume1": "/srv/dev-disk-by-uuid-abc", "/srv/rel": "dev-disk-by-uuid-abc", "/kaputt": "", "/a": "/b", "/b": "/a"},
		Usage: map[string]FakeUsage{"/srv/dev-disk-by-uuid-abc": {Total: 1}},
		Dirs:  map[string][]string{"/srv/dev-disk-by-uuid-abc/.snapshots": {"x/"}}}
	for in, want := range map[string]string{"/volume1": "/srv/dev-disk-by-uuid-abc", "/volume1/share/": "/srv/dev-disk-by-uuid-abc/share",
		"/srv/rel/x": "/srv/dev-disk-by-uuid-abc/x", "/": "/", "/etc": "/etc"} {
		if got, err := f.EvalSymlinks(in); err != nil || got != want {
			t.Errorf("%s → %q %v, want %q", in, got, err, want)
		}
	}
	if _, err := f.EvalSymlinks("/kaputt/x"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("dangling: %v", err)
	}
	if _, err := f.EvalSymlinks("/a"); err == nil {
		t.Error("loop not detected")
	}
	// Recorded data is found under the link name as well.
	if u, err := f.Statfs("/volume1"); err != nil || u.Total != 1 {
		t.Errorf("statfs via link: %v %v", u, err)
	}
	if es, err := f.ReadDir("/volume1/.snapshots"); err != nil || len(es) != 1 {
		t.Errorf("readdir via link: %v %v", es, err)
	}

	dir, err := os.MkdirTemp("", "l")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	os.Mkdir(filepath.Join(dir, "ziel"), 0o755)
	os.Symlink(filepath.Join(dir, "ziel"), filepath.Join(dir, "volume1"))
	if got, err := (Real{}).EvalSymlinks(filepath.Join(dir, "volume1")); err != nil || got != filepath.Join(dir, "ziel") {
		t.Errorf("real: %q %v", got, err)
	}
}
