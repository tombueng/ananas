package mock

// Simulation of the root-only checks of the setup checklist.

import (
	"context"

	"nasportal/internal/gettingstarted"
	"nasportal/internal/model"
)

func (s *Source) SetupChecks(ctx context.Context) (map[string]model.SetupCheck, error) {
	ms, _ := s.MelderSettings(ctx)
	return map[string]model.SetupCheck{
		"notifications": gettingstarted.Melder(ms),
		"dockge":        {Unknown: true, Hint: "nicht prüfbar: Befehl sqlite3 fehlt (apt install sqlite3)", HintEN: "cannot check: sqlite3 command missing (apt install sqlite3)"},
		"arcane":        {Done: true, Hint: "Anmeldung nur über das Portal (OIDC), lokale Konten aus", HintEN: "Login only through the portal (OIDC), local accounts off"},
		"certificate": {Done: true, Hint: "nas.example.org, gültig bis 14.02.2027 (noch 78 Tage), wird automatisch erneuert (certbot.timer)",
			HintEN: "nas.example.org, valid until 2027-02-14 (78 days left), renews automatically (certbot.timer)"},
		"ha_backup": {Hint: "neueste: Automatic_backup_2026.11.15.tar vom 15.11.2026 03:12", HintEN: "newest: Automatic_backup_2026.11.15.tar from 2026-11-15 03:12"},
	}, nil
}

// immichOnboarded is what the simulated Immich answers.
func (s *Source) MockImmich() model.SetupCheck {
	return model.SetupCheck{Hint: "Ersteinrichtung noch offen", HintEN: "Onboarding not finished"}
}
