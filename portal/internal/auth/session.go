package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Session is a logged-in browser.
type Session struct {
	Token    string    `json:"-"`
	CSRF     string    `json:"csrf"`
	User     string    `json:"user"`
	Groups   []string  `json:"groups"`
	Created  time.Time `json:"created"`
	LastSeen time.Time `json:"last_seen"`
	Expires  time.Time `json:"expires"`
	// SetupOnly: the user must set up two-factor login first (member of
	// auth.totp_required_groups without TOTP); only the setup routes work.
	SetupOnly bool `json:"totp_setup_required,omitempty"`
	// AMR records how the login was done (RFC 8176 style, OIDC claim "amr"):
	// "pwd", "otp", "trusted_device".
	AMR []string `json:"-"`
	// Remember: "stay signed in" was ticked. The session then uses
	// auth.remember_days as idle timeout and auth.remember_max_days as limit.
	Remember bool `json:"remember,omitempty"`
	// Origin is the origin class (lan, tunnel, internet) the user signed in
	// from; "" if unknown.
	Origin string `json:"origin,omitempty"`
	// AppOnly marks a sign-in to apps only (standard users: regular accounts that are neither
	// administrators nor tenant accounts). Such a session is kept under its own cookie, is never a
	// portal session and is refused by every portal entry point (authed, auth_request, WebSocket,
	// helper calls); only the sign-in service (/oidc/authorize, /oidc/logout) looks at it.
	AppOnly bool `json:"app_only,omitempty"`
	// ActingTenant is the tenant a sysadmin entered ("enter tenant"); ""
	// = device level. Only honoured for sysadmins, see server.scopeOf.
	ActingTenant string `json:"acting_tenant,omitempty"`
	// PwFP is the fingerprint of the password hash the session was made under ("" = not known yet).
	// A different value later means the password was changed (also on the console): the session ends.
	PwFP string `json:"pw_fp,omitempty"`
}

// Sessions is the session store. It can be kept in a file
// (Persist), so a restart of the portal no longer logs everybody out. The
// file holds only SHA-256 hashes of the session tokens, never the tokens.
type Sessions struct {
	mu   sync.Mutex
	m    map[string]*Session // key: hash of the token
	idle time.Duration
	max  time.Duration
	// "stay signed in" timeouts
	remIdle time.Duration
	remMax  time.Duration
	now     func() time.Time

	path     string // "" = memory only
	lastSave time.Time
	saveErr  func(error)
}

// SaveEvery limits how often pure activity (a later "last seen") is written
// to the file. Logins, logouts and other changes are written at once.
const SaveEvery = 5 * time.Minute

func NewSessions(idle, max time.Duration) *Sessions {
	return &Sessions{m: map[string]*Session{}, idle: idle, max: max, now: time.Now}
}

// SetRemember sets idle timeout and limit for sessions with "Angemeldet
// bleiben". idle <= 0 switches the option off (such logins get normal sessions).
func (s *Sessions) SetRemember(idle, max time.Duration) {
	s.mu.Lock()
	s.remIdle, s.remMax = idle, max
	s.mu.Unlock()
}

// RememberEnabled reports whether "Angemeldet bleiben" is available.
func (s *Sessions) RememberEnabled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.remIdle > 0
}

// RememberMax is the limit of a remembered session (cookie lifetime).
func (s *Sessions) RememberMax() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.remMax
}

// SetClock replaces the clock (tests).
func (s *Sessions) SetClock(now func() time.Time) {
	s.mu.Lock()
	s.now = now
	s.mu.Unlock()
}

