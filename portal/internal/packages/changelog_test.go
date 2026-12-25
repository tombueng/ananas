package packages

import (
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const log = `openssl (3.5.4-1~deb13u1) trixie-security; urgency=medium

  * New upstream version.
  * Fixes CVE-2025-9230 and CVE-2025-9231 (Closes: #1116251, #1116252).

 -- Sebastian Andrzej Siewior <sebastian@breakpoint.cc>  Tue, 30 Sep 2025 21:09:43 +0200

openssl (3.5.1-1+deb13u1) trixie; urgency=medium

  * CVE-2025-9230 again.

 -- Sebastian Andrzej Siewior <sebastian@breakpoint.cc>  Sat, 13 Sep 2025 10:00:00 +0200

openssl (3.5.1-1) unstable; urgency=medium

  * Initial.

 -- Sebastian Andrzej Siewior <sebastian@breakpoint.cc>  Thu, 03 Jul 2025 10:00:00 +0200
`

func write(t *testing.T, dir, name, content string) {
	os.MkdirAll(filepath.Join(dir, name), 0o755)
	f, _ := os.Create(filepath.Join(dir, name, "changelog.Debian.gz"))
	gz := gzip.NewWriter(f)
	gz.Write([]byte(content))
	gz.Close()
	f.Close()
}

func TestRead(t *testing.T) {
	old := DocRoot
	DocRoot = t.TempDir()
	defer func() { DocRoot = old }()
	write(t, DocRoot, "openssl", log)
	os.Symlink("openssl", filepath.Join(DocRoot, "libssl3t64"))

	c, err := Read("libssl3t64", "amd64", "3.5.1-1", "3.5.4-1~deb13u1")
	if err != nil {
		t.Fatal(err)
	}
	if c.Source != "openssl" || !c.Complete || !c.Debian || !c.Security || len(c.Entries) != 2 ||
		c.Entries[0].Version != "3.5.4-1~deb13u1" || c.Entries[0].Author != "Sebastian Andrzej Siewior" ||
		strings.Contains(c.Entries[0].Text, "breakpoint") || c.Entries[0].Date == 0 ||
		strings.Join(c.Entries[0].CVEs, ",") != "CVE-2025-9230,CVE-2025-9231" || strings.Join(c.Entries[0].Bugs, ",") != "1116251,1116252" ||
		!strings.HasPrefix(c.Entries[0].Text, "* New upstream") {
		t.Fatalf("changelog: %+v", c)
	}
	// "to" older than the newest entry, unknown "from": a few entries, not complete
	c, _ = Read("openssl", "", "0.9", "3.5.1-1+deb13u1")
	if c.Complete || len(c.Entries) != 2 || c.Entries[0].Version != "3.5.1-1+deb13u1" {
		t.Fatalf("partial: %+v", c)
	}
	if _, err := Read("fehlt", "", "", ""); err != ErrNotFound {
		t.Fatalf("missing: %v", err)
	}
	for _, bad := range []string{"../etc", "Openssl", "a/b", ""} {
		if _, err := Read(bad, "", "", ""); err == nil || err == ErrNotFound {
			t.Fatalf("name %q accepted", bad)
		}
	}
	// a symlink out of DocRoot is not followed
	out := t.TempDir()
	write(t, out, "geheim", log)
	os.Symlink(filepath.Join(out, "geheim"), filepath.Join(DocRoot, "geheim"))
	if _, err := Read("geheim", "", "", ""); err != ErrNotFound {
		t.Fatalf("escape: %v", err)
	}
}
