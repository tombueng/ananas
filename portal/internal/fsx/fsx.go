// Package fsx: backups before configuration changes and atomic file writes.
package fsx

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"syscall"
	"time"
)

// BackupSet copies files into <root>/<timestamp>/<absolute path> before they
// are changed. One set per action, so files changed together stay together.
type BackupSet struct {
	Dir string
}

// SecureDir creates dir (0700) if needed and makes sure it is a real
// directory owned by the current user that nobody else can write to or read.
func SecureDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	st, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if st.Mode()&os.ModeSymlink != 0 || !st.IsDir() {
		return fmt.Errorf("%s is not a directory", dir)
	}
	if s, ok := st.Sys().(*syscall.Stat_t); ok && int(s.Uid) != os.Geteuid() {
		return fmt.Errorf("%s belongs to uid %d, not to %d – refusing to use it", dir, s.Uid, os.Geteuid())
	}
	if st.Mode().Perm()&0o077 != 0 {
		if err := os.Chmod(dir, 0o700); err != nil {
			return err
		}
	}
	return nil
}

// SetNameOK reports whether name looks like a backup set created here.
func SetNameOK(name string) bool { return setNameRe.MatchString(name) }

var setNameRe = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}(-[0-9]{1,4})?$`)

// NewBackupSet creates a fresh directory below root.
func NewBackupSet(root string, now time.Time) (*BackupSet, error) {
	if err := SecureDir(root); err != nil {
		return nil, err
	}
	base := filepath.Join(root, now.Format("20060102T150405"))
	dir := base
	for i := 1; ; i++ {
		err := os.MkdirAll(filepath.Dir(dir), 0o700)
		if err != nil {
			return nil, err
		}
		if err := os.Mkdir(dir, 0o700); err == nil {
			break
		} else if !os.IsExist(err) {
			return nil, err
		}
		dir = fmt.Sprintf("%s-%d", base, i)
	}
	return &BackupSet{Dir: dir}, nil
}

// Save copies path (if it exists) into the set and returns the copy's path.
func (b *BackupSet) Save(path string) (string, error) {
	src, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	defer src.Close()
	st, err := src.Stat()
	if err != nil {
		return "", err
	}
	dst := filepath.Join(b.Dir, filepath.Clean("/" + path)[1:])
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return "", err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, st.Mode().Perm())
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(out, src); err != nil {
		out.Close()
		return "", err
	}
	return dst, out.Close()
}

// Restore copies a saved file back over path. The saved copy is opened
// without following symbolic links and must be a regular file.
func (b *BackupSet) Restore(path string) error {
	saved := filepath.Join(b.Dir, filepath.Clean("/" + path)[1:])
	f, err := os.OpenFile(saved, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", saved)
	}
	data, err := io.ReadAll(io.LimitReader(f, 64<<20))
	if err != nil {
		return err
	}
	return WriteFileAtomic(path, data, st.Mode().Perm())
}

// PruneBackups deletes backup sets older than keepDays and, beyond
// keepSets, the oldest ones. Only directories named like a set are touched.
func PruneBackups(root string, keepDays, keepSets int, now time.Time) (int, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	var sets []string
	for _, e := range entries {
		if e.IsDir() && SetNameOK(e.Name()) {
			sets = append(sets, e.Name())
		}
	}
	sort.Strings(sets) // names sort by time
	removed := 0
	for i, name := range sets {
		t, err := time.ParseInLocation("20060102T150405", name[:15], now.Location())
		old := err == nil && now.Sub(t) > time.Duration(keepDays)*24*time.Hour
		tooMany := keepSets > 0 && len(sets)-i > keepSets
		if old || tooMany {
			if err := os.RemoveAll(filepath.Join(root, name)); err == nil {
				removed++
			}
		}
	}
	return removed, nil
}

// WriteFileAtomic writes to a temporary file in the same directory, syncs it
// and renames it over path. An existing file keeps its owner and mode.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	uid, gid := -1, -1
	if st, err := os.Stat(path); err == nil {
		perm = st.Mode().Perm()
		if s, ok := st.Sys().(*syscall.Stat_t); ok {
			uid, gid = int(s.Uid), int(s.Gid)
		}
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(name, perm); err != nil {
		return err
	}
	if uid >= 0 && os.Geteuid() == 0 {
		_ = os.Chown(name, uid, gid)
	}
	return os.Rename(name, path)
}

// IsBtrfs reports whether path lives on a btrfs file system.
func IsBtrfs(path string) bool {
	var st syscall.Statfs_t
	return syscall.Statfs(path, &st) == nil && uint32(st.Type) == 0x9123683e
}

// IsSubvolume reports whether path is the root of a btrfs subvolume.
func IsSubvolume(path string) bool {
	var st syscall.Stat_t
	return IsBtrfs(path) && syscall.Lstat(path, &st) == nil && st.Ino == 256
}
