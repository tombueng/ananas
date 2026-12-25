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

// AppDump reads the result of the last ananas-app-dump run
// (/var/lib/ananas-app-dump/.app-dump.json, written before every Kopia run).
// A run with failed dumps is critical: the backup then holds an old or no
// database dump. A result older than MaxAge while apps with a recipe are
// installed is a warning (the step no longer runs). No file, or no apps with a
// recipe, reports nothing.
type AppDump struct {
	Cfg config.AppDump
}

func (*AppDump) Name() string { return "app_dump" }

// appDumpResult is the content of the run result .app-dump.json.
type appDumpResult struct {
	Start   int64    `json:"start"`
	End     int64    `json:"end"`
	Apps    int      `json:"apps"`
	Dumped  int      `json:"dumped"`
	Skipped int      `json:"skipped"`
	Failed  int      `json:"failed"`
	OK      bool     `json:"ok"`
	Errors  []string `json:"errors"` // "<app>: <reason>"
}

func (c *AppDump) Run(_ context.Context, env *Env) []model.Result {
	b, err := env.Sys.ReadFile(c.Cfg.File)
	if err != nil {
		return nil // no file: the step never ran (or is not installed), nothing to report
	}
	const key = "app_dump"
	var r appDumpResult
	if jerr := json.Unmarshal(b, &r); jerr != nil {
		return []model.Result{problem("app_dump", key, model.Warn, "App-Dumps: Ergebnis unlesbar",
			fmt.Sprintf("Die Ergebnisdatei %s lässt sich nicht lesen: %v.", c.Cfg.File, jerr),
			"Ob die Datenbanken der Apps vor der Sicherung gesichert wurden, ist unbekannt.",
			"Den Schritt von Hand ausführen: „sudo ananas-app-dump“.")}
	}
	if r.Apps == 0 && r.Failed == 0 {
		return nil // no apps with a recipe
	}
	at := time.Unix(r.End, 0)
	if r.End == 0 {
		at = time.Unix(r.Start, 0)
	}
	if r.Failed > 0 {
		detail := strings.Join(r.Errors, "; ")
		if detail == "" {
			detail = "Der Grund steht im Protokoll von kopia-run."
		}
		return []model.Result{problem("app_dump", key, model.Critical,
			fmt.Sprintf("App-Dump fehlgeschlagen (%d von %d Apps)", r.Failed, r.Apps),
			fmt.Sprintf("Der Lauf vom %s hat bei %d Apps keinen Dump geschrieben: %s", when(at), r.Failed, detail),
			"In der Sicherung liegt für diese Apps ein älterer oder gar kein Datenbank-Dump; die Datenbank im Snapshot kann halb geschrieben sein.",
			"Grund beheben und den Schritt wiederholen: „sudo ananas-app-dump“ (Vorschau mit „--list“). Danach die Sicherung neu starten.")}
	}
	if d := env.Now.Sub(at); d > c.Cfg.MaxAge.D() {
		return []model.Result{problem("app_dump", key, model.Warn, "App-Dumps: seit "+age(d)+" kein Lauf",
			fmt.Sprintf("Der letzte Lauf war am %s (erlaubt: %s), dabei gab es %d Apps mit Rezept.", when(at), span(c.Cfg.MaxAge.D()), r.Apps),
			"Die Datenbanken der Apps kommen nicht mehr als Dump in die Sicherung.",
			"Prüfen, ob „kopia-run“ läuft und /usr/lib/ananas/ananas-app-dump ausführbar ist; von Hand: „sudo ananas-app-dump“.")}
	}
	return []model.Result{okResult("app_dump", key, "App-Dumps in Ordnung",
		fmt.Sprintf("Der Lauf vom %s: %d Apps, %d Dumps, %d übersprungen.", when(at), r.Apps, r.Dumped, r.Skipped))}
}
