package notify

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"io"
	"math/big"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	_ "time/tzdata"

	"nasmelder/internal/config"
	"nasmelder/internal/model"
	"nasmelder/internal/state"
)

func TestMain(m *testing.M) {
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		panic(err)
	}
	time.Local = loc
	os.Exit(m.Run())
}

var t0 = time.Date(2026, 11, 28, 10, 0, 0, 0, time.Local)

func ev(k state.Kind, key string, l, from model.Level, title string) state.Event {
	return state.Event{Kind: k, From: from, Entry: state.Entry{Key: key, Check: "x", Level: l, Title: title,
		Text: "Text zu " + title + ".", Impact: "Darum wichtig.", Action: "Etwas tun.", Since: t0, ProblemSince: t0.Add(-time.Hour), NotifiedTitle: "alt: " + title}}
}

func TestComposeSingle(t *testing.T) {
	m := Compose([]state.Event{ev(state.KindNew, "smart.sda", model.Critical, model.OK, "SSD sda: SMART meldet Ausfall")}, nil)
	if m.Title != "KRITISCH: SSD sda: SMART meldet Ausfall" || m.Level != model.Critical || m.Tags[0] != "rotating_light" {
		t.Errorf("%+v", m)
	}
	want := "KRITISCH: SSD sda: SMART meldet Ausfall\nWas ist los? Text zu SSD sda: SMART meldet Ausfall.\nIst es schlimm? Darum wichtig.\nMusst du etwas tun? Ja, heute. Etwas tun.\nBesteht seit 28.11.2026 09:00."
	if m.Body != want {
		t.Errorf("body:\n%s\nwant:\n%s", m.Body, want)
	}
	w := Compose([]state.Event{ev(state.KindNew, "fs", model.Warn, model.OK, "/volume1 zu 87 % voll")}, nil)
	if w.Title != "/volume1 zu 87 % voll" {
		t.Errorf("warning title %q", w.Title)
	}
	r := Compose([]state.Event{ev(state.KindResolved, "fs", model.OK, model.Warn, "/volume1: 70 % belegt")}, nil)
	if r.Level != model.OK || r.Title != "Erledigt: alt: /volume1: 70 % belegt" || r.Tags[0] != "white_check_mark" {
		t.Errorf("resolved: %+v", r)
	}
	if r.Body != "Hat sich erledigt, du musst nichts mehr tun:\n✔ alt: /volume1: 70 % belegt: erledigt (jetzt: /volume1: 70 % belegt)" {
		t.Errorf("resolved body: %s", r.Body)
	}
	gone := ev(state.KindResolved, "docker.a", model.OK, model.Warn, "Container a läuft nicht")
	gone.Entry.Gone, gone.Entry.NotifiedTitle = true, "Container a läuft nicht"
	if g := Compose([]state.Event{gone}, nil); !strings.Contains(g.Body, "✔ Container a läuft nicht: erledigt") || strings.Contains(g.Body, "jetzt") {
		t.Errorf("gone: %s", g.Body)
	}
}

