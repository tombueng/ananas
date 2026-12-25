package files

import (
	"archive/zip"
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"nasportal/internal/model"
	"nasportal/internal/samba"
)

// The test binary doubles as the child process (TestStarteKindprozess).
func TestMain(m *testing.M) {
	if os.Getenv("NASPORTAL_DATEI_KIND") == "1" {
		os.Exit(KindMain())
	}
	os.Exit(m.Run())
}

func TestCleanRel(t *testing.T) {
	ok := map[string]string{"": "", ".": "", "a": "a", "a/b": "a/b", "a//b/": "a/b", "./a/./b": "a/b", "ä ö/#recycle": "ä ö/#recycle"}
	for in, want := range ok {
		got, err := CleanRel(in)
		if err != nil || got != want {
			t.Errorf("CleanRel(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"..", "../x", "a/../../b", "a/..", "/etc/passwd", "/", "a\x00b", strings.Repeat("x", 256),
		strings.Repeat("a/", 3000)} {
		if _, err := CleanRel(in); model.KindOf(err) != model.KindInvalid {
			t.Errorf("CleanRel(%q) accepted (%v)", in, err)
		}
	}
}

func TestCheckName(t *testing.T) {
	for _, n := range []string{"a", "Datei (2).txt", "#recycle", ".versteckt", "ü€", strings.Repeat("x", 255)} {
		if err := CheckName(n); err != nil {
			t.Errorf("PruefeName(%q): %v", n, err)
		}
	}
	for _, n := range []string{"", ".", "..", "a/b", "a\x00", "a\nb", "\x7f", strings.Repeat("x", 256), "\xff\xfe"} {
		if CheckName(n) == nil {
			t.Errorf("PruefeName(%q) accepted", n)
		}
	}
}

func TestCheck(t *testing.T) {
	bad := []Job{
		{Op: "exec", Share: "share"},
		{Op: OpList},
		{Op: OpList, Share: "../etc"},
		{Op: OpList, Share: "share", Path: "../x"},
		{Op: OpRead, Share: "share"},
		{Op: OpDelete, Share: "share", Paths: []string{""}},
		{Op: OpDelete, Share: "share", Paths: []string{"a", "/etc"}},
		{Op: OpMove, Share: "share", Paths: []string{"a"}, Target: "../b"},
		{Op: OpFolder, Share: "share", Name: "a/b"},
		{Op: OpRename, Share: "share", Name: "x"},
		{Op: OpWrite, Share: "share", Name: "x", Size: -1},
		{Op: OpSearch, Share: "share", Search: "  "},
		{Op: OpCopy, Share: "share", Paths: []string{"a"}, Conflict: "egal"},
		{Op: OpZip, Share: "share", Paths: make([]string, MaxPaths+1)},
	}
	for _, a := range bad {
		if err := a.Check(); model.KindOf(err) != model.KindInvalid {
			t.Errorf("%+v accepted (%v)", a, err)
		}
	}
	a := Job{Op: OpList, Share: "share", Path: "./a//b/"}
	if err := a.Check(); err != nil || a.Path != "a/b" {
		t.Errorf("normalised %q, %v", a.Path, err)
	}
}

func TestAccountOff(t *testing.T) {
	passwd := []byte("root:x:0:0:root:/root:/bin/bash\nalice:x:1026:100:Alice:/home/alice:/bin/bash\n")
	group := []byte("users:x:100:\nsudo:x:27:alice\nadministrators:x:1101:alice,anna\ndocker:x:106:anna\n")
	k, err := AccountOff(passwd, group, "alice")
	if err != nil || k.UID != 1026 || k.GID != 100 || k.Home != "/home/alice" {
		t.Fatalf("%+v %v", k, err)
	}
	sort.Slice(k.Groups, func(i, j int) bool { return k.Groups[i] < k.Groups[j] })
	if fmt.Sprint(k.Groups) != "[27 100 1101]" {
		t.Errorf("groups %v", k.Groups)
	}
	if _, err := AccountOff(passwd, group, "mallory"); model.KindOf(err) != model.KindDenied {
		t.Errorf("unknown user: %v", err)
	}
}

func TestRootsOff(t *testing.T) {
	conf, err := samba.Parse([]byte(`
[global]
veto files = /@eaDir/.SynoWorkingDir/
[share]
path = /volume1/share
comment = Gemeinsam
vfs objects = shadow_copy2 recycle
recycle:repository = #recycle
recycle:keeptree = yes
recycle:directory_mode = 0775
[home]
path = /srv/samba-home/%U
[homes]
comment = Home
[odd]
path = /srv/%m
[bad]
path = /volume1/bad
vfs objects = recycle
recycle:repository = ../outside
[printers]
path = /var/spool
[off]
path = /volume1/off
available = no
`), nil)
	if err != nil {
		t.Fatal(err)
	}
	w := RootsOff(conf, Account{Name: "alice", Home: "/home/alice"})
	if len(w) != 4 {
		t.Fatalf("roots %v", w)
	}
	s := w["share"]
	if s.Path != "/volume1/share" || s.RecycleBin != "#recycle" || !s.RecycleBinTree || s.RecycleBinMode != 0o775 ||
		s.Comment != "Gemeinsam" || fmt.Sprint(s.Veto) != "[@eaDir .SynoWorkingDir]" {
		t.Errorf("share %+v", s)
	}
	if w["home"].Path != "/srv/samba-home/alice" || w["homes"].Path != "/home/alice" {
		t.Errorf("per-user roots %+v %+v", w["home"], w["homes"])
	}
	if w["bad"].RecycleBin != "" {
		t.Errorf("recycle repository outside the share accepted: %+v", w["bad"])
	}
}

// ---------------------------------------------------------------- operations

type testShare struct {
	t    *testing.T
	root string
	off  string // a folder outside the share
	info map[string]RootInfo
}

func newShare(t *testing.T) *testShare {
	base := t.TempDir()
	ts := &testShare{t: t, root: filepath.Join(base, "share"), off: filepath.Join(base, "geheim")}
	for _, d := range []string{"share/Ordner/Unter", "share/#recycle", "share/@eaDir", "geheim", "zweite"} {
		os.MkdirAll(filepath.Join(base, d), 0o755)
	}
	os.WriteFile(filepath.Join(base, "share/a.txt"), []byte("Hallo Welt"), 0o644)
	os.WriteFile(filepath.Join(base, "share/Ordner/b.txt"), []byte("bbb"), 0o644)
	os.WriteFile(filepath.Join(base, "share/Ordner/Unter/c.log"), []byte("ccc"), 0o644)
	os.WriteFile(filepath.Join(base, "share/@eaDir/thumb"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(base, "geheim/passwort.txt"), []byte("geheim"), 0o644)
	os.Symlink(ts.off, filepath.Join(ts.root, "raus"))                        // absolute, outside
	os.Symlink("../geheim/passwort.txt", filepath.Join(ts.root, "raus2"))     // relative, outside
	os.Symlink("Ordner", filepath.Join(ts.root, "drin"))                      // inside
	os.Symlink("/proc/self/root/etc/passwd", filepath.Join(ts.root, "magie")) // magic link
	ts.info = map[string]RootInfo{
		"share":  {Path: ts.root, RecycleBin: "#recycle", RecycleBinTree: true, Veto: []string{"@eaDir"}},
		"zweite": {Path: filepath.Join(base, "zweite")},
	}
	return ts
}

type response struct {
	header Header
	data   []byte
	err    error
}

// rufe runs a in process like the demo does and collects the answer.
func (ts *testShare) call(a Job, input []byte) response {
	ts.t.Helper()
	rq := Request{Job: a, Roots: ts.info}
	conn, done, err := InProcess(rq)
	if err != nil {
		ts.t.Fatal(err)
	}
	defer conn.Close()
	br := bufio.NewReader(conn)
	k, err := ReadHeader(br)
	if err != nil {
		ts.t.Fatalf("%s: no head: %v", a.Op, err)
	}
	var res response
	res.header = k
	if k.OK {
		switch a.Op {
		case OpRead:
			fmt.Fprintf(conn, "{\"from\":%d}\n", len(input))
		case OpWrite:
			conn.Write(input)
			if int64(len(input)) < a.Size {
				conn.CloseWrite()
			}
			k2, err := ReadHeader(br)
			if err != nil {
				ts.t.Fatalf("schreiben: no result: %v", err)
			}
			res.header = k2
			res.err = <-done
			return res
		}
		res.data, err = io.ReadAll(NewFrameReader(br))
		if err != nil {
			res.header.OK = false
			res.header.Failure = err.Error()
		}
	}
	res.err = <-done
	return res
}

func (ts *testShare) ok(a Job, input []byte) []byte {
	ts.t.Helper()
	r := ts.call(a, input)
	if !r.header.OK {
		ts.t.Fatalf("%s %+v: %s (%s)", a.Op, a, r.header.Failure, r.header.Art)
	}
	return r.data
}

func (ts *testShare) failure(a Job, art model.Kind) {
	ts.t.Helper()
	r := ts.call(a, nil)
	if r.header.OK {
		ts.t.Fatalf("%s %+v succeeded, want %s", a.Op, a, art)
	}
	if model.Kind(r.header.Art) != art {
		ts.t.Fatalf("%s %+v: %s %q, want %s", a.Op, a, r.header.Art, r.header.Failure, art)
	}
}

func (ts *testShare) exists(rel string) bool {
	_, err := os.Lstat(filepath.Join(ts.root, rel))
	return err == nil
}

type listOff struct {
	Writable   bool    `json:"writable"`
	RecycleBin string  `json:"recycle_bin"`
	Entries    []Entry `json:"entries"`
	Truncated  bool    `json:"truncated"`
}

func (ts *testShare) list(rel string) map[string]Entry {
	ts.t.Helper()
	var l listOff
	if err := json.Unmarshal(ts.ok(Job{Op: OpList, Share: "share", Path: rel}, nil), &l); err != nil {
		ts.t.Fatal(err)
	}
	m := map[string]Entry{}
	for _, e := range l.Entries {
		m[e.Name] = e
	}
	return m
}

// beideWege runs a test with openat2 and with the fallback walk.
func bothWays(t *testing.T, f func(t *testing.T)) {
	t.Run("openat2", func(t *testing.T) {
		openat2Missing.Store(false)
		f(t)
	})
	t.Run("schrittweise", func(t *testing.T) {
		openat2Missing.Store(true)
		defer openat2Missing.Store(false)
		f(t)
	})
}

func TestListAndBreakout(t *testing.T) {
	bothWays(t, func(t *testing.T) {
		ts := newShare(t)
		m := ts.list("")
		if m["a.txt"].Kind != "f" || m["a.txt"].Size != 10 || !m["a.txt"].Readable || !m["a.txt"].Writable {
			t.Errorf("a.txt %+v", m["a.txt"])
		}
		if m["Ordner"].Kind != "d" || m["raus"].Kind != "l" || m["raus"].Target != "" || m["raus2"].Target != "" || m["magie"].Target != "" {
			t.Errorf("entries %+v", m)
		}
		if _, ok := m["@eaDir"]; ok {
			t.Error("veto files listed")
		}
		if !openat2Missing.Load() && m["drin"].Target != "d" {
			t.Errorf("inner link %+v", m["drin"])
		}
		// escapes
		ts.failure(Job{Op: OpList, Share: "share", Path: "raus"}, model.KindDenied)
		ts.failure(Job{Op: OpRead, Share: "share", Path: "raus2"}, model.KindDenied)
		ts.failure(Job{Op: OpRead, Share: "share", Path: "raus/passwort.txt"}, model.KindDenied)
		ts.failure(Job{Op: OpRead, Share: "share", Path: "magie"}, model.KindDenied)
		ts.failure(Job{Op: OpRead, Share: "share", Path: "../geheim/passwort.txt"}, model.KindInvalid)
		ts.failure(Job{Op: OpList, Share: "share", Path: "@eaDir"}, model.KindNotFound)
		ts.failure(Job{Op: OpList, Share: "fremd"}, model.KindNotFound)
		z := ts.ok(Job{Op: OpZip, Share: "share", Paths: []string{"raus", "raus2"}}, nil)
		if zr, err := zip.NewReader(bytes.NewReader(z), int64(len(z))); err != nil || len(zr.File) != 1 || zr.File[0].Name != "_skipped-files.txt" {
			t.Errorf("zip of links to the outside: %v", err)
		}
		if openat2Missing.Load() {
			// the fallback follows no link at all, also not inside
			ts.failure(Job{Op: OpRead, Share: "share", Path: "drin/b.txt"}, model.KindDenied)
		} else if got := ts.ok(Job{Op: OpRead, Share: "share", Path: "drin/b.txt"}, nil); string(got) != "bbb" {
			t.Errorf("inner link read %q", got)
		}
		// writing through a link to the outside
		ts.failure(Job{Op: OpFolder, Share: "share", Path: "raus", Name: "x"}, model.KindDenied)
		if _, err := os.Stat(filepath.Join(ts.off, "x")); err == nil {
			t.Fatal("folder created outside the share")
		}
	})
}

func TestReadAbOffset(t *testing.T) {
	ts := newShare(t)
	r := ts.call(Job{Op: OpRead, Share: "share", Path: "a.txt"}, []byte("Hallo "))
	if !r.header.OK || r.header.Size != 10 || string(r.data) != "Welt" {
		t.Fatalf("%+v %q", r.header, r.data)
	}
	ts.failure(Job{Op: OpRead, Share: "share", Path: "Ordner"}, model.KindInvalid)
}

func TestWrite(t *testing.T) {
	ts := newShare(t)
	data := bytes.Repeat([]byte("x"), 300000)
	r := ts.call(Job{Op: OpWrite, Share: "share", Path: "Ordner", Name: "neu.bin", Size: int64(len(data))}, data)
	if !r.header.OK || r.err != nil {
		t.Fatalf("%+v %v", r.header, r.err)
	}
	if b, _ := os.ReadFile(filepath.Join(ts.root, "Ordner/neu.bin")); !bytes.Equal(b, data) {
		t.Fatal("content differs")
	}
	// exists: conflict before any data, then replace
	ts.failure(Job{Op: OpWrite, Share: "share", Path: "Ordner", Name: "neu.bin", Size: 3}, model.KindConflict)
	r = ts.call(Job{Op: OpWrite, Share: "share", Path: "Ordner", Name: "neu.bin", Size: 3, Conflict: "replace"}, []byte("abc"))
	if !r.header.OK {
		t.Fatalf("%+v", r.header)
	}
	if b, _ := os.ReadFile(filepath.Join(ts.root, "Ordner/neu.bin")); string(b) != "abc" {
		t.Fatalf("replaced %q", b)
	}
	// broken off: neither the file nor a temporary file stays
	r = ts.call(Job{Op: OpWrite, Share: "share", Name: "halb.bin", Size: 1000}, []byte("nur ein Teil"))
	if r.header.OK || r.err == nil {
		t.Fatalf("broken upload accepted: %+v", r.header)
	}
	ents, _ := os.ReadDir(ts.root)
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), ".nasportal-") || e.Name() == "halb.bin" {
			t.Errorf("left over: %s", e.Name())
		}
	}
	ts.failure(Job{Op: OpWrite, Share: "share", Name: "Ordner", Size: 1}, model.KindConflict)
	ts.failure(Job{Op: OpWrite, Share: "share", Name: "@eaDir", Size: 1}, model.KindInvalid)
}

