package check

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"nasmelder/internal/config"
	"nasmelder/internal/model"
)

// Power reads the status file the portal writes for its energy control centre
// (/run/ananas/power.json, see portal/docs/admin/power.md). It reports hints,
// not failures, so all of them are warnings at most:
//
//   - a profile was applied but a setting no longer matches it (something else changed it),
//   - a spinning disk was not in standby for a week although the profile asks for it,
//   - the last scheduled sleep was prevented (and by what),
//   - the power has been clearly above its usual level for over an hour.
//
// No file: nothing is reported. A file older than MaxAge (portal not running)
// is ignored silently, because the portal being down is reported by other checks.
type Power struct {
	Cfg config.Power
}

func (*Power) Name() string { return "power" }

type powerStatus struct {
	Updated int64    `json:"updated"`
	Enabled bool     `json:"enabled"`
	Watts   float64  `json:"watts"`
	Profile string   `json:"profile"`
	Drift   []string `json:"drift"`
	Sleep   struct {
		Enabled    bool     `json:"enabled"`
		Blockers   []string `json:"blockers"`
		LastResult string   `json:"last_result"`
		LastTime   int64    `json:"last_time"`
	} `json:"sleep"`
	Pulse struct {
		ProfileMismatch  bool    `json:"profile_mismatch"`
		DiskNeverStandby bool    `json:"disk_never_standby"`
		SleepPrevented   bool    `json:"sleep_prevented"`
		AboveBase        bool    `json:"above_base"`
		BaselineWatts    float64 `json:"baseline_watts"`
	} `json:"pulse"`
}

var blockerNames = map[string]string{
	"process": "ein laufendes Programm (Sicherung, Update o. ä.)", "smb": "offene Samba-Verbindungen",
	"login": "angemeldete Benutzer", "vm": "eine laufende virtuelle Maschine", "ups": "die USV im Batteriebetrieb",
	"network": "hoher Netzwerkverkehr", "inhibitor": "ein Programm, das wach bleiben will", "keep_awake": "eine Wachhalte-Datei",
	"job": "ein Auftrag im Portal", "rtc": "fehlender Weckalarm", "mode": "ein nicht unterstützter Schlafmodus", "schedule": "ein anderer Zeitplan",
}

func (c *Power) Run(_ context.Context, env *Env) []model.Result {
	b, err := env.Sys.ReadFile(c.Cfg.File)
	if err != nil {
		return nil
	}
	const chk = "power"
	var s powerStatus
	if json.Unmarshal(b, &s) != nil || s.Updated == 0 {
		return nil
	}
	at := time.Unix(s.Updated, 0)
	if env.Now.Sub(at) > c.Cfg.MaxAge.D() {
		return nil
	}
	var out []model.Result
	if s.Pulse.ProfileMismatch {
		out = append(out, problem(chk, chk+":profile", model.Warn, "Energieprofil „"+s.Profile+"“ greift nicht mehr",
			fmt.Sprintf("Das Profil wurde angewendet, aber diese Einstellungen weichen jetzt davon ab: %s. Etwas anderes hat sie verändert.", strings.Join(s.Drift, ", ")),
			"Der Stromverbrauch ist höher als mit dem Profil gedacht.",
			"Im Portal unter „Energie“ das Profil erneut anwenden; kehrt es zurück, nachsehen, welches Programm die Einstellung ändert."))
	}
	if s.Pulse.DiskNeverStandby {
		out = append(out, problem(chk, chk+":standby", model.Warn, "Platte läuft nie in den Standby",
			"Eine drehende Platte war seit einer Woche nicht im Standby, obwohl das Energieprofil das verlangt.",
			"Die Platte verbraucht dauernd Strom und nutzt sich ab; etwas weckt sie immer wieder.",
			"Im Portal unter „Energie“ die Plattenzustände ansehen; Dienste, die regelmäßig auf die Platte schreiben (Protokolle, Datenbanken, Sicherungen), anders legen."))
	}
	if s.Pulse.SleepPrevented {
		why := "Gründe: siehe Portal unter „Energie → Schlafen“."
		if len(s.Sleep.Blockers) > 0 {
			var names []string
			for _, k := range s.Sleep.Blockers {
				if n, ok := blockerNames[k]; ok {
					names = append(names, n)
				} else {
					names = append(names, k)
				}
			}
			why = "Gründe zuletzt: " + strings.Join(names, ", ") + "."
		}
		out = append(out, problem(chk, chk+":sleep", model.Warn, "Geplantes Schlafen wurde verhindert",
			fmt.Sprintf("Der letzte Schlafplan vom %s lief nicht. %s", when(time.Unix(s.Sleep.LastTime, 0)), why),
			"Das Gerät lief die ganze Nacht durch und hat keinen Strom gespart.",
			"Im Portal unter „Energie → Schlafen“ nachsehen, was gerade verhindern würde, und die Ursache beheben oder die Zeit verlegen."))
	}
	if s.Pulse.AboveBase {
		out = append(out, problem(chk, chk+":base", model.Warn, "Stromverbrauch deutlich über dem Üblichen",
			fmt.Sprintf("Die Leistung liegt seit über einer Stunde bei etwa %s W; üblich sind etwa %s W.", dec(s.Watts, 1), dec(s.Pulse.BaselineWatts, 1)),
			"Mehrverbrauch kostet Geld; oft steckt ein hängender Prozess oder eine laufende Sicherung dahinter.",
			"Im Portal unter „Energie → Wer verbraucht wie viel“ den größten Verbraucher ansehen."))
	}
	if len(out) > 0 {
		return out
	}
	return []model.Result{okResult(chk, chk, "Energie in Ordnung",
		fmt.Sprintf("Stand vom %s: etwa %s W, kein Hinweis.", when(at), dec(s.Watts, 1)))}
}
