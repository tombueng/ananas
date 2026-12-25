package check

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"strings"
	"time"

	"nasmelder/internal/config"
	"nasmelder/internal/model"
)

// Certs checks the expiry date of PEM certificates.
type Certs struct{ Cfg config.Certs }

func (*Certs) Name() string { return "certificates" }

// ParseFirstCert returns the first certificate of a PEM file (the leaf in a
// fullchain file).
func ParseFirstCert(data []byte) (*x509.Certificate, error) {
	for {
		var b *pem.Block
		b, data = pem.Decode(data)
		if b == nil {
			return nil, errors.New("no certificate (PEM \"CERTIFICATE\") in the file")
		}
		if b.Type == "CERTIFICATE" {
			return x509.ParseCertificate(b.Bytes)
		}
	}
}

func certName(c *x509.Certificate) string {
	if len(c.DNSNames) > 0 {
		return strings.Join(c.DNSNames, ", ")
	}
	if c.Subject.CommonName != "" {
		return c.Subject.CommonName
	}
	return c.Subject.String()
}

func (c *Certs) Run(ctx context.Context, env *Env) []model.Result {
	var out []model.Result
	for _, f := range c.Cfg.Files {
		key := "certificates." + f
		data, err := env.Sys.ReadFile(f)
		if err != nil {
			text := fmt.Sprintf("Die Zertifikatsdatei %s ist nicht lesbar: %v.", f, err)
			if errors.Is(err, fs.ErrNotExist) {
				text = "Die Zertifikatsdatei " + f + " gibt es nicht."
			}
			out = append(out, problem("certificates", key, model.Warn, "Zertifikat fehlt: "+f, text,
				"Ein Dienst, der dieses Zertifikat braucht, startet womöglich nicht mehr, und sein Ablauf wird nicht überwacht.",
				"Wurde das Zertifikat absichtlich verschoben oder ersetzt, den Pfad in /etc/nasmelder/config.toml unter [checks.certificates] files anpassen; sonst das Zertifikat neu ausstellen."))
			continue
		}
		cert, err := ParseFirstCert(data)
		if err != nil {
			out = append(out, problem("certificates", key, model.Warn, "Zertifikat unlesbar: "+f,
				fmt.Sprintf("%s enthält kein lesbares Zertifikat: %v.", f, err),
				"Ein Dienst, der dieses Zertifikat braucht, startet womöglich nicht mehr, und sein Ablauf wird nicht überwacht.",
				"Datei ansehen („openssl x509 -in "+f+" -noout -subject -dates“); ist sie kaputt, das Zertifikat neu ausstellen."))
			continue
		}
		r := c.Evaluate(f, cert, env.Now)
		if r.Level >= model.Warn {
			r.Log = unitLog(ctx, env, "certbot.service")
		}
		out = append(out, r)
	}
	return out
}

// Evaluate judges the remaining validity.
func (c *Certs) Evaluate(file string, cert *x509.Certificate, now time.Time) model.Result {
	key := "certificates." + file
	name := certName(cert)
	left := cert.NotAfter.Sub(now)
	days := int(math.Floor(left.Hours() / 24))
	exp := cert.NotAfter.Local().Format("02.01.2006 15:04")
	issuer := cert.Issuer.CommonName
	if issuer == "" && len(cert.Issuer.Organization) > 0 {
		issuer = cert.Issuer.Organization[0]
	}
	renew := "Warum die automatische Erneuerung nicht greift, zeigt der Protokollauszug der letzten Erneuerung (certbot). Ist er leer, läuft die Erneuerung gar nicht oder über einen anderen ACME-Client; dann „sudo certbot renew --dry-run“ versuchen. Nach der Erneuerung die Dienste neu laden, die das Zertifikat verwenden."
	impact := "Läuft es ab, melden Browser und Apps eine unsichere Verbindung oder verbinden sich gar nicht mehr."
	daysText := fmt.Sprintf("%d %s", days, plural(int64(days), "Tag", "Tagen"))
	switch {
	case left <= 0:
		return problem("certificates", key, model.Critical, "Zertifikat für "+name+" abgelaufen",
			fmt.Sprintf("Das Zertifikat für %s (%s, Aussteller %s) ist seit %s abgelaufen.", name, file, issuer, exp),
			"Browser und Apps melden eine unsichere Verbindung oder verbinden sich gar nicht mehr.", renew)
	case days < c.Cfg.CritDays:
		return problem("certificates", key, model.Critical, "Zertifikat für "+name+" läuft in "+daysText+" ab",
			fmt.Sprintf("Das Zertifikat für %s (%s, Aussteller %s) läuft am %s ab. Die automatische Erneuerung klappt offenbar seit Wochen nicht.", name, file, issuer, exp),
			impact, renew)
	case days < c.Cfg.WarnDays:
		return problem("certificates", key, model.Warn, "Zertifikat für "+name+" läuft in "+daysText+" ab",
			fmt.Sprintf("Das Zertifikat für %s (%s, Aussteller %s) läuft am %s ab. Normalerweise wäre es längst automatisch erneuert worden.", name, file, issuer, exp),
			impact, renew)
	}
	return okResult("certificates", key, fmt.Sprintf("Zertifikat %s: noch %d Tage", name, days),
		fmt.Sprintf("Gültig bis %s (Aussteller %s).", exp, issuer))
}
