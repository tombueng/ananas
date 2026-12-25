package check

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"sort"
	"strings"
	"time"

	"nasmelder/internal/config"
	"nasmelder/internal/model"
)

// Updates simulates `apt-get dist-upgrade` (at most once per interval) and
// checks /run/reboot-required and the age of the package lists.
type Updates struct{ Cfg config.Updates }

func (*Updates) Name() string { return "updates" }

// aptMemory is the cached apt result (persisted in state.json).
type aptMemory struct {
	LastRun       time.Time `json:"last_run"`
	Error         string    `json:"error,omitempty"`
	Upgrades      []string  `json:"upgrades"`
	Security      []string  `json:"security"`
	Removals      int       `json:"removals,omitempty"`
	SecuritySince time.Time `json:"security_since,omitzero"`
}

// AptResult is the parsed output of `apt-get -s dist-upgrade`.
type AptResult struct {
	Upgrades []string // all packages to install or upgrade
	Security []string // those coming from a *-security suite
	Removals int
}

var instRe = regexp.MustCompile(`^Inst (\S+) (?:\[[^\]]*\] )?\((\S+) ([^)]*)\)`)

// ParseApt parses `apt-get -s dist-upgrade` output (LC_ALL=C).
func ParseApt(out []byte) AptResult {
	var r AptResult
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(line, "Remv ") {
			r.Removals++
			continue
		}
		m := instRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		r.Upgrades = append(r.Upgrades, m[1])
		// m[3] is e.g. "Debian-Security:13/stable-security [amd64]" or
		// "Debian:13.2/stable, Debian-Security:13/stable-security [amd64]".
		for _, src := range strings.Split(m[3], ",") {
			src = strings.TrimSpace(src)
			if i := strings.IndexByte(src, ' '); i > 0 {
				src = src[:i]
			}
			if strings.HasSuffix(src, "-security") {
				r.Security = append(r.Security, m[1])
				break
			}
		}
	}
	return r
}

// aptArgs is the simulation command line.
var aptArgs = []string{"-s", "-q", "-o", "Debug::NoLocking=true", "dist-upgrade"}

func (c *Updates) Run(ctx context.Context, env *Env) []model.Result {
	var mem aptMemory
	env.Load("updates", &mem)
	since := env.Now.Sub(mem.LastRun)
	due := mem.LastRun.IsZero() || since >= c.Cfg.Interval.D() || since < 0 ||
		(mem.Error != "" && since >= time.Hour) ||
		c.aptChanged(env, mem.LastRun)
	if due {
		o, err := env.Sys.Run(ctx, "apt-get", aptArgs...)
		mem.LastRun = env.Now
		switch {
		case err != nil:
			mem.Error = err.Error()
		case o.ExitCode != 0:
			msg := oneLine(o.Stderr)
			if msg == "" {
				msg = oneLine(string(o.Stdout))
			}
			if len(msg) > 300 {
				msg = msg[:300] + " …"
			}
			mem.Error = fmt.Sprintf("apt-get endete mit Code %d: %s", o.ExitCode, msg)
		default:
			r := ParseApt(o.Stdout)
			mem.Error = ""
			mem.Upgrades, mem.Security, mem.Removals = r.Upgrades, r.Security, r.Removals
		}
		if len(mem.Security) == 0 {
			mem.SecuritySince = time.Time{}
		} else if mem.SecuritySince.IsZero() {
			mem.SecuritySince = env.Now
		}
		env.Store("updates", mem)
	}
	res := c.evaluate(mem, env.Now)
	if res.Level >= model.Warn && len(mem.Security) > 0 {
		res.Text += unattendedExcerpt(env)
	}
	out := []model.Result{res}
	out = append(out, c.reboot(env))
	if r, ok := c.lists(env); ok {
		out = append(out, r)
	}
	return out
}

const unattendedLog = "/var/log/unattended-upgrades/unattended-upgrades.log"

