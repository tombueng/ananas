// Package jwt signs short-lived HS256 tokens for apps behind nginx
// auth_request: instead of trusting a plain X-Remote-User header, the app
// verifies a signature with a shared secret (HMAC key = the secret string's
// bytes, user in "sub", groups in "groups", checked exp/iat/nbf).
package jwt

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/user"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// TTL of a token.
const TTL = 5 * time.Minute

var b64 = base64.RawURLEncoding

// Claims of a token.
type Claims struct {
	Sub    string   `json:"sub"`
	Groups []string `json:"groups"`
	Iss    string   `json:"iss"`
	Aud    string   `json:"aud,omitempty"`
	Iat    int64    `json:"iat"`
	Nbf    int64    `json:"nbf"`
	Exp    int64    `json:"exp"`
}

// Sign returns header.claims.signature (HS256).
func Sign(key []byte, c Claims) (string, error) {
	if len(key) < 32 {
		return "", errors.New("key too short")
	}
	h := b64.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
	body, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	in := h + "." + b64.EncodeToString(body)
	m := hmac.New(sha256.New, key)
	m.Write([]byte(in))
	return in + "." + b64.EncodeToString(m.Sum(nil)), nil
}

// Verify checks signature, algorithm and times (for tests and tools).
func Verify(key []byte, tok string, now time.Time) (Claims, error) {
	var c Claims
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return c, errors.New("not a JWT")
	}
	hb, err := b64.DecodeString(parts[0])
	if err != nil || string(hb) != `{"alg":"HS256","typ":"JWT"}` {
		return c, errors.New("unexpected header")
	}
	m := hmac.New(sha256.New, key)
	m.Write([]byte(parts[0] + "." + parts[1]))
	sig, err := b64.DecodeString(parts[2])
	if err != nil || !hmac.Equal(sig, m.Sum(nil)) {
		return c, errors.New("bad signature")
	}
	body, err := b64.DecodeString(parts[1])
	if err != nil || json.Unmarshal(body, &c) != nil {
		return c, errors.New("bad claims")
	}
	if now.Unix() >= c.Exp || now.Unix() < c.Nbf {
		return c, errors.New("token expired or not yet valid")
	}
	return c, nil
}

// New builds the claims for a portal user (audience: the file manager).
func New(user string, groups []string, now time.Time) Claims {
	return NewFor(user, groups, "dateimanager", now)
}

// Audiences are the apps a token may be issued for (auth_request ?aud=).
var Audiences = []string{"dateimanager", "cockpit"}

// NewFor builds the claims for one app (aud).
func NewFor(user string, groups []string, aud string, now time.Time) Claims {
	return Claims{Sub: user, Groups: append([]string{}, groups...), Iss: "nasportal", Aud: aud,
		Iat: now.Unix(), Nbf: now.Unix(), Exp: now.Add(TTL).Unix()}
}

// ---------------- key file ----------------

// EnsureKey creates the key file (64 hex characters, root:<group> 0640) if
// it is missing and corrects owner and mode of an existing one. Root only.
func EnsureKey(path, group string) (bool, error) {
	gid := -1
	if g, err := user.LookupGroup(group); err == nil {
		gid, _ = strconv.Atoi(g.Gid)
	}
	created := false
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		b := make([]byte, 32)
		if _, err := rand.Read(b); err != nil {
			return false, err
		}
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
		if err != nil {
			return false, err
		}
		_, werr := f.WriteString(hex.EncodeToString(b) + "\n")
		if cerr := f.Close(); werr == nil {
			werr = cerr
		}
		if werr != nil {
			os.Remove(path)
			return false, werr
		}
		created = true
	}
	st, err := os.Lstat(path)
	if err != nil {
		return created, err
	}
	if !st.Mode().IsRegular() {
		return created, fmt.Errorf("%s is not a regular file", path)
	}
	if os.Geteuid() == 0 {
		if err := os.Lchown(path, 0, gid); err != nil {
			return created, err
		}
	}
	return created, os.Chmod(path, 0o640)
}

// Key reads the key file and re-reads it when it changes.
type Key struct {
	Path string

	mu      sync.Mutex
	key     []byte
	mtime   time.Time
	checked time.Time
}

// Get returns the key (nil if missing or too short).
func (k *Key) Get() []byte {
	if k == nil || k.Path == "" {
		return nil
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if time.Since(k.checked) < time.Minute && k.key != nil {
		return k.key
	}
	k.checked = time.Now()
	st, err := os.Stat(k.Path)
	if err != nil {
		k.key = nil
		return nil
	}
	if st.ModTime().Equal(k.mtime) && k.key != nil {
		return k.key
	}
	b, err := os.ReadFile(k.Path)
	if err != nil {
		k.key = nil
		return nil
	}
	v := []byte(strings.TrimSpace(string(b)))
	if len(v) < 32 {
		k.key = nil
		return nil
	}
	k.key, k.mtime = v, st.ModTime()
	return k.key
}