func TestFolderRename(t *testing.T) {
	ts := newShare(t)
	ts.ok(Job{Op: OpFolder, Share: "share", Path: "Ordner", Name: "Neu"}, nil)
	ts.failure(Job{Op: OpFolder, Share: "share", Path: "Ordner", Name: "Neu"}, model.KindConflict)
	ts.ok(Job{Op: OpRename, Share: "share", Path: "Ordner/Neu", Name: "Umbenannt"}, nil)
	if !ts.exists("Ordner/Umbenannt") || ts.exists("Ordner/Neu") {
		t.Fatal("rename")
	}
	ts.failure(Job{Op: OpRename, Share: "share", Path: "a.txt", Name: "Ordner"}, model.KindConflict)
	ts.failure(Job{Op: OpRename, Share: "share", Path: "#recycle", Name: "x"}, model.KindDenied)
	ts.failure(Job{Op: OpRename, Share: "share", Path: "fehlt", Name: "x"}, model.KindNotFound)
}

func result(t *testing.T, b []byte) Result {
	t.Helper()
	var e Result
	if err := json.Unmarshal(b, &e); err != nil {
		t.Fatal(err)
	}
	return e
}

func TestMoveCopy(t *testing.T) {
	ts := newShare(t)
	// copy into the same folder: a new name
	e := result(t, ts.ok(Job{Op: OpCopy, Share: "share", Paths: []string{"a.txt"}}, nil))
	if e.Done != 1 || !ts.exists("a (2).txt") {
		t.Fatalf("%+v", e)
	}
	// conflict, then keep both, then replace
	e = result(t, ts.ok(Job{Op: OpCopy, Share: "share", Paths: []string{"Ordner/b.txt"}, Target: ""}, nil))
	if e.Done != 1 {
		t.Fatalf("%+v", e)
	}
	os.WriteFile(filepath.Join(ts.root, "Ordner/b.txt"), []byte("neu"), 0o644)
	e = result(t, ts.ok(Job{Op: OpCopy, Share: "share", Paths: []string{"Ordner/b.txt"}}, nil))
	if e.Done != 0 || len(e.Failure) != 1 || e.Failure[0].Art != "conflict" {
		t.Fatalf("%+v", e)
	}
	ts.ok(Job{Op: OpCopy, Share: "share", Paths: []string{"Ordner/b.txt"}, Conflict: "replace"}, nil)
	if b, _ := os.ReadFile(filepath.Join(ts.root, "b.txt")); string(b) != "neu" {
		t.Fatalf("replace: %q", b)
	}
	// a folder into itself
	e = result(t, ts.ok(Job{Op: OpCopy, Share: "share", Paths: []string{"Ordner"}, Target: "Ordner/Unter"}, nil))
	if e.Done != 0 || e.Failure[0].Art != "invalid" {
		t.Fatalf("into itself: %+v", e)
	}
	// copy a tree to another share, then move it back
	e = result(t, ts.ok(Job{Op: OpCopy, Share: "share", Paths: []string{"Ordner"}, TargetShare: "zweite"}, nil))
	if e.Done != 1 {
		t.Fatalf("%+v", e)
	}
	if b, _ := os.ReadFile(filepath.Join(ts.info["zweite"].Path, "Ordner/Unter/c.log")); string(b) != "ccc" {
		t.Fatal("tree not copied")
	}
	e = result(t, ts.ok(Job{Op: OpMove, Share: "share", Paths: []string{"a.txt", "fehlt"}, Target: "Ordner/Unter"}, nil))
	if e.Done != 1 || len(e.Failure) != 1 || !ts.exists("Ordner/Unter/a.txt") || ts.exists("a.txt") {
		t.Fatalf("move %+v", e)
	}
	// links are not copied
	e = result(t, ts.ok(Job{Op: OpCopy, Share: "share", Paths: []string{"raus"}, Target: "Ordner"}, nil))
	if e.Done != 0 {
		t.Fatalf("link copied: %+v", e)
	}
	// the recycle bin stays where it is
	e = result(t, ts.ok(Job{Op: OpMove, Share: "share", Paths: []string{"#recycle"}, Target: "Ordner"}, nil))
	if e.Done != 0 {
		t.Fatalf("recycle bin moved: %+v", e)
	}
}

