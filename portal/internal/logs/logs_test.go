package logs

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"nasportal/internal/journal"
	"nasportal/internal/model"
)

func TestMask(t *testing.T) {
	cases := []struct{ in, want string }{
		{"password=hunter2 user=x", "password=*** user=x"},
		{"login password: 'my secret phrase' ok", "login password: *** ok"},
		{`{"password":"abc123","user":"alice"}`, `{"password":***,"user":"alice"}`},
		{"GET /x?token=3f2a9c1b2d4e&a=1 HTTP/1.1", "GET /x?token=***&a=1 HTTP/1.1"},
		{"Authorization: Bearer abcdef0123456789", "Authorization: ***"},
		{"authorization=Basic dGhvbWFzOnB3", "authorization=***"},
		{"curl -H 'Authorization: Token abc123'", "curl -H 'Authorization: ***'"},
		{"Cookie: session=abc; theme=dark", "Cookie: ***"},
		{"Set-Cookie: id=1; Path=/", "Set-Cookie: ***"},
		{"client_secret=s3cr3t&grant_type=x", "client_secret=***&grant_type=x"},
		{"api_key: ABCDEF", "api_key: ***"},
		{"using bearer abcdefghijkl1234", "using bearer ***"},
		{"jwt eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJ0aG9tYXMifQ.c2lnbmF0dXJl end", "jwt *** end"},
		{"fetch https://alice:geheim@example.org/x", "fetch https://alice:***@example.org/x"},
		{"key: " + strings.Repeat("A1b2", 12), "key: ***"},
		{"secret " + strings.Repeat("ab", 20), "secret ***"},
		{"-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaA", "[private key removed]"},
		{"Accepted publickey for alice from 192.168.1.20 port 22 ssh2", "Accepted publickey for alice from 192.168.1.20 port 22 ssh2"},
		{"nothing to hide", "nothing to hide"},
		{"password", "password"},
	}
	for _, c := range cases {
		if got := Mask(c.in); got != c.want {
			t.Errorf("Mask(%q)\n got %q\nwant %q", c.in, got, c.want)
		}
	}
}

func e(t int64, src string, p int, msg string) Entry {
	return Entry{T: t, Src: src, P: p, Msg: msg, Ident: "x"}
}

func TestSelectFilters(t *testing.T) {
	a := []Entry{e(1000, "a", 6, "started"), e(2000, "a", 3, "Disk FAILED"), e(3000, "a", 4, "slow"), e(4000, "a", 7, "trace")}
	b := []Entry{e(1500, "b", 6, "hello"), e(2500, "b", 3, "failed again"), e(3000, "b", 6, "same ms")}
	run := func(q Query) []string {
		q.Sources = []string{"a", "b"}
		q, err := q.Normalize()
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, x := range Select([][]Entry{a, b}, q).Entries {
			out = append(out, x.Msg)
		}
		return out
	}
	eq := func(name string, got []string, want ...string) {
		t.Helper()
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("%s: got %v want %v", name, got, want)
		}
	}
	eq("all", run(Query{}), "started", "hello", "Disk FAILED", "failed again", "slow", "same ms", "trace")
	eq("window", run(Query{Since: 1500, Until: 3000}), "hello", "Disk FAILED", "failed again", "slow", "same ms")
	eq("error", run(Query{Level: "error"}), "Disk FAILED", "failed again")
	eq("warning", run(Query{Level: "warning"}), "Disk FAILED", "failed again", "slow")
	eq("info", run(Query{Level: "info"}), "started", "hello", "Disk FAILED", "failed again", "slow", "same ms")
	eq("text case", run(Query{Text: "FAILED"}), "Disk FAILED", "failed again")
	eq("text and level", run(Query{Text: "failed", Level: "error", Since: 2400}), "failed again")
	eq("limit newest", run(Query{Limit: 2}), "same ms", "trace")
	if _, err := (Query{Sources: []string{"a"}, Level: "loud"}).Normalize(); err == nil {
		t.Error("unknown level accepted")
	}
}