func TestComposeBundle(t *testing.T) {
	open := []state.Entry{{Key: "u", Level: model.Warn, Title: "Neustart seit 3 Tagen ausstehend", ProblemSince: t0.Add(-72 * time.Hour)}}
	m := Compose([]state.Event{
		ev(state.KindNew, "a", model.Critical, model.OK, "A"),
		ev(state.KindWorse, "b", model.Critical, model.Warn, "B"),
		ev(state.KindBetter, "x", model.Warn, model.Critical, "X"),
		ev(state.KindResolved, "c", model.OK, model.Warn, "C"),
		ev(state.KindReminder, "d", model.Warn, model.Warn, "D"),
	}, open)
	if m.Title != "KRITISCH: A (+2 weitere)" || !strings.HasPrefix(m.Body, "3 Punkte zu erledigen:\n• KRITISCH: A\n• KRITISCH: B\n• D\n\nKRITISCH: A\n") {
		t.Errorf("title %q", m.Title)
	}
	for _, s := range []string{"(Bisher Warnung, jetzt KRITISCH.)", "Außerdem noch nicht erledigt:\n\nWarnung: D\n", "Erledigt:\n✔ alt: C: erledigt (jetzt: C)",
		"Weiterhin offen (schon gemeldet):\n• Neustart seit 3 Tagen ausstehend (seit 25.11.2026 10:00)"} {
		if !strings.Contains(m.Body, s) {
			t.Errorf("%q missing in body:\n%s", s, m.Body)
		}
	}
	if strings.Contains(m.Body, ": X") {
		t.Errorf("silent event in body:\n%s", m.Body)
	}
	d := m.Doc
	if d == nil || d.Headline != "3 Punkte zu erledigen" || len(d.Index) != 3 || len(d.Problems) != 2 || !d.Problems[1].Worse ||
		len(d.Reminders) != 1 || len(d.Resolved) != 1 || len(d.Open) != 1 || d.Status != "Offen: 2 kritisch, 2 Warnungen" || d.Level != model.Critical {
		t.Errorf("doc: %+v", d)
	}
	h := RenderHTML("nas1", "https://nas.example:5001", m)
	for _, s := range []string{"<!DOCTYPE html>", ">nas1<", ">3 Punkte zu erledigen<", ">Kritisch (bisher Warnung)<", "Musst du etwas tun?",
		">Ja, heute.<", ">Ja, in den nächsten Tagen.<", "Außerdem noch nicht erledigt", "&#10003;", "Weiterhin offen (schon gemeldet)",
		`href="https://nas.example:5001"`, "Offen: 2 kritisch, 2 Warnungen"} {
		if !strings.Contains(h, s) {
			t.Errorf("%q missing in HTML", s)
		}
	}
	// Only inline styles, no external resources.
	for _, s := range []string{"<style", "<link", "<img", "<script", "url(", "@import"} {
		if strings.Contains(h, s) {
			t.Errorf("HTML contains %q", s)
		}
	}
	x := ev(state.KindNew, "x", model.Warn, model.OK, `<b>"&"</b>`)
	if h := RenderHTML("h", "", Compose([]state.Event{x}, nil)); strings.Contains(h, `<b>"&"`) || !strings.Contains(h, "&lt;b&gt;&#34;&amp;&#34;&lt;/b&gt;") {
		t.Error("title not escaped")
	}
	r := Compose([]state.Event{ev(state.KindResolved, "c", model.OK, model.Warn, "C")}, nil)
	if r.Doc.Badge != "Erledigt" || r.Doc.Status != "Alles in Ordnung, nichts offen." || r.Doc.Headline != "Ein Punkt hat sich erledigt" {
		t.Errorf("resolved doc: %+v", r.Doc)
	}
	rem := Compose([]state.Event{ev(state.KindReminder, "a", model.Warn, model.Warn, "A")}, nil)
	if rem.Title != "Noch offen: A" || rem.Tags[1] != "bell" || rem.Level != model.Warn || !strings.HasPrefix(rem.Body, "Erinnerung, noch nicht erledigt:\n\nWarnung: A") {
		t.Errorf("reminder: %+v", rem)
	}
}

func TestComposeReport(t *testing.T) {
	entries := []state.Entry{
		{Key: "smart.sda", Check: "smart", Level: model.OK, Title: "SSD sda: in Ordnung"},
		{Key: "filesystem./volume1", Check: "filesystem", Level: model.Warn, Title: "/volume1 zu 87 % voll", Since: t0, Action: "Aufräumen."},
		{Key: "filesystem./", Check: "filesystem", Level: model.OK, Title: "/: 41 % belegt"},
	}
	m := ComposeReport(entries, map[string]string{"smart": "Laufwerke (SMART)", "filesystem": "Füllstand"}, t0)
	if !m.Report || m.Title != "Tagesbericht: 1 Warnung" || m.Level != model.Warn {
		t.Errorf("%+v", m)
	}
	if !strings.Contains(m.Body, "Ohne Befund: Laufwerke (SMART)\n") && !strings.HasSuffix(m.Body, "Ohne Befund: Laufwerke (SMART)") {
		t.Errorf("Füllstand has a warning and must not be listed as without findings:\n%s", m.Body)
	}
	if ok := ComposeReport(entries[:1], nil, t0); ok.Title != "Tagesbericht: alles in Ordnung" {
		t.Errorf("ok report %q", ok.Title)
	}
}

