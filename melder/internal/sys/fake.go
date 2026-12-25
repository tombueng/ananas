package sys

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/BurntSushi/toml"
)

// FakeCommand is one recorded command output.
type FakeCommand struct {
	Args    []string `toml:"args"`    // full command line including the program
	Stdout  string   `toml:"stdout"`  // file (relative to Fake.Dir) holding stdout
	Text    string   `toml:"text"`    // inline stdout (instead of Stdout)
	Stderr  string   `toml:"stderr"`  // inline stderr
	Exit    int      `toml:"exit"`    // exit code
	Missing bool     `toml:"missing"` // program not installed
}

// FakeUsage is a statfs result in bytes.
type FakeUsage struct {
	Total uint64 `toml:"total"`
	Free  uint64 `toml:"free"`
	Avail uint64 `toml:"avail"`
}

// Fake is a System made of recorded data. It is used by the unit tests and by
// `nasmelder check --testdata DIR`, which loads DIR/system.toml.
type Fake struct {
	Dir      string               `toml:"-"`
	Time     time.Time            `toml:"now"`
	Commands []FakeCommand        `toml:"command"`
	Files    map[string]string    `toml:"files"`  // virtual path -> file in Dir
	Texts    map[string]string    `toml:"text"`   // virtual path -> inline content
	Dirs     map[string][]string  `toml:"dirs"`   // virtual dir -> entries ("name/" = directory)
	Mtimes   map[string]time.Time `toml:"mtimes"` // modification times; also makes a path exist
	Usage    map[string]FakeUsage `toml:"statfs"`
	Docker   map[string]string    `toml:"docker"` // API path -> file in Dir
	Posted   []string             // DockerPost calls
	PostErr  map[string]string    // DockerPost path -> error
	// Links are symbolic links: path -> target ("" = dangling link).
	Links map[string]string `toml:"symlinks"`

	mu    sync.Mutex
	calls []string
}

// LoadFake reads dir/system.toml.
func LoadFake(dir string) (*Fake, error) {
	f := &Fake{Dir: dir}
	md, err := toml.DecodeFile(filepath.Join(dir, "system.toml"), f)
	if err != nil {
		return nil, fmt.Errorf("Testdaten: %w", err)
	}
	if und := md.Undecoded(); len(und) > 0 {
		return nil, fmt.Errorf("test data: unknown keys %v", und)
	}
	if f.Time.IsZero() {
		return nil, errors.New("test data: \"now\" is missing in system.toml")
	}
	return f, nil
}

// Calls returns the command lines executed so far.
func (f *Fake) Calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func (f *Fake) Now() time.Time { return f.Time }

func (f *Fake) file(name string) ([]byte, error) {
	return os.ReadFile(filepath.Join(f.Dir, name))
}

func (f *Fake) Run(ctx context.Context, name string, args ...string) (Output, error) {
	line := strings.Join(append([]string{name}, args...), " ")
	f.mu.Lock()
	f.calls = append(f.calls, line)
	f.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	for _, c := range f.Commands {
		if strings.Join(c.Args, " ") != line {
			continue
		}
		if c.Missing {
			return Output{}, fmt.Errorf("%s: %w", name, ErrNotFound)
		}
		out := Output{Stdout: []byte(c.Text), Stderr: c.Stderr, ExitCode: c.Exit}
		if c.Stdout != "" {
			b, err := f.file(c.Stdout)
			if err != nil {
				return Output{}, err
			}
			out.Stdout = b
		}
		return out, nil
	}
	return Output{}, fmt.Errorf("test data: no entry for command %q", line)
}

// EvalSymlinks resolves Links like filepath.EvalSymlinks (relative targets
// are relative to the link's directory).
func (f *Fake) EvalSymlinks(p string) (string, error) {
	p = path.Clean(p)
	for hops := 0; hops < 40; hops++ {
		parts := strings.Split(strings.TrimPrefix(p, "/"), "/")
		cur, changed := "", false
		for i, part := range parts {
			cur += "/" + part
			t, ok := f.Links[cur]
			if !ok {
				continue
			}
			if t == "" {
				return "", &fs.PathError{Op: "lstat", Path: cur, Err: fs.ErrNotExist}
			}
			if !strings.HasPrefix(t, "/") {
				t = path.Join(path.Dir(cur), t)
			}
			p = path.Clean(t + "/" + strings.Join(parts[i+1:], "/"))
			changed = true
			break
		}
		if !changed {
			return p, nil
		}
	}
	return "", &fs.PathError{Op: "lstat", Path: p, Err: errors.New("too many levels of symbolic links")}
}

