package mock

import (
	"context"
	"math"
	"time"
)

// Simulated history: a daily rhythm (night backups, evening streaming) plus
// slowly growing file systems, so the charts look plausible in mock mode.

const (
	mockRootUsed = 98 * give / 10
	mockDataUsed = 1_331_000_000_000
	mockDataPath = "/srv/dev-disk-by-uuid-7d1e4f2a-data"
)

func (s *Source) HistoryExtra(_ context.Context, withFS bool) map[string]float64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	rd := 50e3 + s.rnd.Float64()*400e3
	wr := 80e3 + s.rnd.Float64()*600e3
	if s.rnd.Float64() < 0.05 {
		rd = 40e6 + s.rnd.Float64()*120e6
	}
	out := map[string]float64{"disk.sda.read": math.Round(rd), "disk.sda.write": math.Round(wr)}
	if withFS {
		out["fs./"] = mockRootUsed
		out["fs."+mockDataPath] = mockDataUsed
	}
	return out
}

// HistorySeed generates the values of one point in the past.
func (s *Source) HistorySeed(t time.Time) map[string]float64 {
	h := float64(t.Hour()) + float64(t.Minute())/60
	day := float64(t.Unix()) / 86400
	// pseudo-random but deterministic jitter
	j := func(k float64) float64 { return math.Sin(float64(t.Unix())/97.0*k+k) * 0.5 }
	cpu := 5 + 2*j(1.3)
	rx, tx := 60e3+40e3*j(2.1), 30e3+20e3*j(3.7)
	rd, wr := 120e3+80e3*j(1.9), 200e3+100e3*j(2.3)
	switch {
	case h >= 2 && h < 3: // nightly backup and snapshots
		cpu += 25
		rd += 60e6
		tx += 30e6
	case h >= 19 && h < 23: // evening streaming
		cpu += 8
		tx += 6e6 + 3e6*j(4.1)
		rd += 7e6
	}
	if int(t.Unix()/60)%173 == 0 { // occasional bursts (OCR, thumbnails)
		cpu += 50
	}
	cpu = clamp(cpu, 1, 99)
	cpuT := 38.5 + cpu/12 + j(0.7)
	fan := 20.0
	if cpuT > 44 {
		fan = 25
	}
	ago := float64(time.Since(t)) / float64(24*time.Hour) // days in the past
	return map[string]float64{
		"cpu": cpu, "mem": 3.4*give + 0.3*give*math.Sin(day*2*math.Pi/3) + 0.05*give*j(5.3),
		"load": cpu / 50, "net.eth0.rx": rx, "net.eth0.tx": tx,
		"disk.sda.read": rd, "disk.sda.write": wr,
		"temp.cpu": cpuT, "temp.sda": 33 + cpu/40 + 0.3*j(0.9), "fan": fan,
		"fs./": mockRootUsed - ago*20e6, "fs." + mockDataPath: mockDataUsed - ago*1.8e9,
	}
}
