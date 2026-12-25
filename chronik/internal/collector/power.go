package collector

import (
	"encoding/json"
	"os"
	"regexp"
	"sort"
	"time"

	"ananas-chronik/internal/store"
)

// Power records the power measurement of the portal (nasportal, energy control
// centre). The portal writes /run/ananas/power.json every 30 s; this collector
// only reads it, nothing is measured here. Series:
//
//	power.watts                 whole device (estimate; measured RAPL part + model), W
//	power.soc_watts             processor and memory (RAPL, or modelled), W
//	power.cost_day              cost per day at the current power, in the configured currency
//	power.app.<name>.watts      estimated share of one container, VM (vm-<name>) or
//	                            service (svc-<name>); the SoC power split by CPU time, W
//	power.disk.<dev>.state      0 active, 1 standby, 2 sleep (unknown states are not written)
//
// A file older than five minutes (portal stopped) is ignored: no value is better than a stale one.
type Power struct {
	File     string
	MaxCount int // consumers per sample (0 = 40)
}

type powerFile struct {
	Version   int     `json:"version"`
	Updated   int64   `json:"updated"`
	Watts     float64 `json:"watts"`
	SoCWatts  float64 `json:"soc_watts"`
	CostDay   float64 `json:"cost_per_day"`
	Currency  string  `json:"currency"`
	Consumers []struct {
		Kind  string  `json:"kind"`
		Name  string  `json:"name"`
		Watts float64 `json:"watts"`
	} `json:"consumers"`
	Disks []struct {
		Name string `json:"name"`
		Code int    `json:"state_code"`
	} `json:"disks"`
}

var powerNameRe = regexp.MustCompile(`[^A-Za-z0-9._@:+-]`)

// PowerStale: how old the file may be.
const PowerStale = 5 * time.Minute

// Measure returns the points of the file at time now.
func (p *Power) Measure(now time.Time) []store.Point {
	b, err := os.ReadFile(p.File)
	if err != nil {
		return nil
	}
	var f powerFile
	if json.Unmarshal(b, &f) != nil || f.Version != 1 || f.Updated == 0 {
		return nil
	}
	if age := now.Sub(time.Unix(f.Updated, 0)); age > PowerStale || age < -time.Minute {
		return nil
	}
	var out []store.Point
	add := func(series, unit string, v float64) {
		out = append(out, store.Point{Series: series, Unit: unit, T: now.Unix(), Value: round(v)})
	}
	add("power.watts", "W", f.Watts)
	add("power.soc_watts", "W", f.SoCWatts)
	cur := f.Currency
	if cur == "" {
		cur = "EUR"
	}
	add("power.cost_day", cur, f.CostDay)
	max := p.MaxCount
	if max <= 0 {
		max = 40
	}
	n := 0
	for _, c := range f.Consumers {
		if n >= max {
			break
		}
		name := powerNameRe.ReplaceAllString(c.Name, "_")
		if name == "" || len(name) > 80 {
			continue
		}
		switch c.Kind {
		case "vm":
			name = "vm-" + name
		case "service":
			name = "svc-" + name
		case "docker", "system", "idle":
		default:
			name = c.Kind + "-" + name
		}
		add("power.app."+name+".watts", "W", c.Watts)
		n++
	}
	sort.SliceStable(f.Disks, func(i, j int) bool { return f.Disks[i].Name < f.Disks[j].Name })
	for _, d := range f.Disks {
		if d.Code < 0 || !disksRe.MatchString(d.Name) {
			continue
		}
		add("power.disk."+d.Name+".state", "state", float64(d.Code))
	}
	return out
}
