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

// HAUpdate reads the status file of ananas-ha-update (nightly update of the Home
// Assistant VM). A failed or rolled back update is a warning, a failed rollback is
// critical, and so is a run that has not finished for MaxAge although the update is
// switched on. No file: nothing is reported (the device has no Home Assistant VM).
type HAUpdate struct {
	Cfg config.HAUpdate
}

func (*HAUpdate) Name() string { return "ha_update" }

type haStep struct {
	Step  string `json:"step"`
	Name  string `json:"name"`
	From  string `json:"from"`
	To    string `json:"to"`
	OK    bool   `json:"ok"`
	Error string `json:"error"`
}

type haStatus struct {
	Time       int64           `json:"time"`
	Finished   int64           `json:"finished"`
	CheckOnly  bool            `json:"check_only"`
	Result     string          `json:"result"`
	Error      string          `json:"error"`
	Backup     string          `json:"backup"`
	Steps      []haStep        `json:"steps"`
	Pending    []any           `json:"pending"`
	PreviousJS json.RawMessage `json:"previous"`
}

func (c *HAUpdate) Run(_ context.Context, env *Env) []model.Result {
	b, err := env.Sys.ReadFile(c.Cfg.File)
	if err != nil {
		return nil
	}
	const chk = "ha_update"
	var s haStatus
	if json.Unmarshal(b, &s) != nil {
		return []model.Result{problem(chk, chk, model.Warn, "Home-Assistant-Update: Statusdatei unlesbar",
			fmt.Sprintf("Die Datei %s lässt sich nicht lesen.", c.Cfg.File),
			"Ob die nächtlichen Updates von Home Assistant gelingen, ist unbekannt.",
			"Prüfen: „sudo /usr/local/sbin/ananas-ha-update --check“.")}
	}
	// a read-only check overwrites the file; the last real run is kept under "previous"
	if s.CheckOnly && len(s.PreviousJS) > 0 {
		var p haStatus
		if json.Unmarshal(s.PreviousJS, &p) == nil && p.Result != "" {
			s = p
		}
	}
	if s.CheckOnly || s.Result == "" || s.Result == "running" {
		return nil
	}
	end := time.Unix(s.Finished, 0)
	if s.Finished == 0 {
		end = time.Unix(s.Time, 0)
	}
	failed := func() string {
		var parts []string
		for _, st := range s.Steps {
			if !st.OK && st.Step != "backup" {
				e := st.Error
				if len(e) > 200 {
					e = e[:200] + " …"
				}
				parts = append(parts, fmt.Sprintf("%s %s (%s → %s): %s", st.Step, st.Name, st.From, st.To, e))
			}
		}
		if s.Error != "" {
			parts = append(parts, s.Error)
		}
		return strings.Join(parts, "; ")
	}
	backup := ""
	if s.Backup != "" {
		backup = " Das Backup „" + s.Backup + "“ in Home Assistant bleibt erhalten."
	}
	switch s.Result {
	case "failed_rollback_failed":
		return []model.Result{problem(chk, chk, model.Critical, "Home-Assistant-Update fehlgeschlagen, Zurückrollen auch",
			"Letzter Lauf "+when(end)+": "+failed()+"."+backup,
			"Home Assistant oder ein Add-on läuft möglicherweise nicht richtig.",
			"Home Assistant öffnen und prüfen; bei Bedarf das Backup einspielen („ha backups restore“ in der HA-Konsole) und die Meldungen unter Portal → System → Updates ansehen.")}
	case "failed":
		return []model.Result{problem(chk, chk, model.Warn, "Home-Assistant-Update fehlgeschlagen",
			"Letzter Lauf "+when(end)+": "+failed()+"."+backup,
			"Home Assistant bleibt auf der alten Version; weitere Updates der Nacht wurden nicht eingespielt.",
			"Portal → System → Updates → Automatische Updates ansehen und „Jetzt prüfen“ ausführen. Meist hilft ein erneuter Versuch oder das Zurückstellen des betroffenen Teils.")}
	case "rolled_back":
		return []model.Result{problem(chk, chk, model.Warn, "Home-Assistant-Update zurückgerollt",
			"Letzter Lauf "+when(end)+": "+failed()+". Der alte Stand wurde aus dem Backup wiederhergestellt."+backup,
			"Home Assistant läuft auf dem alten Stand; das Update steht weiter aus und scheitert vermutlich erneut.",
			"Meldung der betroffenen Komponente lesen (Portal → System → Updates) und vor dem nächsten Versuch die Ursache beheben.")}
	}
	if c.Cfg.MaxAge.D() > 0 && env.Now.Sub(end) > c.Cfg.MaxAge.D() {
		return []model.Result{problem(chk, chk, model.Warn, "Home-Assistant-Update lief seit "+age(env.Now.Sub(end))+" nicht",
			"Der letzte Lauf endete "+when(end)+".",
			"Updates für Home Assistant, Add-ons und das HA-Betriebssystem werden nicht eingespielt.",
			"Prüfen: „systemctl status ananas-ha-update.timer“ (ist er eingeschaltet?) und Portal → System → Updates.")}
	}
	text := "Letzter Lauf " + when(end) + ": " + map[string]string{"updated": "Updates eingespielt", "current": "alles aktuell"}[s.Result] + "."
	return []model.Result{okResult(chk, chk, "Home-Assistant-Updates in Ordnung", text)}
}
