package jwt

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSignVerify(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	now := time.Unix(1795850000, 0)
	tok, err := Sign(key, New("alice", []string{"users", "administrators"}, now))
	if err != nil {
		t.Fatal(err)
	}
	// independent check the way golang-jwt/FileBrowser does it
	p := strings.Split(tok, ".")
	m := hmac.New(sha256.New, key)
	m.Write([]byte(p[0] + "." + p[1]))
	if base64.RawURLEncoding.EncodeToString(m.Sum(nil)) != p[2] {
		t.Fatal("signature")
	}
	var claims map[string]any
	body, _ := base64.RawURLEncoding.DecodeString(p[1])
	json.Unmarshal(body, &claims)
	if claims["sub"] != "alice" || claims["exp"].(float64) != float64(now.Unix()+300) || len(claims["groups"].([]any)) != 2 {
		t.Fatalf("claims %v", claims)
	}
	if _, err := Verify(key, tok, now.Add(299*time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(key, tok, now.Add(5*time.Minute)); err == nil {
		t.Fatal("expired token accepted")
	}
	if _, err := Verify([]byte("x"+string(key[1:])), tok, now); err == nil {
		t.Fatal("wrong key accepted")
	}
	if _, err := Sign([]byte("short"), New("x", nil, now)); err == nil {
		t.Fatal("short key accepted")
	}
}

func TestEnsureKey(t *testing.T) {
	p := filepath.Join(t.TempDir(), "jwt.key")
	created, err := EnsureKey(p, "nogroup-does-not-exist")
	if err != nil || !created {
		t.Fatal(err)
	}
	st, _ := os.Stat(p)
	k := &Key{Path: p}
	if st.Mode().Perm() != 0o640 || len(k.Get()) != 64 {
		t.Fatalf("key file %v %d", st.Mode(), len(k.Get()))
	}
	before := string(k.Get())
	if created, _ := EnsureKey(p, ""); created {
		t.Fatal("existing key replaced")
	}
	if string((&Key{Path: p}).Get()) != before {
		t.Fatal("key changed")
	}
	os.Symlink(p, p+".link")
	if _, err := EnsureKey(p+".link", ""); err == nil {
		t.Fatal("symlink accepted")
	}
}
