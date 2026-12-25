package guard

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"nasportal/internal/config"
)

// fakeRun records every call; no real nft, systemd-run or journalctl is ever started.
type fakeRun struct {
	mu      sync.Mutex
	calls   []string
	loaded  bool
	fs      *MemFS
	failOn  string // substring of a call that fails
	journal string
}

func (f *fakeRun) run(_ context.Context, name string, args ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	call := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, call)
	if f.failOn != "" && strings.Contains(call, f.failOn) {
		return "boom", errors.New("exit 1")
	}
	switch {
	case name == "nft" && len(args) >= 3 && args[0] == "list":
		if !f.loaded {
			return "", errors.New("no such table")
		}
	case name == "nft" && len(args) == 2 && args[0] == "-f":
		b, _ := f.fs.Read(strings.TrimPrefix(args[1], "/mem/"))
		f.loaded = strings.Contains(string(b), "chain input")
	case name == "journalctl":
		return f.journal, nil
	}
	return "", nil
}

func (f *fakeRun) has(sub string) bool {
	for _, c := range f.calls {
		if strings.Contains(c, sub) {
			return true
		}
	}
	return false
}

func (f *fakeRun) count(sub string) int {
	n := 0
	for _, c := range f.calls {
		if strings.Contains(c, sub) {
			n++
		}
	}
	return n
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func newMgr(t *testing.T, mut func(*config.Guard)) (*Manager, *fakeRun, *clock) {
	t.Helper()
	cfg := config.Guard{Table: "ananas_guard", Login: true, Threshold: 3, SSHThreshold: 5, WindowMinutes: 60, BanMinutes: 60, MaxBanHours: 24, ConfirmSeconds: 90}
	if mut != nil {
		mut(&cfg)
	}
	never, bad := NeverList([]string{"192.168.1.0/24", "10.213.218.0/24", "192.168.1.52"})
	if len(bad) != 0 {
		t.Fatal(bad)
	}
	fs := &MemFS{}
	fr := &fakeRun{fs: fs}
	ck := &clock{time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)}
	return &Manager{Cfg: cfg, Never: never, FS: fs, Run: fr.run, Self: "/usr/bin/nasportal", ConfigPath: "/etc/nasportal/config.toml", Now: ck.now}, fr, ck
}

