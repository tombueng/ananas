package files

import (
	"archive/zip"
	"bufio"
	"compress/flate"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"nasportal/internal/model"
)

// Eintrag is one line of a folder listing.
type Entry struct {
	Name     string `json:"name"`
	Kind     string `json:"type"` // d folder, f file, l symbolic link, s other
	Size     int64  `json:"size,omitempty"`
	At       int64  `json:"time"`
	Readable bool   `json:"readable"`
	Writable bool   `json:"writable"`
	Target   string `json:"target,omitempty"` // links: d or f when it resolves inside the share
	Broken   bool   `json:"broken,omitempty"` // name is not valid UTF-8 (cannot be addressed)
}

// Posten reports a failed item of a multi-item operation.
type Item struct {
	Path    string `json:"path"`
	Art     string `json:"kind"`
	Failure string `json:"error"`
}

// Ergebnis of copy, move and delete.
type Result struct {
	Done    int    `json:"done"`
	Failure []Item `json:"error"`
}

type session struct {
	r     *bufio.Reader
	w     io.Writer
	a     Request
	roots map[string]*Root
	sent  bool
}

// Ausfuehren reads one Anfrage from r and carries it out, answering on w.
// `nasportal file` runs it with the user's identity; the demo runs it in
// process.
func Execute(r *bufio.Reader, w io.Writer) error {
	line, err := readLine(r, maxRequest)
	if err != nil {
		return fmt.Errorf("reading request: %w", err)
	}
	s := &session{r: r, w: w, roots: map[string]*Root{}}
	defer func() {
		for _, wz := range s.roots {
			wz.Close()
		}
	}()
	if err := json.Unmarshal(line, &s.a); err != nil {
		err = invalid("malformed request")
		writeLine(w, headerOff(err))
		return err
	}
	err = s.run()
	if err != nil && !s.sent {
		writeLine(w, headerOff(err))
	}
	return err
}

func (s *session) ok(k Header) error {
	k.OK = true
	s.sent = true
	return writeLine(s.w, k)
}

// json sends Kopf and a framed JSON document.
func (s *session) json(v any) error {
	if err := s.ok(Header{}); err != nil {
		return err
	}
	fw := NewFrameWriter(s.w)
	if err := json.NewEncoder(fw).Encode(v); err != nil {
		return err
	}
	return fw.Close()
}

func (s *session) run() error {
	if err := s.a.Job.Check(); err != nil {
		return err
	}
	if s.a.Op == OpShares {
		return s.shares()
	}
	for _, n := range s.a.SharesNeeded() {
		info, ok := s.a.Roots[n]
		if !ok {
			return model.Errorf(model.KindNotFound, "shared folder %q does not exist", n)
		}
		wz, err := OpenRoot(n, info)
		if err != nil {
			return err
		}
		s.roots[n] = wz
	}
	w := s.roots[s.a.Share]
	a := s.a
	switch a.Op {
	case OpList:
		return s.list(w, a.Path)
	case OpRead:
		return s.read(w, a.Path)
	case OpZip:
		return s.zip(w, a.Paths)
	case OpSearch:
		return s.search(w, a.Path, a.Search)
	case OpWrite:
		return s.write(w, a.Path, a.Name, a.Size, a.Conflict == "replace")
	case OpFolder:
		return s.folder(w, a.Path, a.Name)
	case OpRename:
		return s.rename(w, a.Path, a.Name)
	case OpMove, OpCopy:
		return s.transferAll(w, s.roots[a.targetShare()])
	case OpDelete:
		return s.delete(w, a.Paths, a.Permanent)
	}
	return invalid("unknown file operation %q", a.Op)
}

// ---------------------------------------------------------------- shares

type shareOff struct {
	Name       string `json:"name"`
	Comment    string `json:"comment,omitempty"`
	Writable   bool   `json:"writable"`
	RecycleBin bool   `json:"recycle_bin"`
	LocalOnly  bool   `json:"local_only,omitempty"`
}

