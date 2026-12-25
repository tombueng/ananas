package samba

// Share management. Layout:
//
//	/etc/samba/smb.conf            [global] … + "include = /etc/samba/freigaben.conf"
//	/etc/samba/freigaben.conf      one "include = /etc/samba/freigaben.d/<name>.conf" per share
//	/etc/samba/freigaben.d/*.conf  one share section each
//
// Samba cannot include a directory, hence the index file. Changes are backed up and
// checked with `testparm -s`; on failure the old files come back.

import (
	"bufio"
	"bytes"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"nasportal/internal/model"
)

// Paths of the managed layout.
type Layout struct {
	Conf      string // /etc/samba/smb.conf
	Index     string // /etc/samba/freigaben.conf
	SharesDir string // /etc/samba/freigaben.d
	Volume    string // /volume1 – new shares are created here
	SnapDir   string // /volume1/.snapshots – default for "previous versions"
}

func DefaultLayout() Layout {
	return Layout{Conf: "/etc/samba/smb.conf", Index: "/etc/samba/freigaben.conf", SharesDir: "/etc/samba/freigaben.d",
		Volume: "/volume1", SnapDir: "/volume1/.snapshots"}
}

// Protected share names: cannot be removed through the portal.
var ProtectedShares = map[string]bool{"home": true, "homes": true}