func TestCopyOverlappingShares(t *testing.T) {
	ts := newShare(t)
	// "innen" is the folder Ordner of "share": copying Ordner into it must fail
	ts.info["innen"] = RootInfo{Path: filepath.Join(ts.root, "Ordner")}
	e := result(t, ts.ok(Job{Op: OpCopy, Share: "share", Paths: []string{"Ordner"}, TargetShare: "innen", Target: "Unter"}, nil))
	if e.Done != 0 || len(e.Failure) != 1 {
		t.Fatalf("copied into itself through another share: %+v", e)
	}
}

func TestDeleteRecycleBin(t *testing.T) {
	ts := newShare(t)
	e := result(t, ts.ok(Job{Op: OpDelete, Share: "share", Paths: []string{"Ordner/b.txt"}}, nil))
	if e.Done != 1 || !ts.exists("#recycle/Ordner/b.txt") || ts.exists("Ordner/b.txt") {
		t.Fatalf("%+v", e)
	}
	// keeptree for an item in the root
	ts.ok(Job{Op: OpDelete, Share: "share", Paths: []string{"a.txt"}}, nil)
	if !ts.exists("#recycle/a.txt") {
		t.Fatal("root item not in the recycle bin")
	}
	// same name again: a version, nothing overwritten
	os.WriteFile(filepath.Join(ts.root, "Ordner/b.txt"), []byte("2"), 0o644)
	ts.ok(Job{Op: OpDelete, Share: "share", Paths: []string{"Ordner/b.txt"}}, nil)
	if !ts.exists("#recycle/Ordner/Copy #1 of b.txt") {
		t.Fatal("no version in the recycle bin")
	}
	// in the recycle bin: only permanently
	e = result(t, ts.ok(Job{Op: OpDelete, Share: "share", Paths: []string{"#recycle/Ordner/b.txt"}}, nil))
	if e.Done != 0 || e.Failure[0].Art != "conflict" {
		t.Fatalf("%+v", e)
	}
	// permanently, a tree with a link to the outside: the outside stays
	os.Symlink(ts.off, filepath.Join(ts.root, "Ordner/Unter/link"))
	ts.ok(Job{Op: OpDelete, Share: "share", Paths: []string{"Ordner"}, Permanent: true}, nil)
	if ts.exists("Ordner") {
		t.Fatal("not deleted")
	}
	if _, err := os.Stat(filepath.Join(ts.off, "passwort.txt")); err != nil {
		t.Fatal("deleted through a link")
	}
	// empty the recycle bin: the folder stays
	ts.ok(Job{Op: OpDelete, Share: "share", Paths: []string{"#recycle"}, Permanent: true}, nil)
	if ents, _ := os.ReadDir(filepath.Join(ts.root, "#recycle")); !ts.exists("#recycle") || len(ents) != 0 {
		t.Fatal("recycle bin not emptied")
	}
	// a share without a recycle bin asks first
	ts.failure(Job{Op: OpDelete, Share: "zweite", Paths: []string{"x"}}, model.KindConflict)
}

