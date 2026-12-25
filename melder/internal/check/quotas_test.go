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

const quotaFile = "/run/ananas/quotas.json"

func quotaConfig(file string) config.Quotas {
	return config.Quotas{Enabled: true, File: file, MaxAge: config.Duration(15 * time.Minute)}
}

func quotaJSON(at time.Time, enabled bool, targets ...string) string {
	ts := ""
	for i, s := range targets {
		if i > 0 {
			ts += ","
		}
		ts += s
	}
	return fmt.Sprintf(`{"version":1,"updated":%d,"warn_default":90,"enabled":%t,"targets":[%s]}`, at.Unix(), enabled, ts)
}

func quotaTargetJSON(name, kind, state string, used, limit uint64, pct float64) string {
	return fmt.Sprintf(`{"id":"%s:%s","name":%q,"kind":%q,"used":%d,"limit":%d,"percent":%.1f,"warn_percent":90,"state":%q}`,
		kind, name, name, kind, used, limit, pct, state)
}

func TestQuotasOKAndNoFile(t *testing.T) {
	f := fake(t)
	env := envOf(f)
	c := &Quotas{Cfg: quotaConfig(quotaFile)}
	if rs := c.Run(t.Context(), env); len(rs) != 0 {
		t.Fatalf("no file must report nothing, got %v", rs)
	}
	f.Texts[quotaFile] = quotaJSON(env.Now, true, quotaTargetJSON("photo", "share", "ok", 1<<30, 10<<30, 10))
	want(t, run(t, c, env), "quotas", model.OK, "1 Ziele")
}

func TestQuotasDisabledSilent(t *testing.T) {
	f := fake(t)
	env := envOf(f)
	f.Texts[quotaFile] = quotaJSON(env.Now, false)
	if rs := (&Quotas{Cfg: quotaConfig(quotaFile)}).Run(t.Context(), env); len(rs) != 0 {
		t.Fatalf("quotas off must report nothing, got %v", rs)
	}
}

func TestQuotasWarnAndFull(t *testing.T) {
	f := fake(t)
	env := envOf(f)
	f.Texts[quotaFile] = quotaJSON(env.Now, true,
		quotaTargetJSON("photo", "share", "warn", 93<<30, 100<<30, 93),
		quotaTargetJSON("anna", "home", "full", 50<<30, 50<<30, 100),
		quotaTargetJSON("docs", "share", "ok", 1<<30, 100<<30, 1))
	rs := run(t, &Quotas{Cfg: quotaConfig(quotaFile)}, env)
	want(t, rs, "quotas:share:photo", model.Warn, "Freigabe „photo“", "90 %", "93,0 GiB von 100,0 GiB")
	want(t, rs, "quotas:home:anna", model.Critical, "Home-Ordner „anna“", "erreicht")
	if len(rs) != 2 {
		t.Errorf("only problem targets are reported, got %d results", len(rs))
	}
}

func TestQuotasStaleAndBroken(t *testing.T) {
	f := fake(t)
	env := envOf(f)
	c := &Quotas{Cfg: quotaConfig(quotaFile)}
	f.Texts[quotaFile] = quotaJSON(env.Now.Add(-16*time.Minute), true)
	want(t, run(t, c, env), "quotas", model.Warn, "Portal")
	f.Texts[quotaFile] = "nope"
	want(t, run(t, c, env), "quotas", model.Warn, "unlesbar")
}

// TestQuotasRealFile reads a status file from a temporary directory.
func TestQuotasRealFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "quotas.json")
	env := envOf(sys.Real{})
	env.Now = time.Now()
	body := quotaJSON(env.Now, true, quotaTargetJSON("photo", "share", "full", 100<<30, 100<<30, 100))
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	want(t, run(t, &Quotas{Cfg: quotaConfig(p)}, env), "quotas:share:photo", model.Critical)
}
