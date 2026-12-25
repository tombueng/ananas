package logs

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ---------------------------------------------------------------- nginx

var (
	accessRe = regexp.MustCompile(`^(\S+) \S+ \S+ \[([^\]]+)\] "([^"]*)" (\d{3}) `)
	errorRe  = regexp.MustCompile(`^(\d{4}/\d{2}/\d{2} \d{2}:\d{2}:\d{2}) \[(\w+)\] (\d+)#\d+: (.*)$`)
)

var nginxLevel = map[string]int{"emerg": 0, "alert": 1, "crit": 2, "error": 3, "warn": 4, "notice": 5, "info": 6, "debug": 7}

// ParseNginxAccess turns lines of the combined log format into entries; level by status
// (5xx error, 4xx warning). Lines that do not fit are kept with the time of the previous
// line, never dropped silently.
func ParseNginxAccess(lines []string, src string, fallback int64) []Entry {
	out := make([]Entry, 0, len(lines))
	last := fallback
	for _, l := range lines {
		e := Entry{T: last, Src: src, P: 6, Ident: "nginx", Msg: l}
		if m := accessRe.FindStringSubmatch(l); m != nil {
			if t, err := time.Parse("02/Jan/2006:15:04:05 -0700", m[2]); err == nil {
				e.T = t.UnixMilli()
				last = e.T
			}
			st, _ := strconv.Atoi(m[4])
			switch {
			case st >= 500:
				e.P = 3
			case st >= 400:
				e.P = 4
			}
		}
		out = append(out, e)
	}
	return out
}

// ParseNginxError parses the error log; times are in loc (the container's zone, UTC unless
// the site sets TZ).
func ParseNginxError(lines []string, src string, loc *time.Location, fallback int64) []Entry {
	if loc == nil {
		loc = time.UTC
	}
	out := make([]Entry, 0, len(lines))
	last := fallback
	for _, l := range lines {
		e := Entry{T: last, Src: src, P: 3, Ident: "nginx", Msg: l}
		if m := errorRe.FindStringSubmatch(l); m != nil {
			if t, err := time.ParseInLocation("2006/01/02 15:04:05", m[1], loc); err == nil {
				e.T = t.UnixMilli()
				last = e.T
			}
			if p, ok := nginxLevel[m[2]]; ok {
				e.P = p
			}
			e.Msg = "[" + m[2] + "] " + m[4]
		}
		out = append(out, e)
	}
	return out
}

// ---------------------------------------------------------------- docker

var (
	levelFatalRe = regexp.MustCompile(`(?i)\b(fatal|panic|emerg(ency)?|critical)\b`)
	levelErrRe   = regexp.MustCompile(`(?i)\b(error|err|exception|traceback)\b|level=error`)
	levelWarnRe  = regexp.MustCompile(`(?i)\bwarn(ing)?\b`)
	levelDbgRe   = regexp.MustCompile(`(?i)\b(debug|trace)\b`)
)

// TextLevel guesses a syslog priority from a free-form line.
func TextLevel(s string) int {
	switch {
	case levelFatalRe.MatchString(s):
		return 2
	case levelErrRe.MatchString(s):
		return 3
	case levelWarnRe.MatchString(s):
		return 4
	case levelDbgRe.MatchString(s):
		return 7
	}
	return 6
}

// ParseDocker reads the lines of docker logs --timestamps (RFC 3339 first).
func ParseDocker(lines []string, src, name string) []Entry {
	out := make([]Entry, 0, len(lines))
	var last int64
	for _, l := range lines {
		e := Entry{Src: src, Ident: name}
		if i := strings.IndexByte(l, ' '); i > 20 && i < 40 {
			if t, err := time.Parse(time.RFC3339Nano, l[:i]); err == nil {
				e.T = t.UnixMilli()
				l = l[i+1:]
			}
		}
		if e.T == 0 {
			e.T = last
		}
		last = e.T
		e.Msg = l
		e.P = TextLevel(l)
		out = append(out, e)
	}
	return out
}

