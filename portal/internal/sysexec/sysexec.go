// Package sysexec runs system programs with argument lists (never a shell)
// and a fixed, minimal environment.
package sysexec

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"
)

// Cmd runs a program with optional stdin and returns its combined output.
type Cmd func(ctx context.Context, stdin string, name string, args ...string) (string, error)

// Env is the environment for all programs the helper starts.
var Env = []string{"LC_ALL=C", "PATH=/usr/sbin:/usr/bin:/sbin:/bin"}

// Run is the real Cmd.
func Run(ctx context.Context, stdin string, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	c := exec.CommandContext(ctx, name, args...)
	c.Env = Env
	if stdin != "" {
		c.Stdin = strings.NewReader(stdin)
	}
	var out bytes.Buffer
	c.Stdout, c.Stderr = &out, &out
	err := c.Run()
	s := strings.TrimSpace(out.String())
	if err != nil {
		if s == "" {
			s = err.Error()
		}
		return s, fmt.Errorf("%s: %s", name, s)
	}
	return s, nil
}

// Stdout runs a program and returns only stdout (for parsers such as testparm).
func Stdout(ctx context.Context, name string, args ...string) (string, string, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	c := exec.CommandContext(ctx, name, args...)
	c.Env = Env
	var out, errb bytes.Buffer
	c.Stdout, c.Stderr = &out, &errb
	err := c.Run()
	return out.String(), errb.String(), err
}

// Pipe runs first | second without a shell and hands the stdout of second to
// read. Both programs get the fixed environment. When read returns (with or
// without an error) or ctx ends, both programs are stopped. The error carries
// the first words of stderr of the program that failed.
func Pipe(ctx context.Context, first, second []string, read func(io.Reader) error) error {
	if len(first) == 0 || len(second) == 0 {
		return fmt.Errorf("empty command")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	c1 := exec.CommandContext(ctx, first[0], first[1:]...)
	c2 := exec.CommandContext(ctx, second[0], second[1:]...)
	c1.Env, c2.Env = Env, Env
	var e1, e2 limitedBuf
	c1.Stderr, c2.Stderr = &e1, &e2
	mid, err := c1.StdoutPipe()
	if err != nil {
		return err
	}
	c2.Stdin = mid
	out, err := c2.StdoutPipe()
	if err != nil {
		return err
	}
	if err := c1.Start(); err != nil {
		return fmt.Errorf("%s: %w", first[0], err)
	}
	if err := c2.Start(); err != nil {
		cancel()
		_ = c1.Wait()
		return fmt.Errorf("%s: %w", second[0], err)
	}
	rerr := read(out)
	if rerr != nil {
		cancel()
	} else {
		_, _ = io.Copy(io.Discard, out)
	}
	w2 := c2.Wait()
	w1 := c1.Wait()
	switch {
	case rerr != nil:
		return rerr
	case ctx.Err() != nil:
		return ctx.Err()
	case w1 != nil:
		return fmt.Errorf("%s: %s", first[0], firstNonEmpty(e1.String(), w1.Error()))
	case w2 != nil:
		return fmt.Errorf("%s: %s", second[0], firstNonEmpty(e2.String(), w2.Error()))
	}
	return nil
}

func firstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return strings.TrimSpace(a)
	}
	return b
}

// limitedBuf keeps the first 2 KiB written to it.
type limitedBuf struct{ b bytes.Buffer }

func (l *limitedBuf) Write(p []byte) (int, error) {
	if room := 2048 - l.b.Len(); room > 0 {
		if len(p) < room {
			room = len(p)
		}
		l.b.Write(p[:room])
	}
	return len(p), nil
}

func (l *limitedBuf) String() string { return l.b.String() }