// RandomToken returns n random bytes, base64url-encoded.
func RandomToken(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand never fails on Linux
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func tokenHash(tok string) string {
	h := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(h[:])
}

// Create starts a new session.
func (s *Sessions) Create(user string, groups []string) *Session {
	return s.CreateWith(user, groups, false)
}

// CreateWith starts a session that may be restricted to the TOTP setup;
// amr says how the user signed in.
func (s *Sessions) CreateWith(user string, groups []string, setupOnly bool, amr ...string) *Session {
	return s.CreateLogin(user, groups, setupOnly, false, amr...)
}

// CreateLogin is CreateWith plus "Angemeldet bleiben". remember is ignored
// while the option is switched off and for setup-only sessions.
func (s *Sessions) CreateLogin(user string, groups []string, setupOnly, remember bool, amr ...string) *Session {
	return s.create(user, groups, setupOnly, false, remember, amr)
}

// CreateApp starts a session that only counts for the sign-in to apps (Session.AppOnly).
func (s *Sessions) CreateApp(user string, groups []string, remember bool, amr ...string) *Session {
	return s.create(user, groups, false, true, remember, amr)
}

func (s *Sessions) create(user string, groups []string, setupOnly, appOnly, remember bool, amr []string) *Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	sess := &Session{Token: RandomToken(32), CSRF: RandomToken(24), User: user, Groups: groups,
		Created: now, LastSeen: now, SetupOnly: setupOnly, AppOnly: appOnly, AMR: amr,
		Remember: remember && s.remIdle > 0 && !setupOnly}
	sess.Expires = s.expiryLocked(sess)
	s.gcLocked(now)
	s.m[tokenHash(sess.Token)] = sess
	s.saveLocked(true)
	cp := *sess
	return &cp
}

func (s *Sessions) expiryLocked(sess *Session) time.Time {
	idle, max := s.idle, s.max
	if sess.Remember && s.remIdle > 0 {
		idle, max = s.remIdle, s.remMax
	}
	e := sess.LastSeen.Add(idle)
	if hard := sess.Created.Add(max); hard.Before(e) {
		e = hard
	}
	return e
}

// Get returns a copy of a valid session. touch=true counts as user activity
// and extends the idle timeout.
func (s *Sessions) Get(token string, touch bool) (Session, bool) {
	if token == "" {
		return Session{}, false
	}
	now := s.now()
	key := tokenHash(token)
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.m[key]
	if !ok {
		return Session{}, false
	}
	if !now.Before(sess.Expires) {
		delete(s.m, key)
		s.saveLocked(true)
		return Session{}, false
	}
	if touch {
		sess.LastSeen = now
		sess.Expires = s.expiryLocked(sess)
		s.saveLocked(false)
	}
	cp := *sess
	cp.Token = token
	return cp, true
}

// FinishSetup lifts the setup-only restriction of all sessions of a user
// (after the second factor was confirmed).
func (s *Sessions) FinishSetup(user string) {
	s.mu.Lock()
	for _, v := range s.m {
		if v.User == user {
			v.SetupOnly = false
		}
	}
	s.saveLocked(true)
	s.mu.Unlock()
}

// DeleteUser ends all sessions of user except the one with token except
// ("" = all). It returns how many ended.
func (s *Sessions) DeleteUser(user, except string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	keep := ""
	if except != "" {
		keep = tokenHash(except)
	}
	n := 0
	for k, v := range s.m {
		if v.User == user && k != keep {
			delete(s.m, k)
			n++
		}
	}
	if n > 0 {
		s.saveLocked(true)
	}
	return n
}

// DeleteUserKind ends the sessions of user of one kind only: the app-only sessions (appOnly) or
// the portal sessions (!appOnly), for the account that changed its class.
func (s *Sessions) DeleteUserKind(user string, appOnly bool) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for k, v := range s.m {
		if v.User == user && v.AppOnly == appOnly {
			delete(s.m, k)
			n++
		}
	}
	if n > 0 {
		s.saveLocked(true)
	}
	return n
}

