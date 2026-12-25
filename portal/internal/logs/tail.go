package logs

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Tail is the end of a log file.
type Tail struct {
	Lines []string
	// Cut: the file is longer than what was read, so older lines exist.
	Cut bool
	// MTime is the modification time (unix ms), 0 when unknown.
	MTime int64
}

const maxLineBytes = 8 << 10

// ReadTail reads the last maxBytes of r (size bytes long) by seeking to the end, so a huge
// file costs no more than a small one. When the read starts inside a line, that first
// (incomplete) line is dropped. Lines longer than 8 KiB are cut.
func ReadTail(r io.ReaderAt, size, maxBytes int64) (Tail, error) {
	if maxBytes <= 0 {
		maxBytes = FileTailBytes
	}
	start := size - maxBytes
	if start < 0 {
		start = 0
	}
	n := size - start
	// one byte more in front shows whether the first line starts at a line start
	probe := int64(0)
	if start > 0 {
		probe = 1
	}
	buf := make([]byte, n+probe)
	got, err := r.ReadAt(buf, start-probe)
	if err != nil && !errors.Is(err, io.EOF) {
		return Tail{}, err
	}
	buf = buf[:got]
	t := Tail{Cut: start > 0}
	if probe == 1 && len(buf) > 0 {
		if buf[0] != '\n' {
			// inside a line: skip it up to the next line break
			i := bytes.IndexByte(buf[1:], '\n')
			if i < 0 {
				return t, nil
			}
			buf = buf[1+i+1:]
		} else {
			buf = buf[1:]
		}
	}
	for _, l := range strings.Split(strings.TrimRight(string(buf), "\n"), "\n") {
		l = strings.TrimRight(l, "\r")
		if l == "" {
			continue
		}
		if len(l) > maxLineBytes {
			l = strings.ToValidUTF8(l[:maxLineBytes], "") + " …"
		}
		t.Lines = append(t.Lines, strings.ToValidUTF8(l, "�"))
	}
	return t, nil
}

// siteLogFiles are the only files of a site folder that can be read (below logs/).
var siteLogFiles = map[string]string{"access": "access.log", "error": "error.log"}

// OpenSiteLog reads the end of logs/access.log or logs/error.log of a site. dir is the
// site folder (from the hosting store, never from the caller); which is "access" or "error".
// The file is opened inside the folder with os.Root, so no ".." and no symlink can lead
// out of it, and a symlink or any other non-regular file is refused outright (a container
// controls the content of logs/, so it must not be able to point the root helper elsewhere).
func OpenSiteLog(dir, which string, maxBytes int64) (Tail, error) {
	name, ok := siteLogFiles[which]
	if !ok {
		return Tail{}, invalid("unknown log file")
	}
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
		return Tail{}, invalid("bad site folder")
	}
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		return Tail{}, unavailable("the site folder is not available")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return Tail{}, unavailable("the site folder is not available")
	}
	defer root.Close()
	rel := path.Join("logs", name)
	if fi, err := root.Lstat("logs"); err != nil || !fi.IsDir() {
		return Tail{}, nil // no logs folder (or not a plain folder): nothing to read
	}
	fi, err := root.Lstat(rel)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return Tail{}, nil
		}
		return Tail{}, unavailable("the log file cannot be read")
	}
	if !fi.Mode().IsRegular() {
		return Tail{}, unavailable("the log file is not a plain file")
	}
	f, err := root.Open(rel)
	if err != nil {
		return Tail{}, unavailable("the log file cannot be read")
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || !os.SameFile(fi, st) {
		return Tail{}, unavailable("the log file changed while it was opened")
	}
	t, err := ReadTail(f, st.Size(), maxBytes)
	t.MTime = st.ModTime().UnixMilli()
	return t, err
}

// OpenPlainFile reads the end of one fixed file (the Samba log); symlinks are refused.
func OpenPlainFile(file string, maxBytes int64) (Tail, error) {
	if !filepath.IsAbs(file) || filepath.Clean(file) != file {
		return Tail{}, invalid("bad path")
	}
	dir, name := filepath.Split(file)
	root, err := os.OpenRoot(filepath.Clean(dir))
	if err != nil {
		return Tail{}, nil
	}
	defer root.Close()
	fi, err := root.Lstat(name)
	if err != nil || !fi.Mode().IsRegular() {
		return Tail{}, nil
	}
	f, err := root.Open(name)
	if err != nil {
		return Tail{}, nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !os.SameFile(fi, st) {
		return Tail{}, nil
	}
	t, err := ReadTail(f, st.Size(), maxBytes)
	t.MTime = st.ModTime().UnixMilli()
	return t, err
}
