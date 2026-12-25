// Package services reads unit states with `systemctl show` (no root needed).
package services

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"nasportal/internal/model"
)

var props = "Id,Description,LoadState,ActiveState,SubState,UnitFileState,MainPID,MemoryCurrent,ActiveEnterTimestampMonotonic"

// Show queries all units in one systemctl call.
func Show(ctx context.Context, units []string) ([]model.Service, error) {
	if len(units) == 0 {
		return []model.Service{}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	args := append([]string{"show", "--no-pager", "-p", props, "--"}, units...)
	cmd := exec.CommandContext(ctx, "systemctl", args...)
	cmd.Env = []string{"LC_ALL=C", "PATH=/usr/bin:/bin"}
	out, err := cmd.Output()
	if err != nil && len(out) == 0 {
		return nil, model.Errorf(model.KindUnavailable, "systemctl: %v", err)
	}
	return Parse(string(out), uptime()), nil
}

// Parse splits systemctl show output into units (blocks separated by blank lines).
// uptimeSec converts monotonic timestamps to wall clock.
func Parse(out string, uptimeSec float64) []model.Service {
	var res []model.Service
	for _, block := range strings.Split(strings.TrimSpace(out), "\n\n") {
		var s model.Service
		for _, line := range strings.Split(block, "\n") {
			k, v, ok := strings.Cut(line, "=")
			if !ok {
				continue
			}
			switch k {
			case "Id":
				s.Unit = v
			case "Description":
				s.Description = v
			case "LoadState":
				s.Load = v
			case "ActiveState":
				s.Active = v
			case "SubState":
				s.Sub = v
			case "UnitFileState":
				s.Enabled = v
			case "MainPID":
				s.MainPID, _ = strconv.Atoi(v)
			case "MemoryCurrent":
				if n, err := strconv.ParseUint(v, 10, 64); err == nil && n < 1<<60 {
					s.Memory = n
				}
			case "ActiveEnterTimestampMonotonic":
				if us, err := strconv.ParseInt(v, 10, 64); err == nil && us > 0 && uptimeSec > 0 {
					s.Since = time.Now().Add(-time.Duration((uptimeSec - float64(us)/1e6) * float64(time.Second))).Unix()
				}
			}
		}
		if s.Unit != "" {
			res = append(res, s)
		}
	}
	return res
}

func uptime() float64 {
	b, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0
	}
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return 0
	}
	v, _ := strconv.ParseFloat(f[0], 64)
	return v
}

// ShowTimer reads the state and the last/next run of a timer unit.
func ShowTimer(ctx context.Context, unit string) model.TimerInfo {
	ti := model.TimerInfo{Unit: unit}
	if unit == "" {
		return ti
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "systemctl", "show", "--no-pager", "--timestamp=unix",
		"-p", "LoadState,ActiveState,LastTriggerUSec,NextElapseUSecRealtime", "--", unit)
	cmd.Env = []string{"LC_ALL=C", "PATH=/usr/bin:/bin"}
	out, err := cmd.Output()
	if err != nil {
		return ti
	}
	return ParseTimer(unit, string(out))
}

// ParseTimer interprets `systemctl show --timestamp=unix` output of a timer.
func ParseTimer(unit, out string) model.TimerInfo {
	ti := model.TimerInfo{Unit: unit}
	for _, line := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		switch k {
		case "LoadState":
			ti.Found = v == "loaded"
		case "ActiveState":
			ti.Active = v
		case "LastTriggerUSec":
			ti.Last = unixStamp(v)
		case "NextElapseUSecRealtime":
			ti.Next = unixStamp(v)
		}
	}
	return ti
}

func unixStamp(v string) int64 {
	if n, ok := strings.CutPrefix(strings.TrimSpace(v), "@"); ok {
		s, _ := strconv.ParseInt(n, 10, 64)
		return s
	}
	// fallback for systemd without --timestamp=unix: "Sat 2026-11-28 04:00:00 CET"
	if t, err := time.Parse("Mon 2006-01-02 15:04:05 MST", strings.TrimSpace(v)); err == nil {
		return t.Unix()
	}
	return 0
}
