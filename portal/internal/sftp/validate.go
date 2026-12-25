package sftp

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"nasportal/internal/hosting"
	"nasportal/internal/model"
)

// NameRe is the account name: lowercase, 2 to 31 characters. The account must exist as a Linux account.
var nameRe = regexp.MustCompile(`^[a-z][a-z0-9_-]{1,30}$`)

// ValidName checks the name of an account.
func ValidName(n string) error {
	if !nameRe.MatchString(n) {
		return model.Errorf(model.KindInvalid, "account name: 2 to 31 characters, a-z, 0-9, _ and -, starting with a letter")
	}
	return nil
}

// refusedGroups: an account in one of these groups never gets SFTP access (a leaked key would reach a
// privileged account): admin, container/VM, private-data, program-writing groups and the portal's own group.
var refusedGroups = map[string]bool{"administrators": true, "sudo": true, "docker": true, "libvirt": true, "root": true,
	"shadow": true, "disk": true, "adm": true, "wheel": true, "lxd": true,
	"nasportal": true, "kvm": true, "libvirt-qemu": true, "libvirt-admin": true, "incus": true, "incus-admin": true,
	"systemd-journal": true, "ssl-cert": true, "staff": true}

// RefusedGroups returns the groups that exclude an account (documentation, UI).
func RefusedGroups() []string {
	out := make([]string, 0, len(refusedGroups))
	for g := range refusedGroups {
		out = append(out, g)
	}
	sort.Strings(out)
	return out
}

// deniedTop are folders of the data volume that are never offered. Every folder that starts with _ . @ or # is denied as well.
var deniedTop = map[string]bool{"_vm": true, "_docker-data": true, "_apps": true, "docker": true, ".ananas": true,
	"lost+found": true}

// componentRe is one folder name: letters, digits and . _ + - (no spaces, no colon: the names go into a unit file).
var componentRe = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N}._+-]*$`)

// mountNameRe is the folder name the client sees.
var mountNameRe = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N}._+-]{0,39}$`)

func validComponent(c string) bool {
	return c != "" && len(c) <= 100 && utf8.ValidString(c) && c != "." && c != ".." && componentRe.MatchString(c)
}

func fnd(code string, kv ...any) Finding {
	f := Finding{Code: code}
	for i := 0; i+1 < len(kv); i += 2 {
		if f.Args == nil {
			f.Args = map[string]any{}
		}
		f.Args[fmt.Sprint(kv[i])] = kv[i+1]
	}
	return f
}

// ---------------------------------------------------------------- files below the root

func (s *Service) root() string {
	if s.Root == "" {
		return "/"
	}
	return s.Root
}

// p maps a path of the device to the file system below Root.
func (s *Service) p(rel string) string { return filepath.Join(s.root(), rel) }

// real resolves all links of a path of the device and returns the result as a path of the device.
func (s *Service) real(path string) (string, error) {
	rr, err := filepath.EvalSymlinks(s.root())
	if err != nil {
		return "", err
	}
	r, err := filepath.EvalSymlinks(s.p(path))
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(rr, r)
	if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
		return "", fmt.Errorf("%s leads out of the system", path)
	}
	return "/" + filepath.ToSlash(rel), nil
}

func within(base, p string) bool {
	return p == base || strings.HasPrefix(p, strings.TrimSuffix(base, "/")+"/")
}

// ---------------------------------------------------------------- folders

// sourceCheck judges a resolved folder (a path of the device without links) for one account.
func (s *Service) sourceCheck(acct, realPath, realVol string) *Finding {
	if !within(realVol, realPath) {
		f := fnd("outside_volume", "volume", s.volume())
		return &f
	}
	rel := strings.TrimPrefix(strings.TrimPrefix(realPath, realVol), "/")
	if rel == "" {
		f := fnd("whole_volume")
		return &f
	}
	comps := strings.Split(rel, "/")
	top := comps[0]
	if deniedTop[top] || strings.HasPrefix(top, "_") || strings.HasPrefix(top, ".") || strings.HasPrefix(top, "@") || strings.HasPrefix(top, "#") {
		f := fnd("system_folder", "folder", top)
		return &f
	}
	if top == "homes" {
		if len(comps) < 2 || comps[1] != acct {
			f := fnd("other_home")
			return &f
		}
	}
	for _, c := range comps {
		if !validComponent(c) {
			f := fnd("path_chars", "folder", c)
			return &f
		}
	}
	return nil
}

// resolved is one grant after checking.
type resolved struct {
	Grant  Grant
	Name   string
	Source string // path of the device, links resolved
	Probs  []Finding
}

