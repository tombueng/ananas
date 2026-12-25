package storageassist

// One list of opStep values is both the dry run and what runs, so the two
// cannot drift apart. Stdin only ever carries a validated sfdisk script.

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"nasportal/internal/jobs"
	"nasportal/internal/model"
	"nasportal/internal/sysexec"
)

// opStep is one program of a plan.
type opStep struct {
	ID          string // plan step it belongs to ("" = not shown)
	Title       string
	Argv        []string
	Stdin       string
	Destructive bool
	// Long programs run through Manager.Exec (streamed output); Poll reports
	// progress every PollEvery.
	Long bool
	Poll func(ctx context.Context) (percent float64, line string, ok bool)
	// CancelArgv is run first when an administrator cancels this step.
	CancelArgv []string
	// Retries repeats the program after "busy" errors (udev may still probe a
	// device that was changed a moment ago).
	Retries int
	// Check runs after the program (alone when Argv is empty).
	Check func(ctx context.Context) error
}

var shellSafeRe = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)

// display renders a command for the plan (never executed through a shell).
func display(argv []string, stdin string) string {
	q := make([]string, len(argv))
	for i, a := range argv {
		if shellSafeRe.MatchString(a) {
			q[i] = a
		} else {
			q[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
		}
	}
	c := strings.Join(q, " ")
	if stdin != "" {
		in := strings.ReplaceAll(strings.ReplaceAll(stdin, `'`, `'\''`), "\n", `\n`)
		c = fmt.Sprintf("printf '%s' | %s", in, c)
	}
	return c
}

// groupSteps turns the program list into plan steps (consecutive programs of
// one ID share a step). done reports a finished step by ID.
func groupSteps(steps []opStep, done func(id string) bool) []model.PlanStep {
	var r []model.PlanStep
	for _, s := range steps {
		if s.ID == "" || len(s.Argv) == 0 {
			continue
		}
		c := display(s.Argv, s.Stdin)
		if n := len(r); n > 0 && r[n-1].ID == s.ID {
			r[n-1].Commands = append(r[n-1].Commands, c)
			r[n-1].Destructive = r[n-1].Destructive || s.Destructive
			continue
		}
		ps := model.PlanStep{ID: s.ID, Commands: []string{c}, Destructive: s.Destructive}
		if done != nil {
			ps.Done = done(s.ID)
		}
		r = append(r, ps)
	}
	return r
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndex(s, "\n"); i >= 0 {
		s = s[i+1:]
	}
	return s
}

// runStep starts one program. Short programs go through Run, long ones
// through Exec with a progress poller.
func (m *Manager) runStep(ctx context.Context, s opStep, emit func(string)) error {
	m.omu.Lock()
	m.opCancelArg = s.CancelArgv
	m.omu.Unlock()
	emit("$ " + display(s.Argv, s.Stdin))
	if !s.Long {
		out, err := m.run(ctx, s.Stdin, s.Argv[0], s.Argv[1:]...)
		for _, l := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
			if l != "" {
				emit(l)
			}
		}
		if err != nil {
			if ln := lastLine(out); ln != "" && !strings.Contains(err.Error(), ln) {
				return fmt.Errorf("%w: %s", err, ln)
			}
			return err
		}
		return nil
	}
	every := m.PollEvery
	if every <= 0 {
		every = 15 * time.Second
	}
	exec := m.Exec
	if exec == nil {
		exec = func(a ...string) jobs.Runner { return jobs.Exec("", sysexec.Env, a...) }
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	if s.Poll != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			t := time.NewTicker(every)
			defer t.Stop()
			last := ""
			for {
				select {
				case <-stop:
					return
				case <-ctx.Done():
					return
				case <-t.C:
					cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
					pct, line, ok := s.Poll(cctx)
					cancel()
					if ok && line != last {
						last = line
						emit(fmt.Sprintf("##progress %.1f", pct))
						emit(line)
					}
				}
			}
		}()
	}
	// the argument list is passed on without the "$ " line jobs.Exec emits itself
	err := exec(s.Argv...)(ctx, func(l string) {
		if !strings.HasPrefix(l, "$ ") {
			emit(l)
		}
	})
	close(stop)
	wg.Wait()
	return err
}

