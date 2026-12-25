package assistants

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"time"
)

// TestChain creates a small certificate chain (own CA → server certificate)
// for tests and demo mode. Never for real services.
type TestChain struct {
	CA      *x509.Certificate
	CAPEM   []byte
	Cert    *x509.Certificate
	CertPEM []byte
	KeyPEM  []byte
	CAKey   *ecdsa.PrivateKey
}

// NewTestChain: CA "AnaNAS Test CA", leaf for names, valid from–to.
func NewTestChain(names []string, from, to time.Time) (TestChain, error) {
	var k TestChain
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return k, err
	}
	caT := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "AnaNAS Test CA", Organization: []string{"AnaNAS Test"}},
		NotBefore: from.Add(-24 * time.Hour), NotAfter: to.Add(365 * 24 * time.Hour), IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature}
	caDER, err := x509.CreateCertificate(rand.Reader, caT, caT, &caKey.PublicKey, caKey)
	if err != nil {
		return k, err
	}
	k.CA, _ = x509.ParseCertificate(caDER)
	k.CAKey = caKey
	k.CAPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return k, err
	}
	cn := ""
	if len(names) > 0 {
		cn = names[0]
	}
	var dns []string
	var ips []net.IP
	for _, n := range names {
		if ip := net.ParseIP(n); ip != nil {
			ips = append(ips, ip)
		} else {
			dns = append(dns, n)
		}
	}
	lt := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: cn}, DNSNames: dns, IPAddresses: ips,
		NotBefore: from, NotAfter: to, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, lt, k.CA, &key.PublicKey, caKey)
	if err != nil {
		return k, err
	}
	k.Cert, _ = x509.ParseCertificate(der)
	k.CertPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	kb, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return k, err
	}
	k.KeyPEM = pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb})
	return k, nil
}

// Roots: certificate pool with the test CA.
func (k TestChain) Roots() *x509.CertPool {
	p := x509.NewCertPool()
	p.AddCert(k.CA)
	return p
}
