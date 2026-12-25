package check

import (
	"fmt"
	"testing"
	"time"

	"nasmelder/internal/config"
	"nasmelder/internal/model"
)

const cbFile = "/run/ananas/client-backup.json"

func cbConfig() config.ClientBackup {
	return config.ClientBackup{Enabled: true, File: cbFile, MaxAge: config.Duration(45 * time.Minute)}
}

func cbJSON(at time.Time, enabled, repo bool, devs string) string {
	return fmt.Sprintf(`{"updated":%d,"enabled":%v,"repo_ready":%v,"stale_days":3,"devices":[%s]}`, at.Unix(), enabled, repo, devs)
}

func TestClientBackupOK(t *testing.T) {
	f := fake(t)
	env := envOf(f)
	f.Texts[cbFile] = cbJSON(env.Now.Add(-time.Minute), true, true, `{"name":"a","state":"ok","last_snapshot":1,"age_days":0},{"name":"b","state":"never","last_snapshot":0,"age_days":-1}`)
	want(t, run(t, &ClientBackup{Cfg: cbConfig()}, env), "client_backup", model.OK, "2 Geräte")
}

func TestClientBackupStaleWarns(t *testing.T) {
	f := fake(t)
	env := envOf(f)
	f.Texts[cbFile] = cbJSON(env.Now, true, true, fmt.Sprintf(`{"name":"laptop-anna","state":"stale","last_snapshot":%d,"age_days":5}`, env.Now.Add(-5*24*time.Hour).Unix()))
	want(t, run(t, &ClientBackup{Cfg: cbConfig()}, env), "client_backup:laptop-anna", model.Warn, "laptop-anna")
	f.Texts[cbFile] = cbJSON(env.Now, true, true, `{"name":"neu","state":"stale","last_snapshot":0,"age_days":-1}`)
	want(t, run(t, &ClientBackup{Cfg: cbConfig()}, env), "client_backup:neu", model.Warn, "mindestens 3 Tagen")
}

func TestClientBackupStaleFileAndSilence(t *testing.T) {
	f := fake(t)
	env := envOf(f)
	f.Texts[cbFile] = cbJSON(env.Now.Add(-2*time.Hour), true, true, `{"name":"a","state":"ok"}`)
	want(t, run(t, &ClientBackup{Cfg: cbConfig()}, env), "client_backup", model.Warn, "keine Aktualisierung")
	f.Texts[cbFile] = cbJSON(env.Now, false, false, ``)
	if r := run(t, &ClientBackup{Cfg: cbConfig()}, env); len(r) != 0 {
		t.Fatalf("switched off: %v", r)
	}
	f.Texts[cbFile] = cbJSON(env.Now, true, false, ``)
	if r := run(t, &ClientBackup{Cfg: cbConfig()}, env); len(r) != 0 {
		t.Fatalf("no repository: %v", r)
	}
	f.Texts[cbFile] = `{kaputt`
	want(t, run(t, &ClientBackup{Cfg: cbConfig()}, env), "client_backup", model.Warn, "unlesbar")
	delete(f.Texts, cbFile)
	if r := run(t, &ClientBackup{Cfg: cbConfig()}, env); len(r) != 0 {
		t.Fatalf("no file: %v", r)
	}
}
