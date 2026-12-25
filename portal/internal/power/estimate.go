package power

import (
	"math"
	"sort"

	"nasportal/internal/config"
)

// Params are the figures of the power model after defaults were filled in. Defaults are
// datasheet or rule-of-thumb values, NOT measurements; a plug meter reading overrides
// them through the calibration.
type Params struct {
	Base, CPUIdle, CPUMax  float64
	HDDActive, HDDStandby  float64
	SSDActive, SSDStandby  float64
	FanMax, PSUEff, Offset float64
	Class                  string // "x86" (RAPL class) or "arm"
	OffsetStored           bool
}

// ParamsFor merges the configuration with the defaults of the device class.
// storedOffset is the value of the last calibration (0 = none).
func ParamsFor(m config.PowerModel, hasRAPL bool, storedOffset float64) Params {
	p := Params{Class: "arm", Base: 3.0, CPUIdle: 0.8, CPUMax: 2.4, PSUEff: 0.8}
	if hasRAPL {
		p = Params{Class: "x86", Base: 3.5, CPUIdle: 1.8, CPUMax: 10, PSUEff: 0.85}
	}
	p.HDDActive, p.HDDStandby, p.SSDActive, p.SSDStandby, p.FanMax = 4.2, 0.4, 0.6, 0.1, 1.5
	pick := func(dst *float64, v float64) {
		if v > 0 {
			*dst = v
		}
	}
	pick(&p.Base, m.BaseWatts)
	pick(&p.CPUIdle, m.CPUIdleWatts)
	pick(&p.CPUMax, m.CPUMaxWatts)
	pick(&p.HDDActive, m.HDDActiveWatts)
	pick(&p.HDDStandby, m.HDDStandbyWatts)
	pick(&p.SSDActive, m.SSDActiveWatts)
	pick(&p.SSDStandby, m.SSDStandbyWatts)
	pick(&p.FanMax, m.FanMaxWatts)
	pick(&p.PSUEff, m.PSUEfficiency)
	p.Offset = m.WallOffsetWatts
	if p.Offset == 0 && storedOffset != 0 {
		p.Offset, p.OffsetStored = storedOffset, true
	}
	return p
}

// DiskWatts is the modelled power of one disk in its state.
func (p Params) DiskWatts(rotational bool, state string) float64 {
	standby := state == "standby" || state == "sleep"
	switch {
	case rotational && standby:
		return p.HDDStandby
	case rotational:
		return p.HDDActive
	case standby:
		return p.SSDStandby
	}
	return p.SSDActive
}

// EstimateInput is everything BuildEstimate needs.
type EstimateInput struct {
	P          Params
	Rapl       RAPLReading
	HasRAPL    bool
	CPUBusyPct float64
	Disks      []DiskState
	FanPercent int // -1 = unknown
}

// round1 keeps two decimals (watts).
func round2(v float64) float64 { return math.Round(v*100) / 100 }

// BuildEstimate returns the whole-device estimate, the SoC power that is
// split over the consumers and the idle floor inside it.
func BuildEstimate(in EstimateInput) (e Estimate, soc, idleFloor float64) {
	p := in.P
	e.Basis = "model"
	var parts []Part
	var dc float64
	add := func(id string, w float64, src string) {
		parts = append(parts, Part{ID: id, Watts: round2(w), Source: src})
		dc += w
	}
	if in.HasRAPL && in.Rapl.Valid {
		e.Basis = "rapl+model"
		add("soc", in.Rapl.Package, "measured")
		add("dram", in.Rapl.DRAM, "measured")
		soc = in.Rapl.Package + in.Rapl.DRAM
	} else {
		util := math.Min(math.Max(in.CPUBusyPct, 0), 100) / 100
		soc = p.CPUIdle + (p.CPUMax-p.CPUIdle)*util
		add("soc", soc, "model")
	}
	idleFloor = math.Min(p.CPUIdle, soc)
	add("board", p.Base, "config")
	for _, d := range in.Disks {
		if d.State == "skipped" {
			continue
		}
		add("disk:"+d.Name, d.Watts, "model")
	}
	if in.FanPercent >= 0 {
		f := float64(in.FanPercent) / 100
		add("fan", p.FanMax*f*f*f, "model")
	}
	e.DCWatts = round2(dc)
	eff := p.PSUEff
	if eff <= 0 || eff > 1 {
		eff = 0.85
	}
	wall := dc / eff
	parts = append(parts, Part{ID: "psu_loss", Watts: round2(wall - dc), Source: "model"})
	if p.Offset != 0 {
		parts = append(parts, Part{ID: "offset", Watts: round2(p.Offset), Source: "config"})
		wall += p.Offset
		e.Calibrated, e.OffsetWatts = true, p.Offset
	}
	if wall < 0 {
		wall = 0
	}
	e.TotalWatts = round2(wall)
	e.Parts = parts
	switch {
	case e.Calibrated:
		e.Accuracy = "calibrated"
	case e.Basis == "rapl+model":
		e.Accuracy = "rapl_model"
	default:
		e.Accuracy = "model"
	}
	return e, soc, idleFloor
}

// BuildCost extrapolates the current power and adds the recorded energy of today.
func BuildCost(watts, price float64, currency string, co2 int, todayKWh, todayHours float64) Cost {
	kwhDay := watts * 24 / 1000
	c := Cost{Currency: currency, PriceKWh: price, KWhDay: round2(kwhDay), KWhYear: round2(kwhDay * 365),
		PerHour: round4(watts / 1000 * price), PerDay: round2(kwhDay * price), PerMonth: round2(kwhDay * 365 / 12 * price),
		PerYear: round2(kwhDay * 365 * price), Basis: "current_extrapolated",
		TodayKWh: round4(todayKWh), TodayCost: round2(todayKWh * price), TodayHours: round2(todayHours)}
	if co2 > 0 {
		c.CO2Grams = co2
		c.CO2KgYear = round2(kwhDay * 365 * float64(co2) / 1000)
	}
	return c
}

func round4(v float64) float64 { return math.Round(v*10000) / 10000 }

// Calibration returns the offset that makes the model equal a reading of a
// plug meter. estNoOffset is the modelled wall power without any offset.
func Calibration(meterWatts, estNoOffset float64) (float64, error) {
	if meterWatts < 1 || meterWatts > 500 {
		return 0, errCalibrate
	}
	off := meterWatts - estNoOffset
	if off < -200 || off > 200 {
		return 0, errCalibrate
	}
	return round2(off), nil
}

// TopConsumers keeps the n biggest, folds the rest into "other".
func TopConsumers(cs []Consumer, n int) []Consumer {
	if len(cs) <= n {
		return cs
	}
	var named, idle []Consumer
	for _, c := range cs {
		if c.Kind == "idle" {
			idle = append(idle, c)
		} else {
			named = append(named, c)
		}
	}
	sort.SliceStable(named, func(i, j int) bool { return named[i].Watts > named[j].Watts })
	if len(named) > n {
		o := Consumer{ID: "other", Kind: "other", Name: "other"}
		for _, c := range named[n:] {
			o.Watts += c.Watts
			o.Share += c.Share
			o.CPUPercent += c.CPUPercent
		}
		named = named[:n:n]
		if o.Watts >= 0.005 || o.CPUPercent >= 0.05 {
			named = append(named, o)
		}
	}
	return append(named, idle...)
}
