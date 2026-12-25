package hardware

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"nasportal/internal/model"
)

func TestParseCommand(t *testing.T) {
	ok := map[string]struct {
		name string
		v    int
	}{
		"beep": {"beep", 0}, "led-test": {"led-test", 0}, "auto": {"auto", 0},
		"fan 15": {"fan", 15}, "fan 65": {"fan", 65}, "fan 99": {"fan", 99},
	}
	for want, in := range ok {
		got, err := ParseCommand(in.name, in.v)
		if err != nil || got != want {
			t.Errorf("ParseCommand(%q,%d) = %q, %v", in.name, in.v, got, err)
		}
	}
	for _, in := range []struct {
		name string
		v    int
	}{{"fan", 14}, {"fan", 100}, {"fan", 0}, {"fan", -5}, {"1", 0}, {"reboot", 0}, {"", 0}, {"beep\nfan 99", 0}} {
		if _, err := ParseCommand(in.name, in.v); model.KindOf(err) != model.KindInvalid {
			t.Errorf("ParseCommand(%q,%d): expected invalid, got %v", in.name, in.v, err)
		}
	}
}

func TestParseLine(t *testing.T) {
	for in, want := range map[string]string{"beep": "beep", " fan  40 ": "fan 40", "auto": "auto", "led-test": "led-test"} {
		if got, err := ParseLine(in); err != nil || got != want {
			t.Errorf("ParseLine(%q) = %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "fan", "fan x", "fan 5", "fan 40 1", "beep\n1", "auto\x00", "1", "; rm -rf /"} {
		if _, err := ParseLine(in); err == nil {
			t.Errorf("ParseLine(%q): expected error", in)
		}
	}
}

func TestWriteCommand(t *testing.T) {
	dir := t.TempDir()
	cmd := filepath.Join(dir, "cmd")
	if err := WriteCommand(cmd, "fan 40", time.Second); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(cmd)
	if err != nil || string(b) != "fan 40\n" {
		t.Fatalf("content %q, %v", b, err)
	}
	// no temp files left behind
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("unexpected files: %v", entries)
	}
	// previous command not consumed -> busy
	err = WriteCommand(cmd, "beep", 120*time.Millisecond)
	if model.KindOf(err) != model.KindBusy {
		t.Fatalf("expected busy, got %v", err)
	}
	// service consumes the file while we wait -> success
	go func() {
		time.Sleep(100 * time.Millisecond)
		os.Remove(cmd)
	}()
	if err := WriteCommand(cmd, "beep", 2*time.Second); err != nil {
		t.Fatalf("after consume: %v", err)
	}
	if b, _ := os.ReadFile(cmd); string(b) != "beep\n" {
		t.Fatalf("content %q", b)
	}
	// invalid lines never reach the file
	os.Remove(cmd)
	if err := WriteCommand(cmd, "fan 100", time.Second); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("expected invalid, got %v", err)
	}
	if _, err := os.Stat(cmd); !os.IsNotExist(err) {
		t.Fatal("invalid command was written")
	}
	// missing directory
	if err := WriteCommand(filepath.Join(dir, "nope", "cmd"), "beep", time.Second); model.KindOf(err) != model.KindUnavailable {
		t.Fatalf("expected unavailable, got %v", err)
	}
}

const sample = `{"time":1795800000,"cpu_temp":41.0,"disk_temps":{"ata1":33.0},"fan_percent":20,"fan_mode":"auto","bays":{"1":"green","2":"off"},"disks":{"ata1":"sda"},"status":"ok"}`

func TestReadState(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.json")
	os.WriteFile(p, []byte(sample), 0o644)
	hw := ReadState(p, "DS218+", time.Unix(1795800004, 0))
	if !hw.Available || hw.Stale || hw.State == nil || hw.Age != 4 {
		t.Fatalf("unexpected: %+v", hw)
	}
	st := hw.State
	if *st.CPUTemp != 41 || st.DiskTemps["ata1"] != 33 || *st.FanPercent != 20 || st.Bays["2"] != "off" || st.Disks["ata1"] != "sda" {
		t.Fatalf("decoded wrong: %+v", st)
	}
	if hw.FanManual {
		t.Fatal("auto mode reported as manual")
	}
	if hw := ReadState(p, "DS218+", time.Unix(1795800100, 0)); !hw.Stale {
		t.Fatal("old state not stale")
	}
	os.WriteFile(p, []byte(`{"time":1795800000,"cpu_temp":null,"fan_percent":null,"fan_mode":"manuell","bays":{},"status":"warn"}`), 0o644)
	hw = ReadState(p, "DS218+", time.Unix(1795800000, 0))
	if !hw.Available || hw.State.CPUTemp != nil || !hw.FanManual {
		t.Fatalf("null handling: %+v", hw)
	}
	os.WriteFile(p, []byte(`{"time":`), 0o644)
	if hw := ReadState(p, "DS218+", time.Now()); hw.Available || hw.Error == "" {
		t.Fatal("broken json accepted")
	}
	if hw := ReadState(filepath.Join(t.TempDir(), "x"), "DS218+", time.Now()); hw.Available || hw.Error == "" {
		t.Fatal("missing file accepted")
	}
}

func TestBayOfPort(t *testing.T) {
	if BayOfPort("ata1") != 1 || BayOfPort("ata2") != 2 || BayOfPort("sda") != 0 || BayOfPort("ata") != 0 {
		t.Fatal("BayOfPort wrong")
	}
}
