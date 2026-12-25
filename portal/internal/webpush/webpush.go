// Package webpush sends Web Push messages (RFC 8030) with message encryption
// per RFC 8291 (aes128gcm, RFC 8188) and VAPID authentication per RFC 8292
// (JWT ES256). Standard library only. The subscription (endpoint, p256dh,
// auth) comes from the browser's PushSubscription; the server key pair is a
// P-256 key kept in a PEM file.
package webpush

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// MaxPayload is the largest message (plain text) we encrypt; push services
// accept 4096 bytes of body, of which header, tag and delimiter use 103.
const MaxPayload = 3800

var b64 = base64.RawURLEncoding

// Subscription is what the browser gives out (PushSubscription.toJSON()).
type Subscription struct {
	Endpoint string `json:"endpoint"`
	P256dh   string `json:"p256dh"` // client public key, base64url, 65 bytes
	Auth     string `json:"auth"`   // 16 random bytes, base64url
}

// ErrGone: the push service says the subscription does not exist any more
// (404, 410). The caller deletes it.
var ErrGone = errors.New("subscription is gone")

// ---------------- keys ----------------

// GenerateKey makes a VAPID key pair.
func GenerateKey() (*ecdsa.PrivateKey, error) {
	return ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
}

// EncodeKey writes the private key as PEM ("EC PRIVATE KEY").
func EncodeKey(k *ecdsa.PrivateKey) ([]byte, error) {
	der, err := x509.MarshalECPrivateKey(k)
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}), nil
}

// ParseKey reads the PEM written by EncodeKey; only P-256 is accepted.
func ParseKey(b []byte) (*ecdsa.PrivateKey, error) {
	blk, _ := pem.Decode(b)
	if blk == nil {
		return nil, errors.New("no PEM block in the key file")
	}
	k, err := x509.ParseECPrivateKey(blk.Bytes)
	if err != nil {
		return nil, fmt.Errorf("key file: %w", err)
	}
	if k.Curve != elliptic.P256() {
		return nil, errors.New("key file: the key is not P-256")
	}
	return k, nil
}

// PublicKey is the uncompressed public point, base64url: the
// applicationServerKey of the browser and the k= of the VAPID header.
func PublicKey(k *ecdsa.PrivateKey) string {
	pub, err := k.PublicKey.ECDH()
	if err != nil {
		return ""
	}
	return b64.EncodeToString(pub.Bytes())
}

// ---------------- encryption (RFC 8291) ----------------

// Encrypt returns the body of the push request. rnd supplies the ephemeral
// key and the salt (crypto/rand in production, fixed in tests).
func Encrypt(sub Subscription, payload []byte, rnd io.Reader) ([]byte, error) {
	if len(payload) == 0 || len(payload) > MaxPayload {
		return nil, fmt.Errorf("payload must have 1 to %d bytes", MaxPayload)
	}
	uaPub, err := b64.DecodeString(strings.TrimRight(sub.P256dh, "="))
	if err != nil {
		return nil, errors.New("p256dh is not base64url")
	}
	authSecret, err := b64.DecodeString(strings.TrimRight(sub.Auth, "="))
	if err != nil || len(authSecret) != 16 {
		return nil, errors.New("auth must be 16 bytes (base64url)")
	}
	curve := ecdh.P256()
	uaKey, err := curve.NewPublicKey(uaPub)
	if err != nil {
		return nil, errors.New("p256dh is not a P-256 point")
	}
	asKey, err := curve.GenerateKey(rnd)
	if err != nil {
		return nil, err
	}
	salt := make([]byte, 16)
	if _, err := io.ReadFull(rnd, salt); err != nil {
		return nil, err
	}
	return encryptWith(asKey, uaKey, authSecret, salt, payload)
}

func encryptWith(asKey *ecdh.PrivateKey, uaKey *ecdh.PublicKey, authSecret, salt, payload []byte) ([]byte, error) {
	secret, err := asKey.ECDH(uaKey)
	if err != nil {
		return nil, err
	}
	asPub := asKey.PublicKey().Bytes()
	prkKey, err := hkdf.Extract(sha256.New, secret, authSecret)
	if err != nil {
		return nil, err
	}
	keyInfo := append(append([]byte("WebPush: info\x00"), uaKey.Bytes()...), asPub...)
	ikm, err := hkdf.Expand(sha256.New, prkKey, string(keyInfo), 32)
	if err != nil {
		return nil, err
	}
	prk, err := hkdf.Extract(sha256.New, ikm, salt)
	if err != nil {
		return nil, err
	}
	cek, err := hkdf.Expand(sha256.New, prk, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}
	nonce, err := hkdf.Expand(sha256.New, prk, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}
	blk, err := aes.NewCipher([]byte(cek))
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(blk)
	if err != nil {
		return nil, err
	}
	// one record: data, then the delimiter 0x02 of the last record
	plain := append(append([]byte{}, payload...), 0x02)
	const rs = 4096
	var out bytes.Buffer
	out.Write(salt)
	out.Write([]byte{0, 0, rs >> 8, rs & 0xff}) // record size, 4 bytes
	out.WriteByte(byte(len(asPub)))
	out.Write(asPub)
	out.Write(gcm.Seal(nil, []byte(nonce), plain, nil))
	return out.Bytes(), nil
}

