package snapshots

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Regression test: a folder swapped for a symlink between plan and copy must
// not redirect the restore out of the share.
func TestM3RestoreSymlinkSwap(t *testing.T) {
	root := t.TempDir()
	snaps := filepath.Join(root, "snapshots")
	snap := "share.20261128T0400"
	os.MkdirAll(filepath.Join(snaps, snap, "docs"), 0o755)
	os.WriteFile(filepath.Join(snaps, snap, "docs", "x.conf"), []byte("Inhalt aus dem Snapshot\n"), 0o644)
	live := filepath.Join(root, "volume1", "share")
	os.MkdirAll(filepath.Join(live, "docs"), 0o755)
	outside := filepath.Join(root, "etc-ausserhalb")
	os.MkdirAll(outside, 0o755)

	now := time.Date(2026, 11, 28, 10, 30, 0, 0, time.Local)
	src, dst, err := RestorePlan(snaps, snap, "docs/x.conf", live, now)
	if err != nil {
		t.Fatal(err)
	}
	// the window between check (helper) and copy (job): docs becomes a symlink
	os.Rename(filepath.Join(live, "docs"), filepath.Join(live, "docs.alt"))
	if err := os.Symlink(outside, filepath.Join(live, "docs")); err != nil {
		t.Fatal(err)
	}
	if err := RestoreRunner(src, live, dst)(context.Background(), func(string) {}); err == nil {
		t.Fatal("restore followed the swapped symlink")
	}
	if got, _ := filepath.Glob(filepath.Join(outside, "*")); len(got) != 0 {
		t.Fatalf("written outside the share: %v", got)
	}
	// a symlink to another place inside the share is refused as well
	os.Remove(filepath.Join(live, "docs"))
	os.Symlink(filepath.Join(live, "docs.alt"), filepath.Join(live, "docs"))
	if err := RestoreRunner(src, live, dst)(context.Background(), func(string) {}); err == nil {
		t.Fatal("restore followed a symlink inside the share")
	}
	// a target outside the share root is refused
	if err := RestoreRunner(src, live, filepath.Join(outside, "x"))(context.Background(), func(string) {}); err == nil {
		t.Fatal("target outside the share accepted")
	}
}

// The copy keeps content, permissions and times, copies symlinks as
// symlinks and never overwrites.
func TestM3RestoreTree(t *testing.T) {
	root := t.TempDir()
	snaps := filepath.Join(root, "snapshots")
	snap := "share.20261128T0400"
	base := filepath.Join(snaps, snap, "Projekt")
	os.MkdirAll(filepath.Join(base, "unter"), 0o750)
	os.WriteFile(filepath.Join(base, "a.txt"), []byte("A"), 0o640)
	os.WriteFile(filepath.Join(base, "unter", "b.txt"), []byte("BB"), 0o604)
	os.Symlink("/etc/passwd", filepath.Join(base, "link"))
	old := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
	os.Chtimes(filepath.Join(base, "a.txt"), old, old)
	live := filepath.Join(root, "volume1", "share")
	os.MkdirAll(live, 0o755)

	src, dst, err := RestorePlan(snaps, snap, "Projekt", live, time.Date(2026, 11, 28, 10, 30, 0, 0, time.Local))
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	if err := RestoreRunner(src, live, dst)(context.Background(), func(s string) { lines = append(lines, s) }); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dst, "unter", "b.txt"))
	fi, _ := os.Stat(filepath.Join(dst, "a.txt"))
	target, _ := os.Readlink(filepath.Join(dst, "link"))
	di, _ := os.Stat(filepath.Join(dst, "unter"))
	if string(b) != "BB" || fi.Mode().Perm() != 0o640 || !fi.ModTime().Equal(old) || target != "/etc/passwd" || di.Mode().Perm() != 0o750 {
		t.Fatalf("copy: %q %v %v %q %v (%v)", b, fi.Mode(), fi.ModTime(), target, di.Mode(), lines)
	}
	// running again never overwrites (O_EXCL / mkdirat)
	if err := RestoreRunner(src, live, dst)(context.Background(), func(string) {}); err == nil {
		t.Fatal("existing target overwritten")
	}
}