// freigaben lists the shares the user can open and read.
func (s *session) shares() error {
	names := make([]string, 0, len(s.a.Roots))
	for n := range s.a.Roots {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool { return strings.ToLower(names[i]) < strings.ToLower(names[j]) })
	out := []shareOff{}
	for _, n := range names {
		info := s.a.Roots[n]
		wz, err := OpenRoot(n, info)
		if err != nil {
			continue
		}
		fd, err := syscall.Openat(wz.fd, ".", syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
		if err == nil {
			syscall.Close(fd)
			out = append(out, shareOff{Name: n, Comment: info.Comment, RecycleBin: info.RecycleBin != "", LocalOnly: info.LocalOnly,
				Writable: syscall.Faccessat(wz.fd, ".", 2|1, 0) == nil})
		}
		wz.Close()
	}
	return s.json(out)
}

// ---------------------------------------------------------------- listing

func kindFrom(mode uint32) string {
	switch mode & syscall.S_IFMT {
	case syscall.S_IFDIR:
		return "d"
	case syscall.S_IFREG:
		return "f"
	case syscall.S_IFLNK:
		return "l"
	}
	return "s"
}

const (
	rOK = 4
	wOK = 2
	xOK = 1
)

// eintrag describes name in the folder dirfd (rel: the folder's path).
func (w *Root) entry(dirfd int, rel, name string) (Entry, bool) {
	var st syscall.Stat_t
	if fstatat(dirfd, name, &st, atSymlinkNofollow) != nil {
		return Entry{}, false // gone meanwhile
	}
	e := Entry{Name: name, Kind: kindFrom(st.Mode), At: int64(st.Mtim.Sec), Broken: !utf8.ValidString(name)}
	switch e.Kind {
	case "d":
		e.Readable = syscall.Faccessat(dirfd, name, rOK|xOK, 0) == nil
		e.Writable = syscall.Faccessat(dirfd, name, wOK|xOK, 0) == nil
	case "f":
		e.Size = st.Size
		e.Readable = syscall.Faccessat(dirfd, name, rOK, 0) == nil
		e.Writable = syscall.Faccessat(dirfd, name, wOK, 0) == nil
	case "l":
		// follow only when the target stays inside the share
		if fd, err := w.open(Join(rel, name), oPath, 0); err == nil {
			var zt syscall.Stat_t
			if syscall.Fstat(fd, &zt) == nil && kindFrom(zt.Mode) != "l" {
				e.Target = kindFrom(zt.Mode)
				if e.Target == "f" {
					e.Size = zt.Size
				}
				e.Readable = e.Target == "d" || e.Target == "f"
			}
			syscall.Close(fd)
		}
	}
	return e, true
}

func (s *session) list(w *Root, rel string) error {
	fd, err := w.open(rel, syscall.O_RDONLY|syscall.O_DIRECTORY, 0)
	if err != nil {
		return failure(err, rel)
	}
	f := os.NewFile(uintptr(fd), "list")
	defer f.Close()
	writable := syscall.Faccessat(fd, ".", wOK|xOK, 0) == nil
	if err := s.ok(Header{}); err != nil {
		return err
	}
	fw := NewFrameWriter(s.w)
	pk, _ := json.Marshal(w.Info.RecycleBin)
	fmt.Fprintf(fw, `{"writable":%t,"recycle_bin":%s,"entries":[`, writable, pk)
	n := 0
	truncated := false
read:
	for {
		names, err := f.Readdirnames(512)
		for _, name := range names {
			if w.hiddenIn(rel, name) {
				continue
			}
			if n >= MaxList {
				truncated = true
				break read
			}
			e, ok := w.entry(fd, rel, name)
			if !ok {
				continue
			}
			b, _ := json.Marshal(e)
			if n > 0 {
				fw.Write([]byte{','})
			}
			fw.Write(b)
			n++
		}
		if err == io.EOF || len(names) == 0 {
			break
		}
		if err != nil {
			return failure(err, rel) // frame stream breaks off: the web sees it
		}
	}
	fmt.Fprintf(fw, `],"truncated":%t}`, truncated)
	return fw.Close()
}

// ---------------------------------------------------------------- reading

func (s *session) read(w *Root, rel string) error {
	fd, err := w.open(rel, syscall.O_RDONLY, 0)
	if err != nil {
		return failure(err, rel)
	}
	f := os.NewFile(uintptr(fd), "read")
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return failure(err, rel)
	}
	if st.IsDir() {
		return invalid("%s: is a folder", rel)
	}
	if !st.Mode().IsRegular() {
		return invalid("%s: not a regular file", rel)
	}
	if err := s.ok(Header{Size: st.Size(), At: st.ModTime().Unix()}); err != nil {
		return err
	}
	line, err := readLine(s.r, 256)
	if err != nil {
		return nil // the web process did not want the contents (HEAD, 304)
	}
	var v struct {
		From int64 `json:"from"`
	}
	if json.Unmarshal(line, &v) != nil || v.From < 0 || v.From > st.Size() {
		return invalid("invalid offset")
	}
	if _, err := f.Seek(v.From, io.SeekStart); err != nil {
		return failure(err, rel)
	}
	fw := NewFrameWriter(s.w)
	buf := make([]byte, frameSize)
	if _, err := io.CopyBuffer(fw, struct{ io.Reader }{f}, buf); err != nil {
		return err
	}
	return fw.Close()
}

