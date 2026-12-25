// Package melder connects the portal to nasmelder: it reads the status file
// zustand.json and edits ONLY the notification channels ([ntfy] and [mail])
// in /etc/nasmelder/config.toml. Everything else in the file – comments,
// checks, thresholds – stays byte for byte as it is.
//
// Secrets (ntfy token, SMTP password) are never returned. They are written
// to separate files with mode 0600, as nasmelder requires.
package melder

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"nasportal/internal/model"
)

// Default secret files, used when the configuration names none.
const (
	DefaultTokenFile    = "/etc/nasmelder/ntfy-token"
	DefaultPasswordFile = "/etc/nasmelder/smtp-passwort"
)

// ---------------- status ----------------

type rawCheck struct {
	Key        string    `json:"key"`
	Check      string    `json:"check"`
	CheckLabel string    `json:"check_label"`
	Level      string    `json:"level"`
	Title      string    `json:"title"`
	Text       string    `json:"text"`
	Action     string    `json:"action"`
	Log        string    `json:"log"`
	Since      time.Time `json:"since"`
	LastCheck  time.Time `json:"last_check"`
	Notified   string    `json:"notified"`
}

type rawStatus struct {
	Version   int            `json:"version"`
	Generated time.Time      `json:"generated"`
	NextCheck time.Time      `json:"next_check"`
	Level     string         `json:"level"`
	Counts    map[string]int `json:"counts"`
	Notify    map[string]any `json:"notify"`
	Checks    []rawCheck     `json:"checks"`
}

func ts(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.RFC3339)
}

// ReadStatus reads zustand.json. A missing file gives Available=false.
func ReadStatus(path string, now time.Time) model.MelderStatus {
	st := model.MelderStatus{File: path, Checks: []model.MelderCheck{}}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			st.Error = "nasmelder status file missing – nasmelder not installed or not running"
		} else {
			st.Error = err.Error()
		}
		return st
	}
	var raw rawStatus
	if err := json.Unmarshal(data, &raw); err != nil {
		st.Error = "status file unreadable: " + err.Error()
		return st
	}
	if raw.Version != 1 {
		st.Error = fmt.Sprintf("unknown status format version %d", raw.Version)
		return st
	}
	st.Available = true
	st.Generated, st.NextCheck, st.Level = ts(raw.Generated), ts(raw.NextCheck), raw.Level
	if !raw.Generated.IsZero() {
		st.Age = now.Sub(raw.Generated).Round(time.Second).Seconds()
	}
	st.Counts, st.Notify = raw.Counts, raw.Notify
	for _, c := range raw.Checks {
		st.Checks = append(st.Checks, model.MelderCheck{Key: c.Key, Check: c.Check, CheckLabel: c.CheckLabel,
			Level: c.Level, Title: c.Title, Text: c.Text, Action: c.Action, Log: c.Log, Since: ts(c.Since),
			LastCheck: ts(c.LastCheck), Notified: c.Notified})
	}
	return st
}

// ---------------- channels ----------------

type fileNtfy struct {
	Enabled   bool     `toml:"enabled"`
	URL       string   `toml:"url"`
	Topic     string   `toml:"topic"`
	TokenFile string   `toml:"token_file"`
	Tags      []string `toml:"tags"`
	Click     string   `toml:"click"`
}

type fileMail struct {
	Enabled      bool     `toml:"enabled"`
	Host         string   `toml:"host"`
	Port         int      `toml:"port"`
	Security     string   `toml:"security"`
	Username     string   `toml:"username"`
	PasswordFile string   `toml:"password_file"`
	From         string   `toml:"from"`
	To           []string `toml:"to"`
}

type fileCfg struct {
	Ntfy fileNtfy `toml:"ntfy"`
	Mail fileMail `toml:"mail"`
}

// Secrets names the secret files of a configuration.
type Secrets struct {
	TokenFile    string
	PasswordFile string
}

// nasmelder defaults for keys missing in the file
func defaults() fileCfg {
	return fileCfg{Ntfy: fileNtfy{URL: "https://ntfy.sh", Tags: []string{"nas"}},
		Mail: fileMail{Port: 587, PasswordFile: DefaultPasswordFile}}
}

// ParseChannels reads the channel settings (without secret values).
func ParseChannels(data []byte) (model.MelderChannels, Secrets, error) {
	c := defaults()
	// unknown keys of other sections are fine here; nasmelder checks them
	if _, err := toml.Decode(string(data), &c); err != nil {
		return model.MelderChannels{}, Secrets{}, fmt.Errorf("config.toml: %w", err)
	}
	ch := model.MelderChannels{
		Ntfy: model.MelderNtfy{Enabled: c.Ntfy.Enabled, URL: c.Ntfy.URL, Topic: c.Ntfy.Topic, Tags: c.Ntfy.Tags, Click: c.Ntfy.Click},
		Mail: model.MelderMail{Enabled: c.Mail.Enabled, Host: c.Mail.Host, Port: c.Mail.Port, Security: c.Mail.Security,
			Username: c.Mail.Username, From: c.Mail.From, To: c.Mail.To},
	}
	if ch.Ntfy.Tags == nil {
		ch.Ntfy.Tags = []string{}
	}
	if ch.Mail.To == nil {
		ch.Mail.To = []string{}
	}
	return ch, Secrets{TokenFile: c.Ntfy.TokenFile, PasswordFile: c.Mail.PasswordFile}, nil
}