// SetGroups updates the groups of all sessions of user.
func (s *Sessions) SetGroups(user string, groups []string) {
	s.mu.Lock()
	changed := false
	for _, v := range s.m {
		if v.User == user && !sameStrings(v.Groups, groups) {
			v.Groups = append([]string(nil), groups...)
			changed = true
		}
	}
	if changed {
		s.saveLocked(true)
	}
	s.mu.Unlock()
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// SetHerkunft records the origin class a session was created from.
func (s *Sessions) SetOrigin(token, class string) {
	s.mu.Lock()
	if sess, ok := s.m[tokenHash(token)]; ok {
		sess.Origin = class
		s.saveLocked(true)
	}
	s.mu.Unlock()
}

// SetPwFP records the password fingerprint a session of user belongs to.
func (s *Sessions) SetPwFP(user, token, fp string) {
	s.mu.Lock()
	if sess, ok := s.m[tokenHash(token)]; ok && sess.User == user && sess.PwFP != fp {
		sess.PwFP = fp
		s.saveLocked(true)
	}
	s.mu.Unlock()
}

// SetActingTenant records the tenant a session entered ("" = left again).
func (s *Sessions) SetActingTenant(token, tenantID string) {
	s.mu.Lock()
	if sess, ok := s.m[tokenHash(token)]; ok {
		sess.ActingTenant = tenantID
		s.saveLocked(true)
	}
	s.mu.Unlock()
}

// ClearActingTenant makes every session that entered the tenant leave it
// (the tenant was deleted or disabled).
func (s *Sessions) ClearActingTenant(tenantID string) {
	s.mu.Lock()
	changed := false
	for _, v := range s.m {
		if v.ActingTenant == tenantID {
			v.ActingTenant = ""
			changed = true
		}
	}
	if changed {
		s.saveLocked(true)
	}
	s.mu.Unlock()
}

// Delete ends a session.
func (s *Sessions) Delete(token string) {
	s.mu.Lock()
	key := tokenHash(token)
	if _, ok := s.m[key]; ok {
		delete(s.m, key)
		s.saveLocked(true)
	}
	s.mu.Unlock()
}

// Count returns the number of live sessions.
func (s *Sessions) Count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gcLocked(s.now())
	return len(s.m)
}

func (s *Sessions) gcLocked(now time.Time) {
	for k, v := range s.m {
		if !now.Before(v.Expires) {
			delete(s.m, k)
		}
	}
}

// CheckCSRF compares the request token with the session token in constant time.
func CheckCSRF(sess Session, token string) bool {
	return token != "" && subtle.ConstantTimeCompare([]byte(sess.CSRF), []byte(token)) == 1
}

// Expire sets the expiry of a session (tests).
func (s *Sessions) Expire(token string, t time.Time) {
	s.mu.Lock()
	if sess, ok := s.m[tokenHash(token)]; ok {
		sess.Expires = t
	}
	s.mu.Unlock()
}

// ---------------- file ----------------

type sessionFile struct {
	Version  int           `json:"version"`
	Sessions []fileSession `json:"sessions"`
}

type fileSession struct {
	Hash string `json:"hash"`
	Session
	AMR []string `json:"amr,omitempty"`
}

// Persist loads the sessions from path and keeps the file up to date from
// now on. A missing file is fine; an unreadable or foreign one is moved aside
// (".kaputt") and the store starts empty. onErr receives later write errors.
func (s *Sessions) Persist(path string, onErr func(error)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.path, s.saveErr = path, onErr
	st, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		s.path = ""
		return fmt.Errorf("%s ist keine normale Datei – Sitzungen nur im Speicher", path)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var f sessionFile
	if err := json.Unmarshal(b, &f); err != nil || f.Version != 1 {
		_ = os.Rename(path, path+".kaputt")
		return fmt.Errorf("%s unlesbar, beiseitegelegt: %v", path, err)
	}
	now := s.now()
	for _, fs := range f.Sessions {
		if len(fs.Hash) != 64 || fs.User == "" || !now.Before(fs.Expires) {
			continue
		}
		sess := fs.Session
		sess.AMR = fs.AMR
		if sess.Remember && s.remIdle <= 0 {
			sess.Remember = false // option switched off meanwhile: normal limits
		}
		sess.Expires = s.expiryLocked(&sess)
		if !now.Before(sess.Expires) {
			continue
		}
		s.m[fs.Hash] = &sess
	}
	return nil
}

// saveLocked writes the file; force=false (pure activity) writes at most
// every SaveEvery.
func (s *Sessions) saveLocked(force bool) {
	if s.path == "" {
		return
	}
	now := s.now()
	if !force && now.Sub(s.lastSave) < SaveEvery {
		return
	}
	s.gcLocked(now)
	f := sessionFile{Version: 1, Sessions: make([]fileSession, 0, len(s.m))}
	for k, v := range s.m {
		fs := fileSession{Hash: k, Session: *v, AMR: v.AMR}
		fs.Session.Token = ""
		f.Sessions = append(f.Sessions, fs)
	}
	err := writeFileAtomic(s.path, f)
	if err == nil {
		s.lastSave = now
	} else if s.saveErr != nil {
		s.saveErr(err)
	}
}

func writeFileAtomic(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".sitzungen-*")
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
	return os.Rename(tmp.Name(), path)
}
