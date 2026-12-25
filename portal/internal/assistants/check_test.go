package assistants

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"strings"
	"testing"
	"time"
)

func codes(p Check) string {
	var c []string
	for _, x := range p.Problems {
		s := x.Code
		if x.Failure {
			s = "!" + s
		}
		c = append(c, s)
	}
	return strings.Join(c, ",")
}

func TestCheckCertificate(t *testing.T) {
	now := time.Now()
	k, err := NewTestChain([]string{"nas.example.org", "nas.local"}, now.Add(-time.Hour), now.Add(90*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	chain := string(k.CertPEM) + string(k.CAPEM)

	// all good: chain, matching key, trusted with the test CA
	p := CheckCertificate(chain, string(k.KeyPEM), "nas.example.org:5001", k.Roots(), now)
	if !p.OK || !p.Trusted || len(p.Problems) != 0 || len(p.Chain) != 2 || p.Certificate.Name != "nas.example.org" ||
		!strings.Contains(string(p.KeyPEM), "PRIVATE KEY") || strings.Count(string(p.CertPEM), "BEGIN CERTIFICATE") != 2 {
		t.Fatalf("gut: %s %+v", codes(p), p)
	}
	// key in the same text, wrong name, unknown CA (system roots)
	p = CheckCertificate(chain+string(k.KeyPEM), "", "[::1]:5001", nil, now)
	if !p.OK || p.Trusted || codes(p) != "nicht_vertrauenswuerdig,name_fehlt" {
		t.Fatalf("name/ca: %s", codes(p))
	}
	// wrong key
	other, _ := NewTestChain([]string{"x.example"}, now.Add(-time.Hour), now.Add(time.Hour*24*90))
	p = CheckCertificate(chain, string(other.KeyPEM), "", k.Roots(), now)
	if p.OK || codes(p) != "!schluessel_passt_nicht" {
		t.Fatalf("schluessel: %s", codes(p))
	}
	// without key, without certificate, two keys
	if p = CheckCertificate(chain, "", "", k.Roots(), now); p.OK || codes(p) != "!kein_schluessel" {
		t.Fatalf("ohne schluessel: %s", codes(p))
	}
	if p = CheckCertificate("", string(k.KeyPEM), "", nil, now); p.OK || codes(p) != "!kein_zertifikat" {
		t.Fatalf("ohne cert: %s", codes(p))
	}
	if p = CheckCertificate(chain, string(k.KeyPEM)+string(other.KeyPEM), "", k.Roots(), now); p.OK || codes(p) != "!mehrere_schluessel" {
		t.Fatalf("zwei: %s", codes(p))
	}
	// order swapped: gets sorted, warning only
	p = CheckCertificate(string(k.CAPEM)+string(k.CertPEM), string(k.KeyPEM), "", k.Roots(), now)
	if !p.OK || codes(p) != "reihenfolge" || p.Certificate.Name != "nas.example.org" {
		t.Fatalf("reihenfolge: %s", codes(p))
	}
	// chain missing: still trusted with the test CA as root; not without it
	if p = CheckCertificate(string(k.CertPEM), string(k.KeyPEM), "", k.Roots(), now); !p.OK || !p.Trusted {
		t.Fatalf("ohne kette: %s", codes(p))
	}
	// gap: foreign CA behind the leaf
	p = CheckCertificate(string(k.CertPEM)+string(other.CAPEM), string(k.KeyPEM), "", k.Roots(), now)
	if !p.OK || !strings.Contains(codes(p), "kette_luecke") {
		t.Fatalf("luecke: %s", codes(p))
	}
	// expired, not yet valid, expires soon
	if p = CheckCertificate(chain, string(k.KeyPEM), "", k.Roots(), now.Add(100*24*time.Hour)); p.OK || !strings.HasPrefix(codes(p), "!abgelaufen") {
		t.Fatalf("abgelaufen: %s", codes(p))
	}
	if p = CheckCertificate(chain, string(k.KeyPEM), "", k.Roots(), now.Add(-2*time.Hour)); p.OK || !strings.HasPrefix(codes(p), "!noch_nicht_gueltig") {
		t.Fatalf("noch nicht: %s", codes(p))
	}
	if p = CheckCertificate(chain, string(k.KeyPEM), "", k.Roots(), now.Add(70*24*time.Hour)); !p.OK || codes(p) != "laeuft_bald_ab" || p.Certificate.Level != LevelNote {
		t.Fatalf("bald: %s", codes(p))
	}
	// encrypted key (old PEM header)
	enc := "-----BEGIN RSA PRIVATE KEY-----\nProc-Type: 4,ENCRYPTED\nDEK-Info: AES-256-CBC,00112233445566778899AABBCCDDEEFF\n\nAAAA\n-----END RSA PRIVATE KEY-----\n"
	if p = CheckCertificate(chain, enc, "", k.Roots(), now); p.OK || codes(p) != "!schluessel_verschluesselt" {
		t.Fatalf("verschluesselt: %s", codes(p))
	}
	// only the CA uploaded
	if p = CheckCertificate(string(k.CAPEM), "", "", k.Roots(), now); p.OK || !strings.Contains(codes(p), "!nur_ca") {
		t.Fatalf("nur ca: %s", codes(p))
	}
}

func TestCheckSelfSignedAndWeak(t *testing.T) {
	now := time.Now()
	// self-signed, ECDSA
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: "nas1"}, DNSNames: []string{"nas1"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(365 * 24 * time.Hour), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, _ := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	kb, _ := x509.MarshalPKCS8PrivateKey(key)
	p := CheckCertificate(string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kb})), "nas1", nil, now)
	if !p.OK || codes(p) != "selbstsigniert" || !p.Certificate.SelfSigned {
		t.Fatalf("selbst: %s", codes(p))
	}
	// RSA 1024 without serverAuth: two errors
	rk, _ := rsa.GenerateKey(rand.Reader, 1024)
	tmpl2 := &x509.Certificate{SerialNumber: big.NewInt(8), Subject: pkix.Name{CommonName: "alt"}, NotBefore: now.Add(-time.Hour),
		NotAfter: now.Add(365 * 24 * time.Hour), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	der2, _ := x509.CreateCertificate(rand.Reader, tmpl2, tmpl2, &rk.PublicKey, rk)
	p = CheckCertificate(string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der2})),
		string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(rk)})), "", nil, now)
	if p.OK || !strings.Contains(codes(p), "!kein_serverauth") || !strings.Contains(codes(p), "!schluessel_schwach") {
		t.Fatalf("schwach: %s", codes(p))
	}
}
