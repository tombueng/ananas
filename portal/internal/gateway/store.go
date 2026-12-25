package gateway

import (
	"encoding/json"
	"errors"
	"os"
	"sort"
	"sync"

	"nasportal/internal/fsx"
)

// State is the stored data: defaults and the services.
type State struct {
	Defaults Defaults           `json:"defaults"`
	Services map[string]Service `json:"services"`
}

// Store keeps the state in one JSON file (written by the root helper only).
type Store struct {
	Path string
	mu   sync.Mutex
}

func (s *Store) load() (State, error) {
	st := State{Defaults: FallbackDefaults(), Services: map[string]Service{}}
	b, err := os.ReadFile(s.Path)
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(b, &st); err != nil {
		return st, err
	}
	if st.Services == nil {
		st.Services = map[string]Service{}
	}
	if st.Defaults.RateLimit == 0 {
		st.Defaults = FallbackDefaults()
	}
	return st, nil
}

func (s *Store) save(st State) error {
	b, _ := json.MarshalIndent(st, "", "  ")
	if err := os.MkdirAll(dirOf(s.Path), 0o755); err != nil {
		return err
	}
	return fsx.WriteFileAtomic(s.Path, append(b, '\n'), 0o644)
}

func dirOf(p string) string {
	for i := len(p) - 1; i >= 0; i-- {
		if p[i] == '/' {
			return p[:i]
		}
	}
	return "."
}

// Load returns the state.
func (s *Store) Load() (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.load()
}

// Update changes the state under the lock.
func (s *Store) Update(f func(*State) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.load()
	if err != nil {
		return err
	}
	if err := f(&st); err != nil {
		return err
	}
	return s.save(st)
}

// List returns the services sorted by kind and name.
func (st State) List() []Service {
	out := make([]Service, 0, len(st.Services))
	for _, v := range st.Services {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		return out[i].ID < out[j].ID
	})
	return out
}
