package check

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"time"

	"nasmelder/internal/config"
	"nasmelder/internal/model"
)

// Hardware evaluates the state file of the hardware service.
type Hardware struct{ Cfg config.Hardware }

func (*Hardware) Name() string { return "hardware" }

// HWState mirrors the hardware service state file.
type HWState struct {
	Time       int64              `json:"time"`
	CPUTemp    *float64           `json:"cpu_temp"`
	DiskTemps  map[string]float64 `json:"disk_temps"`
	FanPercent *int               `json:"fan_percent"`
	FanMode    string             `json:"fan_mode"`
	Status     string             `json:"status"`
}

// ParseHWState decodes state.json.
func ParseHWState(data []byte) (HWState, error) {
	var st HWState
	if err := json.Unmarshal(data, &st); err != nil {
		return st, fmt.Errorf("state file not readable: %w", err)
	}
	if st.Time == 0 {
		return st, errors.New("Zustandsdatei ohne Zeitstempel")
	}
	return st, nil
}

func (c *Hardware) Run(ctx context.Context, env *Env) []model.Result {
	path := c.Cfg.StateFile
	data, err := env.Sys.ReadFile(path)
	restart := "Den Grund nennt der Protokollauszug; dann neu starten: „sudo systemctl restart ds218plus-hw“."
	noFan := "Ohne den Hardware-Dienst regelt niemand den Lüfter, und Temperaturen werden nicht überwacht."
	if err != nil {
		text := fmt.Sprintf("%s ist nicht lesbar: %v.", path, err)
		if errors.Is(err, fs.ErrNotExist) {
			text = path + " fehlt: Der Hardware-Dienst ds218plus-hw läuft nicht."
		}
		r := problem("hardware", "hardware.service", model.Warn, "Hardware-Dienst liefert keine Daten", text, noFan, restart)
		r.Log = unitLog(ctx, env, "ds218plus-hw.service")
		return append(keepAll("hardware", "hardware.cpu", "hardware.disk.*"), r)
	}
	st, err := ParseHWState(data)
	if err != nil {
		r := problem("hardware", "hardware.service", model.Warn, "Hardware-Zustand unlesbar", "Der Zustand des Hardware-Dienstes ist nicht lesbar: "+err.Error()+".", noFan, restart)
		r.Log = unitLog(ctx, env, "ds218plus-hw.service")
		return append(keepAll("hardware", "hardware.cpu", "hardware.disk.*"), r)
	}
	out := c.Evaluate(st, env.Now)
	for i := range out {
		if out[i].Key == "hardware.service" && out[i].Level > model.OK {
			out[i].Log = unitLog(ctx, env, "ds218plus-hw.service")
		}
	}
	return out
}

// Evaluate judges freshness, CPU and drive temperatures.
func (c *Hardware) Evaluate(st HWState, now time.Time) []model.Result {
	var out []model.Result
	ts := time.Unix(st.Time, 0)
	ago := now.Sub(ts)
	fan := "unbekannt"
	if st.FanPercent != nil {
		fan = fmt.Sprintf("%d %%", *st.FanPercent)
		if st.FanMode != "" && st.FanMode != "auto" {
			fan += " (" + st.FanMode + ")"
		}
	}
	if ago > c.Cfg.MaxAge.D() {
		out = append(out, problem("hardware", "hardware.service", model.Warn, "Hardware-Dienst hängt",
			fmt.Sprintf("Der Hardware-Dienst ds218plus-hw hat sich zuletzt am %s gemeldet (vor %s).", when(ts), age(ago)),
			"Lüfterregelung und Status-LEDs arbeiten vermutlich nicht; wird es warm, dreht der Lüfter nicht hoch.",
			"Den Grund nennt der Protokollauszug; dann neu starten: „sudo systemctl restart ds218plus-hw“."))
		// Stale temperatures are meaningless: keep the previous state.
		return append(out, keepAll("hardware", "hardware.cpu", "hardware.disk.*")...)
	}
	svcText := "ds218plus-hw meldet sich regelmäßig; Lüfter " + fan + "."
	if st.Status == "warn" {
		out = append(out, info("hardware", "hardware.service", "Status-LED orange",
			"Der Hardware-Dienst zeigt „Warnung“ (Status-LED orange), weil ein Laufwerk SMART-Fehler meldet oder die CPU sehr heiß ist. "+
				"Was genau los ist, steht bei den Meldungen zu Laufwerken und Temperatur. Lüfter "+fan+"."))
	} else {
		out = append(out, okResult("hardware", "hardware.service", "Hardware-Dienst läuft", svcText))
	}
	if st.CPUTemp != nil {
		t := *st.CPUTemp
		if l := thresholds(t, c.Cfg.CPUWarn, c.Cfg.CPUCrit); l > model.OK {
			out = append(out, problem("hardware", "hardware.cpu", l, "CPU "+dec(t, 0)+" °C heiß",
				fmt.Sprintf("Die CPU ist %s °C warm (Warnung ab %s °C, kritisch ab %s °C). Lüfter %s.", dec(t, 0), dec(c.Cfg.CPUWarn, 0), dec(c.Cfg.CPUCrit, 0), fan),
				"Bei Hitze bremst sich die CPU selbst aus; sehr heiß schaltet sich das Gerät ab.",
				"In der Weboberfläche nachsehen, was gerade so viel rechnet (Übersicht, Container). Lüfter und Lüftungsschlitze entstauben und rundherum Luft lassen."))
		} else {
			out = append(out, okResult("hardware", "hardware.cpu", "CPU "+dec(t, 0)+" °C", "CPU-Temperatur im normalen Bereich."))
		}
	}
	ports := make([]string, 0, len(st.DiskTemps))
	for p := range st.DiskTemps {
		ports = append(ports, p)
	}
	sort.Strings(ports)
	for _, p := range ports {
		t := st.DiskTemps[p]
		key := "hardware.disk." + keyPart(p)
		if l := thresholds(t, c.Cfg.DiskWarn, c.Cfg.DiskCrit); l > model.OK {
			out = append(out, problem("hardware", key, l, fmt.Sprintf("Laufwerk an %s: %s °C heiß", p, dec(t, 0)),
				fmt.Sprintf("Das Laufwerk an %s ist %s °C warm (Warnung ab %s °C, kritisch ab %s °C). Lüfter %s.", p, dec(t, 0), dec(c.Cfg.DiskWarn, 0), dec(c.Cfg.DiskCrit, 0), fan),
				"Dauerhafte Hitze verkürzt die Lebensdauer des Laufwerks; wird es zu heiß, drosselt oder stoppt es.",
				"In der Weboberfläche unter Hardware nachsehen, ob der Lüfter läuft; Gerät entstauben, Raumtemperatur senken."))
		} else {
			out = append(out, okResult("hardware", key, fmt.Sprintf("Laufwerk an %s: %s °C", p, dec(t, 0)), "Temperatur im normalen Bereich."))
		}
	}
	return out
}