func TestSelectLimitAndPaging(t *testing.T) {
	var a, b []Entry
	for i := 0; i < 300; i++ {
		a = append(a, e(int64(1000+i/3), "a", 6, fmt.Sprintf("a%03d", i))) // several entries per millisecond
		b = append(b, e(int64(1000+i/2), "b", 6, fmt.Sprintf("b%03d", i)))
	}
	q := Query{Sources: []string{"a", "b"}, Limit: 70}
	q, _ = q.Normalize()
	var pages [][]Entry
	for n := 0; n < 20; n++ {
		r := Select([][]Entry{a, b}, q)
		pages = append(pages, r.Entries)
		if r.Older == "" {
			break
		}
		q.Before = r.Older
	}
	var got []string
	for i := len(pages) - 1; i >= 0; i-- {
		for _, x := range pages[i] {
			got = append(got, x.Msg)
		}
	}
	if len(got) != 600 {
		t.Fatalf("paging lost or repeated entries: %d of 600 in %d pages", len(got), len(pages))
	}
	seen := map[string]bool{}
	for _, m := range got {
		if seen[m] {
			t.Fatalf("duplicate %s", m)
		}
		seen[m] = true
	}
	// following: entries after a cursor, oldest first, no repeats
	q = Query{Sources: []string{"a", "b"}, Limit: 100}
	q, _ = q.Normalize()
	first := Select([][]Entry{a, b}, q)
	if first.Last == "" {
		t.Fatal("no last cursor")
	}
	a = append(a, e(1200, "a", 6, "late1"), e(1200, "a", 6, "late2"))
	q.After = first.Last
	next := Select([][]Entry{a, b}, q)
	if len(next.Entries) != 2 || next.Entries[0].Msg != "late1" || next.Entries[1].Msg != "late2" {
		t.Fatalf("follow: %+v", next.Entries)
	}
	q.After = next.Last
	if again := Select([][]Entry{a, b}, q); len(again.Entries) != 0 {
		t.Errorf("repeated: %+v", again.Entries)
	}
}

func TestNormalizeLimits(t *testing.T) {
	q, err := Query{Sources: []string{"kernel"}, Limit: 99999}.Normalize()
	if err != nil || q.Limit != MaxLimit {
		t.Errorf("limit: %v %d", err, q.Limit)
	}
	q, _ = Query{Sources: []string{"kernel"}}.Normalize()
	if q.Limit != DefaultLimit {
		t.Errorf("default %d", q.Limit)
	}
	bad := []Query{{}, {Sources: []string{"kernel"}, Boot: "-9"}, {Sources: []string{"kernel"}, Before: "x"},
		{Sources: []string{"kernel"}, Before: "1:1", After: "1:1"}, {Sources: []string{"kernel"}, Text: strings.Repeat("x", 300)},
		{Sources: []string{"kernel"}, Since: 10, Until: 5}}
	for i, b := range bad {
		if _, err := b.Normalize(); model.KindOf(err) != model.KindInvalid {
			t.Errorf("bad %d accepted: %v", i, err)
		}
	}
}

// ---------------------------------------------------------------- files

func TestReadTailBigFile(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "big.log")
	var b strings.Builder
	const n = 400000 // about 8 MB
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "line-%08d some padding text\n", i)
	}
	if err := os.WriteFile(f, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	fh, _ := os.Open(f)
	defer fh.Close()
	st, _ := fh.Stat()
	for _, max := range []int64{1000, 4096, 65536, 100003} {
		tail, err := ReadTail(fh, st.Size(), max)
		if err != nil {
			t.Fatal(err)
		}
		if !tail.Cut || len(tail.Lines) == 0 {
			t.Fatalf("max %d: %+v", max, tail.Cut)
		}
		last := tail.Lines[len(tail.Lines)-1]
		if last != fmt.Sprintf("line-%08d some padding text", n-1) {
			t.Errorf("max %d: last %q", max, last)
		}
		first := tail.Lines[0]
		if !strings.HasPrefix(first, "line-") || !strings.HasSuffix(first, " some padding text") {
			t.Errorf("max %d: incomplete first line kept: %q", max, first)
		}
		// no gaps: consecutive numbers
		var prev int
		for i, l := range tail.Lines {
			var k int
			if _, err := fmt.Sscanf(l, "line-%d", &k); err != nil {
				t.Fatalf("bad line %q", l)
			}
			if i > 0 && k != prev+1 {
				t.Fatalf("gap at %d: %d after %d", i, k, prev)
			}
			prev = k
		}
		if int64(len(strings.Join(tail.Lines, "\n"))) > max {
			t.Errorf("max %d: read more than allowed", max)
		}
	}
	// a read that starts exactly at a line start keeps the first line
	line := "line-00000000 some padding text\n"
	tail, _ := ReadTail(fh, st.Size(), int64(len(line))*3)
	if len(tail.Lines) != 3 || tail.Lines[0] != fmt.Sprintf("line-%08d some padding text", n-3) {
		t.Errorf("exact start: %v", tail.Lines)
	}
}

