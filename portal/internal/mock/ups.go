package mock

import (
	"context"
	"math"
	"time"

	"nasportal/internal/model"
	"nasportal/internal/ups"
)

// UPS returns plausible demo data: mostly on line, and for one minute in
// every hour a short power cut (on battery, discharging).
func (s *Source) UPS(context.Context) model.UPS {
	now := time.Now()
	cut := now.Minute() == 37
	charge, runtime, load, volt := 100.0, 2280, 23.0+float64(now.Second()%7)/2, 229.0+float64(now.Second()%5)/5
	raw, status := "OL CHRG", "OL"
	if cut {
		charge = math.Round(100 - float64(now.Second())/6)
		runtime = 2280 - now.Second()*10
		raw, status, volt = "OB DISCHRG", "OB", 0
	}
	st := model.UPSState{Status: status, StatusRaw: raw, Charge: &charge, Runtime: &runtime,
		Load: &load, Voltage: &volt, Model: "APC Back-UPS BX1600MI"}
	cfg := s.cfg.UPS
	cfg.Enabled = true
	return ups.Evaluate(cfg, st, now)
}
