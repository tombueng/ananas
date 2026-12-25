package updates

import (
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ananas-chronik/internal/store"
)

const history = `
Start-Date: 2026-11-30  04:37:02
Commandline: apt-get install -y -qq -o Dpkg::Options::=--force-confold /home/alice/nasmelder_0.1.6_armhf.deb
Requested-By: alice (1026)
Upgrade: nasmelder:armhf (0.1.5, 0.1.6)
End-Date: 2026-11-30  04:37:10

Start-Date: 2026-11-30  04:59:46
Commandline: /usr/bin/unattended-upgrade --dry-run
Requested-By: alice (1026)
Upgrade: login.defs:armhf (1:4.17.4-2, 1:4.17.4-2+deb13u1)
End-Date: 2026-11-30  04:59:50

Start-Date: 2026-11-30  05:06:53
Commandline: /usr/bin/unattended-upgrade
Upgrade: login.defs:armhf (1:4.17.4-2, 1:4.17.4-2+deb13u1), passwd:armhf (1:4.17.4-2, 1:4.17.4-2+deb13u1)
End-Date: 2026-11-30  05:07:30

Start-Date: 2026-11-30  03:40:49
Commandline: apt-get -y -qq --no-install-recommends install wireguard-tools
Requested-By: alice (1026)
Install: wireguard-tools:armhf (1.0.20210914-3), libfoo:armhf (1.0, automatic)
Remove: alt:armhf (2.0)
Error: Sub-process /usr/bin/dpkg returned an error code (1)
End-Date: 2026-11-30  03:41:01
`

func TestParse(t *testing.T) {
	vs, err := Parse(strings.NewReader(history))
	if err != nil {
		t.Fatal(err)
	}
	if len(vs) != 3 { // dry run missing
		t.Fatalf("%d operations", len(vs))
	}
	if p := vs[0].Pkgs[0]; p.Pkg != "nasmelder" || p.Old != "0.5" && p.Old != "0.1.5" || p.New != "0.1.6" || p.Action != "upgrade" || p.Auto || p.arch != "armhf" {
		t.Fatalf("%+v", p)
	}
	u := vs[1]
	if len(u.Pkgs) != 2 || !u.Pkgs[0].Auto || u.Pkgs[0].Old != "1:4.17.4-2" || u.Pkgs[0].New != "1:4.17.4-2+deb13u1" {
		t.Fatalf("%+v", u)
	}
	i := vs[2]
	if len(i.Pkgs) != 3 || i.Pkgs[1].New != "1.0" || i.Pkgs[1].Action != "install" || i.Pkgs[2].Action != "remove" || i.Pkgs[2].Old != "2.0" ||
		i.Pkgs[0].Result != "error" {
		t.Fatalf("%+v", i.Pkgs)
	}
	if vs[0].End-vs[0].Start != 8 {
		t.Fatalf("Zeiten %d %d", vs[0].Start, vs[0].End)
	}
}

func gz(t *testing.T, path, content string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o755)
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	w.Write([]byte(content))
	w.Close()
	if err := os.WriteFile(path, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

const changelog = `openssl (3.5.9-1~deb13u1) trixie; urgency=medium

  * Import 3.5.9

 -- Sebastian Andrzej Siewior <sebastian@breakpoint.cc>  Sat, 03 Oct 2026 18:00:50 +0200

openssl (3.5.7-1~deb13u3) trixie-security; urgency=medium

  * CVE-2026-1 ("x")

 -- Sebastian Andrzej Siewior <sebastian@breakpoint.cc>  Tue, 29 Sep 2026 22:10:28 +0200
`

func new(t *testing.T) (*Service, string) {
	t.Helper()
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "c.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return &Service{Store: st, Root: root}, root
}

func TestPublishedChangelog(t *testing.T) {
	d, r := new(t)
	gz(t, r+"/usr/share/doc/openssl/changelog.Debian.gz", changelog)
	want := time.Date(2026, 10, 3, 16, 0, 50, 0, time.UTC).Unix()
	if got, q := d.Published("openssl", "amd64", "3.5.9-1~deb13u1", 0, nil); got != want || q != "changelog" {
		t.Fatalf("%d %s", got, q)
	}
	// older version from the same changelog
	if got, _ := d.Published("openssl", "amd64", "3.5.7-1~deb13u3", 0, nil); got != time.Date(2026, 9, 29, 20, 10, 28, 0, time.UTC).Unix() {
		t.Fatalf("old: %d", got)
	}
	// binNMU
	gz(t, r+"/usr/share/doc/foo/changelog.Debian.gz", "foo (1.2-1) unstable; urgency=low\n\n  * x\n\n -- A <a@b>  Mon, 1 Jun 2026 10:00:00 +0000\n")
	if got, _ := d.Published("foo", "amd64", "1.2-1+b2", 0, nil); got != time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC).Unix() {
		t.Fatalf("binNMU: %d", got)
	}
	if got, q := d.Published("openssl", "amd64", "9.9", 0, nil); got != 0 || q != "" {
		t.Fatalf("unbekannte Version: %d", got)
	}
	if got, _ := d.Published("../etc", "amd64", "1", 0, nil); got != 0 {
		t.Fatal("Pfadtrick")
	}
}

