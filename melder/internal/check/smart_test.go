package check

import (
	"fmt"
	"strings"
	"testing"

	"nasmelder/internal/model"
	"nasmelder/internal/sys"
)

func smartCheck() *Smart { return &Smart{Cfg: defaults().Smart} }

func TestSmart870EVO(t *testing.T) {
	raw := readTestdata(t, "smartctl-870evo.json")
	r := smartCheck().Evaluate("sda", raw, 0)
	if r.Level != model.OK || r.Key != "smart.sda" {
		t.Fatalf("got %v %q: %s", r.Level, r.Key, r.Text)
	}
	for _, s := range []string{"Samsung SSD 870 EVO 4TB", "S758NX0W700351A", "33 °C", "Abnutzung 1 %", "23.985 Betriebsstunden"} {
		if !strings.Contains(r.Text, s) {
			t.Errorf("%q missing in %q", s, r.Text)
		}
	}
	if !strings.HasPrefix(r.Title, "SSD sda") {
		t.Errorf("title %q", r.Title)
	}
}

func TestSmartParse870EVO(t *testing.T) {
	var d SmartData
	if err := jsonUnmarshal(readTestdata(t, "smartctl-870evo.json"), &d); err != nil {
		t.Fatal(err)
	}
	if !d.IsSSD() || d.Wear() != 1 {
		t.Errorf("ssd=%v wear=%v", d.IsSSD(), d.Wear())
	}
	if n, ok := d.raw(241); !ok || n != 86021439876 {
		t.Errorf("Total_LBAs_Written = %d", n)
	}
	if n, ok := d.raw(187); !ok || n != 0 {
		t.Errorf("Uncorrectable_Error_Cnt = %d", n)
	}
}

func TestSmartHDDWithPendingSectors(t *testing.T) {
	r := smartCheck().Evaluate("sdc", readTestdata(t, "smartctl-wdred-pending.json"), 64)
	if r.Level != model.Warn {
		t.Fatalf("level %v: %s", r.Level, r.Title)
	}
	for _, s := range []string{"Festplatte sdc", "24 ersetzte Sektoren", "8 schwebende Sektoren", "2 unkorrigierbare Fehler"} {
		if !strings.Contains(r.Title, s) {
			t.Errorf("%q missing in title %q", s, r.Title)
		}
	}
	if strings.Contains(r.Text, "Abnutzung") {
		t.Error("HDD must not report wear")
	}
	// Above the critical threshold for pending sectors.
	c := smartCheck()
	c.Cfg.PendingCrit = 8
	if r := c.Evaluate("sdc", readTestdata(t, "smartctl-wdred-pending.json"), 64); r.Level != model.Critical {
		t.Errorf("pending ≥ crit: level %v", r.Level)
	}
}

func TestSmartStandbyKeepsState(t *testing.T) {
	r := smartCheck().Evaluate("sdc", readTestdata(t, "smartctl-standby.json"), 2)
	if !r.Keep || r.Level != model.OK {
		t.Fatalf("standby: keep=%v level=%v", r.Keep, r.Level)
	}
}

func TestSmartNVMeWorn(t *testing.T) {
	r := smartCheck().Evaluate("nvme0n1", readTestdata(t, "smartctl-nvme-worn.json"), 0)
	if r.Level != model.Warn || !strings.Contains(r.Title, "Abnutzung 83 %") || !strings.HasPrefix(r.Title, "SSD nvme0n1") {
		t.Fatalf("%v %q", r.Level, r.Title)
	}
}

func TestSmartFailedAndHot(t *testing.T) {
	raw := strings.Replace(string(readTestdata(t, "smartctl-870evo.json")), `"passed": true
  },
  "ata_smart_data"`, `"passed": false
  },
  "ata_smart_data"`, 1)
	raw = strings.Replace(raw, `"temperature": {
    "current": 33`, `"temperature": {
    "current": 58`, 1)
	r := smartCheck().Evaluate("sda", []byte(raw), 8)
	if r.Level != model.Critical {
		t.Fatalf("level %v: %s", r.Level, r.Title)
	}
	if !strings.Contains(r.Title, "SMART meldet Ausfall") || !strings.Contains(r.Title, "58 °C") {
		t.Errorf("title %q", r.Title)
	}
	if !strings.Contains(r.Action, "Heute") || !strings.Contains(r.Impact, "jederzeit ausfallen") {
		t.Errorf("action %q", r.Action)
	}
}

func TestSmartBrokenOutput(t *testing.T) {
	if r := smartCheck().Evaluate("sda", []byte("garbage"), 1); r.Level != model.Warn {
		t.Errorf("garbage: %v", r.Level)
	}
	nvmeUSB := `{"smartctl":{"messages":[{"string":"Read NVMe Identify Controller failed: scsi error unsupported field in scsi command","severity":"error"}],"exit_status":4}}`
	r := smartCheck().Evaluate("sdd", []byte(nvmeUSB), 4|2)
	if r.Level != model.Info || !strings.Contains(r.Text, "Identify Controller failed") {
		t.Errorf("usb-nvme: %v %s", r.Level, r.Text)
	}
	if msg, ok := UnknownUSBBridge(readTestdata(t, "smartctl-usb-bridge.json")); !ok || !strings.Contains(msg, "0xf400:0xf400") {
		t.Errorf("UnknownUSBBridge: %q %v", msg, ok)
	}
	if _, ok := UnknownUSBBridge([]byte(nvmeUSB)); ok {
		t.Error("other USB errors are not an unknown bridge")
	}
}

// The USB boot flash (sdb, unknown USB bridge) is skipped silently; only the
// debug log mentions it.
func TestSmartRunDiscoversDrives(t *testing.T) {
	f := fake(t)
	env := envOf(f)
	var debug []string
	env.Debug = func(format string, a ...any) { debug = append(debug, fmt.Sprintf(format, a...)) }
	rs := run(t, smartCheck(), env)
	want(t, rs, "smart.sda", model.OK)
	want(t, rs, "smart.sdc", model.Warn, "schwebende Sektoren")
	if _, ok := rs["smart.sdb"]; ok || len(rs) != 2 {
		t.Errorf("want sda and sdc only (no boot flash, dm, loop, md, zram), got %v", rs)
	}
	if len(debug) != 1 || !strings.Contains(debug[0], "/dev/sdb übersprungen") || !strings.Contains(debug[0], "Unknown USB bridge") {
		t.Errorf("debug: %q", debug)
	}
	// Configured explicitly, the device is reported (as info).
	c := smartCheck()
	c.Cfg.Devices = []string{"sdb"}
	want(t, run(t, c, envOf(fake(t))), "smart.sdb", model.Info, "Unknown USB bridge")
}

func TestSmartConfiguredDriveMissing(t *testing.T) {
	c := smartCheck()
	c.Cfg.Devices = []string{"sda", "sdd"}
	rs := run(t, c, envOf(fake(t)))
	want(t, rs, "smart.sdd", model.Critical, "fehlt")
	want(t, rs, "smart.sda", model.OK)
}

func TestSmartToolMissing(t *testing.T) {
	f := emptyFake()
	f.Dirs = map[string][]string{"/sys/block": {"sda/"}}
	f.Commands = []sys.FakeCommand{{Args: []string{"smartctl", "-j", "-a", "-n", "standby", "/dev/sda"}, Missing: true}}
	rs := run(t, smartCheck(), envOf(f))
	want(t, rs, "smart.sda", model.Warn, "smartmontools")
}
