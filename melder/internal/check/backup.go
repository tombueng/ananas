package check

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"nasmelder/internal/config"
	"nasmelder/internal/model"
)

// Backup checks that files or directories are younger than a maximum age
// (e.g. a stamp file written after every successful Kopia run).
type Backup struct{ Cfg config.Backup }

func (*Backup) Name() string { return "backup" }

func (c *Backup) Run(ctx context.Context, env *Env) []model.Result {
	var out []model.Result
	for _, p := range c.Cfg.Paths {
		r := c.evaluate(env, p)
		if pr, ok := paused(env, p, r); ok {
			out = append(out, pr)
			continue
		}
		if r.Level != model.OK && p.Unit != "" {
			if lr := running(ctx, env, p, r); lr.Title != r.Title {
				r = lr
			} else {
				r = lastRun(ctx, env, p, r)
			}
		}
		out = append(out, r)
		if v, ok := change(env, p); ok {
			out = append(out, v)
		}
	}
	return out
}

func (c *Backup) evaluate(env *Env, p config.BackupPath) model.Result {
	key := "backup." + keyPart(p.Name)
	st, err := env.Sys.Stat(p.Path)
	if err != nil {
		text := fmt.Sprintf("%s ist nicht lesbar: %v.", p.Path, err)
		if errors.Is(err, fs.ErrNotExist) {
			text = p.Path + " gibt es nicht: Die Sicherung ist noch nie gelaufen, der Pfad stimmt nicht oder das Ziel ist nicht eingehängt."
		}
		return problem("backup", key, p.Level, "Sicherung „"+p.Name+"“: kein Nachweis", text,
			"Ob diese Sicherung läuft, ist unbekannt; im Ernstfall fehlt womöglich der aktuelle Stand.",
			"Im Protokoll der Sicherung nachsehen, ob sie läuft, und sie einmal von Hand starten. Stimmt der Pfad nicht, ihn in /etc/nasmelder/config.toml unter [checks.backup] anpassen.")
	}
	mtime := st.ModTime()
	what := p.Path
	if p.Newest && st.IsDir() {
		entries, err := env.Sys.ReadDir(p.Path)
		if err == nil {
			var newest time.Time
			for _, e := range entries {
				if info, err := e.Info(); err == nil && info.ModTime().After(newest) {
					newest = info.ModTime()
					what = p.Path + "/" + e.Name()
				}
			}
			if !newest.IsZero() {
				mtime = newest
			}
		}
	}
	ago := env.Now.Sub(mtime)
	if ago > p.MaxAge.D() {
		return problem("backup", key, p.Level, fmt.Sprintf("Sicherung „%s“: letzte vor %s", p.Name, age(ago)),
			fmt.Sprintf("Die letzte Spur der Sicherung (%s) ist vom %s, also %s alt; sie sollte mindestens alle %s laufen.", what, when(mtime), age(ago), span(p.MaxAge.D())),
			fmt.Sprintf("Geht jetzt etwas verloren, lässt sich nur der Stand von vor %s wiederherstellen.", age(ago)),
			"Im Protokoll der Sicherung nachsehen (Ziel erreichbar? genug Platz? Zugangsdaten?), den Fehler beheben und die Sicherung von Hand starten.")
	}
	return okResult("backup", key, fmt.Sprintf("Sicherung „%s“: vor %s", p.Name, age(ago)),
		fmt.Sprintf("Letzter Nachweis %s (%s).", when(mtime), what))
}

