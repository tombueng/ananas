package memory

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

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

// putFile writes content to a file below the root; empty content removes the file.
func (s *Service) putFile(rel, content string) error {
	if content == "" {
		if err := os.Remove(s.p(rel)); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	perm := os.FileMode(0o644)
	if st, err := os.Stat(s.p(rel)); err == nil {
		perm = st.Mode().Perm()
	}
	return writeAtomic(s.p(rel), []byte(content), perm)
}

// backupOnce keeps the first version of a file as <name>.vor-ananas.
func (s *Service) backupOnce(rel, backupRel string) {
	if s.exists(backupRel) {
		return
	}
	if b, err := os.ReadFile(s.p(rel)); err == nil {
		_ = writeAtomic(s.p(backupRel), b, 0o644)
	}
}

func (s *Service) stateDir() string { return filepath.Join(s.StateDir, "memory") }

// ---------------------------------------------------------------- originals

// loadOriginals returns the values the portal replaced the first time ("vm.swappiness" -> "60",
// "sched:sda" -> "mq-deadline"). Reset returns to them.
func (s *Service) loadOriginals() map[string]string {
	out := map[string]string{}
	if s.StateDir == "" {
		return out
	}
	if b, err := os.ReadFile(filepath.Join(s.stateDir(), "originals.json")); err == nil {
		_ = json.Unmarshal(b, &out)
	}
	return out
}

func (s *Service) saveOriginals(m map[string]string) error {
	if s.StateDir == "" {
		return nil
	}
	b, _ := json.MarshalIndent(m, "", " ")
	return writeAtomic(filepath.Join(s.stateDir(), "originals.json"), append(b, '\n'), 0o600)
}

// ---------------------------------------------------------------- snapshot

// Snapshot is the state before the last change.
type Snapshot struct {
	Time  int64  `json:"time"`
	User  string `json:"user"`
	Title string `json:"title"`
	// Files holds the content of every file the change touched (nil = did not exist).
	Files  map[string]*string `json:"files,omitempty"`
	Sysctl map[string]int64   `json:"sysctl,omitempty"`
	Sched  map[string]string  `json:"sched,omitempty"`
	// Zram: state before; Swap: size of the swap file before (0 = none).
	Zram *ZramSnap `json:"zram,omitempty"`
	Swap *SwapSnap `json:"swap,omitempty"`
	// Originals: the keys of the originals file this change added (removed again by the undo).
	Originals []string `json:"originals,omitempty"`
}

// ZramSnap is the zram state before a change.
type ZramSnap struct {
	Active bool `json:"active"`
}

// SwapSnap is the swap file before a change.
type SwapSnap struct {
	SizeMiB int `json:"size_mib"`
}

func (s *Service) snapshotPath() string { return filepath.Join(s.stateDir(), "last.json") }

func (s *Service) loadSnapshot() (Snapshot, bool) {
	var sn Snapshot
	if s.StateDir == "" {
		return sn, false
	}
	b, err := os.ReadFile(s.snapshotPath())
	if err != nil || json.Unmarshal(b, &sn) != nil || sn.Title == "" {
		return Snapshot{}, false
	}
	return sn, true
}

func (s *Service) saveSnapshot(sn Snapshot) error {
	if s.StateDir == "" {
		return nil
	}
	b, _ := json.MarshalIndent(sn, "", " ")
	return writeAtomic(s.snapshotPath(), append(b, '\n'), 0o600)
}

// capture stores the content of a file in the snapshot.
func (s *Service) capture(sn *Snapshot, rel string) {
	if sn.Files == nil {
		sn.Files = map[string]*string{}
	}
	if _, done := sn.Files[rel]; done {
		return
	}
	if b, err := os.ReadFile(s.p(rel)); err == nil {
		c := string(b)
		sn.Files[rel] = &c
	} else {
		sn.Files[rel] = nil
	}
}

// ---------------------------------------------------------------- fstab

func fstabLines(content string) []string {
	return strings.Split(strings.TrimRight(content, "\n"), "\n")
}

// fstabEntry: is this line the swap entry of path (marked or not)?
func fstabEntry(line, path string) bool {
	f := strings.Fields(line)
	return len(f) >= 3 && !strings.HasPrefix(f[0], "#") && f[0] == path && f[2] == "swap"
}

func fstabHas(content, path string) bool {
	for _, l := range fstabLines(content) {
		if fstabEntry(l, path) {
			return true
		}
	}
	return false
}

// fstabSet replaces (or adds) the swap line of path with our marked line; only that line changes.
func fstabSet(content, path string) string {
	line := fmt.Sprintf("%s none swap sw,pri=%d 0 0 %s", path, swapPriority, fstabMarker)
	var out []string
	done := false
	if strings.TrimSpace(content) != "" {
		for _, l := range fstabLines(content) {
			if fstabEntry(l, path) {
				if !done {
					out = append(out, line)
					done = true
				}
				continue
			}
			out = append(out, l)
		}
	}
	if !done {
		out = append(out, line)
	}
	return strings.Join(out, "\n") + "\n"
}

// fstabDrop removes the swap line of path.
func fstabDrop(content, path string) string {
	var out []string
	for _, l := range fstabLines(content) {
		if !fstabEntry(l, path) {
			out = append(out, l)
		}
	}
	if len(out) == 0 {
		return ""
	}
	return strings.Join(out, "\n") + "\n"
}

// ---------------------------------------------------------------- udev rules

var ruleRe = regexp.MustCompile(`KERNEL=="([a-z0-9]+)".*ATTR\{queue/scheduler\}="([a-z0-9_-]+)"`)

func parseRulesText(content string) map[string]string {
	out := map[string]string{}
	for _, l := range strings.Split(content, "\n") {
		if m := ruleRe.FindStringSubmatch(l); m != nil && !strings.HasPrefix(strings.TrimSpace(l), "#") {
			out[m[1]] = m[2]
		}
	}
	return out
}

func (s *Service) parseRules() map[string]string {
	c, _ := s.read(udevRules)
	return parseRulesText(c)
}

const rulesHeader = "# Written by the nasportal page Settings > Memory (I/O scheduler per disk).\n"

func renderRules(m map[string]string) string {
	if len(m) == 0 {
		return ""
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString(rulesHeader)
	for _, k := range keys {
		fmt.Fprintf(&b, "ACTION==\"add|change\", SUBSYSTEM==\"block\", KERNEL==\"%s\", ATTR{queue/scheduler}=\"%s\"\n", k, m[k])
	}
	return b.String()
}
