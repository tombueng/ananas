package cloudsync

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// confSection is one [name] block of rclone.conf. Raw keeps the original lines of a section that was not changed,
// so hand-made entries and comments survive.
type confSection struct {
	Name  string
	Keys  []kv
	Raw   []string
	Dirty bool
}

type kv struct{ K, V string }

// confFile is rclone.conf.
type confFile struct {
	Head     []string // lines before the first section
	Sections []*confSection
}

func (c *confFile) find(name string) *confSection {
	for _, s := range c.Sections {
		if s.Name == name {
			return s
		}
	}
	return nil
}

func (s *confSection) get(k string) (string, bool) {
	for _, e := range s.Keys {
		if e.K == k {
			return e.V, true
		}
	}
	return "", false
}

// parseConf reads rclone.conf (INI: [name], key = value, # and ; comments).
func parseConf(data string) *confFile {
	c := &confFile{}
	var cur *confSection
	for _, line := range strings.Split(strings.ReplaceAll(data, "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") && len(t) > 2 {
			cur = &confSection{Name: t[1 : len(t)-1], Raw: []string{line}}
			c.Sections = append(c.Sections, cur)
			continue
		}
		if cur == nil {
			c.Head = append(c.Head, line)
			continue
		}
		cur.Raw = append(cur.Raw, line)
		if t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, ";") {
			continue
		}
		if k, v, ok := strings.Cut(t, "="); ok {
			cur.Keys = append(cur.Keys, kv{strings.TrimSpace(k), strings.TrimSpace(v)})
		}
	}
	// the file ends with a newline: the last empty line is no content
	if len(c.Head) > 0 && c.Head[len(c.Head)-1] == "" && len(c.Sections) == 0 {
		c.Head = c.Head[:len(c.Head)-1]
	}
	for _, s := range c.Sections {
		for len(s.Raw) > 1 && strings.TrimSpace(s.Raw[len(s.Raw)-1]) == "" {
			s.Raw = s.Raw[:len(s.Raw)-1]
		}
	}
	return c
}

// render writes the file. Changed sections are written in a fixed order: type first, then the keys in the order
// they were given.
func (c *confFile) render() string {
	var b strings.Builder
	for _, l := range c.Head {
		b.WriteString(l + "\n")
	}
	for i, s := range c.Sections {
		if i > 0 {
			b.WriteString("\n")
		}
		if !s.Dirty && len(s.Raw) > 0 {
			for _, l := range s.Raw {
				b.WriteString(l + "\n")
			}
			continue
		}
		b.WriteString("[" + s.Name + "]\n")
		for _, e := range s.Keys {
			b.WriteString(e.K + " = " + e.V + "\n")
		}
	}
	return b.String()
}

func (s *confSection) set(k, v string) {
	s.Dirty = true
	for i := range s.Keys {
		if s.Keys[i].K == k {
			s.Keys[i].V = v
			return
		}
	}
	s.Keys = append(s.Keys, kv{k, v})
}

func (s *confSection) del(k string) {
	for i := range s.Keys {
		if s.Keys[i].K == k {
			s.Keys = append(s.Keys[:i], s.Keys[i+1:]...)
			s.Dirty = true
			return
		}
	}
}

func (c *confFile) remove(name string) {
	for i, s := range c.Sections {
		if s.Name == name {
			c.Sections = append(c.Sections[:i], c.Sections[i+1:]...)
			return
		}
	}
}

func (c *confFile) names() []string {
	var out []string
	for _, s := range c.Sections {
		out = append(out, s.Name)
	}
	sort.Strings(out)
	return out
}

// ---------------------------------------------------------------- file access

func (s *Service) root() string {
	if s.Root == "" {
		return "/"
	}
	return s.Root
}

// p maps a path of the device to the file system below Root.
func (s *Service) p(rel string) string { return filepath.Join(s.root(), rel) }

func (s *Service) loadConf() *confFile {
	b, err := os.ReadFile(s.p(ConfPath))
	if err != nil {
		return &confFile{}
	}
	return parseConf(string(b))
}

func (s *Service) saveConf(c *confFile) error {
	if err := os.MkdirAll(filepath.Dir(s.p(ConfPath)), 0o755); err != nil {
		return err
	}
	return writeAtomic(s.p(ConfPath), []byte(c.render()), 0o600)
}

// writeAtomic writes a file next to its target and renames it over.
func writeAtomic(path string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".ananas-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			os.Remove(name)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, path); err != nil {
		return err
	}
	ok = true
	return nil
}
