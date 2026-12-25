package check

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"nasmelder/internal/config"
	"nasmelder/internal/model"
)

// Btrfs checks the error counters and the last scrub of Btrfs filesystems.
type Btrfs struct {
	Cfg config.Btrfs
	// Prefer are the configured fill-level mount points ([checks.filesystem]
	// mounts). In automatic mode a filesystem mounted there is checked and
	// shown under that name (e.g. /volume1 instead of a bind mount).
	Prefer []string
}

func (*Btrfs) Name() string { return "btrfs" }

// btrfsTarget is one filesystem to check: Name is shown and used in keys,
// Path is given to the btrfs commands (symlinks resolved).
type btrfsTarget struct {
	Name, Path, Dev string
}

// autoTargets picks one mount per Btrfs filesystem (major:minor): a mount
// point from prefer (resolved), else the mount of the top-level subvolume,
// else the shortest mount point. Bind mounts and further subvolume mounts of
// the same filesystem are skipped.
func autoTargets(env *Env, mounts []Mount, prefer []string) []btrfsTarget {
	preferred := map[string]btrfsTarget{}
	for _, name := range prefer {
		real, err := env.Sys.EvalSymlinks(name)
		if err != nil {
			continue
		}
		if m := mountAt(mounts, real); m != nil && m.FSType == "btrfs" {
			if _, dup := preferred[m.Dev]; !dup {
				preferred[m.Dev] = btrfsTarget{Name: name, Path: real, Dev: m.Dev}
			}
		}
	}
	best := map[string]*Mount{}
	for i := range mounts {
		m := &mounts[i]
		if m.FSType != "btrfs" {
			continue
		}
		cur := best[m.Dev]
		switch {
		case cur == nil:
			best[m.Dev] = m
		case (m.Root == "/") != (cur.Root == "/"):
			if m.Root == "/" {
				best[m.Dev] = m
			}
		case len(m.Point) < len(cur.Point):
			best[m.Dev] = m
		}
	}
	var out []btrfsTarget
	for dev, m := range best {
		if t, ok := preferred[dev]; ok {
			out = append(out, t)
			continue
		}
		out = append(out, btrfsTarget{Name: m.Point, Path: m.Point, Dev: dev})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (c *Btrfs) Run(ctx context.Context, env *Env) []model.Result {
	mounts, err := readMounts(env)
	if err != nil {
		return append(keepAll("btrfs", "btrfs."), problem("btrfs", "btrfs", model.Warn, "Btrfs: Liste der Dateisysteme nicht lesbar",
			"nasmelder konnte nicht lesen, welche Dateisysteme eingehängt sind: "+err.Error(),
			"Die Btrfs-Prüfungen (Fehlerzähler, Scrub) laufen nicht, bis das wieder geht.", actionManual))
	}
	var out []model.Result
	var targets []btrfsTarget
	if len(c.Cfg.Mounts) == 0 {
		targets = autoTargets(env, mounts, c.Prefer)
		if len(targets) == 0 {
			return []model.Result{okResult("btrfs", "btrfs", "Kein Btrfs-Dateisystem", "Es ist kein Btrfs-Dateisystem eingehängt.")}
		}
	} else {
		// Configured paths: resolve symlinks, check each filesystem once.
		seen := map[string]string{}
		for _, name := range c.Cfg.Mounts {
			real, err := env.Sys.EvalSymlinks(name)
			var m *Mount
			if err == nil {
				m = containingMount(mounts, real)
			}
			if m == nil || m.FSType != "btrfs" {
				text := fmt.Sprintf("%s ist kein eingehängtes Btrfs-Dateisystem", shownPath(env, name, real))
				if err != nil {
					text = fmt.Sprintf("%s ist nicht erreichbar (%v)", name, err)
				} else if m != nil {
					text += " (Dateisystem: " + m.FSType + ")"
				}
				out = append(out, problem("btrfs", "btrfs.stats."+name, model.Warn, name+": nicht eingehängt oder kein Btrfs", text+".",
					"Fehlt das Dateisystem, sind die Daten darauf für Freigaben und Dienste nicht erreichbar.",
					"In der Weboberfläche unter Speicher nachsehen, ob "+name+" eingehängt ist. Wurde der Pfad absichtlich geändert, ihn in /etc/nasmelder/config.toml unter [checks.btrfs] mounts anpassen."))
				continue
			}
			if first, dup := seen[m.Dev]; dup {
				env.Debugf("Btrfs: %s übersprungen, gleiches Dateisystem (%s) wie %s", name, m.Dev, first)
				continue
			}
			seen[m.Dev] = name
			targets = append(targets, btrfsTarget{Name: name, Path: real, Dev: m.Dev})
		}
	}
	for _, t := range targets {
		if ctx.Err() != nil {
			break
		}
		out = append(out, c.checkOne(ctx, env, t)...)
	}
	return out
}

func (c *Btrfs) checkOne(ctx context.Context, env *Env, t btrfsTarget) []model.Result {
	var out []model.Result
	n, p := t.Name, t.Path
	o, err := env.Sys.Run(ctx, "btrfs", "device", "stats", p)
	switch {
	case err != nil:
		out = append(out, toolError("btrfs", "btrfs.stats."+n, "Btrfs "+n, err, "btrfs-progs"))
	case o.ExitCode != 0 && len(o.Stdout) == 0:
		out = append(out, problem("btrfs", "btrfs.stats."+n, model.Warn, n+": Fehlerzähler nicht lesbar",
			fmt.Sprintf("„btrfs device stats %s“ endete mit Code %d: %s", p, o.ExitCode, oneLine(o.Stderr)),
			"Lese- und Schreibfehler des Laufwerks würden nicht bemerkt.",
			"In der Weboberfläche unter Speicher nachsehen, ob "+n+" eingehängt ist."))
	default:
		out = append(out, EvaluateDeviceStats(n, ParseDeviceStats(o.Stdout)))
	}
	o, err = env.Sys.Run(ctx, "btrfs", "scrub", "status", p)
	switch {
	case err != nil:
		out = append(out, toolError("btrfs", "btrfs.scrub."+n, "Btrfs-Scrub "+n, err, "btrfs-progs"))
	case o.ExitCode != 0 && len(o.Stdout) == 0:
		out = append(out, problem("btrfs", "btrfs.scrub."+n, model.Warn, n+": Ergebnis des Scrubs nicht lesbar",
			fmt.Sprintf("„btrfs scrub status %s“ endete mit Code %d: %s", p, o.ExitCode, oneLine(o.Stderr)),
			"Ob der monatliche Lesetest Fehler gefunden hat, bleibt unbekannt.",
			"Auf der NAS „sudo btrfs scrub status "+n+"“ ausführen und die Meldung ansehen."))
	default:
		out = append(out, c.EvaluateScrub(n, ParseScrub(o.Stdout), env.Now))
	}
	for i := range out {
		if out[i].Level == model.Critical && strings.Contains(out[i].Action, "checksum error") {
			out[i].Log = journalSearch(ctx, env, "checksum error|csum failed", true)
		}
	}
	return out
}

// DevStat is one counter of `btrfs device stats`.
type DevStat struct {
	Device, Name string
	Value        int64
}

var devStatRe = regexp.MustCompile(`^\[(.+)\]\.(\w+)\s+(-?\d+)\s*$`)

// ParseDeviceStats parses the output of `btrfs device stats <mount>`.
func ParseDeviceStats(out []byte) []DevStat {
	var stats []DevStat
	for _, line := range strings.Split(string(out), "\n") {
		m := devStatRe.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		v, _ := strconv.ParseInt(m[3], 10, 64)
		stats = append(stats, DevStat{Device: m[1], Name: m[2], Value: v})
	}
	return stats
}

var devStatNames = map[string]string{
	"write_io_errs":   "Schreibfehler",
	"read_io_errs":    "Lesefehler",
	"flush_io_errs":   "Flush-Fehler",
	"corruption_errs": "Prüfsummenfehler",
	"generation_errs": "Generationsfehler",
}

// EvaluateDeviceStats reports every counter ≠ 0. Corruption and generation
// errors mean damaged data and are critical.
func EvaluateDeviceStats(point string, stats []DevStat) model.Result {
	key := "btrfs.stats." + point
	if len(stats) == 0 {
		return problem("btrfs", key, model.Warn, point+": Fehlerzähler nicht lesbar",
			"„btrfs device stats "+point+"“ hat keine Werte geliefert.",
			"Lese- und Schreibfehler des Laufwerks würden nicht bemerkt.",
			"In der Weboberfläche unter Speicher nachsehen, ob "+point+" eingehängt ist; sonst „sudo btrfs device stats "+point+"“ von Hand ausführen.")
	}
	lvl := model.OK
	var parts []string
	devs := map[string]bool{}
	for _, s := range stats {
		devs[s.Device] = true
		if s.Value == 0 {
			continue
		}
		name := devStatNames[s.Name]
		if name == "" {
			name = s.Name
		}
		parts = append(parts, fmt.Sprintf("%s %s auf %s", num(s.Value), name, s.Device))
		l := model.Warn
		if s.Name == "corruption_errs" || s.Name == "generation_errs" {
			l = model.Critical
		}
		if l > lvl {
			lvl = l
		}
	}
	if lvl == model.OK {
		return okResult("btrfs", key, point+": keine Lese- oder Schreibfehler",
			fmt.Sprintf("Alle Fehlerzähler von %s sind 0 (%d %s).", point, len(devs), plural(int64(len(devs)), "Gerät", "Geräte")))
	}
	text := fmt.Sprintf("Btrfs hat beim Zugriff auf %s Fehler gezählt: %s. Die Zähler laufen seit dem letzten Zurücksetzen, die Fehler können also auch älter sein.", point, strings.Join(parts, ", "))
	impact := "Lese- und Schreibfehler kommen vom Laufwerk, vom Kabel oder vom Controller. Häufen sie sich, gehen Daten verloren."
	action := "SMART-Werte des Laufwerks in der Weboberfläche ansehen und einen Scrub starten („sudo btrfs scrub start " + point + "“); der zeigt, ob Dateien betroffen sind. " +
		"Ist beides unauffällig, war es ein einmaliger Aussetzer (Kabel, Stromausfall): dann die Zähler mit „sudo btrfs device stats -z " + point + "“ zurücksetzen."
	if lvl == model.Critical {
		impact = "Prüfsummenfehler heißen: Gelesene Daten stimmen nicht mehr mit dem Gespeicherten überein. Mindestens eine Datei ist beschädigt, und eine Sicherung übernimmt den beschädigten Stand."
		action = "Die betroffenen Dateien nennt der Protokollauszug (Kernel-Meldungen „checksum error“ mit Pfad); sie aus der Sicherung zurückholen. Danach: " + action
	}
	return problem("btrfs", key, lvl, point+": "+strings.Join(parts, ", "), text, impact, action)
}

// Scrub is the parsed output of `btrfs scrub status`.
type Scrub struct {
	NoStats       bool
	Status        string // finished, running, aborted, interrupted
	Started       time.Time
	Duration      string
	ErrorSummary  string // "no errors found" or "csum=3 verify=1"
	Corrected     int64
	Uncorrectable int64
	Unverified    int64
}

// ParseScrub parses `btrfs scrub status` of btrfs-progs 6.x.
func ParseScrub(out []byte) Scrub {
	var s Scrub
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "no stats available" {
			s.NoStats = true
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch strings.TrimSpace(k) {
		case "Scrub started", "Scrub resumed":
			if t, err := time.ParseInLocation("Mon Jan 2 15:04:05 2006", strings.Join(strings.Fields(v), " "), time.Local); err == nil {
				s.Started = t
			}
		case "Status":
			s.Status = v
		case "Duration":
			s.Duration = v
		case "Error summary":
			s.ErrorSummary = v
		case "Corrected":
			s.Corrected, _ = strconv.ParseInt(v, 10, 64)
		case "Uncorrectable":
			s.Uncorrectable, _ = strconv.ParseInt(v, 10, 64)
		case "Unverified":
			s.Unverified, _ = strconv.ParseInt(v, 10, 64)
		}
	}
	return s
}

// EvaluateScrub judges the last scrub: errors, too old, aborted or never.
// "Never" and "aborted" are only Info: the monthly timer takes care of it.
func (c *Btrfs) EvaluateScrub(point string, s Scrub, now time.Time) model.Result {
	key := "btrfs.scrub." + point
	maxAge := span(c.Cfg.ScrubMaxAge.D())
	if s.NoStats || (s.Status == "" && s.Started.IsZero()) {
		return info("btrfs", key, point+": noch kein Scrub",
			"Der Lesetest (Scrub), der alle Daten auf "+point+" liest und mit den Prüfsummen vergleicht, ist hier noch nie gelaufen. "+
				"Das erledigt der monatliche Scrub-Timer von selbst. Gibt es auch "+maxAge+" später keinen Scrub, läuft der Timer nicht, und nasmelder warnt.")
	}
	ago := now.Sub(s.Started)
	startedText := "am " + when(s.Started) + " (vor " + age(ago) + ")"
	errText := ""
	if s.ErrorSummary != "" && s.ErrorSummary != "no errors found" {
		errText = fmt.Sprintf(" Fehlerarten: %s; repariert %s, nicht reparierbar %s.", s.ErrorSummary, num(s.Corrected), num(s.Uncorrectable))
	}
	switch {
	case s.Uncorrectable > 0:
		return problem("btrfs", key, model.Critical, fmt.Sprintf("%s: %s beschädigte Stellen gefunden", point, num(s.Uncorrectable)),
			"Der Scrub "+startedText+" hat Daten gefunden, die nicht mehr zu ihrer Prüfsumme passen und die Btrfs nicht reparieren konnte."+errText,
			"Die betroffenen Dateien sind beschädigt. Eine Sicherung übernimmt den beschädigten Stand, ältere Sicherungen haben noch den guten.",
			"Die betroffenen Dateien nennt der Protokollauszug (Kernel-Meldungen „checksum error“ mit Pfad); sie aus einer älteren Sicherung zurückholen. SMART-Werte des Laufwerks in der Weboberfläche ansehen.")
	case errText != "":
		return problem("btrfs", key, model.Warn, point+": Scrub hat Fehler repariert",
			"Der Scrub "+startedText+" hat Lesefehler gefunden und aus einer zweiten Kopie repariert."+errText,
			"Die Daten sind wieder in Ordnung. Lesefehler deuten aber oft auf ein Laufwerk hin, das nachlässt.",
			"SMART-Werte des Laufwerks in der Weboberfläche ansehen (defekte oder schwebende Sektoren?). Findet auch der nächste Scrub Fehler, das Laufwerk tauschen.")
	case s.Status == "running":
		return okResult("btrfs", key, point+": Scrub läuft", "Ein Scrub läuft seit "+when(s.Started)+".")
	case ago > c.Cfg.ScrubMaxAge.D():
		return problem("btrfs", key, model.Warn, point+": letzter Scrub vor "+age(ago),
			fmt.Sprintf("Der letzte Lesetest (Scrub) von %s war %s. Er sollte mindestens alle %s laufen, das macht normalerweise ein Timer von selbst.", point, startedText, maxAge),
			"Schleichende Lesefehler fallen sonst erst auf, wenn eine Datei gebraucht wird, und können unbemerkt in die Sicherung gelangen.",
			"Prüfen, ob der monatliche Timer aktiv ist („systemctl list-timers btrfs-scrub.timer“), und einmal von Hand starten: „sudo btrfs scrub start "+point+"“.")
	case s.Status == "aborted" || s.Status == "interrupted":
		return info("btrfs", key, point+": letzter Scrub unterbrochen",
			"Der Scrub "+startedText+" wurde nicht beendet, meist wegen eines Neustarts. Der nächste monatliche Lauf prüft wieder alles.")
	}
	text := "Letzter Scrub " + startedText + " ohne Fehler"
	if s.Duration != "" {
		text += ", Dauer " + s.Duration
	}
	return okResult("btrfs", key, point+": Scrub ohne Fehler", text+".")
}
