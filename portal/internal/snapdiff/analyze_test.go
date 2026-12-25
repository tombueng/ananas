package snapdiff

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

const (
	snapA = "share.20261201T0100"
	snapB = "share.20261201T0200"
)

var t0 = time.Date(2026, 12, 1, 1, 0, 0, 0, time.UTC)

// tree describes the files of a snapshot: "dir/file" -> size, with a name
// ending in "/" for an empty folder. A leading "@<unix>:" before the size
// part is not needed: the time of a file is t0 unless it appears in times.
type tree map[string]int64

// build creates the snapshots A and B in a temporary folder.
func build(t *testing.T, a, b tree, times map[string]int64) FS {
	t.Helper()
	root := t.TempDir()
	for snap, tr := range map[string]tree{snapA: a, snapB: b} {
		base := filepath.Join(root, snap)
		if err := os.MkdirAll(base, 0o755); err != nil {
			t.Fatal(err)
		}
		for p, size := range tr {
			full := filepath.Join(base, filepath.FromSlash(p))
			if strings.HasSuffix(p, "/") {
				if err := os.MkdirAll(full, 0o755); err != nil {
					t.Fatal(err)
				}
				continue
			}
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				t.Fatal(err)
			}
			f, err := os.Create(full)
			if err != nil {
				t.Fatal(err)
			}
			if err := f.Truncate(size); err != nil { // sparse: big sizes cost nothing
				t.Fatal(err)
			}
			f.Close()
			mt := t0
			if v, ok := times[snap+":"+p]; ok {
				mt = time.Unix(v, 0)
			} else if v, ok := times[p]; ok {
				mt = time.Unix(v, 0)
			}
			if err := os.Chtimes(full, mt, mt); err != nil {
				t.Fatal(err)
			}
		}
	}
	return DirFS{Dir: root}
}

// dump writes lines as the dump of snapB: a leading "~" stands for ./<snapB>/.
func dump(lines ...string) []string {
	out := []string{"snapshot        ./" + snapB + "           uuid=x transid=1 parent_uuid=y parent_transid=1"}
	for _, l := range lines {
		out = append(out, strings.ReplaceAll(l, "~", "./"+snapB+"/"))
	}
	return out
}

func analyze(t *testing.T, fsys FS, lim Limits, lines []string) Result {
	t.Helper()
	an := NewAnalyzer(fsys, snapA, snapB, lim)
	for _, l := range lines {
		if !an.Feed(l) {
			break
		}
	}
	return an.Finish()
}

func find(r Result, p string) *Item {
	for i := range r.Stored.Items {
		if r.Stored.Items[i].Path == p {
			return &r.Stored.Items[i]
		}
	}
	return nil
}

func TestMetadataOnlyRealDump(t *testing.T) {
	f, err := os.Open("testdata/share-metadata-only.dump")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var lines []string
	paths := map[string]bool{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		lines = append(lines, sc.Text())
		if op, ok := ParseLine(sc.Text()); ok && op.Kind != "snapshot" {
			if r := strings.TrimPrefix(op.Path, "./share.20261203T2300"); r != "" && r != "/" {
				paths[strings.TrimPrefix(r, "/")] = true
			}
		}
	}
	an := NewAnalyzer(DirFS{Dir: t.TempDir()}, "share.20261203T0301", "share.20261203T2300", DefaultLimits())
	for _, l := range lines {
		an.Feed(l)
	}
	r := an.Finish()
	c := r.Summary.Counts
	if c.Created+c.Modified+c.Deleted+c.Renamed != 0 || c.MetadataOnly != len(paths) || len(paths) == 0 {
		t.Fatalf("counts %+v, distinct paths %d", c, len(paths))
	}
	if !slices.Equal(r.Summary.Flags, []string{FlagNothing}) {
		t.Errorf("flags %v", r.Summary.Flags)
	}
	if len(r.Stored.Items) != 0 || len(r.Stored.Meta) != len(paths) {
		t.Errorf("items %d, meta %d", len(r.Stored.Items), len(r.Stored.Meta))
	}
	if r.Summary.Bytes.Delta != 0 {
		t.Errorf("bytes %+v", r.Summary.Bytes)
	}
}

