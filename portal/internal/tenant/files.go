package tenant

import (
	"path/filepath"

	"nasportal/internal/model"
)

// FileShare is the name of the single root a tenant account sees in the file
// explorer. The interface shows it as "My area".
const FileShare = "mine"

// SitesFolder is the folder of the tenant that holds the websites (<base>/<id>/sites/<site>/...). The file
// explorer never shows it: the files of a website belong to the right "hosting".
const SitesFolder = "sites"

// FileRoot decides the file explorer root of an account (asked by the helper, never the browser).
// A tenant account gets exactly one root, <base>/<id>, while tenant and membership are active
// and the membership grants "files" (admins always have it).
func FileRoot(st State, base, user string) (id, dir string, isTenant bool, err error) {
	t, m, ok := st.Resolve(user)
	if !ok {
		return "", "", false, nil
	}
	if t.Disabled || m.Disabled {
		return t.ID, "", true, model.Errorf(model.KindDenied, "the account or its tenant is disabled")
	}
	if !m.Has(PermFiles) {
		return t.ID, "", true, model.Errorf(model.KindDenied, "no permission for files")
	}
	if base == "" || !filepath.IsAbs(base) {
		return t.ID, "", true, model.Errorf(model.KindUnavailable, "tenants have no base folder")
	}
	if ValidID(t.ID) != nil {
		return t.ID, "", true, model.Errorf(model.KindInvalid, "invalid tenant")
	}
	return t.ID, filepath.Join(filepath.Clean(base), t.ID), true, nil
}
