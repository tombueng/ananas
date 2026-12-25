package check

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"nasmelder/internal/config"
	"nasmelder/internal/model"
)

func TestPaused(t *testing.T) {
	c := &Backup{Cfg: config.Backup{Enabled: true, Paths: []config.BackupPath{
		{Name: "Probe", Path: "/var/lib/kopia/nach-x.ok", MaxAge: config.Duration(26 * time.Hour), Level: model.Warn, Unit: "kopia-nach-x.service"},
	}}}
	f := fake(t)
	env := envOf(f)
	since := func(h int) string { return strconv.FormatInt(env.Now.Add(-time.Duration(h)*time.Hour).Unix(), 10) }
	f.Texts["/var/lib/kopia/nach-x.pausiert"] = since(2)
	r := run(t, c, env)["backup.Probe"]
	if r.Level != model.Info || !strings.Contains(r.Title, "ist pausiert") || r.Action != "" {
		t.Errorf("unter 24 h: %+v", r)
	}
	f.Texts["/var/lib/kopia/nach-x.pausiert"] = since(30)
	r = run(t, c, env)["backup.Probe"]
	if r.Level != model.Warn || !strings.Contains(r.Action, "ananas-backup resume nach-x") || !strings.Contains(r.Text, "30 Std.") {
		t.Errorf("over 24 h: %+v", r)
	}
	delete(f.Texts, "/var/lib/kopia/nach-x.pausiert")
	if r := run(t, c, env)["backup.Probe"]; strings.Contains(r.Title, "pausiert") {
		t.Errorf("without marker: %+v", r)
	}
}

// New file names (.paused, .progress, .source, .history) are read as well as the old ones.
func TestKopiaNewFileNames(t *testing.T) {
	c := &Backup{Cfg: config.Backup{Enabled: true, Paths: []config.BackupPath{
		{Name: "Probe", Path: "/var/lib/kopia/nach-x.ok", MaxAge: config.Duration(26 * time.Hour), Level: model.Warn, Unit: "kopia-nach-x.service"},
	}}}
	f := fake(t)
	env := envOf(f)
	f.Texts["/var/lib/kopia/nach-x.paused"] = strconv.FormatInt(env.Now.Add(-2*time.Hour).Unix(), 10)
	if r := run(t, c, env)["backup.Probe"]; !strings.Contains(r.Title, "ist pausiert") {
		t.Errorf("new pause marker: %+v", r)
	}
	delete(f.Texts, "/var/lib/kopia/nach-x.paused")
	// both names present: the new one wins
	f.Texts["/run/kopia/kopia-nach-x.progress"] = " | 1 hashing, 7 hashed (1 GB), 5 cached (1 GB), uploaded 1 GB, estimated 4 GB (50.0%) 1m left"
	f.Mtimes["/run/kopia/kopia-nach-x.progress"] = env.Now
	if p, _, ok := kopiaProgress(env, "kopia-nach-x.service"); !ok || p.Files != 7 {
		t.Errorf("new progress file: %+v %v", p, ok)
	}
	if got := historyPath(env, "nach-x"); got != "/var/lib/kopia/nach-x.history" {
		t.Errorf("history default: %s", got)
	}
	f.Texts["/var/lib/kopia/nach-x.verlauf"] = "x"
	if got := historyPath(env, "nach-x"); got != "/var/lib/kopia/nach-x.verlauf" {
		t.Errorf("history legacy: %s", got)
	}
	f.Texts["/var/lib/kopia/nach-x.history"] = "y"
	if got := historyPath(env, "nach-x"); got != "/var/lib/kopia/nach-x.history" {
		t.Errorf("history new wins: %s", got)
	}
	f.Texts["/run/kopia/kopia-nach-x.quelle"] = "1\t2\t/s/a\n"
	if q, ok := runningSource(env, "kopia-nach-x.service"); !ok || q.pathStr != "/s/a" {
		t.Errorf("legacy source: %+v", q)
	}
}