// running softens a missing or old stamp while the backup job is running.
func running(ctx context.Context, env *Env, p config.BackupPath, r model.Result) model.Result {
	o, err := env.Sys.Run(ctx, "systemctl", "show", "--property=ActiveState,ExecMainStartTimestamp", "--no-pager", p.Unit)
	if err != nil {
		return r
	}
	var state, since string
	for _, l := range strings.Split(string(o.Stdout), "\n") {
		if v, ok := strings.CutPrefix(l, "ActiveState="); ok {
			state = strings.TrimSpace(v)
		} else if v, ok := strings.CutPrefix(l, "ExecMainStartTimestamp="); ok {
			since = strings.TrimSpace(v)
		}
	}
	if state != "activating" && state != "active" && state != "reloading" {
		return r
	}
	// The stamp is much older than allowed although the job is running (a first full run after a
	// move, an interrupted upload): still a warning, but one that says so and does not tell the user
	// to start the job again (that would kill the running upload).
	overdue := false
	if st, err := env.Sys.Stat(p.Path); err == nil && env.Now.Sub(st.ModTime()) > p.MaxAge.D()+72*time.Hour {
		overdue = true
	}
	first := strings.Contains(r.Title, "kein Nachweis")
	title := fmt.Sprintf("Sicherung „%s“ läuft gerade", p.Name)
	detail := p.Unit + " läuft"
	if since != "" {
		detail += " seit " + since
	}
	if first {
		title = fmt.Sprintf("Sicherung „%s“: erster Lauf läuft", p.Name)
		detail += ". Der erste Lauf überträgt alles und kann bei großen Datenmengen Tage dauern; danach gibt es eine Spur in " + p.Path + "."
	} else {
		detail += ". " + r.Text
	}
	if f, asOf, ok := kopiaProgress(env, p.Unit); ok {
		start := runStart(ctx, env, p.Unit)
		f.compute(rateBase(p.Unit, start, asOf, f.ReadB), asOf)
		// Kopia counts each source separately: percent and time left are
		// those of the source being saved, not of the whole job
		q, several := runningSource(env, p.Unit)
		if several {
			title += fmt.Sprintf(", Quelle %d von %d (%s)", q.nr, q.count, q.name)
			detail += fmt.Sprintf(" Gerade läuft Quelle %d von %d („%s“); die folgenden Angaben gelten nur für sie.", q.nr, q.count, q.name)
		} else {
			detail += " Die folgenden Angaben gelten für die gerade gesicherte Quelle; sichert der Auftrag mehrere Ordner, folgen danach weitere."
		}
		title += f.title()
		detail += " " + f.text(env.Now, asOf)
	} else {
		detail += " Einen Fortschritt meldet der Auftrag noch nicht (Kopia schätzt die Gesamtgröße erst, nachdem es die Ordner durchgesehen hat)."
	}
	if overdue {
		title = fmt.Sprintf("Sicherung „%s“: läuft noch, letzte fertige %s", p.Name, strings.TrimPrefix(strings.TrimPrefix(r.Title, "Sicherung „"+p.Name+"“: "), "letzte "))
		return problem("backup", r.Key, r.Level, title, detail, r.Impact,
			"Nichts neu starten: ein Neustart bricht den laufenden Lauf ab. Die Warnung geht weg, sobald dieser Lauf fertig ist. Läuft er auffallend lange ohne Fortschritt, im Protokoll von "+p.Unit+" nach Verbindungsabbrüchen oder Speichermangel suchen.")
	}
	return info("backup", r.Key, title, detail)
}

// ProgressFile is where a Kopia job writes its latest progress line (kopia-run, set up by
// hw/sicherung/kopia-sender-einrichten.sh): /run/kopia/<unit>.progress. Older wrappers wrote
// <unit>.fortschritt; readers use progressPath, which accepts both.
func ProgressFile(unit string) string {
	return kopiaRunDir + kopiaJob(unit) + ".progress"
}

// KopiaProgress is one progress line of `kopia snapshot create`:
// " * 0 hashing, 80 hashed (640 MB), 3 cached (1 GB), uploaded 637.2 MB, estimated 1.6 GB (99.9%) 1m2s left".
// Kopia's own "left" assumes the speed so far, which on a resumed first run
// is mostly skipping already saved files – far faster than the upload. The
// remaining time is therefore computed here (compute): what is still to be
// read, at the speed new data (hashed) went through since the job started.
type KopiaProgress struct {
	ReadBytes, Unchanged, Uploaded, Total string
	Percent                               float64
	WithEstimate                          bool

	Files, FilesUnchanged     int
	ReadB, UnchangedB, TotalB float64
	Remaining                 time.Duration // own estimate, see compute
	HasRemaining              bool
	Rate                      float64 // bytes/s of new data
	TooEarly                  bool    // too little time or data for an estimate
}

