package check

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"nasmelder/internal/config"
	"nasmelder/internal/model"
)

// PauseWarnung: how long a backup may stay paused before nasmelder warns.
const PauseWarning = 24 * time.Hour

// paused replaces the usual result of a backup that was paused with
// `ananas-backup pause` (marker /var/lib/kopia/<job>.paused, old name .pausiert, with the
// Unix time of the pause). Up to 24 hours it is information, then a warning:
// a paused backup protects nothing.
func paused(env *Env, p config.BackupPath, normal model.Result) (model.Result, bool) {
	job, isKopia := strings.CutPrefix(strings.TrimSuffix(p.Unit, ".service"), "kopia-")
	if !isKopia {
		return model.Result{}, false
	}
	b, err := env.Sys.ReadFile(pausedPath(env, job))
	if err != nil {
		return model.Result{}, false
	}
	since := env.Now
	if n, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); err == nil && n > 0 {
		since = time.Unix(n, 0)
	}
	duration := env.Now.Sub(since)
	title := fmt.Sprintf("Sicherung „%s“ ist pausiert (seit %s)", p.Name, when(since))
	text := fmt.Sprintf("Die Sicherung wurde am %s von Hand angehalten, seitdem läuft sie nicht, auch nicht nach Zeitplan. Der letzte Stand der Sicherung ist also %s alt.", when(since), age(duration))
	if normal.Level == model.OK {
		text += " " + normal.Text
	}
	text += " Kopia setzt nach dem Fortsetzen am letzten Zwischenstand fort."
	action := "Fortsetzen: „sudo ananas-backup resume " + job + "“ (oder in der Weboberfläche unter Sicherung)."
	if duration < PauseWarning {
		r := info("backup", normal.Key, title, text+" Nach 24 Stunden Pause warnt nasmelder.")
		return r, true
	}
	return problem("backup", normal.Key, model.Warn, title, text,
		"Solange die Sicherung pausiert ist, werden neue und geänderte Daten nicht gesichert; geht jetzt etwas verloren, fehlt der Stand seit der Pause.",
		action), true
}
