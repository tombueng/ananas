package mock

// Apps of the sign-in service in the demo: clients live in memory (seeded from [oidc]
// or a few examples) with the same checks as the root helper. Secrets are written
// nowhere unless a test sets SetOIDCSecretDir.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"

	"nasportal/internal/auth"
	"nasportal/internal/config"
	"nasportal/internal/model"
	"nasportal/internal/priv"
)

var _ priv.OIDCClientBackend = (*Source)(nil)

// DemoIssuer is shown as the provider address when the demo configuration
// has none.
const DemoIssuer = "https://nas1.local:5001"

type oidcMock struct {
	mu        sync.Mutex
	issuer    string
	clients   []config.OIDCClient
	secretOK  map[string]bool
	secretDir string
}

// kept beside Source so the demo state needs no field in mock.go
var oidcMocks sync.Map // *Source → *oidcMock

func (s *Source) oidc() *oidcMock {
	if v, ok := oidcMocks.Load(s); ok {
		return v.(*oidcMock)
	}
	m := &oidcMock{issuer: s.cfg.OIDC.Issuer, secretOK: map[string]bool{}}
	if m.issuer == "" {
		m.issuer = DemoIssuer
	}
	if len(s.cfg.OIDC.Clients) > 0 {
		for _, c := range s.cfg.OIDC.Clients {
			m.clients = append(m.clients, c)
			if !c.Public {
				st, err := os.Stat(c.SecretFile)
				m.secretOK[c.ID] = err == nil && st.Size() > 0
			}
		}
	} else {
		m.clients = []config.OIDCClient{
			{ID: "immich", Name: "Immich", SecretFile: "/etc/nasportal/oidc/immich.secret",
				RedirectURIs:           []string{"app.immich:///oauth-callback", "http://nas1:2283/auth/login", "http://nas1:2283/user-settings"},
				PostLogoutRedirectURIs: []string{"http://nas1:2283/auth/login"}, AllowedGroups: []string{"administrators", "users"},
				Claims: map[string]config.OIDCClaim{"immich_role": {Default: "user", ByGroup: []config.OIDCClaimRule{{Group: "administrators", Value: "admin"}}}}},
			{ID: "paperless", Name: "Paperless", SecretFile: "/etc/nasportal/oidc/paperless.secret", RequirePKCE: true,
				RedirectURIs: []string{"http://nas1:8777/accounts/oidc/nasportal/login/callback/"}, AllowedGroups: []string{"administrators"}},
			{ID: "homeassistant", Name: "Home Assistant", SecretFile: "/etc/nasportal/oidc/homeassistant.secret", RequirePKCE: true,
				RedirectURIs: []string{"http://homeassistant.local:8123/auth/oidc/callback", "https://ha.example.org:8443/auth/oidc/callback"}},
			{ID: "projekte", Name: "Eigene Projekte", Public: true, RequirePKCE: true, AllowedGroups: []string{"administrators"},
				RedirectURIs: []string{"http://localhost/*", "http://127.0.0.1/*", "http://nas1:*/*", "https://*.disk.example.org:*/*"}},
		}
		m.secretOK = map[string]bool{"immich": true, "paperless": true}
	}
	v, _ := oidcMocks.LoadOrStore(s, m)
	return v.(*oidcMock)
}

// SetOIDCSecretDir makes the demo write new secrets to <dir>/<id>.secret
// (tests of the running provider).
func (s *Source) SetOIDCSecretDir(dir string) {
	m := s.oidc()
	m.mu.Lock()
	m.secretDir = dir
	m.mu.Unlock()
}

func (m *oidcMock) stateLocked(secret string) priv.OIDCClientsState {
	st := priv.OIDCClientsState{Issuer: m.issuer, Clients: []priv.OIDCClientEntry{}, Secret: secret}
	for _, c := range m.clients {
		st.Clients = append(st.Clients, priv.OIDCClientEntry{ID: c.ID, Name: c.Name, Public: c.Public, RequirePKCE: c.RequirePKCE || c.Public,
			RedirectURIs: c.RedirectURIs, PostLogoutRedirectURIs: c.PostLogoutRedirectURIs, AllowedGroups: c.AllowedGroups,
			AllowedUsers: c.AllowedUsers, AllowedTenants: c.AllowedTenants, MFA: c.MFA, MFAOrigins: c.MFAOrigins,
			SecretFile: c.SecretFile, Claims: c.Claims, SecretOK: c.Public || m.secretOK[c.ID]})
	}
	return st
}

func (m *oidcMock) index(id string) int {
	for i, c := range m.clients {
		if c.ID == id {
			return i
		}
	}
	return -1
}

