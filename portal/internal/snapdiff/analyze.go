package snapdiff

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

// FS is the read access to the snapshots.
type FS interface {
	// Lstat looks at rel (without a leading slash, "" = root) in a snapshot.
	Lstat(snap, rel string) (os.FileInfo, error)
	// Walk visits everything below rel without following symbolic links.
	Walk(snap, rel string, fn func(rel string, d fs.DirEntry) error) error
}

// DirFS reads snapshots below Dir.
type DirFS struct{ Dir string }

func (d DirFS) Lstat(snap, rel string) (os.FileInfo, error) {
	return os.Lstat(filepath.Join(d.Dir, snap, filepath.FromSlash(rel)))
}

func (d DirFS) Walk(snap, rel string, fn func(string, fs.DirEntry) error) error {
	root := filepath.Join(d.Dir, snap)
	return filepath.WalkDir(filepath.Join(root, filepath.FromSlash(rel)), func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			if e != nil && e.IsDir() {
				return fs.SkipDir
			}
			return nil // unreadable entries are skipped; the caller counts what it saw
		}
		r, rerr := filepath.Rel(root, p)
		if rerr != nil {
			return nil
		}
		return fn(filepath.ToSlash(r), e)
	})
}

var tempRe = regexp.MustCompile(`^o\d+-\d+-\d+$`)

// isTemp: names that btrfs send uses while it builds the new tree.
func isTemp(p string) bool { return tempRe.MatchString(path.Base(p)) }

const (
	flagContent = 1
	flagMeta    = 2
)

// Analyzer digests the dump lines of one pair. Feed every line, then Finish.
type Analyzer struct {
	fs       FS
	from, to string
	lim      Limits
	prefix   string

	origin  map[string]string // current path -> path in the older snapshot ("" = new inode)
	newKind map[string]byte   // current path of a new inode -> f d l o
	deleted map[string]struct{}
	touched map[string]uint8
	linkBy  map[string]string // path in the older snapshot -> new hard link name

	ops         int
	partial     bool
	rekeySteps  int
	stat        int
	sizeTrouble bool
}

// NewAnalyzer starts an analysis of the change from -> to (snapshot names).
func NewAnalyzer(fsys FS, from, to string, lim Limits) *Analyzer {
	return &Analyzer{fs: fsys, from: from, to: to, lim: lim, prefix: "./" + to + "/",
		origin: map[string]string{}, newKind: map[string]byte{}, deleted: map[string]struct{}{},
		touched: map[string]uint8{}, linkBy: map[string]string{}}
}

func badRel(p string) bool {
	if p == "" {
		return true
	}
	for _, c := range strings.Split(p, "/") {
		if c == "" || c == "." || c == ".." {
			return true
		}
	}
	return strings.ContainsRune(p, 0)
}

// rel turns a path of the dump into a path inside the share ("" = the root).
func (a *Analyzer) rel(p string) (string, bool) {
	if p == "./"+a.to || p == a.prefix {
		return "", true
	}
	if strings.HasPrefix(p, a.prefix) {
		r := p[len(a.prefix):]
		return r, !badRel(r)
	}
	return "", false
}

// relDest: dest= of rename carries the ./<snapshot>/ prefix, dest= of link does not.
func (a *Analyzer) relDest(p string) (string, bool) {
	if strings.HasPrefix(p, a.prefix) {
		p = p[len(a.prefix):]
	} else {
		p = strings.TrimPrefix(p, "./")
	}
	return p, !badRel(p)
}

// resolve finds out which path in the older snapshot a current path stands for.
func (a *Analyzer) resolve(p string) (string, bool) {
	suffix, cur := "", p
	for {
		if o, ok := a.origin[cur]; ok {
			if o == "" {
				return "", true
			}
			return o + suffix, false
		}
		i := strings.LastIndexByte(cur, '/')
		if i < 0 {
			return p, false
		}
		suffix = cur[i:] + suffix
		cur = cur[:i]
	}
}

