package webauthn

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"nasportal/internal/fsx"
	"nasportal/internal/model"
)

// MaxPasskeys is the number of passkeys one user may register.
const MaxPasskeys = 10

// Credential is one registered passkey.
type Credential struct {
	ID         string   `json:"id"`         // credential ID, base64url
	PublicKey  string   `json:"public_key"` // COSE_Key, base64url
	Alg        int      `json:"alg"`
	SignCount  uint32   `json:"sign_count"`
	Name       string   `json:"name"`
	Created    int64    `json:"created"`
	LastUsed   int64    `json:"last_used,omitempty"`
	Transports []string `json:"transports,omitempty"`
	AAGUID     string   `json:"aaguid,omitempty"`
	// BackupEligible/BackupState: the flags BE and BS of the authenticator
	// data ("synced passkey").
	BackupEligible bool `json:"backup_eligible,omitempty"`
	BackupState    bool `json:"backup_state,omitempty"`
	// UV: user verification was done when the passkey was registered.
	UV bool `json:"uv,omitempty"`
}

// Record is <totp_dir>/passkeys/<user>.json (0600, root).
type Record struct {
	Version int          `json:"version"`
	User    string       `json:"user"`
	Handle  string       `json:"handle"` // random user handle, base64url (never the login name)
	Creds   []Credential `json:"credentials"`
}

// Store keeps the records, one file per user. Dir "" keeps them in memory
// (mock mode, tests). Only the root helper writes it.
type Store struct {
	Dir string

	mu  sync.Mutex
	mem map[string]*Record
}

var userRe = regexp.MustCompile(`^[a-z_][a-z0-9_.-]{0,31}$`)

var (
	errUser     = model.Errorf(model.KindInvalid, "invalid user name")
	errNotFound = model.Errorf(model.KindNotFound, "no such passkey")
)

func checkUser(u string) error {
	if !userRe.MatchString(u) {
		return errUser
	}
	return nil
}

func (s *Store) path(user string) string { return filepath.Join(s.Dir, user+".json") }

func (s *Store) load(user string) (*Record, error) {
	if s.Dir == "" {
		if r := s.mem[user]; r != nil {
			c := *r
			c.Creds = append([]Credential(nil), r.Creds...)
			return &c, nil
		}
		return nil, nil
	}
	b, err := os.ReadFile(s.path(user))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var r Record
	if err := json.Unmarshal(b, &r); err != nil || r.User != user {
		return nil, model.Errorf(model.KindInternal, "%s: unreadable passkey record", s.path(user))
	}
	return &r, nil
}

