package updater

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadConfig(t *testing.T) {
	dir := t.TempDir()
	c, err := LoadConfig(filepath.Join(dir, "gibt-es-nicht.toml"))
	if err != nil || c.CatalogMode != ModeAuto || c.ForeignMode != ModeAuto {
		t.Fatalf("defaults: %v %+v", err, c)
	}
	p := filepath.Join(dir, "c.toml")
	os.WriteFile(p, []byte(`
catalog_mode = "notify"
check_time = "15m"
[[project]]
name = "paperless"
folder = "/volume1/docker/paperless"
mode = "notify"
exclude_data = ["/volume1/docker/paperless/consume"]
`), 0o644)
	c, err = LoadConfig(p)
	if err != nil || c.CatalogMode != modeNotify() || c.CheckTime != Duration(15*60*1e9) || len(c.Projects) != 1 {
		t.Fatalf("%v %+v", err, c)
	}
	for name, body := range map[string]string{
		"unknown key": "exclude_dateen = []\n",
		"mode":        "[[project]]\nname = \"a\"\nmode = \"always\"\n",
		"duplicate":   "[[project]]\nname = \"a\"\n[[project]]\nname = \"a\"\n",
		"relative":    "[[project]]\nname = \"a\"\ndata = [\"data\"]\n",
		"root":        "[[project]]\nname = \"a\"\ndata = [\"/\"]\n",
		"name":        "[[project]]\nname = \"../x\"\n",
		"duration":    "stable = \"bald\"\n",
	} {
		os.WriteFile(p, []byte(body), 0o644)
		if _, err := LoadConfig(p); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	// the shipped example must load
	for _, ex := range []string{"../../config.example.toml", "../../beispiel-nas1.toml"} {
		if _, serr := os.Stat(ex); serr != nil {
			t.Fatal(serr)
		}
		if _, err := LoadConfig(ex); err != nil {
			t.Errorf("%s: %v", ex, err)
		}
	}
	_ = strings.TrimSpace
}

func modeNotify() string { return ModeReport }

// Old German keys and values are still read, one warning per old key; the new name wins.
func TestLoadConfigLegacyKeys(t *testing.T) {
	p := filepath.Join(t.TempDir(), "old.toml")
	os.WriteFile(p, []byte(`
katalog_modus = "melden"
fremd_modus = "aus"
statusdatei = "/run/x/status.json"
pruefzeit = "15m"
behalten_tage = 3
[[projekt]]
name = "a"
ordner = "/volume1/docker/a"
dateien = ["compose.yaml"]
modus = "melden"
daten = ["/volume1/docker/a/db"]
ohne_daten = ["/volume1/docker/a/in"]
pruefzeit = "20m"
[[projekt]]
name = "b"
modus = "auto"
`), 0o644)
	c, err := LoadConfig(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.CatalogMode != ModeReport || c.ForeignMode != ModeOff || c.StatusFile != "/run/x/status.json" ||
		c.CheckTime != Duration(15*60*1e9) || c.KeepDays != 3 || len(c.Projects) != 2 {
		t.Fatalf("%+v", c)
	}
	a := c.Projects[0]
	if a.Folder != "/volume1/docker/a" || len(a.Files) != 1 || a.Mode != ModeReport || len(a.Data) != 1 || len(a.NoData) != 1 || a.CheckTime != Duration(20*60*1e9) {
		t.Fatalf("%+v", a)
	}
	// one warning per old key, not per project
	count := 0
	for _, w := range c.Warnings {
		if strings.Contains(w, `"project.pruefzeit"`) {
			count++
		}
	}
	if count != 1 || len(c.Warnings) < 10 {
		t.Errorf("warnings: %q", c.Warnings)
	}
	// both names: the new one wins
	os.WriteFile(p, []byte("stabil = \"1m\"\nstable = \"2m\"\n"), 0o644)
	if c, err = LoadConfig(p); err != nil || c.Stable != Duration(2*60*1e9) {
		t.Errorf("both: %v %+v", err, c.Stable)
	}
}

func TestLegacyJSONState(t *testing.T) {
	old := `{"gesperrt":{"a/web":"x@sha"},"gemeldet":{"a/web":"y"},"wiederherstellungspunkte":[{"project":"a","time":1,"snapshots":["s"],"tags":null}],
	"unversendet":[{"art":"update.app","t":5,"daten":{"name":"a","dienst":"web","alt":"1","neu":"2","ergebnis":"nur_gemeldet","text":"t"}}]}`
	var p persisted
	if err := unmarshalLegacy([]byte(old), &p); err != nil {
		t.Fatal(err)
	}
	if p.Blocked["a/web"] != "x@sha" || p.Reported["a/web"] != "y" || len(p.Kept) != 1 || len(p.Pending) != 1 ||
		p.Pending[0].Kind != "update.app" || p.Pending[0].Data.Service != "web" || p.Pending[0].Data.Old != "1" || p.Pending[0].Data.Result != "nur_gemeldet" {
		t.Fatalf("%+v", p)
	}
	if currentValue(p.Pending[0].Data.Result) != ResultReported || currentValue("rueckfall") != PhaseRollback || currentValue("ok") != "ok" {
		t.Error("values")
	}
}

func TestLoadModes(t *testing.T) {
	dir := t.TempDir()
	if m := LoadModes(dir); m != nil {
		t.Fatalf("missing file: %v", m)
	}
	os.WriteFile(filepath.Join(dir, ModesFile), []byte(`{"paperless":"auto","immich":"melden","x":"quatsch","":"auto"}`), 0o600)
	m := LoadModes(dir)
	if len(m) != 2 || m["paperless"] != ModeAuto || m["immich"] != ModeReport {
		t.Fatalf("%v", m)
	}
	os.WriteFile(filepath.Join(dir, ModesFile), []byte(`kaputt`), 0o600)
	if m := LoadModes(dir); m != nil {
		t.Fatalf("broken file: %v", m)
	}
}
