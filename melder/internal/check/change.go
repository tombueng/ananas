package check

// Unusual change volume of a Kopia job. kopia-run (shipped with nasmelder)
// appends one line per finished source of every follow-up run to
// /var/lib/kopia/<job>.history (old name .verlauf): "<unix time> TAB <path> TAB <last progress
// line>". "hashed" in that line is what was new or modified, "hashed" +
// "cached" is the size of the source. Compared are periods of 24 hours: the
// last one against the previous 30. A running job counts with what it has
// read so far, so a mass change is reported while it is still running.

import (
	"fmt"
	"math"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"nasmelder/internal/config"
	"nasmelder/internal/model"
)

const (
	changeFactor  = 3.0 // default factor over the usual amount
	changeMinGB   = 5.0 // default floor
	changeDays    = 30
	changeMinDays = 7 // periods with data needed before alarming
)

type historyEntry struct {
	t                 time.Time
	source            string
	added, total      float64
	dateien, dateienG int
	running           bool
}

// ParseHistory reads the history file of kopia-run.
func ParseHistory(text string) []historyEntry {
	var out []historyEntry
	for _, l := range strings.Split(text, "\n") {
		p := strings.SplitN(l, "\t", 3)
		if len(p) != 3 {
			continue
		}
		sec, err := strconv.ParseInt(p[0], 10, 64)
		f, ok := ParseKopiaProgress(p[2])
		if err != nil || !ok {
			continue
		}
		out = append(out, historyEntry{t: time.Unix(sec, 0), source: p[1], added: f.ReadB,
			total: f.ReadB + f.UnchangedB, dateien: f.Files, dateienG: f.Files + f.FilesUnchanged})
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].t.Before(out[b].t) })
	return out
}

type sourceNo struct {
	nr, count     int
	name, pathStr string
}

// runningSource: which source the job is saving right now.
func runningSource(env *Env, unit string) (sourceNo, bool) {
	b, err := env.Sys.ReadFile(sourcePath(env, unit))
	if err != nil {
		return sourceNo{}, false
	}
	p := strings.SplitN(strings.TrimSpace(string(b)), "\t", 3)
	if len(p) != 3 {
		return sourceNo{}, false
	}
	nr, err1 := strconv.Atoi(p[0])
	n, err2 := strconv.Atoi(p[1])
	if err1 != nil || err2 != nil {
		return sourceNo{}, false
	}
	return sourceNo{nr: nr, count: n, name: path.Base(p[2]), pathStr: p[2]}, true
}

// change judges the change volume of the job of p; ok is false when
// there is nothing to say (not a Kopia job or no history yet).
func change(env *Env, p config.BackupPath) (model.Result, bool) {
	job, isKopia := strings.CutPrefix(strings.TrimSuffix(p.Unit, ".service"), "kopia-")
	if !isKopia || p.ChangeOff {
		return model.Result{}, false
	}
	key := "backup.veraenderung." + keyPart(p.Name)
	b, err := env.Sys.ReadFile(historyPath(env, job))
	var es []historyEntry
	if err == nil {
		es = ParseHistory(string(b))
	}
	// the running source, once the first complete backup exists
	if _, err := env.Sys.Stat("/var/lib/kopia/" + job + ".ok"); err == nil {
		if f, asOf, ok := kopiaProgress(env, p.Unit); ok && env.Now.Sub(asOf) < time.Hour {
			name := "laufende Quelle"
			if q, ok := runningSource(env, p.Unit); ok {
				name = q.pathStr
			}
			es = append(es, historyEntry{t: env.Now, source: name, added: f.ReadB, dateien: f.Files, running: true})
		}
	}
	if len(es) == 0 {
		return model.Result{}, false
	}
	return assess(key, p, es, env.Now), true
}

