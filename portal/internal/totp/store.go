package totp

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"sync"
	"time"

	"nasportal/internal/auth"
	"nasportal/internal/fsx"
	"nasportal/internal/model"
)

const (
	PendingTTL    = 10 * time.Minute // a started setup must be confirmed within this time
	RecoveryCount = 10
	maxFails      = 5               // wrong codes per user …
	failWindow    = 5 * time.Minute // … within this time block further checks
)

// Record is /etc/nasportal/totp/<user>.json (mode 0600, root).
type Record struct {
	Version   int        `json:"version"`
	User      string     `json:"user"`
	Secret    string     `json:"secret,omitempty"` // base32; empty while only pending
	Enabled   bool       `json:"enabled"`
	Confirmed int64      `json:"confirmed,omitempty"`
	LastStep  int64      `json:"last_step"`
	Salt      string     `json:"salt,omitempty"`
	Recovery  []Recovery `json:"recovery,omitempty"`
	Pending   *Pending   `json:"pending,omitempty"`
}

type Recovery struct {
	Hash string `json:"hash"`
	Used int64  `json:"used,omitempty"`
}

type Pending struct {
	Secret  string `json:"secret"`
	Created int64  `json:"created"`
}

// Store keeps the TOTP records. Dir "" keeps them in memory (mock, tests).
type Store struct {
	Dir string
	Now func() time.Time

	mu    sync.Mutex
	mem   map[string]*Record
	fails map[string][]time.Time
}

var userRe = regexp.MustCompile(`^[a-z_][a-z0-9_.-]{0,31}$`)

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Store) path(user string) string { return filepath.Join(s.Dir, user+".json") }

func checkUser(user string) error {
	if !userRe.MatchString(user) {
		return model.Errorf(model.KindInvalid, "invalid user name")
	}
	return nil
}