// alt returns the symlink-resolved form of p if it differs (recorded data
// may be keyed by either form).
func (f *Fake) alt(p string) (string, bool) {
	r, err := f.EvalSymlinks(p)
	return r, err == nil && r != p
}

func (f *Fake) ReadFile(p string) ([]byte, error) {
	b, err := f.readFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		if r, ok := f.alt(p); ok {
			return f.readFile(r)
		}
	}
	return b, err
}

func (f *Fake) readFile(p string) ([]byte, error) {
	if t, ok := f.Texts[p]; ok {
		return []byte(t), nil
	}
	if name, ok := f.Files[p]; ok {
		return f.file(name)
	}
	if _, ok := f.Mtimes[p]; ok {
		return nil, nil
	}
	return nil, &fs.PathError{Op: "open", Path: p, Err: fs.ErrNotExist}
}

func (f *Fake) ReadDir(p string) ([]fs.DirEntry, error) {
	names, ok := f.Dirs[p]
	if !ok {
		r, isAlt := f.alt(p)
		if names, ok = f.Dirs[r]; !isAlt || !ok {
			return nil, &fs.PathError{Op: "open", Path: p, Err: fs.ErrNotExist}
		}
		p = r
	}
	out := make([]fs.DirEntry, 0, len(names))
	for _, n := range names {
		isDir := strings.HasSuffix(n, "/")
		n = strings.TrimSuffix(n, "/")
		out = append(out, fakeInfo{name: n, dir: isDir, mtime: f.mtime(path.Join(p, n))})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name() < out[j].Name() })
	return out, nil
}

func (f *Fake) mtime(p string) time.Time {
	if t, ok := f.Mtimes[p]; ok {
		return t
	}
	return f.Time
}

func (f *Fake) Stat(p string) (fs.FileInfo, error) {
	st, err := f.stat(p)
	if errors.Is(err, fs.ErrNotExist) {
		if r, ok := f.alt(p); ok {
			return f.stat(r)
		}
	}
	return st, err
}

func (f *Fake) stat(p string) (fs.FileInfo, error) {
	_, isDir := f.Dirs[p]
	_, isText := f.Texts[p]
	_, isFile := f.Files[p]
	_, hasTime := f.Mtimes[p]
	if !isDir && !isText && !isFile && !hasTime {
		// Entries listed in a parent directory exist as well.
		dir, base := path.Split(p)
		for _, n := range f.Dirs[strings.TrimSuffix(dir, "/")] {
			if strings.TrimSuffix(n, "/") == base {
				return fakeInfo{name: base, dir: strings.HasSuffix(n, "/"), mtime: f.mtime(p)}, nil
			}
		}
		return nil, &fs.PathError{Op: "stat", Path: p, Err: fs.ErrNotExist}
	}
	var size int64
	if isText {
		size = int64(len(f.Texts[p]))
	}
	return fakeInfo{name: path.Base(p), dir: isDir, mtime: f.mtime(p), size: size}, nil
}

func (f *Fake) Statfs(p string) (Usage, error) {
	u, ok := f.Usage[p]
	if !ok {
		r, isAlt := f.alt(p)
		if u, ok = f.Usage[r]; !isAlt || !ok {
			return Usage{}, &fs.PathError{Op: "statfs", Path: p, Err: fs.ErrNotExist}
		}
	}
	return Usage(u), nil
}

// DockerPost records the call; PostErr holds the error per path.
func (f *Fake) DockerPost(ctx context.Context, socket, p string) error {
	f.Posted = append(f.Posted, p)
	if msg := f.PostErr[p]; msg != "" {
		return errors.New(msg)
	}
	return nil
}

func (f *Fake) DockerGet(ctx context.Context, socket, p string) ([]byte, error) {
	if f.Docker == nil {
		return nil, fmt.Errorf("dial unix %s: connect: no such file or directory", socket)
	}
	name, ok := f.Docker[p]
	if !ok {
		return nil, fmt.Errorf("Docker-API %s: HTTP 404", p)
	}
	return f.file(name)
}

// fakeInfo implements fs.FileInfo and fs.DirEntry.
type fakeInfo struct {
	name  string
	dir   bool
	mtime time.Time
	size  int64
}

func (i fakeInfo) Name() string { return i.name }
func (i fakeInfo) Size() int64  { return i.size }
func (i fakeInfo) Mode() fs.FileMode {
	if i.dir {
		return fs.ModeDir | 0o755
	}
	return 0o644
}
func (i fakeInfo) ModTime() time.Time         { return i.mtime }
func (i fakeInfo) IsDir() bool                { return i.dir }
func (i fakeInfo) Sys() any                   { return nil }
func (i fakeInfo) Type() fs.FileMode          { return i.Mode().Type() }
func (i fakeInfo) Info() (fs.FileInfo, error) { return i, nil }
