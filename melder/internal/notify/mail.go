package notify

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"time"

	"nasmelder/internal/config"
	"nasmelder/internal/model"
)

// Mail sends messages via SMTP (STARTTLS on 587, implicit TLS on 465).
type Mail struct {
	Cfg config.Mail
	// TLSConfig overrides the TLS settings (tests); nil = system roots.
	TLSConfig *tls.Config
	// Now is used for the Date header (tests); nil = time.Now.
	Now func() time.Time
}

func (*Mail) Name() string { return "mail" }

// Subject builds the subject line: "[host] <title>". The title already names
// the problem and, if critical, says so ("KRITISCH: …").
func Subject(host string, m Message) string {
	return "[" + host + "] " + m.Title
}

// Build renders the complete RFC 5322 message.
func (ml *Mail) Build(host string, m Message, now time.Time) ([]byte, error) {
	from := mail.Address{Name: "nasmelder " + host, Address: ml.Cfg.From}
	var to []string
	for _, t := range ml.Cfg.To {
		to = append(to, (&mail.Address{Address: t}).String())
	}
	domain := "localhost"
	if i := strings.LastIndexByte(ml.Cfg.From, '@'); i >= 0 {
		domain = ml.Cfg.From[i+1:]
	}
	rnd := make([]byte, 12)
	_, _ = rand.Read(rnd)

	var b bytes.Buffer
	hdr := func(k, v string) { b.WriteString(k + ": " + v + "\r\n") }
	hdr("From", from.String())
	hdr("To", strings.Join(to, ", "))
	hdr("Subject", mime.QEncoding.Encode("utf-8", Subject(host, m)))
	hdr("Date", now.Format(time.RFC1123Z))
	hdr("Message-ID", "<"+strconv.FormatInt(now.Unix(), 10)+"."+hex.EncodeToString(rnd)+".nasmelder@"+domain+">")
	hdr("MIME-Version", "1.0")
	boundary := ""
	if m.Doc != nil {
		// Text and HTML; mail apps show the last part they can display.
		bnd := make([]byte, 8)
		_, _ = rand.Read(bnd)
		boundary = "nm-" + hex.EncodeToString(bnd) // header line stays below 78 characters
		hdr("Content-Type", `multipart/alternative; boundary="`+boundary+`"`)
	} else {
		hdr("Content-Type", "text/plain; charset=utf-8")
		hdr("Content-Transfer-Encoding", "quoted-printable")
	}
	hdr("Auto-Submitted", "auto-generated")
	hdr("X-Mailer", "nasmelder")
	if m.Level == model.Critical && !m.Report {
		hdr("X-Priority", "1")
		hdr("Importance", "high")
	}
	b.WriteString("\r\n")
	text := m.Body + "\n\n-- \nnasmelder auf " + host + ". Aktueller Zustand: Weboberfläche oder „nasmelder check“.\n"
	if ml.Cfg.Link != "" {
		text += ml.Cfg.Link + "\n"
	}
	if boundary == "" {
		if err := writeQP(&b, text); err != nil {
			return nil, err
		}
		return b.Bytes(), nil
	}
	b.WriteString("Diese Nachricht enthält Text und HTML.\r\n")
	for _, part := range []struct{ ctype, content string }{
		{"text/plain; charset=utf-8", text},
		{"text/html; charset=utf-8", RenderHTML(host, ml.Cfg.Link, m)},
	} {
		b.WriteString("\r\n--" + boundary + "\r\n")
		b.WriteString("Content-Type: " + part.ctype + "\r\n")
		b.WriteString("Content-Transfer-Encoding: quoted-printable\r\n\r\n")
		if err := writeQP(&b, part.content); err != nil {
			return nil, err
		}
	}
	b.WriteString("\r\n--" + boundary + "--\r\n")
	return b.Bytes(), nil
}

// writeQP writes s quoted-printable encoded (lines of at most 76 characters).
func writeQP(b *bytes.Buffer, s string) error {
	qp := quotedprintable.NewWriter(b)
	if _, err := qp.Write([]byte(s)); err != nil {
		return err
	}
	return qp.Close()
}

// loginAuth implements AUTH LOGIN for servers without PLAIN. Like
// smtp.PlainAuth it refuses to send credentials without TLS (except to
// localhost).
type loginAuth struct{ user, pass, host string }

func (a *loginAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if !server.TLS && !isLocalhost(server.Name) {
		return "", nil, errors.New("unencrypted connection: refusing to authenticate")
	}
	return "LOGIN", nil, nil
}

