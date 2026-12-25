package sftp

import (
	"encoding/json"
	"os"
	"path/filepath"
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

func (s *Service) stateDir() string         { return filepath.Join(s.StateDir, "sftp") }
func (s *Service) statePath() string        { return filepath.Join(s.stateDir(), "accounts.json") }
func (s *Service) snapshotPath() string     { return filepath.Join(s.stateDir(), "last.json") }
func (s *Service) hasStateDir() bool        { return s.StateDir != "" }
func (s *Service) chrootOf(a string) string { return filepath.Join("/"+chrootBase, a) }

// loadState reads the accounts; a missing file is an empty state.
func (s *Service) loadState() State {
	st := State{Version: 1, Accounts: []Account{}}
	if !s.hasStateDir() {
		return st
	}
	b, err := os.ReadFile(s.statePath())
	if err != nil || json.Unmarshal(b, &st) != nil {
		return State{Version: 1, Accounts: []Account{}}
	}
	if st.Accounts == nil {
		st.Accounts = []Account{}
	}
	sort.Slice(st.Accounts, func(i, j int) bool { return st.Accounts[i].Name < st.Accounts[j].Name })
	return st
}

func marshalState(st State) []byte {
	st.Version = 1
	if st.Accounts == nil {
		st.Accounts = []Account{}
	}
	sort.Slice(st.Accounts, func(i, j int) bool { return st.Accounts[i].Name < st.Accounts[j].Name })
	b, _ := json.MarshalIndent(st, "", " ")
	return append(b, '\n')
}

// Snapshot is the state before the last change.
type Snapshot struct {
	Time  int64  `json:"time"`
	User  string `json:"user"`
	Title string `json:"title"`
	// Files holds the content of every file the change touched (paths of the device; nil = did not exist).
	Files map[string]*string `json:"files,omitempty"`
	// WasActive: the second sshd was running before the change.
	WasActive bool `json:"was_active"`
}

func (s *Service) loadSnapshot() (Snapshot, bool) {
	var sn Snapshot
	if !s.hasStateDir() {
		return sn, false
	}
	b, err := os.ReadFile(s.snapshotPath())
	if err != nil || json.Unmarshal(b, &sn) != nil || sn.Title == "" {
		return Snapshot{}, false
	}
	return sn, true
}

func (s *Service) saveSnapshot(sn Snapshot) error {
	if !s.hasStateDir() {
		return nil
	}
	b, _ := json.MarshalIndent(sn, "", " ")
	return writeAtomic(s.snapshotPath(), append(b, '\n'), 0o600)
}

// readOld returns the content of a file of the device, nil when it does not exist.
func (s *Service) readOld(path string) *string {
	b, err := os.ReadFile(s.p(path))
	if err != nil {
		return nil
	}
	c := string(b)
	return &c
}

// keyFiles lists the key files that exist now (names of the device).
func (s *Service) keyFiles() []string {
	es, err := os.ReadDir(s.p("/" + keysDir))
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range es {
		if !e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			out = append(out, "/"+keysDir+"/"+e.Name())
		}
	}
	sort.Strings(out)
	return out
}

// putFile writes a file of the device; nil content removes it.
func (s *Service) putFile(path string, content *string, perm os.FileMode) error {
	if content == nil {
		if err := os.Remove(s.p(path)); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	return writeAtomic(s.p(path), []byte(*content), perm)
}
