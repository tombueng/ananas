package hosting

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"nasportal/internal/docker"
	"nasportal/internal/model"
)

// Unit is one compose project of a site slot.
type Unit struct {
	Project string
	Dir     string // folder of the compose file (root-owned)
	File    string // compose file name inside Dir
	Compose string // the content (fake engines read it)
}

// Usage is what a site uses right now (sum over its containers).
type Usage struct {
	CPUPercent float64 `json:"cpu_percent"`
	MemMB      float64 `json:"mem_mb"`
	MemLimitMB float64 `json:"mem_limit_mb"`
	NetRx      int64   `json:"net_rx"`
	NetTx      int64   `json:"net_tx"`
	PIDs       int     `json:"pids"`
	// At is when the sample was taken (unix seconds).
	At int64 `json:"at"`
}

// Engine is the container side: the real one talks to Docker, tests use a fake.
type Engine interface {
	EnsureNetwork(ctx context.Context, name string) error
	// EnsureInternalNetwork is EnsureNetwork for a network without a route to the outside (database network).
	EnsureInternalNetwork(ctx context.Context, name string) error
	RemoveNetwork(ctx context.Context, name string) error
	// NetworkExists tells whether the network exists.
	NetworkExists(ctx context.Context, name string) bool
	// ConnectNetwork attaches a running or stopped container to a network without recreating it
	// (connections stay open); it is not an error when the container is already attached.
	ConnectNetwork(ctx context.Context, container, network string) error
	// DisconnectNetwork detaches a container; it is not an error when it was not attached or does not exist.
	DisconnectNetwork(ctx context.Context, container, network string) error
	Pull(ctx context.Context, u Unit) error
	Up(ctx context.Context, u Unit) error
	Down(ctx context.Context, u Unit) error
	Stop(ctx context.Context, u Unit) error
	Restart(ctx context.Context, u Unit) error
	// Containers lists all containers whose name starts with "ws-".
	Containers(ctx context.Context) ([]model.Container, error)
	// ImageIDs resolves image references to local image IDs (missing ones are left out).
	ImageIDs(ctx context.Context, refs []string) (map[string]string, error)
	Stats(ctx context.Context, name string) (Usage, error)
	Logs(ctx context.Context, name string, tail int) ([]string, error)
	// Exec runs argv inside the running container (never on the host); it returns the
	// combined output and the exit code. An error means the command could not be started
	// (no such container, Docker down), not that it exited with a non-zero code.
	Exec(ctx context.Context, container string, argv []string) (ExecResult, error)
	// ExecWith is Exec with environment variables (passed by name on the command line, the value only
	// through the environment of the docker client, so it never shows up in a process list), data for
	// standard input and an optional writer for standard output (a dump).
	ExecWith(ctx context.Context, container string, argv []string, o ExecOpts) (ExecResult, error)
}

// ExecOpts are the extras of Engine.ExecWith.
type ExecOpts struct {
	Env   map[string]string
	Stdin string
	// Stdout, when set, receives the standard output; the result then only holds standard error.
	Stdout io.Writer
}

// ExecResult is the outcome of Engine.Exec.
type ExecResult struct {
	Output   string
	ExitCode int
}

// DockerEngine drives docker and docker compose.
type DockerEngine struct {
	Compose []string // ["docker", "compose"]
	Docker  *docker.Client
	Env     []string
	// Timeout of one command (image pulls take a while); 0 = 20 minutes.
	Timeout time.Duration
}

func (e *DockerEngine) run(ctx context.Context, dir string, args ...string) (string, error) {
	to := e.Timeout
	if to == 0 {
		to = 20 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, to)
	defer cancel()
	c := exec.CommandContext(ctx, args[0], args[1:]...)
	c.Dir = dir
	c.Env = e.Env
	var out bytes.Buffer
	c.Stdout, c.Stderr = &out, &out
	err := c.Run()
	s := strings.TrimSpace(out.String())
	if len(s) > 8000 {
		s = s[len(s)-8000:]
	}
	if err != nil {
		return s, fmt.Errorf("%s: %w: %s", strings.Join(args[:min(len(args), 4)], " "), err, lastLines(s, 5))
	}
	return s, nil
}

func lastLines(s string, n int) string {
	l := strings.Split(s, "\n")
	if len(l) > n {
		l = l[len(l)-n:]
	}
	return strings.Join(l, " | ")
}