// resolveGrant checks one grant of an account. shares maps the Samba share names to their definitions.
func (s *Service) resolveGrant(acct string, g Grant, shares map[string]ShareDef) resolved {
	out := resolved{Grant: g}
	fail := func(f Finding) resolved { out.Probs = append(out.Probs, f); return out }
	g.Share = strings.TrimSpace(g.Share)
	if g.Share == "" {
		return fail(fnd("share_missing"))
	}
	out.Grant.Share = g.Share
	sub := ""
	if g.Path != "" {
		if strings.ContainsAny(g.Path, "\x00\\") || strings.HasPrefix(g.Path, "/") {
			return fail(fnd("path_invalid"))
		}
		sub = filepath.ToSlash(filepath.Clean(g.Path))
		if sub == "." {
			sub = ""
		}
		for _, c := range strings.Split(sub, "/") {
			if sub != "" && !validComponent(c) {
				return fail(fnd("path_chars", "folder", c))
			}
		}
	}
	out.Grant.Path = sub
	var base string
	if g.Share == "homes" {
		base = filepath.Join(s.volume(), "homes", acct)
	} else {
		sh, ok := shares[g.Share]
		if !ok {
			return fail(fnd("share_unknown", "share", g.Share))
		}
		if sh.Path == "" || strings.Contains(sh.Path, "%") {
			return fail(fnd("share_no_path", "share", g.Share))
		}
		base = filepath.Clean(sh.Path)
	}
	vol, err := s.real(s.volume())
	if err != nil {
		return fail(fnd("volume_missing", "volume", s.volume()))
	}
	rb, err := s.real(base)
	if err != nil {
		return fail(fnd("folder_missing", "folder", base))
	}
	if f := s.sourceCheck(acct, rb, vol); f != nil {
		return fail(*f)
	}
	src := rb
	if sub != "" {
		rs, err := s.real(filepath.Join(rb, sub))
		if err != nil {
			if _, lerr := os.Lstat(s.p(filepath.Join(rb, sub))); lerr == nil {
				return fail(fnd("link_escapes", "folder", sub))
			}
			return fail(fnd("folder_missing", "folder", filepath.Join(g.Share, sub)))
		}
		if !within(rb, rs) {
			// a link inside the share that leads to another place: the bind mount would show that place
			return fail(fnd("link_escapes", "folder", sub))
		}
		if f := s.sourceCheck(acct, rs, vol); f != nil {
			return fail(*f)
		}
		src = rs
	}
	if st, err := os.Stat(s.p(src)); err != nil || !st.IsDir() {
		return fail(fnd("not_a_folder", "folder", src))
	}
	out.Source = src
	// the name the client sees
	name := strings.TrimSpace(g.Name)
	if name == "" {
		name = deriveName(g.Share, sub)
	}
	if !mountNameRe.MatchString(name) {
		out.Probs = append(out.Probs, fnd("mount_name_invalid", "name", name))
	}
	out.Name = name
	return out
}

// deriveName makes the folder name of a grant: the last part of the path, else the share name.
func deriveName(share, sub string) string {
	n := share
	if sub != "" {
		n = filepath.Base(sub)
	}
	n = strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("._+-", r) {
			return r
		}
		return '_'
	}, n)
	if n == "" || !unicode.IsLetter([]rune(n)[0]) && !unicode.IsDigit([]rune(n)[0]) {
		n = "f" + n
	}
	if utf8.RuneCountInString(n) > 40 {
		n = string([]rune(n)[:40])
	}
	return n
}

// ---------------------------------------------------------------- account

// checkUser judges the Linux account behind an account; the returned state is "" when it is usable.
func checkUser(name string, users map[string]UserDef) (string, *Finding) {
	u, ok := users[name]
	if !ok {
		f := fnd("user_unknown", "user", name)
		return "user_missing", &f
	}
	if u.UID < 1000 || u.UID >= 60000 {
		f := fnd("user_system", "user", name)
		return "user_refused", &f
	}
	for _, g := range u.Groups {
		if refusedGroups[g] {
			f := fnd("user_privileged", "user", name, "group", g)
			return "user_refused", &f
		}
	}
	return "", nil
}

// parseKeys validates public key lines with the rules of the website SFTP (ed25519, RSA from 3072 bits, no options).
func parseKeys(lines []string) ([]Key, error) {
	ks, err := hosting.ParseSFTPKeys(lines)
	if err != nil {
		return nil, err
	}
	out := make([]Key, 0, len(ks))
	for _, k := range ks {
		out = append(out, Key{Line: k.Line, Type: k.Type, Bits: k.Bits, Fingerprint: k.Fingerprint, Comment: k.Comment})
	}
	return out, nil
}

// expiryOf parses the last day of an account.
func expiryOf(v string) (time.Time, error) {
	t, err := time.ParseInLocation("2006-01-02", v, time.Local)
	if err != nil {
		return time.Time{}, model.Errorf(model.KindInvalid, "the expiry date must look like 2027-03-31")
	}
	return t, nil
}

// expired: the last day is over (the day itself still counts).
func (s *Service) expired(a Account) bool {
	if a.Expires == "" {
		return false
	}
	t, err := expiryOf(a.Expires)
	return err == nil && !s.now().Before(t.AddDate(0, 0, 1))
}

func cleanComment(c string) string {
	c = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(c))
	if utf8.RuneCountInString(c) > commentMax {
		c = string([]rune(c)[:commentMax])
	}
	return c
}