// Decrypt is the browser's side (for tests): it opens a body made by Encrypt.
func Decrypt(body []byte, uaKey *ecdh.PrivateKey, authSecret []byte) ([]byte, error) {
	if len(body) < 16+4+1 {
		return nil, errors.New("body too short")
	}
	salt := body[:16]
	idLen := int(body[20])
	if len(body) < 21+idLen+17 {
		return nil, errors.New("body too short")
	}
	asPub, err := ecdh.P256().NewPublicKey(body[21 : 21+idLen])
	if err != nil {
		return nil, err
	}
	secret, err := uaKey.ECDH(asPub)
	if err != nil {
		return nil, err
	}
	prkKey, _ := hkdf.Extract(sha256.New, secret, authSecret)
	keyInfo := append(append([]byte("WebPush: info\x00"), uaKey.PublicKey().Bytes()...), asPub.Bytes()...)
	ikm, _ := hkdf.Expand(sha256.New, prkKey, string(keyInfo), 32)
	prk, _ := hkdf.Extract(sha256.New, ikm, salt)
	cek, _ := hkdf.Expand(sha256.New, prk, "Content-Encoding: aes128gcm\x00", 16)
	nonce, _ := hkdf.Expand(sha256.New, prk, "Content-Encoding: nonce\x00", 12)
	blk, err := aes.NewCipher([]byte(cek))
	if err != nil {
		return nil, err
	}
	gcm, _ := cipher.NewGCM(blk)
	plain, err := gcm.Open(nil, []byte(nonce), body[21+idLen:], nil)
	if err != nil {
		return nil, err
	}
	i := bytes.LastIndexByte(plain, 0x02)
	if i < 0 {
		return nil, errors.New("no record delimiter")
	}
	return plain[:i], nil
}

// ---------------- VAPID (RFC 8292) ----------------

// VAPIDHeader returns the Authorization header value for a push service at
// endpoint: the JWT is valid for 12 hours and names the origin of the
// endpoint as audience.
func VAPIDHeader(key *ecdsa.PrivateKey, subject, endpoint string, now time.Time) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", errors.New("bad endpoint")
	}
	head, _ := json.Marshal(map[string]string{"typ": "JWT", "alg": "ES256"})
	claims, _ := json.Marshal(map[string]any{"aud": u.Scheme + "://" + u.Host, "exp": now.Add(12 * time.Hour).Unix(), "sub": subject})
	signing := b64.EncodeToString(head) + "." + b64.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signing))
	r, s, err := ecdsa.Sign(rand.Reader, key, sum[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return "vapid t=" + signing + "." + b64.EncodeToString(sig) + ", k=" + PublicKey(key), nil
}

// VerifyVAPID checks a header made by VAPIDHeader (tests and a fake push
// service): signature, audience and expiry. It returns the claims.
func VerifyVAPID(header, endpoint string, now time.Time) (map[string]any, error) {
	rest, ok := strings.CutPrefix(header, "vapid ")
	if !ok {
		return nil, errors.New("not a vapid header")
	}
	var t, k string
	for _, p := range strings.Split(rest, ",") {
		p = strings.TrimSpace(p)
		if v, ok := strings.CutPrefix(p, "t="); ok {
			t = v
		}
		if v, ok := strings.CutPrefix(p, "k="); ok {
			k = v
		}
	}
	parts := strings.Split(t, ".")
	if len(parts) != 3 {
		return nil, errors.New("bad token")
	}
	pubB, err := b64.DecodeString(k)
	if err != nil {
		return nil, err
	}
	pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), pubB)
	if err != nil {
		return nil, errors.New("bad public key")
	}
	sig, err := b64.DecodeString(parts[2])
	if err != nil || len(sig) != 64 {
		return nil, errors.New("bad signature")
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !ecdsa.Verify(pub, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		return nil, errors.New("signature does not verify")
	}
	raw, err := b64.DecodeString(parts[1])
	if err != nil {
		return nil, err
	}
	var claims map[string]any
	if err := json.Unmarshal(raw, &claims); err != nil {
		return nil, err
	}
	u, _ := url.Parse(endpoint)
	if claims["aud"] != u.Scheme+"://"+u.Host {
		return nil, errors.New("wrong audience")
	}
	if exp, _ := claims["exp"].(float64); int64(exp) < now.Unix() || int64(exp) > now.Add(24*time.Hour).Unix() {
		return nil, errors.New("bad expiry")
	}
	return claims, nil
}

