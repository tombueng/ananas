package fsx

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOpenBeneathCreatesMissingRoot(t *testing.T) {
	base := filepath.Join(t.TempDir(), "hosting")
	d, err := OpenBeneath([]string{base}, filepath.Join(base, "site"), true, 0o755)
	if err != nil {
		t.Fatalf("first site below a missing root: %v", err)
	}
	d.Close()
	if fi, err := os.Stat(filepath.Join(base, "site")); err != nil || !fi.IsDir() {
		t.Fatal("site folder not created")
	}
	if _, err := OpenBeneath([]string{filepath.Join(t.TempDir(), "none")}, filepath.Join(t.TempDir(), "x"), false, 0); err == nil {
		t.Fatal("a path outside the roots must be refused")
	}
}

func TestOpenBeneathAcceptsTheRootItself(t *testing.T) {
	base := t.TempDir()
	if err := os.MkdirAll(filepath.Join(base, "a", "b"), 0o755); err != nil {
		t.Fatal(err)
	}
	d, err := OpenBeneath([]string{base}, base, false, 0)
	if err != nil {
		t.Fatalf("root itself: %v", err)
	}
	defer d.Close()
	if err := d.RemoveAll("a"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(base, "a")); !os.IsNotExist(err) {
		t.Fatal("a was not removed")
	}
	if _, err := OpenBeneath([]string{base}, filepath.Dir(base), false, 0); err == nil {
		t.Fatal("the parent of a root must be refused")
	}
}
