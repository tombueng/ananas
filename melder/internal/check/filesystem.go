package check

import (
	"context"
	"fmt"
	"strings"

	"nasmelder/internal/config"
	"nasmelder/internal/model"
)

// Filesystem checks the fill level of mount points via statfs.
type Filesystem struct{ Cfg config.Filesystem }

func (*Filesystem) Name() string { return "filesystem" }

func (c *Filesystem) Run(ctx context.Context, env *Env) []model.Result {
	mounts, err := readMounts(env)
	if err != nil {
		return append(keepAll("filesystem", "filesystem."), problem("filesystem", "filesystem", model.Warn, "Füllstand: Liste der Dateisysteme nicht lesbar",
			"nasmelder konnte nicht lesen, welche Dateisysteme eingehängt sind: "+err.Error(),
			"Ein volles oder fehlendes Volume würde nicht bemerkt.", actionManual))
	}
	var out []model.Result
	for _, p := range c.Cfg.Mounts {
		r := c.evaluate(env, p, mounts)
		if r.Level == model.Critical && strings.HasSuffix(r.Title, "nicht eingehängt") {
			r.Log = journalSearch(ctx, env, "crypt|luks|mount", false)
		}
		out = append(out, r)
	}
	return out
}

// evaluate checks one configured path. Symbolic links are resolved first
// (on the NAS /volume1 points to /srv/dev-disk-by-uuid-…); texts and the key
// use the configured name.
func (c *Filesystem) evaluate(env *Env, name string, mounts []Mount) model.Result {
	key := "filesystem." + name
	notMounted := func(text string) model.Result {
		return problem("filesystem", key, model.Critical, name+" ist nicht eingehängt",
			text+" Das Volume fehlt, etwa weil es beim Start nicht entsperrt wurde oder ein Laufwerk ausgefallen ist.",
			"Freigaben, Container und VMs, die dort liegen, kommen nicht an ihre Daten; manche Programme schreiben stattdessen auf das Systemlaufwerk und füllen es.",
			"In der Weboberfläche unter Speicher nachsehen, ob das Laufwerk erkannt wird. Was beim Start mit Entsperren und Einhängen geschah, zeigt der Protokollauszug. Meist hilft ein Neustart; wenn nicht, das Laufwerk prüfen.")
	}
	real, err := env.Sys.EvalSymlinks(name)
	if err != nil {
		return notMounted(fmt.Sprintf("%s ist nicht erreichbar (%v).", name, err))
	}
	m := mountAt(mounts, real)
	if m == nil {
		return notMounted(fmt.Sprintf("%s ist kein Einhängepunkt.", shownPath(env, name, real)))
	}
	u, err := env.Sys.Statfs(real)
	if err != nil {
		return problem("filesystem", key, model.Warn, name+": Füllstand nicht lesbar", fmt.Sprintf("Die Abfrage des freien Platzes auf %s schlug fehl: %v.", shownPath(env, name, real), err),
			"Ein Dateisystem, das nicht antwortet, hängt oft an einem Laufwerk, das aussetzt; ein volles Laufwerk würde nicht bemerkt.",
			"Auf der NAS „df -h "+name+"“ ausführen. Hängt der Befehl, SMART-Werte des Laufwerks in der Weboberfläche ansehen.")
	}
	pct := u.UsedPercent()
	where := name + " (" + m.FSType + ")"
	text := fmt.Sprintf("%s ist zu %s %% belegt, frei sind %s von %s.", where, dec(pct, 1), bytesDE(u.Avail), bytesDE(u.Total))
	lvl := thresholds(pct, c.Cfg.Warn, c.Cfg.Crit)
	if lvl == model.OK {
		return okResult("filesystem", key, fmt.Sprintf("%s: %s %% belegt", name, dec(pct, 0)), text)
	}
	duPath := name
	if real != name {
		duPath = name + "/" // du follows a symlink argument with a trailing slash
	}
	action := "Platz schaffen: Papierkörbe (#recycle) leeren, nicht mehr gebrauchte Docker-Images entfernen („docker image prune -a“), große Ordner suchen („sudo du -xh --max-depth=2 " + duPath + " | sort -h | tail“)."
	if m.FSType == "btrfs" {
		action += " Gelöschte Dateien belegen weiter Platz, solange sie in Snapshots stecken; den Platz gibt erst das Löschen alter Snapshots frei."
	}
	impact := fmt.Sprintf("Noch ist Platz, aber ab %s %% wird es kritisch.", dec(c.Cfg.Crit, 0))
	if c.Cfg.Crit <= 0 {
		impact = "Noch ist Platz, aber wenn das Dateisystem voll läuft, schlagen Schreibvorgänge fehl."
	}
	if lvl == model.Critical {
		impact = "Läuft das Dateisystem voll, schlagen Schreibvorgänge fehl: Dateien werden nicht gespeichert, Datenbanken in Containern und VMs können beschädigt werden."
	}
	return problem("filesystem", key, lvl, fmt.Sprintf("%s zu %s %% voll", name, dec(pct, 0)), text, impact, action)
}

// bytesDE formats a byte count with binary units and a German comma.
func bytesDE(b uint64) string {
	units := []string{"B", "KiB", "MiB", "GiB", "TiB", "PiB"}
	f := float64(b)
	i := 0
	for f >= 1024 && i < len(units)-1 {
		f /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%d B", b)
	}
	return dec(f, 1) + " " + units[i]
}
