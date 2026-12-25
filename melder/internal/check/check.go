// Package check contains the individual checks. Every check reads the machine
// only through sys.System and returns one model.Result per item (drive, mount
// point, unit, …). Problems carry a German text that says what is going on
// and what to do.
package check

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"nasmelder/internal/config"
	"nasmelder/internal/model"
	"nasmelder/internal/sys"
)

// Env is passed to every check run.
type Env struct {
	Sys sys.System
	Now time.Time
	// Act allows checks to repair (restart a stuck container). Only the
	// service sets it; "nasmelder check" just looks.
	Act bool
	// Memory is persisted between runs (state.json). Checks store small
	// JSON documents under their own name, e.g. the apt result cache.
	Memory map[string]json.RawMessage
	// Debug receives diagnostic messages (nil = discard); enabled with
	// --debug.
	Debug func(format string, a ...any)
}

// Debugf writes a diagnostic message if debugging is enabled.
func (e *Env) Debugf(format string, a ...any) {
	if e.Debug != nil {
		e.Debug(format, a...)
	}
}

// Load decodes the memory of a check into v (no error if absent).
func (e *Env) Load(name string, v any) {
	if raw, ok := e.Memory[name]; ok {
		_ = json.Unmarshal(raw, v)
	}
}

// Store saves v as the memory of a check.
func (e *Env) Store(name string, v any) {
	raw, err := json.Marshal(v)
	if err != nil {
		return
	}
	if e.Memory == nil {
		e.Memory = map[string]json.RawMessage{}
	}
	e.Memory[name] = raw
}

// Check is one kind of check.
type Check interface {
	Name() string
	Run(ctx context.Context, env *Env) []model.Result
}

// Labels are the German names of the checks (for output and the portal).
var Labels = map[string]string{
	"smart":         "Laufwerke (SMART)",
	"filesystem":    "Füllstand",
	"btrfs":         "Btrfs",
	"systemd":       "Dienste",
	"snapshots":     "Snapshots",
	"hardware":      "Hardware",
	"updates":       "Updates",
	"docker":        "Container",
	"vms":           "VMs",
	"logins":        "Anmeldungen",
	"certificates":  "Zertifikate",
	"backup":        "Sicherung",
	"restore_test":  "Wiederherstellungsprobe",
	"app_dump":      "App-Dumps",
	"port_forwards": "Portfreigaben",
	"start":         "Start der NAS",
	"nasmelder":     "nasmelder",
}

// Order is the display order of the checks.
var Order = []string{"start", "smart", "filesystem", "btrfs", "systemd", "snapshots", "hardware",
	"updates", "docker", "vms", "logins", "certificates", "backup", "restore_test", "app_dump", "port_forwards", "nasmelder"}

// FromConfig returns the enabled checks in display order.
func FromConfig(c config.Checks) []Check {
	var out []Check
	add := func(on bool, ch Check) {
		if on {
			out = append(out, ch)
		}
	}
	add(c.Start.Enabled, &Start{})
	add(c.Smart.Enabled, &Smart{Cfg: c.Smart})
	add(c.Filesystem.Enabled, &Filesystem{Cfg: c.Filesystem})
	add(c.Btrfs.Enabled, &Btrfs{Cfg: c.Btrfs, Prefer: c.Filesystem.Mounts})
	add(c.Systemd.Enabled, &Systemd{Cfg: c.Systemd})
	add(c.Snapshots.Enabled, &Snapshots{Cfg: c.Snapshots})
	add(c.Hardware.Enabled, &Hardware{Cfg: c.Hardware})
	add(c.Updates.Enabled, &Updates{Cfg: c.Updates})
	add(c.Docker.Enabled, &Docker{Cfg: c.Docker})
	add(c.VMs.Enabled, &VMs{Cfg: c.VMs})
	add(c.Logins.Enabled, &Logins{Cfg: c.Logins})
	add(c.Certs.Enabled, &Certs{Cfg: c.Certs})
	add(c.Backup.Enabled, &Backup{Cfg: c.Backup})
	add(c.RestoreTest.Enabled, &RestoreTest{Cfg: c.RestoreTest, Jobs: RestoreJobs(c.Backup)})
	add(c.AppDump.Enabled, &AppDump{Cfg: c.AppDump})
	add(c.PortForwards.Enabled, &PortForwards{Cfg: c.PortForwards})
	add(c.ClientBackup.Enabled, &ClientBackup{Cfg: c.ClientBackup})
	add(c.HAUpdate.Enabled, &HAUpdate{Cfg: c.HAUpdate})
	add(c.Raid.Enabled, &Raid{Cfg: c.Raid})
	add(c.Quotas.Enabled, &Quotas{Cfg: c.Quotas})
	add(c.Power.Enabled, &Power{Cfg: c.Power})
	return out
}

// ---- helpers for building results ----

// problem builds a result that needs the user: what is going on (text), why
// it matters (impact) and what to do (action).
func problem(check, key string, lvl model.Level, title, text, impact, action string) model.Result {
	return model.Result{Check: check, Key: key, Level: lvl, Title: title, Text: text, Impact: impact, Action: action}
}

// info builds a result the user may want to know about but need not act on.
func info(check, key, title, text string) model.Result {
	return model.Result{Check: check, Key: key, Level: model.Info, Title: title, Text: text}
}

func okResult(check, key, title, text string) model.Result {
	return model.Result{Check: check, Key: key, Level: model.OK, Title: title, Text: text}
}

