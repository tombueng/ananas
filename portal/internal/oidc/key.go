package oidc

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"os"
	"path/filepath"
	"syscall"
)

// KeyBits is the size of the generated RSA signing key.
const KeyBits = 2048

// Key is the RS256 signing key with its key ID.
type Key struct {
	Private *rsa.PrivateKey
	ID      string // RFC 7638 JWK thumbprint
}

// LoadOrCreateKey reads the PEM key at path or, if the file does not exist,
// creates a new 2048-bit RSA key there (mode 0600, never through a symlink).
// An existing file that others may read is tightened to 0600.
func LoadOrCreateKey(path string) (*Key, bool, error) {
	data, err := readKeyFile(path)
	if errors.Is(err, os.ErrNotExist) {
		k, err := createKey(path)
		return k, err == nil, err
	}
	if err != nil {
		return nil, false, err
	}
	k, err := parseKey(data)
	if err != nil {
		return nil, false, fmt.Errorf("%s: %w", path, err)
	}
	return k, false, nil
}

func readKeyFile(path string) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	if st.Mode().Perm()&0o077 != 0 {
		if err := f.Chmod(0o600); err != nil {
			return nil, fmt.Errorf("%s is readable by others and cannot be fixed: %w", path, err)
		}
	}
	return io.ReadAll(io.LimitReader(f, 64<<10))
}

func createKey(path string) (*Key, error) {
	pk, err := rsa.GenerateKey(rand.Reader, KeyBits)
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(pk)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	werr := pem.Encode(f, &pem.Block{Type: "PRIVATE KEY", Bytes: der})
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		os.Remove(path)
		return nil, werr
	}
	return newKey(pk), nil
}

func parseKey(data []byte) (*Key, error) {
	b, _ := pem.Decode(data)
	if b == nil {
		return nil, errors.New("no PEM data")
	}
	var pk *rsa.PrivateKey
	switch b.Type {
	case "PRIVATE KEY":
		k, err := x509.ParsePKCS8PrivateKey(b.Bytes)
		if err != nil {
			return nil, err
		}
		var ok bool
		if pk, ok = k.(*rsa.PrivateKey); !ok {
			return nil, errors.New("not an RSA key")
		}
	case "RSA PRIVATE KEY":
		k, err := x509.ParsePKCS1PrivateKey(b.Bytes)
		if err != nil {
			return nil, err
		}
		pk = k
	default:
		return nil, fmt.Errorf("unexpected PEM block %q", b.Type)
	}
	if pk.N.BitLen() < KeyBits {
		return nil, fmt.Errorf("RSA key has %d bits, at least %d needed", pk.N.BitLen(), KeyBits)
	}
	if err := pk.Validate(); err != nil {
		return nil, err
	}
	return newKey(pk), nil
}

func newKey(pk *rsa.PrivateKey) *Key {
	pk.Precompute()
	return &Key{Private: pk, ID: Thumbprint(&pk.PublicKey)}
}

// JWK is a public RSA key in JWK form.
type JWK struct {
	Kty string `json:"kty"`
	Use string `json:"use,omitempty"`
	Alg string `json:"alg,omitempty"`
	Kid string `json:"kid,omitempty"`
	N   string `json:"n"`
	E   string `json:"e"`
}

// PublicJWK returns the JWK published in the JWKS.
func (k *Key) PublicJWK() JWK {
	pub := &k.Private.PublicKey
	return JWK{Kty: "RSA", Use: "sig", Alg: "RS256", Kid: k.ID, N: b64.EncodeToString(pub.N.Bytes()),
		E: b64.EncodeToString(big.NewInt(int64(pub.E)).Bytes())}
}

// Thumbprint is the RFC 7638 SHA-256 thumbprint of an RSA public key.
func Thumbprint(pub *rsa.PublicKey) string {
	// members in lexicographic order, no white space (RFC 7638 section 3)
	m, _ := json.Marshal(struct {
		E   string `json:"e"`
		Kty string `json:"kty"`
		N   string `json:"n"`
	}{b64.EncodeToString(big.NewInt(int64(pub.E)).Bytes()), "RSA", b64.EncodeToString(pub.N.Bytes())})
	sum := sha256.Sum256(m)
	return b64.EncodeToString(sum[:])
}

// Sign returns a compact JWS (RS256) over claims with the key ID in the header.
func (k *Key) Sign(claims any) (string, error) {
	hdr, err := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT", "kid": k.ID})
	if err != nil {
		return "", err
	}
	body, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	in := b64.EncodeToString(hdr) + "." + b64.EncodeToString(body)
	sum := sha256.Sum256([]byte(in))
	sig, err := rsa.SignPKCS1v15(rand.Reader, k.Private, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return in + "." + b64.EncodeToString(sig), nil
}