func TestCreated(t *testing.T) {
	a := tree{"old.txt": 5, "Fotos/": 0}
	b := tree{"old.txt": 5, "Fotos/2026/a.jpg": 1000, "Fotos/2026/b.jpg": 3000, "Fotos/2026/sub/c.jpg": 500, "neu.txt": 7}
	fsys := build(t, a, b, nil)
	r := analyze(t, fsys, DefaultLimits(), dump(
		"mkdir          ~o10-1-0",
		"rename         ~o10-1-0 dest=~Fotos/2026",
		"mkdir          ~o11-1-0",
		"rename         ~o11-1-0 dest=~Fotos/2026/sub",
		"mkfile         ~o12-1-0",
		"rename         ~o12-1-0 dest=~Fotos/2026/a.jpg",
		"update_extent  ~Fotos/2026/a.jpg offset=0 len=1000",
		"chown          ~Fotos/2026/a.jpg gid=0 uid=0",
		"chmod          ~Fotos/2026/a.jpg mode=664",
		"utimes         ~Fotos/2026/a.jpg atime=2026-12-01T01:00:00+0000 mtime=2026-12-01T01:00:00+0000 ctime=2026-12-01T01:00:00+0000",
		"mkfile         ~o13-1-0",
		"update_extent  ~o13-1-0 offset=0 len=3000",
		"rename         ~o13-1-0 dest=~Fotos/2026/b.jpg",
		"mkfile         ~o14-1-0",
		"rename         ~o14-1-0 dest=~Fotos/2026/sub/c.jpg",
		"mkfile         ~o15-1-0",
		"rename         ~o15-1-0 dest=~neu.txt",
		"utimes         ~Fotos atime=2026-12-01T01:00:00+0000 mtime=2026-12-01T01:00:00+0000 ctime=2026-12-01T01:00:00+0000",
		"utimes         ~ atime=2026-12-01T01:00:00+0000 mtime=2026-12-01T01:00:00+0000 ctime=2026-12-01T01:00:00+0000",
	))
	c := r.Summary.Counts
	if c.Created != 4 || c.DirsCreated != 2 || c.Modified != 0 || c.Deleted != 0 || c.Renamed != 0 || c.MetadataOnly != 0 {
		t.Fatalf("counts %+v", c)
	}
	if r.Summary.Bytes.Added != 1000+3000+500+7 || r.Summary.Bytes.Delta != 4507 {
		t.Errorf("bytes %+v", r.Summary.Bytes)
	}
	// the folder is one item with its totals, the files are listed as well
	d := find(r, "Fotos/2026")
	if d == nil || d.Kind != KindCreated || d.Type != "dir" || d.Files != 3 || d.Bytes != 4500 {
		t.Fatalf("folder item %+v", d)
	}
	if find(r, "Fotos/2026/sub") != nil {
		t.Error("nested new folder listed separately")
	}
	if it := find(r, "Fotos/2026/b.jpg"); it == nil || it.Before != nil || it.After == nil || it.After.Size != 3000 {
		t.Errorf("file item %+v", it)
	}
	if len(r.Summary.Top) == 0 || r.Summary.Top[0].Dir != "Fotos/2026" && r.Summary.Top[0].Dir != "Fotos" {
		t.Errorf("top %+v", r.Summary.Top)
	}
	if len(r.Summary.Flags) != 0 {
		t.Errorf("flags %v", r.Summary.Flags)
	}
}