// Feed processes one line. It returns false when the limit of operations is
// reached and the rest of the stream is not needed.
func (a *Analyzer) Feed(line string) bool {
	op, ok := ParseLine(line)
	if !ok || op.Kind == "snapshot" || op.Kind == "subvol" {
		return true
	}
	a.ops++
	if a.ops > a.lim.MaxOps || len(a.origin)+len(a.touched)+len(a.deleted) > a.lim.MaxPaths {
		a.partial = true
		return false
	}
	p, ok := a.rel(op.Path)
	if !ok || p == "" {
		return true // outside the share or the root folder itself
	}
	switch op.Kind {
	case "mkfile":
		a.created(p, 'f')
	case "mkdir":
		a.created(p, 'd')
	case "symlink":
		a.created(p, 'l')
	case "mknod", "mkfifo", "mksock":
		a.created(p, 'o')
	case "link":
		a.created(p, 'f')
		if d, ok := a.relDest(op.Dest); ok {
			if o, isNew := a.resolve(d); !isNew {
				a.linkBy[o] = p
			}
		}
	case "rename":
		d, ok := a.relDest(op.Dest)
		if !ok {
			return true
		}
		a.rename(p, d)
	case "unlink", "rmdir":
		o, isNew := a.resolve(p)
		delete(a.origin, p)
		delete(a.newKind, p)
		if isNew {
			return true
		}
		if lp, ok := a.linkBy[o]; ok {
			if v, present := a.origin[lp]; present && v == "" {
				// the file lives on under another hard link: this was a move
				a.origin[lp] = o
				delete(a.linkBy, o)
				return true
			}
		}
		a.deleted[o] = struct{}{}
	case "update_extent", "write", "clone", "truncate", "fallocate", "encoded_write":
		a.touch(p, flagContent)
	case "utimes", "chmod", "chown", "set_xattr", "remove_xattr", "fileattr", "enable_verity":
		a.touch(p, flagMeta)
	}
	return true
}

func (a *Analyzer) created(p string, kind byte) {
	a.origin[p] = ""
	a.newKind[p] = kind
}

func (a *Analyzer) touch(p string, f uint8) {
	if o, isNew := a.resolve(p); !isNew {
		a.touched[o] |= f
	}
}

func (a *Analyzer) rename(src, dst string) {
	o, isNew := a.resolve(src)
	delete(a.origin, src)
	kind := a.newKind[src]
	delete(a.newKind, src)
	isDir := kind == 'd'
	if !isNew && !isDir {
		if fi, err := a.fs.Lstat(a.from, o); err == nil && fi.IsDir() {
			isDir = true
		}
	}
	if isDir {
		a.rekey(src, dst)
	}
	if isNew {
		a.origin[dst] = ""
		if kind != 0 {
			a.newKind[dst] = kind
		}
	} else {
		a.origin[dst] = o
	}
}

// rekey moves the entries below a renamed folder along (bounded work).
func (a *Analyzer) rekey(src, dst string) {
	if len(a.origin) == 0 {
		return
	}
	pre := src + "/"
	var keys []string
	for k := range a.origin {
		a.rekeySteps++
		if a.rekeySteps > 50_000_000 {
			return
		}
		if strings.HasPrefix(k, pre) {
			keys = append(keys, k)
		}
	}
	for _, k := range keys {
		nk := dst + "/" + k[len(pre):]
		a.origin[nk] = a.origin[k]
		delete(a.origin, k)
		if v, ok := a.newKind[k]; ok {
			a.newKind[nk] = v
			delete(a.newKind, k)
		}
	}
}

// ---------------- result ----------------

// Result is the finished analysis.
type Result struct {
	Summary Summary
	Stored  Stored
}

type entry struct {
	Item
	delta int64 // bytes this entry added (negative: removed)
}

func (a *Analyzer) lstat(snap, rel string) (os.FileInfo, bool) {
	a.stat++
	if a.stat > a.lim.MaxStat {
		a.sizeTrouble = true
		return nil, false
	}
	fi, err := a.fs.Lstat(snap, rel)
	if err != nil {
		return nil, false
	}
	return fi, true
}

func typeOf(fi os.FileInfo) string {
	switch {
	case fi.Mode()&os.ModeSymlink != 0:
		return "link"
	case fi.IsDir():
		return "dir"
	case fi.Mode().IsRegular():
		return "file"
	}
	return "other"
}

func sideOf(fi os.FileInfo) *Side {
	return &Side{Size: fi.Size(), MTime: fi.ModTime().Unix()}
}

func sameContent(x, y os.FileInfo) bool {
	return x.Size() == y.Size() && x.ModTime().Equal(y.ModTime())
}

