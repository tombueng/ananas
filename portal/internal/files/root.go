package files

import (
	"errors"
	"os"
	"path"
	"strings"
	"sync/atomic"
	"syscall"

	"nasportal/internal/model"
)

// Wurzel is an opened share root. Everything below it is reached relative
// to fd and can never leave it.
type Root struct {
	Name string
	Info RootInfo
	fd   int
}

// openat2Fehlt is set once the kernel answered ENOSYS (before Linux 5.6).
var openat2Missing atomic.Bool

// OeffneWurzel opens a share root (O_PATH: needs search permission on the
// way there, not read permission on the folder itself).
func OpenRoot(name string, info RootInfo) (*Root, error) {
	if info.Path == "" || info.Path[0] != '/' {
		return nil, model.Errorf(model.KindUnavailable, "shared folder %q has no fixed folder", name)
	}
	fd, err := syscall.Open(info.Path, oPath|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, failure(err, name)
	}
	return &Root{Name: name, Info: info, fd: fd}, nil
}

func (w *Root) Close() error { return syscall.Close(w.fd) }

// oeffne opens rel below the root. A symbolic link may be followed as long
// as it stays inside the share (openat2 RESOLVE_BENEATH); without openat2
// no symbolic link is followed at all.
func (w *Root) open(rel string, flags int, mode uint32) (int, error) {
	if err := w.vetoPath(rel); err != nil {
		return -1, err
	}
	if rel == "" {
		rel = "."
	}
	flags |= syscall.O_CLOEXEC
	if flags&oPath == 0 {
		// 32-bit ARM: files over 2 GiB; openat2 refuses it together with O_PATH
		flags |= syscall.O_LARGEFILE
	}
	if !openat2Missing.Load() {
		fd, err := openat2(w.fd, rel, flags, mode, resolveBeneath|resolveNoMagiclinks)
		if err != syscall.ENOSYS {
			return fd, err
		}
		openat2Missing.Store(true)
	}
	return w.openStepWise(rel, flags, mode)
}

