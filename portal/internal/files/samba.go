package files

import (
	"path/filepath"
	"strconv"
	"strings"

	"nasportal/internal/samba"
)

// WurzelnAus builds the share roots of a user from the Samba configuration.
// %U and %u (the user's name), %S (the share) and %H (home) are filled in like Samba
// does; shares with other variables, printers and unavailable shares are
// left out. A recycle repository outside the share is ignored.
func RootsOff(c samba.Conf, k Account) map[string]RootInfo {
	out := map[string]RootInfo{}
	for _, sec := range c.Sections {
		get := func(key string) (string, bool) {
			if v, ok := sec.Params[key]; ok {
				return v, true
			}
			v, ok := c.Global[key]
			return v, ok
		}
		str := func(key string) string { v, _ := get(key); return v }
		boolean := func(key string, def bool) bool {
			if v, ok := get(key); ok {
				return samba.Bool(v, def)
			}
			return def
		}
		name := sec.Name
		lower := strings.ToLower(name)
		if lower == "printers" || lower == "print$" || boolean("printable", false) || boolean("print ok", false) || !boolean("available", true) {
			continue
		}
		if CheckShare(name) != nil {
			continue
		}
		p := sec.Params["path"]
		if lower == "homes" && p == "" {
			p = k.Home
		}
		service := name // %S: the share's name; for [homes] the user's
		if lower == "homes" {
			service = k.Name
		}
		p = replace(p, k, service)
		if p == "" || strings.Contains(p, "%") || !filepath.IsAbs(p) {
			continue
		}
		info := RootInfo{Path: filepath.Clean(p), Comment: str("comment")}
		for _, o := range strings.Fields(strings.ReplaceAll(str("vfs objects"), ",", " ")) {
			if o != "recycle" {
				continue
			}
			repo := replace(str("recycle:repository"), k, service)
			if repo == "" {
				repo = ".recycle"
			}
			if r, err := CleanRel(repo); err == nil && r != "" && !strings.Contains(r, "%") {
				info.RecycleBin = r
				info.RecycleBinTree = boolean("recycle:keeptree", false)
				if m, err := strconv.ParseUint(strings.TrimSpace(str("recycle:directory_mode")), 8, 32); err == nil {
					info.RecycleBinMode = uint32(m) & 0o7777
				}
			}
		}
		for _, v := range strings.Split(str("veto files"), "/") {
			if v = strings.TrimSpace(v); v != "" && !strings.Contains(v, "%") {
				info.Veto = append(info.Veto, v)
			}
		}
		out[name] = info
	}
	return out
}

func replace(s string, k Account, service string) string {
	if !strings.Contains(s, "%") {
		return s
	}
	return strings.NewReplacer("%U", k.Name, "%u", k.Name, "%S", service, "%H", k.Home).Replace(s)
}