func TestSearch(t *testing.T) {
	ts := newShare(t)
	os.WriteFile(filepath.Join(ts.root, "#recycle/c-alt.log"), []byte("x"), 0o644)
	var s struct {
		Hits  []Hits `json:"hits"`
		Abort string `json:"aborted"`
	}
	json.Unmarshal(ts.ok(Job{Op: OpSearch, Share: "share", Search: "*.LOG"}, nil), &s)
	if len(s.Hits) != 1 || s.Hits[0].Name != "c.log" || s.Hits[0].Folder != "Ordner/Unter" {
		t.Fatalf("%+v", s)
	}
	json.Unmarshal(ts.ok(Job{Op: OpSearch, Share: "share", Path: "Ordner", Search: "B"}, nil), &s)
	if len(s.Hits) != 1 || s.Hits[0].Name != "b.txt" {
		t.Fatalf("%+v", s)
	}
	// many hits: the limit
	for i := 0; i < MaxHits+20; i++ {
		os.WriteFile(filepath.Join(ts.root, fmt.Sprintf("Ordner/treffer-%d", i)), nil, 0o644)
	}
	s.Hits = nil
	json.Unmarshal(ts.ok(Job{Op: OpSearch, Share: "share", Search: "treffer"}, nil), &s)
	if len(s.Hits) != MaxHits || s.Abort != "hits" {
		t.Fatalf("limit: %d %q", len(s.Hits), s.Abort)
	}
}

