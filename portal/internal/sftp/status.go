package sftp

import (
	"context"
	"net/netip"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// ---------------------------------------------------------------- sign-in log

var (
	fromRe     = regexp.MustCompile(`\sfrom ([0-9A-Fa-f:.]+) port \d+`)
	acceptedRe = regexp.MustCompile(`^Accepted (\S+) for ([A-Za-z0-9._-]+)(?: from [0-9A-Fa-f:.]+ port \d+ ssh2)(?:: \S+ (\S+))?`)
	failedRe   = regexp.MustCompile(`^Failed (\S+) for (invalid user )?(.+)$`)
	invalidRe  = regexp.MustCompile(`^Invalid user (.*)$`)
	deniedRe   = regexp.MustCompile(`^User (.+) from ([0-9A-Fa-f:.]+) not allowed because`)
)

// safeText shortens and cleans a name that came from the network (a user name chosen by an attacker).
func safeText(v string, max int) string {
	v = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == utf8.RuneError {
			return -1
		}
		return r
	}, v)
	if utf8.RuneCountInString(v) > max {
		v = string([]rune(v)[:max])
	}
	return v
}

// ParseLog turns lines of `journalctl -u ananas-sftp.service -o short-iso` into events, oldest first. The address is
// the LAST "from <address> port <n>" of a line: a user name chosen by an attacker can contain such text, the real
// address comes after it. Only the events of the sign-in are kept; nothing else of the line is returned.
func ParseLog(lines []string) []LogEntry {
	var out []LogEntry
	for _, l := range lines {
		ts, rest, ok := strings.Cut(l, " ")
		if !ok {
			continue
		}
		t, err := time.Parse("2006-01-02T15:04:05-0700", ts)
		if err != nil {
			if t, err = time.Parse(time.RFC3339, ts); err != nil {
				continue
			}
		}
		// "host sshd-session[123]: message"
		_, msg, ok := strings.Cut(rest, "]: ")
		if !ok {
			continue
		}
		if g := deniedRe.FindStringSubmatch(msg); g != nil {
			if ip, err := netip.ParseAddr(g[2]); err == nil {
				out = append(out, LogEntry{Time: t.Format(time.RFC3339), Result: "denied", Account: safeText(g[1], 40), IP: ip.Unmap().String()})
			}
			continue
		}
		all := fromRe.FindAllStringSubmatchIndex(msg, -1)
		if len(all) == 0 {
			continue
		}
		last := all[len(all)-1]
		ip, perr := netip.ParseAddr(msg[last[2]:last[3]])
		if perr != nil {
			continue
		}
		head := msg[:last[0]] // everything before the final " from <ip> port <n>"
		e := LogEntry{Time: t.Format(time.RFC3339), IP: ip.Unmap().String()}
		switch {
		case strings.HasPrefix(msg, "Accepted "):
			g := acceptedRe.FindStringSubmatch(msg)
			if g == nil {
				continue
			}
			e.Result, e.Method, e.Account, e.Fingerprint = "accepted", g[1], safeText(g[2], 40), safeText(g[3], 80)
		case strings.HasPrefix(msg, "Failed "):
			g := failedRe.FindStringSubmatch(head)
			if g == nil {
				continue
			}
			e.Result, e.Method, e.Account = "failed", g[1], safeText(g[3], 40)
			if g[2] != "" {
				e.Result = "unknown_user"
			}
		case strings.HasPrefix(msg, "Invalid user "):
			g := invalidRe.FindStringSubmatch(head)
			if g == nil {
				continue
			}
			e.Result, e.Account = "unknown_user", safeText(g[1], 40)
		default:
			continue
		}
		out = append(out, e)
	}
	return out
}

// Log returns the last sign-ins, newest first (at most LogKept).
func (s *Service) Log(ctx context.Context) ([]LogEntry, error) {
	lines, err := s.journalLines(ctx)
	if err != nil {
		return []LogEntry{}, nil
	}
	ev := ParseLog(lines)
	out := make([]LogEntry, 0, LogKept)
	for i := len(ev) - 1; i >= 0 && len(out) < LogKept; i-- {
		out = append(out, ev[i])
	}
	return out, nil
}

func (s *Service) journalLines(ctx context.Context) ([]string, error) {
	if s.Run == nil {
		return nil, nil
	}
	out, err := s.Run(ctx, "", "journalctl", "-u", UnitName, "--no-pager", "-q", "-o", "short-iso", "-n", "4000")
	if err != nil {
		return nil, err
	}
	return strings.Split(out, "\n"), nil
}

// connections counts the established connections to the port (ss; -1 when it cannot be asked).
func (s *Service) connections(ctx context.Context) int {
	if s.Run == nil {
		return -1
	}
	out, err := s.Run(ctx, "", "ss", "-Htn", "state", "established", "sport", "=", ":"+strconv.Itoa(s.port()))
	if err != nil {
		return -1
	}
	n := 0
	for _, l := range strings.Split(out, "\n") {
		if strings.TrimSpace(l) != "" {
			n++
		}
	}
	return n
}