func (s *Store) load(user string) (*Record, error) {
	if s.Dir == "" {
		if r := s.mem[user]; r != nil {
			c := *r
			c.Recovery = append([]Recovery(nil), r.Recovery...)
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
		return nil, fmt.Errorf("%s: unreadable TOTP record", s.path(user))
	}
	return &r, nil
}

func (s *Store) save(r *Record) error {
	r.Version = 1
	if s.Dir == "" {
		if s.mem == nil {
			s.mem = map[string]*Record{}
		}
		c := *r
		s.mem[r.User] = &c
		return nil
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(r, "", "  ")
	p := s.path(r.User)
	if err := fsx.WriteFileAtomic(p, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Chmod(p, 0o600)
}

func (s *Store) remove(user string) error {
	if s.Dir == "" {
		delete(s.mem, user)
		return nil
	}
	err := os.Remove(s.path(user))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// Enabled reports whether user has an active second factor.
func (s *Store) Enabled(user string) bool {
	if checkUser(user) != nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.load(user)
	return err == nil && r != nil && r.Enabled
}

// Fingerprint identifies the active secret of user without revealing it
// ("" = no active second factor). It changes when TOTP is reset, switched
// off or set up again.
func (s *Store) Fingerprint(user string) string {
	if checkUser(user) != nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.load(user)
	if err != nil || r == nil || !r.Enabled || r.Secret == "" {
		return ""
	}
	return auth.Fingerprint("totp", r.Secret+"\x00"+strconv.FormatInt(r.Confirmed, 10))
}

// Status describes the record without secrets.
func (s *Store) Status(user string) (model.TOTPStatus, error) {
	if err := checkUser(user); err != nil {
		return model.TOTPStatus{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.load(user)
	if err != nil || r == nil {
		return model.TOTPStatus{}, err
	}
	st := model.TOTPStatus{Enabled: r.Enabled, ConfirmedAt: r.Confirmed}
	st.Pending = r.Pending != nil && s.now().Unix()-r.Pending.Created < int64(PendingTTL.Seconds())
	for _, c := range r.Recovery {
		if c.Used == 0 {
			st.RecoveryLeft++
		}
	}
	return st, nil
}

// Start creates a new pending secret. An active second factor must be
// disabled first.
func (s *Store) Start(user, issuer string) (model.TOTPStart, error) {
	if err := checkUser(user); err != nil {
		return model.TOTPStart{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.load(user)
	if err != nil {
		return model.TOTPStart{}, err
	}
	if r != nil && r.Enabled {
		return model.TOTPStart{}, model.Errorf(model.KindConflict, "two-factor login is already active – disable it first")
	}
	if r == nil {
		r = &Record{User: user}
	}
	secret := NewSecret()
	now := s.now()
	r.Pending = &Pending{Secret: EncodeSecret(secret), Created: now.Unix()}
	if err := s.save(r); err != nil {
		return model.TOTPStart{}, err
	}
	return model.TOTPStart{Secret: EncodeSecret(secret), URI: URI(issuer, user, secret),
		Expires: now.Add(PendingTTL).Unix()}, nil
}

// throttled reports whether user had too many wrong codes recently.
func (s *Store) throttledLocked(user string, now time.Time) bool {
	var keep []time.Time
	for _, t := range s.fails[user] {
		if now.Sub(t) < failWindow {
			keep = append(keep, t)
		}
	}
	if s.fails == nil {
		s.fails = map[string][]time.Time{}
	}
	s.fails[user] = keep
	return len(keep) >= maxFails
}

func (s *Store) failLocked(user string, now time.Time) {
	if s.fails == nil {
		s.fails = map[string][]time.Time{}
	}
	s.fails[user] = append(s.fails[user], now)
}

var errThrottled = model.Errorf(model.KindBusy, "too many wrong codes – wait 5 minutes")
var errBadCode = model.Errorf(model.KindDenied, "wrong code")

// Confirm activates the pending secret with a valid code and returns new
// recovery codes (only now in clear text).
func (s *Store) Confirm(user, code string) (model.TOTPConfirm, error) {
	if err := checkUser(user); err != nil {
		return model.TOTPConfirm{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if s.throttledLocked(user, now) {
		return model.TOTPConfirm{}, errThrottled
	}
	r, err := s.load(user)
	if err != nil {
		return model.TOTPConfirm{}, err
	}
	if r == nil || r.Pending == nil || now.Unix()-r.Pending.Created >= int64(PendingTTL.Seconds()) {
		return model.TOTPConfirm{}, model.Errorf(model.KindConflict, "no setup in progress (or it expired) – start again")
	}
	secret, err := DecodeSecret(r.Pending.Secret)
	if err != nil {
		return model.TOTPConfirm{}, err
	}
	step, ok := Verify(secret, code, now.Unix(), 0)
	if !ok {
		s.failLocked(user, now)
		return model.TOTPConfirm{}, errBadCode
	}
	codes := NewRecoveryCodes(RecoveryCount)
	r.Secret, r.Enabled, r.Confirmed, r.LastStep, r.Pending = r.Pending.Secret, true, now.Unix(), step, nil
	r.Salt = auth.RandomToken(16)
	r.Recovery = make([]Recovery, len(codes))
	for i, c := range codes {
		r.Recovery[i] = Recovery{Hash: HashRecovery(r.Salt, c)}
	}
	if err := s.save(r); err != nil {
		return model.TOTPConfirm{}, err
	}
	delete(s.fails, user)
	return model.TOTPConfirm{RecoveryCodes: codes}, nil
}

// Verify accepts a TOTP code (each time step once) or an unused recovery
// code. After 5 wrong codes within 5 minutes every check is refused for a
// while, independent of the web process's own limits.
func (s *Store) Verify(user, code string) (model.TOTPResult, error) {
	if err := checkUser(user); err != nil {
		return model.TOTPResult{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if s.throttledLocked(user, now) {
		return model.TOTPResult{}, errThrottled
	}
	r, err := s.load(user)
	if err != nil {
		return model.TOTPResult{}, err
	}
	if r == nil || !r.Enabled {
		return model.TOTPResult{}, model.Errorf(model.KindConflict, "two-factor login is not active")
	}
	res, ok := s.checkLocked(r, code, now)
	if !ok {
		s.failLocked(user, now)
		return model.TOTPResult{}, errBadCode
	}
	if err := s.save(r); err != nil {
		return model.TOTPResult{}, err
	}
	delete(s.fails, user)
	return res, nil
}

// checkLocked tests code and marks it used in r (not saved).
func (s *Store) checkLocked(r *Record, code string, now time.Time) (model.TOTPResult, bool) {
	left := func() int {
		n := 0
		for _, c := range r.Recovery {
			if c.Used == 0 {
				n++
			}
		}
		return n
	}
	norm := NormalizeCode(code)
	if IsCodeFormat(norm) {
		secret, err := DecodeSecret(r.Secret)
		if err != nil {
			return model.TOTPResult{}, false
		}
		step, ok := Verify(secret, norm, now.Unix(), r.LastStep)
		if !ok {
			return model.TOTPResult{}, false
		}
		r.LastStep = step
		return model.TOTPResult{Factor: "totp", RecoveryLeft: left()}, true
	}
	if len(NormalizeRecovery(code)) != 10 {
		return model.TOTPResult{}, false
	}
	h := HashRecovery(r.Salt, code)
	idx := -1
	for i, c := range r.Recovery {
		if subtle.ConstantTimeCompare([]byte(c.Hash), []byte(h)) == 1 && c.Used == 0 {
			idx = i
		}
	}
	if idx < 0 {
		return model.TOTPResult{}, false
	}
	r.Recovery[idx].Used = now.Unix()
	return model.TOTPResult{Factor: "recovery", RecoveryLeft: left()}, true
}

// Disable removes the second factor after a valid TOTP or recovery code.
// The caller has checked the password.
func (s *Store) Disable(user, code string) error {
	if err := checkUser(user); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if s.throttledLocked(user, now) {
		return errThrottled
	}
	r, err := s.load(user)
	if err != nil {
		return err
	}
	if r == nil || !r.Enabled {
		if r != nil { // only a pending setup: just drop it
			return s.remove(user)
		}
		return model.Errorf(model.KindConflict, "two-factor login is not active")
	}
	if _, ok := s.checkLocked(r, code, now); !ok {
		s.failLocked(user, now)
		return errBadCode
	}
	return s.remove(user)
}

// Reset removes a record without any check (root CLI for lost devices).
func (s *Store) Reset(user string) error {
	if err := checkUser(user); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.remove(user)
}
