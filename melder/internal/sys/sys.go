// Package sys abstracts everything nasmelder reads from the machine:
// external commands, files, statfs and the Docker socket. Checks only talk to
// the System interface, so tests (and `nasmelder check --testdata`) can run
// against recorded outputs without root, disks or daemons.
package sys

import (
	"context"
	"errors"
	"io/fs"
	"time"
)

// Output is the result of a finished command. A non-zero exit code is not an
// error: smartctl, for example, uses its exit status as a bit mask.
type Output struct {
	Stdout   []byte
	Stderr   string
	ExitCode int
}

// Usage is the relevant part of statfs(2), in bytes.
type Usage struct {
	Total uint64 // f_blocks * f_bsize
	Free  uint64 // f_bfree * f_bsize (including the root reserve)
	Avail uint64 // f_bavail * f_bsize (usable by non-root)
}

// UsedPercent computes the fill level the same way df(1) does:
// used / (used + avail), so the root reserve counts as "full".
func (u Usage) UsedPercent() float64 {
	used := u.Total - u.Free
	if used+u.Avail == 0 {
		return 0
	}
	return float64(used) * 100 / float64(used+u.Avail)
}

// ErrNotFound is returned by Run when the program does not exist.
var ErrNotFound = errors.New("program not found")

// System is the interface between the checks and the machine.
type System interface {
	// Run executes a program (searched in PATH) with LC_ALL=C and returns
	// its output. err is only set if the program could not be started or
	// the context expired.
	Run(ctx context.Context, name string, args ...string) (Output, error)
	ReadFile(path string) ([]byte, error)
	ReadDir(path string) ([]fs.DirEntry, error)
	Stat(path string) (fs.FileInfo, error)
	// EvalSymlinks resolves symbolic links like filepath.EvalSymlinks
	// (e.g. /volume1 → /srv/dev-disk-by-uuid-…).
	EvalSymlinks(path string) (string, error)
	Statfs(path string) (Usage, error)
	// DockerGet performs GET <path> against the Docker Engine API on the
	// Unix socket and returns the body of a 200 response.
	DockerGet(ctx context.Context, socket, path string) ([]byte, error)
	// DockerPost performs POST <path> (no body), e.g. to start a container.
	// 204 and 304 count as success.
	DockerPost(ctx context.Context, socket, path string) error
	// Now returns the current time (fixed in test mode).
	Now() time.Time
}
