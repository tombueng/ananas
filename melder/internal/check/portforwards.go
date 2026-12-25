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

// PortForwards reads the status file the portal writes
// (/run/ananas/portforwards.json, see portal/docs/admin/port-forwards.md).
// A wanted, not switched-off forward in state missing or expired is critical;
// state foreign (or unknown: router not answering) and a file older than
// MaxAge (portal no longer running) are warnings. No file, or management
// disabled in the file: nothing is reported.
type PortForwards struct {
	Cfg config.PortForwards
}

func (*PortForwards) Name() string { return "port_forwards" }

type pfForward struct {
	Name     string `json:"name"`
	Protocol string `json:"protocol"`
	External int    `json:"external"`
	State    string `json:"state"`
}

type pfStatus struct {
	Enabled   bool        `json:"enabled"`
	Available bool        `json:"available"`
	Time      int64       `json:"time"`
	Error     string      `json:"error"`
	Forwards  []pfForward `json:"forwards"`
}

func (f pfForward) label() string {
	return fmt.Sprintf("%s (%s %d)", f.Name, strings.ToUpper(f.Protocol), f.External)
}

func (c *PortForwards) Run(_ context.Context, env *Env) []model.Result {
	b, err := env.Sys.ReadFile(c.Cfg.File)
	if err != nil {
		return nil // no file: the portal does not manage port forwards
	}
	const chk = "port_forwards"
	var s pfStatus
	if jerr := json.Unmarshal(b, &s); jerr != nil {
		return []model.Result{problem(chk, chk, model.Warn, "Portfreigaben: Statusdatei unlesbar",
			fmt.Sprintf("Die Statusdatei %s lässt sich nicht lesen: %v.", c.Cfg.File, jerr),
			"Ob die Portfreigaben in der Fritzbox bestehen, ist unbekannt.",
			"Prüfen, ob das Portal läuft („systemctl status nasportal“) und die Datei neu schreibt.")}
	}
	if !s.Enabled {
		return nil
	}
	at := time.Unix(s.Time, 0)
	if d := env.Now.Sub(at); d > c.Cfg.MaxAge.D() {
		return []model.Result{problem(chk, chk, model.Warn, "Portfreigaben: seit "+age(d)+" keine Aktualisierung",
			fmt.Sprintf("Die Statusdatei ist vom %s (erlaubt: %s alt). Das Portal läuft vermutlich nicht mehr.", when(at), span(c.Cfg.MaxAge.D())),
			"Ob die gewünschten Portfreigaben noch in der Fritzbox bestehen, wird nicht mehr geprüft.",
			"Prüfen, ob das Portal läuft: „systemctl status nasportal“.")}
	}
	var out []model.Result
	for _, f := range s.Forwards {
		key := chk + ":" + f.Name
		switch f.State {
		case "missing":
			out = append(out, problem(chk, key, model.Critical, "Portfreigabe fehlt: "+f.label(),
				fmt.Sprintf("Die Fritzbox hat die gewünschte Freigabe %s nicht (Laufzeit abgelaufen oder nie angelegt).", f.label()),
				"Der Dienst hinter dieser Freigabe ist von außen nicht erreichbar.",
				"Im Portal unter „Assistenten → Portfreigaben“ erneuern oder, wenn sie nicht mehr gebraucht wird, ausschalten."))
		case "expired":
			out = append(out, problem(chk, key, model.Critical, "Portfreigabe abgelaufen: "+f.label(),
				fmt.Sprintf("Das Enddatum der Freigabe %s ist vorbei.", f.label()),
				"Die Freigabe wird entfernt oder ist schon weg; der Dienst ist von außen nicht mehr erreichbar.",
				"Wird sie weiter gebraucht: im Portal ein neues Enddatum setzen oder erneuern."))
		case "foreign":
			out = append(out, problem(chk, key, model.Warn, "Portfreigabe gehört einem anderen Gerät: "+f.label(),
				fmt.Sprintf("Die Fritzbox leitet den Port der Freigabe %s an ein anderes Gerät oder einen anderen Zielport.", f.label()),
				"Der Dienst ist von außen nicht wie gewünscht erreichbar.",
				"In der Fritzbox unter „Heimnetz → Netzwerk“ prüfen, wer den Port belegt."))
		case "unknown":
			out = append(out, problem(chk, key, model.Warn, "Portfreigabe nicht prüfbar: "+f.label(),
				fmt.Sprintf("Die Fritzbox antwortet nicht (%s).", orDefault(s.Error, "kein Grund angegeben")),
				"Ob die Freigabe besteht, ist unbekannt.",
				"Fritzbox und UPnP prüfen."))
		}
	}
	if len(out) > 0 {
		return out
	}
	active := 0
	for _, f := range s.Forwards {
		if f.State == "ok" {
			active++
		}
	}
	return []model.Result{okResult(chk, chk, "Portfreigaben in Ordnung",
		fmt.Sprintf("Stand vom %s: %d von %d gewünschten Freigaben bestehen.", when(at), active, len(s.Forwards)))}
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}