// keepAll returns results that keep the previous state of every entry whose
// key starts with one of the prefixes (the key gets a trailing "*"). Checks
// use this when they cannot measure (service down, socket unreachable), so
// that open problems are not reported as solved. Such results never create
// new entries.
func keepAll(check string, prefixes ...string) []model.Result {
	out := make([]model.Result, len(prefixes))
	for i, p := range prefixes {
		out[i] = model.Result{Check: check, Key: strings.TrimSuffix(p, "*") + "*", Keep: true}
	}
	return out
}

// actionManual is the generic advice when a check cannot read its data.
const actionManual = "Auf der NAS „sudo nasmelder check“ ausführen; die Ausgabe zeigt, woran es liegt."

// impactBlind is the generic impact when a check cannot run.
const impactBlind = "Diese Prüfung läuft nicht; Probleme in diesem Bereich bleiben unbemerkt."

// toolError turns a failed command into a warning. Missing programs get an
// installation hint.
func toolError(check, key, what string, err error, pkg string) model.Result {
	if errors.Is(err, sys.ErrNotFound) {
		return problem(check, key, model.Warn, what+": Programm fehlt",
			fmt.Sprintf("Für diese Prüfung fehlt ein Programm (%v).", err), impactBlind,
			fmt.Sprintf("Paket nachinstallieren: „sudo apt install %s“. Wird die Prüfung nicht gebraucht, sie in /etc/nasmelder/config.toml abschalten.", pkg))
	}
	return problem(check, key, model.Warn, what+": Prüfung fehlgeschlagen",
		fmt.Sprintf("Die Prüfung ließ sich nicht ausführen: %v.", err), impactBlind, actionManual)
}

// finding is one observation about an item; several findings are merged into
// one result.
type finding struct {
	level  model.Level
	short  string // for the title
	text   string // sentence for the details
	impact string // why it matters
	action string
	// group: findings of one group share impact and action; the first
	// (most serious) of the group is used. Empty = own group.
	group string
}

// merge combines findings into one result: title = prefix + short texts of
// all problems, text = intro + all sentences, impact and action = those of
// the worst level, one per group. Without problems the OK title and intro
// are used.
func merge(check, key, prefix, intro string, fs []finding) model.Result {
	worst := model.OK
	for _, f := range fs {
		if f.level > worst {
			worst = f.level
		}
	}
	if worst == model.OK {
		return okResult(check, key, prefix+"in Ordnung", intro)
	}
	sort.SliceStable(fs, func(i, j int) bool { return fs[i].level > fs[j].level })
	var shorts, texts, impacts, actions []string
	seen := map[string]bool{}
	for _, f := range fs {
		if f.level == model.OK {
			continue
		}
		shorts = append(shorts, f.short)
		texts = append(texts, f.text)
		if f.level != worst || (f.group != "" && seen["g"+f.group]) {
			continue
		}
		if f.group != "" {
			seen["g"+f.group] = true
		}
		if f.impact != "" && !seen["i"+f.impact] {
			seen["i"+f.impact] = true
			impacts = append(impacts, f.impact)
		}
		if f.action != "" && !seen["a"+f.action] {
			seen["a"+f.action] = true
			actions = append(actions, f.action)
		}
	}
	text := strings.Join(texts, " ")
	if intro != "" {
		text = intro + " " + text
	}
	return problem(check, key, worst, prefix+strings.Join(shorts, ", "), text, strings.Join(impacts, " "), strings.Join(actions, " "))
}

// thresholds returns the level for value v against warn/crit (0 = disabled).
func thresholds[T int64 | float64](v, warn, crit T) model.Level {
	switch {
	case crit > 0 && v >= crit:
		return model.Critical
	case warn > 0 && v >= warn:
		return model.Warn
	}
	return model.OK
}

// ---- German formatting ----

// num formats an integer with German thousands separators (23.961).
func num(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(c)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

// dec formats a float with a German decimal comma and the given precision.
func dec(f float64, prec int) string {
	return strings.Replace(strconv.FormatFloat(f, 'f', prec, 64), ".", ",", 1)
}

// age formats a duration roughly in German ("3 Std. 20 Min.", "12 Tagen").
func age(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d s", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%d Min.", int(d.Minutes()))
	case d < 48*time.Hour:
		h := int(d.Hours())
		m := int(d.Minutes()) % 60
		if m == 0 || h >= 10 {
			return fmt.Sprintf("%d Std.", h)
		}
		return fmt.Sprintf("%d Std. %d Min.", h, m)
	}
	return fmt.Sprintf("%d Tagen", int(d.Hours()/24))
}

// span formats a configured duration in German words ("3 Stunden",
// "40 Tage", "90 Minuten").
func span(d time.Duration) string {
	switch {
	case d%(24*time.Hour) == 0 && d >= 24*time.Hour:
		n := int64(d / (24 * time.Hour))
		return fmt.Sprintf("%d %s", n, plural(n, "Tag", "Tage"))
	case d%time.Hour == 0 && d >= time.Hour:
		n := int64(d / time.Hour)
		return fmt.Sprintf("%d %s", n, plural(n, "Stunde", "Stunden"))
	case d%time.Minute == 0 && d >= time.Minute:
		n := int64(d / time.Minute)
		return fmt.Sprintf("%d %s", n, plural(n, "Minute", "Minuten"))
	}
	return d.String()
}

// when formats a time as "28.11.2026 10:05".
func when(t time.Time) string { return t.Local().Format("02.01.2006 15:04") }

// plural picks the singular or plural form.
func plural(n int64, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// oneLine collapses whitespace and line breaks (multi-line stderr).
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// keyPart makes a value usable inside a key (no spaces).
func keyPart(s string) string {
	return strings.Map(func(r rune) rune {
		if r == ' ' || r == '\t' || r == '\n' {
			return '_'
		}
		return r
	}, s)
}
