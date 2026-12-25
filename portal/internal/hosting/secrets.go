package hosting

// The secret store of the helper: root passwords of the database servers, passwords of the database
// users and password hashes of SFTP accounts. One JSON file in the state folder, written atomically with
// mode 0600; a file that cannot be read is never overwritten. Nothing in it is ever part of an answer.

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"

	"nasportal/internal/model"
)

type secretStore struct {
	mu sync.Mutex
	m  map[string]string
}

func (s *Service) secretPath() string {
	// a service that keeps its sites in memory (demo, mock) keeps its secrets there too
	if s.StateDir == "" || (s.Store != nil && s.Store.Path == "") {
		return ""
	}
	return filepath.Join(s.StateDir, "secrets.json")
}

func (s *Service) secLoadLocked() error {
	if s.sec.m != nil {
		return nil
	}
	p := s.secretPath()
	if p == "" {
		s.sec.m = map[string]string{}
		return nil
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		s.sec.m = map[string]string{}
		return nil
	}
	if err != nil {
		return model.Errorf(model.KindUnavailable, "cannot read the secret store: %v", err)
	}
	m := map[string]string{}
	if err := json.Unmarshal(b, &m); err != nil {
		return model.Errorf(model.KindUnavailable, "the secret store %s is unreadable", p)
	}
	s.sec.m = m
	return nil
}

func (s *Service) secGet(key string) (string, bool, error) {
	s.sec.mu.Lock()
	defer s.sec.mu.Unlock()
	if err := s.secLoadLocked(); err != nil {
		return "", false, err
	}
	v, ok := s.sec.m[key]
	return v, ok, nil
}

func (s *Service) secSaveLocked() error {
	p := s.secretPath()
	if p == "" {
		return nil
	}
	b, err := json.Marshal(s.sec.m)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".secrets-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(b); err != nil {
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
	return os.Rename(tmp.Name(), p)
}

func (s *Service) secPut(key, value string) error {
	s.sec.mu.Lock()
	defer s.sec.mu.Unlock()
	if err := s.secLoadLocked(); err != nil {
		return err
	}
	old, had := s.sec.m[key]
	s.sec.m[key] = value
	if err := s.secSaveLocked(); err != nil {
		if had {
			s.sec.m[key] = old
		} else {
			delete(s.sec.m, key)
		}
		return err
	}
	return nil
}

func (s *Service) secDel(keys ...string) error {
	s.sec.mu.Lock()
	defer s.sec.mu.Unlock()
	if err := s.secLoadLocked(); err != nil {
		return err
	}
	for _, k := range keys {
		delete(s.sec.m, k)
	}
	return s.secSaveLocked()
}