func TestPublishedWithoutDocs(t *testing.T) {
	d, r := new(t)
	// .deb in the cache: time of the first ar entry
	ar := "!<arch>\n" + "debian-binary   " + "1745058028  " + "0     0     100644  4         `\n2.0\n"
	os.MkdirAll(r+"/var/cache/apt/archives", 0o755)
	os.WriteFile(r+"/var/cache/apt/archives/passwd_1%3a4.17.4-2_armhf.deb", []byte(ar), 0o644)
	if got, q := d.Published("passwd", "armhf", "1:4.17.4-2", 0, nil); got != 1745058028 || q != "package_file" {
		t.Fatalf("%d %s", got, q)
	}
	// installed files: newest time, without /etc and without files changed later
	os.MkdirAll(r+"/var/lib/dpkg/info", 0o755)
	os.MkdirAll(r+"/usr/bin", 0o755)
	os.MkdirAll(r+"/etc", 0o755)
	file := func(p string, when int64) {
		os.WriteFile(r+p, []byte("x"), 0o644)
		os.Chtimes(r+p, time.Unix(when, 0), time.Unix(when, 0))
	}
	file("/usr/bin/a", 1_790_000_000)
	file("/usr/bin/b", 1_790_500_000)
	file("/usr/bin/spaeter", 1_799_000_000)
	file("/etc/a.conf", 1_795_000_000)
	os.WriteFile(r+"/var/lib/dpkg/info/tool:armhf.list", []byte("/.\n/usr\n/usr/bin\n/usr/bin/a\n/usr/bin/b\n/usr/bin/spaeter\n/etc/a.conf\n/usr/bin/fehlt\n"), 0o644)
	inst := map[string]string{"tool:armhf": "1.0"}
	if got, q := d.Published("tool", "armhf", "1.0", 1_791_000_000, inst); got != 1_790_500_000 || q != "files" {
		t.Fatalf("%d %s", got, q)
	}
	// no longer the installed version: no statement
	if got, _ := d.Published("tool", "armhf", "0.9", 1_791_000_000, inst); got != 0 {
		t.Fatalf("%d", got)
	}
}

func TestCollectAndView(t *testing.T) {
	d, r := new(t)
	os.MkdirAll(r+"/var/log/apt", 0o755)
	os.WriteFile(r+"/var/log/apt/history.log", []byte(history), 0o644)
	gz(t, r+"/var/log/apt/history.log.1.gz", "Start-Date: 2026-10-01  10:00:00\nCommandline: apt upgrade\nRequested-By: x (1)\nUpgrade: openssl:armhf (3.5.7-1~deb13u3, 3.5.9-1~deb13u1)\nEnd-Date: 2026-10-01  10:01:00\n")
	gz(t, r+"/usr/share/doc/openssl/changelog.Debian.gz", changelog)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.Local)
	d.Store.Now = func() time.Time { return now }
	if err := d.Collect(); err != nil {
		t.Fatal(err)
	}
	if err := d.Collect(); err != nil { // the second time changes nothing
		t.Fatal(err)
	}
	// an event of the app update (old German keys; RFC 3339 and number for "veroeffentlicht")
	d.Store.Event(now.Unix()-100, "update.app", []byte(`{"name":"paperless","dienst":"web","image":"x","alt":"2.1","neu":"2.2","veroeffentlicht":"2026-11-30T10:00:00Z","auto":true,"ergebnis":"ok"}`), "")
	// the same with the current English keys
	d.Store.Event(now.Unix()-200, "update.app", []byte(`{"name":"nextcloud","service":"web","old":"1","new":"2","published":1796000000,"auto":true,"result":"ok"}`), "")
	d.Store.Event(now.Unix()-50, "update.app", []byte(`{"name":"immich","alt":"1","neu":"2","veroeffentlicht":1796000000,"auto":false,"ergebnis":"zurueckgerollt"}`), "")
	a, err := d.View(0, 1<<40, 100)
	if err != nil {
		t.Fatal(err)
	}
	// 1 openssl + nasmelder + login.defs + passwd + 3 from the failed operation + 3 apps
	if a.Statistics.Count != 10 || len(a.Entries) != 10 {
		t.Fatalf("%d entries: %+v", len(a.Entries), a.Entries)
	}
	if a.Entries[0].Kind != "app" || a.Entries[0].Name != "immich" || a.Entries[0].Action != "upgrade" || a.Entries[0].Result != "rolled_back" {
		t.Fatalf("%+v", a.Entries[0])
	}
	if e := a.Entries[1]; e.Name != "paperless/web" || e.Published != time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC).Unix() || e.DelayS != now.Unix()-100-e.Published || !e.Auto {
		t.Fatalf("%+v", e)
	}
	var ssl *Entry
	for i := range a.Entries {
		if a.Entries[i].Name == "openssl" {
			ssl = &a.Entries[i]
		}
	}
	if ssl == nil || ssl.Published != time.Date(2026, 10, 3, 16, 0, 50, 0, time.UTC).Unix() || ssl.Kind != "package" || ssl.Old != "3.5.7-1~deb13u3" {
		t.Fatalf("%+v", ssl)
	}
	// the entry lies before the publication (clock): delay never negative
	if ssl.DelayS != 0 {
		t.Fatalf("Verzug %d", ssl.DelayS)
	}
	if a.Statistics.DelayMax == 0 || a.Statistics.DelayMedian == 0 || len(a.Statistics.PerMonth) < 2 || a.Statistics.PerMonth[0].Month > a.Statistics.PerMonth[1].Month {
		t.Fatalf("%+v", a.Statistics)
	}
	// limit only applies to the list
	k, _ := d.View(0, 1<<40, 2)
	if len(k.Entries) != 2 || k.Statistics.Count != 10 {
		t.Fatalf("%d %d", len(k.Entries), k.Statistics.Count)
	}
}
