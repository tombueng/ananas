package notify

import (
	"context"
	"encoding/json"
	"io"
	"log/syslog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"nasmelder/internal/config"
	"nasmelder/internal/model"
)

func webhookCfg(url string) config.Webhook {
	return config.Webhook{Enabled: true, URL: url, Timeout: config.Duration(2 * time.Second), Retries: 2}
}

func TestWebhookPayloadAndToken(t *testing.T) {
	var got WebhookPayload
	var auth, ctype string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth, ctype = r.Header.Get("Authorization"), r.Header.Get("Content-Type")
		b, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(b, &got); err != nil {
			t.Error(err)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	tok := filepath.Join(t.TempDir(), "token")
	os.WriteFile(tok, []byte("s3cret-token\n"), 0o600)
	cfg := webhookCfg(srv.URL) // httptest listens on 127.0.0.1: http is allowed in the LAN
	cfg.TokenFile = tok
	w := &Webhook{Cfg: cfg, Now: func() time.Time { return time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC) }}
	m := Message{Title: "Platte sda heiß", Body: "55 °C", Level: model.Critical, Check: "smart"}
	if err := w.Send(context.Background(), "nas", m); err != nil {
		t.Fatal(err)
	}
	want := WebhookPayload{Severity: "critical", Title: "Platte sda heiß", Text: "55 °C", Host: "nas", Time: "2026-12-02T10:00:00Z", Check: "smart"}
	if got != want {
		t.Errorf("payload %+v, want %+v", got, want)
	}
	if auth != "Bearer s3cret-token" || ctype != "application/json" {
		t.Errorf("headers: %q %q", auth, ctype)
	}
}

func TestWebhookRetries(t *testing.T) {
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if n.Add(1) < 3 {
			http.Error(w, "busy", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(200)
	}))
	defer srv.Close()
	w := &Webhook{Cfg: webhookCfg(srv.URL), Backoff: time.Millisecond}
	if err := w.Send(context.Background(), "nas", TestMessage(time.Now())); err != nil || n.Load() != 3 {
		t.Errorf("err %v after %d attempts, want success on the 3rd", err, n.Load())
	}
	// retries exhausted
	n.Store(-100)
	w.Cfg.Retries = 1
	err := w.Send(context.Background(), "nas", TestMessage(time.Now()))
	if err == nil || !strings.Contains(err.Error(), "after 2 attempts") || !strings.Contains(err.Error(), "HTTP 503") {
		t.Errorf("err = %v", err)
	}
}

func TestWebhookNoRetryOnClientError(t *testing.T) {
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		http.Error(w, "forbidden", http.StatusForbidden)
	}))
	defer srv.Close()
	w := &Webhook{Cfg: webhookCfg(srv.URL), Backoff: time.Millisecond}
	err := w.Send(context.Background(), "nas", TestMessage(time.Now()))
	if err == nil || n.Load() != 1 || !strings.Contains(err.Error(), "HTTP 403") {
		t.Errorf("err %v, attempts %d", err, n.Load())
	}
}

func TestWebhookTimeout(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-release }))
	defer srv.Close()
	defer close(release)
	cfg := webhookCfg(srv.URL)
	cfg.Retries = 0
	cfg.Timeout = config.Duration(100 * time.Millisecond)
	w := &Webhook{Cfg: cfg}
	start := time.Now()
	if err := w.Send(context.Background(), "nas", TestMessage(time.Now())); err == nil || time.Since(start) > 2*time.Second {
		t.Errorf("err %v after %v", err, time.Since(start))
	}
}

// The URL (path and query often hold a key) and the token must never appear in errors.
func TestWebhookSecretsNotInErrors(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := ln.Addr().String()
	ln.Close() // nothing listens: connection refused
	tok := filepath.Join(t.TempDir(), "token")
	os.WriteFile(tok, []byte("tok-very-secret"), 0o600)
	cfg := webhookCfg("http://" + addr + "/hooks/api-key-123456?key=abc")
	cfg.TokenFile, cfg.Retries = tok, 1
	w := &Webhook{Cfg: cfg, Backoff: time.Millisecond}
	err := w.Send(context.Background(), "nas", TestMessage(time.Now()))
	if err == nil {
		t.Fatal("want error")
	}
	for _, s := range []string{"api-key-123456", "key=abc", "tok-very-secret"} {
		if strings.Contains(err.Error(), s) {
			t.Errorf("error leaks %q: %v", s, err)
		}
	}
}

func TestWebhookTokenFileRights(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	tok := filepath.Join(t.TempDir(), "token")
	os.WriteFile(tok, []byte("x"), 0o644)
	cfg := webhookCfg(srv.URL)
	cfg.TokenFile = tok
	err := (&Webhook{Cfg: cfg}).Send(context.Background(), "nas", TestMessage(time.Now()))
	if err == nil || !strings.Contains(err.Error(), "chmod 600") {
		t.Errorf("err = %v", err)
	}
}