func writeSecret(t *testing.T, content string, mode os.FileMode) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(p, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestReadSecret(t *testing.T) {
	if s, err := ReadSecret(writeSecret(t, "geheim\n", 0o600)); err != nil || s != "geheim" {
		t.Errorf("%q %v", s, err)
	}
	if _, err := ReadSecret(writeSecret(t, "geheim", 0o644)); err == nil || !strings.Contains(err.Error(), "chmod 600") {
		t.Errorf("open file accepted: %v", err)
	}
	if _, err := ReadSecret(writeSecret(t, "  \n", 0o600)); err == nil {
		t.Error("empty secret accepted")
	}
}

func TestNtfy(t *testing.T) {
	var got map[string]any
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &got)
		if got["topic"] == "verboten" {
			w.WriteHeader(http.StatusForbidden)
			w.Write([]byte(`{"code":40301,"http":403,"error":"forbidden"}`))
			return
		}
		w.Write([]byte(`{"id":"abc","event":"message"}`))
	}))
	defer srv.Close()
	cfg := config.Defaults().Ntfy
	cfg.Enabled, cfg.URL, cfg.Topic = true, srv.URL+"/", "nas-nas1-x7"
	cfg.TokenFile = writeSecret(t, "tk_abcdef\n", 0o600)
	cfg.Click = "https://nas1.local:5001"
	n := &Ntfy{Cfg: cfg}
	m := Compose([]state.Event{ev(state.KindNew, "a", model.Warn, model.OK, "Füllstand hoch")}, nil)
	m.Body += strings.Repeat("ä", 3000) // longer than 4 kB
	if err := n.Send(context.Background(), "nas1", m); err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer tk_abcdef" {
		t.Errorf("auth %q", auth)
	}
	if got["title"] != "nas1: Füllstand hoch" || got["priority"] != float64(4) || got["click"] != cfg.Click {
		t.Errorf("payload %v", got)
	}
	tags, _ := got["tags"].([]any)
	if len(tags) != 2 || tags[0] != "warning" || tags[1] != "nas" {
		t.Errorf("tags %v", tags)
	}
	msg, _ := got["message"].(string)
	if len(msg) > ntfyMaxBody || !strings.HasSuffix(msg, " …") || !strings.Contains(msg, "Füllstand") {
		t.Errorf("message length %d", len(msg))
	}
	n.Cfg.Topic = "verboten"
	if err := n.Send(context.Background(), "nas1", m); err == nil || !strings.Contains(err.Error(), "403") || !strings.Contains(err.Error(), "token") {
		t.Errorf("403: %v", err)
	}
	n.Cfg.TokenFile = writeSecret(t, "tk", 0o640)
	if err := n.Send(context.Background(), "h", m); err == nil {
		t.Error("readable token file accepted")
	}
}

