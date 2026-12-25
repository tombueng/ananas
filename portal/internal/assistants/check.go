package assistants

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"net"
	"strings"
	"time"
)

// Problem found by a certificate check. Code is fixed (the UI translates
// it), Detail adds names or data.
type Problem struct {
	Code    string `json:"code"`
	Failure bool   `json:"error"` // true = prevents installation
	Detail  string `json:"detail,omitempty"`
}

// ChainsMember: one certificate of the uploaded chain.
type ChainsMember struct {
	Name   string `json:"name"`
	Issuer string `json:"issuer"`
	To     int64  `json:"to"`
	CA     bool   `json:"ca"`
}

// Check: result of checking an uploaded certificate.
type Check struct {
	OK          bool           `json:"ok"` // no errors, may be installed
	Certificate *Certificate   `json:"certificate,omitempty"`
	Chain       []ChainsMember `json:"chain"`
	Trusted     bool           `json:"trusted"`
	Problems    []Problem      `json:"problems"`
	// normalised data for installing (certificate + chain, key);
	// never sent to the browser
	CertPEM []byte `json:"-"`
	KeyPEM  []byte `json:"-"`
}

func (p *Check) failure(code, detail string) {
	p.Problems = append(p.Problems, Problem{Code: code, Failure: true, Detail: detail})
}
func (p *Check) warning(code, detail string) {
	p.Problems = append(p.Problems, Problem{Code: code, Detail: detail})
}

// PartsPEM splits a PEM text into certificates and keys (all other
// blocks are counted but not used).
func PartsPEM(text string) (certs [][]byte, keys []*pem.Block, other int) {
	rest := []byte(text)
	for {
		var b *pem.Block
		b, rest = pem.Decode(rest)
		if b == nil {
			return
		}
		switch {
		case b.Type == "CERTIFICATE":
			certs = append(certs, b.Bytes)
		case strings.HasSuffix(b.Type, "PRIVATE KEY"):
			keys = append(keys, b)
		default:
			other++
		}
	}
}

func parseKey(b *pem.Block) (crypto.Signer, error) {
	switch b.Type {
	case "RSA PRIVATE KEY":
		return x509.ParsePKCS1PrivateKey(b.Bytes)
	case "EC PRIVATE KEY":
		return x509.ParseECPrivateKey(b.Bytes)
	}
	k, err := x509.ParsePKCS8PrivateKey(b.Bytes)
	if err != nil {
		return nil, err
	}
	s, ok := k.(crypto.Signer)
	if !ok {
		return nil, errNotSigner
	}
	return s, nil
}

type checkFailure string

func (e checkFailure) Error() string { return string(e) }

const errNotSigner = checkFailure("unsupported key type")

func publicEqual(a, b crypto.PublicKey) bool {
	switch x := a.(type) {
	case *rsa.PublicKey:
		return x.Equal(b)
	case *ecdsa.PublicKey:
		return x.Equal(b)
	case ed25519.PublicKey:
		return x.Equal(b)
	}
	return false
}

