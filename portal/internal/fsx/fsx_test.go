package fsx

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestBackupAndAtomicWrite(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "etc", "samba", "smb.conf")
	os.MkdirAll(filepath.Dir(f), 0o755)
	os.WriteFile(f, []byte("old"), 0o644)
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	b, err := NewBackupSet(filepath.Join(dir, "backup"), now)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := b.Save(f)
	if err != nil || filepath.Base(filepath.Dir(saved)) != "samba" {
		t.Fatalf("%s %v", saved, err)
	}
	if got, _ := b.Save(filepath.Join(dir, "missing")); got != "" {
		t.Fatal("missing file must be skipped")
	}
	b2, _ := NewBackupSet(filepath.Join(dir, "backup"), now)
	if b2.Dir == b.Dir {
		t.Fatal("same second must give a new directory")
	}
	if err := WriteFileAtomic(f, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(f)
	if data, _ := os.ReadFile(f); string(data) != "new" || st.Mode().Perm() != 0o644 {
		t.Fatalf("content %q mode %v", data, st.Mode().Perm())
	}
	if err := b.Restore(f); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(f); string(data) != "old" {
		t.Fatal("restore failed")
	}
	entries, _ := os.ReadDir(filepath.Dir(f))
	if len(entries) != 1 {
		t.Fatalf("temp files left: %v", entries)
	}
}