func TestReadTailSmallAndUnterminated(t *testing.T) {
	r := strings.NewReader("one\ntwo\r\nthree")
	tail, err := ReadTail(r, r.Size(), 1<<20)
	if err != nil || tail.Cut || strings.Join(tail.Lines, ",") != "one,two,three" {
		t.Errorf("%v %+v", err, tail)
	}
	tail, _ = ReadTail(strings.NewReader(""), 0, 100)
	if len(tail.Lines) != 0 {
		t.Error("empty")
	}
	// a tail that holds no line break at all has no complete line
	r = strings.NewReader(strings.Repeat("x", 500))
	tail, _ = ReadTail(r, 500, 50)
	if len(tail.Lines) != 0 || !tail.Cut {
		t.Errorf("no line break: %+v", tail)
	}
}

func TestOpenSiteLogEscapes(t *testing.T) {
	dir := t.TempDir()
	site := filepath.Join(dir, "site")
	logsDir := filepath.Join(site, "logs")
	if err := os.MkdirAll(logsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(dir, "secret.txt")
	os.WriteFile(secret, []byte("root:x:0:0\n"), 0o600)
	os.WriteFile(filepath.Join(logsDir, "access.log"), []byte("1.2.3.4 - - [03/Dec/2026:21:00:00 +0000] \"GET / HTTP/1.1\" 200 5 \"-\" \"ua\"\n"), 0o644)

	if tail, err := OpenSiteLog(site, "access", 0); err != nil || len(tail.Lines) != 1 {
		t.Fatalf("plain: %v %+v", err, tail)
	}
	// missing file: empty, no error
	if tail, err := OpenSiteLog(site, "error", 0); err != nil || len(tail.Lines) != 0 {
		t.Errorf("missing: %v %+v", err, tail)
	}
	// symlink to a file outside
	os.Symlink(secret, filepath.Join(logsDir, "error.log"))
	if tail, err := OpenSiteLog(site, "error", 0); err == nil || len(tail.Lines) != 0 {
		t.Errorf("symlink to outside followed: %v %+v", err, tail)
	}
	// symlink to a file inside the site is refused as well
	os.Remove(filepath.Join(logsDir, "error.log"))
	os.WriteFile(filepath.Join(site, "inner.txt"), []byte("x\n"), 0o644)
	os.Symlink(filepath.Join(site, "inner.txt"), filepath.Join(logsDir, "error.log"))
	if tail, err := OpenSiteLog(site, "error", 0); err == nil || len(tail.Lines) != 0 {
		t.Errorf("symlink inside followed: %v %+v", err, tail)
	}
	// logs/ replaced by a symlink to another directory
	other := filepath.Join(dir, "other")
	os.MkdirAll(other, 0o755)
	os.WriteFile(filepath.Join(other, "access.log"), []byte("stolen\n"), 0o644)
	site2 := filepath.Join(dir, "site2")
	os.MkdirAll(site2, 0o755)
	os.Symlink(other, filepath.Join(site2, "logs"))
	if tail, err := OpenSiteLog(site2, "access", 0); err != nil || len(tail.Lines) != 0 {
		t.Errorf("symlinked logs dir followed: %v %+v", err, tail)
	}
	// a symlinked site folder
	os.Symlink(site, filepath.Join(dir, "link"))
	if _, err := OpenSiteLog(filepath.Join(dir, "link"), "access", 0); err == nil {
		t.Error("symlinked site folder accepted")
	}
	// names that are not one of the two files, relative and unclean folders
	for _, which := range []string{"../../secret.txt", "/etc/passwd", "access.log", "", "cron"} {
		if _, err := OpenSiteLog(site, which, 0); model.KindOf(err) != model.KindInvalid {
			t.Errorf("which %q: %v", which, err)
		}
	}
	for _, d := range []string{"site", "../site", site + "/../site", site + "/", ""} {
		if _, err := OpenSiteLog(d, "access", 0); err == nil {
			t.Errorf("folder %q accepted", d)
		}
	}
	// a fifo is not a log file
	os.Remove(filepath.Join(logsDir, "error.log"))
	if err := mkfifo(filepath.Join(logsDir, "error.log")); err == nil {
		if _, err := OpenSiteLog(site, "error", 0); err == nil {
			t.Error("fifo accepted")
		}
	}
}

func TestOpenPlainFile(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "log.smbd")
	os.WriteFile(f, []byte("a\nb\n"), 0o644)
	if tail, _ := OpenPlainFile(f, 0); len(tail.Lines) != 2 {
		t.Errorf("%+v", tail)
	}
	os.Symlink(f, filepath.Join(dir, "link"))
	if tail, _ := OpenPlainFile(filepath.Join(dir, "link"), 0); len(tail.Lines) != 0 {
		t.Error("symlink followed")
	}
	if _, err := OpenPlainFile("log.smbd", 0); err == nil {
		t.Error("relative path accepted")
	}
}

