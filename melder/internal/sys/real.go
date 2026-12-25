package sys

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// Limits for captured command output. journalctl and apt-get are the largest
// producers; everything beyond the limit is discarded.
const (
	maxStdout = 16 << 20
	maxStderr = 16 << 10
)

// Real is the System of the running machine.
type Real struct {
	// Isolate lists programs that are started via "systemd-run --scope" in
	// their own transient unit, so that their memory (apt-get's package
	// cache, journalctl's page cache) is not charged to the service's
	// MemoryMax.
	Isolate map[string]bool
}

// IsolatedCommand wraps a command line for "systemd-run --scope". The
// program keeps the sandbox of the service (same namespaces) but gets its
// own cgroup with a generous memory limit.
func IsolatedCommand(name string, args []string) (string, []string) {
	return "systemd-run", append([]string{"--scope", "--quiet", "--collect",
		"--property=MemoryMax=512M", "--description=nasmelder: " + name, "--", name}, args...)
}

// cmdEnv is the environment for child processes: C locale (stable output for
// parsers), a PATH that includes the sbin directories and no pager.
var cmdEnv = []string{
	"LC_ALL=C",
	"LANG=C",
	"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
	"SYSTEMD_PAGER=",
	"PAGER=cat",
	"SYSTEMD_COLORS=0",
}

// limitedBuffer stores at most max bytes and silently drops the rest, so a
// runaway command cannot exhaust the 64 MB memory limit of the service.
type limitedBuffer struct {
	buf bytes.Buffer
	max int
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if room := l.max - l.buf.Len(); room > 0 {
		if len(p) > room {
			l.buf.Write(p[:room])
		} else {
			l.buf.Write(p)
		}
	}
	return len(p), nil
}

func (r Real) Run(ctx context.Context, name string, args ...string) (Output, error) {
	path, err := exec.LookPath(name)
	if err != nil {
		return Output{}, fmt.Errorf("%s: %w", name, ErrNotFound)
	}
	if r.Isolate[name] {
		var wrapper string
		wrapper, args = IsolatedCommand(path, args)
		if path, err = exec.LookPath(wrapper); err != nil {
			return Output{}, fmt.Errorf("%s: %w", wrapper, ErrNotFound)
		}
	}
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = cmdEnv
	cmd.Stdin = nil
	stdout := &limitedBuffer{max: maxStdout}
	stderr := &limitedBuffer{max: maxStderr}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	cmd.WaitDelay = 5 * time.Second
	err = cmd.Run()
	out := Output{Stdout: stdout.buf.Bytes(), Stderr: strings.TrimSpace(stderr.buf.String())}
	var exitErr *exec.ExitError
	switch {
	case err == nil:
	case ctx.Err() != nil:
		return out, fmt.Errorf("%s: timed out (%w)", name, ctx.Err())
	case errors.As(err, &exitErr):
		out.ExitCode = exitErr.ExitCode()
		if out.ExitCode < 0 { // killed by a signal
			return out, fmt.Errorf("%s: %v", name, err)
		}
	default:
		return out, fmt.Errorf("%s: %w", name, err)
	}
	return out, nil
}

func (Real) ReadFile(path string) ([]byte, error)       { return os.ReadFile(path) }
func (Real) ReadDir(path string) ([]fs.DirEntry, error) { return os.ReadDir(path) }
func (Real) Stat(path string) (fs.FileInfo, error)      { return os.Stat(path) }
func (Real) EvalSymlinks(path string) (string, error)   { return filepath.EvalSymlinks(path) }
func (Real) Now() time.Time                             { return time.Now() }

func (Real) Statfs(path string) (Usage, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return Usage{}, err
	}
	bs := uint64(st.Bsize)
	return Usage{Total: st.Blocks * bs, Free: st.Bfree * bs, Avail: st.Bavail * bs}, nil
}

func (Real) DockerPost(ctx context.Context, socket, path string) error {
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socket)
		},
		DisableKeepAlives: true,
	}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 60 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://docker"+path, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusNotModified {
		return nil
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	var msg struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(body, &msg) == nil && msg.Message != "" {
		return errors.New(msg.Message)
	}
	return fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
}

func (Real) DockerGet(ctx context.Context, socket, path string) ([]byte, error) {
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socket)
		},
		DisableKeepAlives: true,
	}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 20 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker"+path, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxStdout))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Docker-API %s: HTTP %d: %s", path, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return body, nil
}
