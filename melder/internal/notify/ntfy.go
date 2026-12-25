package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"nasmelder/internal/config"
)

// ReadSecret reads a password or token file. The file must not be readable
// by group or others (chmod 600); surrounding whitespace is removed.
func ReadSecret(path string) (string, error) {
	st, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if perm := st.Mode().Perm(); perm&0o077 != 0 {
		return "", fmt.Errorf("%s has overly open permissions (%04o); at most 600 is allowed: \"chmod 600 %s\"", path, perm, path)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	s := strings.TrimSpace(string(b))
	if s == "" {
		return "", fmt.Errorf("%s is empty", path)
	}
	return s, nil
}

// Ntfy publishes messages to an ntfy server (JSON publishing).
type Ntfy struct {
	Cfg    config.Ntfy
	Client *http.Client
}

func (*Ntfy) Name() string { return "ntfy" }

// ntfy turns messages over 4096 bytes into attachments; stay below.
const ntfyMaxBody = 3900

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max - len(" …")
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + " …"
}

func (n *Ntfy) Send(ctx context.Context, host string, m Message) error {
	payload := map[string]any{
		"topic":    n.Cfg.Topic,
		"title":    host + ": " + m.Title,
		"message":  truncate(m.Body, ntfyMaxBody),
		"priority": n.Cfg.Priority.For(m.Level),
		"tags":     append(append([]string{}, m.Tags...), n.Cfg.Tags...),
	}
	if n.Cfg.Click != "" {
		payload["click"] = n.Cfg.Click
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(n.Cfg.URL, "/"), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "nasmelder")
	if n.Cfg.TokenFile != "" {
		tok, err := ReadSecret(n.Cfg.TokenFile)
		if err != nil {
			return fmt.Errorf("Token: %w", err)
		}
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	client := n.Client
	if client == nil {
		client = &http.Client{Timeout: n.Cfg.Timeout.D()}
		if client.Timeout <= 0 {
			client.Timeout = 20 * time.Second
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	rb, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode/100 != 2 {
		msg := strings.TrimSpace(string(rb))
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(rb, &e) == nil && e.Error != "" {
			msg = e.Error
		}
		hint := ""
		switch resp.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			hint = " (check the token or the access rights for the topic)"
		case http.StatusTooManyRequests:
			hint = " (too many messages; server rate limit)"
		}
		return fmt.Errorf("HTTP %d: %s%s", resp.StatusCode, msg, hint)
	}
	return nil
}