// ---------------------------------------------------------------- parsers

func TestParseNginx(t *testing.T) {
	acc := ParseNginxAccess([]string{
		`1.2.3.4 - - [03/Dec/2026:21:00:00 +0100] "GET / HTTP/1.1" 200 12 "-" "ua"`,
		`1.2.3.4 - - [03/Dec/2026:21:00:01 +0100] "GET /x HTTP/1.1" 404 12 "-" "ua"`,
		`1.2.3.4 - - [03/Dec/2026:21:00:02 +0100] "GET /y HTTP/1.1" 502 12 "-" "ua"`,
		`garbage line`,
	}, "site:a:access", 5)
	if len(acc) != 4 || acc[0].P != 6 || acc[1].P != 4 || acc[2].P != 3 {
		t.Fatalf("%+v", acc)
	}
	want := time.Date(2026, 12, 3, 20, 0, 0, 0, time.UTC).UnixMilli()
	if acc[0].T != want || acc[3].T != acc[2].T {
		t.Errorf("times: %d (want %d) %d %d", acc[0].T, want, acc[3].T, acc[2].T)
	}
	er := ParseNginxError([]string{`2026/12/03 21:00:00 [error] 29#29: *1 open() "/x" failed`, `2026/12/03 21:00:05 [warn] 29#29: *2 buffered`}, "s", time.UTC, 0)
	if er[0].P != 3 || er[1].P != 4 || er[0].T != time.Date(2026, 12, 3, 21, 0, 0, 0, time.UTC).UnixMilli() || !strings.HasPrefix(er[0].Msg, "[error] *1") {
		t.Errorf("%+v", er)
	}
}

func TestParseDockerAndLevels(t *testing.T) {
	es := ParseDocker([]string{
		"2026-12-03T21:00:00.123456789Z listening on :80",
		"2026-12-03T21:00:01Z ERROR could not connect",
		"2026-12-03T21:00:02Z level=warning msg=slow",
		"no timestamp here panic: boom",
	}, "container:web", "web")
	if len(es) != 4 || es[0].P != 6 || es[1].P != 3 || es[2].P != 4 || es[3].P != 2 {
		t.Fatalf("%+v", es)
	}
	if es[0].Msg != "listening on :80" || es[3].T != es[2].T {
		t.Errorf("%+v", es)
	}
}

func TestParseSSHAndSamba(t *testing.T) {
	ok := map[string]AuthInfo{
		"Accepted publickey for alice from 192.168.1.20 port 5555 ssh2: ED25519 SHA256:x": {Via: "ssh", Method: "publickey", OK: true, User: "alice", IP: "192.168.1.20"},
		"Failed password for invalid user admin from 203.0.113.9 port 4 ssh2":             {Via: "ssh", Method: "password", User: "admin", IP: "203.0.113.9"},
		"Failed publickey for alice from 2001:db8::1 port 4 ssh2":                         {Via: "ssh", Method: "publickey", User: "alice", IP: "2001:db8::1"},
		"Invalid user test from 203.0.113.10 port 4":                                      {Via: "ssh", Method: "invalid user", User: "test", IP: "203.0.113.10"},
		"Connection closed by authenticating user root 203.0.113.11 port 9 [preauth]":     {Via: "ssh", Method: "aborted", User: "root", IP: "203.0.113.11"},
	}
	for msg, want := range ok {
		if got, found := ParseSSH(msg); !found || got != want {
			t.Errorf("%q: %+v %v", msg, got, found)
		}
	}
	for _, msg := range []string{"pam_unix(sshd:session): session opened", "Server listening on 0.0.0.0 port 22.", ""} {
		if _, found := ParseSSH(msg); found {
			t.Errorf("%q recognised", msg)
		}
	}
	lines := []string{
		"[2026/12/03 10:00:00.123456,  2] ../../source3/auth/auth.c:344(auth_check_ntlm_password)",
		"  check_ntlm_password:  authentication for user [alice] -> [alice] -> [alice] succeeded",
		"[2026/12/03 10:05:00.000000,  0] ../../source3/smbd/server.c:1(x)",
		"  something else",
		"[2026/12/03 10:06:00.000000,  2] ../../source3/auth/auth.c:344(auth_check_ntlm_password)",
		"  check_ntlm_password:  authentication for user [gast] -> [gast] FAILED with error NT_STATUS_WRONG_PASSWORD, authoritative=1",
		"  remote host [ipv4:192.168.1.50:51234]",
	}
	es := ParseSamba(lines, "auth", time.UTC, 0)
	if len(es) != 2 || !es[0].Auth.OK || es[0].Auth.User != "alice" || es[1].Auth.OK || es[1].Auth.User != "gast" || es[1].Auth.IP != "192.168.1.50" || es[1].P != 4 {
		t.Fatalf("%+v %+v", es, es[1].Auth)
	}
	if es[0].T != time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC).UnixMilli() {
		t.Errorf("time %d", es[0].T)
	}
}