// ---------------------------------------------------------------- zip

// already compressed formats are stored, everything else deflated quickly
var packed = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true, ".heic": true,
	".heif": true, ".avif": true, ".mp4": true, ".m4v": true, ".mkv": true, ".mov": true, ".avi": true, ".webm": true,
	".mp3": true, ".m4a": true, ".aac": true, ".ogg": true, ".opus": true, ".flac": true, ".zip": true, ".gz": true,
	".tgz": true, ".xz": true, ".zst": true, ".bz2": true, ".7z": true, ".rar": true, ".pdf": true, ".docx": true,
	".xlsx": true, ".pptx": true, ".odt": true, ".ods": true, ".odp": true, ".iso": true, ".dmg": true, ".jxl": true}

type zipper struct {
	w       *Root
	zw      *zip.Writer
	skipped []string
}

func (z *zipper) skip(arc, reason string) {
	if len(z.skipped) < 10000 {
		z.skipped = append(z.skipped, arc+": "+reason)
	}
}

func (s *session) zip(w *Root, paths []string) error {
	type source struct {
		fd   int
		name string
		rel  string
	}
	var qs []source
	defer func() {
		for _, q := range qs {
			syscall.Close(q.fd)
		}
	}()
	for _, p := range paths {
		dfd, name, err := w.parents(p)
		if err != nil {
			return err
		}
		qs = append(qs, source{dfd, name, p})
		var st syscall.Stat_t
		if err := fstatat(dfd, name, &st, atSymlinkNofollow); err != nil {
			return failure(err, p)
		}
	}
	if err := s.ok(Header{}); err != nil {
		return err
	}
	fw := NewFrameWriter(s.w)
	zw := zip.NewWriter(fw)
	zw.RegisterCompressor(zip.Deflate, func(out io.Writer) (io.WriteCloser, error) {
		return flate.NewWriter(out, flate.BestSpeed)
	})
	z := &zipper{w: w, zw: zw}
	for _, q := range qs {
		if err := z.entry(q.fd, q.name, q.name, q.rel, 0); err != nil {
			return err
		}
	}
	if len(z.skipped) > 0 {
		wr, err := zw.CreateHeader(&zip.FileHeader{Name: "_skipped-files.txt", Method: zip.Deflate, Modified: time.Now()})
		if err != nil {
			return err
		}
		io.WriteString(wr, "Not in this archive / nicht in diesem Archiv:\n\n"+strings.Join(z.skipped, "\n")+"\n")
	}
	if err := zw.Close(); err != nil {
		return err
	}
	return fw.Close()
}