func TestMailBuild(t *testing.T) {
	ml := &Mail{Cfg: config.Mail{From: "nas@example.org", To: []string{"alice@example.org", "b@example.org"}, Link: "https://nas.example:5001"}}
	m := Compose([]state.Event{ev(state.KindNew, "a", model.Critical, model.OK, "SSD sda: Prüfsummenfehler")}, nil)
	data, err := ml.Build("nas1", m, t0)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range strings.Split(string(data), "\r\n") {
		if len(l) > 78 {
			t.Errorf("line longer than 78: %q", l)
		}
	}
	msg, err := mail.ReadMessage(strings.NewReader(string(data)))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{"From": "\"nasmelder nas1\" <nas@example.org>", "To": "<alice@example.org>, <b@example.org>",
		"Date": "Sat, 28 Nov 2026 10:00:00 +0100", "Auto-Submitted": "auto-generated", "X-Priority": "1"} {
		if got := msg.Header.Get(k); got != v {
			t.Errorf("header %s = %q, want %q", k, got, v)
		}
	}
	if subj, _ := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject")); subj != "[nas1] KRITISCH: SSD sda: Prüfsummenfehler" {
		t.Errorf("subject %q", subj)
	}
	mt, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if err != nil || mt != "multipart/alternative" {
		t.Fatalf("content type %q: %v", msg.Header.Get("Content-Type"), err)
	}
	mr := multipart.NewReader(msg.Body, params["boundary"])
	var types []string
	parts := map[string]string{}
	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(p) // multipart decodes quoted-printable itself
		ct := p.Header.Get("Content-Type")
		types = append(types, ct)
		parts[ct] = string(b)
	}
	if len(types) != 2 || types[0] != "text/plain; charset=utf-8" || types[1] != "text/html; charset=utf-8" {
		t.Fatalf("parts %v", types)
	}
	plain := parts["text/plain; charset=utf-8"]
	if !strings.Contains(plain, "Was ist los? Text zu SSD sda: Prüfsummenfehler.") || !strings.Contains(plain, "nasmelder auf nas1") || !strings.Contains(plain, "https://nas.example:5001") {
		t.Errorf("text part:\n%s", plain)
	}
	if h := parts["text/html; charset=utf-8"]; !strings.Contains(h, ">SSD sda: Prüfsummenfehler<") || !strings.Contains(h, ">Kritisch<") {
		t.Errorf("html part:\n%s", h)
	}
	// Without a Doc the mail stays plain text.
	plainOnly, _ := ml.Build("h", Message{Title: "x", Body: "nur Text"}, t0)
	if !strings.Contains(string(plainOnly), "Content-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: quoted-printable") {
		t.Errorf("plain mail:\n%s", plainOnly)
	}
	if s := Subject("h", Message{Title: "Tagesbericht: alles in Ordnung", Report: true}); s != "[h] Tagesbericht: alles in Ordnung" {
		t.Error(s)
	}
}

// ---- fake SMTP server ----

type smtpServer struct {
	ln       net.Listener
	tlsCfg   *tls.Config
	implicit bool
	mu       sync.Mutex
	log      []string
	data     string
}

func selfSigned(t *testing.T) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "localhost"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, DNSNames: []string{"localhost"},
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pool
}

func startSMTP(t *testing.T, implicit bool) (*smtpServer, *x509.CertPool) {
	t.Helper()
	cert, pool := selfSigned(t)
	s := &smtpServer{tlsCfg: &tls.Config{Certificates: []tls.Certificate{cert}}, implicit: implicit}
	var err error
	if implicit {
		s.ln, err = tls.Listen("tcp", "127.0.0.1:0", s.tlsCfg)
	} else {
		s.ln, err = net.Listen("tcp", "127.0.0.1:0")
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.ln.Close() })
	go func() {
		for {
			c, err := s.ln.Accept()
			if err != nil {
				return
			}
			go s.serve(c)
		}
	}()
	return s, pool
}

func (s *smtpServer) record(l string) {
	s.mu.Lock()
	s.log = append(s.log, l)
	s.mu.Unlock()
}

func (s *smtpServer) serve(c net.Conn) {
	defer c.Close()
	secure := s.implicit
	rd := bufio.NewReader(c)
	say := func(l string) { io.WriteString(c, l+"\r\n") }
	say("220 test ESMTP")
	for {
		line, err := rd.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		cmd := strings.ToUpper(strings.Fields(line + " x")[0])
		s.record(cmd)
		switch cmd {
		case "EHLO":
			if secure {
				say("250-test\r\n250-AUTH LOGIN PLAIN\r\n250 8BITMIME")
			} else {
				say("250-test\r\n250-STARTTLS\r\n250 8BITMIME")
			}
		case "STARTTLS":
			say("220 go ahead")
			tc := tls.Server(c, s.tlsCfg)
			if tc.Handshake() != nil {
				return
			}
			c, rd, secure = tc, bufio.NewReader(tc), true
			say = func(l string) { io.WriteString(c, l+"\r\n") }
		case "AUTH":
			f := strings.Fields(line)
			raw, _ := base64.StdEncoding.DecodeString(f[len(f)-1])
			if string(raw) == "\x00nas@example.org\x00richtig" {
				say("235 ok")
			} else {
				say("535 authentication failed")
			}
		case "MAIL", "RCPT":
			say("250 ok")
		case "DATA":
			say("354 go")
			var b strings.Builder
			for {
				l, err := rd.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				b.WriteString(l)
			}
			s.mu.Lock()
			s.data = b.String()
			s.mu.Unlock()
			say("250 queued")
		case "QUIT":
			say("221 bye")
			return
		default:
			say("502 unknown")
		}
	}
}