func (w *Root) openStepWise(rel string, flags int, mode uint32) (int, error) {
	if rel == "." {
		return syscall.Openat(w.fd, ".", flags, mode)
	}
	parts := strings.Split(rel, "/")
	cur := w.fd
	close := func() {
		if cur != w.fd {
			syscall.Close(cur)
		}
	}
	for _, t := range parts[:len(parts)-1] {
		if t == ".." || t == "." || t == "" {
			close()
			return -1, syscall.EXDEV
		}
		fd, err := syscall.Openat(cur, t, oPath|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
		if err != nil {
			err = linkFailure(cur, t, err)
			close()
			return -1, err
		}
		close()
		cur = fd
	}
	last := parts[len(parts)-1]
	fd, err := syscall.Openat(cur, last, flags|syscall.O_NOFOLLOW, mode)
	if err != nil {
		err = linkFailure(cur, last, err)
	}
	close()
	return fd, err
}

// linkFehler reports a refused symbolic link as ELOOP (O_NOFOLLOW together
// with O_DIRECTORY says ENOTDIR instead).
func linkFailure(dirfd int, name string, err error) error {
	if err != syscall.ENOTDIR && err != syscall.ELOOP {
		return err
	}
	var st syscall.Stat_t
	if fstatat(dirfd, name, &st, atSymlinkNofollow) == nil && st.Mode&syscall.S_IFMT == syscall.S_IFLNK {
		return syscall.ELOOP
	}
	return err
}

// eltern opens the parent folder of rel (O_PATH) and returns the last name.
func (w *Root) parents(rel string) (int, string, error) {
	if rel == "" {
		return -1, "", invalid("the shared folder itself cannot be changed")
	}
	if err := w.topDenied(rel); err != nil {
		return -1, "", err
	}
	dir, name := split(rel)
	if err := w.veto(name); err != nil {
		return -1, "", err
	}
	fd, err := w.open(dir, oPath|syscall.O_DIRECTORY, 0)
	if err != nil {
		return -1, "", failure(err, dir)
	}
	return fd, name, nil
}

// ordner opens a folder below the root as an O_PATH handle.
func (w *Root) folder(rel string) (int, error) {
	fd, err := w.open(rel, oPath|syscall.O_DIRECTORY, 0)
	if err != nil {
		return -1, failure(err, rel)
	}
	return fd, nil
}

// versteckt: names hidden by "veto files".
func (w *Root) hidden(name string) bool {
	for _, m := range w.Info.Veto {
		if ok, _ := path.Match(m, name); ok {
			return true
		}
	}
	return false
}

func (w *Root) veto(name string) error {
	if w.hidden(name) {
		return model.Errorf(model.KindNotFound, "%s: not found", name)
	}
	return nil
}

// hiddenIn is hidden for an entry of the folder rel: the top level also hides DenyTop.
func (w *Root) hiddenIn(rel, name string) bool {
	return w.hidden(name) || (rel == "" && w.denyTop(name))
}

func (w *Root) denyTop(name string) bool {
	for _, d := range w.Info.DenyTop {
		if name == d {
			return true
		}
	}
	return false
}

// topDenied refuses a path whose first component is in DenyTop.
func (w *Root) topDenied(rel string) error {
	if len(w.Info.DenyTop) == 0 || rel == "" {
		return nil
	}
	first, _, _ := strings.Cut(rel, "/")
	if w.denyTop(first) {
		return model.Errorf(model.KindNotFound, "%s: not found", first)
	}
	return nil
}

func (w *Root) vetoPath(rel string) error {
	if err := w.topDenied(rel); err != nil {
		return err
	}
	if len(w.Info.Veto) == 0 || rel == "" {
		return nil
	}
	for _, t := range strings.Split(rel, "/") {
		if err := w.veto(t); err != nil {
			return err
		}
	}
	return nil
}

// imPapierkorb reports whether rel is the recycle bin or lies inside it.
func (w *Root) imRecycleBin(rel string) bool {
	p := w.Info.RecycleBin
	return p != "" && (rel == p || strings.HasPrefix(rel, p+"/"))
}

// fehler turns a system error into a model error with a relative path.
func failure(err error, rel string) error {
	if err == nil {
		return nil
	}
	var me *model.Error
	if errors.As(err, &me) {
		return err
	}
	if rel == "" {
		rel = "/"
	}
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		if errors.Is(err, os.ErrNotExist) {
			return model.Errorf(model.KindNotFound, "%s: not found", rel)
		}
		return model.Errorf(model.KindInternal, "%s: %v", rel, err)
	}
	switch errno {
	case syscall.EACCES, syscall.EPERM:
		return model.Errorf(model.KindDenied, "%s: permission denied", rel)
	case syscall.ENOENT:
		return model.Errorf(model.KindNotFound, "%s: not found", rel)
	case syscall.EEXIST, syscall.ENOTEMPTY:
		return model.Errorf(model.KindConflict, "%s: already exists", rel)
	case syscall.EXDEV:
		return model.Errorf(model.KindDenied, "%s: leads outside the shared folder", rel)
	case syscall.ELOOP:
		return model.Errorf(model.KindDenied, "%s: symbolic link not followed", rel)
	case syscall.ENOTDIR:
		return model.Errorf(model.KindInvalid, "%s: not a folder", rel)
	case syscall.EISDIR:
		return model.Errorf(model.KindInvalid, "%s: is a folder", rel)
	case syscall.ENOSPC, syscall.EDQUOT:
		return model.Errorf(model.KindUnavailable, "%s: no space left", rel)
	case syscall.EROFS:
		return model.Errorf(model.KindDenied, "%s: read-only file system", rel)
	case syscall.ENAMETOOLONG:
		return model.Errorf(model.KindInvalid, "%s: name too long", rel)
	case syscall.EBUSY, syscall.ETXTBSY:
		return model.Errorf(model.KindBusy, "%s: in use", rel)
	}
	return model.Errorf(model.KindInternal, "%s: %v", rel, errno)
}