var kopiaLine = regexp.MustCompile(`(\d+) hashed \(([^)]*)\), (\d+) cached \(([^)]*)\), uploaded (.+?)(?:, estimating\.*|, estimated (.+?) \(([\d.]+)%\)(?: (\S+) left)?)?\s*$`)

// ParseKopiaProgress reads the last progress line of the text.
func ParseKopiaProgress(text string) (KopiaProgress, bool) {
	lines := strings.FieldsFunc(text, func(r rune) bool { return r == '\n' || r == '\r' })
	for i := len(lines) - 1; i >= 0; i-- {
		m := kopiaLine.FindStringSubmatch(lines[i])
		if m == nil {
			continue
		}
		f := KopiaProgress{ReadBytes: m[2], Unchanged: m[4], Uploaded: strings.TrimSpace(m[5])}
		f.Files, _ = strconv.Atoi(m[1])
		f.FilesUnchanged, _ = strconv.Atoi(m[3])
		f.ReadB, _ = kopiaBytes(m[2])
		f.UnchangedB, _ = kopiaBytes(m[4])
		if m[6] != "" {
			f.Total = m[6]
			f.TotalB, _ = kopiaBytes(m[6])
			f.Percent, _ = strconv.ParseFloat(m[7], 64)
			f.WithEstimate = true
		}
		return f, true
	}
	return KopiaProgress{}, false
}

// kopiaBytes parses Kopia's decimal sizes ("128.6 MB", "0 B").
func kopiaBytes(s string) (float64, bool) {
	f := strings.Fields(s)
	if len(f) != 2 {
		return 0, false
	}
	n, err := strconv.ParseFloat(f[0], 64)
	if err != nil {
		return 0, false
	}
	mult := map[string]float64{"B": 1, "KB": 1e3, "MB": 1e6, "GB": 1e9, "TB": 1e12, "PB": 1e15}[f[1]]
	if mult == 0 {
		return 0, false
	}
	return n * mult, true
}

// basis is a reference point for the speed: when, and how much new data had
// been read by then.
type base struct {
	t time.Time
	b float64
}

// probe remembers progress samples of running jobs between runs of the
// daemon (not in the state file: after a restart the speed since the start
// of the job is used again).
var proben = struct {
	sync.Mutex
	m map[string][]base
}{m: map[string][]base{}}

// tempoBasis returns the reference point for the speed: the newest sample of
// this run that is at least 30 minutes old (the start phase of a resumed
// run, mostly skipping saved files, then no longer counts), else the start.
func rateBase(unit string, start, asOf time.Time, readBytes float64) base {
	proben.Lock()
	defer proben.Unlock()
	alt := proben.m[unit]
	var added []base
	for _, x := range alt {
		// same run only: not before its start, not more data than now
		if !x.t.Before(start) && x.b <= readBytes && asOf.Sub(x.t) <= 3*time.Hour {
			added = append(added, x)
		}
	}
	if len(added) == 0 || asOf.After(added[len(added)-1].t) {
		added = append(added, base{asOf, readBytes})
	}
	proben.m[unit] = added
	b := base{start, 0}
	for _, x := range added {
		if asOf.Sub(x.t) >= 30*time.Minute {
			b = x
		}
	}
	return b
}

// compute estimates the remaining time from the new data read since the
// reference point.
func (f *KopiaProgress) compute(ab base, asOf time.Time) {
	if !f.WithEstimate || ab.t.IsZero() || !asOf.After(ab.t) {
		return
	}
	run := asOf.Sub(ab.t)
	added := f.ReadB - ab.b
	if run < 10*time.Minute || added < 100e6 {
		f.TooEarly = true
		return
	}
	f.Rate = added / run.Seconds()
	open := f.TotalB - f.ReadB - f.UnchangedB
	if open < 0 {
		open = 0
	}
	f.Remaining = time.Duration(open / f.Rate * float64(time.Second))
	f.HasRemaining = true
}

