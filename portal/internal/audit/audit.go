// Package audit writes the change log /var/log/nasportal/audit.log: one JSON
// object per line for every action that changes something.
package audit

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"nasportal/internal/model"
)

// Log appends entries to a file (or keeps them in memory when Path is empty,
// used by the mock).
type Log struct {
	Path string
	mu   sync.Mutex
	mem  []model.AuditEntry
}

// Redacted parameter names are never written.
var secret = map[string]bool{"password": true, "new_password": true, "secret": true, "token": true,
	"code": true, "recovery_codes": true, "access_key": true, "secret_key": true, "repo_password": true,
	"secret_access_key": true, "env": true, "email": true, "api_key": true,
	// hosting: database and SFTP secrets (none is expected in a request, the names are blocked for safety)
	"db_password": true, "root_password": true, "private_key": true, "credentials": true,
	// SFTP access of the device: public keys of a form (never wanted in the log, the answer shows fingerprints only)
	"add_keys": true, "keys": true, "authorized_keys": true}

// Clean removes secrets and limits string lengths.
func Clean(params map[string]any) map[string]any {
	if len(params) == 0 {
		return nil
	}
	out := make(map[string]any, len(params))
	for k, v := range params {
		if secret[strings.ToLower(k)] {
			out[k] = "***"
			continue
		}
		switch x := v.(type) {
		case string:
			if len(x) > 300 {
				v = x[:300] + "…"
			}
		case map[string]any:
			v = Clean(x)
		case []any:
			v = cleanList(x)
		case []string:
			l := make([]any, len(x))
			for i := range x {
				l[i] = x[i]
			}
			v = cleanList(l)
		}
		out[k] = v
	}
	return out
}

// listItemMax is the longest string kept inside a list (cron commands, paths, patterns): the list inputs are the
// place where long free text with pasted secrets ends up.
const listItemMax = 80

var secretText = []*regexp.Regexp{
	// name=value and name: value for names that carry a secret (also --password=..., -p style is not guessed)
	regexp.MustCompile(`(?i)((?:pass(?:word|wd)?|pwd|token|secret|api[_-]?key|access[_-]?key|auth(?:orization)?|credential)s?["']?\s*[=:]\s*)("[^"]*"|'[^']*'|\S+)`),
	// --password value, --token value
	regexp.MustCompile(`(?i)(--?(?:pass(?:word|wd)?|token|secret|api-?key)\s+)(\S+)`),
	// user:password@host in a URL
	regexp.MustCompile(`(://[^/\s:@]+:)[^/\s@]+(@)`),
	// Authorization: Bearer xxxx
	regexp.MustCompile(`(?i)(bearer\s+)[A-Za-z0-9._~+/=-]{8,}`),
}

// MaskText hides the values of well-known secret patterns in free text.
func MaskText(t string) string {
	t = secretText[3].ReplaceAllString(t, "${1}***")
	t = secretText[0].ReplaceAllString(t, "${1}***")
	t = secretText[1].ReplaceAllString(t, "${1}***")
	t = secretText[2].ReplaceAllString(t, "${1}***${2}")
	return t
}

// cleanList shortens and masks the strings of a list (recursively).
func cleanList(in []any) []any {
	out := make([]any, len(in))
	for i, v := range in {
		switch x := v.(type) {
		case string:
			x = MaskText(x)
			if r := []rune(x); len(r) > listItemMax {
				x = string(r[:listItemMax]) + "…"
			}
			out[i] = x
		case map[string]any:
			c := Clean(x)
			for k, e := range c {
				if str, ok := e.(string); ok {
					str = MaskText(str)
					if r := []rune(str); len(r) > listItemMax {
						str = string(r[:listItemMax]) + "…"
					}
					c[k] = str
				}
			}
			out[i] = c
		case []any:
			out[i] = cleanList(x)
		default:
			out[i] = v
		}
	}
	return out
}

// Write records one action. Errors writing the file are returned but must not
// stop the action itself (the caller logs them).
func (l *Log) Write(a model.Actor, action string, params map[string]any, err error, job string) error {
	e := model.AuditEntry{Time: time.Now().Format(time.RFC3339), User: a.User, IP: a.IP, Action: action,
		Params: Clean(params), Result: "ok", JobID: job, Tenant: a.Tenant, ActingAs: a.ActingAs}
	if err != nil {
		e.Result, e.Error = "error", err.Error()
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.Path == "" {
		l.mem = append(l.mem, e)
		if len(l.mem) > 2000 {
			l.mem = l.mem[len(l.mem)-2000:]
		}
		return nil
	}
	b, _ := json.Marshal(e)
	if err := os.MkdirAll(filepath.Dir(l.Path), 0o750); err != nil {
		return err
	}
	f, ferr := os.OpenFile(l.Path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o640)
	if ferr != nil {
		return ferr
	}
	defer f.Close()
	_, werr := f.Write(append(b, '\n'))
	return werr
}

// Tail returns the last n entries, newest last.
func (l *Log) Tail(n int) ([]model.AuditEntry, error) {
	if n <= 0 || n > 5000 {
		n = 500
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.Path == "" {
		start := len(l.mem) - n
		if start < 0 {
			start = 0
		}
		return append([]model.AuditEntry(nil), l.mem[start:]...), nil
	}
	data, err := os.ReadFile(l.Path)
	if err != nil {
		if os.IsNotExist(err) {
			return []model.AuditEntry{}, nil
		}
		return nil, err
	}
	var all []model.AuditEntry
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		var e model.AuditEntry
		if json.Unmarshal(sc.Bytes(), &e) == nil {
			all = append(all, e)
		}
	}
	if len(all) > n {
		all = all[len(all)-n:]
	}
	if all == nil {
		all = []model.AuditEntry{}
	}
	return all, nil
}
