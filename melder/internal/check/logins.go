package check

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"nasmelder/internal/config"
	"nasmelder/internal/model"
)

// Logins counts failed logins (SSH, nasportal, Samba) in the journal.
type Logins struct{ Cfg config.Logins }

func (*Logins) Name() string { return "logins" }

// journal identifiers per source. OpenSSH ≥ 9.8 logs from "sshd-session".
var loginIdentifiers = map[string][]string{
	"ssh":       {"sshd", "sshd-session"},
	"nasportal": {"nasportal"},
	"samba":     {"smbd", "samba"},
}

// sambaUnit: Samba writes to the journal via sd_journal_send; entries are
// also matched by unit in case SYSLOG_IDENTIFIER is missing.
const sambaUnit = "smbd.service"

// Failure is one failed login.
type Failure struct {
	Source string // ssh, nasportal, samba
	IP     string
	User   string
}

type journalEntry struct {
	Message    json.RawMessage `json:"MESSAGE"`
	Identifier string          `json:"SYSLOG_IDENTIFIER"`
	Unit       string          `json:"_SYSTEMD_UNIT"`
}

// message decodes MESSAGE, which journald stores as a string or, for
// non-UTF-8 data, as an array of bytes.
func (e journalEntry) message() string {
	if len(e.Message) == 0 {
		return ""
	}
	switch e.Message[0] {
	case '"':
		var s string
		_ = json.Unmarshal(e.Message, &s)
		return s
	case '[':
		var b []byte
		var ints []int
		if json.Unmarshal(e.Message, &ints) == nil {
			for _, v := range ints {
				b = append(b, byte(v))
			}
		}
		return string(b)
	}
	return ""
}

var (
	sshFailedRe   = regexp.MustCompile(`Failed \S+ for (?:invalid user )?(.*?) from (\S+) port (\d+)`)
	sshInvalidRe  = regexp.MustCompile(`Invalid user (.*?) from (\S+) port (\d+)`)
	sshClosedRe   = regexp.MustCompile(`(?:Connection closed|Disconnected) by (?:authenticating|invalid) user (.*?) (\S+) port (\d+) \[preauth\]`)
	sshAcceptedRe = regexp.MustCompile(`Accepted \S+ for (\S+) from (\S+) port (\d+)`)
	portalRe      = regexp.MustCompile(`login failed user=("(?:[^"\\]|\\.)*"|\S*) ip=(\S+?):?(?:\s|$)`)
	sambaStatusRe = regexp.MustCompile(`status \[(NT_STATUS_\w+)\]`)
	sambaHostRe   = regexp.MustCompile(`remote host \[(ipv[46]:[^\]]+)\]`)
	sambaUserRe   = regexp.MustCompile(`user \[([^\]]*)\]\\\[([^\]]*)\]`)
)

// sshConn collects the log lines of one SSH connection (ip:port).
type sshConn struct {
	ip, user string
	failed   int
	flagged  bool // invalid user / closed while authenticating
	accepted bool
	order    int
}

// sambaAddr extracts the IP from "ipv4:1.2.3.4:445" or "ipv6:fe80::1:445".
func sambaAddr(s string) string {
	s = strings.TrimPrefix(strings.TrimPrefix(s, "ipv4:"), "ipv6:")
	if i := strings.LastIndexByte(s, ':'); i > 0 {
		s = s[:i]
	}
	return strings.Trim(s, "[]")
}