func TestDeletedFilesAndFolder(t *testing.T) {
	a := tree{"keep.txt": 1, "weg.txt": 100, "Alt/a.bin": 5000, "Alt/sub/b.bin": 20, "Alt/leer/": 0}
	b := tree{"keep.txt": 1}
	fsys := build(t, a, b, nil)
	// the dump names the folder only: the files below must be found in the older snapshot
	r := analyze(t, fsys, DefaultLimits(), dump(
		"unlink         ~weg.txt",
		"rmdir          ~Alt",
		"utimes         ~ atime=1 mtime=2 ctime=3",
	))
	c := r.Summary.Counts
	if c.Deleted != 3 || c.DirsDeleted < 1 || c.Created != 0 || c.MetadataOnly != 0 {
		t.Fatalf("counts %+v", c)
	}
	if r.Summary.Bytes.Removed != 5120 || r.Summary.Bytes.Delta != -5120 {
		t.Errorf("bytes %+v", r.Summary.Bytes)
	}
	d := find(r, "Alt")
	if d == nil || d.Type != "dir" || d.Files != 2 || d.Bytes != 5020 {
		t.Fatalf("folder %+v", d)
	}
	if it := find(r, "Alt/a.bin"); it == nil || it.Kind != KindDeleted || it.Before.Size != 5000 || it.After != nil {
		t.Errorf("file %+v", it)
	}
	// deleted come first, the biggest of them first
	if r.Stored.Items[0].Path != "Alt" {
		t.Errorf("order: %v", r.Stored.Items[0])
	}
}

func TestDeletedFilesListedIndividually(t *testing.T) {
	// btrfs send names every deleted entry; nothing may be counted twice
	a := tree{"Alt/a.bin": 10, "Alt/b.bin": 20}
	fsys := build(t, a, tree{}, nil)
	r := analyze(t, fsys, DefaultLimits(), dump("unlink ~Alt/a.bin", "unlink ~Alt/b.bin", "rmdir ~Alt"))
	if r.Summary.Counts.Deleted != 2 || r.Summary.Bytes.Removed != 30 {
		t.Fatalf("%+v %+v", r.Summary.Counts, r.Summary.Bytes)
	}
}

func TestModified(t *testing.T) {
	a := tree{"doc.txt": 10, "same.bin": 50, "touch.txt": 8, "shrink.txt": 400}
	b := tree{"doc.txt": 25, "same.bin": 50, "touch.txt": 8, "shrink.txt": 100}
	times := map[string]int64{snapB + ":doc.txt": t0.Unix() + 600, snapB + ":touch.txt": t0.Unix() + 900, snapB + ":shrink.txt": t0.Unix() + 60}
	fsys := build(t, a, b, times)
	r := analyze(t, fsys, DefaultLimits(), dump(
		"update_extent  ~doc.txt offset=0 len=25",
		"utimes         ~doc.txt atime=1 mtime=2 ctime=3",
		"truncate       ~shrink.txt size=100",
		"update_extent  ~same.bin offset=0 len=50", // extents rewritten, nothing else changed
		"utimes         ~touch.txt atime=1 mtime=2 ctime=3",
		"chmod          ~touch.txt mode=644",
	))
	c := r.Summary.Counts
	if c.Modified != 2 || c.MetadataOnly != 2 || c.Created != 0 {
		t.Fatalf("counts %+v", c)
	}
	d := find(r, "doc.txt")
	if d == nil || d.Kind != KindModified || d.Before.Size != 10 || d.After.Size != 25 || d.After.MTime != t0.Unix()+600 || d.Before.MTime != t0.Unix() {
		t.Fatalf("doc %+v", d)
	}
	if r.Summary.Bytes.Added != 15 || r.Summary.Bytes.Removed != 300 || r.Summary.Bytes.Delta != -285 {
		t.Errorf("bytes %+v", r.Summary.Bytes)
	}
	var notes []string
	for _, m := range r.Stored.Meta {
		notes = append(notes, m.Path+":"+m.Note)
	}
	if !slices.Equal(notes, []string{"same.bin:same_size_time", "touch.txt:"}) {
		t.Errorf("meta %v", notes)
	}
}

