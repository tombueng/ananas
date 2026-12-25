package config

import (
	"strings"
	"testing"
	"time"
)

func TestLoadNewKeys(t *testing.T) {
	c, err := Parse("t", []byte(`
data = "/d"
interval = "30s"
write_interval = "10m"
[limits]
points_per_request = 5
[processes]
enabled = false
max_count = 3
[targets]
"10.0.0.1" = "x"
[[job]]
name = "a"
folders = ["/x"]
interface = "wg0"
[interfaces]
"10.0.0.1" = "wg9"
`))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Warnings) != 0 || c.Data != "/d" || c.Interval.Duration != 30*time.Second || c.WriteInterval.Duration != 10*time.Minute ||
		c.Limits.PointsPerRequest != 5 || c.Processes.Enabled || c.Processes.MaxCount != 3 || c.Targets["10.0.0.1"] != "x" ||
		len(c.Job) != 1 || c.Job[0].Folders[0] != "/x" || c.Job[0].Iface != "wg0" || c.Ifaces["10.0.0.1"] != "wg9" {
		t.Fatalf("%+v %v", c, c.Warnings)
	}
}

func TestLoadOldKeysWarnOncePerKey(t *testing.T) {
	c, err := Parse("t", []byte(`
daten = "/old"
intervall = "30s"
schreibintervall = "10m"
[grenzen]
punkte_je_anfrage = 5
serien_je_app = 7
[prozesse]
aktiv = false
hoechstens = 3
[ziele]
"10.0.0.1" = "x"
[[auftrag]]
name = "a"
ordner = ["/x"]
schnittstelle = "wg0"
[[auftrag]]
name = "b"
ordner = ["/y"]
[schnittstellen]
"10.0.0.1" = "wg9"
`))
	if err != nil {
		t.Fatal(err)
	}
	if c.Data != "/old" || c.Interval.Duration != 30*time.Second || c.Limits.PointsPerRequest != 5 || c.Limits.SeriesPerApp != 7 ||
		c.Processes.Enabled || c.Processes.MaxCount != 3 || c.Targets["10.0.0.1"] != "x" ||
		len(c.Job) != 2 || c.Job[0].Folders[0] != "/x" || c.Job[0].Iface != "wg0" || c.Job[1].Folders[0] != "/y" || c.Ifaces["10.0.0.1"] != "wg9" {
		t.Fatalf("%+v", c)
	}
	// one warning per old key occurrence
	seen := map[string]int{}
	for _, w := range c.Warnings {
		seen[w]++
	}
	for _, key := range []string{`"daten"`, `"intervall"`, `"schreibintervall"`, `"grenzen"`, `"grenzen.punkte_je_anfrage"`, `"prozesse.aktiv"`, `"ziele"`, `"auftrag"`, `"schnittstellen"`} {
		found := false
		for w := range seen {
			if strings.Contains(w, key+" is deprecated") {
				found = true
			}
		}
		if !found {
			t.Errorf("no warning for %s: %v", key, c.Warnings)
		}
	}
	for w, n := range seen {
		if n != 1 && !strings.Contains(w, "auftrag.") {
			t.Errorf("%q reported %d times", w, n)
		}
	}
}

func TestOldAndNewTogetherNewWins(t *testing.T) {
	c, err := Parse("t", []byte("daten = \"/old\"\ndata = \"/new\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if c.Data != "/new" {
		t.Fatalf("%s", c.Data)
	}
	if len(c.Warnings) != 2 {
		t.Fatalf("%v", c.Warnings)
	}
}

func TestUnknownKeyAndExample(t *testing.T) {
	if _, err := Parse("t", []byte("unsinn = 1\n")); err == nil || !strings.Contains(err.Error(), "unknown setting") {
		t.Fatalf("%v", err)
	}
	if _, err := Parse("t", []byte(Example)); err != nil {
		t.Fatalf("the example must be valid: %v", err)
	}
	if _, err := Parse("t", []byte("interval = \"1s\"\n")); err == nil {
		t.Fatal("interval below 10s accepted")
	}
}

func TestTCPAllInterfacesWarns(t *testing.T) {
	c, err := Parse("t", []byte(`tcp = ["127.0.0.1:8790", "0.0.0.0:8790", ":9000"]`))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Warnings) != 2 {
		t.Errorf("warnings: %v", c.Warnings)
	}
	if _, err := Parse("t", []byte(`tcp = ["8790"]`)); err == nil {
		t.Error("address without port accepted")
	}
}