func kindType(k byte) string {
	switch k {
	case 'f':
		return "file"
	case 'd':
		return "dir"
	case 'l':
		return "link"
	case 'o':
		return "other"
	}
	return ""
}

func parentOf(p string) string {
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		return p[:i]
	}
	return ""
}

// forward finds where a path of the older snapshot lives now.
func forward(fwd map[string]string, p string) string {
	suffix, cur := "", p
	for {
		if f, ok := fwd[cur]; ok {
			return f + suffix
		}
		i := strings.LastIndexByte(cur, '/')
		if i < 0 {
			return p
		}
		suffix = cur[i:] + suffix
		cur = cur[:i]
	}
}

func (a *Analyzer) hasDeletedAncestor(p string) bool {
	for {
		i := strings.LastIndexByte(p, '/')
		if i < 0 {
			return false
		}
		p = p[:i]
		if _, ok := a.deleted[p]; ok {
			return true
		}
	}
}

// Finish classifies everything that was fed.
func (a *Analyzer) Finish() Result {
	var (
		ents      []entry
		c         Counts
		createdB  int64
		deletedB  int64
		growth    int64
		shrink    int64
		meta      []Item
		handled   = map[string]bool{}
		replaced  = map[string]bool{}
		fwd       = map[string]string{}
		parents   = map[string]bool{}
		createdD  = map[string]int{} // created folders -> index in ents
		metaCount int
	)
	addMeta := func(p string, note string) {
		metaCount++
		if len(meta) < a.lim.MaxMeta {
			it := Item{Path: p, Kind: KindMeta, Type: "file", Note: note}
			if fi, err := a.fs.Lstat(a.to, p); err == nil {
				it.Type = typeOf(fi)
				it.After = sideOf(fi)
			}
			meta = append(meta, it)
		}
	}

	for p, o := range a.origin {
		if o != "" && o != p && !isTemp(p) {
			fwd[o] = p
		}
	}

	// replaced: deleted and created again under the same name (an editor that saves by replacing)
	for p, o := range a.origin {
		if o != "" || isTemp(p) {
			continue
		}
		if _, ok := a.deleted[p]; !ok {
			continue
		}
		fa, oka := a.lstat(a.from, p)
		fb, okb := a.lstat(a.to, p)
		if !oka || !okb || fa.IsDir() || fb.IsDir() {
			continue
		}
		replaced[p] = true
		handled[p] = true
		parents[parentOf(p)] = true
		if sameContent(fa, fb) {
			addMeta(p, "same_size_time")
			continue
		}
		e := entry{Item: Item{Path: p, Kind: KindModified, Type: typeOf(fb), Before: sideOf(fa), After: sideOf(fb)}, delta: fb.Size() - fa.Size()}
		ents = append(ents, e)
		c.Modified++
	}

	// new entries
	for p, o := range a.origin {
		if o != "" || isTemp(p) || replaced[p] {
			continue
		}
		typ := kindType(a.newKind[p])
		var fi os.FileInfo
		if f, ok := a.lstat(a.to, p); ok {
			fi = f
			typ = typeOf(f)
		} else if typ == "" || !a.sizeTrouble {
			continue // not there any more (created, then removed again) or unreadable
		}
		parents[parentOf(p)] = true
		e := entry{Item: Item{Path: p, Kind: KindCreated, Type: typ}}
		if fi != nil {
			e.After = sideOf(fi)
		}
		if typ == "dir" {
			c.DirsCreated++
			createdD[p] = len(ents)
			ents = append(ents, e)
			continue
		}
		c.Created++
		if fi != nil {
			e.delta = fi.Size()
			createdB += fi.Size()
		}
		ents = append(ents, e)
	}

	// moved entries
	for p, o := range a.origin {
		if o == "" || o == p || isTemp(p) {
			continue
		}
		fb, okb := a.lstat(a.to, p)
		if !okb {
			continue
		}
		parents[parentOf(p)] = true
		parents[parentOf(o)] = true
		handled[o] = true
		e := entry{Item: Item{Path: p, Kind: KindRenamed, Type: typeOf(fb), From: o, After: sideOf(fb)}}
		if fa, ok := a.lstat(a.from, o); ok {
			e.Before = sideOf(fa)
			if a.touched[o]&flagContent != 0 && !fb.IsDir() && !sameContent(fa, fb) {
				e.Kind = KindModified
				e.delta = fb.Size() - fa.Size()
				c.Modified++
				ents = append(ents, e)
				continue
			}
		}
		c.Renamed++
		if fb.IsDir() {
			e.Files, e.Bytes, e.Inexact = a.sizeOf(a.to, p)
			e.After, e.Before = nil, nil
		}
		ents = append(ents, e)
	}

	// deleted entries
	dirsToWalk := []string{}
	for o := range a.deleted {
		if replaced[o] || a.hasDeletedAncestor(o) {
			continue
		}
		parents[parentOf(o)] = true
		fa, ok := a.lstat(a.from, o)
		if !ok {
			if a.sizeTrouble {
				c.Deleted++
			}
			continue
		}
		if fa.IsDir() {
			dirsToWalk = append(dirsToWalk, o)
			continue
		}
		e := entry{Item: Item{Path: o, Kind: KindDeleted, Type: typeOf(fa), Before: sideOf(fa)}, delta: -fa.Size()}
		ents = append(ents, e)
		c.Deleted++
		deletedB += fa.Size()
	}
	sort.Strings(dirsToWalk)
	for _, d := range dirsToWalk {
		di := entry{Item: Item{Path: d, Kind: KindDeleted, Type: "dir"}}
		c.DirsDeleted++
		walked := 0
		_ = a.fs.Walk(a.from, d, func(r string, de fs.DirEntry) error {
			if r == d {
				return nil
			}
			a.stat++
			if walked >= a.lim.WalkLimit || a.stat > a.lim.MaxStat {
				di.Inexact = true
				a.sizeTrouble = true
				a.partial = true // the files of this folder are not all counted
				return fs.SkipAll
			}
			walked++
			if _, moved := fwd[r]; moved {
				if de.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if de.IsDir() {
				c.DirsDeleted++
				return nil
			}
			fi, err := de.Info()
			if err != nil {
				return nil
			}
			e := entry{Item: Item{Path: r, Kind: KindDeleted, Type: typeOf(fi), Before: sideOf(fi)}, delta: -fi.Size()}
			ents = append(ents, e)
			c.Deleted++
			deletedB += fi.Size()
			di.Files++
			di.Bytes += fi.Size()
			return nil
		})
		ents = append(ents, di)
	}

	// content changes of entries that kept their name (or moved with their folder)
	for o, f := range a.touched {
		if f&flagContent == 0 || handled[o] {
			continue
		}
		if _, gone := a.deleted[o]; gone || a.hasDeletedAncestor(o) {
			continue
		}
		cur := forward(fwd, o)
		fa, oka := a.lstat(a.from, o)
		fb, okb := a.lstat(a.to, cur)
		if !oka || !okb {
			if a.sizeTrouble && !(oka && okb) {
				c.Modified++
			}
			continue
		}
		if fa.IsDir() || fb.IsDir() {
			continue
		}
		if sameContent(fa, fb) {
			addMeta(cur, "same_size_time")
			continue
		}
		e := entry{Item: Item{Path: cur, Kind: KindModified, Type: typeOf(fb), Before: sideOf(fa), After: sideOf(fb)}, delta: fb.Size() - fa.Size()}
		if cur != o {
			e.From = o
		}
		ents = append(ents, e)
		c.Modified++
	}

	// only metadata
	for o, f := range a.touched {
		if f&flagContent != 0 || handled[o] {
			continue
		}
		if _, gone := a.deleted[o]; gone || a.hasDeletedAncestor(o) {
			continue
		}
		if forward(fwd, o) != o {
			continue
		}
		if parents[o] {
			continue // time stamp of a folder whose content changed
		}
		addMeta(o, "")
	}
	c.MetadataOnly = metaCount

	// sizes of created folders
	for i := range ents {
		e := &ents[i]
		if e.Kind != KindCreated || e.Type == "dir" {
			continue
		}
		for q := parentOf(e.Path); q != ""; q = parentOf(q) {
			// the top-most created folder collects the file
			if idx, ok := createdD[q]; ok {
				top := idx
				for r := parentOf(q); r != ""; r = parentOf(r) {
					if j, ok := createdD[r]; ok {
						top = j
					}
				}
				ents[top].Files++
				if e.After != nil {
					ents[top].Bytes += e.After.Size
				}
				break
			}
		}
	}
	// keep only the top-most created folders as folder items
	kept := ents[:0]
	for _, e := range ents {
		if e.Kind == KindCreated && e.Type == "dir" {
			top := true
			for q := parentOf(e.Path); q != ""; q = parentOf(q) {
				if _, ok := createdD[q]; ok {
					top = false
					break
				}
			}
			if !top {
				continue
			}
		}
		kept = append(kept, e)
	}
	ents = kept

	var added, removed int64
	for _, e := range ents {
		if e.Type == "dir" {
			continue
		}
		if e.delta > 0 {
			growth += e.delta
		} else {
			shrink -= e.delta
		}
	}
	added, removed = growth, shrink

	s := Summary{Version: Version, From: a.from, To: a.to, Counts: c,
		Bytes:   Bytes{Added: added, Removed: removed, Delta: added - removed},
		Partial: a.partial, SizesPartial: a.sizeTrouble}
	s.Top = topDirs(ents)
	s.Flags = a.flags(c, createdB, deletedB, ents)

	sort.SliceStable(ents, func(i, j int) bool {
		x, y := ents[i], ents[j]
		if (x.Kind == KindDeleted) != (y.Kind == KindDeleted) {
			return x.Kind == KindDeleted
		}
		sx, sy := weight(x.Item), weight(y.Item)
		if sx != sy {
			return sx > sy
		}
		return x.Path < y.Path
	})
	items := make([]Item, 0, len(ents))
	for _, e := range ents {
		items = append(items, cleanItem(e.Item))
	}
	if len(items) > a.lim.MaxItems {
		s.Truncated = len(items) - a.lim.MaxItems
		items = items[:a.lim.MaxItems]
	}
	for i := range meta {
		meta[i] = cleanItem(meta[i])
	}
	if metaCount > len(meta) {
		s.MetaTruncated = metaCount - len(meta)
	}
	sort.Slice(meta, func(i, j int) bool { return meta[i].Path < meta[j].Path })
	if meta == nil {
		meta = []Item{}
	}
	return Result{Summary: s, Stored: Stored{Items: items, Meta: meta}}
}

func weight(it Item) int64 {
	if it.Type == "dir" {
		return it.Bytes
	}
	var w int64
	if it.Before != nil {
		w = it.Before.Size
	}
	if it.After != nil && it.After.Size > w {
		w = it.After.Size
	}
	return w
}

// cleanItem makes names safe for JSON and bounded in length.
func cleanItem(it Item) Item {
	var bad bool
	it.Path, bad = cleanName(it.Path)
	if it.From != "" {
		var b2 bool
		it.From, b2 = cleanName(it.From)
		bad = bad || b2
	}
	it.BadName = bad
	return it
}

func cleanName(s string) (string, bool) {
	bad := false
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "�")
		bad = true
	}
	if len(s) > MaxPath {
		s = s[:MaxPath]
		for !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
		bad = true
	}
	return s, bad
}