// ParseJournal extracts failed logins from `journalctl -o json` output.
// SSH attempts are counted per connection: every "Failed …" line counts, a
// connection with only "Invalid user"/"closed while authenticating" counts
// once.
func ParseJournal(out []byte, sources []string) []Failure {
	want := map[string]string{}
	for _, s := range sources {
		for _, id := range loginIdentifiers[s] {
			want[id] = s
		}
	}
	var fails []Failure
	conns := map[string]*sshConn{}
	var sambaClassic, sambaJSON []Failure
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	n := 0
	for sc.Scan() {
		var e journalEntry
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			continue
		}
		src := want[e.Identifier]
		if src == "" && e.Unit == sambaUnit && contains(sources, "samba") {
			src = "samba"
		}
		msg := e.message()
		switch src {
		case "ssh":
			conn := func(ip, port string) *sshConn {
				k := ip + "|" + port
				c := conns[k]
				if c == nil {
					n++
					c = &sshConn{ip: ip, order: n}
					conns[k] = c
				}
				return c
			}
			if m := sshFailedRe.FindStringSubmatch(msg); m != nil {
				c := conn(m[2], m[3])
				c.failed++
				c.user = m[1]
			} else if m := sshInvalidRe.FindStringSubmatch(msg); m != nil {
				c := conn(m[2], m[3])
				c.flagged = true
				c.user = m[1]
			} else if m := sshClosedRe.FindStringSubmatch(msg); m != nil {
				c := conn(m[2], m[3])
				c.flagged = true
				if c.user == "" {
					c.user = m[1]
				}
			} else if m := sshAcceptedRe.FindStringSubmatch(msg); m != nil {
				conn(m[2], m[3]).accepted = true
			}
		case "nasportal":
			if m := portalRe.FindStringSubmatch(msg); m != nil {
				user := m[1]
				if u, err := strconv.Unquote(user); err == nil {
					user = u
				}
				fails = append(fails, Failure{Source: "nasportal", IP: m[2], User: user})
			}
		case "samba":
			if rest, ok := strings.CutPrefix(strings.TrimSpace(msg), "JSON Authentication:"); ok {
				var j struct {
					Authentication struct {
						Status        string `json:"status"`
						RemoteAddress string `json:"remoteAddress"`
						ClientAccount string `json:"clientAccount"`
					} `json:"Authentication"`
				}
				if json.Unmarshal([]byte(rest), &j) == nil && j.Authentication.Status != "" && j.Authentication.Status != "NT_STATUS_OK" {
					sambaJSON = append(sambaJSON, Failure{Source: "samba", IP: sambaAddr(j.Authentication.RemoteAddress), User: j.Authentication.ClientAccount})
				}
				continue
			}
			if !strings.Contains(msg, "Auth:") {
				continue
			}
			st := sambaStatusRe.FindStringSubmatch(msg)
			if st == nil || st[1] == "NT_STATUS_OK" {
				continue
			}
			f := Failure{Source: "samba"}
			if m := sambaHostRe.FindStringSubmatch(msg); m != nil {
				f.IP = sambaAddr(m[1])
			}
			if m := sambaUserRe.FindStringSubmatch(msg); m != nil {
				f.User = m[2]
			}
			sambaClassic = append(sambaClassic, f)
		}
	}
	// SSH connections in order of appearance.
	list := make([]*sshConn, 0, len(conns))
	for _, c := range conns {
		list = append(list, c)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].order < list[j].order })
	for _, c := range list {
		cnt := c.failed
		if cnt == 0 && c.flagged && !c.accepted {
			cnt = 1
		}
		for i := 0; i < cnt; i++ {
			fails = append(fails, Failure{Source: "ssh", IP: c.ip, User: c.user})
		}
	}
	// Samba may log the same attempt in both formats: prefer the classic one.
	if len(sambaClassic) > 0 {
		fails = append(fails, sambaClassic...)
	} else {
		fails = append(fails, sambaJSON...)
	}
	return fails
}

func (c *Logins) Run(ctx context.Context, env *Env) []model.Result {
	args := []string{"-o", "json", "-q", "--no-pager",
		fmt.Sprintf("--since=-%ds", int(c.Cfg.Window.D().Seconds())),
		"--output-fields=MESSAGE,SYSLOG_IDENTIFIER,_SYSTEMD_UNIT"}
	for _, s := range c.Cfg.Sources {
		for _, id := range loginIdentifiers[s] {
			args = append(args, "SYSLOG_IDENTIFIER="+id)
		}
	}
	if contains(c.Cfg.Sources, "samba") {
		// "+" = OR: identifiers above or anything from smbd.service.
		args = append(args, "+", "_SYSTEMD_UNIT="+sambaUnit)
	}
	o, err := env.Sys.Run(ctx, "journalctl", args...)
	if err == nil && o.ExitCode != 0 && !(len(o.Stdout) == 0 && strings.Contains(o.Stderr, "No entries")) {
		err = fmt.Errorf("journalctl endete mit Code %d: %s", o.ExitCode, oneLine(o.Stderr))
	}
	if err != nil {
		return []model.Result{toolError("logins", "logins", "Anmeldungen", err, "systemd")}
	}
	return []model.Result{c.Evaluate(ParseJournal(o.Stdout, c.Cfg.Sources))}
}

type counted struct {
	name string
	n    int
}

func topCounts(m map[string]int, max int) []counted {
	var l []counted
	for k, v := range m {
		l = append(l, counted{k, v})
	}
	sort.Slice(l, func(i, j int) bool {
		if l[i].n != l[j].n {
			return l[i].n > l[j].n
		}
		return l[i].name < l[j].name
	})
	if len(l) > max {
		l = l[:max]
	}
	return l
}

func joinCounts(l []counted) string {
	parts := make([]string, len(l))
	for i, c := range l {
		parts[i] = fmt.Sprintf("%s (%d)", c.name, c.n)
	}
	return strings.Join(parts, ", ")
}