// ---------------------------------------------------------------- sign-ins

var (
	sshOKRe      = regexp.MustCompile(`^Accepted (\S+) for (\S+) from (\S+) port \d+`)
	sshFailRe    = regexp.MustCompile(`^Failed (\S+) for (?:invalid user )?(\S+) from (\S+) port \d+`)
	sshInvalidRe = regexp.MustCompile(`^Invalid user (\S*) from (\S+)`)
	sshAbortRe   = regexp.MustCompile(`^(?:Connection closed by|Disconnected from) authenticating user (\S+) (\S+) port \d+`)
)

// ParseSSH recognises the sign-in lines of sshd; ok is false for everything else.
func ParseSSH(msg string) (AuthInfo, bool) {
	if m := sshOKRe.FindStringSubmatch(msg); m != nil {
		return AuthInfo{Via: "ssh", Method: m[1], OK: true, User: m[2], IP: m[3]}, true
	}
	if m := sshFailRe.FindStringSubmatch(msg); m != nil {
		return AuthInfo{Via: "ssh", Method: m[1], User: m[2], IP: m[3]}, true
	}
	if m := sshInvalidRe.FindStringSubmatch(msg); m != nil {
		return AuthInfo{Via: "ssh", Method: "invalid user", User: m[1], IP: m[2]}, true
	}
	if m := sshAbortRe.FindStringSubmatch(msg); m != nil {
		return AuthInfo{Via: "ssh", Method: "aborted", User: m[1], IP: m[2]}, true
	}
	return AuthInfo{}, false
}

var (
	smbHeadRe = regexp.MustCompile(`^\[(\d{4}/\d{2}/\d{2} \d{2}:\d{2}:\d{2})(?:\.\d+)?,\s*\d+[^\]]*\]\s*(.*)$`)
	smbAuthRe = regexp.MustCompile(`(?i)authentication for user \[([^\]]*)\]\s*->\s*\[[^\]]*\](?:\s*->\s*\[[^\]]*\])?\s*(succeeded|FAILED)`)
	smbHostRe = regexp.MustCompile(`(?:remote host|client|from) \[(?:ipv[46]:)?([0-9a-fA-F:.]+?)(?::\d+)?\]`)
)

// ParseSamba finds the authentication results in a Samba log (log level 2 and up writes
// "check_ntlm_password: authentication for user [x] -> [x] -> [x] succeeded" or "... FAILED
// with error ..."). A record is its header line plus the indented lines after it.
func ParseSamba(lines []string, src string, loc *time.Location, fallback int64) []Entry {
	if loc == nil {
		loc = time.UTC
	}
	var out []Entry
	flush := func(t int64, rec []string) {
		if len(rec) == 0 {
			return
		}
		text := strings.Join(rec, " ")
		m := smbAuthRe.FindStringSubmatch(text)
		if m == nil {
			return
		}
		ok := strings.EqualFold(m[2], "succeeded")
		info := AuthInfo{Via: "samba", Method: "ntlm", OK: ok, User: m[1]}
		if h := smbHostRe.FindStringSubmatch(text); h != nil {
			info.IP = h[1]
		}
		p := 6
		if !ok {
			p = 4
		}
		out = append(out, Entry{T: t, Src: src, P: p, Ident: "smbd", Msg: strings.TrimSpace(text), Auth: &info})
	}
	var rec []string
	cur := fallback
	for _, l := range lines {
		if m := smbHeadRe.FindStringSubmatch(l); m != nil {
			flush(cur, rec)
			cur = fallback
			if t, err := time.ParseInLocation("2006/01/02 15:04:05", m[1], loc); err == nil {
				cur = t.UnixMilli()
			}
			rec = []string{m[2]}
			continue
		}
		if rec != nil {
			rec = append(rec, strings.TrimSpace(l))
		}
	}
	flush(cur, rec)
	return out
}
