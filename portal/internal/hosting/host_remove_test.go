package hosting

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRemoveFirstLevelFolderOfARoot(t *testing.T) {
	base := t.TempDir()
	site := filepath.Join(base, "shop")
	if err := os.MkdirAll(filepath.Join(site, "www"), 0o755); err != nil {
		t.Fatal(err)
	}
	h := OSHost{Roots: []string{base}}
	if err := h.Remove(site); err != nil {
		t.Fatalf("Remove(%s): %v", site, err)
	}
	if _, err := os.Stat(site); !os.IsNotExist(err) {
		t.Fatal("site folder still there")
	}
	if err := h.Remove(base); err == nil {
		t.Fatal("removing the root itself must be refused")
	}
}