// eintrag adds name (in folder dirfd) as arc. Unreadable items are listed
// in _skipped-files.txt; a failing read in the middle of a file ends the
// archive (the web process then breaks the download off).
func (z *zipper) entry(dirfd int, name, arc, rel string, depth int) error {
	if z.w.hidden(name) || (depth > 0 && z.w.Info.RecycleBin != "" && rel == z.w.Info.RecycleBin) {
		return nil
	}
	var st syscall.Stat_t
	if err := fstatat(dirfd, name, &st, atSymlinkNofollow); err != nil {
		z.skip(arc, err.Error())
		return nil
	}
	mtime := time.Unix(int64(st.Mtim.Sec), 0)
	switch kindFrom(st.Mode) {
	case "d":
		if depth >= MaxDepth {
			z.skip(arc, "folders nested too deeply")
			return nil
		}
		fd, err := syscall.Openat(dirfd, name, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
		if err != nil {
			z.skip(arc+"/", err.Error())
			return nil
		}
		defer syscall.Close(fd)
		if _, err := z.zw.CreateHeader(&zip.FileHeader{Name: arc + "/", Method: zip.Store, Modified: mtime}); err != nil {
			return err
		}
		names, err := allNames(fd)
		if err != nil {
			z.skip(arc+"/", err.Error())
		}
		sort.Strings(names)
		for _, n := range names {
			if err := z.entry(fd, n, arc+"/"+n, rel+"/"+n, depth+1); err != nil {
				return err
			}
		}
		return nil
	case "f":
		fd, err := syscall.Openat(dirfd, name, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
		if err != nil {
			z.skip(arc, err.Error())
			return nil
		}
		f := os.NewFile(uintptr(fd), arc)
		defer f.Close()
		m := zip.Deflate
		if packed[strings.ToLower(path.Ext(name))] {
			m = zip.Store
		}
		wr, err := z.zw.CreateHeader(&zip.FileHeader{Name: arc, Method: m, Modified: mtime})
		if err != nil {
			return err
		}
		_, err = io.Copy(wr, struct{ io.Reader }{f})
		return err
	case "l":
		z.skip(arc, "symbolic link")
	default:
		z.skip(arc, "special file")
	}
	return nil
}

// alleNamen reads all names of an opened folder (fd stays open).
func allNames(fd int) ([]string, error) {
	dup, err := syscall.Dup(fd)
	if err != nil {
		return nil, err
	}
	syscall.CloseOnExec(dup)
	f := os.NewFile(uintptr(dup), "folder")
	defer f.Close()
	var out []string
	for {
		n, err := f.Readdirnames(1024)
		out = append(out, n...)
		if err == io.EOF || len(n) == 0 {
			return out, nil
		}
		if err != nil {
			return out, err
		}
	}
}

// ---------------------------------------------------------------- search

// Treffer of a search: an entry with the folder it was found in.
type Hits struct {
	Entry
	Folder string `json:"folders"`
}

type searcher struct {
	w             *Root
	fw            *FrameWriter
	muster        string
	wild          bool
	to            time.Time
	visited       int
	hits          int
	abort         string
	offRecyclebin bool
}

const (
	suchAt    = 15 * time.Second
	suchScope = 300000
	suchDepth = 24
)

func (s *session) search(w *Root, rel, q string) error {
	fd, err := w.open(rel, syscall.O_RDONLY|syscall.O_DIRECTORY, 0)
	if err != nil {
		return failure(err, rel)
	}
	defer syscall.Close(fd)
	if err := s.ok(Header{}); err != nil {
		return err
	}
	fw := NewFrameWriter(s.w)
	q = strings.ToLower(q)
	su := &searcher{w: w, fw: fw, muster: q, wild: strings.ContainsAny(q, "*?["), to: time.Now().Add(suchAt),
		offRecyclebin: !w.imRecycleBin(rel)}
	if su.wild {
		if _, err := path.Match(q, ""); err != nil {
			su.wild = false
		}
	}
	fw.WriteString(`{"hits":[`)
	su.folder(fd, rel, 0)
	b, _ := json.Marshal(su.abort)
	fmt.Fprintf(fw, `],"aborted":%s}`, b)
	return fw.Close()
}

func (su *searcher) matches(name string) bool {
	n := strings.ToLower(name)
	if su.wild {
		ok, _ := path.Match(su.muster, n)
		return ok
	}
	return strings.Contains(n, su.muster)
}

func (su *searcher) folder(fd int, rel string, depth int) {
	names, _ := allNames(fd)
	sort.Strings(names)
	var below []string
	for _, n := range names {
		if su.abort != "" {
			return
		}
		su.visited++
		if su.visited > suchScope {
			su.abort = "scope"
			return
		}
		if su.visited%256 == 0 && time.Now().After(su.to) {
			su.abort = "time"
			return
		}
		if su.w.hiddenIn(rel, n) {
			continue
		}
		path := Join(rel, n)
		if su.offRecyclebin && su.w.Info.RecycleBin != "" && path == su.w.Info.RecycleBin {
			continue
		}
		var st syscall.Stat_t
		if fstatat(fd, n, &st, atSymlinkNofollow) != nil {
			continue
		}
		if su.matches(n) {
			if e, ok := su.w.entry(fd, rel, n); ok {
				b, _ := json.Marshal(Hits{Entry: e, Folder: rel})
				if su.hits > 0 {
					su.fw.Write([]byte{','})
				}
				su.fw.Write(b)
				su.hits++
				if su.hits >= MaxHits {
					su.abort = "hits"
					return
				}
			}
		}
		if kindFrom(st.Mode) == "d" {
			below = append(below, n)
		}
	}
	if depth >= suchDepth {
		return
	}
	for _, n := range below {
		if su.abort != "" {
			return
		}
		sub, err := syscall.Openat(fd, n, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
		if err != nil {
			continue
		}
		su.folder(sub, Join(rel, n), depth+1)
		syscall.Close(sub)
	}
}

// ---------------------------------------------------------------- writing

func tempName(art string) string {
	var b [6]byte
	rand.Read(b[:])
	return ".nasportal-" + art + "-" + hex.EncodeToString(b[:]) + ".part"
}

// newNameIn is newName for a new entry in the folder dir: the names of DenyTop are taken at the top level.
func (w *Root) newNameIn(dir, name string) error {
	if dir == "" && w.denyTop(name) {
		return invalid("the name %q is reserved on this shared folder", name)
	}
	return w.newName(name)
}

func (w *Root) newName(name string) error {
	if w.hidden(name) {
		return invalid("the name %q is reserved on this shared folder", name)
	}
	return nil
}

// schreiben receives an upload: Kopf "ready", exactly groesse bytes, a
// second Kopf with the result. Until the last byte the data goes into a
// hidden temporary file; an upload that breaks off leaves nothing behind.
func (s *session) write(w *Root, dir, name string, size int64, replace bool) error {
	rel := Join(dir, name)
	if err := w.newNameIn(dir, name); err != nil {
		return err
	}
	dfd, err := w.folder(dir)
	if err != nil {
		return err
	}
	defer syscall.Close(dfd)
	var st syscall.Stat_t
	if fstatat(dfd, name, &st, atSymlinkNofollow) == nil {
		if kindFrom(st.Mode) == "d" {
			return model.Errorf(model.KindConflict, "%s: a folder with this name exists", rel)
		}
		if !replace {
			return model.Errorf(model.KindConflict, "%s: already exists", rel)
		}
	}
	var sf syscall.Statfs_t
	if syscall.Fstatfs(dfd, &sf) == nil && uint64(sf.Bavail)*uint64(sf.Bsize) < uint64(size) {
		return model.Errorf(model.KindUnavailable, "%s: not enough free space", rel)
	}
	tmp := tempName("upload")
	fd, err := syscall.Openat(dfd, tmp, syscall.O_WRONLY|syscall.O_CREAT|syscall.O_EXCL|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0o666)
	if err != nil {
		return failure(err, rel)
	}
	f := os.NewFile(uintptr(fd), tmp)
	way := func() {
		f.Close()
		unlinkat(dfd, tmp, 0)
	}
	if err := s.ok(Header{}); err != nil {
		way()
		return err
	}
	end := func(err error) error {
		if err != nil {
			way()
			writeLine(s.w, headerOff(err))
			return err
		}
		return writeLine(s.w, Header{OK: true, Size: size})
	}
	n, err := io.CopyBuffer(f, io.LimitReader(s.r, size), make([]byte, frameSize))
	if err != nil {
		return end(failure(err, rel))
	}
	if n < size {
		return end(model.Errorf(model.KindInvalid, "%s: upload broke off", rel))
	}
	if err := f.Close(); err != nil {
		unlinkat(dfd, tmp, 0)
		writeLine(s.w, headerOff(failure(err, rel)))
		return err
	}
	if replace {
		err = syscall.Renameat(dfd, tmp, dfd, name)
	} else {
		err = renameFresh(dfd, tmp, dfd, name)
	}
	if err != nil {
		unlinkat(dfd, tmp, 0)
		err = failure(err, rel)
		writeLine(s.w, headerOff(err))
		return err
	}
	return writeLine(s.w, Header{OK: true, Size: n})
}

func (s *session) folder(w *Root, dir, name string) error {
	if err := w.newNameIn(dir, name); err != nil {
		return err
	}
	dfd, err := w.folder(dir)
	if err != nil {
		return err
	}
	defer syscall.Close(dfd)
	if err := syscall.Mkdirat(dfd, name, 0o777); err != nil {
		return failure(err, Join(dir, name))
	}
	return s.json(map[string]string{"path": Join(dir, name)})
}

func (s *session) rename(w *Root, rel, fresh string) error {
	rdir, _ := split(rel)
	if err := w.newNameIn(rdir, fresh); err != nil {
		return err
	}
	if w.Info.RecycleBin != "" && rel == w.Info.RecycleBin {
		return model.Errorf(model.KindDenied, "the recycle bin cannot be renamed")
	}
	dfd, alt, err := w.parents(rel)
	if err != nil {
		return err
	}
	defer syscall.Close(dfd)
	dir, _ := split(rel)
	if alt != fresh {
		if err := renameFresh(dfd, alt, dfd, fresh); err != nil {
			return failure(err, Join(dir, fresh))
		}
	}
	return s.json(map[string]string{"path": Join(dir, fresh)})
}

// ---------------------------------------------------------------- copy, move

// freierName finds "name (2).ext", "name (3).ext" … in the folder dfd.
func freeName(dfd int, name string, folder bool) (string, error) {
	basis, ext := name, ""
	if !folder {
		if e := path.Ext(name); e != "" && e != name {
			basis, ext = strings.TrimSuffix(name, e), e
		}
	}
	var st syscall.Stat_t
	for i := 2; i < 1000; i++ {
		n := basis + " (" + strconv.Itoa(i) + ")" + ext
		if len(n) > MaxName {
			break
		}
		if fstatat(dfd, n, &st, atSymlinkNofollow) != nil {
			return n, nil
		}
	}
	return "", model.Errorf(model.KindConflict, "%s: no free name found", name)
}

type inode struct {
	dev uint64
	ino uint64
}

// vorfahren collects folder dfd and all folders above it (as far as the
// user can see), so a folder is never copied into itself – also not when
// two shares overlap.
func ancestors(dfd int) map[inode]bool {
	out := map[inode]bool{}
	cur, err := syscall.Openat(dfd, ".", oPath|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return out
	}
	for i := 0; i < 256; i++ {
		var st syscall.Stat_t
		if syscall.Fstat(cur, &st) != nil {
			break
		}
		k := inode{uint64(st.Dev), uint64(st.Ino)}
		if out[k] {
			break // reached "/"
		}
		out[k] = true
		up, err := syscall.Openat(cur, "..", oPath|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
		if err != nil {
			break
		}
		syscall.Close(cur)
		cur = up
	}
	syscall.Close(cur)
	return out
}

func (s *session) transferAll(w, zw *Root) error {
	a := s.a
	isCopy := a.Op == OpCopy
	zfd, err := zw.folder(a.Target)
	if err != nil {
		return err
	}
	defer syscall.Close(zfd)
	top := ancestors(zfd)
	res := Result{Failure: []Item{}}
	for _, src := range a.Paths {
		if err := s.transfer(w, src, zw, zfd, top, isCopy); err != nil {
			res.Failure = append(res.Failure, Item{Path: src, Art: string(model.KindOf(err)), Failure: err.Error()})
		} else {
			res.Done++
		}
	}
	if err := s.json(res); err != nil {
		return err
	}
	return summary(res)
}

func summary(res Result) error {
	switch len(res.Failure) {
	case 0:
		return nil
	case 1:
		return errors.New(res.Failure[0].Failure)
	}
	return fmt.Errorf("%d of %d items failed, first: %s", len(res.Failure), len(res.Failure)+res.Done, res.Failure[0].Failure)
}

func (s *session) transfer(w *Root, src string, zw *Root, zfd int, top map[inode]bool, isCopy bool) error {
	a := s.a
	sdir, _ := split(src)
	same := w == zw
	if same && (a.Target == src || strings.HasPrefix(a.Target, src+"/")) {
		return invalid("%s: a folder cannot be moved or copied into itself", src)
	}
	if same && !isCopy && sdir == a.Target {
		return nil // already there
	}
	if !isCopy && w.Info.RecycleBin != "" && src == w.Info.RecycleBin {
		return model.Errorf(model.KindDenied, "the recycle bin cannot be moved")
	}
	sfd, name, err := w.parents(src)
	if err != nil {
		return err
	}
	defer syscall.Close(sfd)
	if err := zw.newNameIn(a.Target, name); err != nil {
		return err
	}
	var sst syscall.Stat_t
	if err := fstatat(sfd, name, &sst, atSymlinkNofollow); err != nil {
		return failure(err, src)
	}
	isFolder := kindFrom(sst.Mode) == "d"
	if isFolder && top[inode{uint64(sst.Dev), uint64(sst.Ino)}] {
		return invalid("%s: a folder cannot be moved or copied into itself", src)
	}
	zname := name
	replace, mix := false, false
	var zst syscall.Stat_t
	if fstatat(zfd, zname, &zst, atSymlinkNofollow) == nil {
		targetFolder := kindFrom(zst.Mode) == "d"
		mode := a.Conflict
		if same && isCopy && sdir == a.Target {
			mode = "both" // copy into the same folder: always a new name
		}
		switch {
		case mode == "both":
			if zname, err = freeName(zfd, name, isFolder); err != nil {
				return err
			}
		case mode == "replace" && !targetFolder && !isFolder:
			replace = true
		case mode == "replace" && targetFolder && isFolder && isCopy:
			mix = true
		case targetFolder != isFolder || mode == "replace":
			return model.Errorf(model.KindConflict, "%s: a %s with this name exists", Join(a.Target, name), map[bool]string{true: "folder", false: "file"}[targetFolder])
		default:
			return model.Errorf(model.KindConflict, "%s: already exists", Join(a.Target, name))
		}
	}
	target := Join(a.Target, zname)
	if !isCopy {
		if replace {
			err = syscall.Renameat(sfd, name, zfd, zname)
		} else {
			err = renameFresh(sfd, name, zfd, zname)
		}
		if err != syscall.EXDEV {
			return failure(err, target)
		}
		// another file system or btrfs subvolume: copy, then remove
		if err := copyEntry(w, sfd, name, zw, zfd, zname, target, replace, false, 0); err != nil {
			return err
		}
		return failure(remove(sfd, name, 0), src)
	}
	return copyEntry(w, sfd, name, zw, zfd, zname, target, replace, mix, 0)
}

// kopiere copies name (folder sfd) to zname (folder zfd). Folders are
// merged when mischen is set (files in them are then replaced). Symbolic
// links and special files inside folders are left out.
func copyEntry(w *Root, sfd int, name string, zw *Root, zfd int, zname, target string, replace, mix bool, depth int) error {
	if depth > MaxDepth {
		return invalid("%s: folders nested too deeply", target)
	}
	var st syscall.Stat_t
	if err := fstatat(sfd, name, &st, atSymlinkNofollow); err != nil {
		return failure(err, target)
	}
	switch kindFrom(st.Mode) {
	case "d":
		if err := syscall.Mkdirat(zfd, zname, 0o777); err != nil && !(err == syscall.EEXIST && mix) {
			return failure(err, target)
		}
		src, err := syscall.Openat(sfd, name, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
		if err != nil {
			return failure(err, target)
		}
		defer syscall.Close(src)
		dst, err := syscall.Openat(zfd, zname, oPath|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
		if err != nil {
			return failure(err, target)
		}
		defer syscall.Close(dst)
		names, err := allNames(src)
		if err != nil {
			return failure(err, target)
		}
		for _, n := range names {
			if w.hidden(n) || zw.hidden(n) {
				continue
			}
			var nst syscall.Stat_t
			if fstatat(src, n, &nst, atSymlinkNofollow) != nil {
				continue
			}
			if t := kindFrom(nst.Mode); t != "d" && t != "f" {
				continue
			}
			if err := copyEntry(w, src, n, zw, dst, n, Join(target, n), mix, mix, depth+1); err != nil {
				return err
			}
		}
		return nil
	case "f":
		return copyFile(sfd, name, zfd, zname, target, st, replace)
	case "l":
		return invalid("%s: symbolic links are not copied", target)
	}
	return invalid("%s: special files are not copied", target)
}

func copyFile(sfd int, name string, zfd int, zname, target string, st syscall.Stat_t, replace bool) error {
	in, err := syscall.Openat(sfd, name, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return failure(err, target)
	}
	src := os.NewFile(uintptr(in), name)
	defer src.Close()
	tmp := tempName("copy")
	out, err := syscall.Openat(zfd, tmp, syscall.O_WRONLY|syscall.O_CREAT|syscall.O_EXCL|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0o666)
	if err != nil {
		return failure(err, target)
	}
	dst := os.NewFile(uintptr(out), tmp)
	// io.Copy between two files uses copy_file_range: a reflink on btrfs
	if _, err := io.Copy(dst, src); err != nil {
		dst.Close()
		unlinkat(zfd, tmp, 0)
		return failure(err, target)
	}
	tv := []syscall.Timeval{syscall.NsecToTimeval(time.Now().UnixNano()),
		syscall.NsecToTimeval(int64(st.Mtim.Sec)*1e9 + int64(st.Mtim.Nsec))}
	syscall.Futimes(out, tv)
	if err := dst.Close(); err != nil {
		unlinkat(zfd, tmp, 0)
		return failure(err, target)
	}
	if replace {
		err = syscall.Renameat(zfd, tmp, zfd, zname)
	} else {
		err = renameFresh(zfd, tmp, zfd, zname)
	}
	if err != nil {
		unlinkat(zfd, tmp, 0)
		return failure(err, target)
	}
	return nil
}

// ---------------------------------------------------------------- delete

// entferne deletes name in folder dirfd, folders recursively, without
// following symbolic links.
func remove(dirfd int, name string, depth int) error {
	err := unlinkat(dirfd, name, 0)
	if err == nil || err == syscall.ENOENT {
		return nil
	}
	if err != syscall.EISDIR && err != syscall.EPERM {
		return err
	}
	if depth > 256 {
		return syscall.ELOOP
	}
	sub, err := syscall.Openat(dirfd, name, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer syscall.Close(sub)
	for round := 0; round < 3; round++ {
		names, err := allNames(sub)
		if err != nil {
			return err
		}
		for _, n := range names {
			if err := remove(sub, n, depth+1); err != nil {
				return err
			}
		}
		err = unlinkat(dirfd, name, atRemovedir)
		if err != syscall.ENOTEMPTY && err != syscall.EEXIST {
			return err
		}
	}
	return syscall.ENOTEMPTY
}

// mkdirAlle creates rel below the root (folder by folder, no symbolic
// links) and returns an O_PATH handle.
func (w *Root) mkdirAll(rel string, mode uint32) (int, error) {
	cur, err := syscall.Openat(w.fd, ".", oPath|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	if rel == "" {
		return cur, nil
	}
	for _, t := range strings.Split(rel, "/") {
		if err := syscall.Mkdirat(cur, t, mode); err != nil && err != syscall.EEXIST {
			syscall.Close(cur)
			return -1, err
		}
		next, err := syscall.Openat(cur, t, oPath|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
		syscall.Close(cur)
		if err != nil {
			return -1, err
		}
		cur = next
	}
	return cur, nil
}

// inPapierkorb moves rel into the share's recycle bin like Samba's
// vfs_recycle: keeptree keeps the folder structure; an existing name gets
// "Copy #n of …" (recycle:versions). Nothing is ever overwritten.
func (w *Root) inRecycleBin(rel string) error {
	dfd, name, err := w.parents(rel)
	if err != nil {
		return err
	}
	defer syscall.Close(dfd)
	var st syscall.Stat_t
	if err := fstatat(dfd, name, &st, atSymlinkNofollow); err != nil {
		return failure(err, rel)
	}
	target := w.Info.RecycleBin
	if w.Info.RecycleBinTree {
		dir, _ := split(rel)
		target = Join(target, dir)
	}
	mode := w.Info.RecycleBinMode
	if mode == 0 {
		mode = 0o700
	}
	pfd, err := w.mkdirAll(target, mode)
	if err != nil {
		return failure(err, target)
	}
	defer syscall.Close(pfd)
	zname := name
	for i := 1; ; i++ {
		err = renameFresh(dfd, name, pfd, zname)
		if err != syscall.EEXIST || i > 999 {
			break
		}
		zname = "Copy #" + strconv.Itoa(i) + " of " + name
		if len(zname) > MaxName {
			break
		}
	}
	if err == syscall.EXDEV {
		return model.Errorf(model.KindConflict, "%s: cannot be moved to the recycle bin (different file system) – delete it permanently", rel)
	}
	return failure(err, rel)
}

func (s *session) delete(w *Root, paths []string, permanent bool) error {
	if !permanent && w.Info.RecycleBin == "" {
		return model.Errorf(model.KindConflict, "shared folder %q has no recycle bin – delete permanently?", w.Name)
	}
	res := Result{Failure: []Item{}}
	for _, p := range paths {
		var err error
		switch {
		case permanent:
			if w.Info.RecycleBin != "" && p == w.Info.RecycleBin {
				err = s.empty(w)
				break
			}
			var dfd int
			var name string
			if dfd, name, err = w.parents(p); err == nil {
				err = failure(remove(dfd, name, 0), p)
				syscall.Close(dfd)
			}
		case w.imRecycleBin(p):
			err = model.Errorf(model.KindConflict, "%s: already in the recycle bin – delete permanently?", p)
		default:
			err = w.inRecycleBin(p)
		}
		if err != nil {
			res.Failure = append(res.Failure, Item{Path: p, Art: string(model.KindOf(err)), Failure: err.Error()})
		} else {
			res.Done++
		}
	}
	if err := s.json(res); err != nil {
		return err
	}
	return summary(res)
}

// leere empties the recycle bin but keeps the folder itself.
func (s *session) empty(w *Root) error {
	fd, err := w.open(w.Info.RecycleBin, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return failure(err, w.Info.RecycleBin)
	}
	defer syscall.Close(fd)
	names, err := allNames(fd)
	if err != nil {
		return failure(err, w.Info.RecycleBin)
	}
	for _, n := range names {
		if err := remove(fd, n, 0); err != nil {
			return failure(err, Join(w.Info.RecycleBin, n))
		}
	}
	return nil
}