func (a *loginAuth) Next(fromServer []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	switch strings.ToLower(strings.TrimSpace(string(fromServer))) {
	case "username:":
		return []byte(a.user), nil
	case "password:":
		return []byte(a.pass), nil
	}
	return nil, fmt.Errorf("unexpected server prompt %q", fromServer)
}

func isLocalhost(h string) bool { return h == "localhost" || h == "127.0.0.1" || h == "::1" }

func (ml *Mail) Send(ctx context.Context, host string, m Message) error {
	now := time.Now()
	if ml.Now != nil {
		now = ml.Now()
	}
	data, err := ml.Build(host, m, now)
	if err != nil {
		return err
	}
	timeout := ml.Cfg.Timeout.D()
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	tlsCfg := &tls.Config{ServerName: ml.Cfg.Host, MinVersion: tls.VersionTLS12}
	if ml.TLSConfig != nil {
		tlsCfg = ml.TLSConfig.Clone()
		if tlsCfg.ServerName == "" {
			tlsCfg.ServerName = ml.Cfg.Host
		}
	}
	addr := net.JoinHostPort(ml.Cfg.Host, strconv.Itoa(ml.Cfg.Port))
	mode := ml.Cfg.TLSMode()
	var conn net.Conn
	nd := &net.Dialer{Timeout: timeout}
	if mode == "tls" {
		conn, err = (&tls.Dialer{NetDialer: nd, Config: tlsCfg}).DialContext(ctx, "tcp", addr)
	} else {
		conn, err = nd.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("connection to %s: %w", addr, err)
	}
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	c, err := smtp.NewClient(conn, ml.Cfg.Host)
	if err != nil {
		conn.Close()
		return fmt.Errorf("SMTP greeting: %w", err)
	}
	defer c.Close()
	helo := host
	if helo == "" || strings.ContainsAny(helo, " \t") {
		helo = "localhost"
	}
	if err := c.Hello(helo); err != nil {
		return fmt.Errorf("EHLO: %w", err)
	}
	if mode == "starttls" {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return errors.New("the server does not offer STARTTLS (try port 465 with security = \"tls\")")
		}
		if err := c.StartTLS(tlsCfg); err != nil {
			return fmt.Errorf("STARTTLS: %w", err)
		}
	}
	if ml.Cfg.Username != "" {
		pw, err := ReadSecret(ml.Cfg.PasswordFile)
		if err != nil {
			return fmt.Errorf("Passwort: %w", err)
		}
		ok, mechs := c.Extension("AUTH")
		if !ok {
			return errors.New("the server does not offer authentication (AUTH)")
		}
		var auth smtp.Auth
		switch {
		case strings.Contains(" "+strings.ToUpper(mechs)+" ", " PLAIN "):
			auth = smtp.PlainAuth("", ml.Cfg.Username, pw, ml.Cfg.Host)
		case strings.Contains(" "+strings.ToUpper(mechs)+" ", " LOGIN "):
			auth = &loginAuth{user: ml.Cfg.Username, pass: pw, host: ml.Cfg.Host}
		default:
			return fmt.Errorf("no supported authentication mechanism (server offers: %s)", mechs)
		}
		if err := c.Auth(auth); err != nil {
			return fmt.Errorf("authentication as %s: %w", ml.Cfg.Username, err)
		}
	}
	if err := c.Mail(ml.Cfg.From); err != nil {
		return fmt.Errorf("MAIL FROM: %w", err)
	}
	for _, to := range ml.Cfg.To {
		if err := c.Rcpt(to); err != nil {
			return fmt.Errorf("RCPT TO %s: %w", to, err)
		}
	}
	w, err := c.Data()
	if err != nil {
		return fmt.Errorf("DATA: %w", err)
	}
	if _, err := w.Write(data); err != nil {
		return fmt.Errorf("DATA: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("DATA: %w", err)
	}
	// The message is accepted at this point; a failing QUIT must not lead
	// to a duplicate on the next attempt.
	_ = c.Quit()
	return nil
}

// Channels returns the enabled channels.
func Channels(cfg config.Config) []Channel {
	var out []Channel
	if cfg.Ntfy.Enabled {
		out = append(out, &Ntfy{Cfg: cfg.Ntfy})
	}
	if cfg.Mail.Enabled {
		out = append(out, &Mail{Cfg: cfg.Mail})
	}
	if cfg.Webhook.Enabled {
		out = append(out, &Webhook{Cfg: cfg.Webhook})
	}
	if cfg.Syslog.Enabled {
		out = append(out, &Syslog{Cfg: cfg.Syslog})
	}
	return out
}