// activate walks through apply and confirm.
func activate(t *testing.T, m *Manager) {
	t.Helper()
	if _, err := m.Apply(context.Background(), 90, "admin"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Confirm(context.Background(), "admin"); err != nil {
		t.Fatal(err)
	}
}

func TestRulesOrderAndContent(t *testing.T) {
	never, _ := NeverList([]string{"192.168.1.0/24", "10.213.218.0/24", "192.168.1.52"})
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	rules, err := Rules(Params{Table: "ananas_guard", Never: never, Now: now, Bans: []Ban{
		{Addr: "203.0.113.9", Until: now.Add(time.Hour)},
		{Addr: "2001:db8:1:2::/64", Until: now.Add(2 * time.Hour)},
		{Addr: "198.51.100.1", Until: now.Add(-time.Minute)}, // expired
		{Addr: "192.168.1.77", Until: now.Add(time.Hour)},    // protected: not loaded
	}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"table inet ananas_guard\ndelete table inet ananas_guard\n", "set ban4 { type ipv4_addr; flags interval, timeout; elements = { 203.0.113.9 timeout 3601s } }",
		"set ban6 { type ipv6_addr; flags interval, timeout; elements = { 2001:db8:1:2::/64 timeout 7201s } }", "hook input priority -10"} {
		if !strings.Contains(rules, want) {
			t.Errorf("missing %q in\n%s", want, rules)
		}
	}
	for _, no := range []string{"198.51.100.1", "192.168.1.77 timeout"} {
		if strings.Contains(rules, no) {
			t.Errorf("must not contain %q", no)
		}
	}
	// the exceptions stand BEFORE the drops
	drop := strings.Index(rules, "@ban4 drop")
	for _, ex := range []string{`iifname "lo" accept`, "@never4 accept", "@never6 accept", "tcp dport { 2200, 2222 } accept", "udp dport { 51820 } accept"} {
		i := strings.Index(rules, ex)
		if i < 0 || i > drop {
			t.Errorf("%q must come before the drop (at %d, drop at %d)", ex, i, drop)
		}
	}
	for _, net := range []string{"127.0.0.0/8", "192.168.1.0/24", "10.213.218.0/24", "::1", "fe80::/10"} {
		if !strings.Contains(rules, net) {
			t.Errorf("never set misses %s", net)
		}
	}
	if strings.Contains(rules, "192.168.1.52,") || strings.Contains(rules, ", 192.168.1.52") {
		t.Error("an address inside a never network must be compacted away")
	}
	if _, err := Rules(Params{Table: "x; flush ruleset"}); err == nil {
		t.Error("table name must be validated")
	}
}

func TestParseTargetMapped(t *testing.T) {
	for in, want := range map[string]string{"::ffff:192.168.1.5": "192.168.1.5/32", "::ffff:10.0.0.0/104": "10.0.0.0/8", "2001:db8::1": "2001:db8::1/128", "203.0.113.7": "203.0.113.7/32", "fe80::1%eth0": "fe80::1/128"} {
		p, err := ParseTarget(in)
		if err != nil || p.String() != want {
			t.Errorf("%s -> %v %v, want %s", in, p, err, want)
		}
	}
	for _, bad := range []string{"", "x", "1.2.3.4; reboot", "::ffff:0:0/64", "1.2.3.4/33"} {
		if _, err := ParseTarget(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestNeverNeverBanned(t *testing.T) {
	m, fr, _ := newMgr(t, nil)
	activate(t, m)
	ctx := context.Background()
	for _, ip := range []string{"192.168.1.5", "::ffff:192.168.1.5", "::ffff:10.213.218.2", "10.213.218.2", "127.0.0.1", "::1", "::ffff:127.0.0.1", "fe80::1", "192.168.1.0/24", "192.168.1.52", "0.0.0.0", "224.0.0.1"} {
		if _, err := m.Ban(ctx, ip, 60, "x", "admin"); err == nil {
			t.Errorf("manual ban of %s accepted", ip)
		}
		for i := 0; i < 10; i++ {
			if b, _ := m.Report(ctx, "login", ip, ""); b {
				t.Errorf("report banned %s", ip)
			}
		}
	}
	if fr.has("add element") {
		t.Errorf("a protected source reached nft: %v", fr.calls)
	}
	st, _ := m.Status(ctx)
	if len(st.Bans) != 0 {
		t.Errorf("bans: %v", st.Bans)
	}
	// a network that merely contains a protected address is protected, too
	if _, err := m.Ban(ctx, "192.168.0.0/16", 60, "", ""); err == nil {
		t.Error("too wide")
	}
	if _, err := m.Ban(ctx, "10.213.218.0/25", 60, "", ""); err == nil || fr.has("add element") {
		t.Error("network inside never_ban banned")
	}
}

func TestApplyConfirmRevertFlow(t *testing.T) {
	m, fr, _ := newMgr(t, nil)
	ctx := context.Background()
	st, err := m.Apply(ctx, 90, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if !st.Pending || !st.Loaded || st.Enabled {
		t.Errorf("after apply: %+v", st)
	}
	// order: check, arm timer, load
	ic, ir, il := -1, -1, -1
	for i, c := range fr.calls {
		switch {
		case strings.HasPrefix(c, "nft -c -f"):
			ic = i
		case strings.HasPrefix(c, "systemd-run"):
			ir = i
		case strings.HasPrefix(c, "nft -f"):
			il = i
		}
	}
	if !(ic >= 0 && ic < ir && ir < il) {
		t.Errorf("order wrong: %v", fr.calls)
	}
	if !fr.has("--unit=nasportal-guard-rollback --on-active=90") || !fr.has("-- /usr/bin/nasportal guard revert --config /etc/nasportal/config.toml") {
		t.Errorf("timer call: %v", fr.calls)
	}
	if _, err := m.Apply(ctx, 90, ""); err == nil {
		t.Error("second apply while pending")
	}
	// not confirmed: revert removes the table
	st, err = m.Revert(ctx, "")
	if err != nil || st.Loaded || st.Pending || st.Enabled {
		t.Fatalf("after revert: %+v %v", st, err)
	}
	// confirmed: stays and is wanted at boot
	st, _ = m.Apply(ctx, 90, "admin")
	st, err = m.Confirm(ctx, "admin")
	if err != nil || !st.Enabled || st.Pending || !st.Loaded {
		t.Fatalf("after confirm: %+v %v", st, err)
	}
	if !fr.has("systemctl stop nasportal-guard-rollback.timer") {
		t.Error("timer not stopped")
	}
	if _, err := m.Confirm(ctx, ""); err == nil {
		t.Error("confirm without pending")
	}
	// a second activation that is reverted goes back to the confirmed one
	fr.calls = nil
	m.Apply(ctx, 90, "")
	st, _ = m.Revert(ctx, "")
	if !st.Enabled || !st.Loaded {
		t.Errorf("revert of a re-apply must keep the confirmed guard: %+v", st)
	}
	// emergency off
	st, err = m.Off(ctx, "admin")
	if err != nil || st.Loaded || st.Enabled {
		t.Fatalf("off: %+v %v", st, err)
	}
	b, _ := m.FS.Read("guard.json")
	if !strings.Contains(string(b), `"decided":true`) {
		t.Error("off must be remembered")
	}
}

func TestApplyFailuresLoadNothing(t *testing.T) {
	m, fr, _ := newMgr(t, nil)
	fr.failOn = "nft -c -f"
	if _, err := m.Apply(context.Background(), 90, ""); err == nil || fr.has("systemd-run") || fr.loaded {
		t.Errorf("rejected rules must stop before the timer: %v", fr.calls)
	}
	fr.failOn = "systemd-run"
	fr.calls = nil
	if _, err := m.Apply(context.Background(), 90, ""); err == nil || fr.loaded {
		t.Errorf("no timer, no rules: %v", fr.calls)
	}
	fr.failOn = "nft -f"
	fr.calls = nil
	if _, err := m.Apply(context.Background(), 90, ""); err == nil || !fr.has("systemctl stop nasportal-guard-rollback.timer") {
		t.Errorf("failed load must stop the timer: %v", fr.calls)
	}
}

func TestReportEscalationAndDecay(t *testing.T) {
	m, fr, ck := newMgr(t, nil)
	ctx := context.Background()
	if b, _ := m.Report(ctx, "login", "203.0.113.9", ""); b || fr.has("add element") {
		t.Fatal("off: nothing may happen")
	}
	activate(t, m)
	ip := "203.0.113.9"
	for i := 1; i <= 2; i++ {
		if b, err := m.Report(ctx, "login", ip, "lockout"); b || err != nil {
			t.Fatalf("report %d: %v %v", i, b, err)
		}
	}
	b, err := m.Report(ctx, "login", ip, "lockout")
	if !b || err != nil {
		t.Fatalf("third report: %v %v", b, err)
	}
	if !fr.has("nft add element inet ananas_guard ban4 { 203.0.113.9 timeout 3600s }") {
		t.Errorf("calls: %v", fr.calls)
	}
	// while banned further reports do not count
	for i := 0; i < 10; i++ {
		m.Report(ctx, "login", ip, "")
	}
	if fr.count("add element") != 1 {
		t.Errorf("counted while banned: %v", fr.calls)
	}
	// second offence after expiry: 2 h, third 4 h ... capped at 24 h
	want := []time.Duration{2 * time.Hour, 4 * time.Hour, 8 * time.Hour, 16 * time.Hour, 24 * time.Hour, 24 * time.Hour}
	for _, w := range want {
		ck.t = ck.t.Add(25 * time.Hour)
		for i := 0; i < 3; i++ {
			m.Report(ctx, "login", ip, "")
		}
		st, _ := m.Status(ctx)
		if len(st.Bans) != 1 || st.Bans[0].Until.Sub(st.Bans[0].Since) != w {
			t.Fatalf("want ban of %v, have %+v", w, st.Bans)
		}
	}
	// a quiet week forgets the offences
	ck.t = ck.t.Add(8 * 24 * time.Hour)
	for i := 0; i < 3; i++ {
		m.Report(ctx, "login", ip, "")
	}
	st, _ := m.Status(ctx)
	if len(st.Bans) != 1 || st.Bans[0].Until.Sub(st.Bans[0].Since) != time.Hour {
		t.Errorf("offences must decay: %+v", st.Bans)
	}
	// the window: failures spread over more than T minutes do not add up
	m2, _, ck2 := newMgr(t, nil)
	activate(t, m2)
	for i := 0; i < 5; i++ {
		ck2.t = ck2.t.Add(31 * time.Minute)
		if b, _ := m2.Report(ctx, "login", "198.51.100.7", ""); b {
			t.Error("counted outside the window")
		}
	}
	// a source switched off is ignored
	m3, fr3, _ := newMgr(t, func(c *config.Guard) { c.Login = false })
	activate(t, m3)
	for i := 0; i < 5; i++ {
		m3.Report(ctx, "login", "198.51.100.8", "")
	}
	if fr3.has("add element") {
		t.Error("login source is off")
	}
	if _, err := m3.Report(ctx, "x; reboot", "198.51.100.8", ""); err == nil {
		t.Error("unknown source")
	}
	if _, err := m3.Report(ctx, "login", "not-an-ip; reboot", ""); err == nil {
		t.Error("bad address")
	}
}

func TestIPv6WidenedTo64(t *testing.T) {
	m, fr, _ := newMgr(t, nil)
	activate(t, m)
	for i := 0; i < 3; i++ {
		m.Report(context.Background(), "login", "2001:db8:5:6:aaaa:bbbb:cccc:dddd", "")
	}
	if !fr.has("add element inet ananas_guard ban6 { 2001:db8:5:6::/64 timeout 3600s }") {
		t.Errorf("calls: %v", fr.calls)
	}
}

func TestManualBanUnban(t *testing.T) {
	m, fr, _ := newMgr(t, nil)
	ctx := context.Background()
	if _, err := m.Ban(ctx, "203.0.113.50", 30, "", "admin"); err == nil {
		t.Fatal("inactive guard must refuse manual bans")
	}
	activate(t, m)
	st, err := m.Ban(ctx, "203.0.113.50", 30, "scanner\nwith newline", "admin")
	if err != nil || len(st.Bans) != 1 || !st.Bans[0].Manual || strings.ContainsAny(st.Bans[0].Reason, "\n") {
		t.Fatalf("%+v %v", st, err)
	}
	if !fr.has("ban4 { 203.0.113.50 timeout 1800s }") {
		t.Error(fr.calls)
	}
	// a wider ban replaces the narrow one (nft interval sets must not overlap)
	if _, err := m.Ban(ctx, "203.0.113.0/24", 60, "", "admin"); err != nil {
		t.Fatal(err)
	}
	if !fr.has("delete element inet ananas_guard ban4 { 203.0.113.50 }") {
		t.Error("narrow ban not removed first")
	}
	st, _ = m.Status(ctx)
	if len(st.Bans) != 1 || st.Bans[0].Addr != "203.0.113.0/24" {
		t.Errorf("%+v", st.Bans)
	}
	st, err = m.Unban(ctx, "203.0.113.0/24", "admin")
	if err != nil || len(st.Bans) != 0 || !fr.has("delete element inet ananas_guard ban4 { 203.0.113.0/24 }") {
		t.Errorf("%+v %v %v", st, err, fr.calls)
	}
	if _, err := m.Unban(ctx, "203.0.113.0/24", "admin"); err == nil {
		t.Error("unban of unknown")
	}
	// expired by itself
	m.Ban(ctx, "203.0.113.60", 5, "", "")
	m.Now = func() time.Time { return time.Date(2026, 12, 2, 13, 0, 0, 0, time.UTC) }
	st, _ = m.Status(ctx)
	if len(st.Bans) != 0 {
		t.Errorf("expired ban still listed: %+v", st.Bans)
	}
}

func TestOffWithBrokenState(t *testing.T) {
	m, fr, _ := newMgr(t, nil)
	m.FS.Write("guard.json", []byte("{ not json"))
	if _, err := m.Status(context.Background()); err == nil {
		t.Error("status of a broken state must say so")
	}
	if _, err := m.Off(context.Background(), "cli"); err != nil {
		t.Fatalf("off must work with a broken state: %v", err)
	}
	if !fr.has("nft -f /mem/guard-remove.nft") {
		t.Error(fr.calls)
	}
	// the removal file deletes the table and nothing else
	if rm, _ := Remove("ananas_guard"); rm != "table inet ananas_guard\ndelete table inet ananas_guard\n" {
		t.Error(rm)
	}
}

func TestRestoreAndRecover(t *testing.T) {
	m, fr, _ := newMgr(t, nil)
	ctx := context.Background()
	if did, err := m.Restore(ctx); did || err != nil || len(fr.calls) != 0 {
		t.Fatalf("off: restore must do nothing, %v %v %v", did, err, fr.calls)
	}
	activate(t, m)
	m.Ban(ctx, "203.0.113.50", 30, "", "")
	fr.loaded, fr.calls = false, nil // reboot
	did, err := m.Restore(ctx)
	if !did || err != nil || !fr.loaded || fr.has("systemd-run") {
		t.Fatalf("restore: %v %v %v", did, err, fr.calls)
	}
	if b, _ := m.FS.Read("guard.nft"); !strings.Contains(string(b), "203.0.113.50 timeout") {
		t.Error("bans should be loaded with their remaining time")
	}
	// [guard].enabled = true without any decision loads at boot, an Off wins over it
	m2, fr2, _ := newMgr(t, func(c *config.Guard) { c.Enabled = true })
	if did, _ := m2.Restore(ctx); !did || !fr2.loaded {
		t.Error("config enabled")
	}
	m2.Off(ctx, "")
	fr2.loaded = false
	if did, _ := m2.Restore(ctx); did {
		t.Error("off must win over the configuration")
	}
	// helper start: an unconfirmed activation is reverted
	m3, fr3, _ := newMgr(t, nil)
	m3.Apply(ctx, 90, "")
	if did, err := m3.RecoverOnStart(ctx); !did || err != nil || fr3.loaded {
		t.Errorf("recover: %v %v", did, err)
	}
}

func TestSettings(t *testing.T) {
	m, _, _ := newMgr(t, nil)
	ctx := context.Background()
	bad := []Settings{{Threshold: 0, SSHThreshold: 5, WindowMinutes: 60, BanMinutes: 60, MaxBanHours: 24},
		{Threshold: 3, SSHThreshold: 5, WindowMinutes: 0, BanMinutes: 60, MaxBanHours: 24},
		{Threshold: 3, SSHThreshold: 5, WindowMinutes: 60, BanMinutes: 600, MaxBanHours: 1}}
	for _, s := range bad {
		if _, err := m.SetSettings(ctx, s, ""); err == nil {
			t.Errorf("accepted %+v", s)
		}
	}
	st, err := m.SetSettings(ctx, Settings{Login: true, SSH: true, Threshold: 2, SSHThreshold: 4, WindowMinutes: 30, BanMinutes: 10, MaxBanHours: 2}, "admin")
	if err != nil || st.Settings.Threshold != 2 || !st.Settings.SSH || st.Defaults.Threshold != 3 {
		t.Fatalf("%+v %v", st, err)
	}
}

func TestSSHParseAndScan(t *testing.T) {
	cases := map[string]string{
		"Failed password for root from 203.0.113.9 port 4444 ssh2":                               "203.0.113.9",
		"Failed password for invalid user admin from 2001:db8::5 port 22 ssh2":                   "2001:db8::5",
		"Invalid user test from 198.51.100.4 port 51234":                                         "198.51.100.4",
		"Failed password for invalid user x from 8.8.8.8 port 1 from 203.0.113.9 port 4444 ssh2": "203.0.113.9", // user name that fakes the text
		"Failed password for root from ::ffff:192.168.1.9 port 5 ssh2":                           "192.168.1.9",
	}
	for line, want := range cases {
		a, ok := ParseSSHFailure(line)
		if !ok || a != netip.MustParseAddr(want) {
			t.Errorf("%q -> %v %v, want %s", line, a, ok, want)
		}
	}
	for _, line := range []string{"Accepted password for root from 203.0.113.9 port 4444 ssh2", "Connection closed by 1.2.3.4 port 5", "Failed password for root", ""} {
		if _, ok := ParseSSHFailure(line); ok {
			t.Errorf("%q must not count", line)
		}
	}
	m, fr, _ := newMgr(t, func(c *config.Guard) { c.SSH = true })
	activate(t, m)
	var lines []string
	for i := 0; i < 5; i++ {
		lines = append(lines, "Failed password for root from 203.0.113.9 port 4444 ssh2", "Failed password for root from 192.168.1.9 port 4444 ssh2")
	}
	fr.journal = strings.Join(lines, "\n")
	n, err := m.ScanSSH(context.Background())
	if err != nil || n != 1 {
		t.Fatalf("scan: %d %v", n, err)
	}
	if !fr.has("ban4 { 203.0.113.9 timeout 3600s }") || fr.count("add element") != 1 {
		t.Errorf("calls: %v", fr.calls)
	}
	if !fr.has("journalctl --no-pager -q -o cat --since @") {
		t.Error("journal call")
	}
	// the second sshd of the SFTP access (internal/sftp) is read as well, next to the administrator's
	if !fr.has("-u ssh.service -u sshd.service -u ananas-sftp.service") {
		t.Error("the SFTP sshd is not read by the guard")
	}
	// switch off: no journal access at all
	m4, fr4, _ := newMgr(t, nil)
	activate(t, m4)
	if n, _ := m4.ScanSSH(context.Background()); n != 0 || fr4.has("journalctl") {
		t.Error("ssh source is off by default")
	}
}

func TestStatusFile(t *testing.T) {
	dir := t.TempDir()
	m, _, _ := newMgr(t, nil)
	m.StatusFile = dir + "/guard.json"
	if _, err := m.Status(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := readFile(m.StatusFile); err == nil {
		t.Error("an unused guard writes no status file")
	}
	activate(t, m)
	m.Ban(context.Background(), "203.0.113.50", 30, "x", "admin")
	b, err := readFile(m.StatusFile)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"enabled": true`, `"active": true`, `"bans": 1`, `"bans_24h": 1`, `"addr": "203.0.113.50"`, `"last_ban"`, `"updated"`} {
		if !strings.Contains(b, want) {
			t.Errorf("status file misses %s:\n%s", want, b)
		}
	}
}
