// Package devices keeps the trusted devices of the "Trust this device" feature:
// a browser that passed the TOTP check may skip it for a while.
//
// Only the SHA-256 of a random cookie token is stored, with fingerprints of the
// password hash and TOTP secret at trust time. The list is written atomically
// to a JSON file (mode 0600).
package devices

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"nasportal/internal/fsx"
)

const (
	// MaxPerUser: beyond this the least recently used device of the user goes.
	MaxPerUser = 20
	// MaxTotal bounds the file.
	MaxTotal = 2000
	// TokenLen is the length of an encoded token (32 bytes base64url).
	TokenLen = 43
)

// Device is a trusted browser.
type Device struct {
	ID       string    `json:"id"`   // public, for lists and removal
	Hash     string    `json:"hash"` // SHA-256 of the token, hex
	User     string    `json:"user"`
	Label    string    `json:"label"`
	Created  time.Time `json:"created"`
	LastUsed time.Time `json:"last_used"`
	Expires  time.Time `json:"expires"`
	LastIP   string    `json:"last_ip"`
	PwFP     string    `json:"pw_fp"`
	TOTPFP   string    `json:"totp_fp"`
}

type file struct {
	Version int      `json:"version"`
	Devices []Device `json:"devices"`
}

// Store is the list of trusted devices. Path "" keeps it in memory only.
type Store struct {
	path string
	mu   sync.Mutex
	m    map[string]*Device // by hash
	now  func() time.Time
}

// Open loads the list. A missing file is an empty list. An unreadable file
// is moved aside (<name>.kaputt-<time>) and the list starts empty; the error
// says so.
func Open(path string) (*Store, error) {
	s := &Store{path: path, m: map[string]*Device{}, now: time.Now}
	if path == "" {
		return s, nil
	}
	st, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if !st.Mode().IsRegular() {
		return s, fmt.Errorf("%s is not a regular file – trusted devices start empty", path)
	}
	if st.Mode().Perm()&0o077 != 0 {
		if err := os.Chmod(path, 0o600); err != nil {
			return s, err
		}
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return s, err
	}
	var f file
	if err := json.Unmarshal(b, &f); err != nil || f.Version != 1 {
		bad := fmt.Sprintf("%s.kaputt-%s", path, time.Now().Format("20060102-150405"))
		_ = os.Rename(path, bad)
		return s, fmt.Errorf("%s unreadable, moved to %s – trusted devices start empty", path, bad)
	}
	for i := range f.Devices {
		d := f.Devices[i]
		if len(d.Hash) == 64 && d.User != "" && d.ID != "" {
			s.m[d.Hash] = &d
		}
	}
	return s, nil
}

// SetClock replaces the clock (tests).
func (s *Store) SetClock(now func() time.Time) {
	s.mu.Lock()
	s.now = now
	s.mu.Unlock()
}

// Now is the store's clock.
func (s *Store) Now() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.now()
}

// HashToken is the stored form of a token.
func HashToken(tok string) string {
	sum := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(sum[:])
}

