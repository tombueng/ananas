package source

import (
	"context"
	"log"
	"time"

	"nasportal/internal/power"
	"nasportal/internal/priv"
)

var _ priv.PowerBackend = (*Live)(nil)

// runPowerStatus samples the energy picture every [power] interval_seconds and
// writes the status file for Pulse and ananas-chronik. Read-only, but keeps the
// helper's energy counters running so "today" and the baseline add up.
func (l *Live) runPowerStatus(ctx context.Context) {
	iv := time.Duration(l.cfg.Power.Interval) * time.Second
	if iv <= 0 {
		iv = 30 * time.Second
	}
	failed := false
	for {
		cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		st, err := l.priv.PowerStatus(cctx)
		cancel()
		if err == nil && l.cfg.Power.StatusFile != "" {
			err = power.WriteFile(l.cfg.Power.StatusFile, st)
		}
		if err != nil && !failed {
			failed = true
			log.Printf("power: %v", err)
		} else if err == nil {
			failed = false
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(iv):
		}
	}
}
