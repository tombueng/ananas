package hosting

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"nasportal/internal/model"
)

// StateVersion is the format of sites.json.
const StateVersion = 1

// State is the content of sites.json.
type State struct {
	Version int    `json:"version"`
	Sites   []Site `json:"sites"`
}

// Find returns a copy of the site with this ID.
func (st State) Find(id string) (Site, bool) {
	for _, s := range st.Sites {
		if s.ID == id {
			return s, true
		}
	}
	return Site{}, false
}

func (st *State) put(s Site) {
	for i := range st.Sites {
		if st.Sites[i].ID == s.ID {
			st.Sites[i] = s
			return
		}
	}
	st.Sites = append(st.Sites, s)
	sort.Slice(st.Sites, func(i, j int) bool { return st.Sites[i].ID < st.Sites[j].ID })
}

func (st *State) remove(id string) {
	out := st.Sites[:0]
	for _, s := range st.Sites {
		if s.ID != id {
			out = append(out, s)
		}
	}
	st.Sites = out
}

// Store keeps the sites in sites.json (written atomically, mode 0640). With an
// empty Path it lives in memory only (mock, tests). A file that cannot be read
// is never overwritten.
type Store struct {
	Path string
	mu   sync.Mutex
	mem  State
}

// Load reads the state; a missing file is an empty state.
func (s *Store) Load() (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadLocked()
}

func cloneSite(x Site) Site {
	x.Domains = append([]string{}, x.Domains...)
	env := map[string]string{}
	for k, v := range x.Env {
		env[k] = v
	}
	x.Env = env
	x.Cron = append([]CronJob{}, x.Cron...)
	x.Databases = append([]Database{}, x.Databases...)
	x.SFTP = cloneAccounts(x.SFTP)
	if x.Update.Images != nil {
		im := map[string]string{}
		for k, v := range x.Update.Images {
			im[k] = v
		}
		x.Update.Images = im
	}
	return x
}

func cloneState(st State) State {
	out := State{Version: StateVersion, Sites: make([]Site, 0, len(st.Sites))}
	for _, x := range st.Sites {
		out.Sites = append(out.Sites, cloneSite(x))
	}
	return out
}

func (s *Store) loadLocked() (State, error) {
	if s.Path == "" {
		return cloneState(s.mem), nil
	}
	b, err := os.ReadFile(s.Path)
	if errors.Is(err, os.ErrNotExist) {
		return State{Version: StateVersion, Sites: []Site{}}, nil
	}
	if err != nil {
		return State{}, model.Errorf(model.KindUnavailable, "cannot read %s: %v", s.Path, err)
	}
	var st State
	if err := json.Unmarshal(b, &st); err != nil || st.Version != StateVersion {
		return State{}, model.Errorf(model.KindUnavailable, "%s is unreadable or from another version", s.Path)
	}
	if st.Sites == nil {
		st.Sites = []Site{}
	}
	for i := range st.Sites {
		st.Sites[i] = cloneSite(st.Sites[i])
	}
	return st, nil
}

// Update runs fn on the state under a lock and saves the result when fn returns nil.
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
		s.mem = cloneState(st)
		return nil
	}
	return writeAtomic(s.Path, st)
}

func writeAtomic(path string, st State) error {
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".sites-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o640); err != nil {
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
