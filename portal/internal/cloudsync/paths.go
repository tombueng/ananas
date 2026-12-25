package cloudsync

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

// deniedTop are folders of the data volume that are never synchronised. Every folder that starts with _ . @ or # is
// denied as well (same rule as the SFTP access).
var deniedTop = map[string]bool{"_vm": true, "_docker-data": true, "_apps": true, "docker": true, ".ananas": true,
	"lost+found": true}

// componentRe is one folder name on the NAS: letters, digits, space and . _ + - ( ). No colon (rclone would read
// "name:" as a connection), no backslash, no quote.
var componentRe = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N} ._+()-]*$`)

func validComponent(c string) bool {
	return c != "" && len(c) <= 100 && utf8.ValidString(c) && c != "." && c != ".." && c == strings.TrimSpace(c) &&
		!strings.HasSuffix(c, ".") && componentRe.MatchString(c)
}

func within(base, p string) bool {
	return p == base || strings.HasPrefix(p, strings.TrimSuffix(base, "/")+"/")
}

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

// folderCheck judges a resolved folder (a path of the device without links).
func (s *Service) folderCheck(realPath, realVol string) *Finding {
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
		f := fnd("system_folder", "folder", top)
		return &f
	}
	for _, c := range comps {
		if !validComponent(c) {
			f := fnd("path_chars", "folder", c)
			return &f
		}
	}
	return nil
}

// ResolveFolder turns share + sub path into a folder of the device with all links resolved. A link that leads out of
// the share is refused. The folder must exist.
func (s *Service) resolveFolder(share, sub string, shares map[string]ShareDef) (string, *Finding) {
	share = strings.TrimSpace(share)
	if share == "" {
		f := fnd("share_missing")
		return "", &f
	}
	sh, ok := shares[share]
	if !ok {
		f := fnd("share_unknown", "share", share)
		return "", &f
	}
	if sh.Path == "" || strings.Contains(sh.Path, "%") {
		f := fnd("share_no_path", "share", share)
		return "", &f
	}
	if sub != "" {
		if strings.ContainsAny(sub, "\x00\\\r\n") || strings.HasPrefix(sub, "/") {
			f := fnd("path_invalid")
			return "", &f
		}
		sub = filepath.ToSlash(filepath.Clean(sub))
		if sub == "." {
			sub = ""
		}
		for _, c := range strings.Split(sub, "/") {
			if sub != "" && !validComponent(c) {
				f := fnd("path_chars", "folder", c)
				return "", &f
			}
		}
	}
	vol, err := s.real(s.volume())
	if err != nil {
		f := fnd("volume_missing", "volume", s.volume())
		return "", &f
	}
	rb, err := s.real(filepath.Clean(sh.Path))
	if err != nil {
		f := fnd("folder_missing", "folder", sh.Path)
		return "", &f
	}
	if f := s.folderCheck(rb, vol); f != nil {
		return "", f
	}
	src := rb
	if sub != "" {
		rs, err := s.real(filepath.Join(rb, sub))
		if err != nil {
			if _, lerr := os.Lstat(s.p(filepath.Join(rb, sub))); lerr == nil {
				f := fnd("link_escapes", "folder", sub)
				return "", &f
			}
			f := fnd("folder_missing", "folder", filepath.Join(share, sub))
			return "", &f
		}
		if !within(rb, rs) {
			f := fnd("link_escapes", "folder", sub)
			return "", &f
		}
		if f := s.folderCheck(rs, vol); f != nil {
			return "", f
		}
		src = rs
	}
	if st, err := os.Stat(s.p(src)); err != nil || !st.IsDir() {
		f := fnd("not_a_folder", "folder", src)
		return "", &f
	}
	return src, nil
}

// checkLocal re-checks a stored folder right before a run: still the same real folder, still allowed.
func (s *Service) checkLocal(local string) *Finding {
	vol, err := s.real(s.volume())
	if err != nil {
		f := fnd("volume_missing", "volume", s.volume())
		return &f
	}
	r, err := s.real(local)
	if err != nil {
		f := fnd("folder_missing", "folder", local)
		return &f
	}
	if r != local {
		f := fnd("link_escapes", "folder", local)
		return &f
	}
	if f := s.folderCheck(r, vol); f != nil {
		return f
	}
	if st, err := os.Stat(s.p(r)); err != nil || !st.IsDir() {
		f := fnd("not_a_folder", "folder", local)
		return &f
	}
	return nil
}

// ---------------------------------------------------------------- cloud paths and other job fields

var (
	remoteCompRe = regexp.MustCompile(`^[\p{L}\p{N}_@(.][\p{L}\p{N} ._+@=,()#~-]{0,199}$`)
	patternRe    = regexp.MustCompile(`^[A-Za-z0-9 ._*?/\[\]{}+,!@=()#~-]{1,200}$`)
	maxSizeRe    = regexp.MustCompile(`^[0-9]{1,6}([KkMmGgTt](iB|B)?|[Bb])?$`)
	minAgeRe     = regexp.MustCompile(`^[0-9]{1,5}(ms|s|m|h|d|w|M|y)?$`)
	timeRe       = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
	bwRate       = `(?:off|[0-9]{1,6}(?:\.[0-9]{1,3})?[bBkKMGTP]?)`
	bwlimitRe    = regexp.MustCompile(`^(?:` + bwRate + `(?::` + bwRate + `)?|(?:(?:[01][0-9]|2[0-3]):[0-5][0-9],` + bwRate + `(?::` + bwRate + `)?)(?: (?:[01][0-9]|2[0-3]):[0-5][0-9],` + bwRate + `(?::` + bwRate + `)?){0,7})$`)
)

// cleanRemotePath validates and normalises a folder in the cloud: no "..", no colon, no backslash, no control
// characters. A leading slash is kept (SFTP), a trailing one removed.
func cleanRemotePath(p string) (string, bool) {
	p = strings.TrimSpace(p)
	if p == "" {
		return "", true
	}
	if len(p) > 500 || !utf8.ValidString(p) {
		return "", false
	}
	lead := ""
	if strings.HasPrefix(p, "/") {
		lead = "/"
	}
	body := strings.Trim(p, "/")
	if body == "" {
		return lead, true
	}
	var out []string
	for _, c := range strings.Split(body, "/") {
		if c == "" || c == "." || c == ".." || c != strings.TrimSpace(c) || !remoteCompRe.MatchString(c) {
			return "", false
		}
		out = append(out, c)
	}
	return lead + strings.Join(out, "/"), true
}

// validPattern: filter patterns use only safe characters; no "..", no leading "-" or "+ " tricks (the rule type is
// added by the portal, never typed).
func validPattern(p string) bool {
	return patternRe.MatchString(p) && !strings.Contains(p, "..") && p == strings.TrimSpace(p)
}

// cleanPatterns validates a list of filter patterns.
func cleanPatterns(in []string) ([]string, bool) {
	var out []string
	seen := map[string]bool{}
	for _, p := range in {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if !validPattern(p) {
			return nil, false
		}
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	if len(out) > MaxPatterns {
		return nil, false
	}
	return out, true
}
