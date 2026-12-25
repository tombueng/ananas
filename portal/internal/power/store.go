package power

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// State files, one writer each, so the root helper and the commands started
// outside its sandbox never overwrite each other:
//
//	power-profile.json  written by apply/revert/confirm/restore (root command)
//	power-sleep.json    written by the sleep command
//	power-calib.json    written by the helper (calibration)
//	power-usage.json    written by the helper (energy per hour, disk history)
const (
	fileProfile = "power-profile.json"
	fileSleep   = "power-sleep.json"
	fileCalib   = "power-calib.json"
	fileUsage   = "power-usage.json"
)

type profileFile struct {
	Active       string   `json:"active,omitempty"`
	Prev         string   `json:"prev,omitempty"`
	AppliedAt    int64    `json:"applied_at,omitempty"`
	PendingUntil int64    `json:"pending_until,omitempty"`
	Applied      []Change `json:"applied,omitempty"`
	// Baseline: the value of every setting before this feature first changed it.
	Baseline map[string]Change `json:"baseline,omitempty"`
}

type calibFile struct {
	Offset float64 `json:"offset"`
	At     int64   `json:"at"`
	Meter  float64 `json:"meter"`
}

type hourBucket struct {
	Wh   float64 `json:"wh"`
	Secs float64 `json:"secs"`
}

type diskHist struct {
	FirstSeen   int64  `json:"first_seen"`
	LastState   string `json:"last_state"`
	Since       int64  `json:"since"`
	LastStandby int64  `json:"last_standby"`
	// StandbyHours: seconds in standby per hour (epoch/3600)
	StandbyHours map[int64]float64 `json:"standby_hours,omitempty"`
}

type usageFile struct {
	Hours map[int64]hourBucket `json:"hours"`
	Disks map[string]*diskHist `json:"disks"`
}

func loadJSON(path string, v any) {
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, v)
	}
}

func saveJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".power-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func hourOf(t time.Time) int64 { return t.Unix() / 3600 }

// prune keeps eight days of hours and of standby seconds.
func (u *usageFile) prune(now time.Time) {
	cut := hourOf(now) - 8*24
	for h := range u.Hours {
		if h < cut {
			delete(u.Hours, h)
		}
	}
	for _, d := range u.Disks {
		for h := range d.StandbyHours {
			if h < cut {
				delete(d.StandbyHours, h)
			}
		}
	}
}

// addEnergy books watts for secs seconds into the hour bucket.
func (u *usageFile) addEnergy(now time.Time, watts, secs float64) {
	if u.Hours == nil {
		u.Hours = map[int64]hourBucket{}
	}
	b := u.Hours[hourOf(now)]
	b.Wh += watts * secs / 3600
	b.Secs += secs
	u.Hours[hourOf(now)] = b
}

// today returns kWh and recorded hours since local midnight.
func (u *usageFile) today(now time.Time) (kwh, hours float64) {
	mid := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).Unix()
	for h, b := range u.Hours {
		// an hour bucket belongs to today when its start is at or after midnight (zones with a non-full-hour offset are rounded)
		if h*3600 >= mid-1800 {
			kwh += b.Wh / 1000
			hours += b.Secs / 3600
		}
	}
	return kwh, hours
}

// baseline is the 20th percentile of the hourly average power over the
// recorded hours (needs a day of data); ok=false if there is not enough.
func (u *usageFile) baseline() (float64, bool) {
	var avgs []float64
	for _, b := range u.Hours {
		if b.Secs >= 1800 {
			avgs = append(avgs, b.Wh/b.Secs*3600)
		}
	}
	if len(avgs) < 24 {
		return 0, false
	}
	sort.Float64s(avgs)
	return avgs[len(avgs)/5], true
}

// hourAvg returns the average power of the hour bucket h (needs 10 minutes).
func (u *usageFile) hourAvg(h int64) (float64, bool) {
	b, ok := u.Hours[h]
	if !ok || b.Secs < 600 {
		return 0, false
	}
	return b.Wh / b.Secs * 3600, true
}

// note books the state of a disk seen at now.
func (u *usageFile) note(name, state string, now time.Time, dt float64) {
	if u.Disks == nil {
		u.Disks = map[string]*diskHist{}
	}
	d := u.Disks[name]
	if d == nil {
		d = &diskHist{FirstSeen: now.Unix()}
		u.Disks[name] = d
	}
	if d.LastState != state {
		d.LastState, d.Since = state, now.Unix()
	}
	if state == "standby" || state == "sleep" {
		d.LastStandby = now.Unix()
		if d.StandbyHours == nil {
			d.StandbyHours = map[int64]float64{}
		}
		d.StandbyHours[hourOf(now)] += dt
	}
}

func (d *diskHist) standby24h(now time.Time) int64 {
	var s float64
	for h, v := range d.StandbyHours {
		if h > hourOf(now)-24 {
			s += v
		}
	}
	return int64(s)
}

func statFile(p string) (os.FileInfo, error) { return os.Stat(p) }