func TestMovedFolderIsOneRename(t *testing.T) {
	a := tree{"Alt/a.txt": 1, "Alt/b/c.txt": 2, "x.txt": 3, "y.txt": 4}
	b := tree{"Neu/a.txt": 1, "Neu/b/c.txt": 2, "x.txt": 4, "y.txt": 3}
	fsys := build(t, a, b, nil)
	r := analyze(t, fsys, DefaultLimits(), dump(
		"rename         ~Alt dest=~Neu",
		"utimes         ~Neu/a.txt atime=1 mtime=2 ctime=3",
		// a swap through a temporary name
		"rename         ~x.txt dest=~o5-5-0",
		"rename         ~y.txt dest=~x.txt",
		"rename         ~o5-5-0 dest=~y.txt",
		"utimes         ~ atime=1 mtime=2 ctime=3",
	))
	c := r.Summary.Counts
	if c.Renamed != 3 || c.Created != 0 || c.Deleted != 0 || c.Modified != 0 {
		t.Fatalf("counts %+v", c)
	}
	d := find(r, "Neu")
	if d == nil || d.Kind != KindRenamed || d.From != "Alt" || d.Files != 2 || d.Bytes != 3 {
		t.Fatalf("folder %+v", d)
	}
	if x := find(r, "x.txt"); x == nil || x.From != "y.txt" {
		t.Errorf("swap: %+v", x)
	}
	if y := find(r, "y.txt"); y == nil || y.From != "x.txt" {
		t.Errorf("swap: %+v", y)
	}
	if r.Summary.Bytes.Delta != 0 {
		t.Errorf("bytes %+v", r.Summary.Bytes)
	}
}

func TestReplacedFileIsModified(t *testing.T) {
	// an editor saves by writing a new file and renaming it over the old one
	a := tree{"Bericht.docx": 100}
	b := tree{"Bericht.docx": 140}
	fsys := build(t, a, b, map[string]int64{snapB + ":Bericht.docx": t0.Unix() + 300})
	r := analyze(t, fsys, DefaultLimits(), dump(
		"unlink         ~Bericht.docx",
		"mkfile         ~o7-3-0",
		"rename         ~o7-3-0 dest=~Bericht.docx",
		"update_extent  ~Bericht.docx offset=0 len=140",
	))
	c := r.Summary.Counts
	if c.Modified != 1 || c.Created != 0 || c.Deleted != 0 {
		t.Fatalf("counts %+v", c)
	}
	if it := find(r, "Bericht.docx"); it == nil || it.Kind != KindModified || it.Before.Size != 100 || it.After.Size != 140 {
		t.Fatalf("item %+v", it)
	}
}

func TestHardLinkMove(t *testing.T) {
	// the dump of docker: link new name, unlink old name, write to the new one
	a := tree{"pg_wal/C3": 16000, "pg_wal/D1": 10}
	b := tree{"pg_wal/C5": 16000, "pg_wal/D1": 10}
	fsys := build(t, a, b, nil)
	r := analyze(t, fsys, DefaultLimits(), dump(
		"link           ~pg_wal/C5 dest=pg_wal/C3",
		"unlink         ~pg_wal/C3",
		"update_extent  ~pg_wal/C5 offset=0 len=8192",
	))
	c := r.Summary.Counts
	if c.Renamed != 1 || c.Created != 0 || c.Deleted != 0 {
		t.Fatalf("counts %+v", c)
	}
	if it := find(r, "pg_wal/C5"); it == nil || it.From != "pg_wal/C3" {
		t.Fatalf("item %+v", it)
	}
	// a hard link whose old name stays is a new name
	b2 := tree{"pg_wal/C3": 16000, "pg_wal/C5": 16000}
	r = analyze(t, build(t, tree{"pg_wal/C3": 16000}, b2, nil), DefaultLimits(), dump("link ~pg_wal/C5 dest=pg_wal/C3"))
	if r.Summary.Counts.Created != 1 || r.Summary.Counts.Renamed != 0 {
		t.Errorf("hard link: %+v", r.Summary.Counts)
	}
}

func TestNamesWithSpacesAndUmlauts(t *testing.T) {
	a := tree{}
	b := tree{"Bücher/Mein Bild\\neu.jpg": 9}
	fsys := build(t, a, b, nil)
	r := analyze(t, fsys, DefaultLimits(), dump(
		`mkfile         ~o1-1-0`,
		`rename         ~o1-1-0 dest=~B\303\274cher/Mein\ Bild\\neu.jpg`,
		`update_extent  ~B\303\274cher/Mein\ Bild\\neu.jpg offset=0 len=9`,
	))
	it := find(r, "Bücher/Mein Bild\\neu.jpg")
	if it == nil || it.BadName || r.Summary.Counts.Created != 1 {
		t.Fatalf("items %+v counts %+v", r.Stored.Items, r.Summary.Counts)
	}
}

