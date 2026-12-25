// Package files is the file explorer's back end. Every file access runs in
// a short-lived child process (`nasportal file`) that the root helper starts
// with the UID, GID and supplementary groups of the logged-in user, so Linux
// permissions and ACLs decide – nothing here re-implements a permission check.
//
// Paths from the browser are always relative to a share root. The child opens
// the root once and resolves everything below it with openat2 (RESOLVE_BENEATH),
// so neither ".." nor a symbolic link can lead out of the share. Kernels without
// openat2 get a component-by-component walk that follows no symbolic links.
//
// Protocol on the child's stdin/stdout (one Unix socket):
//
//	helper → child   Anfrage as one JSON line
//	child  → web     Kopf as one JSON line (ok or error)
//	child  → web     payload in frames (uint32 length + data, length 0 = end)
//
// "lesen" waits for {"from":N} before it sends the file from offset N,
// "schreiben" reads exactly Groesse bytes and answers with a second Kopf.
package files

import (
	"strings"
	"unicode/utf8"

	"nasportal/internal/model"
)

// Limits.
const (
	MaxPath       = 4096
	MaxName       = 255
	MaxPaths      = 500
	MaxSearch     = 200
	MaxShare      = 80
	MaxSize       = int64(1) << 44 // 16 TiB per upload
	MaxList       = 20000          // entries of one folder
	MaxHits       = 500
	MaxDepth      = 64
	maxHeaderLine = 64 << 10
	maxRequest    = 1 << 20
	frameSize     = 64 << 10
)

// Auftrag is what the web process may ask for. The helper adds the share
// roots (Anfrage); the identity comes from the session, never from here.
type Job struct {
	Op          string   `json:"op"`
	Share       string   `json:"share,omitempty"`
	Path        string   `json:"path,omitempty"`
	Name        string   `json:"name,omitempty"`
	Paths       []string `json:"paths,omitempty"`
	TargetShare string   `json:"target_share,omitempty"`
	Target      string   `json:"target,omitempty"`
	Conflict    string   `json:"conflict,omitempty"` // "", "ersetzen", "beide"
	Permanent   bool     `json:"permanent,omitempty"`
	Size        int64    `json:"size,omitempty"`
	Search      string   `json:"search,omitempty"`
}

// Operations.
const (
	OpShares = "shares"
	OpList   = "list"
	OpRead   = "read"
	OpZip    = "zip"
	OpSearch = "search"
	OpWrite  = "write"
	OpFolder = "folder"
	OpRename = "rename"
	OpMove   = "move"
	OpCopy   = "copy"
	OpDelete = "delete"
)

var writing = map[string]bool{OpWrite: true, OpFolder: true, OpRename: true,
	OpMove: true, OpCopy: true, OpDelete: true}

var known = map[string]bool{OpShares: true, OpList: true, OpRead: true, OpZip: true, OpSearch: true,
	OpWrite: true, OpFolder: true, OpRename: true, OpMove: true, OpCopy: true, OpDelete: true}

// Schreibend reports whether the operation changes something (audit log).
func (a Job) Writing() bool { return writing[a.Op] }

// Lang reports operations that may take minutes (copy, delete trees).
func (a Job) Lang() bool {
	return a.Op == OpMove || a.Op == OpCopy || a.Op == OpDelete
}

// Strom reports operations that move file contents (no fixed time limit;
// the web process watches for idle connections).
func (a Job) Stream() bool { return a.Op == OpRead || a.Op == OpZip || a.Op == OpWrite }

// FreigabenNoetig lists the shares the operation touches.
func (a Job) SharesNeeded() []string {
	if a.Op == OpShares {
		return nil
	}
	out := []string{a.Share}
	if (a.Op == OpMove || a.Op == OpCopy) && a.TargetShare != "" && a.TargetShare != a.Share {
		out = append(out, a.TargetShare)
	}
	return out
}

// AuditParams: what the audit log records (names and paths, never contents).
func (a Job) AuditParams() map[string]any {
	p := map[string]any{"share": a.Share}
	if a.Path != "" {
		p["path"] = a.Path
	}
	if a.Name != "" {
		p["name"] = a.Name
	}
	if len(a.Paths) > 0 {
		l := a.Paths
		if len(l) > 20 {
			l = append(append([]string{}, l[:20]...), "…")
		}
		p["paths"] = strings.Join(l, ", ")
		p["count"] = len(a.Paths)
	}
	if a.Op == OpMove || a.Op == OpCopy {
		p["target_share"] = a.targetShare()
		p["target"] = a.Target
	}
	if a.Conflict != "" {
		p["conflict"] = a.Conflict
	}
	if a.Permanent {
		p["permanent"] = true
	}
	if a.Op == OpWrite {
		p["size"] = a.Size
	}
	return p
}

func (a Job) targetShare() string {
	if a.TargetShare == "" {
		return a.Share
	}
	return a.TargetShare
}

func invalid(format string, v ...any) error { return model.Errorf(model.KindInvalid, format, v...) }