func TestZip(t *testing.T) {
	ts := newShare(t)
	os.Chmod(filepath.Join(ts.root, "Ordner/b.txt"), 0)
	defer os.Chmod(filepath.Join(ts.root, "Ordner/b.txt"), 0o644)
	data := ts.ok(Job{Op: OpZip, Share: "share", Paths: []string{"Ordner", "a.txt"}}, nil)
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]string{}
	for _, f := range zr.File {
		rc, _ := f.Open()
		b, _ := io.ReadAll(rc)
		rc.Close()
		names[f.Name] = string(b)
	}
	if names["a.txt"] != "Hallo Welt" || names["Ordner/Unter/c.log"] != "ccc" {
		t.Fatalf("%v", names)
	}
	if os.Geteuid() != 0 { // root reads everything
		if _, ok := names["Ordner/b.txt"]; ok || !strings.Contains(names["_skipped-files.txt"], "Ordner/b.txt") {
			t.Errorf("unreadable file: %v", names)
		}
	}
}

func TestShares(t *testing.T) {
	ts := newShare(t)
	ts.info["broken"] = RootInfo{Path: "/gibt/es/nicht"}
	var l []shareOff
	json.Unmarshal(ts.ok(Job{Op: OpShares}, nil), &l)
	if len(l) != 2 || l[0].Name != "share" || !l[0].RecycleBin || l[1].Name != "zweite" {
		t.Fatalf("%+v", l)
	}
}