// ---------------- sending ----------------

// Sender posts messages to push services.
type Sender struct {
	Key     *ecdsa.PrivateKey
	Subject string // "mailto:..." or "https://..."
	TTL     time.Duration
	// Client overrides the HTTP client (tests, demo). The default client
	// refuses redirects and connections to private or local addresses.
	Client *http.Client
	Now    func() time.Time
	Rand   io.Reader
}

// Urgency values of RFC 8030.
const (
	UrgencyNormal = "normal"
	UrgencyHigh   = "high"
	UrgencyLow    = "low"
)

// ValidEndpoint checks an endpoint from a browser: https, a host name or a
// public IP, no credentials, no local address. (The connection itself is
// checked again at dial time, see safeClient.)
func ValidEndpoint(ep string) error {
	if len(ep) > 1024 {
		return errors.New("endpoint too long")
	}
	u, err := url.Parse(ep)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" {
		return errors.New("endpoint must be an https URL")
	}
	h := u.Hostname()
	if h == "localhost" || strings.HasSuffix(h, ".localhost") || strings.HasSuffix(h, ".local") || strings.HasSuffix(h, ".internal") || !strings.Contains(h, ".") && net.ParseIP(h) == nil {
		return errors.New("endpoint host is not a public name")
	}
	if ip := net.ParseIP(h); ip != nil && !publicIP(ip) {
		return errors.New("endpoint is a local address")
	}
	return nil
}

func publicIP(ip net.IP) bool {
	return !(ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() ||
		ip.IsInterfaceLocalMulticast() || ip.Equal(net.IPv4bcast) || isCGNAT(ip))
}

func isCGNAT(ip net.IP) bool {
	v4 := ip.To4()
	return v4 != nil && v4[0] == 100 && v4[1]&0xc0 == 64
}

func safeClient() *http.Client {
	d := &net.Dialer{Timeout: 10 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		if ip := net.ParseIP(host); ip == nil || !publicIP(ip) {
			return errors.New("refusing to connect to a non-public address")
		}
		return nil
	}}
	return &http.Client{
		Timeout:       20 * time.Second,
		Transport:     &http.Transport{DialContext: d.DialContext, TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: 15 * time.Second, DisableKeepAlives: true, Proxy: nil},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// Send encrypts payload for sub and posts it. A 404 or 410 answer returns
// ErrGone; other non-2xx answers return an error with the status code (never
// the endpoint, it is a secret URL).
func (s *Sender) Send(ctx context.Context, sub Subscription, payload []byte, urgency string) error {
	rnd := s.Rand
	if rnd == nil {
		rnd = rand.Reader
	}
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	body, err := Encrypt(sub, payload, rnd)
	if err != nil {
		return err
	}
	auth, err := VAPIDHeader(s.Key, s.Subject, sub.Endpoint, now())
	if err != nil {
		return err
	}
	ttl := s.TTL
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sub.Endpoint, bytes.NewReader(body))
	if err != nil {
		return errors.New("bad endpoint")
	}
	req.Header.Set("Authorization", auth)
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("TTL", strconv.Itoa(int(ttl.Seconds())))
	if urgency != "" {
		req.Header.Set("Urgency", urgency)
	}
	cl := s.Client
	if cl == nil {
		cl = safeClient()
	}
	resp, err := cl.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // drops the URL
		}
		return &NetError{Err: err}
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return nil
	case resp.StatusCode == 404 || resp.StatusCode == 410:
		return ErrGone
	}
	return &StatusError{Code: resp.StatusCode}
}

// NetError: the push service could not be reached (without the URL).
type NetError struct{ Err error }

func (e *NetError) Error() string { return "push service: " + e.Err.Error() }
func (e *NetError) Unwrap() error { return e.Err }

// StatusError is a refusal of the push service (not 2xx, not 404/410).
type StatusError struct{ Code int }

func (e *StatusError) Error() string { return fmt.Sprintf("push service answered %d", e.Code) }
