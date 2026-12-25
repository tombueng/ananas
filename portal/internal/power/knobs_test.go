package power

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"nasportal/internal/config"
)

type fakeRun struct{ calls [][]string }

func (f *fakeRun) run(_ context.Context, _ string, name string, args ...string) (string, error) {
	f.calls = append(f.calls, append([]string{name}, args...))
	if name == "ethtool" {
		if len(args) > 0 && args[0] == "--show-eee" {
			return "EEE settings for eth0:\n\tEEE status: enabled - inactive\n", nil
		}
		if len(args) == 1 {
			return "Settings for eth0:\n\tSupports Wake-on: pumbg\n\tWake-on: d\n\tSpeed: 1000Mb/s\n", nil
		}
	}
	return "", nil
}

func put(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, rel)
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func get(t *testing.T, root, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

// fakeNAS builds a small sysfs of an x86 NAS with one SSD, one HDD, a boot flash.
func fakeNAS(t *testing.T) (*Knobs, *fakeRun) {
	root := t.TempDir()
	for i := 0; i < 2; i++ {
		d := "sys/devices/system/cpu/cpu" + string(rune('0'+i)) + "/cpufreq/"
		put(t, root, d+"scaling_governor", "performance\n")
		put(t, root, d+"scaling_available_governors", "performance schedutil\n")
		put(t, root, d+"cpuinfo_max_freq", "2500000\n")
		put(t, root, d+"cpuinfo_min_freq", "800000\n")
		put(t, root, d+"scaling_max_freq", "2500000\n")
	}
	put(t, root, "sys/devices/system/cpu/intel_pstate/no_turbo", "0\n")
	put(t, root, "sys/class/scsi_host/host0/link_power_management_policy", "keep_firmware_settings\n")
	put(t, root, "sys/bus/usb/devices/1-4/power/control", "on\n")
	put(t, root, "sys/bus/usb/devices/1-4/1-4:1.0/bInterfaceClass", "08\n") // flash: untouchable
	put(t, root, "sys/bus/usb/devices/1-5/power/control", "on\n")
	put(t, root, "sys/bus/usb/devices/1-5/1-5:1.0/bInterfaceClass", "ff\n")
	put(t, root, "sys/bus/usb/devices/usb1/power/control", "auto\n")
	put(t, root, "sys/bus/pci/devices/0000:00:02.0/power/control", "on\n")
	put(t, root, "sys/bus/pci/devices/0000:00:02.0/class", "0x030000\n")
	put(t, root, "sys/bus/pci/devices/0000:00:12.0/power/control", "on\n")
	put(t, root, "sys/bus/pci/devices/0000:00:12.0/class", "0x010601\n") // SATA: untouchable
	put(t, root, "sys/class/leds/synology:amber:disk1/brightness", "0\n")
	put(t, root, "sys/class/leds/nas:green:power/brightness", "255\n")
	put(t, root, "sys/class/net/eth0/carrier", "1\n")
	put(t, root, "sys/class/net/eth0/address", "00:11:32:aa:bb:cc\n")
	os.MkdirAll(filepath.Join(root, "sys/devices/pci/0000:00:1c.0/net/eth0"), 0o755)
	os.Symlink(filepath.Join(root, "sys/devices/pci/0000:00:1c.0"), filepath.Join(root, "sys/class/net/eth0/device"))
	put(t, root, "usr/sbin/smartctl", "#!/bin/sh\n")
	put(t, root, "usr/sbin/ethtool", "#!/bin/sh\n")
	hdd := filepath.Join(root, "sys/devices/pci/ata1/host0/target0:0:0/0:0:0:0")
	os.MkdirAll(hdd, 0o755)
	os.MkdirAll(filepath.Join(root, "sys/block/sda/queue"), 0o755)
	put(t, root, "sys/block/sda/queue/rotational", "1\n")
	os.Symlink(hdd, filepath.Join(root, "sys/block/sda/device"))
	f := &fakeRun{}
	fan := 0
	manual := false
	k := &Knobs{Root: root, Run: f.run,
		FanState: func() (int, bool, bool) { return fan, manual, true },
		FanSet: func(line string) error {
			if line == "auto" {
				manual = false
			} else {
				manual = true
				fan = 40
			}
			return nil
		}}
	return k, f
}

func caps(k *Knobs) map[string]Capability {
	m := map[string]Capability{}
	for _, c := range k.Detect(context.Background()) {
		m[c.Knob] = c
	}
	return m
}

func TestDetectFullDevice(t *testing.T) {
	k, _ := fakeNAS(t)
	c := caps(k)
	for _, id := range []string{KnobGovernor, KnobMaxFreq, KnobNoTurbo, KnobStandby, KnobSataLPM, KnobUSB, KnobPCI, KnobEEE, KnobWOL, KnobFan, KnobLEDs} {
		if !c[id].Supported {
			t.Errorf("%s should be supported: %+v", id, c[id])
		}
		if c[id].Verified != "read" {
			t.Errorf("%s: detection is read only, Verified=%q", id, c[id].Verified)
		}
	}
	if c[KnobEPP].Supported || c[KnobEPP].Reason != "no_epp" {
		t.Errorf("epp: %+v", c[KnobEPP])
	}
	if c[KnobGovernor].Current != "performance" || len(c[KnobGovernor].Options) != 2 {
		t.Errorf("%+v", c[KnobGovernor])
	}
	if c[KnobLEDs].Current != "1" { // the amber LED is a warning LED and not offered
		t.Errorf("leds: %+v", c[KnobLEDs])
	}
	if c[KnobUSB].Current != "1" || c[KnobPCI].Current != "1" {
		t.Errorf("usb %+v pci %+v", c[KnobUSB], c[KnobPCI])
	}
}

func TestDetectBareARM(t *testing.T) {
	root := t.TempDir()
	k := &Knobs{Root: root, Run: (&fakeRun{}).run}
	for id, c := range caps(k) {
		if c.Supported {
			t.Errorf("%s must not be supported on an empty system: %+v", id, c)
		}
		if c.Reason == "" {
			t.Errorf("%s: unsupported without a reason", id)
		}
	}
}

func TestPlanAndWrite(t *testing.T) {
	k, f := fakeNAS(t)
	ctx := context.Background()
	yes, mins := true, 10
	fan := 0
	p := config.PowerProfile{Governor: "schedutil", MaxFreqPercent: 60, NoTurbo: &yes, StandbyMinutes: &mins, SataLPM: "med_power_with_dipm",
		USBAutosuspend: &yes, PCIRuntimePM: &yes, EEE: &yes, WOL: "g", Fan: &fan, LEDsOff: &yes}
	changes, items := k.Plan(ctx, p)
	byKnob := map[string][]Change{}
	for _, c := range changes {
		byKnob[c.Knob] = append(byKnob[c.Knob], c)
	}
	if len(byKnob[KnobGovernor]) != 2 || len(byKnob[KnobMaxFreq]) != 2 || byKnob[KnobMaxFreq][0].New != "1500000" {
		t.Fatalf("cpu: %+v", byKnob)
	}
	if len(byKnob[KnobUSB]) != 1 || !strings.Contains(byKnob[KnobUSB][0].Target, "1-5") {
		t.Fatalf("usb must skip the storage device and the root hub: %+v", byKnob[KnobUSB])
	}
	if len(byKnob[KnobPCI]) != 1 || !strings.Contains(byKnob[KnobPCI][0].Target, "00:02.0") {
		t.Fatalf("pci must skip the SATA controller: %+v", byKnob[KnobPCI])
	}
	if len(byKnob[KnobLEDs]) != 1 || !strings.Contains(byKnob[KnobLEDs][0].Target, "green") {
		t.Fatalf("leds: %+v", byKnob[KnobLEDs])
	}
	if s := byKnob[KnobStandby]; len(s) != 1 || s[0].Target != "sda" || s[0].New != "120" || s[0].Old != "unknown" {
		t.Fatalf("standby: %+v", s)
	}
	if len(byKnob[KnobWOL]) != 1 || byKnob[KnobWOL][0].New != "g" || len(byKnob[KnobEEE]) != 0 {
		t.Fatalf("net: %+v", byKnob) // EEE is already on: no change
	}
	if len(byKnob[KnobFan]) != 0 {
		t.Fatalf("fan is already automatic: %+v", byKnob[KnobFan])
	}
	if len(items) != 11 {
		t.Fatalf("items: %d %+v", len(items), items)
	}
	for _, c := range changes {
		if err := k.Write(ctx, c); err != nil {
			t.Fatalf("%+v: %v", c, err)
		}
	}
	if get(t, k.Root, "sys/devices/system/cpu/cpu1/cpufreq/scaling_governor") != "schedutil" ||
		get(t, k.Root, "sys/devices/system/cpu/cpu0/cpufreq/scaling_max_freq") != "1500000" ||
		get(t, k.Root, "sys/devices/system/cpu/intel_pstate/no_turbo") != "1" ||
		get(t, k.Root, "sys/bus/usb/devices/1-5/power/control") != "auto" ||
		get(t, k.Root, "sys/bus/usb/devices/1-4/power/control") != "on" ||
		get(t, k.Root, "sys/class/scsi_host/host0/link_power_management_policy") != "med_power_with_dipm" ||
		get(t, k.Root, "sys/class/leds/nas:green:power/brightness") != "0" {
		t.Fatal("values were not written")
	}
	var saw []string
	for _, c := range f.calls {
		saw = append(saw, strings.Join(c, " "))
	}
	joined := strings.Join(saw, "|")
	if !strings.Contains(joined, "smartctl -s standby,120 /dev/sda") || !strings.Contains(joined, "ethtool -s eth0 wol g") {
		t.Fatalf("programs: %s", joined)
	}
	// planning again finds nothing left to change except what cannot be read back (standby)
	again, _ := k.Plan(ctx, config.PowerProfile{Governor: "schedutil", MaxFreqPercent: 60, NoTurbo: &yes, SataLPM: "med_power_with_dipm", USBAutosuspend: &yes, PCIRuntimePM: &yes, LEDsOff: &yes})
	if len(again) != 0 {
		t.Fatalf("second plan must be empty: %+v", again)
	}
}

func TestPlanUnsupportedGovernorAndFan(t *testing.T) {
	k, _ := fakeNAS(t)
	_, items := k.Plan(context.Background(), config.PowerProfile{Governor: "powersave"})
	if len(items) != 1 || items[0].Supported || items[0].Reason != "not_offered" {
		t.Fatalf("%+v", items)
	}
	k.FanState = nil
	n := 50
	_, items = k.Plan(context.Background(), config.PowerProfile{Fan: &n})
	if len(items) != 1 || items[0].Supported || items[0].Reason != "fan_device_controlled" {
		t.Fatalf("%+v", items)
	}
}

func TestWriteRefusesForeignTargets(t *testing.T) {
	k, _ := fakeNAS(t)
	ctx := context.Background()
	bad := []Change{
		{Knob: KnobGovernor, Target: filepath.Join(k.Root, "etc"), New: "schedutil"},
		{Knob: KnobUSB, Target: filepath.Join(k.Root, "sys/bus/usb/devices/1-4/power/control"), New: "auto"}, // boot flash
		{Knob: KnobPCI, Target: filepath.Join(k.Root, "sys/bus/pci/devices/0000:00:12.0/power/control"), New: "auto"},
		{Knob: KnobStandby, Target: "sdb", New: "120"},
		{Knob: KnobStandby, Target: "../sda", New: "120"},
		{Knob: KnobEEE, Target: "eth1", New: "on"},
		{Knob: KnobWOL, Target: "eth0", New: "gX"},
		{Knob: KnobFan, New: "5"},
		{Knob: KnobLEDs, Target: filepath.Join(k.Root, "sys/class/leds/synology:amber:disk1"), New: "0"},
		{Knob: "nonsense", New: "1"},
		{Knob: KnobGovernor, Target: filepath.Join(k.Root, "sys/devices/system/cpu/cpu0/cpufreq"), New: "bad value"},
	}
	for _, c := range bad {
		if err := k.Write(ctx, c); err == nil {
			t.Errorf("must be refused: %+v", c)
		}
	}
	if get(t, k.Root, "sys/bus/usb/devices/1-4/power/control") != "on" {
		t.Fatal("the boot flash was touched")
	}
}

func TestMaxFreqFor(t *testing.T) {
	for _, c := range []struct{ hi, lo, pct, want int }{
		{2500000, 800000, 100, 2500000}, {2500000, 800000, 60, 1500000}, {2500000, 800000, 10, 800000},
		{2500000, 800000, 75, 1900000}, {0, 0, 50, 0},
	} {
		if got := MaxFreqFor(c.hi, c.lo, c.pct); got != c.want {
			t.Errorf("%+v got %d", c, got)
		}
	}
}

func TestWOLState(t *testing.T) {
	k, _ := fakeNAS(t)
	w := k.WOL(context.Background())
	if w.Interface != "eth0" || w.Magic || w.Supported != "pumbg" || w.Current != "d" || w.MAC != "00:11:32:aa:bb:cc" {
		t.Fatalf("%+v", w)
	}
}

func TestFanWithoutServiceFolder(t *testing.T) {
	k, _ := fakeNAS(t)
	k.FanDir = filepath.Join(k.Root, "run/ds218plus") // does not exist: no such fan control
	if c := caps(k)[KnobFan]; c.Supported || c.Reason != "fan_device_controlled" {
		t.Fatalf("%+v", c)
	}
	os.MkdirAll(k.FanDir, 0o755)
	if c := caps(k)[KnobFan]; !c.Supported {
		t.Fatalf("with the folder the fan is available: %+v", c)
	}
}

func TestTopConsumersNoEmptyOther(t *testing.T) {
	cs := []Consumer{{ID: "a", Kind: "docker", Watts: 3}, {ID: "b", Kind: "docker", Watts: 0}, {ID: "c", Kind: "docker", Watts: 0}}
	for _, c := range TopConsumers(cs, 1) {
		if c.ID == "other" {
			t.Fatalf("an empty rest must not be listed: %+v", c)
		}
	}
}