func (e *DockerEngine) compose(u Unit, args ...string) []string {
	a := append([]string{}, e.Compose...)
	a = append(a, "-p", u.Project, "-f", filepath.Join(u.Dir, u.File))
	return append(a, args...)
}

func (e *DockerEngine) EnsureNetwork(ctx context.Context, name string) error {
	if _, err := e.run(ctx, "", "docker", "network", "inspect", name); err == nil {
		return nil
	}
	_, err := e.run(ctx, "", "docker", "network", "create", "--driver", "bridge", "--label", "nasportal.hosting=1", name)
	return err
}

func (e *DockerEngine) EnsureInternalNetwork(ctx context.Context, name string) error {
	if _, err := e.run(ctx, "", "docker", "network", "inspect", name); err == nil {
		return nil
	}
	_, err := e.run(ctx, "", "docker", "network", "create", "--driver", "bridge", "--internal", "--label", "nasportal.hosting=1", name)
	return err
}

func (e *DockerEngine) RemoveNetwork(ctx context.Context, name string) error {
	out, err := e.run(ctx, "", "docker", "network", "rm", name)
	if err != nil && strings.Contains(strings.ToLower(out), "not found") {
		return nil
	}
	return err
}

func (e *DockerEngine) NetworkExists(ctx context.Context, name string) bool {
	_, err := e.run(ctx, "", "docker", "network", "inspect", name)
	return err == nil
}

func (e *DockerEngine) ConnectNetwork(ctx context.Context, container, network string) error {
	out, err := e.run(ctx, "", "docker", "network", "connect", network, container)
	if err != nil && strings.Contains(strings.ToLower(out), "already exists") {
		return nil
	}
	return err
}

func (e *DockerEngine) DisconnectNetwork(ctx context.Context, container, network string) error {
	out, err := e.run(ctx, "", "docker", "network", "disconnect", network, container)
	if err != nil {
		l := strings.ToLower(out)
		if strings.Contains(l, "is not connected") || strings.Contains(l, "no such") || strings.Contains(l, "not found") {
			return nil
		}
	}
	return err
}

func (e *DockerEngine) Pull(ctx context.Context, u Unit) error {
	_, err := e.run(ctx, u.Dir, e.compose(u, "pull", "--quiet")...)
	return err
}

func (e *DockerEngine) Up(ctx context.Context, u Unit) error {
	args := []string{"up", "-d", "--remove-orphans", "--pull", "missing"}
	// a unit with a build section (the SFTP container) builds its small image; the layer cache makes a
	// repeated build quick
	if strings.Contains(u.Compose, `"build"`) {
		args = append(args, "--build")
	} else if b, err := os.ReadFile(filepath.Join(u.Dir, u.File)); u.Compose == "" && err == nil && strings.Contains(string(b), `"build"`) {
		args = append(args, "--build")
	}
	_, err := e.run(ctx, u.Dir, e.compose(u, args...)...)
	return err
}

func (e *DockerEngine) Down(ctx context.Context, u Unit) error {
	if _, err := os.Stat(filepath.Join(u.Dir, u.File)); err == nil {
		_, err := e.run(ctx, u.Dir, e.compose(u, "down", "--remove-orphans", "--timeout", "20")...)
		return err
	}
	// no compose file any more: remove by name
	for _, n := range []string{u.Project, u.Project + "-php"} {
		if _, err := e.run(ctx, "", "docker", "rm", "-f", n); err != nil && !strings.Contains(err.Error(), "No such container") {
			return err
		}
	}
	return nil
}

func (e *DockerEngine) Stop(ctx context.Context, u Unit) error {
	_, err := e.run(ctx, u.Dir, e.compose(u, "stop", "--timeout", "20")...)
	return err
}

func (e *DockerEngine) Restart(ctx context.Context, u Unit) error {
	_, err := e.run(ctx, u.Dir, e.compose(u, "restart", "--timeout", "20")...)
	return err
}

func (e *DockerEngine) Containers(ctx context.Context) ([]model.Container, error) {
	all, err := e.Docker.List(ctx)
	if err != nil {
		return nil, err
	}
	out := []model.Container{}
	for _, c := range all {
		if strings.HasPrefix(c.Name, "ws-") {
			out = append(out, c)
		}
	}
	return out, nil
}

