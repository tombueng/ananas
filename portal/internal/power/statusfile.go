package power

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// File is the content of /run/ananas/power.json, read by nasmelder (Pulse)
// and by ananas-chronik (series power.*). Keep it small and stable.
type File struct {
	Version   int            `json:"version"`
	Updated   int64          `json:"updated"`
	Enabled   bool           `json:"enabled"`
	Device    string         `json:"device"`
	Source    string         `json:"source"`   // rapl or model
	Accuracy  string         `json:"accuracy"` // calibrated, rapl_model, model
	Watts     float64        `json:"watts"`    // whole device (estimate)
	SoCWatts  float64        `json:"soc_watts"`
	Consumers []FileConsumer `json:"consumers"`
	Disks     []FileDisk     `json:"disks"`
	CostDay   float64        `json:"cost_per_day"`
	Currency  string         `json:"currency"`
	Profile   string         `json:"profile,omitempty"`
	Drift     []string       `json:"drift,omitempty"`
	Pending   bool           `json:"pending"`
	Sleep     FileSleep      `json:"sleep"`
	Pulse     PulseSummary   `json:"pulse"`
}

// FileConsumer: name is the series name part (docker or vm name, "system").
type FileConsumer struct {
	Kind  string  `json:"kind"`
	Name  string  `json:"name"`
	Watts float64 `json:"watts"`
}

// FileDisk: state_code 0 active, 1 standby, 2 sleep, -1 unknown.
type FileDisk struct {
	Name  string `json:"name"`
	State string `json:"state"`
	Code  int    `json:"state_code"`
}

// FileSleep is the short form of the sleep state.
type FileSleep struct {
	Enabled    bool     `json:"enabled"`
	Blockers   []string `json:"blockers,omitempty"`
	LastResult string   `json:"last_result,omitempty"`
	LastTime   int64    `json:"last_time,omitempty"`
}

// ToFile condenses a status.
func ToFile(st Status) File {
	f := File{Version: StatusVersion, Updated: st.Time, Enabled: st.Enabled, Device: st.Device, Source: st.Measurement.Source,
		Accuracy: st.Estimate.Accuracy, Watts: st.Estimate.TotalWatts, Currency: st.Cost.Currency, CostDay: st.Cost.PerDay,
		Profile: st.Profile.Active, Drift: st.Profile.Drift, Pending: st.Profile.Pending, Pulse: st.Pulse,
		Consumers: []FileConsumer{}, Disks: []FileDisk{}}
	for _, p := range st.Estimate.Parts {
		if p.ID == "soc" || p.ID == "dram" {
			f.SoCWatts += p.Watts
		}
	}
	for _, c := range st.Consumers {
		f.Consumers = append(f.Consumers, FileConsumer{Kind: c.Kind, Name: c.Name, Watts: c.Watts})
	}
	for _, d := range st.Disks {
		if d.State == "skipped" {
			continue
		}
		code := map[string]int{"active": 0, "standby": 1, "sleep": 2}
		c, ok := code[d.State]
		if !ok {
			c = -1
		}
		f.Disks = append(f.Disks, FileDisk{Name: d.Name, State: d.State, Code: c})
	}
	f.Sleep = FileSleep{Enabled: st.Sleep.Enabled}
	for _, b := range st.Sleep.Blockers {
		f.Sleep.Blockers = append(f.Sleep.Blockers, b.Kind)
	}
	if l := st.Sleep.LastResult; l != nil {
		f.Sleep.LastResult, f.Sleep.LastTime = l.Result, l.Time
	}
	return f
}

// WriteFile writes the status file atomically (mode 0644: Pulse and
// ananas-chronik run as other users).
func WriteFile(path string, st Status) error {
	b, err := json.MarshalIndent(ToFile(st), "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".power-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
