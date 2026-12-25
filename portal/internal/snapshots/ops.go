package snapshots

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"

	"nasportal/internal/fsx"
	"nasportal/internal/model"
	"nasportal/internal/sysexec"
)

var groupRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.+-]{0,62}$`)

// MaxEntries bounds one directory listing.
const MaxEntries = 3000

// CheckSnapshot validates a snapshot name and returns its directory.
func CheckSnapshot(dir, snap string) (string, error) {
	g, _, ok := ParseName(snap, time.Local)
	if !ok || !groupRe.MatchString(g) || strings.ContainsAny(snap, "/\x00") {
		return "", model.Errorf(model.KindInvalid, "invalid snapshot name")
	}
	p := filepath.Join(dir, snap)
	fi, err := os.Lstat(p)
	if err != nil || !fi.IsDir() {
		return "", model.Errorf(model.KindNotFound, "snapshot %q does not exist", snap)
	}
	return p, nil
}

// CleanRel validates a path inside a snapshot ("" = root).
func CleanRel(rel string) (string, error) {
	if strings.ContainsRune(rel, 0) || len(rel) > 4096 {
		return "", model.Errorf(model.KindInvalid, "invalid path")
	}
	c := filepath.Clean("/" + rel)
	if c == "/" {
		return "", nil
	}
	for _, part := range strings.Split(c[1:], "/") {
		if part == ".." || part == "." || part == "" {
			return "", model.Errorf(model.KindInvalid, "invalid path")
		}
	}
	return c[1:], nil
}

// walk resolves rel below base without following symlinks in any component.
func walk(base, rel string) (string, error) {
	p := base
	if rel == "" {
		return p, nil
	}
	for _, part := range strings.Split(rel, "/") {
		p = filepath.Join(p, part)
		fi, err := os.Lstat(p)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return "", model.Errorf(model.KindNotFound, "%s does not exist", rel)
			}
			return "", readErr(rel, err)
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return "", model.Errorf(model.KindInvalid, "path contains a symbolic link")
		}
	}
	return p, nil
}

// subvolumeStub: btrfs shows a nested subvolume inside a snapshot as an empty
// folder with inode number 2. Its content is not part of this snapshot.
func subvolumeStub(fi os.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && fi.IsDir() && st.Ino == 2
}

// Browse lists one folder inside a snapshot. Errors are errors: a folder that
// cannot be read is never shown as an empty one.
func Browse(dir, snap, rel string) (model.SnapListing, error) {
	root, err := CheckSnapshot(dir, snap)
	if err != nil {
		return model.SnapListing{}, err
	}
	rel, err = CleanRel(rel)
	if err != nil {
		return model.SnapListing{}, err
	}
	p, err := walk(root, rel)
	if err != nil {
		return model.SnapListing{}, err
	}
	fi, err := os.Lstat(p)
	if err != nil {
		return model.SnapListing{}, readErr(rel, err)
	}
	if !fi.IsDir() {
		return model.SnapListing{}, model.Errorf(model.KindInvalid, "%s is not a folder", rel)
	}
	f, err := os.Open(p)
	if err != nil {
		return model.SnapListing{}, readErr(rel, err)
	}
	defer f.Close()
	names, err := f.Readdirnames(MaxEntries + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return model.SnapListing{}, readErr(rel, err)
	}
	out := model.SnapListing{Snapshot: snap, Path: rel, Entries: []model.SnapEntry{}}
	if len(names) > MaxEntries {
		names, out.Truncated = names[:MaxEntries], true
	}
	var firstErr error
	for _, n := range names {
		fi, err := os.Lstat(filepath.Join(p, n))
		if err != nil {
			out.Skipped++
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		e := model.SnapEntry{Name: n, Size: fi.Size(), MTime: fi.ModTime().Unix(), Type: "other"}
		switch {
		case fi.Mode()&os.ModeSymlink != 0:
			e.Type = "link"
		case fi.IsDir():
			e.Type, e.Size = "dir", 0
			e.Subvolume = subvolumeStub(fi)
		case fi.Mode().IsRegular():
			e.Type = "file"
		}
		out.Entries = append(out.Entries, e)
	}
	if firstErr != nil {
		out.Warning = fmt.Sprintf("%d entries could not be read: %v", out.Skipped, firstErr)
	}
	if len(names) == 0 {
		out.Subvolume = subvolumeStub(fi)
	}
	sort.Slice(out.Entries, func(i, j int) bool {
		a, b := out.Entries[i], out.Entries[j]
		if (a.Type == "dir") != (b.Type == "dir") {
			return a.Type == "dir"
		}
		return strings.ToLower(a.Name) < strings.ToLower(b.Name)
	})
	return out, nil
}

func readErr(rel string, err error) error {
	switch {
	case errors.Is(err, os.ErrPermission):
		return model.Errorf(model.KindDenied, "no permission to read %q in the snapshot", rel)
	case errors.Is(err, os.ErrNotExist):
		return model.Errorf(model.KindNotFound, "%q does not exist in the snapshot", rel)
	}
	return model.Errorf(model.KindInternal, "cannot read %q in the snapshot: %v", rel, err)
}

// RestoreName builds "<name> (wiederhergestellt 2026-11-28 1030)<ext>".
func RestoreName(name string, isDir bool, t time.Time, n int) string {
	stamp := "wiederhergestellt " + t.Format("2006-01-02 1504")
	if n > 1 {
		stamp += fmt.Sprintf(" %d", n)
	}
	ext := ""
	if !isDir {
		ext = filepath.Ext(name)
		if ext == name || len(ext) > 10 {
			ext = ""
		}
	}
	return strings.TrimSuffix(name, ext) + " (" + stamp + ")" + ext
}

// RestorePlan finds source and a fresh target next to the original place in
// the live share. Nothing is ever overwritten.
func RestorePlan(dir, snap, rel, live string, now time.Time) (string, string, error) {
	root, err := CheckSnapshot(dir, snap)
	if err != nil {
		return "", "", err
	}
	rel, err = CleanRel(rel)
	if err != nil {
		return "", "", err
	}
	if rel == "" {
		return "", "", model.Errorf(model.KindInvalid, "choose a file or folder inside the snapshot")
	}
	src, err := walk(root, filepath.Dir(rel))
	if err != nil {
		return "", "", err
	}
	src = filepath.Join(src, filepath.Base(rel))
	fi, err := os.Lstat(src)
	if err != nil {
		return "", "", model.Errorf(model.KindNotFound, "%s does not exist in the snapshot", rel)
	}
	if fi, err := os.Lstat(live); err != nil || !fi.IsDir() {
		return "", "", model.Errorf(model.KindNotFound, "share folder %s not found", live)
	}
	parent := live // original folder gone: restore into the share root
	if d := filepath.Dir(rel); d != "." {
		if p, err := walk(live, d); err == nil {
			if pfi, err := os.Lstat(p); err == nil && pfi.IsDir() {
				parent = p
			}
		}
	}
	for n := 1; n < 100; n++ {
		dst := filepath.Join(parent, RestoreName(filepath.Base(rel), fi.IsDir(), now, n))
		if _, err := os.Lstat(dst); os.IsNotExist(err) {
			return src, dst, nil
		}
	}
	return "", "", model.Errorf(model.KindBusy, "too many restored copies already")
}

// LiveIsSubvolume checks that a share folder can be snapshotted.
func LiveIsSubvolume(p string) bool { return fsx.IsSubvolume(p) }

// Create makes a read-only snapshot with btrbk's naming scheme.
func Create(ctx context.Context, run sysexec.Cmd, dir, group, live string, now time.Time) (string, error) {
	if !groupRe.MatchString(group) {
		return "", model.Errorf(model.KindInvalid, "invalid share name")
	}
	if !fsx.IsSubvolume(live) {
		return "", model.Errorf(model.KindInvalid, "%s is not a btrfs subvolume", live)
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return "", model.Errorf(model.KindNotFound, "snapshot directory %s does not exist", dir)
	}
	base := group + "." + now.Format("20060102T1504")
	name := base
	for i := 1; ; i++ {
		if _, err := os.Lstat(filepath.Join(dir, name)); os.IsNotExist(err) {
			break
		}
		name = fmt.Sprintf("%s_%d", base, i)
	}
	_, err := run(ctx, "", "btrfs", "subvolume", "snapshot", "-r", "--", live, filepath.Join(dir, name))
	return name, err
}
