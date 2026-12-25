package webauthn

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"errors"
	"math/big"
)

// COSE algorithm numbers the portal accepts.
const (
	AlgES256 = -7
	AlgEdDSA = -8
	AlgRS256 = -257
)

// pubKey is a parsed COSE public key.
type pubKey struct {
	alg int
	ec  *ecdsa.PublicKey
	ed  ed25519.PublicKey
	rsa *rsa.PublicKey
}

var errKey = errors.New("unsupported or malformed public key")

// parseCOSEKey parses a COSE_Key that must fill b completely.
func parseCOSEKey(b []byte) (*pubKey, error) {
	k, n, err := parseCOSEKeyPrefix(b)
	if err != nil {
		return nil, err
	}
	if n != len(b) {
		return nil, errKey
	}
	return k, nil
}

// parseCOSEKeyPrefix parses the COSE_Key at the start of b (the attested
// credential data is followed by optional extensions).
func parseCOSEKeyPrefix(b []byte) (*pubKey, int, error) {
	v, n, err := cborDecode(b)
	if err != nil {
		return nil, 0, err
	}
	m, ok := v.(map[any]any)
	if !ok {
		return nil, 0, errKey
	}
	geti := func(k int64) (int64, bool) { x, ok := m[k].(int64); return x, ok }
	getb := func(k int64) []byte { x, _ := m[k].([]byte); return x }
	kty, ok1 := geti(1)
	alg, ok2 := geti(3)
	if !ok1 || !ok2 {
		return nil, 0, errKey
	}
	k := &pubKey{alg: int(alg)}
	switch {
	case kty == 2 && alg == AlgES256:
		crv, _ := geti(-1)
		x, y := getb(-2), getb(-3)
		if crv != 1 || len(x) != 32 || len(y) != 32 {
			return nil, 0, errKey
		}
		pt := append([]byte{4}, append(append([]byte(nil), x...), y...)...)
		pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), pt) // rejects points off the curve
		if err != nil {
			return nil, 0, errKey
		}
		k.ec = pub
	case kty == 1 && alg == AlgEdDSA:
		crv, _ := geti(-1)
		x := getb(-2)
		if crv != 6 || len(x) != ed25519.PublicKeySize {
			return nil, 0, errKey
		}
		k.ed = ed25519.PublicKey(x)
	case kty == 3 && alg == AlgRS256:
		nb, eb := getb(-1), getb(-2)
		if len(nb) < 256 || len(nb) > 512 || len(eb) == 0 || len(eb) > 4 || nb[0] == 0 {
			return nil, 0, errKey
		}
		e := new(big.Int).SetBytes(eb)
		if !e.IsInt64() || e.Int64() < 3 || e.Int64()%2 == 0 {
			return nil, 0, errKey
		}
		k.rsa = &rsa.PublicKey{N: new(big.Int).SetBytes(nb), E: int(e.Int64())}
	default:
		return nil, 0, errKey
	}
	return k, n, nil
}

// verify checks sig over signed (authenticatorData || SHA-256(clientDataJSON)).
func (k *pubKey) verify(signed, sig []byte) bool {
	switch {
	case k.ec != nil:
		h := sha256.Sum256(signed)
		return ecdsa.VerifyASN1(k.ec, h[:], sig)
	case k.ed != nil:
		return ed25519.Verify(k.ed, signed, sig)
	case k.rsa != nil:
		h := sha256.Sum256(signed)
		return rsa.VerifyPKCS1v15(k.rsa, crypto.SHA256, h[:], sig) == nil
	}
	return false
}