var sourceLabel = map[string]string{"ssh": "SSH", "nasportal": "nasportal", "samba": "Samba"}

// windowPhrase returns the dative phrase after "In": "der letzten Stunde",
// "den letzten 30 Minuten", "den letzten 2 Tagen".
func windowPhrase(d time.Duration) string {
	switch {
	case d == time.Hour:
		return "der letzten Stunde"
	case d == 24*time.Hour:
		return "den letzten 24 Stunden"
	case d%(24*time.Hour) == 0:
		return fmt.Sprintf("den letzten %d Tagen", d/(24*time.Hour))
	case d%time.Hour == 0:
		return fmt.Sprintf("den letzten %d Stunden", d/time.Hour)
	}
	return fmt.Sprintf("den letzten %d Minuten", int(d.Minutes()))
}

// Evaluate compares the number of failures in the window with the threshold.
func (c *Logins) Evaluate(fails []Failure) model.Result {
	byIP, byUser, bySrc := map[string]int{}, map[string]int{}, map[string]int{}
	total := 0
	for _, f := range fails {
		if contains(c.Cfg.IgnoreIPs, f.IP) {
			continue
		}
		total++
		ip := f.IP
		if ip == "" {
			ip = "unbekannt"
		}
		byIP[ip]++
		if f.User != "" {
			byUser[f.User]++
		}
		bySrc[sourceLabel[f.Source]]++
	}
	window := windowPhrase(c.Cfg.Window.D())
	if total == 0 {
		return okResult("logins", "logins", "Keine fehlgeschlagenen Anmeldungen", "In "+window+" gab es keine fehlgeschlagenen Anmeldungen.")
	}
	var src []string
	for _, s := range topCounts(bySrc, 3) {
		src = append(src, fmt.Sprintf("%s %d", s.name, s.n))
	}
	text := fmt.Sprintf("In %s gab es %d fehlgeschlagene %s (%s). Adressen: %s.", window, total,
		plural(int64(total), "Anmeldung", "Anmeldungen"), strings.Join(src, ", "), joinCounts(topCounts(byIP, 5)))
	if len(byUser) > 0 {
		text += " Benutzernamen: " + joinCounts(topCounts(byUser, 5)) + "."
	}
	lvl := model.OK
	if total >= c.Cfg.Threshold {
		lvl = model.Warn
	}
	if c.Cfg.CriticalThreshold > 0 && total >= c.Cfg.CriticalThreshold {
		lvl = model.Critical
	}
	if lvl == model.OK {
		return okResult("logins", "logins", fmt.Sprintf("%d fehlgeschlagene %s", total, plural(int64(total), "Anmeldung", "Anmeldungen")),
			text+fmt.Sprintf(" Das liegt unter der Meldeschwelle von %d.", c.Cfg.Threshold))
	}
	if allLocal(byIP) {
		return problem("logins", "logins", lvl, fmt.Sprintf("%d fehlgeschlagene Anmeldungen aus dem eigenen Netz", total),
			text+" Alle Versuche kommen aus dem eigenen Netz.",
			"Meist hat ein Gerät ein altes Passwort gespeichert und probiert es immer wieder; das kann das Konto sperren oder echte Angriffe in der Menge verstecken.",
			"Nachsehen, welches Gerät die genannte Adresse hat (Router, Geräteliste), und dort das Passwort korrigieren. Ist das Verhalten bekannt und harmlos, die Adresse in /etc/nasmelder/config.toml unter [checks.logins] ignore_ips eintragen.")
	}
	return problem("logins", "logins", lvl, fmt.Sprintf("%d fehlgeschlagene Anmeldungen", total), text,
		"Kommen die Versuche von fremden Adressen aus dem Internet, probiert jemand Passwörter durch; mit einem schwachen Passwort käme er hinein.",
		"Im Router prüfen, ob SSH, die Weboberfläche oder die Freigaben ins Internet freigegeben sind, und das abschalten. Das Passwort der genannten Benutzer ändern, falls es schwach ist. Eigene Adressen (Tippfehler) in /etc/nasmelder/config.toml unter [checks.logins] ignore_ips eintragen.")
}

// allLocal reports whether every address is in a private, loopback or
// link-local range (no attempts from the internet).
func allLocal(byIP map[string]int) bool {
	if len(byIP) == 0 {
		return false
	}
	for ip := range byIP {
		a, err := netip.ParseAddr(ip)
		if err != nil {
			return false
		}
		a = a.Unmap()
		if !(a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast()) {
			return false
		}
	}
	return true
}
