package tenant

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"

	"nasportal/internal/model"
)

// Store keeps the state in tenants.json (written atomically, mode 0640). With
// an empty Path it lives in memory only (mock, tests).
type Store struct {
	Path string
	// Perm is the file mode; 0 = 0640.
	Perm os.FileMode

	mu  sync.Mutex
	mem State
}

// StateVersion is the file format.
const StateVersion = 1

// Load reads the state; a missing file is an empty state.
func (s *Store) Load() (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadLocked()
}

func (s *Store) loadLocked() (State, error) {
	if s.Path == "" {
		return clone(s.mem), nil
	}
	b, err := os.ReadFile(s.Path)
	if errors.Is(err, os.ErrNotExist) {
		return State{Version: StateVersion, Tenants: []Tenant{}, Members: []Membership{}}, nil
	}
	if err != nil {
		return State{}, model.Errorf(model.KindUnavailable, "cannot read %s: %v", s.Path, err)
	}
	var st State
	if err := json.Unmarshal(b, &st); err != nil || st.Version != StateVersion {
		// never overwrite what we cannot read
		return State{}, model.Errorf(model.KindUnavailable, "%s is unreadable or from another version", s.Path)
	}
	if st.Tenants == nil {
		st.Tenants = []Tenant{}
	}
	if st.Members == nil {
		st.Members = []Membership{}
	}
	return st, nil
}

// Update runs fn on the current state under a lock and saves the result when fn
// returns nil.
func (s *Store) Update(fn func(*State) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.loadLocked()
	if err != nil {
		return err
	}
	if err := fn(&st); err != nil {
		return err
	}
	st.Version = StateVersion
	if s.Path == "" {
		s.mem = clone(st)
		return nil
	}
	return writeAtomic(s.Path, st, s.Perm)
}

func clone(st State) State {
	out := State{Version: StateVersion, Tenants: append([]Tenant{}, st.Tenants...), Members: make([]Membership, 0, len(st.Members))}
	for _, m := range st.Members {
		m.Permissions = append([]Permission{}, m.Permissions...)
		out.Members = append(out.Members, m)
	}
	return out
}

func writeAtomic(path string, st State, perm os.FileMode) error {
	if perm == 0 {
		perm = 0o640
	}
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tenants-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(b, '\n')); err != nil {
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
	return os.Rename(tmp.Name(), path)
}
