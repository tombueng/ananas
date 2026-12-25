package check

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"nasmelder/internal/config"
	"nasmelder/internal/model"
)

// Quotas reads the status file the portal writes for its share quotas
// (/run/ananas/quotas.json, see portal/docs/admin/quotas.md). A target in
// state warn (usage at or above its threshold) is a warning, state full
// (limit reached) is critical. A file older than MaxAge (portal no longer
// running) is a warning. No file or quotas switched off: nothing is reported.
type Quotas struct {
	Cfg config.Quotas
}

func (*Quotas) Name() string { return "quotas" }

type quotaTarget struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Kind        string  `json:"kind"`
	Used        uint64  `json:"used"`
	Limit       uint64  `json:"limit"`
	Percent     float64 `json:"percent"`
	WarnPercent int     `json:"warn_percent"`
	State       string  `json:"state"`
}

type quotaStatus struct {
	Updated int64         `json:"updated"`
	Enabled bool          `json:"enabled"`
	Targets []quotaTarget `json:"targets"`
}

func (t quotaTarget) label() string {
	kind := "Freigabe"
	if t.Kind == "home" {
		kind = "Home-Ordner"
	}
	return fmt.Sprintf("%s „%s“", kind, t.Name)
}

func (c *Quotas) Run(_ context.Context, env *Env) []model.Result {
	b, err := env.Sys.ReadFile(c.Cfg.File)
	if err != nil {
		return nil // no file: the portal does not manage quotas
	}
	const chk = "quotas"
	var s quotaStatus
	if jerr := json.Unmarshal(b, &s); jerr != nil {
		return []model.Result{problem(chk, chk, model.Warn, "Quoten: Statusdatei unlesbar",
			fmt.Sprintf("Die Statusdatei %s lässt sich nicht lesen: %v.", c.Cfg.File, jerr),
			"Ob Freigaben ihr Größenlimit erreichen, ist unbekannt.",
			"Prüfen, ob das Portal läuft („systemctl status nasportal“) und die Datei neu schreibt.")}
	}
	if !s.Enabled {
		return nil
	}
	at := time.Unix(s.Updated, 0)
	if d := env.Now.Sub(at); d > c.Cfg.MaxAge.D() {
		return []model.Result{problem(chk, chk, model.Warn, "Quoten: seit "+age(d)+" keine Aktualisierung",
			fmt.Sprintf("Die Statusdatei ist vom %s (erlaubt: %s alt). Das Portal läuft vermutlich nicht mehr.", when(at), span(c.Cfg.MaxAge.D())),
			"Ob Freigaben ihr Limit erreichen, wird nicht mehr geprüft.",
			"Prüfen, ob das Portal läuft: „systemctl status nasportal“.")}
	}
	var out []model.Result
	for _, t := range s.Targets {
		key := chk + ":" + t.ID
		usage := fmt.Sprintf("%s von %s belegt (%s %%)", bytesDE(t.Used), bytesDE(t.Limit), dec(t.Percent, 1))
		switch t.State {
		case "full":
			out = append(out, problem(chk, key, model.Critical, "Quote erreicht: "+t.label(),
				fmt.Sprintf("Bei der %s ist das Größenlimit erreicht: %s.", t.label(), usage),
				"Schreibvorgänge schlagen fehl („Platte voll“); neue Dateien werden nicht gespeichert.",
				"Im Portal unter „Speicher → Quoten“ das Limit erhöhen oder Dateien löschen."))
		case "warn":
			out = append(out, problem(chk, key, model.Warn, "Quote fast erreicht: "+t.label(),
				fmt.Sprintf("Die %s hat ihre Warnschwelle (%d %%) überschritten: %s.", t.label(), t.WarnPercent, usage),
				"Ist das Limit erreicht, schlagen Schreibvorgänge in dieser Freigabe fehl.",
				"Im Portal unter „Speicher → Quoten“ das Limit erhöhen oder Platz schaffen."))
		}
	}
	if len(out) > 0 {
		return out
	}
	return []model.Result{okResult(chk, chk, "Quoten in Ordnung",
		fmt.Sprintf("Stand vom %s: %d Ziele mit Limit, keines über der Warnschwelle.", when(at), len(s.Targets)))}
}
