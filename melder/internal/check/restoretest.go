package check

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"nasmelder/internal/config"
	"nasmelder/internal/model"
)

// RestoreTest reads the result of the weekly restore test (ananas-restore-test):
// /var/lib/kopia/<job>.restore-test.json per Kopia backup job. A failed test, or no
// successful test within MaxAge, is critical: a backup that cannot be restored
// protects nothing. A successful test is reported as info, at most once per
// ReportEvery.
type RestoreTest struct {
	Cfg config.RestoreTest
	// Jobs are the Kopia jobs known from the backup configuration; jobs with a
	// result file are found on their own.
	Jobs []string
}

func (*RestoreTest) Name() string { return "restore_test" }

// restoreResult is the content of <job>.restore-test.json.
type restoreResult struct {
	Version  int    `json:"version"`
	Job      string `json:"job"`
	Time     int64  `json:"time"`
	Duration int    `json:"duration_s"`
	Result   string `json:"result"` // ok, failed, inconclusive
	Snapshot string `json:"snapshot"`
	Source   string `json:"source"`
	Restored int    `json:"restored"`
	Compared int    `json:"compared"`
	Failed   int    `json:"failed"`
	Error    string `json:"error"`
	Files    []struct {
		Path   string `json:"path"`
		Status string `json:"status"`
	} `json:"files"`
}

// restoreMemory is kept between runs (state.json, key "restore_test").
type restoreMemory struct {
	First    map[string]int64 `json:"first"`   // job -> when nasmelder first looked for a result
	LastOK   map[string]int64 `json:"last_ok"` // job -> time of the last successful test
	Reported map[string]struct {
		Probe int64 `json:"probe"` // test time that was announced
		At    int64 `json:"at"`    // when it was announced
	} `json:"reported"`
}

func restoreFile(env *Env, job string) string {
	return kopiaLibDir + job + ".restore-test.json"
}

// restoreJobs lists the jobs to look at: configured ones plus every result file.
func (c *RestoreTest) jobs(env *Env) []string {
	seen := map[string]bool{}
	var out []string
	add := func(j string) {
		if j != "" && !seen[j] {
			seen[j] = true
			out = append(out, j)
		}
	}
	for _, j := range c.Jobs {
		add(j)
	}
	if entries, err := env.Sys.ReadDir(strings.TrimSuffix(kopiaLibDir, "/")); err == nil {
		for _, e := range entries {
			if j, ok := strings.CutSuffix(e.Name(), ".restore-test.json"); ok {
				add(j)
			}
		}
	}
	sort.Strings(out)
	return out
}

// RestoreJobs returns the Kopia jobs of the backup configuration (unit kopia-<job>.service).
func RestoreJobs(b config.Backup) []string {
	var out []string
	for _, p := range b.Paths {
		if j, ok := strings.CutPrefix(strings.TrimSuffix(p.Unit, ".service"), "kopia-"); ok {
			// "<job>-pruefen" is the sample verification of a job, not a backup job of its own.
			if strings.HasSuffix(j, "-pruefen") {
				continue
			}
			out = append(out, j)
		}
	}
	return out
}

func (c *RestoreTest) Run(_ context.Context, env *Env) []model.Result {
	var mem restoreMemory
	env.Load("restore_test", &mem)
	if mem.First == nil {
		mem.First = map[string]int64{}
	}
	if mem.LastOK == nil {
		mem.LastOK = map[string]int64{}
	}
	if mem.Reported == nil {
		mem.Reported = map[string]struct {
			Probe int64 `json:"probe"`
			At    int64 `json:"at"`
		}{}
	}
	var out []model.Result
	for _, job := range c.jobs(env) {
		out = append(out, c.job(env, &mem, job))
	}
	env.Store("restore_test", mem)
	return out
}

