package power

import (
	"math"
	"testing"

	"nasportal/internal/config"
)

func TestEstimateRAPL(t *testing.T) {
	p := ParamsFor(config.PowerModel{}, true, 0)
	disks := []DiskState{{Name: "sda", Rotational: false, State: "active", Watts: p.DiskWatts(false, "active")},
		{Name: "sdb", State: "skipped"}}
	e, soc, floor := BuildEstimate(EstimateInput{P: p, HasRAPL: true, Rapl: RAPLReading{Valid: true, Package: 3.85, DRAM: 0.99},
		Disks: disks, FanPercent: 40})
	if e.Basis != "rapl+model" || e.Accuracy != "rapl_model" || e.Calibrated {
		t.Fatalf("%+v", e)
	}
	if math.Abs(soc-4.84) > 1e-9 || floor != 1.8 {
		t.Fatalf("soc %v floor %v", soc, floor)
	}
	// dc = 3.85+0.99+3.5+0.6+1.5*0.064
	dc := 3.85 + 0.99 + 3.5 + 0.6 + 1.5*0.4*0.4*0.4
	if math.Abs(e.DCWatts-dc) > 0.01 || math.Abs(e.TotalWatts-dc/0.85) > 0.02 {
		t.Fatalf("dc %v total %v want %v", e.DCWatts, e.TotalWatts, dc/0.85)
	}
	for _, pt := range e.Parts {
		if pt.ID == "disk:sdb" {
			t.Fatal("skipped disks (USB flash) are not counted")
		}
	}
}

func TestEstimateModelOnlyARM(t *testing.T) {
	p := ParamsFor(config.PowerModel{}, false, 0)
	disks := []DiskState{{Name: "sda", Rotational: true, State: "standby", Watts: p.DiskWatts(true, "standby")},
		{Name: "sdb", Rotational: true, State: "active", Watts: p.DiskWatts(true, "active")}}
	e, soc, _ := BuildEstimate(EstimateInput{P: p, CPUBusyPct: 50, Disks: disks, FanPercent: -1})
	if e.Basis != "model" || e.Accuracy != "model" {
		t.Fatalf("%+v", e)
	}
	if math.Abs(soc-1.6) > 1e-9 { // 0.8 + (2.4-0.8)*0.5
		t.Fatal(soc)
	}
	dc := 1.6 + 3.0 + 0.4 + 4.2
	if math.Abs(e.TotalWatts-dc/0.8) > 0.02 {
		t.Fatalf("%v", e.TotalWatts)
	}
}

func TestOffsetAndCalibration(t *testing.T) {
	m := config.PowerModel{}
	p := ParamsFor(m, true, 0)
	e, _, _ := BuildEstimate(EstimateInput{P: p, HasRAPL: true, Rapl: RAPLReading{Valid: true, Package: 2, DRAM: 0.5}, FanPercent: -1})
	off, err := Calibration(9.0, e.TotalWatts)
	if err != nil {
		t.Fatal(err)
	}
	p2 := ParamsFor(m, true, off)
	if !p2.OffsetStored {
		t.Fatal("stored offset must be marked")
	}
	e2, _, _ := BuildEstimate(EstimateInput{P: p2, HasRAPL: true, Rapl: RAPLReading{Valid: true, Package: 2, DRAM: 0.5}, FanPercent: -1})
	if math.Abs(e2.TotalWatts-9.0) > 0.02 || !e2.Calibrated || e2.Accuracy != "calibrated" {
		t.Fatalf("%+v", e2)
	}
	// a configured offset wins over the stored one
	if p3 := ParamsFor(config.PowerModel{WallOffsetWatts: 1.5}, true, off); p3.Offset != 1.5 || p3.OffsetStored {
		t.Fatalf("%+v", p3)
	}
	if _, err := Calibration(0.2, 5); err == nil {
		t.Fatal("nonsense reading")
	}
	if _, err := Calibration(300, 5); err == nil {
		t.Fatal("offset beyond 200 W")
	}
}

func TestCost(t *testing.T) {
	c := BuildCost(10, 0.35, "EUR", 380, 0.05, 5)
	// 10 W = 0.24 kWh/day = 87.6 kWh/year = 30.66 EUR
	if c.KWhDay != 0.24 || c.PerYear != 30.66 || c.KWhYear != 87.6 || c.CO2KgYear != 33.29 || c.TodayCost != 0.02 {
		t.Fatalf("%+v", c)
	}
	if c := BuildCost(10, 0.35, "EUR", 0, 0, 0); c.CO2KgYear != 0 || c.CO2Grams != 0 {
		t.Fatal("CO2 off")
	}
}

func TestTopConsumers(t *testing.T) {
	cs := []Consumer{{ID: "a", Kind: "docker", Watts: 3}, {ID: "idle", Kind: "idle", Watts: 1}, {ID: "b", Kind: "docker", Watts: 2},
		{ID: "c", Kind: "docker", Watts: 1}, {ID: "d", Kind: "docker", Watts: 0.5}}
	top := TopConsumers(cs, 2)
	if len(top) != 4 || top[0].ID != "a" || top[2].ID != "other" || top[2].Watts != 1.5 || top[3].Kind != "idle" {
		t.Fatalf("%+v", top)
	}
}
