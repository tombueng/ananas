package hardware

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDetect(t *testing.T) {
	dir := t.TempDir()
	oldU, oldM := unitFiles, modelFiles
	defer func() { unitFiles, modelFiles = oldU, oldM }()
	unit, mf := filepath.Join(dir, "ds218plus-hw.service"), filepath.Join(dir, "model")
	unitFiles, modelFiles = []string{unit}, []string{mf}
	os.WriteFile(mf, []byte("Raspberry Pi 5 Model B\x00"), 0o600)
	missing := filepath.Join(dir, "none", "state.json")

	if n, g := Detect("DS218+", missing); !g || n != "Raspberry Pi 5 Model B" {
		t.Errorf("generic host: %q %v", n, g)
	}
	if n, g := Detect("DS213j", missing); g || n != "DS213j" {
		t.Errorf("configured model: %q %v", n, g)
	}
	if _, g := Detect("DS218+", filepath.Join(dir, "state.json")); g {
		t.Error("existing state folder must count as a device")
	}
	os.WriteFile(unit, nil, 0o600)
	if _, g := Detect("DS218+", missing); g {
		t.Error("installed service (stopped) must count as a device")
	}
	if hw := ReadState("", "x", time.Now()); !hw.None || hw.Available || hw.Error != "" {
		t.Errorf("no hardware service: %+v", hw)
	}
}
