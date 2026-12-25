package cloudsync

import (
	"regexp"
	"sort"
	"strings"
)

const masked = "***"

const labelEnd = `(?:token|secret|key|pass|password|passwd|credentials?|bearer|key_id|keyid|key_pem)`

var (
	// -----BEGIN ... PRIVATE KEY----- blocks (also with escaped line ends)
	pemRe = regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?(-----END [A-Z ]*PRIVATE KEY-----|$)`)
	// Authorization: Bearer abc / Authorization: Basic abc: the whole rest of the line
	authRe = regexp.MustCompile(`(?i)(authorization["']?\s*[:=]\s*)[^\r\n]*`)
	// JSON and escaped JSON: "access_token":"abc", \"refresh_token\":\"abc\"
	jsonRe = regexp.MustCompile(`(?i)((?:\\?["'])[A-Za-z0-9_.-]*(?:token|secret|key|pass(?:word|wd)?|credential|signature|auth)[A-Za-z0-9_.-]*(?:\\?["'])\s*:\s*(?:\\?"))((?:[^"\\]|\\.)*?)(\\?")`)
	// label = value and label: value; the label must END with the secret word (so "NoCredentialProviders: no valid
	// providers" stays readable but "secret_access_key=abc" and "--s3-secret-access-key: abc" do not)
	pairEqRe = regexp.MustCompile(`(?i)(\b[A-Za-z0-9_.-]*` + labelEnd + `\s*[=:]\s*)("[^"]*"|'[^']*'|[^\s,;"'}\]]+)`)
	// label value (command line style "--s3-secret-access-key abc"): only when the value looks like a secret
	pairWsRe = regexp.MustCompile(`(?i)(\b[A-Za-z0-9_.-]*` + labelEnd + `[ \t]+)([^\s"',;]{6,})`)
	// https://user:password@host
	urlUserRe = regexp.MustCompile(`(?i)(https?://|sftp://|ftp://)([^/\s:@]+):([^/\s@]+)@`)
	// AWS style access key ids and long base64-like blobs after "key" words are covered above; ids on their own:
	akiaRe = regexp.MustCompile(`\b(AKIA|ASIA)[0-9A-Z]{16}\b`)
	// Google and Microsoft tokens that stand alone
	ya29Re = regexp.MustCompile(`\bya29\.[A-Za-z0-9._~+/=-]{10,}`)
	jwtRe  = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]*`)
)

// Mask removes secrets from rclone output before it is shown, logged or stored. known are the secret values of the
// connection the text belongs to (they are removed wherever they appear); the patterns catch the rest: everything
// that follows a word like token, secret, key, pass or Authorization.
func Mask(text string, known ...string) string {
	if text == "" {
		return text
	}
	// longest first, so a part of a secret does not break the removal of the whole
	k := make([]string, 0, len(known))
	for _, v := range known {
		if len(v) >= 4 {
			k = append(k, v)
		}
	}
	sort.Slice(k, func(i, j int) bool { return len(k[i]) > len(k[j]) })
	for _, v := range k {
		text = strings.ReplaceAll(text, v, masked)
		// the same value inside JSON text has escapes
		if e := strings.ReplaceAll(strings.ReplaceAll(v, `\`, `\\`), `"`, `\"`); e != v {
			text = strings.ReplaceAll(text, e, masked)
		}
	}
	text = pemRe.ReplaceAllString(text, masked)
	text = authRe.ReplaceAllString(text, "${1}"+masked)
	text = jsonRe.ReplaceAllString(text, "${1}"+masked+"${3}")
	text = urlUserRe.ReplaceAllString(text, "${1}${2}:"+masked+"@")
	text = pairEqRe.ReplaceAllStringFunc(text, func(m string) string {
		sub := pairEqRe.FindStringSubmatch(m)
		if len(sub) < 3 || strings.Contains(sub[2], masked) {
			return m
		}
		return sub[1] + masked
	})
	text = pairWsRe.ReplaceAllStringFunc(text, func(m string) string {
		sub := pairWsRe.FindStringSubmatch(m)
		if len(sub) < 3 || strings.Contains(sub[2], masked) {
			return m
		}
		if len(sub[2]) < 12 && !strings.ContainsAny(sub[2], "0123456789") {
			return m
		}
		return sub[1] + masked
	})
	text = akiaRe.ReplaceAllString(text, masked)
	text = ya29Re.ReplaceAllString(text, masked)
	text = jwtRe.ReplaceAllString(text, masked)
	return text
}

// Short cuts a text to max runes and one paragraph.
func Short(text string, max int) string {
	text = strings.TrimSpace(text)
	if r := []rune(text); len(r) > max {
		text = string(r[:max]) + "…"
	}
	return text
}