func mailCfg(s *smtpServer, security, pwFile string) config.Mail {
	port := s.ln.Addr().(*net.TCPAddr).Port
	return config.Mail{Enabled: true, Host: "127.0.0.1", Port: port, Security: security, Username: "nas@example.org",
		PasswordFile: pwFile, From: "nas@example.org", To: []string{"alice@example.org"}, Timeout: config.Duration(5 * time.Second)}
}

func TestMailSendSTARTTLSAndTLS(t *testing.T) {
	pw := writeSecret(t, "richtig\n", 0o600)
	for _, implicit := range []bool{false, true} {
		srv, pool := startSMTP(t, implicit)
		mode := "starttls"
		if implicit {
			mode = "tls"
		}
		ml := &Mail{Cfg: mailCfg(srv, mode, pw), TLSConfig: &tls.Config{RootCAs: pool}, Now: func() time.Time { return t0 }}
		if err := ml.Send(context.Background(), "nas1", TestMessage(t0)); err != nil {
			t.Fatalf("%s: %v", mode, err)
		}
		srv.mu.Lock()
		log := strings.Join(srv.log, " ")
		data := srv.data
		srv.mu.Unlock()
		wantLog := "EHLO STARTTLS EHLO AUTH MAIL RCPT DATA QUIT"
		if implicit {
			wantLog = "EHLO AUTH MAIL RCPT DATA QUIT"
		}
		if log != wantLog {
			t.Errorf("%s: dialogue %q, want %q", mode, log, wantLog)
		}
		if !strings.Contains(data, "Subject: [nas1] Testnachricht\r\n") || !strings.Contains(data, "Der K=\r\nanal") {
			t.Errorf("%s: data %q", mode, data)
		}
	}
}

func TestMailErrors(t *testing.T) {
	srv, pool := startSMTP(t, false)
	ml := &Mail{Cfg: mailCfg(srv, "starttls", writeSecret(t, "falsch", 0o600)), TLSConfig: &tls.Config{RootCAs: pool}}
	if err := ml.Send(context.Background(), "h", TestMessage(t0)); err == nil || !strings.Contains(err.Error(), "authentication") {
		t.Errorf("wrong password: %v", err)
	}
	// Certificate not trusted.
	ml = &Mail{Cfg: mailCfg(srv, "starttls", writeSecret(t, "richtig", 0o600))}
	if err := ml.Send(context.Background(), "h", TestMessage(t0)); err == nil || !strings.Contains(err.Error(), "STARTTLS") {
		t.Errorf("untrusted cert: %v", err)
	}
	// Password file with open permissions.
	ml = &Mail{Cfg: mailCfg(srv, "starttls", writeSecret(t, "richtig", 0o644)), TLSConfig: &tls.Config{RootCAs: pool}}
	if err := ml.Send(context.Background(), "h", TestMessage(t0)); err == nil || !strings.Contains(err.Error(), "chmod 600") {
		t.Errorf("open password file: %v", err)
	}
}

type recorder struct {
	name string
	got  []Message
	err  error
}

func (r *recorder) Name() string { return r.name }
func (r *recorder) Send(_ context.Context, _ string, m Message) error {
	r.got = append(r.got, m)
	return r.err
}

func TestSendAll(t *testing.T) {
	a := &recorder{name: "ntfy"}
	b := &recorder{name: "mail", err: io.ErrUnexpectedEOF}
	n, err := SendAll(context.Background(), []Channel{a, b}, "h", TestMessage(t0))
	if n != 1 || err == nil || !strings.Contains(err.Error(), "mail:") {
		t.Errorf("n=%d err=%v", n, err)
	}
	// Reports go to mail only.
	n, _ = SendAll(context.Background(), []Channel{a, b}, "h", Message{Report: true})
	if len(a.got) != 1 || len(b.got) != 2 || n != 0 {
		t.Errorf("report routing: ntfy %d, mail %d", len(a.got), len(b.got))
	}
}
