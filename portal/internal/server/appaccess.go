package server

import (
	"net/http"
	"sort"

	"nasportal/internal/auth"
	"nasportal/internal/oidc"
)

// appAccessView is the matrix "who may use which app" (one row per account, one cell per sign-in client),
// computed from the client policies. Read only.
type appAccessView struct {
	Apps  []appAccessApp  `json:"apps"`
	Users []appAccessUser `json:"users"`
}

type appAccessApp struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	MFA        string   `json:"mfa"`
	MFAOrigins []string `json:"mfa_origins"`
}

type appAccessUser struct {
	User   string   `json:"user"`
	Groups []string `json:"groups"`
	// Standard: a standard user (no administrator, no tenant); signs in to apps only, and only to those that name it
	Standard bool            `json:"standard"`
	TOTP     bool            `json:"totp"`
	Allowed  map[string]bool `json:"allowed"`
	// NoMFA lists apps that need a second factor although the account has none
	NoMFA []string `json:"no_mfa"`
}

// GET /api/app-access
func (s *Server) handleAppAccess(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	be, ok := s.oidcClientBackend(w)
	if !ok {
		return
	}
	st, err := be.OIDCClients(s.actx(r, sess))
	if err != nil {
		s.writeModelErr(w, err)
		return
	}
	acc, err := s.src.Accounts(s.actx(r, sess))
	ctx := s.actx(r, sess)
	if err != nil {
		s.writeModelErr(w, err)
		return
	}
	v := appAccessView{Apps: []appAccessApp{}, Users: []appAccessUser{}}
	clients := map[string]*oidc.Client{}
	for _, c := range st.Clients {
		v.Apps = append(v.Apps, appAccessApp{ID: c.ID, Name: c.Name, MFA: c.MFA, MFAOrigins: nzList(c.MFAOrigins)})
		clients[c.ID] = &oidc.Client{ID: c.ID, AllowedGroups: c.AllowedGroups, AllowedUsers: c.AllowedUsers, AllowedTenants: c.AllowedTenants, MFA: c.MFA, MFAOrigins: c.MFAOrigins}
	}
	sort.Slice(v.Apps, func(i, j int) bool { return v.Apps[i].Name < v.Apps[j].Name })
	for _, u := range acc.Users {
		totp := false
		if st, err := s.src.TOTPStatus(ctx, u.Name); err == nil {
			totp = st.Enabled
		}
		tid := s.tenantOfAccount(ctx, u.Name, u.Groups)
		row := appAccessUser{User: u.Name, Groups: nzList(u.Groups), TOTP: totp, Allowed: map[string]bool{}, NoMFA: []string{}}
		// administrators and tenant accounts sign in to apps by the app rule; standard users (switch on)
		// only to apps that name them
		admin := u.Admin && !u.Locked
		std := s.cfg.OIDC.AllowStandardUsers && !admin && tid == "" && s.standardCandidate(ctx, u)
		row.Standard = std
		for id, c := range clients {
			ok := (admin || tid != "") && c.AllowedIn(u.Name, u.Groups, tid)
			if std {
				ok = c.AllowedStandard(u.Name, u.Groups, s.cfg.Auth.AdminGroups)
			}
			row.Allowed[id] = ok
			if ok && c.MFA != "" && c.MFA != "never" && !totp {
				row.NoMFA = append(row.NoMFA, id)
			}
		}
		sort.Strings(row.NoMFA)
		v.Users = append(v.Users, row)
	}
	writeJSON(w, http.StatusOK, v)
}

func nzList(l []string) []string {
	if l == nil {
		return []string{}
	}
	return l
}
