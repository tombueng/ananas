package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"nasmelder/internal/config"
)

// WebhookPayload is the JSON document posted by the webhook channel.
type WebhookPayload struct {
	Severity string `json:"severity"` // ok, info, warn, critical
	Title    string `json:"title"`
	Text     string `json:"text"`
	Host     string `json:"host"`
	Time     string `json:"time"`  // RFC 3339
	Check    string `json:"check"` // check name, empty if several or none
}

// Webhook posts messages as JSON to a URL.
type Webhook struct {
	Cfg    config.Webhook
	Client *http.Client
	// Backoff is the pause before a repeated attempt (default 2 s, 4 s, ...).
	Backoff time.Duration
	// Now returns the time stamp of the payload (default time.Now).
	Now func() time.Time
}

func (*Webhook) Name() string { return "webhook" }

// retryable marks failures worth another attempt (network, 429, 5xx).
type retryable struct{ error }

func (w *Webhook) Send(ctx context.Context, host string, m Message) error {
	// Re-check at send time: the URL rule must also hold for test-channel and reloads.
	if err := config.ValidateWebhookURL(w.Cfg.URL); err != nil {
		return err
	}
	now := time.Now
	if w.Now != nil {
		now = w.Now
	}
	body, err := json.Marshal(WebhookPayload{
		Severity: m.Level.String(), Title: m.Title, Text: m.Body, Host: host,
		Time: now().Format(time.RFC3339), Check: m.Check,
	})
	if err != nil {
		return err
	}
	var token string
	if w.Cfg.TokenFile != "" {
		if token, err = ReadSecret(w.Cfg.TokenFile); err != nil {
			return fmt.Errorf("Token: %w", err)
		}
	}
	backoff := w.Backoff
	if backoff == 0 {
		backoff = 2 * time.Second
	}
	var last error
	for attempt := 0; attempt <= w.Cfg.Retries; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return errors.Join(last, ctx.Err())
			case <-time.After(backoff << (attempt - 1)):
			}
		}
		last = w.post(ctx, body, token)
		var r retryable
		if last == nil || !errors.As(last, &r) {
			return last
		}
	}
	return fmt.Errorf("after %d attempts: %w", w.Cfg.Retries+1, last)
}

func (w *Webhook) post(ctx context.Context, body []byte, token string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.Cfg.URL, bytes.NewReader(body))
	if err != nil {
		return redact(err, w.Cfg.URL)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "nasmelder")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	client := w.Client
	if client == nil {
		timeout := w.Cfg.Timeout.D()
		if timeout <= 0 {
			timeout = 10 * time.Second
		}
		client = &http.Client{Timeout: timeout}
	}
	// Never follow redirects: they could carry the token to another host.
	c := *client
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := c.Do(req)
	if err != nil {
		return retryable{redact(err, w.Cfg.URL)}
	}
	defer resp.Body.Close()
	rb, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	if resp.StatusCode/100 == 2 {
		return nil
	}
	e := fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(strings.ToValidUTF8(string(rb), "")))
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return retryable{e}
	}
	return e
}

// redact replaces the URL in a transport error by scheme and host: path and
// query may hold a secret (many webhook services put the key in the path).
func redact(err error, raw string) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	msg := err.Error()
	if raw != "" {
		msg = strings.ReplaceAll(msg, raw, "<webhook-url>")
	}
	if u, perr := url.Parse(raw); perr == nil {
		if p := strings.TrimPrefix(u.RequestURI(), "/"); len(p) > 3 {
			msg = strings.ReplaceAll(msg, p, "…")
		}
	}
	return errors.New(msg)
}
