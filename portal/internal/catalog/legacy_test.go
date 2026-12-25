package catalog

import (
	"os"
	"path/filepath"
	"testing"
)

// A meta.toml of the German versions still loads.
func TestOldMetaTomlStillLoads(t *testing.T) {
	m, err := decodeMeta([]byte(`id = "x"
name = "X"
description = "d"
description_en = "d"
image = "a/b:1"
web_port = 8080
web_scheme = "http"
[anpassung]
sso = "nein"
kein_sso = "weil"
kein_sso_en = "because"
lokal_aus = "neu"
`))
	if err != nil {
		t.Fatal(err)
	}
	c := m.Customization
	if c.SSO != "no" || c.NoSSO != "weil" || c.NoSSOEN != "because" || c.LocalOff != "new" {
		t.Fatalf("%+v", c)
	}
	if _, err := decodeMeta([]byte("id = \"x\"\n[anpassung]\nunbekannt = 1\n")); err == nil {
		t.Fatal("unknown keys must be refused")
	}
}

// The markers: the portal writes both names (older appupdate reads the old
// one), reads either, and an old customization state is understood.
func TestMarkersOldAndNew(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "app")
	os.MkdirAll(dir, 0o755)
	if err := writeMarker(dir, Marker{ID: "app", Image: "i"}); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{MarkerFile, OldMarkerFile} {
		if _, err := os.Stat(filepath.Join(dir, n)); err != nil {
			t.Fatalf("%s missing", n)
		}
	}
	os.Remove(filepath.Join(dir, MarkerFile))
	if mk := ReadMarker(dir); mk == nil || mk.ID != "app" {
		t.Fatalf("old marker alone: %v", mk)
	}
	os.WriteFile(filepath.Join(dir, ".nasportal-anpassung.json"),
		[]byte(`{"adapter":"x","sso":"aktiv","steps":[{"name":"a","status":"schon"},{"name":"b","status":"uebersprungen"},{"name":"c","status":"fehler"}]}`), 0o644)
	st := ReadCustomization(dir)
	if st == nil || st.SSO != "active" || st.Steps[0].Status != "already" || st.Steps[1].Status != "skipped" || st.Steps[2].Status != "error" {
		t.Fatalf("%+v", st)
	}
}
