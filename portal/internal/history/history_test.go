package history

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nasportal/internal/model"
)

func TestRecordFlushLoadQuery(t *testing.T) {
	dir := t.TempDir()
	r := New(dir)
	base := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	// 40 minutes of samples every 2 s
	for i := 0; i < 40*30; i++ {
		ts := base.Add(time.Duration(i*2) * time.Second)
		r.Add(ts, map[string]float64{"cpu": float64(i % 30), "net.eth0.rx": 1000, "fs./volume1": 1.5e12})
	}
	r.Add(base.Add(40*time.Minute), map[string]float64{"cpu": 0}) // closes minute 39
	now := base.Add(40*time.Minute + 30*time.Second)
	h, err := r.Query("cpu,net", "1h", now)
	if err != nil {
		t.Fatal(err)
	}
	cpu := h.Series["cpu"]
	if len(cpu) != 60 || h.Resolution != 60 {
		t.Fatalf("points %d res %d", len(cpu), h.Resolution)
	}
	// the last 40 minutes have the average 14.5, the 20 before are empty
	got := 0
	for _, p := range cpu {
		if p[1] != nil {
			got++
			if *p[1] != 14.5 {
				t.Fatalf("average %v", *p[1])
			}
		}
	}
	if got != 40 || len(h.Series["net.eth0.rx"]) != 60 || h.Series["fs./volume1"] != nil {
		t.Fatalf("got %d, series %v", got, h.Series)
	}
	if h.Units["net"] != "B/s" {
		t.Errorf("units %v", h.Units)
	}
	// two quarters are complete
	h7, _ := r.Query("cpu", "7d", now)
	n := 0
	for _, p := range h7.Series["cpu"] {
		if p[1] != nil {
			n++
		}
	}
	if n != 1 || len(h7.Series["cpu"]) > MaxPoints {
		t.Fatalf("quarter points with data %d, total %d", n, len(h7.Series["cpu"]))
	}

	if err := r.Flush(now); err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.jsonl"))
	if len(files) != 2 {
		t.Fatalf("files %v", files)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "1m-20261128.jsonl"))
	if strings.Count(string(b), "\n") != 40 {
		t.Fatalf("1m lines: %d", strings.Count(string(b), "\n"))
	}
	r2 := New(dir)
	if err := r2.Load(now); err != nil {
		t.Fatal(err)
	}
	h2, _ := r2.Query("fs", "24h", now)
	// float32 storage: relative precision about 1e-7 is enough for display
	if pts := h2.Series["fs./volume1"]; len(pts) == 0 || pts[len(pts)-1][1] == nil || math.Abs(*pts[len(pts)-1][1]/1.5e12-1) > 1e-6 {
		t.Fatalf("after load: last point wrong (%d points)", len(pts))
	}
	// downsampling to at most 300 points
	h24, _ := r2.Query("cpu", "24h", now)
	if len(h24.Series["cpu"]) != 288 || h24.Resolution != 300 {
		t.Fatalf("24h: %d points, res %d", len(h24.Series["cpu"]), h24.Resolution)
	}
	if _, err := r.Query("cpu", "1y", now); model.KindOf(err) != model.KindInvalid {
		t.Fatal("bad range accepted")
	}
	if _, err := r.Query("rm -rf", "1h", now); model.KindOf(err) != model.KindInvalid {
		t.Fatal("bad metric accepted")
	}
}

func TestPrune(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"1m-20261120.jsonl", "1m-20261127.jsonl", "15m-20261020.jsonl", "15m-20261101.jsonl", "other.txt"} {
		os.WriteFile(filepath.Join(dir, n), nil, 0o644)
	}
	prune(dir, time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC))
	left, _ := filepath.Glob(filepath.Join(dir, "*"))
	var names []string
	for _, l := range left {
		names = append(names, filepath.Base(l))
	}
	if strings.Join(names, ",") != "15m-20261101.jsonl,1m-20261127.jsonl,other.txt" {
		t.Fatalf("left %v", names)
	}
}

func TestSeed(t *testing.T) {
	r := New("")
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	r.Seed(now, func(t time.Time) map[string]float64 { return map[string]float64{"cpu": 5, "temp.cpu": 40} })
	h, _ := r.Query("temp", "30d", now)
	pts := h.Series["temp.cpu"]
	if len(pts) != 288 || pts[10][1] == nil || *pts[10][1] != 40 {
		t.Fatalf("seed: %d", len(pts))
	}
}