// ValidToken checks the form of a token from a cookie.
func ValidToken(tok string) bool {
	if len(tok) != TokenLen {
		return false
	}
	for _, r := range tok {
		if !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

func random(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand never fails on Linux
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// Add trusts a device for ttl and returns the token for the cookie and the
// entry. Devices evicted because the user has too many are returned as well.
// A failure to write the file is returned, but the device is kept in memory.
func (s *Store) Add(user, label, ip, pwFP, totpFP string, ttl time.Duration) (string, Device, []Device, error) {
	tok := random(32)
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if len(s.m) >= MaxTotal {
		return "", Device{}, nil, errors.New("too many trusted devices")
	}
	d := &Device{ID: random(12), Hash: HashToken(tok), User: user, Label: label, Created: now, LastUsed: now,
		Expires: now.Add(ttl), LastIP: ip, PwFP: pwFP, TOTPFP: totpFP}
	s.m[d.Hash] = d
	var evicted []Device
	if mine := s.userLocked(user); len(mine) > MaxPerUser {
		for _, o := range mine[MaxPerUser:] { // least recently used last
			evicted = append(evicted, *o)
			delete(s.m, o.Hash)
		}
	}
	return tok, *d, evicted, s.saveLocked()
}

// Find returns the unexpired device of user for one of the tokens.
func (s *Store) Find(tokens []string, user string) (Device, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	for _, t := range tokens {
		if d := s.m[HashToken(t)]; d != nil && d.User == user && now.Before(d.Expires) {
			return *d, true
		}
	}
	return Device{}, false
}

// Owners maps the tokens that belong to unexpired devices to their owners.
func (s *Store) Owners(tokens []string) map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	out := map[string]string{}
	for _, t := range tokens {
		if d := s.m[HashToken(t)]; d != nil && now.Before(d.Expires) {
			out[t] = d.User
		}
	}
	return out
}

// Touch records a use of the device.
func (s *Store) Touch(id, ip string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range s.m {
		if d.ID == id {
			d.LastUsed, d.LastIP = s.now(), ip
			return s.saveLocked()
		}
	}
	return nil
}

// List returns the unexpired devices of user, most recently used first.
func (s *Store) List(user string) []Device {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	out := []Device{}
	for _, d := range s.userLocked(user) {
		if now.Before(d.Expires) {
			out = append(out, *d)
		}
	}
	return out
}

// Users lists the owners of stored devices.
func (s *Store) Users() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := map[string]bool{}
	var out []string
	for _, d := range s.m {
		if !seen[d.User] {
			seen[d.User] = true
			out = append(out, d.User)
		}
	}
	sort.Strings(out)
	return out
}

// Remove deletes one device of user.
func (s *Store) Remove(user, id string) (Device, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, d := range s.m {
		if d.ID == id && d.User == user {
			delete(s.m, k)
			return *d, true, s.saveLocked()
		}
	}
	return Device{}, false, nil
}

// RemoveIf deletes all devices of user for which drop is true.
func (s *Store) RemoveIf(user string, drop func(Device) bool) ([]Device, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Device
	for k, d := range s.m {
		if d.User == user && drop(*d) {
			out = append(out, *d)
			delete(s.m, k)
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.Before(out[j].Created) })
	return out, s.saveLocked()
}

// RemoveUser deletes all devices of user.
func (s *Store) RemoveUser(user string) ([]Device, error) {
	return s.RemoveIf(user, func(Device) bool { return true })
}

// Purge deletes expired devices and returns them.
func (s *Store) Purge() ([]Device, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.purgeLocked(s.now())
	if len(out) == 0 {
		return nil, nil
	}
	return out, s.saveLocked()
}

func (s *Store) purgeLocked(now time.Time) []Device {
	var out []Device
	for k, d := range s.m {
		if !now.Before(d.Expires) {
			out = append(out, *d)
			delete(s.m, k)
		}
	}
	return out
}

// userLocked: devices of user, most recently used first.
func (s *Store) userLocked(user string) []*Device {
	var out []*Device
	for _, d := range s.m {
		if d.User == user {
			out = append(out, d)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].LastUsed.Equal(out[j].LastUsed) {
			return out[i].LastUsed.After(out[j].LastUsed)
		}
		return out[i].Created.After(out[j].Created)
	})
	return out
}

func (s *Store) saveLocked() error {
	if s.path == "" {
		return nil
	}
	f := file{Version: 1, Devices: make([]Device, 0, len(s.m))}
	for _, d := range s.m {
		f.Devices = append(f.Devices, *d)
	}
	sort.Slice(f.Devices, func(i, j int) bool { return f.Devices[i].Created.Before(f.Devices[j].Created) })
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o750); err != nil {
		return err
	}
	if err := fsx.WriteFileAtomic(s.path, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Chmod(s.path, 0o600)
}

// Label turns a User-Agent into "Browser · System", e.g. "Firefox · Linux".
func Label(ua string) string {
	browser, system := "Browser", ""
	has := func(s string) bool { return strings.Contains(ua, s) }
	switch {
	case has("Edg/") || has("EdgA/") || has("EdgiOS/"):
		browser = "Edge"
	case has("OPR/") || has("Opera"):
		browser = "Opera"
	case has("Vivaldi/"):
		browser = "Vivaldi"
	case has("SamsungBrowser/"):
		browser = "Samsung Internet"
	case has("Firefox/") || has("FxiOS/"):
		browser = "Firefox"
	case has("Chrome/") || has("CriOS/") || has("Chromium/"):
		browser = "Chrome"
	case has("Safari/") && has("Version/"):
		browser = "Safari"
	case has("curl/"):
		browser = "curl"
	}
	switch {
	case has("iPhone"):
		system = "iPhone"
	case has("iPad"):
		system = "iPad"
	case has("Android"):
		system = "Android"
	case has("CrOS"):
		system = "ChromeOS"
	case has("Windows"):
		system = "Windows"
	case has("Mac OS X") || has("Macintosh"):
		system = "macOS"
	case has("Linux") || has("X11"):
		system = "Linux"
	}
	if system == "" {
		return browser
	}
	return browser + " · " + system
}
