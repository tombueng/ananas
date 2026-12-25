package fsx

// Link-safe operations for the root helper below folders that unprivileged
// users can write to: path based calls would follow planted symbolic links as
// root. Each component is opened with openat(O_NOFOLLOW) and the operation runs
// on the opened descriptor, never on a name that could be swapped afterwards.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

const (
	dirFlags    = syscall.O_RDONLY | syscall.O_DIRECTORY | syscall.O_NOFOLLOW | syscall.O_CLOEXEC
	oPath       = 0x200000 // O_PATH (the same value on amd64, 386, arm and arm64)
	atRemovedir = 0x200
)

// ErrLink is returned when a path component is a link or not a folder.
var ErrLink = errors.New("not a plain folder (a link is not accepted)")

// Dir is an opened folder; all operations are relative to it.
type Dir struct {
	fd   int
	path string // for messages only
}

// OpenRoot opens a trusted folder. Links on the way to it are followed.
func OpenRoot(path string) (*Dir, error) {
	fd, err := syscall.Open(path, dirFlags&^syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return &Dir{fd: fd, path: path}, nil
}

func (d *Dir) Close() error { return syscall.Close(d.fd) }

// Path is the name the folder was opened under (for messages).
func (d *Dir) Path() string { return d.path }

func checkName(name string) error {
	if name == "" || name == "." || name == ".." || strings.ContainsRune(name, '/') || strings.ContainsRune(name, 0) {
		return fmt.Errorf("invalid name %q", name)
	}
	return nil
}

func (d *Dir) wrap(op, name string, err error) error {
	if err == syscall.ELOOP || err == syscall.ENOTDIR {
		err = ErrLink
	}
	return &os.PathError{Op: op, Path: filepath.Join(d.path, name), Err: err}
}

// Sub opens the sub folder name (one component). With create the folder is
// made (mode) when it does not exist. A link or a file is refused (ErrLink).
func (d *Dir) Sub(name string, create bool, mode uint32) (*Dir, error) {
	if err := checkName(name); err != nil {
		return nil, err
	}
	fd, err := syscall.Openat(d.fd, name, dirFlags, 0)
	if err == syscall.ENOENT && create {
		if err = syscall.Mkdirat(d.fd, name, mode); err != nil && err != syscall.EEXIST {
			return nil, d.wrap("mkdir", name, err)
		}
		fd, err = syscall.Openat(d.fd, name, dirFlags, 0)
	}
	if err != nil {
		return nil, d.wrap("open", name, err)
	}
	return &Dir{fd: fd, path: filepath.Join(d.path, name)}, nil
}

// Walk opens rel (slash separated, relative, no "..") below d component by
// component without following links. Missing folders are made with mode when
// create is set. The result must be closed; rel "" gives a new handle on d.
func (d *Dir) Walk(rel string, create bool, mode uint32) (*Dir, error) {
	return d.walk(rel, create, mode)
}

func (d *Dir) walk(rel string, create bool, mode uint32) (*Dir, error) {
	fd, err := syscall.Openat(d.fd, ".", dirFlags, 0)
	if err != nil {
		return nil, d.wrap("open", ".", err)
	}
	cur := &Dir{fd: fd, path: d.path}
	for _, part := range strings.Split(filepath.ToSlash(filepath.Clean("/"+rel)), "/") {
		if part == "" {
			continue
		}
		next, err := cur.Sub(part, create, mode)
		cur.Close()
		if err != nil {
			return nil, err
		}
		cur = next
	}
	return cur, nil
}

// Chown changes the owner of the folder itself.
func (d *Dir) Chown(uid, gid int) error { return syscall.Fchown(d.fd, uid, gid) }

// Chmod sets the permission bits of the folder itself (raw bits: 02770, 01770).
func (d *Dir) Chmod(mode uint32) error { return syscall.Fchmod(d.fd, mode) }

// Stat describes the folder itself.
func (d *Dir) Stat() (syscall.Stat_t, error) {
	var st syscall.Stat_t
	err := syscall.Fstat(d.fd, &st)
	return st, err
}

// Lstat describes the entry name without following a link.
func (d *Dir) Lstat(name string) (syscall.Stat_t, error) {
	var st syscall.Stat_t
	if err := checkName(name); err != nil {
		return st, err
	}
	fd, err := syscall.Openat(d.fd, name, oPath|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return st, err
	}
	defer syscall.Close(fd)
	err = syscall.Fstat(fd, &st)
	return st, err
}

// IsDirMode reports whether a stat mode is a plain folder.
func IsDirMode(mode uint32) bool { return mode&syscall.S_IFMT == syscall.S_IFDIR }

// Mkdir makes the folder name; an existing plain folder is accepted, anything
// else with that name (a link, a file) is refused.
func (d *Dir) Mkdir(name string, mode uint32) error {
	if err := checkName(name); err != nil {
		return err
	}
	if err := syscall.Mkdirat(d.fd, name, mode); err != nil {
		if err != syscall.EEXIST {
			return d.wrap("mkdir", name, err)
		}
		st, serr := d.Lstat(name)
		if serr != nil || !IsDirMode(uint32(st.Mode)) {
			return d.wrap("mkdir", name, ErrLink)
		}
	}
	return nil
}

// Names lists the entries of the folder.
func (d *Dir) Names() ([]string, error) {
	fd, err := syscall.Openat(d.fd, ".", dirFlags, 0)
	if err != nil {
		return nil, d.wrap("open", ".", err)
	}
	f := os.NewFile(uintptr(fd), d.path)
	defer f.Close()
	return f.Readdirnames(-1)
}

// WriteNew creates the file name (it must not exist, a link is never followed),
// writes data and gives it to uid:gid.
func (d *Dir) WriteNew(name string, data []byte, perm uint32, uid, gid int) error {
	if err := checkName(name); err != nil {
		return err
	}
	fd, err := syscall.Openat(d.fd, name, syscall.O_WRONLY|syscall.O_CREAT|syscall.O_EXCL|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, perm)
	if err != nil {
		return d.wrap("create", name, err)
	}
	f := os.NewFile(uintptr(fd), filepath.Join(d.path, name))
	defer f.Close()
	if _, err := f.Write(data); err != nil {
		return err
	}
	return f.Chown(uid, gid)
}

func (d *Dir) unlink(name string, flags int) error {
	p, err := syscall.BytePtrFromString(name)
	if err != nil {
		return err
	}
	_, _, e := syscall.Syscall(syscall.SYS_UNLINKAT, uintptr(d.fd), uintptr(unsafe.Pointer(p)), uintptr(flags))
	if e != 0 {
		return d.wrap("remove", name, e)
	}
	return nil
}

// Remove deletes a file, a link (the link itself) or an empty folder.
func (d *Dir) Remove(name string) error {
	if err := checkName(name); err != nil {
		return err
	}
	st, err := d.Lstat(name)
	if err != nil {
		return d.wrap("remove", name, err)
	}
	if IsDirMode(uint32(st.Mode)) {
		return d.unlink(name, atRemovedir)
	}
	return d.unlink(name, 0)
}

// RemoveAll deletes name with everything below it. Links are removed, never
// followed; folders on another file system (mount, btrfs subvolume) are left
// in place and reported. A missing name is not an error.
func (d *Dir) RemoveAll(name string) error {
	if err := checkName(name); err != nil {
		return err
	}
	st, err := d.Lstat(name)
	if err != nil {
		if err == syscall.ENOENT {
			return nil
		}
		return d.wrap("remove", name, err)
	}
	if !IsDirMode(uint32(st.Mode)) {
		return d.unlink(name, 0)
	}
	return d.removeTree(name, uint64(st.Dev))
}

func (d *Dir) removeTree(name string, dev uint64) error {
	c, err := d.Sub(name, false, 0)
	if err != nil {
		return err
	}
	st, err := c.Stat()
	if err != nil {
		c.Close()
		return d.wrap("stat", name, err)
	}
	if uint64(st.Dev) != dev {
		c.Close()
		return d.wrap("remove", name, errors.New("on another file system, left in place"))
	}
	names, err := c.Names()
	var first error
	if err != nil {
		first = err
	}
	for _, n := range names {
		var e error
		if cs, serr := c.Lstat(n); serr != nil {
			e = c.wrap("remove", n, serr)
		} else if IsDirMode(uint32(cs.Mode)) {
			e = c.removeTree(n, dev)
		} else {
			e = c.unlink(n, 0)
		}
		if e != nil && first == nil {
			first = e
		}
	}
	c.Close()
	if first != nil {
		return first
	}
	return d.unlink(name, atRemovedir)
}

// SplitRoot finds the longest of roots that strictly contains p (both cleaned
// lexically) and returns it with the path of p relative to it.
func SplitRoot(roots []string, p string) (root, rel string, ok bool) {
	p = filepath.Clean(p)
	for _, r := range roots {
		r = filepath.Clean(r)
		if r == "/" || r == "." || !strings.HasPrefix(p, r+string(filepath.Separator)) {
			continue
		}
		if len(r) > len(root) {
			root, rel, ok = r, p[len(r)+1:], true
		}
	}
	return
}

// OpenBeneath opens p, which must lie below one of roots, without following a
// link below the root.
func OpenBeneath(roots []string, p string, create bool, mode uint32) (*Dir, error) {
	root, rel, ok := SplitRoot(roots, p)
	if !ok {
		// the root itself (the parent of a first-level folder) is allowed as well
		cp := filepath.Clean(p)
		for _, r := range roots {
			if r = filepath.Clean(r); r != "/" && r != "." && r == cp {
				return OpenRoot(r)
			}
		}
		return nil, fmt.Errorf("%s is outside the allowed folders", p)
	}
	if create {
		// the configured root itself is trusted (set by the administrator)
		if _, err := os.Lstat(root); os.IsNotExist(err) {
			if err := os.MkdirAll(root, 0o755); err != nil {
				return nil, err
			}
		}
	}
	r, err := OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return r.walk(rel, create, mode)
}
