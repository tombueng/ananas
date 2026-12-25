package check

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"nasmelder/internal/config"
	"nasmelder/internal/model"
	"nasmelder/internal/sys"
)

const raidFile = "/run/ananas/storage-raid.json"

func raidConfig(file string) config.Raid {
	return config.Raid{Enabled: true, File: file, MaxAge: config.Duration(15 * time.Minute)}
}

func raidJSON(at time.Time, level string, degraded bool, devices, missing, errs int, redundant bool) string {
	return fmt.Sprintf(`{"version":1,"updated":%d,"enabled":true,"level":%q,"redundant":%t,"degraded":%t,"missing":%d,"devices":%d,"errors":%d,"balancing":false}`,
		at.Unix(), level, redundant, degraded, missing, devices, errs)
}

func TestRaidOKAndNoFile(t *testing.T) {
	f := fake(t)
	env := envOf(f)
	c := &Raid{Cfg: raidConfig(raidFile)}
	if rs := c.Run(t.Context(), env); len(rs) != 0 {
		t.Fatalf("no file must report nothing, got %v", rs)
	}
	f.Texts[raidFile] = raidJSON(env.Now.Add(-time.Minute), "ok", false, 2, 0, 0, true)
	want(t, run(t, c, env), "raid", model.OK, "2 Platten")
}

func TestRaidDegradedCritical(t *testing.T) {
	f := fake(t)
	env := envOf(f)
	f.Texts[raidFile] = raidJSON(env.Now, "critical", true, 2, 1, 0, false)
	want(t, run(t, &Raid{Cfg: raidConfig(raidFile)}, env), "raid", model.Critical, "1 von 2")
}

func TestRaidWarning(t *testing.T) {
	f := fake(t)
	env := envOf(f)
	c := &Raid{Cfg: raidConfig(raidFile)}
	f.Texts[raidFile] = raidJSON(env.Now, "warning", false, 2, 0, 3, true)
	want(t, run(t, c, env), "raid", model.Warn, "3 Gerätefehler")
	f.Texts[raidFile] = raidJSON(env.Now, "warning", false, 2, 0, 0, false)
	want(t, run(t, c, env), "raid", model.Warn, "nicht gespiegelt")
}

func TestRaidStaleAndBroken(t *testing.T) {
	f := fake(t)
	env := envOf(f)
	c := &Raid{Cfg: raidConfig(raidFile)}
	f.Texts[raidFile] = raidJSON(env.Now.Add(-16*time.Minute), "ok", false, 2, 0, 0, true)
	want(t, run(t, c, env), "raid", model.Warn, "Portal")
	f.Texts[raidFile] = raidJSON(env.Now.Add(-14*time.Minute), "ok", false, 2, 0, 0, true)
	want(t, run(t, c, env), "raid", model.OK)
	f.Texts[raidFile] = "{kaputt"
	want(t, run(t, c, env), "raid", model.Warn, "unlesbar")
}

// TestRaidRealFile reads a status file from a temporary directory.
func TestRaidRealFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "storage-raid.json")
	env := envOf(sys.Real{})
	env.Now = time.Now()
	c := &Raid{Cfg: raidConfig(p)}
	if rs := c.Run(t.Context(), env); len(rs) != 0 {
		t.Fatalf("no file must report nothing, got %v", rs)
	}
	if err := os.WriteFile(p, []byte(raidJSON(env.Now, "critical", true, 2, 1, 0, false)), 0o644); err != nil {
		t.Fatal(err)
	}
	want(t, run(t, c, env), "raid", model.Critical)
}