func (c *RestoreTest) job(env *Env, mem *restoreMemory, job string) model.Result {
	key := "restore_test." + keyPart(job)
	label := "Wiederherstellungsprobe „" + job + "“"
	maxAge := c.Cfg.MaxAge.D()
	now := env.Now
	first := mem.First[job]
	if first == 0 {
		first = now.Unix()
		mem.First[job] = first
	}
	manual := "Von Hand ausführen: „sudo ananas-restore-test " + job + "“; das Protokoll steht mit „journalctl -u ananas-restore-test“ im Journal."

	var r restoreResult
	b, err := env.Sys.ReadFile(restoreFile(env, job))
	if err == nil {
		if jerr := json.Unmarshal(b, &r); jerr != nil {
			return problem("restore_test", key, model.Critical, label+": Ergebnis unlesbar",
				fmt.Sprintf("Die Ergebnisdatei %s lässt sich nicht lesen: %v.", restoreFile(env, job), jerr),
				"Ob sich die Sicherung wiederherstellen lässt, ist unbekannt.", manual)
		}
	}
	when1 := time.Unix(r.Time, 0)
	switch {
	case err == nil && r.Result == "failed":
		detail := r.Error
		for _, f := range r.Files {
			if f.Status != "ok" {
				detail += fmt.Sprintf(" %s: %s.", f.Path, restoreStatus(f.Status))
			}
		}
		return problem("restore_test", key, model.Critical, label+" fehlgeschlagen",
			fmt.Sprintf("Die Probe vom %s hat eine Datei aus dem letzten Snapshot nicht heil zurückgebracht: %s", when(when1), strings.TrimSpace(detail)),
			"Die Sicherung lässt sich vielleicht nicht wiederherstellen; im Ernstfall gehen Daten verloren.",
			"Zuerst klären, ob das Ziel erreichbar ist (Tunnel, Platz, Passwort), dann die Probe wiederholen. "+manual+" Bleibt sie rot, die Sicherung mit „kopia snapshot verify“ prüfen.")
	case err == nil && r.Result == "ok":
		mem.LastOK[job] = r.Time
	}

	// reference for "no successful test for too long": last success, else the first look
	ref := time.Unix(first, 0)
	if t := mem.LastOK[job]; t > 0 {
		ref = time.Unix(t, 0)
	}
	if now.Sub(ref) > maxAge {
		what := "Seit " + age(now.Sub(ref)) + " gibt es keine erfolgreiche Probe"
		text := what + " (erlaubt: " + span(maxAge) + ")."
		if err != nil {
			text += " Es gibt noch keine Ergebnisdatei; der Timer ananas-restore-test.timer läuft wöchentlich."
		} else if r.Result == "inconclusive" {
			text += " Die letzte Probe vom " + when(when1) + " konnte nichts prüfen: " + r.Error + "."
		} else {
			text += " Die letzte erfolgreiche Probe war am " + when(ref) + "."
		}
		return problem("restore_test", key, model.Critical, label+": seit "+age(now.Sub(ref))+" keine Probe", text,
			"Ohne regelmäßige Probe fällt erst im Ernstfall auf, dass sich die Sicherung nicht wiederherstellen lässt.",
			"Prüfen, ob der Timer läuft („systemctl status ananas-restore-test.timer“), und die Probe starten. "+manual)
	}
	if err != nil {
		return okResult("restore_test", key, label+": noch keine Probe",
			"Es gibt noch keine Ergebnisdatei; der Timer ananas-restore-test.timer führt die Probe wöchentlich aus.")
	}
	if r.Result != "ok" {
		return okResult("restore_test", key, label+": Probe ohne Prüfung",
			"Die letzte Probe vom "+when(when1)+" konnte nichts prüfen: "+r.Error+". Letzte erfolgreiche Probe: "+when(ref)+".")
	}

	title := fmt.Sprintf("%s: vor %s bestanden", label, age(now.Sub(when1)))
	text := fmt.Sprintf("Die Probe vom %s hat %d Dateien aus dem Snapshot %s zurückgeholt", when(when1), r.Restored, shortID(r.Snapshot))
	if r.Compared > 0 {
		text += fmt.Sprintf("; bei %d stimmte die Prüfsumme mit dem Original überein", r.Compared)
	} else {
		text += "; die Originale hatten sich seitdem geändert, geprüft wurde Vollständigkeit und Größe"
	}
	text += "."
	// announce (info) a new success at most once per ReportEvery; while the same
	// result stands the entry stays Info so that nothing is announced twice
	rep := mem.Reported[job]
	if rep.Probe == r.Time || rep.At == 0 || now.Sub(time.Unix(rep.At, 0)) >= c.Cfg.ReportEvery.D() {
		if rep.Probe != r.Time {
			rep.Probe, rep.At = r.Time, now.Unix()
			mem.Reported[job] = rep
		}
		return info("restore_test", key, title, text)
	}
	return okResult("restore_test", key, title, text)
}

func restoreStatus(s string) string {
	switch s {
	case "mismatch":
		return "Prüfsumme weicht vom Original ab"
	case "restore_failed":
		return "Wiederherstellung fehlgeschlagen"
	case "size_mismatch":
		return "Größe stimmt nicht"
	}
	return s
}

func shortID(id string) string {
	if len(id) > 10 {
		return id[:10] + "…"
	}
	return id
}