// ---------------------------------------------------------------- service

const jfix = `{"__REALTIME_TIMESTAMP":"1796331600000000","PRIORITY":"3","SYSLOG_IDENTIFIER":"smbd","_PID":"812","_SYSTEMD_UNIT":"smbd.service","_TRANSPORT":"journal","MESSAGE":"tree connect failed password=hunter2"}
{"__REALTIME_TIMESTAMP":"1796331700000000","PRIORITY":"4","SYSLOG_IDENTIFIER":"smbd","_PID":"812","_SYSTEMD_UNIT":"smbd.service","_TRANSPORT":"journal","MESSAGE":"slow"}
{"__REALTIME_TIMESTAMP":"1796331800000000","PRIORITY":"3","SYSLOG_IDENTIFIER":"smbd","_SYSTEMD_UNIT":"smbd.service","MESSAGE":"newest error"}
{"__REALTIME_TIMESTAMP":"1796331650000000","PRIORITY":"4","SYSLOG_IDENTIFIER":"kernel","_TRANSPORT":"kernel","MESSAGE":"ata1: slow"}
{"__REALTIME_TIMESTAMP":"1796331660000000","PRIORITY":"3","SYSLOG_IDENTIFIER":"sudo","_COMM":"sudo","MESSAGE":"pam failure"}
{"__REALTIME_TIMESTAMP":"1796331670000000","PRIORITY":"4","SYSLOG_IDENTIFIER":"x","_SYSTEMD_UNIT":"user@1000.service","MESSAGE":"not readable unit"}
{"__REALTIME_TIMESTAMP":"1796331680000000","PRIORITY":"5","SYSLOG_IDENTIFIER":"smbd","_SYSTEMD_UNIT":"smbd.service","MESSAGE":"notice is not counted"}
`

func TestBuildOverview(t *testing.T) {
	recs := journal.ParseRecords([]byte(jfix), 0)
	since := int64(1796331600000)
	ov := BuildOverview(recs, func(u string) bool { return u == "smbd.service" }, since, since+1e6, false)
	if ov.Errors != 3 || ov.Warnings != 3 {
		t.Fatalf("totals: %+v", ov)
	}
	if len(ov.Items) != 4 {
		t.Fatalf("%+v", ov.Items)
	}
	smb := ov.Items[0]
	if smb.Name != "smbd.service" || smb.Src != "unit:smbd.service" || smb.Errors != 2 || smb.Warnings != 1 || smb.Last.Msg != "newest error" || smb.Last.T != 1796331800000 {
		t.Errorf("smbd: %+v", smb)
	}
	by := map[string]OverviewItem{}
	for _, it := range ov.Items {
		by[it.Name] = it
	}
	if k := by["kernel"]; k.Src != "kernel" || k.Warnings != 1 {
		t.Errorf("kernel: %+v", k)
	}
	if s := by["sudo"]; s.Src != "" || s.Errors != 1 {
		t.Errorf("sudo: %+v", s)
	}
	if u := by["user@1000.service"]; u.Src != "" {
		t.Errorf("a unit that is not readable must not be clickable: %+v", u)
	}
	// the secret in the last message is masked
	ov2 := BuildOverview(recs[:1], nil, since, since, false)
	if strings.Contains(ov2.Items[0].Last.Msg, "hunter2") {
		t.Errorf("secret in overview: %q", ov2.Items[0].Last.Msg)
	}
	// older than the window: not counted
	if o := BuildOverview(recs, nil, since+1e9, since, true); o.Errors != 0 || !o.Capped {
		t.Errorf("window: %+v", o)
	}
}