// sizeOf counts files and bytes below a folder (bounded).
func (a *Analyzer) sizeOf(snap, rel string) (files int, size int64, inexact bool) {
	seen := 0
	_ = a.fs.Walk(snap, rel, func(r string, d fs.DirEntry) error {
		if r == rel {
			return nil
		}
		a.stat++
		if seen >= a.lim.WalkLimit || a.stat > a.lim.MaxStat {
			inexact = true
			a.sizeTrouble = true
			return fs.SkipAll
		}
		seen++
		if d.IsDir() {
			return nil
		}
		files++
		if fi, err := d.Info(); err == nil {
			size += fi.Size()
		}
		return nil
	})
	return
}

// countFiles counts the files of the older snapshot, at most limit of them.
func (a *Analyzer) countFiles(limit int) (n int, exact bool) {
	exact = true
	_ = a.fs.Walk(a.from, "", func(r string, d fs.DirEntry) error {
		if d.IsDir() {
			return nil
		}
		if n >= limit {
			exact = false
			return fs.SkipAll
		}
		n++
		return nil
	})
	return
}

func (a *Analyzer) flags(c Counts, createdB, deletedB int64, ents []entry) []string {
	out := []string{}
	if a.partial {
		out = append(out, FlagPartial)
	}
	total, known, counted := 0, false, false
	totalFiles := func() (int, bool) {
		if !counted {
			counted = true
			total, known = a.countFiles(a.lim.WalkLimit)
		}
		return total, known
	}
	del := c.Deleted > 0 && (c.Deleted >= MassDeleteFiles || deletedB >= MassDeleteBytes)
	if !del && c.Deleted >= 10 {
		if n, ok := totalFiles(); ok && n > 0 && c.Deleted*100 >= n*MassDeletePercent {
			del = true
		}
	}
	if del {
		out = append(out, FlagMassDelete)
	}
	if c.Modified >= MassChangeFiles {
		n, ok := totalFiles()
		switch {
		case ok && n > 0 && c.Modified*100 >= n*MassChangePercent:
			out = append(out, FlagMassChange)
		case !ok && c.Modified >= a.lim.WalkLimit/2:
			out = append(out, FlagMassChange)
		}
	}
	if createdB >= BigGrowthBytes {
		out = append(out, FlagBigGrowth)
	}
	if manyRenames(ents) {
		out = append(out, FlagManyRename)
	}
	if c.Created+c.Modified+c.Deleted+c.Renamed+c.DirsCreated+c.DirsDeleted == 0 && !a.partial {
		out = append(out, FlagNothing)
	}
	return out
}

