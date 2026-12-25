// Package jobs runs long actions (apt upgrade, recursive ACLs, compose pull …)
// in the background and keeps their output for the live log in the browser.
package jobs

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"nasportal/internal/model"
)

// Runner does the work and reports output lines through emit.
type Runner func(ctx context.Context, emit func(string)) error

const (
	maxLines = 5000
	maxJobs  = 60
	// MaxDuration ends a job that hangs.
	MaxDuration = 6 * time.Hour
)

type job struct {
	mu    sync.Mutex
	info  model.JobInfo
	lock  string
	base  int // number of lines dropped from the front
	lines []string
	log   *os.File
	done  chan struct{}
}

// Manager keeps the jobs of this process.
type Manager struct {
	Dir   string // optional: every job's output is also written to <Dir>/<id>.log
	mu    sync.Mutex
	jobs  map[string]*job
	order []string
	locks map[string]string
}

func NewManager(dir string) *Manager {
	return &Manager{Dir: dir, jobs: map[string]*job{}, locks: map[string]string{}}
}

func newID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return time.Now().Format("20060102-150405-") + hex.EncodeToString(b)
}

// Start begins a job. lock ("" = none) prevents two jobs on the same thing.
func (m *Manager) Start(kind, title, lock, user string, run Runner) (model.JobInfo, error) {
	m.mu.Lock()
	if lock != "" {
		if other, busy := m.locks[lock]; busy {
			m.mu.Unlock()
			return model.JobInfo{}, model.Errorf(model.KindBusy, "another job is still running for this (%s)", other)
		}
	}
	j := &job{info: model.JobInfo{ID: newID(), Kind: kind, Title: title, User: user, State: "running",
		Started: time.Now().Unix()}, lock: lock, done: make(chan struct{})}
	if lock != "" {
		m.locks[lock] = j.info.ID
	}
	m.jobs[j.info.ID] = j
	m.order = append(m.order, j.info.ID)
	m.gcLocked()
	m.mu.Unlock()

	if m.Dir != "" {
		if err := os.MkdirAll(m.Dir, 0o750); err == nil {
			j.log, _ = os.OpenFile(filepath.Join(m.Dir, j.info.ID+".log"), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o640)
		}
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), MaxDuration)
		defer cancel()
		err := run(ctx, j.emit)
		j.mu.Lock()
		j.info.Ended = time.Now().Unix()
		if err != nil {
			j.info.State, j.info.Error = "failed", err.Error()
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				j.info.Exit = ee.ExitCode()
			} else {
				j.info.Exit = -1
			}
		} else {
			j.info.State = "ok"
		}
		ended(&j.info)
		if j.log != nil {
			fmt.Fprintf(j.log, "== %s (%s)\n", j.info.State, time.Now().Format(time.RFC3339))
			j.log.Close()
		}
		j.mu.Unlock()
		m.mu.Lock()
		if lock != "" && m.locks[lock] == j.info.ID {
			delete(m.locks, lock)
		}
		m.mu.Unlock()
		close(j.done)
	}()
	return j.snapshot(), nil
}

func (j *job) emit(line string) {
	line = strings.TrimRight(line, "\r")
	if len(line) > 2000 {
		line = line[:2000] + " …"
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.lines = append(j.lines, line)
	if len(j.lines) > maxLines {
		drop := len(j.lines) - maxLines
		j.lines = append([]string(nil), j.lines[drop:]...)
		j.base += drop
	}
	j.info.Lines = j.base + len(j.lines)
	progress(&j.info, line)
	if j.log != nil {
		fmt.Fprintln(j.log, line)
	}
}

func (j *job) snapshot() model.JobInfo {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.info
}

func (m *Manager) gcLocked() {
	for len(m.order) > maxJobs {
		id := m.order[0]
		if j := m.jobs[id]; j != nil && j.snapshot().State == "running" {
			break
		}
		delete(m.jobs, id)
		m.order = m.order[1:]
	}
}

// List returns all known jobs, newest first.
func (m *Manager) List() []model.JobInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]model.JobInfo, 0, len(m.order))
	for _, id := range m.order {
		out = append(out, m.jobs[id].snapshot())
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].Started > out[b].Started })
	return out
}

// Get returns the job and its output lines from line number from on.
func (m *Manager) Get(id string, from int) (model.JobOutput, error) {
	m.mu.Lock()
	j := m.jobs[id]
	m.mu.Unlock()
	if j == nil {
		return model.JobOutput{}, model.Errorf(model.KindNotFound, "unknown job %q", id)
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if from < j.base {
		from = j.base
	}
	idx := from - j.base
	if idx > len(j.lines) {
		idx = len(j.lines)
	}
	lines := append([]string{}, j.lines[idx:]...)
	if len(lines) > 2000 {
		lines = lines[:2000]
	}
	return model.JobOutput{Job: j.info, From: j.base + idx, Lines: lines}, nil
}

// Wait blocks until the job ends (tests, mock).
func (m *Manager) Wait(id string, d time.Duration) bool {
	m.mu.Lock()
	j := m.jobs[id]
	m.mu.Unlock()
	if j == nil {
		return false
	}
	select {
	case <-j.done:
		return true
	case <-time.After(d):
		return false
	}
}

// Exec returns a Runner that runs argv (no shell) and streams stdout and
// stderr. stdin may be empty.
func Exec(dir string, env []string, argv ...string) Runner {
	return func(ctx context.Context, emit func(string)) error {
		emit("$ " + strings.Join(argv, " "))
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
		cmd.Dir = dir
		if env != nil {
			cmd.Env = env
		}
		pr, pw := io.Pipe()
		cmd.Stdout, cmd.Stderr = pw, pw
		if err := cmd.Start(); err != nil {
			pw.Close()
			return err
		}
		done := make(chan struct{})
		go func() {
			sc := bufio.NewScanner(pr)
			sc.Buffer(make([]byte, 64*1024), 1<<20)
			for sc.Scan() {
				emit(sc.Text())
			}
			io.Copy(io.Discard, pr)
			close(done)
		}()
		err := cmd.Wait()
		pw.Close()
		<-done
		return err
	}
}

// Sequence runs runners one after another and stops at the first error.
func Sequence(rs ...Runner) Runner {
	return func(ctx context.Context, emit func(string)) error {
		for _, r := range rs {
			if err := r(ctx, emit); err != nil {
				return err
			}
		}
		return nil
	}
}

// WithProgress runs r and emits one line "<label> … (N s)" every interval
// while it runs – for programs started in quiet mode (docker compose pull
// --quiet), so a long download is visible without thousands of lines.
func WithProgress(r Runner, every time.Duration, label string) Runner {
	return func(ctx context.Context, emit func(string)) error {
		done := make(chan struct{})
		start := time.Now()
		go func() {
			t := time.NewTicker(every)
			defer t.Stop()
			for {
				select {
				case <-done:
					return
				case <-ctx.Done():
					return
				case now := <-t.C:
					emit(fmt.Sprintf("%s … (%d s)", label, int(now.Sub(start).Seconds())))
				}
			}
		}()
		err := r(ctx, emit)
		close(done)
		return err
	}
}