// Pruefen validates and normalises the request in place. It runs in the web
// process (early answer), in the helper and again in the child.
func (a *Job) Check() error {
	if !known[a.Op] {
		return invalid("unknown file operation %q", a.Op)
	}
	if a.Op != OpShares {
		if err := CheckShare(a.Share); err != nil {
			return err
		}
	}
	if a.TargetShare != "" {
		if err := CheckShare(a.TargetShare); err != nil {
			return err
		}
	}
	var err error
	if a.Path, err = CleanRel(a.Path); err != nil {
		return err
	}
	if a.Target, err = CleanRel(a.Target); err != nil {
		return err
	}
	if len(a.Paths) > MaxPaths {
		return invalid("too many items (at most %d at once)", MaxPaths)
	}
	for i, p := range a.Paths {
		if a.Paths[i], err = CleanRel(p); err != nil {
			return err
		}
		if a.Paths[i] == "" {
			return invalid("the shared folder itself cannot be used here")
		}
	}
	switch a.Conflict {
	case "", "replace", "both":
	case "ersetzen":
		a.Conflict = "replace"
	case "beide":
		a.Conflict = "both"
	default:
		return invalid("unknown conflict mode %q", a.Conflict)
	}
	if a.Size < 0 || a.Size > MaxSize {
		return invalid("invalid size")
	}
	switch a.Op {
	case OpRead:
		if a.Path == "" {
			return invalid("missing file")
		}
	case OpZip, OpDelete, OpMove, OpCopy:
		if len(a.Paths) == 0 {
			return invalid("nothing selected")
		}
	case OpWrite, OpFolder:
		if err := CheckName(a.Name); err != nil {
			return err
		}
	case OpRename:
		if a.Path == "" {
			return invalid("the shared folder itself cannot be renamed")
		}
		if err := CheckName(a.Name); err != nil {
			return err
		}
	case OpSearch:
		s := strings.TrimSpace(a.Search)
		if s == "" || len(s) > MaxSearch || strings.ContainsRune(s, 0) || !utf8.ValidString(s) {
			return invalid("invalid search text")
		}
		a.Search = s
	}
	return nil
}

// PruefeFreigabe checks a share name (as Samba knows it).
func CheckShare(n string) error {
	if n == "" || len(n) > MaxShare || strings.ContainsAny(n, "/\\\x00") || n == "." || n == ".." || !utf8.ValidString(n) {
		return invalid("invalid shared folder name")
	}
	return nil
}

// CleanRel normalises a path relative to a share root: empty and "."
// components are dropped, ".." and absolute paths are refused.
func CleanRel(p string) (string, error) {
	if p == "" {
		return "", nil
	}
	if len(p) > MaxPath || strings.IndexByte(p, 0) >= 0 {
		return "", invalid("invalid path")
	}
	if p[0] == '/' {
		return "", invalid("absolute paths are not allowed")
	}
	parts := make([]string, 0, strings.Count(p, "/")+1)
	for _, t := range strings.Split(p, "/") {
		switch t {
		case "", ".":
			continue
		case "..":
			return "", invalid("“..” is not allowed in paths")
		}
		if len(t) > MaxName {
			return "", invalid("name too long")
		}
		parts = append(parts, t)
	}
	return strings.Join(parts, "/"), nil
}

// PruefeName checks a new file or folder name.
func CheckName(n string) error {
	switch {
	case n == "" || n == "." || n == "..":
		return invalid("invalid name")
	case len(n) > MaxName:
		return invalid("name too long (at most %d bytes)", MaxName)
	case !utf8.ValidString(n):
		return invalid("name is not valid UTF-8")
	}
	for _, r := range n {
		if r == '/' || r < 0x20 || r == 0x7f {
			return invalid("names must not contain “/” or control characters")
		}
	}
	return nil
}

// Join joins a relative directory and a name.
func Join(dir, name string) string {
	if dir == "" {
		return name
	}
	if name == "" {
		return dir
	}
	return dir + "/" + name
}

// split returns the parent directory and the last component.
func split(rel string) (string, string) {
	if i := strings.LastIndexByte(rel, '/'); i >= 0 {
		return rel[:i], rel[i+1:]
	}
	return "", rel
}

// WurzelInfo describes one share for the child. The helper fills it from the
// Samba configuration; the browser never sends a root path.
type RootInfo struct {
	Path    string `json:"path"`
	Comment string `json:"comment,omitempty"`
	// Ort: a mounted volume shown to administrators, not a Samba share
	LocalOnly bool `json:"local_only,omitempty"`
	// Papierkorb: recycle repository relative to the root ("" = none)
	RecycleBin     string   `json:"recycle_bin,omitempty"`
	RecycleBinTree bool     `json:"recycle_bin_tree,omitempty"` // recycle:keeptree
	RecycleBinMode uint32   `json:"recycle_bin_mode,omitempty"` // recycle:directory_mode
	Veto           []string `json:"veto,omitempty"`             // veto files patterns
	// DenyTop lists names that do not exist for the account at the top level of the root: not listed, not
	// found by search, not opened, not renamed or moved from or to (a tenant's "sites" folder with the
	// website files, which only the website pages and SFTP of the site may reach).
	DenyTop []string `json:"deny_top,omitempty"`
}

// Anfrage is what the child reads first.
type Request struct {
	Job
	Roots map[string]RootInfo `json:"roots"`
}

// Kopf is the child's first answer line.
type Header struct {
	OK      bool   `json:"ok"`
	Art     string `json:"kind,omitempty"`
	Failure string `json:"error,omitempty"`
	Size    int64  `json:"size,omitempty"`
	At      int64  `json:"time,omitempty"`
}

// Err turns an error answer into a model error.
func (k Header) Err() error {
	if k.OK {
		return nil
	}
	kind := model.Kind(k.Art)
	switch kind {
	case model.KindInvalid, model.KindDenied, model.KindNotFound, model.KindBusy, model.KindConflict, model.KindUnavailable:
	default:
		kind = model.KindInternal
	}
	return &model.Error{Kind: kind, Msg: k.Failure}
}

func headerOff(err error) Header {
	return Header{Art: string(model.KindOf(err)), Failure: err.Error()}
}