func assess(key string, p config.BackupPath, es []historyEntry, now time.Time) model.Result {
	factor, minB := p.ChangeFactor, p.ChangeFloorGB*1e9
	if factor <= 0 {
		factor = changeFactor
	}
	if minB <= 0 {
		minB = changeMinGB * 1e9
	}
	var added, gone [changeDays + 1]float64
	var data [changeDays + 1]bool
	before := map[string]float64{} // size of each source at its previous run
	nowT := map[string]historyEntry{}
	goneBy := map[string]float64{}
	for _, e := range es {
		k := int(now.Sub(e.t) / (24 * time.Hour))
		if e.t.After(now) {
			k = 0
		}
		loss := 0.0
		if !e.running {
			if v, ok := before[e.source]; ok && v > e.total {
				loss = v - e.total
			}
			before[e.source] = e.total
		}
		if k > changeDays {
			continue
		}
		data[k] = true
		added[k] += e.added
		gone[k] += loss
		if k == 0 {
			x := nowT[e.source]
			x.added += e.added
			x.dateien += e.dateien
			nowT[e.source] = x
			goneBy[e.source] += loss
		}
	}
	var hNew, hGone []float64
	for k := 1; k <= changeDays; k++ {
		if data[k] {
			hNew = append(hNew, added[k])
			hGone = append(hGone, gone[k])
		}
	}
	title := "Sicherung „" + p.Name + "“: "
	if len(hNew) < changeMinDays {
		return info("backup", key, title+"Änderungsmenge wird noch gelernt",
			fmt.Sprintf("Für den Vergleich braucht es %d Tage mit Sicherungen, bisher sind es %d. In den letzten 24 Stunden neu oder geändert: %s.", changeMinDays, len(hNew), kopiaDE(added[0])))
	}
	usualNew, usualGone := percentile(hNew, 0.9), percentile(hGone, 0.9)
	limitNew := math.Max(minB, factor*usualNew)
	limitGone := math.Max(minB, factor*usualGone)
	action := "Ist das beabsichtigt (viele Fotos importiert, große Dateien kopiert, Ordner aufgeräumt)? Dann ist nichts zu tun. " +
		"Wenn nicht: sofort nachsehen, ob Dateien verschlüsselt, überschrieben oder gelöscht wurden (Schadsoftware, falsch eingestelltes Programm, Versehen). " +
		"Die früheren Stände liegen in der Sicherung und in den Snapshots; nichts davon löschen und betroffene Rechner vom Netz nehmen."
	switch {
	case added[0] > limitNew:
		return problem("backup", key, model.Critical, title+"ungewöhnlich viele Änderungen ("+kopiaDE(added[0])+")",
			fmt.Sprintf("In den letzten 24 Stunden sind %s neu oder geändert gesichert worden. Üblich sind in so einem Zeitraum bis %s (9 von 10 Tagen der letzten %d Tage mit Sicherung); Alarm ab %s. Am meisten: %s.",
				kopiaDE(added[0]), kopiaDE(usualNew), len(hNew), kopiaDE(limitNew), largest(nowT)),
			"Wurden Dateien unbemerkt verschlüsselt oder überschrieben, übernimmt jede weitere Sicherung diesen Stand.", action)
	case gone[0] > limitGone:
		return problem("backup", key, model.Critical, title+"ungewöhnlich viele Daten verschwunden ("+kopiaDE(gone[0])+")",
			fmt.Sprintf("Die gesicherten Ordner sind in den letzten 24 Stunden um %s kleiner geworden. Üblich sind bis %s je Tag; Alarm ab %s. Betroffen: %s.",
				kopiaDE(gone[0]), kopiaDE(usualGone), kopiaDE(limitGone), largestLosses(goneBy)),
			"Gelöschte Daten fehlen in allen künftigen Sicherungsständen; die älteren Stände haben sie noch.", action)
	}
	return okResult("backup", key, title+"Änderungsmenge wie üblich",
		fmt.Sprintf("Letzte 24 Stunden: %s neu oder geändert, %s verschwunden (üblich bis %s bzw. %s; Alarm ab %s).",
			kopiaDE(added[0]), kopiaDE(gone[0]), kopiaDE(usualNew), kopiaDE(usualGone), kopiaDE(limitNew)))
}

// percentile returns the q-quantile (nearest rank) of v.
func percentile(v []float64, q float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	i := int(math.Ceil(q*float64(len(s)))) - 1
	return s[min(max(i, 0), len(s)-1)]
}

func largest(m map[string]historyEntry) string {
	type x struct {
		n string
		e historyEntry
	}
	var xs []x
	for n, e := range m {
		if e.added > 0 {
			xs = append(xs, x{path.Base(n), e})
		}
	}
	sort.Slice(xs, func(a, b int) bool { return xs[a].e.added > xs[b].e.added })
	var out []string
	for i := 0; i < len(xs) && i < 3; i++ {
		out = append(out, fmt.Sprintf("%s %s in %d Dateien", xs[i].n, kopiaDE(xs[i].e.added), xs[i].e.dateien))
	}
	return strings.Join(out, ", ")
}

func largestLosses(m map[string]float64) string {
	var ns []string
	for n, v := range m {
		if v > 0 {
			ns = append(ns, n)
		}
	}
	sort.Slice(ns, func(a, b int) bool { return m[ns[a]] > m[ns[b]] })
	var out []string
	for i := 0; i < len(ns) && i < 3; i++ {
		out = append(out, path.Base(ns[i])+" "+kopiaDE(m[ns[i]]))
	}
	return strings.Join(out, ", ")
}