func (e *DockerEngine) ImageIDs(ctx context.Context, refs []string) (map[string]string, error) {
	out := map[string]string{}
	for _, r := range refs {
		if !ValidImage(r) {
			return nil, model.Errorf(model.KindInvalid, "invalid image reference %q", r)
		}
		s, err := e.run(ctx, "", "docker", "image", "inspect", "--format", "{{.Id}}", r)
		if err == nil && strings.HasPrefix(s, "sha256:") {
			out[r] = s
		}
	}
	return out, nil
}

func (e *DockerEngine) Stats(ctx context.Context, name string) (Usage, error) {
	st, err := e.Docker.Stats(ctx, name)
	if err != nil {
		return Usage{}, err
	}
	return Usage{CPUPercent: st.CPUPercent, MemMB: float64(st.MemBytes) / (1 << 20), MemLimitMB: float64(st.MemLimit) / (1 << 20),
		NetRx: st.NetRx, NetTx: st.NetTx, PIDs: st.PIDs, At: time.Now().Unix()}, nil
}

func (e *DockerEngine) Logs(ctx context.Context, name string, tail int) ([]string, error) {
	return e.Docker.Logs(ctx, name, tail)
}

// execOutputMax is how much output of a command is kept (the end of it).
const execOutputMax = 64 << 10

// Exec runs "docker exec <container> argv..." (argv is passed as separate arguments, no host shell).
func (e *DockerEngine) Exec(ctx context.Context, container string, argv []string) (ExecResult, error) {
	return e.ExecWith(ctx, container, argv, ExecOpts{})
}

var envNameRe = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)

// ExecWith: see Engine. Values of o.Env travel in the environment of the docker client ("-e NAME" without
// a value takes it from there), the standard input is fed through a pipe.
func (e *DockerEngine) ExecWith(ctx context.Context, container string, argv []string, o ExecOpts) (ExecResult, error) {
	if !validContainerName(container) {
		return ExecResult{}, model.Errorf(model.KindInvalid, "invalid container name %q", container)
	}
	to := e.Timeout
	if to == 0 {
		to = 20 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, to)
	defer cancel()
	args := []string{"exec"}
	if o.Stdin != "" {
		args = append(args, "-i")
	}
	env := append([]string(nil), e.Env...)
	keys := make([]string, 0, len(o.Env))
	for k := range o.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if !envNameRe.MatchString(k) {
			return ExecResult{}, model.Errorf(model.KindInvalid, "invalid variable name %q", k)
		}
		args = append(args, "-e", k)
		env = append(env, k+"="+o.Env[k])
	}
	args = append(append(args, container), argv...)
	c := exec.CommandContext(ctx, "docker", args...)
	c.Env = env
	if o.Stdin != "" {
		c.Stdin = strings.NewReader(o.Stdin)
	}
	var out limitedBuffer
	c.Stdout, c.Stderr = &out, &out
	if o.Stdout != nil {
		c.Stdout = o.Stdout
	}
	err := c.Run()
	res := ExecResult{Output: out.String()}
	if err == nil {
		return res, nil
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) && ctx.Err() == nil {
		res.ExitCode = ee.ExitCode()
		// 125/126/127 come from docker itself when the container is missing or not running
		if res.ExitCode == 125 || (res.ExitCode == 126 && strings.Contains(res.Output, "Error response")) {
			return res, model.Errorf(model.KindUnavailable, "docker exec: %s", lastLines(strings.TrimSpace(res.Output), 3))
		}
		return res, nil
	}
	if ctx.Err() != nil {
		return res, ctx.Err()
	}
	return res, err
}

func validContainerName(n string) bool {
	if n == "" || len(n) > 128 {
		return false
	}
	for _, r := range n {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.') {
			return false
		}
	}
	return n[0] != '-'
}

// limitedBuffer keeps the last execOutputMax bytes written to it.
type limitedBuffer struct{ b []byte }

func (l *limitedBuffer) Write(p []byte) (int, error) {
	l.b = append(l.b, p...)
	if len(l.b) > execOutputMax*2 {
		l.b = append([]byte(nil), l.b[len(l.b)-execOutputMax:]...)
	}
	return len(p), nil
}

func (l *limitedBuffer) String() string {
	b := l.b
	if len(b) > execOutputMax {
		b = b[len(b)-execOutputMax:]
	}
	return string(b)
}