func newTestService(t *testing.T) (*Service, *[][]string) {
	t.Helper()
	var calls [][]string
	var mu sync.Mutex
	now := time.UnixMilli(1796331900000)
	s := &Service{
		Units:    MergeUnits(BuiltinUnits, []string{"smbd.service", "btrbk.timer"}),
		Sysadmin: func(u string) bool { return u == "alice" },
		Journal: func(_ context.Context, args []string) ([]byte, error) {
			mu.Lock()
			calls = append(calls, args)
			mu.Unlock()
			return []byte(jfix), nil
		},
		Containers: func(context.Context) ([]string, error) {
			return []string{"immich_server", "ws-meier-blog-a", "ws-other-a"}, nil
		},
		DockerLogs: func(_ context.Context, name string, _ int) ([]string, error) {
			return []string{"2026-12-03T21:00:00Z hello from " + name + " token=abc"}, nil
		},
		Sites: func(_ context.Context, a model.Actor) ([]SiteRef, error) {
			all := []SiteRef{{ID: "meier-blog", Name: "Blog", Dir: "/nope/meier-blog", Containers: []string{"ws-meier-blog-a"}},
				{ID: "other", Name: "Other", Dir: "/nope/other", Containers: []string{"ws-other-a"}}}
			if a.Tenant == "meier" {
				return all[:1], nil
			}
			if a.Tenant != "" {
				return nil, nil
			}
			return all, nil
		},
		SiteLog: func(site SiteRef, which string, _ int64) (Tail, error) {
			return Tail{Lines: []string{`1.2.3.4 - - [03/Dec/2026:21:00:00 +0000] "GET /` + site.ID + `?password=x HTTP/1.1" 500 1 "-" "ua"`}}, nil
		},
		CronRuns: func(context.Context, model.Actor, string) ([]CronRun, error) {
			return []CronRun{{Job: "j", Started: "2026-12-03T21:00:00Z", Status: "failed", ExitCode: 1, Output: []string{"boom"}}}, nil
		},
		Audit: func(int) ([]model.AuditEntry, error) {
			return []model.AuditEntry{
				{Time: "2026-12-03T20:00:00Z", User: "alice", IP: "192.168.1.20", Action: "login", Params: map[string]any{"user": "alice"}, Result: "ok"},
				{Time: "2026-12-03T20:01:00Z", User: "x", IP: "203.0.113.5", Action: "login", Params: map[string]any{"user": "x"}, Result: "error", Error: "bad password"},
				{Time: "2026-12-03T20:02:00Z", User: "alice", IP: "192.168.1.20", Action: "share.update", Params: map[string]any{"name": "photo", "token": "***"}, Result: "ok"},
			}, nil
		},
		Now: func() time.Time { return now },
	}
	return s, &calls
}

var (
	admin  = model.Actor{User: "alice"}
	meier  = model.Actor{User: "meier.anna", Tenant: "meier"}
	fremd  = model.Actor{User: "x.y", Tenant: "fremd"}
	nobody = model.Actor{}
)

func TestQueryAdminSources(t *testing.T) {
	s, calls := newTestService(t)
	ctx := context.Background()
	res, err := s.Query(ctx, admin, Query{Sources: []string{"unit:smbd.service", "kernel"}, Level: "warning", Boot: "-1", Since: 1796331000000, Until: 1796331900000})
	if err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 2 {
		t.Fatalf("calls: %v", *calls)
	}
	for _, c := range *calls {
		j := strings.Join(c, " ")
		for _, want := range []string{"--no-pager", "-o json", "--boot=-1", "--since=@1796331000", "--until=@1796331901", "-p 4"} {
			if !strings.Contains(j, want) {
				t.Errorf("args %q lack %q", j, want)
			}
		}
	}
	found := false
	for _, c := range *calls {
		if strings.Contains(strings.Join(c, " "), "-u smbd.service") {
			found = true
		}
		k, u := false, false
		for _, a := range c {
			k = k || a == "-k"
			u = u || a == "-u"
		}
		if k && u {
			t.Errorf("-k and -u mixed: %v", c)
		}
	}
	if !found {
		t.Errorf("no -u smbd.service call: %v", *calls)
	}
	for _, e := range res.Entries {
		if strings.Contains(e.Msg, "hunter2") {
			t.Errorf("unmasked: %q", e.Msg)
		}
	}
	// a timer reads the service as well
	*calls = nil
	s.Query(ctx, admin, Query{Sources: []string{"unit:btrbk.timer"}})
	if j := strings.Join((*calls)[0], " "); !strings.Contains(j, "-u btrbk.timer -u btrbk.service") {
		t.Errorf("timer: %s", j)
	}
	// text search runs on the masked text: a masked secret cannot be probed
	res, _ = s.Query(ctx, admin, Query{Sources: []string{"unit:smbd.service"}, Text: "hunter2"})
	if len(res.Entries) != 0 {
		t.Errorf("secret is searchable: %+v", res.Entries)
	}
	res, _ = s.Query(ctx, admin, Query{Sources: []string{"unit:smbd.service"}, Text: "PASSWORD=***"})
	if len(res.Entries) != 1 {
		t.Errorf("masked text: %+v", res.Entries)
	}
}

