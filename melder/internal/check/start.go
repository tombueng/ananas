package check

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"nasmelder/internal/model"
)

// Start reports that the NAS was not shut down cleanly before this boot
// (power loss, crash, watchdog, hard reset). startmarke (packaging) writes
// /var/lib/nasmelder/unclean (older versions: unsauber) for that boot; shown for 24 hours.
type Start struct{}

func (*Start) Name() string { return "start" }

const (
	uncleanFile       = "/var/lib/nasmelder/unclean"
	uncleanFileLegacy = "/var/lib/nasmelder/unsauber"
	startNotice       = 24 * time.Hour
)

func (*Start) Run(ctx context.Context, env *Env) []model.Result {
	ok := []model.Result{okResult("start", "start.sauber", "Kein unerwarteter Neustart",
		"Vor dem letzten Start wurde sauber heruntergefahren, oder der unerwartete Neustart liegt mehr als einen Tag zurück.")}
	b, err := env.Sys.ReadFile(uncleanFile)
	if err != nil {
		b, err = env.Sys.ReadFile(uncleanFileLegacy)
	}
	if err != nil {
		return ok
	}
	v := map[string]string{}
	for _, l := range strings.Split(string(b), "\n") {
		if k, w, found := strings.Cut(l, "="); found {
			v[k] = strings.TrimSpace(w)
		}
	}
	bootID, err := env.Sys.ReadFile("/proc/sys/kernel/random/boot_id")
	boot := strings.TrimSpace(string(bootID))
	// keys: last/before (older versions: zuletzt/vorher)
	if v["last"] == "" {
		v["last"] = v["zuletzt"]
	}
	if v["before"] == "" {
		v["before"] = v["vorher"]
	}
	if err != nil || boot == "" || v["boot"] != boot {
		return ok
	}
	up, err := env.Sys.ReadFile("/proc/uptime")
	f := strings.Fields(string(up))
	if err != nil || len(f) == 0 {
		return ok
	}
	secs, err := strconv.ParseFloat(f[0], 64)
	if err != nil || time.Duration(secs*float64(time.Second)) > startNotice {
		return ok
	}
	start := env.Now.Add(-time.Duration(secs * float64(time.Second)))
	text := fmt.Sprintf("Die NAS ist am %s neu gestartet, ohne vorher sauber heruntergefahren worden zu sein: Strom weg, Absturz, Neustart durch den Watchdog oder harter Reset.", when(start))
	if n, err := strconv.ParseInt(v["last"], 10, 64); err == nil && n > 0 {
		lastSeen := time.Unix(n, 0)
		text += fmt.Sprintf(" Letzter Eintrag im Protokoll davor: %s", when(lastSeen))
		if off := start.Sub(lastSeen); off > time.Minute {
			text += fmt.Sprintf(" (etwa %s vor dem Neustart)", duration(off))
		}
		text += "."
	}
	key := "start.unsauber"
	if len(boot) >= 8 {
		key += "." + boot[:8]
	}
	r := problem("start", key, model.Warn, "Unerwarteter Neustart am "+when(start), text,
		"Daten, die beim Ausfall gerade geschrieben wurden, können fehlen oder beschädigt sein; Datenbanken in Containern und VMs prüfen sich beim Start selbst.",
		"War es ein Stromausfall oder hast du selbst den Stecker gezogen, genügt ein Blick, ob alle Dienste laufen. Kommt es ohne erkennbaren Grund wieder vor, Netzteil und Stromversorgung prüfen; was vorher geschah, steht im Protokollauszug.")
	var parts []string
	if alt := strings.ReplaceAll(v["before"], "-", ""); alt != "" {
		if l := logLines(env.Sys.Run(ctx, "journalctl", "--no-pager", "--quiet", "-o", "short-iso", "-n", "12", "_BOOT_ID="+alt)); l != "" {
			parts = append(parts, "Zuletzt vor dem Ausfall:\n"+l)
		}
	}
	if l := journalSearch(ctx, env, "recovery|orphan|unclean|not properly", true); l != "" {
		parts = append(parts, "Nach dem Neustart (Dateisysteme):\n"+l)
	}
	r.Log = strings.Join(parts, "\n")
	return []model.Result{r}
}