func (m *Manager) retryWait() time.Duration {
	if m.PollEvery > 0 && m.PollEvery < time.Second {
		return m.PollEvery // tests
	}
	return time.Second
}

// runSteps runs the list; the first failing program or check ends it.
func (m *Manager) runSteps(ctx context.Context, steps []opStep, emit func(string)) error {
	n := len(steps)
	for i, s := range steps {
		if err := ctx.Err(); err != nil {
			return err
		}
		if s.Title != "" {
			emit(fmt.Sprintf("##step %d/%d: %s", i+1, n, s.Title))
		}
		emit(fmt.Sprintf("##progress %.1f", float64(i)*100/float64(n)))
		if len(s.Argv) > 0 {
			err := m.runStep(ctx, s, emit)
			for try := 0; err != nil && try < s.Retries && strings.Contains(strings.ToLower(err.Error()), "busy") && ctx.Err() == nil; try++ {
				emit("device busy, waiting for udev and trying again")
				_, _ = m.run(ctx, "", "udevadm", "settle")
				select {
				case <-ctx.Done():
				case <-time.After(m.retryWait()):
				}
				err = m.runStep(ctx, s, emit)
			}
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				return fmt.Errorf("%s failed: %w", s.Title, err)
			}
		}
		if s.Check != nil {
			if err := s.Check(ctx); err != nil {
				return err
			}
		}
	}
	return nil
}

// jobRunner wraps a step list into a job runner that can be cancelled with
// Cancel. finish runs after the last program; cleanup after a failure or a
// cancellation (with a fresh context, the job's own may be gone).
func (m *Manager) jobRunner(steps []opStep, finish func(ctx context.Context, emit func(string)) error, cleanup func(ctx context.Context, emit func(string))) jobs.Runner {
	return func(ctx context.Context, emit func(string)) error {
		cctx, cancel := context.WithCancel(ctx)
		m.omu.Lock()
		m.opCancel = cancel
		m.opCancelled.Store(false)
		m.omu.Unlock()
		defer func() {
			cancel()
			m.omu.Lock()
			m.opCancel, m.opCancelArg = nil, nil
			m.omu.Unlock()
		}()
		err := m.runSteps(cctx, steps, emit)
		if err == nil && finish != nil {
			err = finish(cctx, emit)
		}
		if err != nil || m.opCancelled.Load() {
			if cleanup != nil {
				bg, stop := context.WithTimeout(context.Background(), time.Minute)
				cleanup(bg, emit)
				stop()
			}
		}
		if m.opCancelled.Load() {
			return errors.New("cancelled by an administrator; check the state with the status page and the manual before starting again")
		}
		if err != nil {
			return err
		}
		emit("##progress 100")
		return nil
	}
}

// cancelOp stops a running sequence job. It reports false when none runs.
func (m *Manager) cancelOp(ctx context.Context) bool {
	m.omu.Lock()
	c, argv := m.opCancel, m.opCancelArg
	m.omu.Unlock()
	if c == nil {
		return false
	}
	m.opCancelled.Store(true)
	if len(argv) > 0 {
		_, _ = m.run(ctx, "", argv[0], argv[1:]...)
	}
	c()
	return true
}

// ConfirmListOK: text lists "<device> <serial>" for exactly the given disks,
// separated by commas, in any order.
func ConfirmListOK(text string, disks []model.PlanDisk) bool {
	parts := strings.Split(text, ",")
	if len(parts) != len(disks) {
		return false
	}
	used := make([]bool, len(disks))
	for _, p := range parts {
		hit := false
		for i, d := range disks {
			if !used[i] && ConfirmOK(strings.TrimSpace(p), d.Device, d.Serial) {
				used[i], hit = true, true
				break
			}
		}
		if !hit {
			return false
		}
	}
	return true
}