// unattendedExcerpt returns the last meaningful lines of the unattended-upgrades
// log so that a warning mail explains by itself why nothing was installed.
func unattendedExcerpt(env *Env) string {
	b, err := env.Sys.ReadFile(unattendedLog)
	if err != nil {
		return " Das Protokoll von unattended-upgrades war nicht lesbar (" + unattendedLog + ")."
	}
	if len(b) > 16384 {
		b = b[len(b)-16384:]
	}
	var keep []string
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		switch {
		case l == "", strings.Contains(l, "Erlaubte Ursprünge"), strings.Contains(l, "Allowed origins"),
			strings.Contains(l, "Anfangsnegativliste"), strings.Contains(l, "Initial blacklist"),
			strings.Contains(l, "Initial whitelist"), strings.Contains(l, "Akkustrom"), strings.Contains(l, "battery"):
			continue
		}
		if len(l) > 200 {
			l = l[:200] + " …"
		}
		keep = append(keep, l)
	}
	if len(keep) == 0 {
		return " Im Protokoll von unattended-upgrades steht seit der letzten Rotation nichts Auswertbares; der Dienst hat vermutlich seit Tagen nichts getan."
	}
	if len(keep) > 6 {
		keep = keep[len(keep)-6:]
	}
	return " Letzte Zeilen aus " + unattendedLog + ": " + strings.Join(keep, " | ")
}

// aptChanged: dpkg installed something or apt fetched new package lists since the
// cached simulation, so the cached list of pending updates may be obsolete
// (a warning must go away soon after the update was installed, not after the interval).
func (c *Updates) aptChanged(env *Env, last time.Time) bool {
	for _, p := range []string{"/var/lib/dpkg/status", "/var/lib/apt/periodic/update-success-stamp"} {
		if st, err := env.Sys.Stat(p); err == nil && st.ModTime().After(last) {
			return true
		}
	}
	return false
}

func listPkgs(p []string, max int) string {
	s := append([]string(nil), p...)
	sort.Strings(s)
	if len(s) > max {
		return strings.Join(s[:max], ", ") + fmt.Sprintf(" und %d weitere", len(s)-max)
	}
	return strings.Join(s, ", ")
}

func (c *Updates) evaluate(mem aptMemory, now time.Time) model.Result {
	checked := " Geprüft am " + when(mem.LastRun) + "."
	if mem.Error != "" {
		return problem("updates", "updates", model.Warn, "Update-Prüfung schlägt fehl",
			"„apt-get -s dist-upgrade“ ist fehlgeschlagen: "+mem.Error+"."+checked,
			"Ob Sicherheitsupdates fehlen, ist unbekannt.",
			"Auf der NAS „sudo apt-get update“ ausführen; die Meldung zeigt meist, welche Paketquelle nicht erreichbar ist.")
	}
	n, s := len(mem.Upgrades), len(mem.Security)
	if n == 0 {
		return okResult("updates", "updates", "System aktuell", "Es stehen keine Updates an."+checked)
	}
	text := fmt.Sprintf("%d %s verfügbar: %s.", n, plural(int64(n), "Update", "Updates"), listPkgs(mem.Upgrades, 15))
	if mem.Removals > 0 {
		text += fmt.Sprintf(" Dabei würden %d Pakete entfernt.", mem.Removals)
	}
	if s > 0 {
		text += fmt.Sprintf(" Davon %d %s: %s, offen seit %s.", s, plural(int64(s), "Sicherheitsupdate", "Sicherheitsupdates"),
			listPkgs(mem.Security, 15), when(mem.SecuritySince))
		if now.Sub(mem.SecuritySince) >= c.Cfg.SecurityGrace.D() {
			return problem("updates", "updates", model.Warn,
				fmt.Sprintf("%d %s seit %s nicht eingespielt", s, plural(int64(s), "Sicherheitsupdate", "Sicherheitsupdates"), age(now.Sub(mem.SecuritySince))),
				text+checked,
				"Bekannte Sicherheitslücken in diesen Paketen bleiben offen.",
				"Meist nichts: unattended-upgrades spielt Sicherheitsupdates von selbst ein, die Meldung verschwindet dann beim nächsten Lauf. Steht sie nach einem Tag noch, hier einspielen: „sudo apt update && sudo apt full-upgrade“. Die Gründe stehen in den Protokollzeilen oben.")
		}
	}
	title := fmt.Sprintf("%d %s verfügbar", n, plural(int64(n), "Update", "Updates"))
	if s > 0 {
		title += fmt.Sprintf(" (%d Sicherheit)", s)
	}
	return info("updates", "updates", title, text+checked+" Sicherheitsupdates spielt unattended-upgrades selbst ein, der Rest kann bei Gelegenheit folgen („sudo apt full-upgrade“).")
}