func TestBadNamesStaySafe(t *testing.T) {
	comp := strings.Repeat("ä", 100)                                        // 200 bytes
	long := strings.Join([]string{comp, comp, comp, comp, comp, comp}, "/") // 1205 bytes
	b := tree{long: 1}
	fsys := build(t, tree{}, b, nil)
	r := analyze(t, fsys, DefaultLimits(), dump("mkfile ~o1-1-0", "rename ~o1-1-0 dest=~"+long))
	if len(r.Stored.Items) != 1 {
		t.Fatalf("%+v", r.Stored.Items)
	}
	it := r.Stored.Items[0]
	if len(it.Path) > MaxPath || !utf8.ValidString(it.Path) || !it.BadName {
		t.Errorf("long name: len %d valid %v bad %v", len(it.Path), utf8.ValidString(it.Path), it.BadName)
	}
	if p, bad := cleanName("a\xffb"); !bad || !utf8.ValidString(p) {
		t.Errorf("invalid utf-8: %q %v", p, bad)
	}
}

func TestDumpPathsOutsideTheShareAreIgnored(t *testing.T) {
	fsys := build(t, tree{}, tree{"a": 1}, nil)
	r := analyze(t, fsys, DefaultLimits(), dump("mkfile ./other.20261201T0200/x", "mkfile ~../../etc/passwd", "mkfile ~a/../b"))
	if r.Summary.Counts.Created != 0 {
		t.Errorf("%+v", r.Summary.Counts)
	}
}

func filesTree(prefix string, n int, size int64) tree {
	tr := tree{}
	for i := 0; i < n; i++ {
		tr[fmt.Sprintf("%s/f%04d.dat", prefix, i)] = size
	}
	return tr
}

func TestFlagMassDeleteByCount(t *testing.T) {
	a := filesTree("Daten", 500, 1)
	fsys := build(t, a, tree{}, nil)
	var l []string
	for p := range a {
		l = append(l, "unlink ~"+p)
	}
	r := analyze(t, fsys, DefaultLimits(), dump(append(l, "rmdir ~Daten")...))
	if r.Summary.Counts.Deleted != 500 || !slices.Contains(r.Summary.Flags, FlagMassDelete) {
		t.Fatalf("%+v %v", r.Summary.Counts, r.Summary.Flags)
	}
}

func TestFlagMassDeleteByShareAndBytes(t *testing.T) {
	// 10 of 100 files = 10 %
	a := filesTree("d", 100, 1)
	del := func(n int) []string {
		var l []string
		for i := 0; i < n; i++ {
			l = append(l, fmt.Sprintf("unlink ~d/f%04d.dat", i))
		}
		return l
	}
	fsys := build(t, a, filesTree("d", 90, 1), nil)
	r := analyze(t, fsys, DefaultLimits(), dump(del(10)...))
	if !slices.Contains(r.Summary.Flags, FlagMassDelete) {
		t.Errorf("10 of 100: %v", r.Summary.Flags)
	}
	fsys = build(t, a, filesTree("d", 91, 1), nil)
	r = analyze(t, fsys, DefaultLimits(), dump(del(9)...))
	if slices.Contains(r.Summary.Flags, FlagMassDelete) {
		t.Errorf("9 of 100: %v", r.Summary.Flags)
	}
	// one huge file (sparse)
	fsys = build(t, tree{"video.mkv": 11 << 30, "x": 1}, tree{"x": 1}, nil)
	r = analyze(t, fsys, DefaultLimits(), dump("unlink ~video.mkv"))
	if !slices.Contains(r.Summary.Flags, FlagMassDelete) || r.Summary.Bytes.Removed != 11<<30 {
		t.Errorf("11 GiB: %v %+v", r.Summary.Flags, r.Summary.Bytes)
	}
}

