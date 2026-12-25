package power

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestParseStandby(t *testing.T) {
	cases := []struct{ out, state, reason string }{
		{"smartctl 7.4\n\nDevice is in STANDBY mode, exit(2)\n", "standby", ""},
		{"Device is in SLEEP mode, exit(2)", "sleep", ""},
		{"=== START OF INFORMATION SECTION ===\nDevice Model: WDC\nSMART support is: Enabled\nPower mode is:    ACTIVE or IDLE\n", "active", ""},
		{"Power mode was:  STANDBY\n", "standby", ""},
		{"/dev/sdb: Unknown USB bridge [0xf400:0xf400 (0x100)]\nPlease specify device type with the -d option.", "unknown", "usb_bridge"},
		{"Smartctl open device: /dev/sda failed: Permission denied", "unknown", "permission"},
		{"=== START OF INFORMATION SECTION ===\nModel Number: Samsung\n", "unknown", "unparsed"},
		{"Device Model: x\nSMART support is: Available", "active", ""},
		{"", "unknown", "unparsed"},
	}
	for _, c := range cases {
		s, r := ParseStandby(c.out)
		if s != c.state || r != c.reason {
			t.Errorf("%q: got %s/%s want %s/%s", c.out, s, r, c.state, c.reason)
		}
	}
}

func TestStandbyCode(t *testing.T) {
	for min, want := range map[int]int{0: 0, -3: 0, 1: 12, 10: 120, 20: 240, 21: 241, 30: 241, 45: 242, 60: 242, 90: 243, 330: 251, 999: 251} {
		if got := StandbyCode(min); got != want {
			t.Errorf("StandbyCode(%d)=%d want %d", min, got, want)
		}
	}
}

func TestListDisksAndProbe(t *testing.T) {
	root := t.TempDir()
	mk := func(name, rot, model, devpath string) {
		b := filepath.Join(root, "sys/block", name)
		os.MkdirAll(filepath.Join(b, "queue"), 0o755)
		os.WriteFile(filepath.Join(b, "queue/rotational"), []byte(rot+"\n"), 0o644)
		real := filepath.Join(root, "sys/devices", devpath)
		os.MkdirAll(real, 0o755)
		os.WriteFile(filepath.Join(real, "model"), []byte(model+"\n"), 0o644)
		os.Symlink(real, filepath.Join(b, "device"))
	}
	mk("sda", "1", "WDC WD30EFRX", "pci0000:00/0000:00:12.0/ata1/host0/target0:0:0/0:0:0:0")
	mk("sdb", "1", "DiskStation", "pci0000:00/0000:00:15.0/usb1/1-4/1-4:1.0/host4/target4:0:0/4:0:0:0")
	os.MkdirAll(filepath.Join(root, "sys/block/dm-0"), 0o755)
	os.MkdirAll(filepath.Join(root, "sys/block/loop0"), 0o755)
	ds := ListDisks(root)
	if len(ds) != 2 || ds[0].Name != "sda" || ds[0].Transport != "ata" || !ds[0].Rotational || ds[1].Transport != "usb" {
		t.Fatalf("%+v", ds)
	}
	var called []string
	run := func(_ context.Context, _ string, name string, args ...string) (string, error) {
		called = append(called, name+" "+args[len(args)-1])
		return "Power mode is:    ACTIVE or IDLE", nil
	}
	if s, r := ProbeDisk(context.Background(), run, ds[0]); s != "active" || r != "" {
		t.Fatal(s, r)
	}
	if s, r := ProbeDisk(context.Background(), run, ds[1]); s != "skipped" || r != "usb" {
		t.Fatal(s, r)
	}
	if len(called) != 1 || called[0] != "smartctl /dev/sda" {
		t.Fatalf("only the ATA disk is probed, and only with smartctl: %v", called)
	}
}
