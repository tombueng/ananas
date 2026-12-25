package priv

// Helper operation for the root-only checks of the setup checklist. Paths come from the
// helper's own configuration, never from the caller.

import (
	"context"
	"sync"
	"time"

	"nasportal/internal/gettingstarted"
	"nasportal/internal/model"
)

// V051Backend are the privileged operations of the setup checklist.
type V051Backend interface {
	SetupChecks(ctx context.Context) (map[string]model.SetupCheck, error)
}

func init() {
	adminOps["setup.checks"] = opDef{false, func(ctx context.Context, b Backend, a Args) (any, error) { return b.SetupChecks(ctx) }}
}

func (c Client) SetupChecks(ctx context.Context) (map[string]model.SetupCheck, error) {
	return callT[map[string]model.SetupCheck](c, ctx, "setup.checks", nil)
}

// SetupChecks runs meldungen, dockge, arcane, zertifikat and ha_sicherung in
// parallel, each limited to einrichtung.Timeout.
func (d *Direct) SetupChecks(ctx context.Context) (map[string]model.SetupCheck, error) {
	e := d.cfg.GettingStarted
	now := time.Now()
	checks := map[string]func(ctx context.Context) model.SetupCheck{
		"notifications": func(ctx context.Context) model.SetupCheck {
			s, _ := d.MelderSettings(ctx)
			return gettingstarted.Melder(s)
		},
		"dockge": func(ctx context.Context) model.SetupCheck { return gettingstarted.Dockge(ctx, d.run, e.DockgeDB) },
		"arcane": func(ctx context.Context) model.SetupCheck { return gettingstarted.Arcane(ctx, d.run, e.Arcane) },
		"certificate": func(ctx context.Context) model.SetupCheck {
			return gettingstarted.Certificate(ctx, d.run, e.Certificate, e.CertificateDays, now)
		},
		"ha_backup": func(ctx context.Context) model.SetupCheck {
			return gettingstarted.NewestFile(ctx, e.HABackupDir, e.HABackupDays, now)
		},
	}
	out := map[string]model.SetupCheck{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for id, f := range checks {
		wg.Add(1)
		go func(id string, f func(context.Context) model.SetupCheck) {
			defer wg.Done()
			r := gettingstarted.WithTimeout(ctx, f)
			mu.Lock()
			out[id] = r
			mu.Unlock()
		}(id, f)
	}
	wg.Wait()
	return out, nil
}
