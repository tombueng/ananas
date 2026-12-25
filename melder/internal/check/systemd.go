package check

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"nasmelder/internal/config"
	"nasmelder/internal/model"
	"nasmelder/internal/sys"
)

// Systemd reports failed units and required units that are not running.
type Systemd struct{ Cfg config.Systemd }

func (*Systemd) Name() string { return "systemd" }

// FailedUnit is one entry of `systemctl --failed --output=json`.
type FailedUnit struct {
	Unit        string `json:"unit"`
	Load        string `json:"load"`
	Active      string `json:"active"`
	Sub         string `json:"sub"`
	Description string `json:"description"`
}

// ParseFailed parses `systemctl --failed --output=json`.
func ParseFailed(out []byte) ([]FailedUnit, error) {
	var units []FailedUnit
	if err := json.Unmarshal(out, &units); err != nil {
		return nil, fmt.Errorf("systemctl output not readable: %w", err)
	}
	return units, nil
}

// UnitProps is one block of `systemctl show`.
type UnitProps map[string]string

// ParseShow parses the blank-line separated blocks of `systemctl show`
// (one block per unit, in argument order).
func ParseShow(out []byte) []UnitProps {
	var blocks []UnitProps
	cur := UnitProps{}
	flush := func() {
		if len(cur) > 0 {
			blocks = append(blocks, cur)
			cur = UnitProps{}
		}
	}
	for _, line := range strings.Split(string(out), "\n") {
		if strings.TrimSpace(line) == "" {
			flush()
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok {
			cur[k] = v
		}
	}
	flush()
	return blocks
}

// unitName adds ".service" to names without a unit type suffix.
func unitName(u string) string {
	for _, suf := range []string{".service", ".socket", ".timer", ".mount", ".target", ".path", ".scope", ".slice", ".automount", ".swap", ".device"} {
		if strings.HasSuffix(u, suf) {
			return u
		}
	}
	return u + ".service"
}

func (c *Systemd) Run(ctx context.Context, env *Env) []model.Result {
	var out []model.Result
	must := map[string]bool{}
	for _, u := range c.Cfg.MustRun {
		must[unitName(u)] = true
	}

	// Required units.
	if len(c.Cfg.MustRun) > 0 {
		names := make([]string, len(c.Cfg.MustRun))
		for i, u := range c.Cfg.MustRun {
			names[i] = unitName(u)
		}
		args := append([]string{"show", "--no-pager", "--property=Id,LoadState,ActiveState,SubState,TriggeredBy,Result"}, names...)
		o, err := env.Sys.Run(ctx, "systemctl", args...)
		if err != nil {
			return append(keepAll("systemd", "systemd."), toolError("systemd", "systemd", "systemd", err, "systemd"))
		}
		blocks := ParseShow(o.Stdout)
		if len(blocks) != len(names) {
			out = append(out, problem("systemd", "systemd.show", model.Warn, "Dienste: Zustand nicht lesbar",
				fmt.Sprintf("„systemctl show“ lieferte %d statt %d Einträge. %s", len(blocks), len(names), oneLine(o.Stderr)), impactBlind, actionManual))
		} else {
			// Socket-activated units may be inactive while their socket waits.
			var triggers []string
			for _, b := range blocks {
				if b["ActiveState"] != "active" {
					triggers = append(triggers, strings.Fields(b["TriggeredBy"])...)
				}
			}
			active := map[string]bool{}
			if len(triggers) > 0 {
				args := append([]string{"show", "--no-pager", "--property=Id,ActiveState"}, triggers...)
				if o2, err := env.Sys.Run(ctx, "systemctl", args...); err == nil {
					for _, b := range ParseShow(o2.Stdout) {
						if b["ActiveState"] == "active" {
							active[b["Id"]] = true
						}
					}
				}
			}
			for i, b := range blocks {
				r := EvaluateUnit(names[i], b, active)
				if r.Level > model.OK && b["LoadState"] != "not-found" {
					r.Log = unitLog(ctx, env, names[i])
				}
				out = append(out, r)
			}
		}
	}

	// Failed units.
	o, err := env.Sys.Run(ctx, "systemctl", "--failed", "--output=json", "--no-pager")
	if err != nil {
		return append(append(out, keepAll("systemd", "systemd.failed.")...), toolError("systemd", "systemd.failed", "systemd", err, "systemd"))
	}
	failed, err := ParseFailed(o.Stdout)
	if err != nil {
		return append(append(out, keepAll("systemd", "systemd.failed.")...), problem("systemd", "systemd.failed", model.Warn, "Dienste: Liste nicht lesbar",
			"Die Liste der fehlgeschlagenen Dienste war nicht lesbar: "+err.Error(), impactBlind, actionManual))
	}
	n := 0
	for _, f := range failed {
		if must[f.Unit] || contains(c.Cfg.IgnoreFailed, f.Unit) {
			continue
		}
		n++
		out = append(out, failedUnit(ctx, env, f))
	}
	if n == 0 {
		out = append(out, okResult("systemd", "systemd.failed", "Keine fehlgeschlagenen Units", "systemctl --failed meldet keine Units."))
	}
	return out
}

// EvaluateUnit judges one required unit.
func EvaluateUnit(name string, p UnitProps, activeTriggers map[string]bool) model.Result {
	key := "systemd.unit." + name
	state := p["ActiveState"]
	sub := p["SubState"]
	if p["LoadState"] == "not-found" {
		return problem("systemd", key, model.Warn, "Dienst "+name+" nicht installiert",
			fmt.Sprintf("Der Dienst %s soll laufen, ist auf diesem System aber nicht installiert.", name),
			serviceImpact(name),
			"Paket nachinstallieren. Wurde der Dienst absichtlich entfernt, ihn in /etc/nasmelder/config.toml unter [checks.systemd] must_run austragen.")
	}
	if state == "active" {
		return okResult("systemd", key, "Dienst "+name+" läuft", fmt.Sprintf("%s ist aktiv (%s).", name, sub))
	}
	for _, t := range strings.Fields(p["TriggeredBy"]) {
		if activeTriggers[t] {
			return okResult("systemd", key, "Dienst "+name+" bereit",
				fmt.Sprintf("%s läuft gerade nicht, wird aber bei Bedarf über %s gestartet.", name, t))
		}
	}
	text := fmt.Sprintf("Der Dienst %s soll laufen, ist aber „%s/%s“", name, state, sub)
	if r := p["Result"]; r != "" && r != "success" {
		text += " (Ergebnis: " + r + ")"
	}
	return problem("systemd", key, model.Critical, "Dienst "+name+" läuft nicht", text+".", serviceImpact(name),
		fmt.Sprintf("Den Grund nennt der Protokollauszug. Ist er behoben: „sudo systemctl restart %s“.", name))
}

// serviceImpacts says what users notice when a well-known service is down.
var serviceImpacts = map[string]string{
	"smbd":     "Die Freigaben sind vom Netzwerk aus nicht erreichbar.",
	"nmbd":     "Windows-Rechner finden die NAS nicht mehr über ihren Namen in der Netzwerkumgebung.",
	"ssh":      "Anmelden per SSH ist nicht möglich.",
	"sshd":     "Anmelden per SSH ist nicht möglich.",
	"docker":   "Alle Dienste in Containern sind aus.",
	"libvirtd": "VMs lassen sich nicht starten oder steuern.",
	"nginx":    "Die Webseiten hinter nginx (Weboberfläche, Weiterleitungen) sind nicht erreichbar.",
	"chrony":   "Die Uhrzeit wird nicht mehr abgeglichen; Geräte, die die NAS als Zeitserver nutzen, bekommen keine Zeit.",
	"cron":     "Regelmäßige Aufgaben laufen nicht.",
}

// serviceImpact returns the impact text for a service name like "smbd" or
// "smbd.service".
func serviceImpact(name string) string {
	if t, ok := serviceImpacts[strings.TrimSuffix(name, ".service")]; ok {
		return t
	}
	return "Was dieser Dienst bereitstellt, steht nicht zur Verfügung."
}

// failedUnit describes one failed unit in plain words, with when and why it
// failed and the last lines of its log (fetched here, not left to the user).
func failedUnit(ctx context.Context, env *Env, f FailedUnit) model.Result {
	key := "systemd.failed." + f.Unit
	p := UnitProps{}
	if o, err := env.Sys.Run(ctx, "systemctl", "show", "--no-pager",
		"--property=Id,Description,Result,ExecMainCode,ExecMainStatus,InactiveEnterTimestamp,Transient", f.Unit); err == nil {
		if bs := ParseShow(o.Stdout); len(bs) == 1 {
			p = bs[0]
		}
	}
	desc := f.Description
	if desc == "" {
		desc = p["Description"]
	}
	at := ""
	if t := strings.TrimSpace(p["InactiveEnterTimestamp"]); t != "" && t != "n/a" {
		at = " am " + t
	}
	reason := failReason(p["Result"], p["ExecMainCode"], p["ExecMainStatus"])
	log := unitLog(ctx, env, f.Unit)

	// one-off command (systemd-run): no service, nothing stopped working
	if cmd, ok := strings.CutPrefix(desc, "[systemd-run] "); ok || (p["Transient"] == "yes" && strings.HasPrefix(f.Unit, "run-")) {
		if cmd == "" {
			cmd = desc
		}
		r := info("systemd", key, "Einmaliger Befehl fehlgeschlagen: "+short(commandName(cmd), 60),
			fmt.Sprintf("Der Befehl „%s“ wurde mit systemd-run einmalig gestartet (von Hand oder von einem Werkzeug, Kennung %s) und ist%s mit Fehler beendet: %s. Das ist kein dauerhafter Dienst; der Rest der NAS ist davon nicht betroffen. Der Eintrag verschwindet mit „sudo systemctl reset-failed %s“ oder beim nächsten Neustart.",
				short(cmd, 200), f.Unit, at, reason, f.Unit))
		r.Log = log
		return r
	}

	name := f.Unit
	if desc != "" && desc != f.Unit {
		name = desc
	}
	title := fmt.Sprintf("Dienst „%s“ fehlgeschlagen", short(name, 70))
	text := fmt.Sprintf("Der Systemdienst „%s“ (%s) ist%s mit Fehler beendet: %s.", name, f.Unit, at, reason)
	r := problem("systemd", key, model.Warn, title, text,
		"Was dieser Dienst erledigen soll, ist nicht geschehen. Die Meldung bleibt stehen, bis der Dienst wieder erfolgreich läuft oder jemand sie zurücksetzt.",
		fmt.Sprintf("Den Grund nennt der Protokollauszug. Ist er behoben oder war es einmalig: „sudo systemctl reset-failed %s“; sonst die Ursache beheben und „sudo systemctl restart %s“.", f.Unit, f.Unit))
	r.Log = log
	return r
}

// journalSuche returns the last journal lines of this boot that match the
// pattern (case-insensitive); kernel restricts the search to kernel messages.
func journalSearch(ctx context.Context, env *Env, muster string, kernel bool) string {
	args := []string{"--no-pager", "--quiet", "-b", "-n", "12", "-o", "short-iso", "--case-sensitive=false", "--grep=" + muster}
	if kernel {
		args = append(args, "-k")
	}
	return logLines(env.Sys.Run(ctx, "journalctl", args...))
}

// unitLog returns the last lines of the unit's log in this boot.
func unitLog(ctx context.Context, env *Env, unit string) string {
	return logLines(env.Sys.Run(ctx, "journalctl", "--no-pager", "--quiet", "-b", "-n", "12", "-o", "short-iso", "-u", unit))
}

func logLines(o sys.Output, err error) string {
	if err != nil {
		return ""
	}
	var lines []string
	for _, l := range strings.Split(strings.TrimRight(string(o.Stdout), "\n"), "\n") {
		if l = strings.TrimRight(l, " \r"); l != "" {
			lines = append(lines, short(ohneHost(l), 240))
		}
	}
	return strings.Join(lines, "\n")
}

// ohneHost shortens "2026-11-30T22:32:35+01:00 host prog[1]: msg" to
// "2026-11-30 22:32:35 prog[1]: msg".
func ohneHost(l string) string {
	f := strings.SplitN(l, " ", 3)
	if len(f) != 3 || len(f[0]) < 19 || f[0][10] != 'T' {
		return l
	}
	return f[0][:10] + " " + f[0][11:19] + " " + f[2]
}

// failReason explains systemd's Result in words.
func failReason(result, code, status string) string {
	switch result {
	case "exit-code":
		if status != "" && status != "0" {
			return "Das Programm meldete Fehlercode " + status
		}
		return "Das Programm meldete einen Fehler"
	case "signal":
		return "Das Programm wurde von außen beendet (Signal " + status + ")"
	case "core-dump":
		return "Das Programm ist abgestürzt (Signal " + status + ")"
	case "timeout":
		return "Das Programm brauchte zu lange und wurde abgebrochen"
	case "watchdog":
		return "Das Programm hat nicht mehr reagiert (Watchdog)"
	case "start-limit-hit":
		return "Der Dienst ist zu oft hintereinander gescheitert; systemd versucht es nicht mehr"
	case "resources":
		return "Der Dienst ließ sich gar nicht starten (fehlende Datei, Verzeichnis oder Benutzer)"
	case "oom-kill":
		return "Das Programm wurde wegen Speichermangels beendet"
	case "exec-condition", "condition":
		return "Eine Startbedingung war nicht erfüllt"
	case "":
		return "Grund unbekannt"
	}
	return "Ergebnis „" + result + "“"
}

// befehlsName: the program of a command line, without its directory.
func commandName(cmd string) string {
	f := strings.Fields(cmd)
	if len(f) == 0 {
		return cmd
	}
	prog := f[0]
	if i := strings.LastIndex(prog, "/"); i >= 0 {
		prog = prog[i+1:]
	}
	if len(f) > 1 {
		return prog + " " + strings.Join(f[1:], " ")
	}
	return prog
}

func short(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}