func TestFlagMassChange(t *testing.T) {
	a, b := filesTree("d", 1000, 10), filesTree("d", 1000, 11)
	fsys := build(t, a, b, nil)
	var l []string
	for p := range a {
		l = append(l, "update_extent ~"+p+" offset=0 len=11")
	}
	r := analyze(t, fsys, DefaultLimits(), dump(l...))
	if r.Summary.Counts.Modified != 1000 || !slices.Contains(r.Summary.Flags, FlagMassChange) {
		t.Fatalf("%+v %v", r.Summary.Counts, r.Summary.Flags)
	}
	// 1000 changed files in a share of 10 000 are only 10 %
	a2, b2 := filesTree("d", 1000, 10), filesTree("d", 1000, 11)
	for p, s := range filesTree("rest", 9000, 5) {
		a2[p], b2[p] = s, s
	}
	r = analyze(t, build(t, a2, b2, nil), DefaultLimits(), dump(l...))
	if r.Summary.Counts.Modified != 1000 || slices.Contains(r.Summary.Flags, FlagMassChange) {
		t.Errorf("%+v %v", r.Summary.Counts, r.Summary.Flags)
	}
}

func TestFlagBigGrowthAndRenames(t *testing.T) {
	r := analyze(t, build(t, tree{}, tree{"dump.img": 21 << 30}, nil), DefaultLimits(), dump("mkfile ~o1-1-0", "rename ~o1-1-0 dest=~dump.img"))
	if !slices.Contains(r.Summary.Flags, FlagBigGrowth) {
		t.Errorf("flags %v", r.Summary.Flags)
	}
	a, b := tree{}, tree{}
	var l []string
	for i := 0; i < 25; i++ {
		a[fmt.Sprintf("doc%02d.txt", i)] = 3
		b[fmt.Sprintf("doc%02d.txt.locked", i)] = 3
		l = append(l, fmt.Sprintf("rename ~doc%02d.txt dest=~doc%02d.txt.locked", i, i))
	}
	r = analyze(t, build(t, a, b, nil), DefaultLimits(), dump(l...))
	if r.Summary.Counts.Renamed != 25 || !slices.Contains(r.Summary.Flags, FlagManyRename) {
		t.Errorf("%+v %v", r.Summary.Counts, r.Summary.Flags)
	}
	// 25 renames to different endings are no pattern
	a, b, l = tree{}, tree{}, nil
	for i := 0; i < 25; i++ {
		a[fmt.Sprintf("d%02d.txt", i)] = 3
		b[fmt.Sprintf("d%02d.e%02d", i, i)] = 3
		l = append(l, fmt.Sprintf("rename ~d%02d.txt dest=~d%02d.e%02d", i, i, i))
	}
	r = analyze(t, build(t, a, b, nil), DefaultLimits(), dump(l...))
	if slices.Contains(r.Summary.Flags, FlagManyRename) {
		t.Errorf("flags %v", r.Summary.Flags)
	}
}

func TestPartialAndTruncation(t *testing.T) {
	b := tree{}
	var l []string
	for i := 0; i < 10; i++ {
		n := fmt.Sprintf("n%02d.bin", i)
		b[n] = int64(i+1) * 100
		l = append(l, "mkfile ~"+n)
	}
	fsys := build(t, tree{}, b, nil)
	lim := DefaultLimits()
	lim.MaxItems = 3
	r := analyze(t, fsys, lim, dump(l...))
	if r.Summary.Counts.Created != 10 || len(r.Stored.Items) != 3 || r.Summary.Truncated != 7 {
		t.Fatalf("%+v items %d truncated %d", r.Summary.Counts, len(r.Stored.Items), r.Summary.Truncated)
	}
	if r.Stored.Items[0].Path != "n09.bin" { // the biggest first
		t.Errorf("order %v", r.Stored.Items)
	}
	lim = DefaultLimits()
	lim.MaxOps = 4
	r = analyze(t, fsys, lim, dump(l...))
	if !r.Summary.Partial || !slices.Contains(r.Summary.Flags, FlagPartial) || r.Summary.Counts.Created != 4 {
		t.Errorf("partial: %+v %v", r.Summary.Counts, r.Summary.Flags)
	}
	if slices.Contains(r.Summary.Flags, FlagNothing) {
		t.Error("a cut analysis is not 'nothing'")
	}
	lim = DefaultLimits()
	lim.MaxStat = 4 // sizes can only be read for some of the files
	r = analyze(t, fsys, lim, dump(l...))
	if !r.Summary.SizesPartial || r.Summary.Counts.Created != 10 {
		t.Errorf("sizes partial: %v %+v", r.Summary.SizesPartial, r.Summary.Counts)
	}
}

