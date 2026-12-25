package snapshots

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"nasportal/internal/model"
)

func TestBrowseAndRestorePlan(t *testing.T) {
	dir := t.TempDir()
	snaps := filepath.Join(dir, ".snapshots")
	snap := filepath.Join(snaps, "share.20261128T0400")
	live := filepath.Join(dir, "share")
	os.MkdirAll(filepath.Join(snap, "Ordner", "Unter"), 0o755)
	os.WriteFile(filepath.Join(snap, "Ordner", "Bericht.pdf"), []byte("x"), 0o644)
	os.Symlink("/etc", filepath.Join(snap, "evil"))
	os.MkdirAll(filepath.Join(live, "Ordner"), 0o755)

	l, err := Browse(snaps, "share.20261128T0400", "Ordner")
	if err != nil || len(l.Entries) != 2 || l.Entries[0].Name != "Unter" || l.Entries[0].Type != "dir" || l.Entries[1].Type != "file" {
		t.Fatalf("%+v %v", l, err)
	}
	if root, _ := Browse(snaps, "share.20261128T0400", ""); len(root.Entries) != 2 || root.Entries[1].Type != "link" {
		t.Fatalf("root: %+v", root)
	}
	for _, bad := range []string{"../share", "Ordner/../../x", "evil", "evil/passwd"} {
		if _, err := Browse(snaps, "share.20261128T0400", bad); err == nil {
			t.Errorf("browse %q accepted", bad)
		}
	}
	for _, bad := range []string{"../x.20261128", "share", "share.20261128T0400/..", "nope.20261128T0400"} {
		if _, err := Browse(snaps, bad, ""); err == nil {
			t.Errorf("snapshot %q accepted", bad)
		}
	}
	now := time.Date(2026, 11, 28, 10, 30, 0, 0, time.Local)
	src, dst, err := RestorePlan(snaps, "share.20261128T0400", "Ordner/Bericht.pdf", live, now)
	if err != nil {
		t.Fatal(err)
	}
	if src != filepath.Join(snap, "Ordner", "Bericht.pdf") || dst != filepath.Join(live, "Ordner", "Bericht (wiederhergestellt 2026-11-28 1030).pdf") {
		t.Fatalf("plan %s -> %s", src, dst)
	}
	// existing copy: next number, never overwrite
	os.WriteFile(dst, nil, 0o644)
	_, dst2, _ := RestorePlan(snaps, "share.20261128T0400", "Ordner/Bericht.pdf", live, now)
	if !strings.HasSuffix(dst2, "(wiederhergestellt 2026-11-28 1030 2).pdf") {
		t.Fatalf("second copy %s", dst2)
	}
	// folder whose parent no longer exists goes to the share root
	_, dst3, err := RestorePlan(snaps, "share.20261128T0400", "Ordner/Unter", filepath.Join(dir, "share"), now)
	if err != nil || filepath.Dir(dst3) != filepath.Join(live, "Ordner") {
		t.Fatalf("dir restore %s %v", dst3, err)
	}
	os.RemoveAll(filepath.Join(live, "Ordner"))
	_, dst4, _ := RestorePlan(snaps, "share.20261128T0400", "Ordner/Unter", live, now)
	if filepath.Dir(dst4) != live || filepath.Base(dst4) != "Unter (wiederhergestellt 2026-11-28 1030)" {
		t.Fatalf("missing parent: %s", dst4)
	}
	if _, _, err := RestorePlan(snaps, "share.20261128T0400", "", live, now); model.KindOf(err) != model.KindInvalid {
		t.Fatal("whole snapshot restore must be refused")
	}
}

func TestRestoreName(t *testing.T) {
	ts := time.Date(2026, 11, 28, 9, 5, 0, 0, time.Local)
	for in, want := range map[string]string{
		"a.txt":       "a (wiederhergestellt 2026-11-28 0905).txt",
		".bashrc":     ".bashrc (wiederhergestellt 2026-11-28 0905)",
		"archiv.tar":  "archiv (wiederhergestellt 2026-11-28 0905).tar",
		"ohne-endung": "ohne-endung (wiederhergestellt 2026-11-28 0905)",
	} {
		if got := RestoreName(in, false, ts, 1); got != want {
			t.Errorf("%s: %s", in, got)
		}
	}
	if got := RestoreName("Fotos.2020", true, ts, 1); got != "Fotos.2020 (wiederhergestellt 2026-11-28 0905)" {
		t.Errorf("dir: %s", got)
	}
}

func TestBrowseShowsErrorsAsErrors(t *testing.T) {
	dir := t.TempDir()
	snaps := filepath.Join(dir, ".snapshots")
	snap := filepath.Join(snaps, "share.20261128T0400")
	os.MkdirAll(filepath.Join(snap, "Leer"), 0o755)
	os.MkdirAll(filepath.Join(snap, "Gesperrt", "x"), 0o755)
	os.WriteFile(filepath.Join(snap, "datei.txt"), []byte("x"), 0o644)
	name := "share.20261128T0400"

	// a folder that is empty says so, without an error
	l, err := Browse(snaps, name, "Leer")
	if err != nil || l.Entries == nil || len(l.Entries) != 0 || l.Subvolume || l.Skipped != 0 {
		t.Fatalf("empty: %+v %v", l, err)
	}
	// a file is no folder
	if _, err := Browse(snaps, name, "datei.txt"); model.KindOf(err) != model.KindInvalid || !strings.Contains(err.Error(), "not a folder") {
		t.Errorf("file: %v", err)
	}
	// missing
	if _, err := Browse(snaps, name, "Nope"); model.KindOf(err) != model.KindNotFound {
		t.Errorf("missing: %v", err)
	}
	// unreadable: an error, not an empty list (not testable as root)
	if os.Geteuid() != 0 {
		os.Chmod(filepath.Join(snap, "Gesperrt"), 0)
		defer os.Chmod(filepath.Join(snap, "Gesperrt"), 0o755)
		if l, err := Browse(snaps, name, "Gesperrt"); model.KindOf(err) != model.KindDenied || len(l.Entries) != 0 {
			t.Errorf("unreadable: %+v %v", l, err)
		}
		if _, err := Browse(snaps, name, "Gesperrt/x"); model.KindOf(err) != model.KindDenied {
			t.Errorf("below unreadable: %v", err)
		}
	}
	// the helper of the portal reports the error kinds the server maps to 403/404/400/500
	if err := readErr("a", os.ErrPermission); model.KindOf(err) != model.KindDenied {
		t.Error(err)
	}
	if err := readErr("a", syscall.EIO); model.KindOf(err) != model.KindInternal || !strings.Contains(err.Error(), "input/output error") {
		t.Error(err)
	}
}

func TestSubvolumeStubIsRecognised(t *testing.T) {
	// btrfs shows a nested subvolume as an empty folder with inode number 2
	fi, err := os.Lstat(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if subvolumeStub(fi) {
		t.Error("an ordinary folder is no subvolume stub")
	}
}