func TestWebhookRefusesRedirectAndPlainInternetHTTP(t *testing.T) {
	var hits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusFound)
	}))
	defer srv.Close()
	err := (&Webhook{Cfg: webhookCfg(srv.URL)}).Send(context.Background(), "nas", TestMessage(time.Now()))
	if err == nil || hits.Load() != 0 {
		t.Errorf("redirect followed: err %v, hits %d", err, hits.Load())
	}
	err = (&Webhook{Cfg: webhookCfg("http://example.org/hook")}).Send(context.Background(), "nas", TestMessage(time.Now()))
	if err == nil || !strings.Contains(err.Error(), "http is only allowed on the local network") {
		t.Errorf("err = %v", err)
	}
}

// fakeSyslog records the calls of the syslog channel.
type fakeSyslog struct {
	calls  []string
	closed bool
	err    error
}

func (f *fakeSyslog) rec(p, s string) error  { f.calls = append(f.calls, p+" "+s); return f.err }
func (f *fakeSyslog) Crit(s string) error    { return f.rec("crit", s) }
func (f *fakeSyslog) Warning(s string) error { return f.rec("warning", s) }
func (f *fakeSyslog) Info(s string) error    { return f.rec("info", s) }
func (f *fakeSyslog) Notice(s string) error  { return f.rec("notice", s) }
func (f *fakeSyslog) Close() error           { f.closed = true; return nil }

func TestSyslogPriorities(t *testing.T) {
	f := &fakeSyslog{}
	var prio syslog.Priority
	var tag string
	s := &Syslog{Cfg: config.Syslog{Tag: "nasmelder", Facility: "local3"},
		Dial: func(_, _ string, p syslog.Priority, t string) (logWriter, error) { prio, tag = p, t; return f, nil }}
	for _, l := range []model.Level{model.Critical, model.Warn, model.Info, model.OK} {
		if err := s.Send(context.Background(), "nas", Message{Title: "T", Body: "line1\nline2", Level: l, Check: "smart"}); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"crit", "warning", "info", "notice"}
	for i, w := range want {
		if !strings.HasPrefix(f.calls[i], w+" severity=") || !strings.Contains(f.calls[i], "[smart] T: line1 line2") {
			t.Errorf("call %d = %q", i, f.calls[i])
		}
	}
	if prio&0xf8 != syslog.LOG_LOCAL3 || tag != "nasmelder" {
		t.Errorf("facility/tag: %v %q", prio, tag)
	}
}

func TestSyslogReconnectsAfterError(t *testing.T) {
	dials := 0
	f := &fakeSyslog{err: io.ErrClosedPipe}
	s := &Syslog{Cfg: config.Syslog{Tag: "x", Facility: "daemon"},
		Dial: func(_, _ string, _ syslog.Priority, _ string) (logWriter, error) { dials++; return f, nil }}
	if err := s.Send(context.Background(), "nas", TestMessage(time.Now())); err == nil || !f.closed {
		t.Errorf("err %v closed %v", err, f.closed)
	}
	f.err = nil
	if err := s.Send(context.Background(), "nas", TestMessage(time.Now())); err != nil || dials != 2 {
		t.Errorf("err %v dials %d", err, dials)
	}
}

// A real UDP syslog server: the line arrives with priority and tag.
func TestSyslogUDP(t *testing.T) {
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Skip(err)
	}
	defer pc.Close()
	s := &Syslog{Cfg: config.Syslog{Network: "udp", Address: pc.LocalAddr().String(), Tag: "nasmelder", Facility: "daemon"}}
	if err := s.Send(context.Background(), "nas", Message{Title: "Disk", Body: "hot", Level: model.Critical}); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 2048)
	pc.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, _, err := pc.ReadFrom(buf)
	if err != nil {
		t.Fatal(err)
	}
	// <daemon(3)*8 + crit(2) = 26>
	if line := string(buf[:n]); !strings.HasPrefix(line, "<26>") || !strings.Contains(line, "nasmelder[") || !strings.Contains(line, "severity=critical Disk: hot") {
		t.Errorf("line = %q", line)
	}
}

func TestChannelsFromConfig(t *testing.T) {
	cfg := config.Defaults()
	if len(Channels(cfg)) != 0 {
		t.Error("defaults must have no channel")
	}
	cfg.Webhook.Enabled, cfg.Syslog.Enabled, cfg.Ntfy.Enabled = true, true, true
	var names []string
	for _, c := range Channels(cfg) {
		names = append(names, c.Name())
	}
	if strings.Join(names, ",") != "ntfy,webhook,syslog" {
		t.Errorf("channels %v", names)
	}
}
