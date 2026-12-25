// Package totp implements time-based one-time passwords (RFC 6238 with
// HMAC-SHA1, 30-second steps, 6 digits), recovery codes and the QR code
// for authenticator apps. The secrets are kept by the root helper only
// (see Store); the web process never sees them except once while setting
// up, inside the otpauth URI shown to the user.
package totp

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"

	"rsc.io/qr"
)

const (
	Period  = 30 // seconds per step
	Digits  = 6
	Window  = 1 // steps accepted before and after the current one
	keySize = 20
)

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewSecret returns 160 random bits (the size RFC 4226 recommends).
func NewSecret() []byte {
	b := make([]byte, keySize)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b
}

// EncodeSecret gives the base32 form used by authenticator apps.
func EncodeSecret(b []byte) string { return b32.EncodeToString(b) }

// DecodeSecret parses base32 (case and spaces ignored).
func DecodeSecret(s string) ([]byte, error) {
	s = strings.ToUpper(strings.ReplaceAll(s, " ", ""))
	return b32.DecodeString(strings.TrimRight(s, "="))
}

// HOTP computes RFC 4226 with the given number of digits.
func HOTP(secret []byte, counter uint64, digits int) string {
	m := hmac.New(sha1.New, secret)
	var c [8]byte
	binary.BigEndian.PutUint64(c[:], counter)
	m.Write(c[:])
	sum := m.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	v := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	mod := uint32(1)
	for i := 0; i < digits; i++ {
		mod *= 10
	}
	return fmt.Sprintf("%0*d", digits, v%mod)
}

// Step returns the time step of a Unix time.
func Step(unix int64) int64 { return unix / Period }

// Code returns the 6-digit code of a step.
func Code(secret []byte, step int64) string { return HOTP(secret, uint64(step), Digits) }

// NormalizeCode removes spaces and dashes.
func NormalizeCode(code string) string {
	return strings.Map(func(r rune) rune {
		if r == ' ' || r == '-' || r == '\t' {
			return -1
		}
		return r
	}, code)
}

// IsCodeFormat reports whether code looks like a TOTP code (6 digits).
func IsCodeFormat(code string) bool {
	if len(code) != Digits {
		return false
	}
	for _, r := range code {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// Verify checks code against the steps around now. Steps up to lastStep
// are refused (a code is valid only once). It returns the matching step.
func Verify(secret []byte, code string, now int64, lastStep int64) (int64, bool) {
	code = NormalizeCode(code)
	if !IsCodeFormat(code) {
		return 0, false
	}
	cur := Step(now)
	var found int64
	ok := 0
	for s := cur - Window; s <= cur+Window; s++ {
		// compare every candidate to keep the timing independent of the match
		match := subtle.ConstantTimeCompare([]byte(Code(secret, s)), []byte(code))
		if match == 1 && s > lastStep && ok == 0 {
			found, ok = s, 1
		}
	}
	return found, ok == 1
}

// URI builds the otpauth:// URI for authenticator apps.
func URI(issuer, account string, secret []byte) string {
	label := url.PathEscape(issuer) + ":" + url.PathEscape(account)
	q := url.Values{}
	q.Set("secret", EncodeSecret(secret))
	q.Set("issuer", issuer)
	q.Set("algorithm", "SHA1")
	q.Set("digits", fmt.Sprint(Digits))
	q.Set("period", fmt.Sprint(Period))
	return "otpauth://totp/" + label + "?" + q.Encode()
}

// ---------------- recovery codes ----------------

const recoveryAlphabet = "abcdefghjkmnpqrstuvwxyz23456789" // no 0/o, 1/l/i

// NewRecoveryCodes returns n codes like "k7m2q-x9wfa" (about 49 bits each).
func NewRecoveryCodes(n int) []string {
	out := make([]string, n)
	buf := make([]byte, 10)
	for i := range out {
		if _, err := rand.Read(buf); err != nil {
			panic(err)
		}
		var b strings.Builder
		for j, c := range buf {
			if j == 5 {
				b.WriteByte('-')
			}
			b.WriteByte(recoveryAlphabet[int(c)%len(recoveryAlphabet)])
		}
		out[i] = b.String()
	}
	return out
}

// NormalizeRecovery lower-cases and strips separators.
func NormalizeRecovery(code string) string { return strings.ToLower(NormalizeCode(code)) }

// HashRecovery hashes a recovery code with the per-user salt.
func HashRecovery(salt, code string) string {
	h := sha256.Sum256([]byte(salt + "\x00" + NormalizeRecovery(code)))
	return hex.EncodeToString(h[:])
}

// ---------------- QR code ----------------

// QRSVG renders text as a QR code (error correction M) in SVG, drawn as a
// single path with a quiet zone of 4 modules. Sizing is left to CSS.
func QRSVG(text string) (string, error) {
	c, err := qr.Encode(text, qr.M)
	if err != nil {
		return "", err
	}
	const quiet = 4
	n := c.Size + 2*quiet
	var p strings.Builder
	for y := 0; y < c.Size; y++ {
		for x := 0; x < c.Size; {
			if !c.Black(x, y) {
				x++
				continue
			}
			start := x
			for x < c.Size && c.Black(x, y) {
				x++
			}
			fmt.Fprintf(&p, "M%d %dh%dv1h-%dz", start+quiet, y+quiet, x-start, x-start)
		}
	}
	return fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" shape-rendering="crispEdges" role="img" aria-label="QR-Code">`+
		`<rect width="%d" height="%d" fill="#fff"/><path fill="#000" d="%s"/></svg>`, n, n, n, n, p.String()), nil
}