// TestStarteKindprozess: the real child process (the test binary), talking
// over the socket pair like on the NAS – only without changing identity.
func TestStartChildProcess(t *testing.T) {
	ts := newShare(t)
	exe, _ := os.Executable()
	prog := Program{Path: exe, Env: []string{"NASPORTAL_DATEI_KIND=1"}}
	web, done, err := Start(Request{Job: Job{Op: OpRead, Share: "share", Path: "a.txt"}, Roots: ts.info}, nil, prog)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := Connection(web)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	br := bufio.NewReader(conn)
	k, err := ReadHeader(br)
	if err != nil || !k.OK || k.Size != 10 {
		t.Fatalf("%+v %v", k, err)
	}
	io.WriteString(conn, "{\"from\":0}\n")
	b, err := io.ReadAll(NewFrameReader(br))
	if err != nil || string(b) != "Hallo Welt" {
		t.Fatalf("%q %v", b, err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	// an error ends up in fertig (stderr of the child)
	web, done, _ = Start(Request{Job: Job{Op: OpList, Share: "share", Path: "raus"}, Roots: ts.info}, nil, prog)
	conn2, _ := Connection(web)
	k, _ = ReadHeader(bufio.NewReader(conn2))
	conn2.Close()
	if err := <-done; k.OK || err == nil || !strings.Contains(err.Error(), "outside") {
		t.Fatalf("%+v %v", k, err)
	}
}

// TestKindprozessAlsBenutzer needs root: the child runs as nobody and must
// not read a file only root may read.
func TestChildProcessAsUser(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root (change of identity)")
	}
	ts := newShare(t)
	os.Chmod(filepath.Dir(ts.root), 0o755)               // t.TempDir() …/001
	os.Chmod(filepath.Dir(filepath.Dir(ts.root)), 0o755) // and its parent
	os.Chmod(filepath.Join(ts.root, "a.txt"), 0o600)
	exe, _ := os.Executable()
	prog := Program{Path: exe, Env: []string{"NASPORTAL_DATEI_KIND=1"}}
	web, done, err := Start(Request{Job: Job{Op: OpRead, Share: "share", Path: "a.txt"}, Roots: ts.info},
		&Account{Name: "nobody", UID: 65534, GID: 65534, Groups: []uint32{65534}}, prog)
	if err != nil {
		t.Fatal(err)
	}
	conn, _ := Connection(web)
	k, _ := ReadHeader(bufio.NewReader(conn))
	conn.Close()
	<-done
	if k.OK || k.Art != "denied" {
		t.Fatalf("nobody read a root-only file: %+v", k)
	}
	// a file everybody may read: proves the way to the share is open
	web, done, _ = Start(Request{Job: Job{Op: OpRead, Share: "share", Path: "Ordner/b.txt"}, Roots: ts.info},
		&Account{Name: "nobody", UID: 65534, GID: 65534, Groups: []uint32{65534}}, prog)
	conn, _ = Connection(web)
	k, _ = ReadHeader(bufio.NewReader(conn))
	conn.Close()
	<-done
	if !k.OK {
		t.Fatalf("nobody cannot read a public file (is the temp dir reachable?): %+v", k)
	}
	if _, _, err := Start(Request{}, &Account{UID: 0}, prog); model.KindOf(err) != model.KindDenied {
		t.Fatalf("root child: %v", err)
	}
}

func TestFrame(t *testing.T) {
	var buf bytes.Buffer
	fw := NewFrameWriter(&buf)
	data := bytes.Repeat([]byte("0123456789"), 20000)
	fw.Write(data)
	fw.Close()
	got, err := io.ReadAll(NewFrameReader(&buf))
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("roundtrip %v", err)
	}
	// without end frame
	buf.Reset()
	fw = NewFrameWriter(&buf)
	fw.Write(data[:1000])
	fw.Flush()
	if _, err := io.ReadAll(NewFrameReader(&buf)); err != ErrAborted {
		t.Fatalf("truncated payload: %v", err)
	}
}

