package config

import (
	"strings"
	"testing"
)

func TestPowerDefaults(t *testing.T) {
	c := Defaults()
	p := c.Power
	if p.Enabled || p.Sleep.Enabled {
		t.Fatal("power control and sleeping must be off by default")
	}
	if p.PriceKWh != 0.35 || p.Currency != "EUR" || p.Interval != 30 || p.StatusFile != "/run/ananas/power.json" || p.TrialMinutes != 5 {
		t.Fatalf("%+v", p)
	}
	if !p.Sleep.BlockOnSMB || !p.Sleep.BlockOnVMs || !p.Sleep.BlockOnLogins || !p.Sleep.BlockOnUPS || !p.Sleep.BlockOnNetwork {
		t.Fatalf("all checks on by default: %+v", p.Sleep)
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestPowerParse(t *testing.T) {
	c, err := Parse([]byte(`
[power]
enabled = true
price_per_kwh = 0.29
default_profile = "night"
[power.model]
base_watts = 5.5
[power.sleep]
enabled = true
mode = "poweroff"
post_wake_units = ["wg-quick@wg-nas2.service"]
ignore_vms = ["test"]
[[power.peers]]
name = "nas2"
mac = "00:11:32:aa:bb:cc"
broadcast = "192.168.1.255"
host = "192.168.1.24"
[power.profiles.night]
label = "Night"
governor = "schedutil"
max_freq_percent = 50
no_turbo = true
standby_minutes = 5
fan = 0
`))
	if err != nil {
		t.Fatal(err)
	}
	p := c.Power
	if !p.Enabled || p.PriceKWh != 0.29 || p.Model.BaseWatts != 5.5 || p.Sleep.Mode != "poweroff" || len(p.Peers) != 1 {
		t.Fatalf("%+v", p)
	}
	n := p.Profiles["night"]
	if n.MaxFreqPercent != 50 || n.NoTurbo == nil || !*n.NoTurbo || n.StandbyMinutes == nil || *n.StandbyMinutes != 5 || n.Fan == nil || *n.Fan != 0 {
		t.Fatalf("%+v", n)
	}
	// untouched defaults survive a partial section
	if p.Interval != 30 || !p.Sleep.BlockOnSMB || p.Sleep.DeferMinutes != 60 {
		t.Fatalf("defaults lost: %+v", p)
	}
}

func TestPowerValidation(t *testing.T) {
	bad := map[string]string{
		"price":      "[power]\nprice_per_kwh = -1\n",
		"interval":   "[power]\ninterval_seconds = 2\n",
		"currency":   "[power]\ncurrency = \"E U R\"\n",
		"mode":       "[power.sleep]\nmode = \"hibernate\"\n",
		"proc":       "[power.sleep]\nbusy_processes = [\"a;rm -rf\"]\n",
		"unit":       "[power.sleep]\npost_wake_units = [\"x;reboot\"]\n",
		"unit2":      "[power.sleep]\npost_wake_units = [\"wg-quick@wg0\"]\n",
		"dir":        "[power.sleep]\nkeep_awake_dir = \"/run/../etc\"\n",
		"rtc":        "[power.sleep]\nrtc = \"../rtc0\"\n",
		"mac":        "[[power.peers]]\nname = \"a\"\nmac = \"nope\"\n",
		"peerbc":     "[[power.peers]]\nname = \"a\"\nmac = \"00:11:32:aa:bb:cc\"\nbroadcast = \"x\"\n",
		"peertwice":  "[[power.peers]]\nname = \"a\"\nmac = \"00:11:32:aa:bb:cc\"\n[[power.peers]]\nname = \"a\"\nmac = \"00:11:32:aa:bb:cd\"\n",
		"profname":   "[power.profiles.\"Bad Name\"]\ngovernor = \"schedutil\"\n",
		"freq":       "[power.profiles.x]\nmax_freq_percent = 5\n",
		"standby":    "[power.profiles.x]\nstandby_minutes = 999\n",
		"lpm":        "[power.profiles.x]\nsata_lpm = \"rm\"\n",
		"wol":        "[power.profiles.x]\nwol = \"u\"\n",
		"fan":        "[power.profiles.x]\nfan = 10\n",
		"gov":        "[power.profiles.x]\ngovernor = \"a b\"\n",
		"efficiency": "[power.model]\npsu_efficiency = 1.5\n",
		"watts":      "[power.model]\nbase_watts = 9999\n",
		"unknownkey": "[power]\nenable = true\n",
	}
	for name, toml := range bad {
		if _, err := Parse([]byte(toml)); err == nil {
			t.Errorf("%s: must be refused", name)
		} else if testing.Verbose() {
			t.Logf("%s: %v", name, strings.SplitN(err.Error(), "\n", 2)[0])
		}
	}
}