func TestTopFoldersDescend(t *testing.T) {
	b := tree{"Fotos/2026/a.jpg": 10, "Fotos/2026/b.jpg": 10, "Fotos/2026/c.jpg": 10, "Fotos/2025/z.jpg": 1, "Doku/x.pdf": 1}
	var l []string
	for p := range b {
		l = append(l, "mkfile ~"+p)
	}
	r := analyze(t, build(t, tree{}, b, nil), DefaultLimits(), dump(l...))
	if len(r.Summary.Top) == 0 || r.Summary.Top[0].Dir != "Fotos/2026" || r.Summary.Top[0].Created != 3 || r.Summary.Top[0].Bytes != 30 {
		t.Fatalf("top %+v", r.Summary.Top)
	}
	if len(r.Summary.Top) > 8 {
		t.Errorf("too many: %d", len(r.Summary.Top))
	}
	// files in the root of the share
	r = analyze(t, build(t, tree{}, tree{"a": 1}, nil), DefaultLimits(), dump("mkfile ~a"))
	if len(r.Summary.Top) != 1 || r.Summary.Top[0].Dir != "." {
		t.Errorf("root: %+v", r.Summary.Top)
	}
}

func TestRealDumpsParse(t *testing.T) {
	for name, want := range map[string]string{
		"photo-changes.dump": "mkdir",
		"docker-links.dump":  "link",
		"share-escapes.dump": "unlink",
	} {
		f, err := os.Open(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		kinds := map[string]int{}
		for sc.Scan() {
			op, ok := ParseLine(sc.Text())
			if !ok {
				t.Fatalf("%s: unparsable %q", name, sc.Text())
			}
			if op.Kind != "snapshot" && !strings.HasPrefix(op.Path, "./") {
				t.Fatalf("%s: path %q of %q", name, op.Path, sc.Text())
			}
			kinds[op.Kind]++
		}
		f.Close()
		if kinds[want] == 0 {
			t.Errorf("%s: no %s in %v", name, want, kinds)
		}
	}
}

func TestRealEscapedNames(t *testing.T) {
	op, _ := ParseLine("link            ./share.20261129T1801/Backup/FOTO/Graduation/Graduation\\ 103.jpg dest=Backup/FOTO/Graduation/.Graduation\\ 103.jpg.LgnPSS")
	if op.Kind != "link" || op.Path != "./share.20261129T1801/Backup/FOTO/Graduation/Graduation 103.jpg" || op.Dest != "Backup/FOTO/Graduation/.Graduation 103.jpg.LgnPSS" {
		t.Errorf("%+v", op)
	}
	op, _ = ParseLine("truncate        ./s/Stick\\ 2,11,2008/CAE.CATPart size=213042")
	if op.Path != "./s/Stick 2,11,2008/CAE.CATPart" || op.Size != 213042 {
		t.Errorf("%+v", op)
	}
	op, _ = ParseLine("rename          ./s/o1-2-0 dest=./s/dir/n\\303\\244me\\ \\\\x\\tz")
	if op.Dest != "./s/dir/näme \\x\tz" {
		t.Errorf("%q", op.Dest)
	}
	// the padding after a short path is no part of it
	op, _ = ParseLine("set_xattr       ./share.20261203T2300/          name=system.posix_acl_access \\002\\000 len=52")
	if op.Path != "./share.20261203T2300/" {
		t.Errorf("%q", op.Path)
	}
	if _, ok := ParseLine(""); ok {
		t.Error("empty line")
	}
}