func TestQueryRejectsBadUnits(t *testing.T) {
	s, calls := newTestService(t)
	for _, src := range []string{"unit:sshd.service", "unit:smbd.service; rm -rf /", "unit:-k", "unit:", "unit:--vacuum-size=1M", "unit:smbd.service\n-u x.service", "bogus:x", "site:meier-blog", "site:meier-blog:../x", "container:", "container:$(id)", "auth:x", "kernel:1"} {
		_, err := s.Query(context.Background(), admin, Query{Sources: []string{src}})
		if k := model.KindOf(err); k != model.KindInvalid && k != model.KindDenied {
			t.Errorf("%q: %v", src, err)
		}
	}
	if len(*calls) != 0 {
		t.Errorf("journalctl was started: %v", *calls)
	}
}

func TestTenantIsolation(t *testing.T) {
	s, calls := newTestService(t)
	ctx := context.Background()
	// the tenant sees its own site and container, nothing else
	src, err := s.Sources(ctx, meier)
	if err != nil || src.Admin {
		t.Fatalf("%v %+v", err, src)
	}
	for _, x := range src.Sources {
		if x.Group == "system" || x.Group == "kernel" || x.Group == "auth" || x.Group == "audit" || strings.Contains(x.ID, "other") || strings.Contains(x.ID, "immich") {
			t.Errorf("tenant sees %+v", x)
		}
	}
	if len(src.Sources) != 4 { // container + access, error, cron
		t.Errorf("sources: %+v", src.Sources)
	}
	res, err := s.Query(ctx, meier, Query{Sources: []string{"site:meier-blog:access", "site:meier-blog:cron", "container:ws-meier-blog-a"}})
	if err != nil || len(res.Entries) != 3 {
		t.Fatalf("own logs: %v %+v", err, res.Entries)
	}
	for _, e := range res.Entries {
		if strings.Contains(e.Msg, "password=x") || strings.Contains(e.Msg, "token=abc") {
			t.Errorf("unmasked: %q", e.Msg)
		}
	}
	for _, src := range []string{"site:other:access", "site:other:cron", "container:ws-other-a", "container:immich_server", "unit:smbd.service", "kernel", "auth", "audit", "site:nope:error"} {
		_, err := s.Query(ctx, meier, Query{Sources: []string{src}})
		if model.KindOf(err) != model.KindDenied && model.KindOf(err) != model.KindInvalid {
			t.Errorf("tenant read %q: %v", src, err)
		}
	}
	// a mix: nothing is answered at all
	if _, err := s.Query(ctx, meier, Query{Sources: []string{"site:meier-blog:access", "unit:smbd.service"}}); err == nil {
		t.Error("mixed query answered")
	}
	// another tenant, and an account without any scope
	if _, err := s.Query(ctx, fremd, Query{Sources: []string{"site:meier-blog:access"}}); err == nil {
		t.Error("foreign tenant read the site")
	}
	if _, err := s.Query(ctx, nobody, Query{Sources: []string{"kernel"}}); err == nil {
		t.Error("anonymous actor read the kernel log")
	}
	// somebody who is not an administrator and has no tenant
	if _, err := s.Query(ctx, model.Actor{User: "svetlana"}, Query{Sources: []string{"kernel"}}); model.KindOf(err) != model.KindDenied {
		t.Errorf("plain user: %v", err)
	}
	// a sysadmin acting inside a tenant gets the tenant view only
	if _, err := s.Query(ctx, model.Actor{User: "alice", Tenant: "meier", ActingAs: "admin"}, Query{Sources: []string{"kernel"}}); err == nil {
		t.Error("acting sysadmin read a system source")
	}
	if _, err := s.Overview(ctx, meier); model.KindOf(err) != model.KindDenied {
		t.Errorf("overview for a tenant: %v", err)
	}
	if len(*calls) != 0 {
		t.Errorf("journalctl was started for a tenant: %v", *calls)
	}
}

