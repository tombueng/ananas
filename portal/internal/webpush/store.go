package webpush

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// Device is one subscription of a browser. The endpoint, p256dh and auth are
// secrets of the device (whoever knows them can send to it): the file is 0600
// and the API never returns them.
type Device struct {
	ID          string `json:"id"` // DeviceID(endpoint)
	User        string `json:"user"`
	Endpoint    string `json:"endpoint"`
	P256dh      string `json:"p256dh"`
	Auth        string `json:"auth"`
	Label       string `json:"label,omitempty"`
	MinSeverity string `json:"min_severity"` // info, warn, critical
	Created     int64  `json:"created"`
	LastOK      int64  `json:"last_ok,omitempty"`
	LastError   string `json:"last_error,omitempty"`
	LastErrorAt int64  `json:"last_error_at,omitempty"`
}

// Sub is the subscription part of a device.
func (d Device) Sub() Subscription {
	return Subscription{Endpoint: d.Endpoint, P256dh: d.P256dh, Auth: d.Auth}
}

// DeviceID is the public name of a device: the first 16 hex digits of the
// SHA-256 of the endpoint. The browser can compute it too (crypto.subtle).
func DeviceID(endpoint string) string {
	h := sha256.Sum256([]byte(endpoint))
	return hex.EncodeToString(h[:8])
}

// Store keeps the devices in one JSON file (path "" = memory only).
type Store struct {
	Path string
	// MaxPerUser limits the devices of one user (default 10).
	MaxPerUser int
	Now        func() time.Time

	mu   sync.Mutex
	list []Device
	read bool
}

// ErrLimit: the user has the maximum number of devices.
var ErrLimit = errors.New("too many devices for this user")

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Store) load() {
	if s.read {
		return
	}
	s.read = true
	if s.Path == "" {
		return
	}
	b, err := os.ReadFile(s.Path)
	if err != nil {
		return
	}
	var f struct {
		Devices []Device `json:"devices"`
	}
	if json.Unmarshal(b, &f) == nil {
		s.list = f.Devices
	}
}

func (s *Store) save() error {
	if s.Path == "" {
		return nil
	}
	b, err := json.MarshalIndent(struct {
		Devices []Device `json:"devices"`
	}{s.list}, "", " ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.Path), ".push-*")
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
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), s.Path)
}

// Upsert adds or updates the device with d.Endpoint. The owner changes to
// d.User (the one who proved to know the endpoint and its keys).
func (s *Store) Upsert(d Device) (Device, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	d.ID = DeviceID(d.Endpoint)
	max := s.MaxPerUser
	if max <= 0 {
		max = 10
	}
	for i, x := range s.list {
		if x.ID == d.ID {
			d.Created = x.Created
			d.LastOK, d.LastError, d.LastErrorAt = x.LastOK, "", 0
			s.list[i] = d
			return d, s.save()
		}
	}
	n := 0
	for _, x := range s.list {
		if x.User == d.User {
			n++
		}
	}
	if n >= max {
		return Device{}, ErrLimit
	}
	d.Created = s.now().Unix()
	s.list = append(s.list, d)
	return d, s.save()
}

// Delete removes a device of user (user "" = any owner). It reports whether it existed.
func (s *Store) Delete(user, id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	for i, x := range s.list {
		if x.ID == id && (user == "" || x.User == user) {
			s.list = append(s.list[:i], s.list[i+1:]...)
			return true, s.save()
		}
	}
	return false, nil
}

// List returns the devices of user (user "" = all), oldest first.
func (s *Store) List(user string) []Device {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	var out []Device
	for _, x := range s.list {
		if user == "" || x.User == user {
			out = append(out, x)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Created < out[j].Created })
	return out
}

// Record notes the result of a delivery (err == "" = success).
func (s *Store) Record(id, errText string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	for i := range s.list {
		if s.list[i].ID != id {
			continue
		}
		if errText == "" {
			s.list[i].LastOK, s.list[i].LastError, s.list[i].LastErrorAt = s.now().Unix(), "", 0
		} else {
			s.list[i].LastError, s.list[i].LastErrorAt = errText, s.now().Unix()
		}
		_ = s.save()
		return
	}
}

// DeleteUser removes all devices of a user (account deleted).
func (s *Store) DeleteUser(user string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	out := s.list[:0]
	for _, x := range s.list {
		if x.User != user {
			out = append(out, x)
		}
	}
	s.list = out
	_ = s.save()
}
