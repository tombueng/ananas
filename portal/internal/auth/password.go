// Package auth checks system passwords (/etc/shadow), group membership,
// manages web sessions and rate-limits failed logins.
package auth

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"os"
	"regexp"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/GehirnInc/crypt/sha256_crypt"
	"github.com/GehirnInc/crypt/sha512_crypt"
	"github.com/openwall/yescrypt-go"

	"nasportal/internal/model"
)

// ErrBadCredentials is returned for unknown users and wrong passwords alike.
var ErrBadCredentials = model.Errorf(model.KindDenied, "invalid username or password")

// usernameRe accepts typical Debian account names; never ':' or newline.
var usernameRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.@-]{0,63}$`)

// ValidUsername reports whether s can be looked up safely.
func ValidUsername(s string) bool { return usernameRe.MatchString(s) }

// Files gives access to passwd, shadow and group content.
type Files interface {
	ReadFile(name string) ([]byte, error)
}

// OSFiles reads the real system files.
type OSFiles struct{}

func (OSFiles) ReadFile(name string) ([]byte, error) { return os.ReadFile("/etc/" + name) }

// MapFiles serves fixed content (tests, mock mode).
type MapFiles map[string][]byte

func (m MapFiles) ReadFile(name string) ([]byte, error) {
	if b, ok := m[name]; ok {
		return b, nil
	}
	return nil, os.ErrNotExist
}

// hashMu serialises hashing: yescrypt needs ~16 MiB per run on Debian's
// default cost, and the box has only two cores.
var hashMu sync.Mutex

// dummyHash is the fallback dummy when shadow has no supported hash.
const dummyHash = "$6$rounds=5000$nasportaldummy$0sIBMYE8xL1cJr0KxqVv3nO4XzCkS6eSU0SdxFWRYWk4YdrxeWXgfXqD9eM1Ua1Z7Ra2T4O1ntCVwYr/qCTdC."

var (
	dummyMu    sync.Mutex
	dummyCache = map[string]string{} // setting (algorithm + cost) -> dummy hash
)

// hashSetting returns the part of a crypt hash that fixes algorithm and
// cost, without salt and hash: "$y$j9T", "$6$rounds=5000" or "$6".
func hashSetting(h string) string {
	parts := strings.Split(h, "$")
	if len(parts) < 4 || parts[0] != "" {
		return ""
	}
	switch parts[1] {
	case "y":
		return "$y$" + parts[2]
	case "5", "6":
		if strings.HasPrefix(parts[2], "rounds=") {
			return "$" + parts[1] + "$" + parts[2]
		}
		return "$" + parts[1]
	}
	return ""
}

// dummyFor returns a hash with the same algorithm and cost as template,
// so that checking it takes as long as checking a real password.
func dummyFor(template string) string {
	setting := hashSetting(template)
	if setting == "" {
		return dummyHash
	}
	dummyMu.Lock()
	defer dummyMu.Unlock()
	if d, ok := dummyCache[setting]; ok {
		return d
	}
	pw := []byte(RandomToken(18))
	var d string
	switch {
	case strings.HasPrefix(setting, "$y$"):
		// salt "nasportaldummy" in yescrypt's base64 alphabet
		out, err := yescrypt.Hash(pw, []byte(setting+"$"+"PPZZQ1nZPpa5QsV/Nq3/$"))
		if err == nil {
			d = string(out)
		}
	case strings.HasPrefix(setting, "$6"):
		d, _ = sha512_crypt.New().Generate(pw, []byte(setting+"$nasportaldummy"))
	case strings.HasPrefix(setting, "$5"):
		d, _ = sha256_crypt.New().Generate(pw, []byte(setting+"$nasportaldummy"))
	}
	if d == "" {
		d = dummyHash
	}
	dummyCache[setting] = d
	return d
}

// templateHash finds a real hash in shadow to model the dummy on.
func templateHash(shadow []byte) string {
	for _, line := range bytes.Split(shadow, []byte("\n")) {
		f := strings.SplitN(string(line), ":", 3)
		if len(f) >= 2 && SupportedHash(f[1]) {
			return f[1]
		}
	}
	return dummyHash
}

// ShadowEntry are the fields of a shadow line that decide about a login.
type ShadowEntry struct {
	Hash    string
	Locked  bool // "!" or "*" in front of (or instead of) the hash
	Expired bool // field 8 (account expiry) set and reached – like `usermod -e 1`
}

// LookupShadowEntry parses the shadow line of user; the rule matches
// accounts.locked().
func LookupShadowEntry(data []byte, user string, now time.Time) (ShadowEntry, bool) {
	for _, line := range bytes.Split(data, []byte("\n")) {
		f := strings.Split(string(line), ":")
		if len(f) < 2 || f[0] != user {
			continue
		}
		e := ShadowEntry{Hash: f[1]}
		e.Locked = strings.HasPrefix(f[1], "!") || strings.HasPrefix(f[1], "*")
		if len(f) >= 8 && f[7] != "" {
			if exp, err := strconv.ParseInt(f[7], 10, 64); err == nil && exp <= now.Unix()/86400 {
				e.Expired = true
			}
		}
		return e, true
	}
	return ShadowEntry{}, false
}

// Authenticate verifies user/password against shadow and returns the
// account with all its groups. Group policy is enforced by the caller.
// Unknown, locked and expired accounts get the same answer and take the
// same time as a wrong password.
func Authenticate(f Files, user, password string) (model.Account, error) {
	shadow, err := f.ReadFile("shadow")
	if err != nil {
		return model.Account{}, model.Errorf(model.KindUnavailable, "cannot read shadow database: %v", err)
	}
	reject := func(hash string) (model.Account, error) {
		if !SupportedHash(hash) {
			hash = dummyFor(templateHash(shadow))
		}
		VerifyPassword(hash, password) // result ignored: only for equal timing
		return model.Account{}, ErrBadCredentials
	}
	if !ValidUsername(user) || len(password) == 0 || len(password) > 1024 {
		return reject("")
	}
	now := time.Now()
	e, ok := LookupShadowEntry(shadow, user, now)
	if !ok && strings.ToLower(user) != user {
		// the case of the user name does not matter ("Alice" -> "alice")
		if e2, ok2 := LookupShadowEntry(shadow, strings.ToLower(user), now); ok2 {
			user, e, ok = strings.ToLower(user), e2, true
		}
	}
	switch {
	case !ok:
		return reject("")
	case e.Locked || e.Expired:
		return reject(strings.TrimLeft(e.Hash, "!*"))
	}
	if !VerifyPassword(e.Hash, password) {
		return model.Account{}, ErrBadCredentials
	}
	passwd, _ := f.ReadFile("passwd")
	group, _ := f.ReadFile("group")
	return model.Account{User: user, UID: UserUID(passwd, user), Groups: UserGroups(passwd, group, user)}, nil
}

// AccountStatus reports whether an account still may use the portal
// (sessions are checked against it).
func AccountStatus(f Files, user string, now time.Time) (model.AccountStatus, error) {
	st := model.AccountStatus{User: user, Groups: []string{}}
	if !ValidUsername(user) {
		return st, nil
	}
	shadow, err := f.ReadFile("shadow")
	if err != nil {
		return st, model.Errorf(model.KindUnavailable, "cannot read shadow database: %v", err)
	}
	e, ok := LookupShadowEntry(shadow, user, now)
	if !ok {
		return st, nil
	}
	st.Exists, st.Locked, st.Expired = true, e.Locked, e.Expired
	passwd, _ := f.ReadFile("passwd")
	group, _ := f.ReadFile("group")
	st.Groups = UserGroups(passwd, group, user)
	st.UID = UserUID(passwd, user)
	st.Name = FullName(passwd, user)
	st.PwFP = Fingerprint("pw", e.Hash)
	return st, nil
}

// Fingerprint is a short, one-way fingerprint of a secret value (password
// hash, TOTP secret) for change detection: 128 bits of SHA-256 over a fixed
// prefix, the kind and the value, hex-encoded.
func Fingerprint(kind, value string) string {
	sum := sha256.Sum256([]byte("nasportal-fingerprint\x00" + kind + "\x00" + value))
	return hex.EncodeToString(sum[:16])
}

// FullName returns the full name from the GECOS field of user in passwd
// (the part before the first comma; "" if none).
func FullName(passwd []byte, user string) string {
	for _, line := range bytes.Split(passwd, []byte("\n")) {
		f := strings.Split(string(line), ":")
		if len(f) >= 5 && f[0] == user {
			name, _, _ := strings.Cut(f[4], ",")
			return strings.TrimSpace(name)
		}
	}
	return ""
}

// LookupShadow returns the password hash field for user.
func LookupShadow(data []byte, user string) (string, bool) {
	for _, line := range bytes.Split(data, []byte("\n")) {
		f := strings.SplitN(string(line), ":", 3)
		if len(f) >= 2 && f[0] == user {
			return f[1], true
		}
	}
	return "", false
}

// SupportedHash reports whether VerifyPassword understands the hash format.
func SupportedHash(hash string) bool {
	return strings.HasPrefix(hash, "$6$") || strings.HasPrefix(hash, "$5$") || strings.HasPrefix(hash, "$y$")
}

// VerifyPassword checks a crypt(3) hash. Supported: sha512-crypt ($6$),
// sha256-crypt ($5$) and yescrypt ($y$, the Debian default). Locked ("!", "*")
// and empty hashes never match; legacy MD5/DES hashes are rejected.
func VerifyPassword(hash, password string) bool {
	if hash == "" || hash[0] == '!' || hash[0] == '*' {
		return false
	}
	hashMu.Lock()
	defer hashMu.Unlock()
	switch {
	case strings.HasPrefix(hash, "$y$"):
		out, err := yescrypt.Hash([]byte(password), []byte(hash))
		// yescrypt allocates N*r*128 bytes; give it back right away so the
		// resident set stays small on the NAS.
		defer debug.FreeOSMemory()
		if err != nil {
			return false
		}
		return subtle.ConstantTimeCompare(out, []byte(hash)) == 1
	case strings.HasPrefix(hash, "$6$"):
		return verifyGenerated(sha512_crypt.New().Generate, hash, password)
	case strings.HasPrefix(hash, "$5$"):
		return verifyGenerated(sha256_crypt.New().Generate, hash, password)
	}
	return false
}

// verifyGenerated re-hashes with the stored setting and compares in constant
// time. (The library's own Verify mis-parses "rounds=" for sha256-crypt.)
func verifyGenerated(gen func(key, salt []byte) (string, error), hash, password string) bool {
	i := strings.LastIndexByte(hash, '$')
	if i < 3 {
		return false
	}
	out, err := gen([]byte(password), []byte(hash[:i]))
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(out), []byte(hash)) == 1
}

// HashSHA512 creates a $6$ hash (used for mock accounts and tests).
func HashSHA512(password, salt string) (string, error) {
	return sha512_crypt.New().Generate([]byte(password), []byte("$6$"+salt))
}

// UserGroups returns the primary and supplementary groups of user.
func UserGroups(passwd, group []byte, user string) []string {
	primary := -1
	for _, line := range bytes.Split(passwd, []byte("\n")) {
		f := strings.Split(string(line), ":")
		if len(f) >= 4 && f[0] == user {
			if gid, err := strconv.Atoi(f[3]); err == nil {
				primary = gid
			}
			break
		}
	}
	var out []string
	for _, line := range bytes.Split(group, []byte("\n")) {
		f := strings.Split(string(line), ":")
		if len(f) < 4 {
			continue
		}
		gid, _ := strconv.Atoi(f[2])
		member := gid == primary && primary >= 0
		if !member {
			for _, m := range strings.Split(f[3], ",") {
				if strings.TrimSpace(m) == user {
					member = true
					break
				}
			}
		}
		if member {
			out = append(out, f[0])
		}
	}
	return out
}

// UserUID returns the UID of user from passwd content (0 if not found or not a number).
func UserUID(passwd []byte, user string) int {
	for _, line := range bytes.Split(passwd, []byte("\n")) {
		f := strings.Split(string(line), ":")
		if len(f) >= 3 && f[0] == user {
			if uid, err := strconv.Atoi(f[2]); err == nil && uid > 0 {
				return uid
			}
			return 0
		}
	}
	return 0
}

// RegularUID reports whether uid belongs to a regular account (1000-59999, as in internal/accounts;
// Debian hands out 60000 and up to system accounts).
func RegularUID(uid int) bool { return uid >= 1000 && uid < 60000 }

// InAnyGroup reports whether one of groups is in allowed.
func InAnyGroup(groups, allowed []string) bool {
	for _, g := range groups {
		for _, a := range allowed {
			if g == a {
				return true
			}
		}
	}
	return false
}

// ErrNotAdmin is returned when the password is right but the group is not.
var ErrNotAdmin = errors.New("user is not member of an admin group")
