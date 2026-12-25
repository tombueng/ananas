package logs

import (
	"regexp"
	"strings"
)

// Mask removes credentials from a log line: values after password / secret / token / key
// words, Authorization and Cookie headers, bearer tokens, JWTs, passwords in URLs, private
// key headers and long hex or base64 strings after such words. The server applies it to every
// line before it is sent or searched, so a search cannot probe a masked value.
func Mask(s string) string {
	if len(s) < 6 || !maybeSecret(s) {
		return s
	}
	for _, r := range maskRules {
		s = r.re.ReplaceAllString(s, r.to)
	}
	return s
}

// words that may introduce a secret; a line without any of them is returned as it is
var secretHints = []string{"pass", "secret", "token", "key", "author", "cookie", "bearer", "eyj", "private", "://", "cred", "sig", "hash", "salt", "pwd"}

func maybeSecret(s string) bool {
	l := strings.ToLower(s)
	for _, h := range secretHints {
		if strings.Contains(l, h) {
			return true
		}
	}
	return false
}

const mark = "***"

var maskRules = []struct {
	re *regexp.Regexp
	to string
}{
	// private key blocks
	{regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*`), "[private key removed]"},
	// Authorization: Bearer abc / Basic abc / Token abc
	{regexp.MustCompile(`(?i)\b((?:proxy-)?authorization["']?\s*[:=]\s*["']?)(?:(?:bearer|basic|digest|token|negotiate|ntlm)\s+)?[^\s,;"']+`), "${1}" + mark},
	// Cookie: a=b; c=d  (the rest of the line)
	{regexp.MustCompile(`(?i)\b((?:set-)?cookie["']?\s*:\s*)[^\r\n]+`), "${1}" + mark},
	// password=abc, "token":"abc", api_key: 'abc', client_secret="a b"
	{regexp.MustCompile(`(?i)(\b[\w.-]*(?:password|passwd|passphrase|secret|token|api[_-]?key|access[_-]?key|private[_-]?key|credentials?|session[_-]?id)[\w.-]*["']?\s*[:=]\s*)("[^"]*"|'[^']*'|[^\s"',;&]+)`), "${1}" + mark},
	// bearer abc...
	{regexp.MustCompile(`(?i)\b(bearer\s+)[A-Za-z0-9._~+/=-]{8,}`), "${1}" + mark},
	// JSON web tokens
	{regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]*`), mark},
	// user:password@host in URLs
	{regexp.MustCompile(`(://[^/\s:@]+:)[^@\s/]+@`), "${1}" + mark + "@"},
	// long hex or base64 strings after key words ("key: AAAAB3Nza...", "secret 3f2a...")
	{regexp.MustCompile(`(?i)\b(key|secret|token|password|passwd|hash|signature|sig|salt|auth)\b([^A-Za-z0-9+/=_-]{1,6})(?:[A-Fa-f0-9]{32,}|[A-Za-z0-9+/_-]{32,}={0,2})`), "${1}${2}" + mark},
}
