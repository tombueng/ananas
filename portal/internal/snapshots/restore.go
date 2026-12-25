package snapshots

// Copying out of a snapshot without following symlinks in the live share:
// users can write there and could swap a folder for a symlink between planning
// and copying, so every step works relative to directory fds opened with
// O_NOFOLLOW, starting at the share root. The snapshot side is read-only.

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"nasportal/internal/jobs"
)

const (
	ficlone           = 0x40049409 // ioctl FICLONE: share the extents (btrfs reflink)
	atSymlinkNoFollow = 0x100
	dirFlags          = syscall.O_RDONLY | syscall.O_DIRECTORY | syscall.O_NOFOLLOW | syscall.O_CLOEXEC
)

// openBeneath opens root and then each component of rel with O_NOFOLLOW:
// a symlink anywhere on the way makes it fail (like openat2 with
// RESOLVE_NO_SYMLINKS|RESOLVE_BENEATH).
func openBeneath(root, rel string) (int, error) {
	fd, err := syscall.Open(root, dirFlags, 0)
	if err != nil {
		return -1, fmt.Errorf("%s: %w", root, err)
	}
	if rel == "." || rel == "" {
		return fd, nil
	}
	for _, c := range strings.Split(rel, "/") {
		if c == "" || c == "." || c == ".." {
			syscall.Close(fd)
			return -1, fmt.Errorf("invalid path component %q", c)
		}
		nfd, err := syscall.Openat(fd, c, dirFlags, 0)
		syscall.Close(fd)
		if err != nil {
			return -1, fmt.Errorf("%s: %w (symbolic links are not followed)", c, err)
		}
		fd = nfd
	}
	return fd, nil
}

func symlinkat(target string, dirfd int, name string) error {
	t, err := syscall.BytePtrFromString(target)
	if err != nil {
		return err
	}
	n, err := syscall.BytePtrFromString(name)
	if err != nil {
		return err
	}
	if _, _, e := syscall.Syscall(syscall.SYS_SYMLINKAT, uintptr(unsafe.Pointer(t)), uintptr(dirfd), uintptr(unsafe.Pointer(n))); e != 0 {
		return e
	}
	return nil
}

type copier struct {
	files, dirs, links, skipped int
	emit                        func(string)
	root                        bool // running as root: restore owners
}

func owner(fi os.FileInfo) (int, int) {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return int(st.Uid), int(st.Gid)
	}
	return -1, -1
}

func (c *copier) chown(fd int, fi os.FileInfo) {
	if uid, gid := owner(fi); uid >= 0 && c.root {
		syscall.Fchown(fd, uid, gid)
	}
}

func times(fi os.FileInfo) []syscall.Timeval {
	mt := syscall.NsecToTimeval(fi.ModTime().UnixNano())
	at := mt
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		at = syscall.NsecToTimeval(syscall.TimespecToNsec(st.Atim))
	}
	return []syscall.Timeval{at, mt}
}

// copyEntry copies src (in the snapshot) as name into the directory dirfd.
func (c *copier) copyEntry(ctx context.Context, src string, fi os.FileInfo, dirfd int, name string, depth int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if depth > 128 {
		return fmt.Errorf("%s: folders nested too deeply", src)
	}
	switch {
	case fi.Mode()&os.ModeSymlink != 0:
		target, err := os.Readlink(src)
		if err != nil {
			return err
		}
		if err := symlinkat(target, dirfd, name); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if uid, gid := owner(fi); uid >= 0 && c.root {
			syscall.Fchownat(dirfd, name, uid, gid, atSymlinkNoFollow)
		}
		c.links++
	case fi.IsDir():
		if err := syscall.Mkdirat(dirfd, name, 0o700); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		cfd, err := syscall.Openat(dirfd, name, dirFlags, 0)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		defer syscall.Close(cfd)
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, e := range entries {
			info, err := e.Info()
			if err != nil {
				return err
			}
			if err := c.copyEntry(ctx, filepath.Join(src, e.Name()), info, cfd, e.Name(), depth+1); err != nil {
				return err
			}
		}
		c.chown(cfd, fi)
		syscall.Fchmod(cfd, uint32(fi.Mode().Perm())|setgidBit(fi))
		syscall.Futimes(cfd, times(fi))
		c.dirs++
	case fi.Mode().IsRegular():
		sf, err := os.OpenFile(src, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
		if err != nil {
			return err
		}
		defer sf.Close()
		dfd, err := syscall.Openat(dirfd, name, syscall.O_WRONLY|syscall.O_CREAT|syscall.O_EXCL|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0o600)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		df := os.NewFile(uintptr(dfd), name)
		defer df.Close()
		if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(dfd), ficlone, sf.Fd()); e != 0 {
			if _, err := io.Copy(df, sf); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
		}
		c.chown(dfd, fi)
		// permissions without setuid/setgid: a restored file never gains them
		syscall.Fchmod(dfd, uint32(fi.Mode().Perm()))
		syscall.Futimes(dfd, times(fi))
		c.files++
		if c.files%1000 == 0 {
			c.emit(fmt.Sprintf("%d Dateien …", c.files))
		}
	default:
		c.skipped++
		c.emit("übersprungen (Gerät, FIFO oder Socket): " + src)
	}
	return nil
}

func setgidBit(fi os.FileInfo) uint32 {
	if fi.Mode()&os.ModeSetgid != 0 {
		return syscall.S_ISGID // shares use setgid folders for group inheritance
	}
	return 0
}

// RestoreRunner copies src (in the snapshot) to dst, which must lie in the
// live share live. The parent folder of dst is reached without following
// symlinks; dst itself is new (O_EXCL/mkdirat).
func RestoreRunner(src, live, dst string) jobs.Runner {
	return func(ctx context.Context, emit func(string)) error {
		rel, err := filepath.Rel(filepath.Clean(live), filepath.Dir(filepath.Clean(dst)))
		if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
			return fmt.Errorf("target %s is not inside %s", dst, live)
		}
		fi, err := os.Lstat(src)
		if err != nil {
			return err
		}
		pfd, err := openBeneath(live, rel)
		if err != nil {
			return fmt.Errorf("target folder: %w", err)
		}
		defer syscall.Close(pfd)
		emit("Wiederherstellen nach / restoring to " + dst)
		c := &copier{emit: emit, root: os.Geteuid() == 0}
		if err := c.copyEntry(ctx, src, fi, pfd, filepath.Base(dst), 0); err != nil {
			return err
		}
		emit(fmt.Sprintf("fertig: %d Dateien, %d Ordner, %d Verknüpfungen", c.files, c.dirs, c.links))
		return nil
	}
}
