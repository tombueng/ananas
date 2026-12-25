package priv

// Customisation of catalogue apps (katalog.nachlauf): the root helper runs
// the adaptation of an installed app as a job – single sign-on with the
// portal, time zone, language, telemetry (package katalog, anpassung.go).
//
//	katalog.nachlauf   name = app id; confirm = comma list of options:
//	                   "lokal-aus" / "lokal-an" (local sign-in off / on again),
//	                   "erzwingen"
//
// The apps register as clients of the built-in sign-in service here: client
// ID = app ID, the secret only in the secret file below <config dir>/oidc and
// (through the manager) in the app's own anpassung.env, never in a log.

import (
	"context"
	"os"
	"sort"
	"strings"

	"nasportal/internal/catalog"
	"nasportal/internal/model"
)

// KatalogAnpassungBackend is implemented by the helper client, the root
// helper and the demo source.
type CatalogCustomizationBackend interface {
	CatalogPostRun(ctx context.Context, id string, options string) (model.JobRef, error)
	// CatalogRepair starts an installed app again (pull + up -d) as a job.
	CatalogRepair(ctx context.Context, id string) (model.JobRef, error)
}

var (
	_ CatalogCustomizationBackend = (*Direct)(nil)
	_ CatalogCustomizationBackend = Client{}
)

// ParseNachlaufOptions turns the option list into the manager's options.
func ParsePostRunOptions(s string) catalog.PostRunOpts {
	var o catalog.PostRunOpts
	for _, w := range strings.Split(s, ",") {
		t := true
		f := false
		switch strings.TrimSpace(w) {
		case "lokal-aus":
			o.LocalOff = &t
		case "lokal-an":
			o.LocalOff = &f
		case "enforce":
			o.Enforce = true
		}
	}
	return o
}

func init() {
	adminOps["catalog.repair"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		kb, ok := b.(CatalogCustomizationBackend)
		if !ok {
			return nil, model.Errorf(model.KindUnavailable, "the helper cannot repair catalogue apps")
		}
		return kb.CatalogRepair(ctx, a.Name)
	}}
	adminOps["catalog.postrun"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		kb, ok := b.(CatalogCustomizationBackend)
		if !ok {
			return nil, model.Errorf(model.KindUnavailable, "the helper cannot adapt catalogue apps")
		}
		return kb.CatalogPostRun(ctx, a.Name, a.Confirm)
	}}
}

func (c Client) CatalogRepair(ctx context.Context, id string) (model.JobRef, error) {
	return callT[model.JobRef](c, ctx, "catalog.repair", Args{Name: id})
}

func (d *Direct) CatalogRepair(ctx context.Context, id string) (model.JobRef, error) {
	dir, run, err := d.catalogMgr().RepairJob(ctx, id)
	if err != nil {
		return model.JobRef{}, err
	}
	return d.startJob(ctx, "katalog", "App "+id+": reparieren", "katalog:"+id, run, dir)
}

func (c Client) CatalogPostRun(ctx context.Context, id, options string) (model.JobRef, error) {
	return callT[model.JobRef](c, ctx, "catalog.postrun", Args{Name: id, Confirm: options})
}

func (d *Direct) CatalogPostRun(ctx context.Context, id, options string) (model.JobRef, error) {
	dir, run, err := d.catalogMgr().PostRunJob(ctx, id, ParsePostRunOptions(options))
	if err != nil {
		return model.JobRef{}, err
	}
	return d.startJob(ctx, "katalog", "App "+id+": Anpassung", "katalog:"+id, run, dir)
}

// katalogSSO connects the catalogue manager to the sign-in service.
type catalogSSO struct{ d *Direct }

func (k catalogSSO) Issuer() string { return k.d.cfg.OIDC.Issuer }

// Ensure registers the app or adds missing redirect URIs; an existing
// client keeps everything else. The secret comes from its secret file (a new
// one is created when the file is missing).
func (k catalogSSO) Ensure(ctx context.Context, c catalog.SSOClient) (string, error) {
	store := k.d.oidcStore()
	st, err := store.List()
	if err != nil {
		return "", err
	}
	if st.Problem != "" {
		return "", model.Errorf(model.KindUnavailable, "sign-in apps cannot be changed: %s", st.Problem)
	}
	if st.Issuer == "" {
		return "", model.Errorf(model.KindUnavailable, "oidc.issuer is not set")
	}
	var old *OIDCClientEntry
	for i := range st.Clients {
		if st.Clients[i].ID == c.ID {
			old = &st.Clients[i]
		}
	}
	valid := func(extra []string) []string {
		var out []string
		for _, u := range extra {
			cl := NewOIDCClient(OIDCClientSpec{ID: c.ID, Name: c.Name, RedirectURIs: []string{u}, AllowedGroups: c.AllowedGroups}, nil)
			if len(CheckOIDCClient(cl)) == 0 {
				out = append(out, u)
			}
		}
		return out
	}
	want := valid(c.RedirectURIs)
	if len(want) == 0 {
		return "", model.Errorf(model.KindInvalid, "no valid redirect address for %s", c.ID)
	}
	if old == nil {
		spec := OIDCClientSpec{ID: c.ID, Name: c.Name, RedirectURIs: want, PostLogoutRedirectURIs: valid(c.PostLogoutURIs), AllowedGroups: c.AllowedGroups}
		ns, err := store.Create(spec)
		if err != nil {
			return "", err
		}
		return ns.Secret, nil
	}
	if old.Public {
		return "", model.Errorf(model.KindConflict, "the sign-in app %s exists and is public; remove it or use another ID", c.ID)
	}
	merged := map[string]bool{}
	for _, u := range old.RedirectURIs {
		merged[u] = true
	}
	changed := false
	for _, u := range want {
		if !merged[u] {
			merged[u], changed = true, true
		}
	}
	if changed {
		var list []string
		for u := range merged {
			list = append(list, u)
		}
		sort.Strings(list)
		spec := OIDCClientSpec{ID: old.ID, Name: old.Name, RequirePKCE: old.RequirePKCE, RedirectURIs: list,
			PostLogoutRedirectURIs: old.PostLogoutRedirectURIs, AllowedGroups: old.AllowedGroups}
		if _, err := store.Update(spec); err != nil {
			return "", err
		}
	}
	if old.SecretFile != "" && old.SecretOK {
		if b, err := os.ReadFile(old.SecretFile); err == nil && strings.TrimSpace(string(b)) != "" {
			return strings.TrimSpace(string(b)), nil
		}
	}
	ns, err := store.NewClientSecret(c.ID)
	if err != nil {
		return "", err
	}
	return ns.Secret, nil
}

// Remove deletes the client and its secret file.
func (k catalogSSO) Remove(ctx context.Context, id string) error {
	_, err := k.d.oidcStore().Delete(id, id)
	return err
}

// KatalogManager returns the catalogue manager of this helper (for the
// command line: nasportal catalog postrun).
func (d *Direct) CatalogManager() *catalog.Manager { return d.catalogMgr() }