// ---------------------------------------------------------------- status

func keyViews(ks []Key) []KeyView {
	out := make([]KeyView, 0, len(ks))
	for _, k := range ks {
		out = append(out, KeyView{Type: k.Type, Bits: k.Bits, Fingerprint: k.Fingerprint, Comment: k.Comment})
	}
	return out
}

// shareInfos lists what can be offered, and why something cannot.
func (s *Service) shareInfos(e env) []ShareInfo {
	out := []ShareInfo{{Name: "homes", Offered: true, Own: true}}
	vol, verr := s.real(s.volume())
	for _, sh := range e.list {
		si := ShareInfo{Name: sh.Name, Path: sh.Path, ForceUser: sh.ForceUser}
		switch {
		case sh.Path == "" || strings.Contains(sh.Path, "%"):
			si.Why = "no_folder"
		case verr != nil:
			si.Why = "volume_missing"
		default:
			if rp, err := s.real(sh.Path); err != nil {
				si.Why = "folder_missing"
			} else if f := s.sourceCheck("", rp, vol); f != nil && f.Code != "other_home" {
				si.Why = f.Code
			} else if f != nil {
				si.Why = "other_home"
			} else {
				si.Offered = true
			}
		}
		out = append(out, si)
	}
	return out
}

// Status reads everything the page shows. It changes nothing.
func (s *Service) Status(ctx context.Context) Status {
	st := s.loadState()
	e, _ := s.env()
	out := Status{Enabled: true, Port: s.port(), Passwords: s.Passwords, Accounts: []AccountView{}, Shares: []ShareInfo{}, Users: []string{},
		Findings: []Finding{}, Recent: []LogEntry{}, Connections: -1, Max: Limits{Accounts: MaxAccounts, Grants: MaxGrants, Keys: MaxKeys}}
	out.Service = s.unitInfo(ctx)
	out.Service.Desired = st.ServiceOn
	out.HostKey = s.hostKeyFingerprint()
	w, _ := s.compute(st, e)
	last := map[string]string{}
	if lines, err := s.journalLines(ctx); err == nil {
		ev := ParseLog(lines)
		for _, x := range ev {
			if x.Result == "accepted" {
				last[x.Account] = x.Time
			}
		}
		for i := len(ev) - 1; i >= 0 && len(out.Recent) < 10; i-- {
			out.Recent = append(out.Recent, ev[i])
		}
	}
	for _, a := range st.Accounts {
		out.Accounts = append(out.Accounts, AccountView{Name: a.Name, Comment: a.Comment, Keys: keyViews(a.Keys), Password: a.Password, Active: a.Active,
			Expires: a.Expires, State: w.states[a.Name], Grants: append([]Grant{}, a.Grants...), Mounts: w.views[a.Name], LastLogin: last[a.Name], Created: a.Created})
	}
	out.Shares = s.shareInfos(e)
	have := map[string]bool{}
	for _, a := range st.Accounts {
		have[a.Name] = true
	}
	for _, u := range e.list2() {
		if have[u] {
			continue
		}
		if _, f := checkUser(u, e.users); f == nil {
			out.Users = append(out.Users, u)
		}
	}
	sort.Strings(out.Users)
	if out.Service.Active == "active" {
		out.Connections = s.connections(ctx)
	}
	if s.Exposure != nil {
		out.Exposure = s.Exposure(s.port())
	} else {
		out.Exposure = Exposure{State: "unknown"}
	}
	out.Findings = s.findings(st, w)
	if sn, ok := s.loadSnapshot(); ok {
		out.Revert = &RevertInfo{Title: sn.Title, Time: sn.Time, User: sn.User}
	}
	return out
}

func (e env) list2() []string {
	out := make([]string, 0, len(e.users))
	for n := range e.users {
		if nameRe.MatchString(n) {
			out = append(out, n)
		}
	}
	return out
}

// findings are problems of the installation: the chroot tree must belong to the system and be closed for others.
func (s *Service) findings(st State, w wanted) []Finding {
	out := []Finding{}
	if _, err := os.Stat(s.p("/" + chrootBase)); err == nil {
		if err := s.checkDir("/" + chrootBase); err != nil {
			out = append(out, fnd("tree_unsafe", "detail", err.Error()))
		}
		for _, c := range w.chroots {
			if _, err := os.Lstat(s.p(c)); err == nil {
				if err := s.checkDir(c); err != nil {
					out = append(out, fnd("tree_unsafe", "detail", err.Error()))
				}
			}
		}
	}
	if st.ServiceOn && len(w.eff) == 0 {
		out = append(out, fnd("service_idle"))
	}
	return out
}

// hostKeyFingerprint is the fingerprint of the host key (what a client shows on the first connection).
func (s *Service) hostKeyFingerprint() string {
	b, err := os.ReadFile(s.p("/" + hostKey + ".pub"))
	if err != nil {
		return ""
	}
	ks, err := parseKeys([]string{strings.TrimSpace(string(b))})
	if err != nil || len(ks) != 1 {
		return ""
	}
	return ks[0].Fingerprint
}
