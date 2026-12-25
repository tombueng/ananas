package check

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"nasmelder/internal/config"
	"nasmelder/internal/model"
)

func rtConfig() config.RestoreTest {
	return config.RestoreTest{Enabled: true, MaxAge: config.Duration(14 * 24 * time.Hour), ReportEvery: config.Duration(7 * 24 * time.Hour)}
}

func rtJSON(t time.Time, result string, extra string) string {
	return fmt.Sprintf(`{"version":1,"job":"nach-x","time":%d,"duration_s":5,"result":"%s","snapshot":"k1234567890abcdef","source":"/volume1/Daten","restored":3,"compared":2,"failed":0,"error":"","files":[]%s}`,
		t.Unix(), result, extra)
}

func TestRestoreTestOKAndInfoOncePerWeek(t *testing.T) {
	f := fake(t)
	env := envOf(f)
	env.Memory = map[string]json.RawMessage{}
	c := &RestoreTest{Cfg: rtConfig(), Jobs: []string{"nach-x"}}
	f.Texts["/var/lib/kopia/nach-x.restore-test.json"] = rtJSON(env.Now.Add(-3*time.Hour), "ok", "")

	r := want(t, run(t, c, env), "restore_test.nach-x", model.Info, "bestanden", "2 stimmte die Prüfsumme")
	_ = r
	// same result later: stays info (the entry is the same, nothing is announced twice)
	env.Now = env.Now.Add(time.Hour)
	want(t, run(t, c, env), "restore_test.nach-x", model.Info)

	// a new successful test only 2 days later: not announced again
	env.Now = env.Now.Add(2 * 24 * time.Hour)
	f.Texts["/var/lib/kopia/nach-x.restore-test.json"] = rtJSON(env.Now.Add(-time.Hour), "ok", "")
	want(t, run(t, c, env), "restore_test.nach-x", model.OK)

	// a week after the first announcement: announced again
	env.Now = env.Now.Add(6 * 24 * time.Hour)
	f.Texts["/var/lib/kopia/nach-x.restore-test.json"] = rtJSON(env.Now.Add(-time.Hour), "ok", "")
	want(t, run(t, c, env), "restore_test.nach-x", model.Info)
}

func TestRestoreTestFailedIsCritical(t *testing.T) {
	f := fake(t)
	env := envOf(f)
	c := &RestoreTest{Cfg: rtConfig(), Jobs: []string{"nach-x"}}
	files := `,"files":[{"path":"a/b.txt","size":10,"status":"mismatch","compared":true}]`
	f.Texts["/var/lib/kopia/nach-x.restore-test.json"] = strings.Replace(rtJSON(env.Now.Add(-time.Hour), "failed", ""), `,"files":[]`, files, 1)
	want(t, run(t, c, env), "restore_test.nach-x", model.Critical, "fehlgeschlagen", "a/b.txt", "Prüfsumme weicht", "ananas-restore-test nach-x")
}

func TestRestoreTestTooOld(t *testing.T) {
	f := fake(t)
	env := envOf(f)
	c := &RestoreTest{Cfg: rtConfig(), Jobs: []string{"nach-x"}}
	f.Texts["/var/lib/kopia/nach-x.restore-test.json"] = rtJSON(env.Now.Add(-15*24*time.Hour), "ok", "")
	want(t, run(t, c, env), "restore_test.nach-x", model.Critical, "keine erfolgreiche Probe")
	f.Texts["/var/lib/kopia/nach-x.restore-test.json"] = rtJSON(env.Now.Add(-13*24*time.Hour), "ok", "")
	want(t, run(t, c, env), "restore_test.nach-x", model.Info)
}

// Without any result file the first look starts the clock: fine for 14 days, then critical.
func TestRestoreTestNoResultFile(t *testing.T) {
	f := fake(t)
	env := envOf(f)
	env.Memory = map[string]json.RawMessage{}
	c := &RestoreTest{Cfg: rtConfig(), Jobs: []string{"nach-x"}}
	want(t, run(t, c, env), "restore_test.nach-x", model.OK, "noch keine Probe")
	env.Now = env.Now.Add(10 * 24 * time.Hour)
	want(t, run(t, c, env), "restore_test.nach-x", model.OK)
	env.Now = env.Now.Add(5 * 24 * time.Hour)
	want(t, run(t, c, env), "restore_test.nach-x", model.Critical, "keine erfolgreiche Probe", "Ergebnisdatei")
}

// An inconclusive test (nothing to test) neither fails nor counts as a test.
func TestRestoreTestInconclusive(t *testing.T) {
	f := fake(t)
	env := envOf(f)
	env.Memory = map[string]json.RawMessage{}
	c := &RestoreTest{Cfg: rtConfig(), Jobs: []string{"nach-x"}}
	f.Texts["/var/lib/kopia/nach-x.restore-test.json"] = strings.Replace(rtJSON(env.Now, "inconclusive", ""), `"error":""`, `"error":"no test file"`, 1)
	want(t, run(t, c, env), "restore_test.nach-x", model.OK, "ohne Prüfung")
	env.Now = env.Now.Add(15 * 24 * time.Hour)
	f.Texts["/var/lib/kopia/nach-x.restore-test.json"] = strings.Replace(rtJSON(env.Now, "inconclusive", ""), `"error":""`, `"error":"no test file"`, 1)
	want(t, run(t, c, env), "restore_test.nach-x", model.Critical, "konnte nichts prüfen")
}

func TestRestoreTestBrokenFileAndDiscovery(t *testing.T) {
	f := fake(t)
	env := envOf(f)
	f.Texts["/var/lib/kopia/nach-x.restore-test.json"] = "{not json"
	f.Dirs["/var/lib/kopia"] = []string{"nach-x.restore-test.json", "nach-y.restore-test.json", "nach-y.ok"}
	f.Texts["/var/lib/kopia/nach-y.restore-test.json"] = rtJSON(env.Now.Add(-time.Hour), "ok", "")
	rs := run(t, &RestoreTest{Cfg: rtConfig()}, env) // no configured jobs: found by their files
	want(t, rs, "restore_test.nach-x", model.Critical, "unlesbar")
	want(t, rs, "restore_test.nach-y", model.Info)
}

func TestRestoreJobsFromBackupConfig(t *testing.T) {
	b := config.Backup{Paths: []config.BackupPath{{Unit: "kopia-nach-x.service"}, {Unit: "kopia-nach-x-pruefen.service"}, {Unit: "other.service"}, {}}}
	if got := RestoreJobs(b); len(got) != 1 || got[0] != "nach-x" {
		t.Errorf("jobs = %v", got)
	}
}