var (
	shareNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,62}$`)
	headerRe    = regexp.MustCompile(`^\s*\[([^\]]*)\]`)
	includeRe   = regexp.MustCompile(`(?i)^\s*include\s*=\s*(.*?)\s*$`)
	userRe      = regexp.MustCompile(`^[@+&]{0,2}[A-Za-z0-9_][A-Za-z0-9_.-]{0,31}$`)
)

var reservedShares = map[string]bool{"global": true, "homes": true, "printers": true, "print$": true, "ipc$": true}

// ValidShareName checks a new share name (also used as folder and file name).
func ValidShareName(n string) error {
	if !shareNameRe.MatchString(n) || strings.HasSuffix(n, ".") {
		return model.Errorf(model.KindInvalid, "share name: letters, digits, _ . - (max. 63), not starting with a dot")
	}
	if reservedShares[strings.ToLower(n)] {
		return model.Errorf(model.KindInvalid, "share name %q is reserved", n)
	}
	return nil
}

// ValidValue checks a free-text value (comment) for smb.conf.
func ValidValue(v string) error {
	if len(v) > 200 || strings.ContainsAny(v, "\n\r\x00") || strings.HasSuffix(strings.TrimSpace(v), `\`) {
		return model.Errorf(model.KindInvalid, "text must be one line (max. 200) and must not end with a backslash")
	}
	for _, r := range v {
		if r < 0x20 || r == 0x7f {
			return model.Errorf(model.KindInvalid, "text contains control characters")
		}
	}
	return nil
}

// ValidUserList checks "valid users" entries for syntax; existence is checked by the caller.
func ValidUserList(list []string) error {
	for _, u := range list {
		if !userRe.MatchString(u) {
			return model.Errorf(model.KindInvalid, "invalid user or group %q", u)
		}
	}
	return nil
}

// IsMigrated reports whether smb.conf includes the index file.
func IsMigrated(conf []byte, index string) bool {
	for _, l := range strings.Split(string(conf), "\n") {
		if m := includeRe.FindStringSubmatch(l); m != nil && m[1] == index {
			return true
		}
	}
	return false
}

// RawSection is the verbatim text of one share section.
type RawSection struct {
	Name string
	File string // file name below SharesDir
	Text string
}

// Split cuts smb.conf into the [global] part and the share sections, keeping
// every line as it is. Layouts the portal does not understand are refused.
func Split(conf []byte) (string, []RawSection, error) {
	var global strings.Builder
	var secs []RawSection
	var cur *strings.Builder
	sc := bufio.NewScanner(bytes.NewReader(conf))
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if m := headerRe.FindStringSubmatch(line); m != nil {
			name := strings.TrimSpace(m[1])
			if strings.EqualFold(name, "global") {
				if len(secs) > 0 {
					return "", nil, model.Errorf(model.KindInvalid, "[global] appears after a share – please tidy smb.conf by hand first")
				}
				cur = &global
			} else {
				secs = append(secs, RawSection{Name: name})
				cur = nil
			}
		}
		if includeRe.MatchString(line) {
			return "", nil, model.Errorf(model.KindInvalid, "smb.conf already contains include lines – migrate by hand")
		}
		if cur == nil && len(secs) > 0 {
			secs[len(secs)-1].Text += line + "\n"
			continue
		}
		global.WriteString(line + "\n")
	}
	if err := sc.Err(); err != nil {
		return "", nil, err
	}
	used := map[string]bool{}
	for i := range secs {
		base := fileName(secs[i].Name)
		f := base
		for n := 2; used[strings.ToLower(f)]; n++ {
			f = fmt.Sprintf("%s_%d", base, n)
		}
		used[strings.ToLower(f)] = true
		secs[i].File = f + ".conf"
	}
	return global.String(), secs, nil
}

func fileName(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	s := strings.TrimLeft(b.String(), ".")
	if s == "" {
		s = "share"
	}
	return s
}

// IndexText builds freigaben.conf for the given files.
func IndexText(dir string, files []string) string {
	var b strings.Builder
	b.WriteString("# Verwaltet von nasportal: eine Zeile je Freigabe (Samba kann keine Verzeichnisse einbinden).\n")
	for _, f := range files {
		b.WriteString("include = " + strings.TrimRight(dir, "/") + "/" + f + "\n")
	}
	return b.String()
}

// IndexFiles reads the file names from freigaben.conf.
func IndexFiles(index []byte, dir string) []string {
	var out []string
	prefix := strings.TrimRight(dir, "/") + "/"
	for _, l := range strings.Split(string(index), "\n") {
		if m := includeRe.FindStringSubmatch(l); m != nil && strings.HasPrefix(m[1], prefix) {
			out = append(out, strings.TrimPrefix(m[1], prefix))
		}
	}
	return out
}

// GlobalWithInclude appends the include line to the [global] part.
func GlobalWithInclude(global, index string) string {
	return strings.TrimRight(global, "\n") + "\n\n# Freigaben (verwaltet von nasportal)\ninclude = " + index + "\n"
}

// ---------------- section editing ----------------

type paramLine struct {
	key        string // normalised
	start, end int    // line range [start, end)
}

func sectionParams(lines []string) []paramLine {
	var out []paramLine
	for i := 0; i < len(lines); i++ {
		l := strings.TrimSpace(lines[i])
		if l == "" || l[0] == '#' || l[0] == ';' || l[0] == '[' {
			continue
		}
		k, _, ok := strings.Cut(l, "=")
		if !ok {
			continue
		}
		p := paramLine{key: normKey(k), start: i, end: i + 1}
		for p.end-1 < len(lines) && strings.HasSuffix(lines[p.end-1], `\`) && p.end < len(lines) {
			p.end++
		}
		i = p.end - 1
		out = append(out, p)
	}
	return out
}

// aliases of a managed key that must be replaced too
var keyAliases = map[string][]string{
	"read only":   {"read only", "writeable", "writable", "write ok"},
	"browseable":  {"browseable", "browsable"},
	"vfs objects": {"vfs objects", "vfs object"},
	"guest ok":    {"guest ok", "public"},
}

func aliasesOf(k string) []string {
	if a, ok := keyAliases[k]; ok {
		return a
	}
	return []string{k}
}

// setParams changes or removes parameters in a section text and keeps
// everything else. value "" with remove=true deletes the parameter.
func setParams(text string, set map[string]string, remove []string, prefixRemove []string) string {
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	drop := map[int]bool{}
	replaced := map[string]bool{}
	for _, p := range sectionParams(lines) {
		for want, val := range set {
			for _, a := range aliasesOf(want) {
				if p.key != a {
					continue
				}
				if replaced[want] {
					for i := p.start; i < p.end; i++ {
						drop[i] = true
					}
				} else {
					lines[p.start] = "   " + want + " = " + val
					for i := p.start + 1; i < p.end; i++ {
						drop[i] = true
					}
					replaced[want] = true
				}
			}
		}
		for _, r := range remove {
			for _, a := range aliasesOf(r) {
				if p.key == a {
					for i := p.start; i < p.end; i++ {
						drop[i] = true
					}
				}
			}
		}
		for _, pre := range prefixRemove {
			if strings.HasPrefix(p.key, pre) {
				if _, kept := set[p.key]; !kept {
					for i := p.start; i < p.end; i++ {
						drop[i] = true
					}
				}
			}
		}
	}
	var out []string
	for i, l := range lines {
		if !drop[i] {
			out = append(out, l)
		}
	}
	keys := make([]string, 0, len(set))
	for k := range set {
		if !replaced[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		out = append(out, "   "+k+" = "+set[k])
	}
	return strings.Join(out, "\n") + "\n"
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

// ShadowTemplate returns the shadow:* parameters of an existing share that
// uses shadow_copy2, rewritten for newName; or a btrbk default.
func ShadowTemplate(c Conf, newName string, lay Layout) map[string]string {
	for _, s := range c.Sections {
		vfs := s.Params["vfs objects"]
		if !strings.Contains(vfs, "shadow_copy2") {
			continue
		}
		t := map[string]string{}
		for k, v := range s.Params {
			if strings.HasPrefix(k, "shadow:") {
				t[k] = rename(v, s.Name, newName)
			}
		}
		if len(t) > 0 {
			return t
		}
	}
	return map[string]string{
		"shadow:snapdir":   lay.SnapDir,
		"shadow:basedir":   strings.TrimRight(lay.Volume, "/") + "/" + newName,
		"shadow:format":    newName + ".%Y%m%dT%H%M",
		"shadow:localtime": "yes",
		"shadow:sort":      "desc",
	}
}

// rename replaces the old share name where it is a path component or the
// btrbk name prefix ("share.%Y…").
func rename(v, old, new string) string {
	if strings.HasPrefix(v, old+".") {
		v = new + strings.TrimPrefix(v, old)
	}
	parts := strings.Split(v, "/")
	for i, p := range parts {
		if p == old {
			parts[i] = new
		}
	}
	return strings.Join(parts, "/")
}

// vfsList computes "vfs objects" for a share. Share-level vfs objects replace
// the global list, so the global modules (fruit, streams_xattr …) are kept.
func vfsList(current []string, recycle, shadow bool) []string {
	var out []string
	for _, m := range current {
		if m != "recycle" && m != "shadow_copy2" && m != "shadow_copy" {
			out = append(out, m)
		}
	}
	if shadow {
		out = append(out, "shadow_copy2")
	}
	if recycle {
		out = append(out, "recycle")
	}
	return out
}

// tmModules are the vfs modules a Time Machine target needs, in stacking
// order (catia first, fruit before streams_xattr).
var tmModules = []string{"catia", "fruit", "streams_xattr"}

// withTimeMachine puts the Time Machine modules in front of the other
// modules; modules already present are not lost or duplicated.
func withTimeMachine(vfs []string) []string {
	out := append([]string{}, tmModules...)
	for _, m := range vfs {
		if m != "catia" && m != "fruit" && m != "streams_xattr" {
			out = append(out, m)
		}
	}
	return out
}

// ApplySpec changes the managed parameters of a share section (comment,
// visibility, read only, valid users, recycle bin, previous versions) and
// leaves all other parameters alone.
func ApplySpec(text string, spec model.ShareSpec, own map[string]string, global map[string]string, shadowTpl map[string]string) string {
	set := map[string]string{
		"browseable": yesNo(spec.Browseable),
		"read only":  yesNo(spec.ReadOnly),
	}
	var remove, prefixRemove []string
	if spec.Comment != "" {
		set["comment"] = spec.Comment
	} else {
		remove = append(remove, "comment")
	}
	if len(spec.ValidUsers) > 0 {
		set["valid users"] = strings.Join(spec.ValidUsers, " ")
	} else {
		remove = append(remove, "valid users")
	}
	cur := list(own["vfs objects"])
	if _, ok := own["vfs objects"]; !ok {
		cur = list(global["vfs objects"])
	}
	vfs := vfsList(cur, spec.Recycle, spec.ShadowCopy)
	if spec.TimeMachine {
		vfs = withTimeMachine(vfs)
		set["fruit:time_machine"] = "yes"
		if spec.TimeMachineMaxSize != "" {
			set["fruit:time_machine_max_size"] = spec.TimeMachineMaxSize
		} else {
			remove = append(remove, "fruit:time_machine_max_size")
		}
	} else {
		// no-op while the share has none of them: existing sections stay as they are
		remove = append(remove, "fruit:time_machine", "fruit:time_machine_max_size")
	}
	if strings.Join(vfs, " ") == strings.Join(list(global["vfs objects"]), " ") {
		remove = append(remove, "vfs objects")
	} else if len(vfs) == 0 {
		set["vfs objects"] = ""
	} else {
		set["vfs objects"] = strings.Join(vfs, " ")
	}
	if spec.Recycle {
		if own["recycle:repository"] == "" {
			set["recycle:repository"] = "#recycle"
		}
		if own["recycle:keeptree"] == "" {
			set["recycle:keeptree"] = "yes"
		}
		if own["recycle:versions"] == "" {
			set["recycle:versions"] = "yes"
		}
	} else {
		prefixRemove = append(prefixRemove, "recycle:")
	}
	if spec.ShadowCopy {
		for k, v := range shadowTpl {
			if own[k] == "" {
				set[k] = v
			}
		}
	} else {
		prefixRemove = append(prefixRemove, "shadow:")
	}
	return setParams(text, set, remove, prefixRemove)
}

// NewSectionText creates the text for a new share.
func NewSectionText(spec model.ShareSpec, path string, global map[string]string, shadowTpl map[string]string) string {
	base := "# Angelegt von nasportal\n[" + spec.Name + "]\n   path = " + path + "\n"
	return ApplySpec(base, spec, map[string]string{"path": path}, global, shadowTpl)
}

// ---------------- ACL ----------------

var permBits = map[string]string{"rw": "rwX", "r": "r-X", "none": "---"}

// ValidACL checks entries (existence of names is checked by the caller).
func ValidACL(entries []model.ACLEntry) error {
	seen := map[string]bool{}
	for _, e := range entries {
		if e.Type != "user" && e.Type != "group" {
			return model.Errorf(model.KindInvalid, "ACL type must be user or group")
		}
		if !userRe.MatchString(e.Name) || strings.ContainsAny(e.Name, "@+&") {
			return model.Errorf(model.KindInvalid, "invalid name %q", e.Name)
		}
		if _, ok := permBits[e.Perm]; !ok {
			return model.Errorf(model.KindInvalid, "permission must be rw, r or none")
		}
		k := e.Type + ":" + e.Name
		if seen[k] {
			return model.Errorf(model.KindInvalid, "%s listed twice", k)
		}
		seen[k] = true
	}
	return nil
}

func prefix(t string) string {
	if t == "user" {
		return "u:"
	}
	return "g:"
}

// ACLSpec builds the setfacl -m argument ("u:anna:rwX,g:familie:r-X").
func ACLSpec(entries []model.ACLEntry, def bool) string {
	var parts []string
	for _, e := range entries {
		p := prefix(e.Type) + e.Name + ":" + permBits[e.Perm]
		if def {
			p = "d:" + p
		}
		parts = append(parts, p)
	}
	return strings.Join(parts, ",")
}

// ACLRemoveSpec builds the setfacl -x argument for principals no longer listed.
func ACLRemoveSpec(old, keep []model.ACLEntry, def bool) string {
	k := map[string]bool{}
	for _, e := range keep {
		k[e.Type+":"+e.Name] = true
	}
	var parts []string
	for _, e := range old {
		if !k[e.Type+":"+e.Name] {
			p := prefix(e.Type) + e.Name
			if def {
				p = "d:" + p
			}
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, ",")
}

// ParseGetfacl reads `getfacl -c -p` output: named user and group entries of
// the access ACL; reports whether a default ACL exists.
func ParseGetfacl(out string) ([]model.ACLEntry, bool) {
	var entries []model.ACLEntry
	def := false
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimSpace(l)
		if i := strings.IndexByte(l, '#'); i >= 0 {
			l = strings.TrimSpace(l[:i]) // "#effective:r-x"
		}
		if l == "" {
			continue
		}
		if strings.HasPrefix(l, "default:") {
			def = true
			continue
		}
		f := strings.Split(l, ":")
		if len(f) != 3 || f[1] == "" || (f[0] != "user" && f[0] != "group") {
			continue
		}
		perm := "none"
		switch {
		case strings.Contains(f[2], "w"):
			perm = "rw"
		case strings.Contains(f[2], "r"):
			perm = "r"
		}
		entries = append(entries, model.ACLEntry{Type: f[0], Name: f[1], Perm: perm})
	}
	return entries, def
}