// CheckCertificate checks certificate, chain and key. text contains
// certificate and chain (and may contain the key), key the
// key if it comes separately. host is the name under which the
// portal is accessed ("" = no name check). roots nil = system.
func CheckCertificate(text, key, host string, roots *x509.CertPool, now time.Time) Check {
	p := Check{Chain: []ChainsMember{}, Problems: []Problem{}}
	certDER, keys, _ := PartsPEM(text + "\n" + key)
	if len(certDER) == 0 {
		p.failure("kein_zertifikat", "")
		return p
	}
	var certs []*x509.Certificate
	for _, der := range certDER {
		c, err := x509.ParseCertificate(der)
		if err != nil {
			p.failure("zertifikat_kaputt", err.Error())
			return p
		}
		certs = append(certs, c)
	}
	// Leaf: the first non-CA certificate; if it is not first, the chain is sorted
	leaf := 0
	for i, c := range certs {
		if !c.IsCA {
			leaf = i
			break
		}
	}
	if leaf != 0 {
		p.warning("reihenfolge", "")
		certs[0], certs[leaf] = certs[leaf], certs[0]
	}
	z := Certificate{Source: "upload", Usage: []string{}}
	Describe(&z, certs, now)
	p.Certificate = &z
	for _, c := range certs {
		p.Chain = append(p.Chain, ChainsMember{Name: namesOderCN(c), Issuer: issuerName(c), To: c.NotAfter.Unix(), CA: c.IsCA})
	}
	c := certs[0]

	switch {
	case now.Before(c.NotBefore):
		p.failure("noch_nicht_gueltig", c.NotBefore.UTC().Format(time.RFC3339))
	case now.After(c.NotAfter):
		p.failure("abgelaufen", c.NotAfter.UTC().Format(time.RFC3339))
	case z.Days <= 30:
		p.warning("laeuft_bald_ab", c.NotAfter.UTC().Format(time.RFC3339))
	}
	if c.IsCA {
		p.failure("nur_ca", "")
	}
	if len(c.ExtKeyUsage) > 0 {
		server := false
		for _, u := range c.ExtKeyUsage {
			if u == x509.ExtKeyUsageServerAuth || u == x509.ExtKeyUsageAny {
				server = true
			}
		}
		if !server {
			p.failure("kein_serverauth", "")
		}
	}
	switch k := c.PublicKey.(type) {
	case *rsa.PublicKey:
		if k.N.BitLen() < 2048 {
			p.failure("schluessel_schwach", z.KeyType)
		}
	}

	switch {
	case len(keys) == 0:
		p.failure("kein_schluessel", "")
	case len(keys) > 1:
		p.failure("mehrere_schluessel", "")
	default:
		kb := keys[0]
		if strings.Contains(kb.Type, "ENCRYPTED") || kb.Headers["Proc-Type"] != "" {
			p.failure("schluessel_verschluesselt", "")
			break
		}
		signer, err := parseKey(kb)
		if err != nil {
			p.failure("schluessel_kaputt", err.Error())
			break
		}
		if !publicEqual(c.PublicKey, signer.Public()) {
			p.failure("schluessel_passt_nicht", "")
			break
		}
		der, err := x509.MarshalPKCS8PrivateKey(signer)
		if err != nil {
			p.failure("schluessel_kaputt", err.Error())
			break
		}
		p.KeyPEM = pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	}

	// Chain: each link signed by the next
	for i := 0; i+1 < len(certs); i++ {
		if !bytes.Equal(certs[i].RawIssuer, certs[i+1].RawSubject) || certs[i].CheckSignatureFrom(certs[i+1]) != nil {
			p.warning("kette_luecke", namesOderCN(certs[i]))
			break
		}
	}
	for _, x := range certs[1:] {
		if now.After(x.NotAfter) {
			p.warning("kette_abgelaufen", namesOderCN(x))
		}
	}
	inter := x509.NewCertPool()
	for _, x := range certs[1:] {
		inter.AddCert(x)
	}
	opts := x509.VerifyOptions{Intermediates: inter, Roots: roots, CurrentTime: now, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	if _, err := c.Verify(opts); err == nil {
		p.Trusted = true
	} else if z.SelfSigned {
		p.warning("selbstsigniert", "")
	} else {
		detail := ""
		if _, ok := err.(x509.UnknownAuthorityError); ok {
			detail = "unknown authority"
		} else {
			detail = err.Error()
		}
		p.warning("nicht_vertrauenswuerdig", detail)
	}

	if h := hostWithoutPort(host); h != "" && c.VerifyHostname(h) != nil {
		p.warning("name_fehlt", h)
	}

	var buf bytes.Buffer
	for _, x := range certs {
		pem.Encode(&buf, &pem.Block{Type: "CERTIFICATE", Bytes: x.Raw})
	}
	p.CertPEM = buf.Bytes()
	p.OK = true
	for _, pr := range p.Problems {
		if pr.Failure {
			p.OK = false
		}
	}
	return p
}

func namesOderCN(c *x509.Certificate) string {
	if c.Subject.CommonName != "" {
		return c.Subject.CommonName
	}
	if n := namesFrom(c); len(n) > 0 {
		return n[0]
	}
	return c.Subject.String()
}

func hostWithoutPort(h string) string {
	if x, _, err := net.SplitHostPort(h); err == nil {
		h = x
	}
	return strings.Trim(h, "[]")
}
