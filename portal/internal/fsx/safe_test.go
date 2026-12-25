package fsx

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestWalkRefusesLinks(t *testing.T) {
	base := t.TempDir()
	outside := t.TempDir()
	os.MkdirAll(filepath.Join(base, "a"), 0o755)
	os.Symlink(outside, filepath.Join(base, "a", "lnk"))
	os.MkdirAll(filepath.Join(base, "a", "ok", "b"), 0o755)
	if _, err := OpenBeneath([]string{base}, filepath.Join(base, "a", "lnk", "x"), true, 0o755); !errors.Is(err, ErrLink) {
		t.Errorf("link in the middle: %v", err)
	}
	if ents, _ := os.ReadDir(outside); len(ents) != 0 {
		t.Errorf("created behind the link: %v", ents)
	}
	if _, err := OpenBeneath([]string{base}, filepath.Join(base, "a", "lnk"), false, 0); !errors.Is(err, ErrLink) {
		t.Errorf("link as last component: %v", err)
	}
	d, err := OpenBeneath([]string{base}, filepath.Join(base, "a", "ok", "b", "new"), true, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	d.Close()
	if _, err := os.Stat(filepath.Join(base, "a", "ok", "b", "new")); err != nil {
		t.Error(err)
	}
	// the root itself may be reached through a link (it is trusted)
	l := filepath.Join(t.TempDir(), "rootlink")
	os.Symlink(base, l)
	if d, err := OpenBeneath([]string{l}, filepath.Join(l, "a"), false, 0); err != nil {
		t.Errorf("link to the root: %v", err)
	} else {
		d.Close()
	}
	// outside every root, and the root itself as a name
	if _, err := OpenBeneath([]string{base}, outside, false, 0); err == nil {
		t.Error("outside the roots")
	}
}

func TestRemoveAllKeepsLinkTargets(t *testing.T) {
	base := t.TempDir()
	outside := t.TempDir()
	os.WriteFile(filepath.Join(outside, "keep"), []byte("x"), 0o644)
	os.MkdirAll(filepath.Join(base, "t", "d1", "d2"), 0o755)
	os.WriteFile(filepath.Join(base, "t", "d1", "d2", "f"), nil, 0o644)
	os.Symlink(outside, filepath.Join(base, "t", "d1", "lnk"))
	os.Symlink(outside, filepath.Join(base, "t", "d1", "d2", "lnk2"))
	r, err := OpenRoot(base)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := r.RemoveAll("t"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(base, "t")); err == nil {
		t.Error("tree still there")
	}
	if _, err := os.Stat(filepath.Join(outside, "keep")); err != nil {
		t.Error("followed a link")
	}
	if err := r.RemoveAll("gone"); err != nil {
		t.Error(err)
	}
	for _, bad := range []string{"", ".", "..", "a/b"} {
		if r.RemoveAll(bad) == nil {
			t.Errorf("name %q accepted", bad)
		}
	}
}

func TestWriteNewRefusesLink(t *testing.T) {
	base := t.TempDir()
	outside := filepath.Join(t.TempDir(), "victim")
	os.Symlink(outside, filepath.Join(base, "f"))
	r, _ := OpenRoot(base)
	defer r.Close()
	if err := r.WriteNew("f", []byte("x"), 0o660, os.Getuid(), os.Getgid()); err == nil {
		t.Error("wrote through a link")
	}
	if _, err := os.Stat(outside); err == nil {
		t.Error("created the link target")
	}
	if err := r.WriteNew("g", []byte("x"), 0o660, os.Getuid(), os.Getgid()); err != nil {
		t.Error(err)
	}
}
