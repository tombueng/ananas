package check

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"nasmelder/internal/config"
	"nasmelder/internal/model"
)

// ClientBackup reads the status file the portal writes
// (/run/ananas/client-backup.json, see portal/docs/admin/client-backup.md).
// A device the portal calls stale (no complete snapshot for stale_days) is a
// warning, as is a file older than MaxAge (portal no longer running). No file,
// the feature switched off or no repository: nothing is reported.
type ClientBackup struct {
	Cfg config.ClientBackup
}

func (*ClientBackup) Name() string { return "client_backup" }

type cbDevice struct {
	Name         string `json:"name"`
	State        string `json:"state"`
	LastSnapshot int64  `json:"last_snapshot"`
	AgeDays      int    `json:"age_days"`
}

type cbStatus struct {
	Updated   int64      `json:"updated"`
	Enabled   bool       `json:"enabled"`
	RepoReady bool       `json:"repo_ready"`
	StaleDays int        `json:"stale_days"`
	Devices   []cbDevice `json:"devices"`
	Error     string     `json:"error"`
}

func (c *ClientBackup) Run(_ context.Context, env *Env) []model.Result {
	b, err := env.Sys.ReadFile(c.Cfg.File)
	if err != nil {
		return nil
	}
	const chk = "client_backup"
	var s cbStatus
	if jerr := json.Unmarshal(b, &s); jerr != nil {
		return []model.Result{problem(chk, chk, model.Warn, "PC-Sicherung: Statusdatei unlesbar",
			fmt.Sprintf("Die Statusdatei %s lässt sich nicht lesen: %v.", c.Cfg.File, jerr),
			"Ob die PCs gesichert werden, ist unbekannt.",
			"Prüfen, ob das Portal läuft („systemctl status nasportal-helper“) und die Datei neu schreibt.")}
	}
	if !s.Enabled || !s.RepoReady {
		return nil
	}
	at := time.Unix(s.Updated, 0)
	if d := env.Now.Sub(at); d > c.Cfg.MaxAge.D() {
		return []model.Result{problem(chk, chk, model.Warn, "PC-Sicherung: seit "+age(d)+" keine Aktualisierung",
			fmt.Sprintf("Die Statusdatei ist vom %s (erlaubt: %s alt). Der Helfer des Portals läuft vermutlich nicht mehr.", when(at), span(c.Cfg.MaxAge.D())),
			"Ob die PCs noch gesichert werden, wird nicht mehr geprüft.",
			"Prüfen: „systemctl status nasportal-helper“.")}
	}
	var out []model.Result
	for _, d := range s.Devices {
		if d.State != "stale" {
			continue
		}
		detail := fmt.Sprintf("Das Gerät %s hat seit mindestens %d Tagen keinen vollständigen Snapshot.", d.Name, s.StaleDays)
		if d.LastSnapshot > 0 {
			detail = fmt.Sprintf("Das Gerät %s hat seit %d Tagen keinen vollständigen Snapshot (letzter: %s).", d.Name, d.AgeDays, when(time.Unix(d.LastSnapshot, 0)))
		}
		out = append(out, problem(chk, chk+":"+d.Name, model.Warn, "PC nicht gesichert: "+d.Name, detail,
			"Die Dateien dieses PCs sind seitdem nicht gesichert; ein Defekt oder Diebstahl würde Daten kosten.",
			"PC einschalten und ins Heimnetz bringen (der Sicherungsserver muss laufen: Portal → PC-Sicherung). Wird das Gerät nicht mehr gebraucht: dort sperren oder löschen."))
	}
	if len(out) > 0 {
		return out
	}
	return []model.Result{okResult(chk, chk, "PC-Sicherung in Ordnung",
		fmt.Sprintf("Stand vom %s: %d Geräte, keines veraltet.", when(at), len(s.Devices)))}
}