// newSecret creates a secret; with a secret folder it is written there and
// the client points to it.
func (m *oidcMock) newSecret(cl *config.OIDCClient) (string, error) {
	secret := auth.RandomToken(32)
	if m.secretDir != "" {
		cl.SecretFile = filepath.Join(m.secretDir, cl.ID+".secret")
		if err := os.WriteFile(cl.SecretFile, []byte(secret+"\n"), 0o640); err != nil {
			return "", err
		}
	} else if cl.SecretFile == "" {
		cl.SecretFile = "/etc/nasportal/oidc/" + cl.ID + ".secret"
	}
	m.secretOK[cl.ID] = true
	return secret, nil
}

func specParams(spec priv.OIDCClientSpec) map[string]any {
	b, _ := json.Marshal(priv.Args{OIDCClient: &spec})
	var p map[string]any
	_ = json.Unmarshal(b, &p)
	return p
}

func (s *Source) OIDCClients(context.Context) (priv.OIDCClientsState, error) {
	m := s.oidc()
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stateLocked(""), nil
}

func (s *Source) OIDCClientCreate(ctx context.Context, spec priv.OIDCClientSpec) (st priv.OIDCClientsState, err error) {
	defer func() { s.audit(ctx, "oidc.client.create", specParams(spec), err, "") }()
	m := s.oidc()
	m.mu.Lock()
	defer m.mu.Unlock()
	if !priv.ValidOIDCClientID(spec.ID) {
		return st, model.Errorf(model.KindInvalid, "id: 1–64 characters A–Z a–z 0–9 _ . - (starting with a letter or digit)")
	}
	if m.index(spec.ID) >= 0 {
		return st, model.Errorf(model.KindConflict, "an app with the id %q exists already", spec.ID)
	}
	cl := priv.NewOIDCClient(spec, nil)
	if !cl.Public {
		cl.SecretFile = "/etc/nasportal/oidc/" + cl.ID + ".secret"
	}
	if err := priv.ProblemsError(priv.CheckOIDCClient(cl)); err != nil {
		return st, err
	}
	secret := ""
	if !cl.Public {
		if secret, err = m.newSecret(&cl); err != nil {
			return st, err
		}
	}
	m.clients = append(m.clients, cl)
	return m.stateLocked(secret), nil
}

func (s *Source) OIDCClientUpdate(ctx context.Context, spec priv.OIDCClientSpec) (st priv.OIDCClientsState, err error) {
	defer func() { s.audit(ctx, "oidc.client.update", specParams(spec), err, "") }()
	m := s.oidc()
	m.mu.Lock()
	defer m.mu.Unlock()
	i := m.index(spec.ID)
	if i < 0 {
		return st, model.Errorf(model.KindNotFound, "no app with the id %q", spec.ID)
	}
	old := m.clients[i]
	cl := priv.NewOIDCClient(spec, &old)
	if !cl.Public && cl.SecretFile == "" {
		cl.SecretFile = "/etc/nasportal/oidc/" + cl.ID + ".secret"
	}
	if err := priv.ProblemsError(priv.CheckOIDCClient(cl)); err != nil {
		return st, err
	}
	secret := ""
	switch {
	case !cl.Public && old.Public:
		if secret, err = m.newSecret(&cl); err != nil {
			return st, err
		}
	case cl.Public && !old.Public:
		delete(m.secretOK, cl.ID)
		if m.secretDir != "" && filepath.Dir(old.SecretFile) == m.secretDir {
			os.Remove(old.SecretFile)
		}
	}
	m.clients[i] = cl
	return m.stateLocked(secret), nil
}

func (s *Source) OIDCClientDelete(ctx context.Context, id, confirm string) (st priv.OIDCClientsState, err error) {
	defer func() { s.audit(ctx, "oidc.client.delete", map[string]any{"id": id, "confirm": confirm}, err, "") }()
	m := s.oidc()
	m.mu.Lock()
	defer m.mu.Unlock()
	if confirm != id {
		return st, model.Errorf(model.KindInvalid, "confirm with the id of the app")
	}
	i := m.index(id)
	if i < 0 {
		return st, model.Errorf(model.KindNotFound, "no app with the id %q", id)
	}
	if old := m.clients[i]; m.secretDir != "" && filepath.Dir(old.SecretFile) == m.secretDir {
		os.Remove(old.SecretFile)
	}
	m.clients = append(m.clients[:i:i], m.clients[i+1:]...)
	delete(m.secretOK, id)
	return m.stateLocked(""), nil
}

func (s *Source) OIDCClientSecret(ctx context.Context, id string) (st priv.OIDCClientsState, err error) {
	defer func() { s.audit(ctx, "oidc.client.secret", map[string]any{"id": id}, err, "") }()
	m := s.oidc()
	m.mu.Lock()
	defer m.mu.Unlock()
	i := m.index(id)
	if i < 0 {
		return st, model.Errorf(model.KindNotFound, "no app with the id %q", id)
	}
	if m.clients[i].Public {
		return st, model.Errorf(model.KindInvalid, "app %q is public and has no secret", id)
	}
	secret, err := m.newSecret(&m.clients[i])
	if err != nil {
		return st, err
	}
	return m.stateLocked(secret), nil
}