// SecretPresent reports whether a secret file exists and is not empty.
func SecretPresent(path string) bool {
	if path == "" {
		return false
	}
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular() && st.Size() > 0
}

var (
	topicRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	hostRe  = regexp.MustCompile(`^[A-Za-z0-9.-]{1,253}$|^\[[0-9A-Fa-f:.]+\]$`)
	mailRe  = regexp.MustCompile(`^[^\s@<>"',;]{1,64}@[A-Za-z0-9.-]{1,253}$`)
)

func hasCtl(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

func httpURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" && u.User == nil
}

// Validate checks the requested channels. tokenSet/passwordSet say whether
// a secret will exist after saving.
func Validate(ch model.MelderChannels, tokenSet, passwordSet bool) error {
	var errs []string
	bad := func(f string, a ...any) { errs = append(errs, fmt.Sprintf(f, a...)) }
	n := ch.Ntfy
	for name, v := range map[string]string{"ntfy.url": n.URL, "ntfy.topic": n.Topic, "ntfy.click": n.Click,
		"mail.host": ch.Mail.Host, "mail.username": ch.Mail.Username, "mail.from": ch.Mail.From, "mail.security": ch.Mail.Security} {
		if hasCtl(v) || len(v) > 300 {
			bad("%s: invalid characters or too long", name)
		}
	}
	if n.URL != "" && !httpURL(n.URL) {
		bad("ntfy.url must be an http(s) address")
	}
	if n.Topic != "" && !topicRe.MatchString(n.Topic) {
		bad("ntfy.topic: 1–64 characters A–Z, a–z, 0–9, _ and -")
	}
	if n.Enabled && (n.URL == "" || n.Topic == "") {
		bad("ntfy: url and topic are required when enabled")
	}
	if n.Click != "" && !httpURL(n.Click) {
		bad("ntfy.click must be empty or an http(s) address")
	}
	if len(n.Tags) > 10 {
		bad("ntfy.tags: at most 10")
	}
	for _, t := range n.Tags {
		if t == "" || len(t) > 40 || hasCtl(t) || strings.Contains(t, ",") {
			bad("ntfy.tags: %q is not allowed", t)
		}
	}
	if len(n.Token) > 200 || strings.ContainsAny(n.Token, " \t\r\n") || hasCtl(n.Token) {
		bad("ntfy token: no spaces, at most 200 characters")
	}

	m := ch.Mail
	if m.Host != "" && !hostRe.MatchString(m.Host) {
		bad("mail.host: not a host name")
	}
	if m.Port < 1 || m.Port > 65535 {
		bad("mail.port must be between 1 and 65535")
	}
	switch m.Security {
	case "", "starttls", "tls", "none":
	default:
		bad("mail.security must be empty, starttls, tls or none")
	}
	if m.From != "" && !mailRe.MatchString(m.From) {
		bad("mail.from: %q is not an address", m.From)
	}
	if len(m.To) > 20 {
		bad("mail.to: at most 20 recipients")
	}
	for _, to := range m.To {
		if !mailRe.MatchString(to) {
			bad("mail.to: %q is not an address", to)
		}
	}
	if len(m.Password) > 200 || strings.ContainsAny(m.Password, "\r\n") {
		bad("mail password: one line, at most 200 characters")
	}
	if m.Enabled {
		if m.Host == "" || m.From == "" || len(m.To) == 0 {
			bad("mail: host, from and at least one recipient are required when enabled")
		}
		if m.Username != "" && !passwordSet {
			bad("mail: a password is required when a user name is set")
		}
	}
	_ = tokenSet
	if len(errs) > 0 {
		return model.Errorf(model.KindInvalid, "%s", strings.Join(errs, "; "))
	}
	return nil
}

// ---------------- line-based TOML editing ----------------

// tomlString encodes a basic string (control characters are rejected by Validate).
func tomlString(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
}

func tomlArray(a []string) string {
	parts := make([]string, len(a))
	for i, s := range a {
		parts[i] = tomlString(s)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

// header returns the table name of a "[name]" line, or "" (also for "[[x]]").
func header(line string) (string, bool) {
	t := strings.TrimSpace(line)
	if i := strings.Index(t, "#"); i >= 0 && !strings.Contains(t[:i], `"`) {
		t = strings.TrimSpace(t[:i])
	}
	if strings.HasPrefix(t, "[[") || !strings.HasPrefix(t, "[") || !strings.HasSuffix(t, "]") {
		return "", false
	}
	return strings.TrimSpace(t[1 : len(t)-1]), true
}

// bracketDepth counts [ minus ] outside strings and comments.
func bracketDepth(s string) int {
	d := 0
	inStr := byte(0)
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case inStr != 0:
			if c == '\\' && inStr == '"' {
				i++
			} else if c == inStr {
				inStr = 0
			}
		case c == '"' || c == '\'':
			inStr = c
		case c == '#':
			return d
		case c == '[':
			d++
		case c == ']':
			d--
		}
	}
	return d
}