// laufStart: when the job's current run began (zero if unknown).
func runStart(ctx context.Context, env *Env, unit string) time.Time {
	o, err := env.Sys.Run(ctx, "systemctl", "show", "--property=ExecMainStartTimestamp", "--timestamp=unix", "--no-pager", unit)
	if err != nil {
		return time.Time{}
	}
	v, ok := strings.CutPrefix(strings.TrimSpace(string(o.Stdout)), "ExecMainStartTimestamp=@")
	if !ok {
		return time.Time{}
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n <= 0 {
		return time.Time{}
	}
	return time.Unix(n, 0)
}

func kopiaProgress(env *Env, unit string) (KopiaProgress, time.Time, bool) {
	path := progressPath(env, unit)
	st, err := env.Sys.Stat(path)
	if err != nil {
		return KopiaProgress{}, time.Time{}, false
	}
	b, err := env.Sys.ReadFile(path)
	if err != nil {
		return KopiaProgress{}, time.Time{}, false
	}
	f, ok := ParseKopiaProgress(string(b))
	return f, st.ModTime(), ok
}

func percent(p float64) string {
	if p >= 10 {
		return strconv.Itoa(int(p)) + " %"
	}
	return strings.Replace(strconv.FormatFloat(p, 'f', 1, 64), ".", ",", 1) + " %"
}

func (f KopiaProgress) title() string {
	t := ""
	if f.WithEstimate {
		t = ", " + percent(f.Percent)
	}
	if f.HasRemaining && f.Remaining > 0 {
		t += ", noch etwa " + duration(f.Remaining)
	}
	return t
}

func (f KopiaProgress) text(now, asOf time.Time) string {
	var b strings.Builder
	if f.WithEstimate {
		fmt.Fprintf(&b, "Durchgesehen %s von geschätzt %s (%s)", kopiaDE(f.ReadB+f.UnchangedB), kopiaDE(f.TotalB), percent(f.Percent))
	} else {
		fmt.Fprintf(&b, "Durchgesehen %s (die Gesamtgröße schätzt Kopia noch)", kopiaDE(f.ReadB+f.UnchangedB))
	}
	if f.UnchangedB > 0 {
		fmt.Fprintf(&b, ", davon %s schon gesichert und unverändert", kopiaDE(f.UnchangedB))
	}
	high := f.Uploaded
	if n, ok := kopiaBytes(f.Uploaded); ok {
		high = kopiaDE(n)
	}
	fmt.Fprintf(&b, "; übertragen %s.", high)
	switch {
	case f.HasRemaining && f.Remaining > 0:
		fmt.Fprintf(&b, " Restzeit beim bisherigen Tempo (%s/s neue Daten): etwa %s, fertig voraussichtlich %s.", kopiaDE(f.Rate), duration(f.Remaining), when(asOf.Add(f.Remaining)))
	case f.TooEarly:
		b.WriteString(" Die Restzeit lässt sich nach den ersten 10 Minuten und 100 MB neuer Daten schätzen.")
	}
	if alt := now.Sub(asOf); alt > 10*time.Minute {
		fmt.Fprintf(&b, " Diese Angabe ist von %s; seitdem kam keine neue (Verbindung unterbrochen oder Kopia wartet).", when(asOf))
	} else {
		fmt.Fprintf(&b, " Stand %s.", asOf.Local().Format("15:04"))
	}
	return b.String()
}

// kopiaDE formats bytes like Kopia (decimal) with a German decimal comma.
func kopiaDE(b float64) string {
	units := []string{"B", "KB", "MB", "GB", "TB", "PB"}
	i := 0
	for b >= 1000 && i < len(units)-1 {
		b /= 1000
		i++
	}
	if i == 0 {
		return strconv.Itoa(int(b)) + " B"
	}
	return strings.Replace(strconv.FormatFloat(b, 'f', 1, 64), ".", ",", 1) + " " + units[i]
}

// dauer formats a remaining time: "40 s", "12 Min.", "3 Std. 10 Min.", "2 Tage 5 Std.".
func duration(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d s", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%d Min.", int(d.Minutes()))
	case d < 24*time.Hour:
		h, m := int(d.Hours()), int(d.Minutes())%60
		if m == 0 || h >= 10 {
			return fmt.Sprintf("%d Std.", h)
		}
		return fmt.Sprintf("%d Std. %d Min.", h, m)
	}
	t := int64(d.Hours() / 24)
	h := int(d.Hours()) % 24
	if h == 0 || t >= 7 {
		return fmt.Sprintf("%d %s", t, plural(t, "Tag", "Tage"))
	}
	return fmt.Sprintf("%d %s %d Std.", t, plural(t, "Tag", "Tage"), h)
}