func TestDenyTopHidesAFolderEverywhere(t *testing.T) {
	bothWays(t, func(t *testing.T) {
		ts := newShare(t)
		os.MkdirAll(filepath.Join(ts.root, "sites/blog/www"), 0o755)
		os.WriteFile(filepath.Join(ts.root, "sites/blog/www/index.php"), []byte("<?php"), 0o644)
		os.MkdirAll(filepath.Join(ts.root, "Ordner/sites"), 0o755) // the name is only reserved at the top
		ri := ts.info["share"]
		ri.DenyTop = []string{"sites"}
		ts.info["share"] = ri
		if _, ok := ts.list("")["sites"]; ok {
			t.Error("sites is listed")
		}
		if _, ok := ts.list("Ordner")["sites"]; !ok {
			t.Error("a folder of that name below the top level is fine")
		}
		for _, j := range []Job{
			{Op: OpList, Share: "share", Path: "sites"},
			{Op: OpList, Share: "share", Path: "sites/blog/www"},
			{Op: OpRead, Share: "share", Path: "sites/blog/www/index.php"},
			{Op: OpRename, Share: "share", Path: "sites", Name: "x"},
			{Op: OpFolder, Share: "share", Path: "sites/blog", Name: "x"},
		} {
			ts.failure(j, model.KindNotFound)
		}
		if e := result(t, ts.ok(Job{Op: OpDelete, Share: "share", Paths: []string{"sites/blog"}}, nil)); e.Done != 0 || !ts.exists("sites/blog/www/index.php") {
			t.Errorf("deleted in sites: %+v", e)
		}
		// no new top-level entry of that name, from rename, folder or move
		ts.failure(Job{Op: OpRename, Share: "share", Path: "Ordner", Name: "sites"}, model.KindInvalid)
		ts.failure(Job{Op: OpFolder, Share: "share", Path: "", Name: "sites"}, model.KindInvalid)
		ts.failure(Job{Op: OpMove, Share: "share", Paths: []string{"a.txt"}, Target: "sites/blog"}, model.KindNotFound)
		if !ts.exists("a.txt") {
			t.Error("moved into sites")
		}
		e := result(t, ts.ok(Job{Op: OpMove, Share: "share", Paths: []string{"sites/blog/www/index.php"}, Target: "Ordner"}, nil))
		if e.Done != 0 || !ts.exists("sites/blog/www/index.php") {
			t.Errorf("moved out of sites: %+v", e)
		}
		e = result(t, ts.ok(Job{Op: OpCopy, Share: "share", Paths: []string{"sites/blog"}, Target: "Ordner"}, nil))
		if e.Done != 0 {
			t.Errorf("copied out of sites: %+v", e)
		}
		// search and zip do not reach it either
		var s struct {
			Hits []Hits `json:"hits"`
		}
		json.Unmarshal(ts.ok(Job{Op: OpSearch, Share: "share", Search: "index"}, nil), &s)
		if len(s.Hits) != 0 {
			t.Errorf("search found %+v", s.Hits)
		}
		ts.failure(Job{Op: OpZip, Share: "share", Paths: []string{"sites"}}, model.KindNotFound)
	})
}