func TestAuthSource(t *testing.T) {
	s, _ := newTestService(t)
	s.Journal = func(_ context.Context, args []string) ([]byte, error) {
		if j := strings.Join(args, " "); !strings.Contains(j, "-u ssh.service -u sshd.service") {
			t.Errorf("args: %s", j)
		}
		return []byte(`{"__REALTIME_TIMESTAMP":"1796331600000000","PRIORITY":"6","SYSLOG_IDENTIFIER":"sshd","MESSAGE":"Accepted publickey for alice from 192.168.1.20 port 22 ssh2"}
{"__REALTIME_TIMESTAMP":"1796331601000000","PRIORITY":"6","SYSLOG_IDENTIFIER":"sshd","MESSAGE":"Failed password for invalid user admin from 203.0.113.9 port 22 ssh2"}
{"__REALTIME_TIMESTAMP":"1796331602000000","PRIORITY":"6","SYSLOG_IDENTIFIER":"sshd","MESSAGE":"Server listening on 0.0.0.0 port 22."}
`), nil
	}
	s.SambaLog = func(int64) (Tail, error) {
		return Tail{Lines: []string{"[2026/12/03 10:00:00.000000,  2] x", "  authentication for user [gast] -> [gast] FAILED with error X"}}, nil
	}
	res, err := s.Query(context.Background(), admin, Query{Sources: []string{"auth"}, Since: 0})
	if err != nil {
		t.Fatal(err)
	}
	var via, outcome []string
	for _, e := range res.Entries {
		if e.Auth == nil {
			t.Errorf("entry without auth info: %+v", e)
			continue
		}
		via = append(via, e.Auth.Via)
		outcome = append(outcome, fmt.Sprintf("%s:%v:%s:%s", e.Auth.Via, e.Auth.OK, e.Auth.User, e.Auth.IP))
	}
	if len(res.Entries) != 5 {
		t.Fatalf("%d entries: %v", len(res.Entries), outcome)
	}
	j := strings.Join(outcome, " ")
	for _, want := range []string{"ssh:true:alice:192.168.1.20", "ssh:false:admin:203.0.113.9", "portal:true:alice:192.168.1.20", "portal:false:x:203.0.113.5", "samba:false:gast:"} {
		if !strings.Contains(j, want) {
			t.Errorf("missing %s in %s", want, j)
		}
	}
	// failures only: the level of a failed sign-in is warning
	res, _ = s.Query(context.Background(), admin, Query{Sources: []string{"auth"}, Level: "warning"})
	for _, e := range res.Entries {
		if e.Auth.OK {
			t.Errorf("success in the failure filter: %+v", e)
		}
	}
	if len(res.Entries) != 3 {
		t.Errorf("failures: %d", len(res.Entries))
	}
	// the audit source has the other entries only
	res, _ = s.Query(context.Background(), admin, Query{Sources: []string{"audit"}})
	if len(res.Entries) != 1 || !strings.HasPrefix(res.Entries[0].Msg, "share.update") {
		t.Errorf("audit: %+v", res.Entries)
	}
}

func TestOverviewCache(t *testing.T) {
	s, calls := newTestService(t)
	now := time.UnixMilli(1796331900000)
	s.Now = func() time.Time { return now }
	ctx := context.Background()
	ov, err := s.Overview(ctx, admin)
	if err != nil || ov.Errors == 0 {
		t.Fatalf("%v %+v", err, ov)
	}
	j := strings.Join((*calls)[0], " ")
	for _, want := range []string{"-p warning", "--since=@" + fmt.Sprint(now.Add(-24*time.Hour).Unix()), "-o json"} {
		if !strings.Contains(j, want) {
			t.Errorf("args %q lack %q", j, want)
		}
	}
	now = now.Add(59 * time.Second)
	s.Overview(ctx, admin)
	if len(*calls) != 1 {
		t.Errorf("not cached: %d calls", len(*calls))
	}
	now = now.Add(2 * time.Second)
	s.Overview(ctx, admin)
	if len(*calls) != 2 {
		t.Errorf("cache did not expire: %d calls", len(*calls))
	}
}

func TestJournalLineLimitWarning(t *testing.T) {
	s, _ := newTestService(t)
	var b strings.Builder
	for i := 0; i < scanCap; i++ {
		fmt.Fprintf(&b, `{"__REALTIME_TIMESTAMP":"%d","PRIORITY":"6","MESSAGE":"m"}`+"\n", 1796331600000000+int64(i)*1000)
	}
	s.Journal = func(context.Context, []string) ([]byte, error) { return []byte(b.String()), nil }
	res, _ := s.Query(context.Background(), admin, Query{Sources: []string{"kernel"}, Limit: 10})
	if len(res.Entries) != 10 || len(res.Warnings) != 1 || res.Warnings[0].Code != "scan_limit" {
		t.Errorf("%d entries, warnings %+v", len(res.Entries), res.Warnings)
	}
}

func TestMergeUnits(t *testing.T) {
	got := MergeUnits(BuiltinUnits, []string{"smbd.service", "ssh.service", "-k", "a b.service", "x;y.service", "ok@1.service"}, nil)
	has := func(u string) bool {
		for _, x := range got {
			if x == u {
				return true
			}
		}
		return false
	}
	if !has("smbd.service") || !has("ok@1.service") || has("-k") || has("a b.service") || has("x;y.service") {
		t.Errorf("%v", got)
	}
	n := 0
	for _, x := range got {
		if x == "ssh.service" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("duplicate ssh.service")
	}
}