var keyRe = regexp.MustCompile(`^\s*([A-Za-z0-9_-]+)\s*=`)

// setKeys replaces or inserts key = value lines in one table. Values are
// already TOML-encoded. Multi-line arrays are replaced completely.
func setKeys(lines []string, table string, values map[string]string, order []string) []string {
	start, end := -1, len(lines)
	for i, l := range lines {
		name, ok := header(l)
		if !ok {
			continue
		}
		if start >= 0 {
			end = i
			break
		}
		if name == table {
			start = i
		}
	}
	if start < 0 { // table missing: append it
		out := append([]string{}, lines...)
		if len(out) > 0 && strings.TrimSpace(out[len(out)-1]) != "" {
			out = append(out, "")
		}
		out = append(out, "["+table+"]")
		for _, k := range order {
			if v, ok := values[k]; ok {
				out = append(out, k+" = "+v)
			}
		}
		return out
	}
	done := map[string]bool{}
	var body []string
	for i := start + 1; i < end; i++ {
		m := keyRe.FindStringSubmatch(lines[i])
		if m == nil {
			body = append(body, lines[i])
			continue
		}
		v, managed := values[m[1]]
		// a value may continue over several lines (arrays)
		j := i
		depth := bracketDepth(lines[i][strings.Index(lines[i], "=")+1:])
		for depth > 0 && j+1 < end {
			j++
			depth += bracketDepth(lines[j])
		}
		if !managed {
			body = append(body, lines[i:j+1]...)
		} else if !done[m[1]] {
			body = append(body, m[1]+" = "+v)
			done[m[1]] = true
		}
		i = j
	}
	// missing keys go after the last non-empty line of the table
	insert := len(body)
	for insert > 0 && strings.TrimSpace(body[insert-1]) == "" {
		insert--
	}
	var add []string
	for _, k := range order {
		if v, ok := values[k]; ok && !done[k] {
			add = append(add, k+" = "+v)
		}
	}
	body = append(body[:insert], append(add, body[insert:]...)...)
	out := append([]string{}, lines[:start+1]...)
	out = append(out, body...)
	return append(out, lines[end:]...)
}

// Apply writes the channels into the configuration text. tokenFile and
// passwordFile are the secret file paths to reference ("" = none).
func Apply(text []byte, ch model.MelderChannels, tokenFile, passwordFile string) ([]byte, error) {
	lines := strings.Split(strings.TrimRight(string(text), "\n"), "\n")
	if len(text) == 0 {
		lines = nil
	}
	n := ch.Ntfy
	if n.Tags == nil {
		n.Tags = []string{}
	}
	lines = setKeys(lines, "ntfy", map[string]string{
		"enabled": strconv.FormatBool(n.Enabled), "url": tomlString(n.URL), "topic": tomlString(n.Topic),
		"token_file": tomlString(tokenFile), "tags": tomlArray(n.Tags), "click": tomlString(n.Click),
	}, []string{"enabled", "url", "topic", "token_file", "tags", "click"})
	m := ch.Mail
	if m.To == nil {
		m.To = []string{}
	}
	lines = setKeys(lines, "mail", map[string]string{
		"enabled": strconv.FormatBool(m.Enabled), "host": tomlString(m.Host), "port": strconv.Itoa(m.Port),
		"security": tomlString(m.Security), "username": tomlString(m.Username), "password_file": tomlString(passwordFile),
		"from": tomlString(m.From), "to": tomlArray(m.To),
	}, []string{"enabled", "host", "port", "security", "username", "password_file", "from", "to"})
	out := []byte(strings.Join(lines, "\n") + "\n")

	// self-check: the result must parse and contain exactly what was asked for
	var anyDoc map[string]any
	if _, err := toml.Decode(string(out), &anyDoc); err != nil {
		return nil, model.Errorf(model.KindInternal, "edited configuration does not parse: %v", err)
	}
	got, sec, err := ParseChannels(out)
	if err != nil {
		return nil, err
	}
	want := ch
	want.Ntfy.Token, want.Ntfy.TokenSet, want.Ntfy.ClearTok = "", false, false
	want.Mail.Password, want.Mail.PasswordSet, want.Mail.ClearPass = "", false, false
	if want.Ntfy.Tags == nil {
		want.Ntfy.Tags = []string{}
	}
	if want.Mail.To == nil {
		want.Mail.To = []string{}
	}
	a, _ := json.Marshal(got)
	b, _ := json.Marshal(want)
	if string(a) != string(b) || sec.TokenFile != tokenFile || sec.PasswordFile != passwordFile {
		return nil, model.Errorf(model.KindInternal, "edited configuration differs from the request (%s / %s)", a, b)
	}
	return out, nil
}
