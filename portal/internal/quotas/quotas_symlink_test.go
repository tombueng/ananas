package quotas

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolvedBaseThroughSymlink(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "disk")
	if err := os.MkdirAll(filepath.Join(real, "tenants", "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "volume1")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(link, "tenants")
	r, err := filepath.EvalSymlinks(filepath.Join(base, "a"))
	if err != nil {
		t.Fatal(err)
	}
	if inside(base, r) {
		t.Fatal("test setup: the plain comparison must fail through the symlink")
	}
	if !inside(resolved(base), r) {
		t.Errorf("resolved base %q does not contain %q", resolved(base), r)
	}
}