func (s *Store) save(r *Record) error {
	r.Version = 1
	if len(r.Creds) == 0 { // nothing left: no file
		if s.Dir == "" {
			delete(s.mem, r.User)
			return nil
		}
		if err := os.Remove(s.path(r.User)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if s.Dir == "" {
		if s.mem == nil {
			s.mem = map[string]*Record{}
		}
		c := *r
		c.Creds = append([]Credential(nil), r.Creds...)
		s.mem[r.User] = &c
		return nil
	}
	if err := fsx.SecureDir(s.Dir); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(r, "", "  ")
	p := s.path(r.User)
	if err := fsx.WriteFileAtomic(p, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Chmod(p, 0o600)
}

// List returns the passkeys of user (never nil).
func (s *Store) List(user string) ([]Credential, error) {
	if err := checkUser(user); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.load(user)
	if err != nil || r == nil {
		return []Credential{}, err
	}
	return r.Creds, nil
}

// Count is the number of passkeys of user; unreadable records count as 0.
func (s *Store) Count(user string) int {
	l, _ := s.List(user)
	return len(l)
}

// Handle returns the user handle of user, "" without a record.
func (s *Store) Handle(user string) string {
	if checkUser(user) != nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if r, _ := s.load(user); r != nil {
		return r.Handle
	}
	return ""
}

func newHandle() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b64(b)
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func unb64(s string) ([]byte, error) { return base64.RawURLEncoding.DecodeString(s) }

// find locates a credential ID in all records.
func (s *Store) findLocked(id string) (*Record, int, error) {
	var users []string
	if s.Dir == "" {
		for u := range s.mem {
			users = append(users, u)
		}
	} else {
		ents, err := os.ReadDir(s.Dir)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil, 0, nil
			}
			return nil, 0, err
		}
		for _, e := range ents {
			if n, ok := strings.CutSuffix(e.Name(), ".json"); ok && userRe.MatchString(n) {
				users = append(users, n)
			}
		}
	}
	for _, u := range users {
		r, err := s.load(u)
		if err != nil || r == nil {
			continue // a damaged record of another user must not block this login
		}
		for i, c := range r.Creds {
			if c.ID == id {
				return r, i, nil
			}
		}
	}
	return nil, 0, nil
}

// Find returns the owner and the credential with this ID.
func (s *Store) Find(id string) (string, Credential, *Record, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, i, err := s.findLocked(id)
	if err != nil || r == nil {
		return "", Credential{}, nil, false
	}
	return r.User, r.Creds[i], r, true
}

// add stores a new credential. handle is used when the user has no record yet.
func (s *Store) add(user, handle string, c Credential) error {
	if err := checkUser(user); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if r, _, err := s.findLocked(c.ID); err != nil {
		return err
	} else if r != nil {
		return model.Errorf(model.KindConflict, "this passkey is already registered")
	}
	r, err := s.load(user)
	if err != nil {
		return err
	}
	if r == nil {
		r = &Record{User: user, Handle: handle}
	}
	if len(r.Creds) >= MaxPasskeys {
		return model.Errorf(model.KindConflict, "at most %d passkeys per user", MaxPasskeys)
	}
	r.Creds = append(r.Creds, c)
	return s.save(r)
}

// update changes the credential with this ID of user.
func (s *Store) update(user, id string, fn func(*Credential) error) error {
	if err := checkUser(user); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.load(user)
	if err != nil {
		return err
	}
	if r != nil {
		for i := range r.Creds {
			if r.Creds[i].ID == id {
				if err := fn(&r.Creds[i]); err != nil {
					return err
				}
				return s.save(r)
			}
		}
	}
	return errNotFound
}

// Rename sets the name of a passkey.
func (s *Store) Rename(user, id, name string) error {
	name, err := CleanName(name)
	if err != nil {
		return err
	}
	return s.update(user, id, func(c *Credential) error { c.Name = name; return nil })
}

// Delete removes one passkey; the file goes with the last one.
func (s *Store) Delete(user, id string) error {
	if err := checkUser(user); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.load(user)
	if err != nil {
		return err
	}
	if r != nil {
		for i := range r.Creds {
			if r.Creds[i].ID == id {
				r.Creds = append(r.Creds[:i], r.Creds[i+1:]...)
				return s.save(r)
			}
		}
	}
	return errNotFound
}

// Reset removes all passkeys of user (root CLI, deleting a user).
func (s *Store) Reset(user string) error {
	if err := checkUser(user); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.save(&Record{User: user})
}

// CleanName makes a display name safe: no control characters, 1–64 runes.
func CleanName(name string) (string, error) {
	name = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == 0x2028 || r == 0x2029 {
			return ' '
		}
		return r
	}, name))
	rs := []rune(name)
	if len(rs) == 0 || len(rs) > 64 {
		return "", model.Errorf(model.KindInvalid, "the name needs 1 to 64 characters")
	}
	return name, nil
}

// Public is the part of a credential the browser may see.
func (c Credential) Public() model.Passkey {
	return model.Passkey{ID: c.ID, Name: c.Name, Created: c.Created, LastUsed: c.LastUsed,
		Synced: c.BackupEligible, Transports: c.Transports, UV: c.UV}
}
