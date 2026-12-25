package check

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"nasmelder/internal/config"
	"nasmelder/internal/model"
)

// Raid reads the status file the portal's storage assistant writes
// (/run/ananas/storage-raid.json, see portal/docs/admin/storage-assistant.md).
// Level critical (or degraded: a device is missing) is critical; level warning
// (device error counters, second disk not mirrored) and a file older than
// MaxAge (portal no longer running) are warnings. A balance in progress is not
// a problem. No file: nothing is reported.
type Raid struct {
	Cfg config.Raid
}

func (*Raid) Name() string { return "raid" }

type raidStatus struct {
	Updated   int64  `json:"updated"`
	Level     string `json:"level"`
	Redundant bool   `json:"redundant"`
	Degraded  bool   `json:"degraded"`
	Missing   int    `json:"missing"`
	Devices   int    `json:"devices"`
	Errors    uint64 `json:"errors"`
	Balancing bool   `json:"balancing"`
}

func (c *Raid) Run(_ context.Context, env *Env) []model.Result {
	b, err := env.Sys.ReadFile(c.Cfg.File)
	if err != nil {
		return nil // no file: the portal does not watch a RAID
	}
	const chk = "raid"
	var s raidStatus
	if jerr := json.Unmarshal(b, &s); jerr != nil {
		return []model.Result{problem(chk, chk, model.Warn, "RAID: Statusdatei unlesbar",
			fmt.Sprintf("Die Statusdatei %s lässt sich nicht lesen: %v.", c.Cfg.File, jerr),
			"Ob das RAID gesund ist, ist unbekannt.",
			"Prüfen, ob das Portal läuft („systemctl status nasportal“) und die Datei neu schreibt.")}
	}
	at := time.Unix(s.Updated, 0)
	if d := env.Now.Sub(at); d > c.Cfg.MaxAge.D() {
		return []model.Result{problem(chk, chk, model.Warn, "RAID: seit "+age(d)+" keine Aktualisierung",
			fmt.Sprintf("Die Statusdatei ist vom %s (erlaubt: %s alt). Das Portal läuft vermutlich nicht mehr.", when(at), span(c.Cfg.MaxAge.D())),
			"Ein ausgefallener Spiegel würde nicht mehr bemerkt.",
			"Prüfen, ob das Portal läuft: „systemctl status nasportal“.")}
	}
	switch {
	case s.Level == "critical" || s.Degraded:
		return []model.Result{problem(chk, chk, model.Critical, "RAID1 degradiert: Platte fehlt",
			fmt.Sprintf("Im Datenspeicher fehlt %d von %d Platten (Stand %s).", s.Missing, s.Devices, when(at)),
			"Die Daten liegen nur noch auf einer Platte; fällt auch sie aus, sind sie verloren. Schreiben ist unter Umständen eingeschränkt.",
			"Im Portal unter „Speicher“ nachsehen, die Platte und ihre Kabel prüfen und die fehlende Platte ersetzen; vorher die Sicherung prüfen.")}
	case s.Level == "warning":
		text := fmt.Sprintf("Der Datenspeicher meldet eine Warnung (Stand %s).", when(at))
		impact := "Der Speicher ist nicht in bestem Zustand."
		switch {
		case s.Errors > 0:
			text = fmt.Sprintf("Btrfs zählt %s Gerätefehler (Lesen, Schreiben, Prüfsummen) im Datenspeicher.", num(int64(s.Errors)))
			impact = "Eine Platte macht Fehler; sie kann bald ausfallen."
		case s.Devices >= 2 && !s.Redundant:
			text = fmt.Sprintf("Der Datenspeicher hat %d Platten, die Daten sind aber noch nicht gespiegelt.", s.Devices)
			impact = "Ohne Spiegel schützt die zweite Platte nicht vor einem Ausfall."
		}
		return []model.Result{problem(chk, chk, model.Warn, "RAID: Speicher meldet Warnung", text, impact,
			"Im Portal unter „Speicher“ die Einzelheiten ansehen; SMART der Platten prüfen.")}
	}
	text := fmt.Sprintf("Stand vom %s: %d Platten, Spiegel in Ordnung.", when(at), s.Devices)
	if s.Devices < 2 {
		text = fmt.Sprintf("Stand vom %s: Speicher in Ordnung.", when(at))
	}
	if s.Balancing {
		text += " Die Umwandlung zum Spiegel läuft."
	}
	return []model.Result{okResult(chk, chk, "RAID in Ordnung", text)}
}
