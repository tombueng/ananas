package gettingstarted

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOldPointNamesInHiddenFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "einrichtung.json")
	os.WriteFile(p, []byte(`{"hidden":{"admin":["meldungen","ha_sicherung","immich"]}}`), 0o600)
	h := &Hidden{Path: p}
	got := h.For("admin")
	if !got["notifications"] || !got["ha_backup"] || !got["immich"] || got["meldungen"] {
		t.Fatalf("%v", got)
	}
	h.Set("admin", "meldungen", false) // old name in a request
	if h.For("admin")["notifications"] {
		t.Fatal("old name not understood")
	}
}
