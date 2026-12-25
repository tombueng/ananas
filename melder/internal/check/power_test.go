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

const powerFile = "/run/ananas/power.json"

func powerConfig(file string) config.Power {
	return config.Power{Enabled: true, File: file, MaxAge: config.Duration(15 * time.Minute)}
}

// powerJSON builds a status file; flags selects what the portal found.
func powerJSON(at time.Time, drift string, mismatch, neverStandby, sleepPrevented, aboveBase bool, blockers string) string {
	return fmt.Sprintf(`{"version":1,"updated":%d,"enabled":true,"watts":14.2,"profile":"saving","drift":[%s],
	 "sleep":{"enabled":true,"blockers":[%s],"last_result":"prevented","last_time":%d},
	 "pulse":{"profile_mismatch":%t,"disk_never_standby":%t,"sleep_prevented":%t,"above_base":%t,"baseline_watts":8.9}}`,
		at.Unix(), drift, blockers, at.Add(-3*time.Hour).Unix(), mismatch, neverStandby, sleepPrevented, aboveBase)
}

func TestPowerQuietAndNoFile(t *testing.T) {
	f := fake(t)
	env := envOf(f)
	c := &Power{Cfg: powerConfig(powerFile)}
	if rs := c.Run(t.Context(), env); len(rs) != 0 {
		t.Fatalf("no file must report nothing: %v", rs)
	}
	f.Texts[powerFile] = powerJSON(env.Now, "", false, false, false, false, "")
	want(t, run(t, c, env), "power", model.OK, "14,2 W")
}

func TestPowerAllHints(t *testing.T) {
	f := fake(t)
	env := envOf(f)
	f.Texts[powerFile] = powerJSON(env.Now, `"cpu.governor","cpu.max_freq"`, true, true, true, true, `"vm","login"`)
	rs := run(t, &Power{Cfg: powerConfig(powerFile)}, env)
	want(t, rs, "power:profile", model.Warn, "„saving“", "cpu.governor, cpu.max_freq", "erneut anwenden")
	want(t, rs, "power:standby", model.Warn, "nie in den Standby", "Woche")
	want(t, rs, "power:sleep", model.Warn, "verhindert", "virtuelle Maschine", "angemeldete Benutzer")
	want(t, rs, "power:base", model.Warn, "14,2 W", "8,9 W")
	if len(rs) != 4 {
		t.Fatalf("exactly the four hints, got %d", len(rs))
	}
	for k, r := range rs {
		if r.Level > model.Warn {
			t.Errorf("%s: an energy hint is never critical", k)
		}
	}
}

func TestPowerStaleBrokenAndUnknownBlocker(t *testing.T) {
	f := fake(t)
	env := envOf(f)
	c := &Power{Cfg: powerConfig(powerFile)}
	f.Texts[powerFile] = powerJSON(env.Now.Add(-16*time.Minute), "", true, true, true, true, "")
	if rs := c.Run(t.Context(), env); len(rs) != 0 {
		t.Fatalf("a stale file is ignored (the portal being down is reported elsewhere): %v", rs)
	}
	f.Texts[powerFile] = "nope"
	if rs := c.Run(t.Context(), env); len(rs) != 0 {
		t.Fatalf("an unreadable file reports nothing: %v", rs)
	}
	f.Texts[powerFile] = powerJSON(env.Now, "", false, false, true, false, `"neuartig"`)
	want(t, run(t, c, env), "power:sleep", model.Warn, "neuartig")
}

func TestPowerRealFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "power.json")
	env := envOf(sys.Real{})
	env.Now = time.Now()
	if err := os.WriteFile(p, []byte(powerJSON(env.Now, "", false, true, false, false, "")), 0o644); err != nil {
		t.Fatal(err)
	}
	want(t, run(t, &Power{Cfg: powerConfig(p)}, env), "power:standby", model.Warn)
}
