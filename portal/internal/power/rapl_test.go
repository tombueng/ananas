package power

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func writeZone(t *testing.T, root, dir, name string, energy, max uint64) string {
	t.Helper()
	d := filepath.Join(root, "sys/class/powercap", dir)
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(d, "name"), []byte(name+"\n"), 0o644)
	os.WriteFile(filepath.Join(d, "max_energy_range_uj"), []byte(strconv.FormatUint(max, 10)+"\n"), 0o644)
	setEnergy(t, d, energy)
	return d
}

func setEnergy(t *testing.T, d string, e uint64) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(d, "energy_uj"), []byte(strconv.FormatUint(e, 10)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRAPLWatts(t *testing.T) {
	root := t.TempDir()
	pkg := writeZone(t, root, "intel-rapl:0", "package-0", 1_000_000, 262143328850)
	core := writeZone(t, root, "intel-rapl:0:0", "core", 500_000, 262143328850)
	writeZone(t, root, "intel-rapl:0:1", "uncore", 0, 262143328850)
	dram := writeZone(t, root, "intel-rapl:0:2", "dram", 200_000, 262143328850)
	r := &RAPL{Root: root}
	if err := r.Discover(); err != nil {
		t.Fatal(err)
	}
	t0 := time.Unix(1000, 0)
	first, err := r.Sample(t0)
	if err != nil || first.Valid {
		t.Fatalf("first sample must not be valid: %+v %v", first, err)
	}
	setEnergy(t, pkg, 1_000_000+38_537_743) // 3.85 W over 10 s
	setEnergy(t, core, 500_000+12_586_000)
	setEnergy(t, dram, 200_000+9_944_676)
	got, err := r.Sample(t0.Add(10 * time.Second))
	if err != nil || !got.Valid {
		t.Fatalf("second sample: %+v %v", got, err)
	}
	if got.Package < 3.85 || got.Package > 3.86 || got.DRAM < 0.99 || got.DRAM > 1.0 || got.Core < 1.25 || got.Core > 1.27 {
		t.Fatalf("watts: %+v", got)
	}
}

func TestRAPLWrap(t *testing.T) {
	root := t.TempDir()
	pkg := writeZone(t, root, "intel-rapl:0", "package-0", 9_900_000, 10_000_000)
	r := &RAPL{Root: root}
	if err := r.Discover(); err != nil {
		t.Fatal(err)
	}
	t0 := time.Unix(0, 0)
	r.Sample(t0)
	setEnergy(t, pkg, 2_100_000) // wrapped: 100 000 to the end + 2 100 000 = 2.2 J in 2 s
	got, _ := r.Sample(t0.Add(2 * time.Second))
	if !got.Valid || got.Package < 1.09 || got.Package > 1.11 {
		t.Fatalf("wrap: %+v", got)
	}
}

func TestRAPLGlitchAndShortWindow(t *testing.T) {
	root := t.TempDir()
	pkg := writeZone(t, root, "intel-rapl:0", "package-0", 0, 0)
	r := &RAPL{Root: root}
	r.Discover()
	t0 := time.Unix(0, 0)
	r.Sample(t0)
	setEnergy(t, pkg, 5_000_000_000) // 5000 W: not real
	if got, _ := r.Sample(t0.Add(time.Second)); got.Valid {
		t.Fatalf("a glitch must not be valid: %+v", got)
	}
	setEnergy(t, pkg, 5_000_100_000)
	if got, _ := r.Sample(t0.Add(1500 * time.Millisecond)); got.Valid {
		t.Fatalf("window under 1 s after the glitch must not be valid: %+v", got)
	}
}

func TestRAPLMissingAndDenied(t *testing.T) {
	r := &RAPL{Root: t.TempDir()}
	if err := r.Discover(); err == nil || r.Available() {
		t.Fatal("no RAPL expected")
	}
	if os.Geteuid() == 0 {
		t.Skip("permission test needs a normal user")
	}
	root := t.TempDir()
	pkg := writeZone(t, root, "intel-rapl:0", "package-0", 1, 0)
	os.Chmod(filepath.Join(pkg, "energy_uj"), 0o000)
	r = &RAPL{Root: root}
	r.Discover()
	if _, err := r.Sample(time.Now()); err == nil {
		t.Fatal("unreadable counter must be an error")
	}
}
