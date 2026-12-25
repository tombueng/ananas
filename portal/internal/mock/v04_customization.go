package mock

import (
	"context"
	"time"

	"nasportal/internal/catalog"
	"nasportal/internal/model"
)

// mockAnpassung simulates the state of the customisation of an installed
// app: apps with an adapter use the portal sign-in, the others say why not.
// The caller holds st.mu.
func (s *Source) mockCustomization(st *v04State, t catalog.Template) *model.CatalogCustomization {
	if st.custom == nil {
		st.custom = map[string]*model.CatalogCustomization{}
	}
	if a := st.custom[t.Meta.ID]; a != nil {
		return a
	}
	a := &model.CatalogCustomization{Adapter: t.Meta.Customization.Adapter, At: time.Now().Add(-9 * 24 * time.Hour).Unix()}
	switch t.Meta.Customization.SSO {
	case "yes":
		a.SSO, a.Text = "active", "Anmeldung mit dem Portal-Konto. Registrierung ist abgeschaltet. Lokale Anmeldung bleibt als Notzugang."
		a.RegistrationOff = true
		a.Steps = []model.CatalogStep{{Name: "App erreichbar", Status: "ok"}, {Name: "Anmeldedienst", Status: "ok", Text: "Client " + t.Meta.ID + " eingetragen"},
			{Name: "Einstellungen", Status: "ok"}, {Name: "Prüfung", Status: "ok"}, {Name: "Absichern", Status: "ok"}}
		a.Protocol = []string{"[ok] App erreichbar", "[ok] Anmeldedienst Client " + t.Meta.ID + " eingetragen", "[ok] Prüfung Anmeldung mit dem Portal ist in der App aktiv", "(simuliert)"}
	case "no":
		a.SSO, a.Text = "none", t.Meta.Customization.NoSSO
	case "manual":
		a.SSO, a.Text = "manual", t.Meta.Customization.NoSSO
	default:
		a.SSO = "local"
	}
	st.custom[t.Meta.ID] = a
	return a
}

// CatalogRepair simulates starting an installed app again.
func (s *Source) CatalogRepair(ctx context.Context, id string) (ref model.JobRef, err error) {
	defer func() { s.audit(ctx, "catalog.repair", map[string]any{"name": id}, err, ref.Job) }()
	if !catalog.ValidID(id) {
		return ref, model.Errorf(model.KindInvalid, "invalid app id %q", id)
	}
	st := s.v04()
	st.mu.Lock()
	mk := st.apps[id]
	st.mu.Unlock()
	if mk == nil || mk.Removed {
		return ref, model.Errorf(model.KindNotFound, "%s is not installed", id)
	}
	run := fakeJob([]string{"$ docker compose -p " + id + " pull --quiet", "$ docker compose -p " + id + " up -d", " Container " + id + "-" + id + "-1  Started", "(simuliert)"}, 300*time.Millisecond, "")
	return s.start(ctx, "katalog", "App "+id+": reparieren", "katalog:"+id, run, s.cfg.Catalog.AppsDir+"/"+id)
}

// KatalogNachlauf simulates the adaptation job of an installed app.
func (s *Source) CatalogPostRun(ctx context.Context, id, options string) (ref model.JobRef, err error) {
	defer func() { s.audit(ctx, "catalog.postrun", map[string]any{"name": id, "options": options}, err, ref.Job) }()
	if !catalog.ValidID(id) {
		return ref, model.Errorf(model.KindInvalid, "invalid app id %q", id)
	}
	st := s.v04()
	st.mu.Lock()
	mk := st.apps[id]
	st.mu.Unlock()
	if mk == nil || mk.Removed {
		return ref, model.Errorf(model.KindNotFound, "%s is not installed", id)
	}
	lines := []string{"[ok] App erreichbar http://127.0.0.1", "[ok] Anmeldedienst Client " + id + " eingetragen",
		"[schon] Einstellungen sind schon so", "[ok] Prüfung Anmeldung mit dem Portal ist in der App aktiv",
		"Ergebnis: aktiv – Anmeldung mit dem Portal-Konto.", "(simuliert)"}
	run := fakeJob(lines, 300*time.Millisecond, "")
	return s.start(ctx, "katalog", "App "+id+": Anpassung", "katalog:"+id, run, s.cfg.Catalog.AppsDir+"/"+id)
}