// manyRenames: many files got the same new extension.
func manyRenames(ents []entry) bool {
	n := 0
	ext := map[string]int{}
	for _, e := range ents {
		if e.Kind != KindRenamed || e.Type == "dir" {
			continue
		}
		n++
		ne := strings.ToLower(path.Ext(e.Path))
		if ne != "" && ne != strings.ToLower(path.Ext(e.From)) {
			ext[ne]++
		}
	}
	for _, v := range ext {
		if v >= RenameFiles && v*100 >= n*RenamePercent {
			return true
		}
	}
	return false
}

// topDirs finds the folders with the most changes. It starts with the main
// folders of the share and looks one or two levels deeper where a single
// folder holds most of the changes.
func topDirs(ents []entry) []TopDir {
	type rec struct {
		dir  []string
		kind string
		abs  int64
	}
	var recs []rec
	for _, e := range ents {
		if e.Type == "dir" {
			continue
		}
		d := parentOf(e.Path)
		var comps []string
		if d != "" {
			comps = strings.Split(d, "/")
		}
		abs := e.delta
		if abs < 0 {
			abs = -abs
		}
		recs = append(recs, rec{dir: comps, kind: e.Kind, abs: abs})
	}
	if len(recs) == 0 {
		return []TopDir{}
	}
	depth := make([]int, len(recs))
	for i := range recs {
		depth[i] = min(1, len(recs[i].dir))
	}
	key := func(i int) string { return strings.Join(recs[i].dir[:depth[i]], "/") }
	for round := 0; round < 2; round++ {
		cnt := map[string]int{}
		for i := range recs {
			cnt[key(i)]++
		}
		best, bn := "", 0
		for k, n := range cnt {
			if n > bn || (n == bn && k < best) {
				best, bn = k, n
			}
		}
		if best == "" || bn*100 < len(recs)*60 {
			break
		}
		deeper := false
		for i := range recs {
			if key(i) == best && len(recs[i].dir) > depth[i] {
				deeper = true
			}
		}
		if !deeper {
			break
		}
		for i := range recs {
			if key(i) == best && len(recs[i].dir) > depth[i] {
				depth[i]++
			}
		}
	}
	by := map[string]*TopDir{}
	for i, r := range recs {
		k := key(i)
		if k == "" {
			k = "."
		}
		t := by[k]
		if t == nil {
			t = &TopDir{Dir: k}
			by[k] = t
		}
		switch r.kind {
		case KindCreated:
			t.Created++
		case KindModified:
			t.Modified++
		case KindDeleted:
			t.Deleted++
		case KindRenamed:
			t.Renamed++
		}
		t.Bytes += r.abs
	}
	out := make([]TopDir, 0, len(by))
	for _, t := range by {
		d, _ := cleanName(t.Dir)
		t.Dir = d
		out = append(out, *t)
	}
	sort.Slice(out, func(i, j int) bool {
		x, y := out[i], out[j]
		if x.Bytes != y.Bytes {
			return x.Bytes > y.Bytes
		}
		nx, ny := x.Created+x.Modified+x.Deleted+x.Renamed, y.Created+y.Modified+y.Deleted+y.Renamed
		if nx != ny {
			return nx > ny
		}
		return x.Dir < y.Dir
	})
	if len(out) > 8 {
		out = out[:8]
	}
	return out
}