// letzterLauf adds what the job's unit and timer say: never ran / when it
// last ran and how it ended / when it runs next, plus its log – instead of
// telling the user to look it up.
func lastRun(ctx context.Context, env *Env, p config.BackupPath, r model.Result) model.Result {
	unit := unitName(p.Unit)
	timer := strings.TrimSuffix(unit, ".service") + ".timer"
	o, err := env.Sys.Run(ctx, "systemctl", "show", "--no-pager",
		"--property=Id,Result,ExecMainCode,ExecMainStatus,ExecMainExitTimestamp,NextElapseUSecRealtime", unit, timer)
	if err != nil {
		return r
	}
	bs := ParseShow(o.Stdout)
	if len(bs) == 0 {
		return r
	}
	u := bs[0]
	next := ""
	if len(bs) > 1 {
		if t := strings.TrimSpace(bs[1]["NextElapseUSecRealtime"]); t != "" && t != "n/a" && t != "0" {
			next = t
		}
	}
	end := strings.TrimSpace(u["ExecMainExitTimestamp"])
	switch {
	case end == "" || end == "n/a":
		if _, err := env.Sys.Stat(p.Path); err != nil {
			r.Title = fmt.Sprintf("Sicherung „%s“: noch nicht gelaufen", p.Name)
			r.Text = fmt.Sprintf("Eine Spur (%s) gibt es noch nicht: Der Auftrag %s ist bisher nicht erfolgreich gelaufen, seit dem letzten Start der NAS gar nicht.", p.Path, unit)
		} else {
			r.Text += " Der Auftrag " + unit + " ist seit dem Start der NAS noch nicht gelaufen."
		}
		if next != "" {
			r.Text += " Nächster Lauf laut Zeitplan: " + next + "."
		}
		r.Impact, r.Action = "", ""
		if r.Level >= model.Warn {
			r.Impact = "Bis zum ersten Lauf gibt es für diesen Teil keinen Nachweis."
			r.Action = "Wenn es nicht bis zum nächsten Lauf warten kann: „sudo systemctl start " + unit + "“."
		}
		return r
	case u["Result"] != "" && u["Result"] != "success":
		r.Text += fmt.Sprintf(" Der letzte Lauf von %s endete am %s mit Fehler: %s.", unit, end, failReason(u["Result"], u["ExecMainCode"], u["ExecMainStatus"]))
		r.Log = unitLog(ctx, env, unit)
		if r.Level >= model.Warn {
			r.Action = "Den Grund nennt der Protokollauszug (Ziel erreichbar? genug Platz? Zugangsdaten?). Danach die Sicherung von Hand starten: „sudo systemctl start " + unit + "“."
		}
	default:
		r.Text += fmt.Sprintf(" Der letzte Lauf von %s endete am %s ohne Fehler, hat die Spur aber nicht geschrieben.", unit, end)
		r.Log = unitLog(ctx, env, unit)
	}
	if next != "" {
		r.Text += " Nächster Lauf laut Zeitplan: " + next + "."
	}
	return r
}
