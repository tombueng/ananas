// Package snapdiff summarises what changed between two read-only btrfs
// snapshots of a share: how many files are new, changed, deleted or moved,
// how many bytes that is, where it happened and whether it looks plausible.
//
// The input is `btrfs send --no-data -p <older> <newer> | btrfs receive --dump`
// (metadata only). Operations that merely touch time stamps, permissions, owners
// or xattrs are counted separately, never reported as a change. Results are cached (cache.go).
package snapdiff

import (
	"strconv"
	"strings"
)

// Op is one line of `btrfs receive --dump`.
type Op struct {
	Kind string // mkfile, rename, unlink, update_extent, utimes, …
	Path string // first path of the line, unescaped, as printed (./<snapshot>/…)
	Dest string // dest=… of rename, link and symlink, unescaped
	Size int64  // size=… of truncate
}

// ParseLine splits one dump line: operation, escaped path ("\ " space, "\\" backslash,
// "\ooo" octal), then key=value pairs of which only dest= and size= are used.
func ParseLine(line string) (Op, bool) {
	line = strings.TrimRight(line, "\r\n")
	i := 0
	for i < len(line) && line[i] != ' ' && line[i] != '\t' {
		i++
	}
	if i == 0 {
		return Op{}, false
	}
	op := Op{Kind: line[:i]}
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	if i >= len(line) {
		return op, true
	}
	op.Path, i = unescapeToken(line, i)
	switch op.Kind {
	case "rename", "link", "symlink", "truncate":
	default:
		return op, true
	}
	for i < len(line) {
		for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
			i++
		}
		switch {
		case strings.HasPrefix(line[i:], "dest="):
			op.Dest, i = unescapeToken(line, i+len("dest="))
		case strings.HasPrefix(line[i:], "size="):
			var v string
			v, i = unescapeToken(line, i+len("size="))
			op.Size, _ = strconv.ParseInt(v, 10, 64)
		default:
			_, i = unescapeToken(line, i)
		}
	}
	return op, true
}

// unescapeToken reads from s[i:] up to the next unescaped blank.
func unescapeToken(s string, i int) (string, int) {
	var b []byte
	for i < len(s) {
		c := s[i]
		if c == ' ' || c == '\t' {
			break
		}
		if c != '\\' || i+1 >= len(s) {
			b = append(b, c)
			i++
			continue
		}
		i++
		e := s[i]
		switch {
		case e >= '0' && e <= '7':
			v, n := 0, 0
			for n < 3 && i < len(s) && s[i] >= '0' && s[i] <= '7' {
				v = v*8 + int(s[i]-'0')
				i++
				n++
			}
			b = append(b, byte(v))
			continue
		case e == 'a':
			b = append(b, 7)
		case e == 'b':
			b = append(b, 8)
		case e == 'e':
			b = append(b, 27)
		case e == 'f':
			b = append(b, 12)
		case e == 'n':
			b = append(b, 10)
		case e == 'r':
			b = append(b, 13)
		case e == 't':
			b = append(b, 9)
		case e == 'v':
			b = append(b, 11)
		default: // "\ ", "\\" and anything unknown stand for the character itself
			b = append(b, e)
		}
		i++
	}
	return string(b), i
}
