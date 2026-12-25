package check

import (
	"fmt"
	"testing"
	"time"

	"nasmelder/internal/config"
	"nasmelder/internal/model"
)

const adFile = "/var/lib/ananas-app-dump/.app-dump.json"

func adConfig() config.AppDump {
	return config.AppDump{Enabled: true, File: adFile, MaxAge: config.Duration(3 * 24 * time.Hour)}
}

func adJSON(end time.Time, apps, failed int, errs string) string {
	return fmt.Sprintf(`{"start":%d,"end":%d,"apps":%d,"dumped":%d,"skipped":0,"failed":%d,"ok":%t,"errors":[%s]}`,
		end.Unix()-20, end.Unix(), apps, apps-failed, failed, failed == 0, errs)
}

func TestAppDumpOK(t *testing.T) {
	f := fake(t)
	env := envOf(f)
	f.Texts[adFile] = adJSON(env.Now.Add(-2*time.Hour), 3, 0, "")
	want(t, run(t, &AppDump{Cfg: adConfig()}, env), "app_dump", model.OK, "3 Apps")
}

func TestAppDumpFailedNamesAppAndReason(t *testing.T) {
	f := fake(t)
	env := envOf(f)
	f.Texts[adFile] = adJSON(env.Now.Add(-time.Hour), 3, 1, `"paperless: pg_dump timed out"`)
	want(t, run(t, &AppDump{Cfg: adConfig()}, env), "app_dump", model.Critical, "fehlgeschlagen", "paperless: pg_dump timed out", "ananas-app-dump")
}

func TestAppDumpTooOldWithApps(t *testing.T) {
	f := fake(t)
	env := envOf(f)
	c := &AppDump{Cfg: adConfig()}
	f.Texts[adFile] = adJSON(env.Now.Add(-4*24*time.Hour), 2, 0, "")
	want(t, run(t, c, env), "app_dump", model.Warn, "kein Lauf")
	f.Texts[adFile] = adJSON(env.Now.Add(-2*24*time.Hour), 2, 0, "")
	want(t, run(t, c, env), "app_dump", model.OK)
}

func TestAppDumpSilent(t *testing.T) {
	f := fake(t)
	env := envOf(f)
	c := &AppDump{Cfg: adConfig()}
	if r := run(t, c, env); len(r) != 0 {
		t.Fatalf("no file: got %v", r)
	}
	f.Texts[adFile] = adJSON(env.Now.Add(-30*24*time.Hour), 0, 0, "")
	if r := run(t, c, env); len(r) != 0 {
		t.Fatalf("no apps: got %v", r)
	}
}

func TestAppDumpUnreadable(t *testing.T) {
	f := fake(t)
	env := envOf(f)
	f.Texts[adFile] = "{kaputt"
	want(t, run(t, &AppDump{Cfg: adConfig()}, env), "app_dump", model.Warn, "unlesbar")
}