func (c *Updates) reboot(env *Env) model.Result {
	st, err := env.Sys.Stat("/run/reboot-required")
	if err != nil {
		return okResult("updates", "updates.reboot", "Kein Neustart nötig", "/run/reboot-required ist nicht vorhanden.")
	}
	pkgs := ""
	if b, err := env.Sys.ReadFile("/run/reboot-required.pkgs"); err == nil {
		var list []string
		seen := map[string]bool{}
		for _, l := range strings.Fields(string(b)) {
			if !seen[l] {
				seen[l] = true
				list = append(list, l)
			}
		}
		if len(list) > 0 {
			pkgs = " Auslöser: " + listPkgs(list, 10) + "."
		}
	}
	ago := env.Now.Sub(st.ModTime())
	text := fmt.Sprintf("Ein Update verlangt einen Neustart (seit %s, vor %s).%s", when(st.ModTime()), age(ago), pkgs)
	if c.Cfg.RebootWarnAfter.D() > 0 && ago >= c.Cfg.RebootWarnAfter.D() {
		return problem("updates", "updates.reboot", model.Warn, "Neustart seit "+age(ago)+" ausstehend", text,
			"Bis zum Neustart laufen die alten Programmversionen weiter; Sicherheitskorrekturen etwa im Kernel wirken erst danach.",
			"Zu einem ruhigen Zeitpunkt neu starten (Weboberfläche oder „sudo systemctl reboot“).")
	}
	later := ""
	if c.Cfg.RebootWarnAfter.D() > 0 {
		later = " Dauert es länger als " + span(c.Cfg.RebootWarnAfter.D()) + ", meldet nasmelder sich."
	}
	return info("updates", "updates.reboot", "Neustart bei Gelegenheit", text+" Ein Neustart kann warten, bis es passt."+later)
}

// lists judges when `apt update` last ran: newest of the apt.systemd.daily
// stamps, the lists directory and its Release files.
func (c *Updates) lists(env *Env) (model.Result, bool) {
	if c.Cfg.ListsMaxAge.D() <= 0 {
		return model.Result{}, false
	}
	var newest time.Time
	consider := func(p string) {
		if st, err := env.Sys.Stat(p); err == nil && st.ModTime().After(newest) {
			newest = st.ModTime()
		}
	}
	consider("/var/lib/apt/periodic/update-success-stamp")
	consider("/var/lib/apt/periodic/update-stamp")
	consider("/var/lib/apt/lists")
	entries, err := env.Sys.ReadDir("/var/lib/apt/lists")
	if err != nil && errors.Is(err, fs.ErrNotExist) {
		return model.Result{}, false // not a Debian system
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), "Release") {
			if info, err := e.Info(); err == nil && info.ModTime().After(newest) {
				newest = info.ModTime()
			}
		}
	}
	if newest.IsZero() {
		return model.Result{}, false
	}
	ago := env.Now.Sub(newest)
	if ago > c.Cfg.ListsMaxAge.D() {
		return problem("updates", "updates.lists", model.Warn, "Paketlisten seit "+age(ago)+" nicht aktualisiert",
			fmt.Sprintf("Die Liste der verfügbaren Pakete wurde zuletzt am %s aktualisiert; normalerweise geschieht das täglich.", when(newest)),
			"Neue Sicherheitsupdates werden weder erkannt noch eingespielt.",
			"Auf der NAS „sudo apt-get update“ ausführen; die Meldung zeigt, ob Netzwerk, DNS oder eine Paketquelle schuld ist. Danach prüfen, ob der Timer läuft: „systemctl status apt-daily.timer“."), true
	}
	return okResult("updates", "updates.lists", "Paketlisten aktuell", "Letzte Aktualisierung der Paketlisten: "+when(newest)+"."), true
}
