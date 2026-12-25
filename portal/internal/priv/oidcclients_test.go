package priv

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"nasportal/internal/audit"
	"nasportal/internal/config"
	"nasportal/internal/model"
)

const oidcTestConfig = `# Portal – von Hand gepflegt
[ui]
title = "Test-NAS" # Kommentar hinter dem Wert

[oidc]
issuer = "https://disk.example.org:5001"
email_domain = "example.org"

# Immich (exakte Adressen)
[[oidc.clients]]
id = "immich"
name = "Immich"
secret_file = "@DIR@/oidc/immich.secret"
redirect_uris = [
  "app.immich:///oauth-callback", # Handy-App
  "http://nas1:2283/auth/login",
]
allowed_groups = ["administrators"]
[oidc.clients.claims.immich_role]
default = "user"
by_group = [{ group = "administrators", value = "admin" }]

[[oidc.clients]]
id = "projekte"
name = "Eigene Projekte"
public = true
redirect_uris = ["http://localhost/*", "https://*.disk.example.org:*/*"]
text = '''
[keine.tabelle]
'''

# Abschnitt danach
[helper]
socket = "/run/nasportal/helper.sock"
`

func TestOIDCClientsInvalidText(t *testing.T) {
	// "text" is not a client key: the configuration must be valid first
	dir := t.TempDir()
	p := filepath.Join(dir, "config.toml")
	os.WriteFile(p, []byte(strings.ReplaceAll(oidcTestConfig, "@DIR@", dir)), 0o640)
	s := &OIDCClientStore{ConfigPath: p, SecretDir: filepath.Join(dir, "oidc"), BackupDir: filepath.Join(dir, "backup"), GID: -1}
	if _, err := s.List(); model.KindOf(err) != model.KindConflict {
		t.Fatalf("invalid configuration: %v", err)
	}
}

type oidcFixture struct {
	t     *testing.T
	dir   string
	path  string
	c     Client
	ctx   context.Context
	log   *audit.Log
	store *OIDCClientStore
}

func newOIDCFixture(t *testing.T) *oidcFixture {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "config.toml")
	text := strings.ReplaceAll(oidcTestConfig, "@DIR@", dir)
	text = strings.Replace(text, "text = '''\n[keine.tabelle]\n'''\n", "", 1)
	if err := os.WriteFile(p, []byte(text), 0o640); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(dir, "oidc"), 0o750)
	if err := os.WriteFile(filepath.Join(dir, "oidc", "immich.secret"), []byte("immich-geheimnis-0123456789\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	cfg.Admin.BackupDir = filepath.Join(dir, "backup")
	cfg.Helper.AllowedGroup = ""
	d := NewDirect(cfg)
	d.ConfigPath = p
	log := &audit.Log{Path: filepath.Join(dir, "audit.log")}
	sock := filepath.Join(dir, "h.sock")
	ln, _, err := Listen(sock, "")
	if err != nil {
		t.Fatal(err)
	}
	srv := &Server{Backend: d, AllowGID: os.Getgid(), Audit: log}
	go srv.Serve(ln)
	t.Cleanup(func() { ln.Close() })
	return &oidcFixture{t: t, dir: dir, path: p, c: Client{Socket: sock}, log: log, store: d.oidcStore(),
		ctx: WithActor(context.Background(), model.Actor{User: "alice", IP: "192.168.1.30"})}
}

func (f *oidcFixture) text() string {
	b, err := os.ReadFile(f.path)
	if err != nil {
		f.t.Fatal(err)
	}
	return string(b)
}

func TestOIDCClientsThroughHelper(t *testing.T) {
	f := newOIDCFixture(t)
	st, err := f.c.OIDCClients(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.Problem != "" || st.Issuer != "https://disk.example.org:5001" || len(st.Clients) != 2 {
		t.Fatalf("list: %+v", st)
	}
	if im := st.Clients[0]; im.ID != "immich" || !im.SecretOK || im.Claims["immich_role"].Default != "user" || st.Clients[1].RequirePKCE != true {
		t.Fatalf("entries: %+v", st.Clients)
	}

	// create a confidential client
	spec := OIDCClientSpec{ID: "paperless", Name: "Paperless", RequirePKCE: true,
		RedirectURIs: []string{"http://nas1:8777/accounts/oidc/nasportal/login/callback/"}, AllowedGroups: []string{"administrators"}}
	st, err = f.c.OIDCClientCreate(f.ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Secret) != 43 || len(st.Clients) != 3 || st.Clients[2].ID != "paperless" || !st.Clients[2].SecretOK {
		t.Fatalf("create: %+v", st)
	}
	secret := st.Secret
	sf := filepath.Join(f.dir, "oidc", "paperless.secret")
	if b, _ := os.ReadFile(sf); strings.TrimSpace(string(b)) != secret {
		t.Fatal("secret file content")
	}
	if fi, _ := os.Stat(sf); fi.Mode().Perm() != 0o640 {
		t.Fatalf("secret mode %v", fi.Mode())
	}
	if fi, _ := os.Stat(f.path); fi.Mode().Perm() != 0o640 {
		t.Fatalf("config mode %v", fi.Mode())
	}
	txt := f.text()
	for _, keep := range []string{"# Portal – von Hand gepflegt", `title = "Test-NAS" # Kommentar hinter dem Wert`, "# Immich (exakte Adressen)",
		`"app.immich:///oauth-callback", # Handy-App`, "# Abschnitt danach\n[helper]"} {
		if !strings.Contains(txt, keep) {
			t.Fatalf("lost %q:\n%s", keep, txt)
		}
	}
	// the new block comes after the last client, before the next section
	if i, j, k := strings.Index(txt, `id = "projekte"`), strings.Index(txt, `id = "paperless"`), strings.Index(txt, "[helper]"); !(i < j && j < k) {
		t.Fatalf("order:\n%s", txt)
	}
	if _, err := f.c.OIDCClientCreate(f.ctx, spec); model.KindOf(err) != model.KindConflict {
		t.Fatalf("duplicate: %v", err)
	}

	// update: name, URIs; claims and secret file of immich stay
	upd := OIDCClientSpec{ID: "immich", Name: "Immich Fotos", RedirectURIs: []string{"app.immich:///oauth-callback", "https://fotos.example.org/auth/login"},
		AllowedGroups: []string{"administrators", "users"}}
	st, err = f.c.OIDCClientUpdate(f.ctx, upd)
	if err != nil {
		t.Fatal(err)
	}
	im := st.Clients[0]
	if im.Name != "Immich Fotos" || len(im.RedirectURIs) != 2 || im.SecretFile != filepath.Join(f.dir, "oidc", "immich.secret") ||
		im.Claims["immich_role"].ByGroup[0].Value != "admin" || st.Secret != "" {
		t.Fatalf("update: %+v", im)
	}
	if !strings.Contains(f.text(), "# Immich (exakte Adressen)\n[[oidc.clients]]\nid = \"immich\"") {
		t.Fatalf("comment above the block:\n%s", f.text())
	}

	// public → confidential gets a secret, confidential → public loses it
	st, err = f.c.OIDCClientUpdate(f.ctx, OIDCClientSpec{ID: "projekte", Name: "Projekte", RedirectURIs: []string{"http://localhost/*"}})
	if err != nil || len(st.Secret) != 43 || st.Clients[1].Public || !st.Clients[1].SecretOK {
		t.Fatalf("to confidential: %+v %v", st, err)
	}
	st, err = f.c.OIDCClientUpdate(f.ctx, OIDCClientSpec{ID: "projekte", Name: "Projekte", Public: true, RedirectURIs: []string{"http://localhost/*"}})
	if err != nil || st.Secret != "" || !st.Clients[1].Public || st.Clients[1].SecretFile != "" || !st.Clients[1].RequirePKCE {
		t.Fatalf("to public: %+v %v", st, err)
	}
	if _, err := os.Stat(filepath.Join(f.dir, "oidc", "projekte.secret")); !os.IsNotExist(err) {
		t.Fatalf("secret of a public client left: %v", err)
	}

	// new secret
	st, err = f.c.OIDCClientSecret(f.ctx, "paperless")
	if err != nil || len(st.Secret) != 43 || st.Secret == secret {
		t.Fatalf("secret: %+v %v", st, err)
	}
	if b, _ := os.ReadFile(sf); strings.TrimSpace(string(b)) != st.Secret {
		t.Fatal("new secret not written")
	}
	secret2 := st.Secret
	if _, err := f.c.OIDCClientSecret(f.ctx, "projekte"); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("secret of a public client: %v", err)
	}

	// delete with confirmation
	if _, err := f.c.OIDCClientDelete(f.ctx, "paperless", "Paperless"); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("wrong confirmation: %v", err)
	}
	st, err = f.c.OIDCClientDelete(f.ctx, "paperless", "paperless")
	if err != nil || len(st.Clients) != 2 {
		t.Fatalf("delete: %+v %v", st, err)
	}
	if _, err := os.Stat(sf); !os.IsNotExist(err) {
		t.Fatal("secret file of a deleted client left")
	}
	if strings.Contains(f.text(), "paperless") {
		t.Fatalf("block left:\n%s", f.text())
	}
	if _, err := config.Load(f.path); err != nil {
		t.Fatal(err)
	}

	// backups, audit
	sets, _ := os.ReadDir(filepath.Join(f.dir, "backup"))
	if len(sets) < 5 {
		t.Fatalf("backup sets: %d", len(sets))
	}
	raw, _ := os.ReadFile(f.log.Path)
	if strings.Contains(string(raw), secret) || strings.Contains(string(raw), secret2) || strings.Contains(string(raw), "immich-geheimnis") {
		t.Fatal("secret in the audit log")
	}
	entries, _ := f.c.AuditTail(f.ctx, 20)
	var acts []string
	for _, e := range entries {
		acts = append(acts, e.Action)
		if e.User != "alice" {
			t.Fatalf("actor: %+v", e)
		}
	}
	want := "oidc.client.create,oidc.client.create,oidc.client.update,oidc.client.update,oidc.client.update,oidc.client.secret,oidc.client.secret,oidc.client.delete,oidc.client.delete"
	if strings.Join(acts, ",") != want {
		t.Fatalf("audit: %v", acts)
	}
}

func TestOIDCClientsRefused(t *testing.T) {
	f := newOIDCFixture(t)
	before := f.text()
	bad := []OIDCClientSpec{
		{ID: "../etc/passwd", RedirectURIs: []string{"https://a.example.org/cb"}},
		{ID: "..", RedirectURIs: []string{"https://a.example.org/cb"}},
		{ID: "a/b", RedirectURIs: []string{"https://a.example.org/cb"}},
		{ID: "neu", RedirectURIs: nil},
		{ID: "neu", RedirectURIs: []string{"http://example.org/cb"}},         // http outside the home network
		{ID: "neu", RedirectURIs: []string{"https://*.org/cb"}},              // too broad
		{ID: "neu", RedirectURIs: []string{"https://a.example.org/cb#x"}},    // fragment
		{ID: "neu", RedirectURIs: []string{"https://a.example.org/cb\n[x]"}}, // injection
		{ID: "neu", RedirectURIs: []string{"javascript:alert(1)"}},           // scheme
		{ID: "neu", RedirectURIs: []string{"https://a.example.org/a/*/b"}},   // "*" in the middle
		{ID: "neu", Name: "x\"\n[helper]\nsocket = \"/tmp/x\"", RedirectURIs: []string{"https://a.example.org/cb"}},
		{ID: "neu", RedirectURIs: []string{"https://a.example.org/cb"}, AllowedGroups: []string{"a b"}},
		{ID: "neu", RedirectURIs: []string{"https://a.example.org/cb", "https://a.example.org/cb"}},
	}
	for _, spec := range bad {
		if _, err := f.c.OIDCClientCreate(f.ctx, spec); model.KindOf(err) != model.KindInvalid {
			t.Errorf("%+v: %v", spec, err)
		}
	}
	if _, err := f.c.OIDCClientUpdate(f.ctx, OIDCClientSpec{ID: "fehlt", RedirectURIs: []string{"https://a.example.org/cb"}}); model.KindOf(err) != model.KindNotFound {
		t.Errorf("update unknown: %v", err)
	}
	if _, err := f.c.OIDCClientDelete(f.ctx, "../config.toml", "../config.toml"); model.KindOf(err) != model.KindNotFound {
		t.Errorf("delete path: %v", err)
	}
	if f.text() != before {
		t.Fatal("configuration changed by refused requests")
	}
	if entries, _ := os.ReadDir(filepath.Join(f.dir, "oidc")); len(entries) != 1 {
		t.Fatalf("files in the secret dir: %v", entries)
	}
}

func TestOIDCClientsUnusualFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.toml")
	// clients as inline array: shown, but not changed here
	os.WriteFile(p, []byte("[oidc]\nissuer = \"https://nas.example.org\"\nclients = [{ id = \"a\", public = true, redirect_uris = [\"https://a.example.org/cb\"] }]\n"), 0o600)
	s := &OIDCClientStore{ConfigPath: p, SecretDir: filepath.Join(dir, "oidc"), BackupDir: filepath.Join(dir, "backup"), GID: -1}
	st, err := s.List()
	if err != nil || len(st.Clients) != 1 || st.Problem == "" {
		t.Fatalf("list: %+v %v", st, err)
	}
	if _, err := s.Create(OIDCClientSpec{ID: "b", Public: true, RedirectURIs: []string{"https://b.example.org/cb"}}); model.KindOf(err) != model.KindConflict {
		t.Fatalf("create: %v", err)
	}
	// empty file: the first client is appended
	os.WriteFile(p, nil, 0o600)
	st, err = s.Create(OIDCClientSpec{ID: "b", Public: true, Name: `Name mit "Anführung" \ und ä`, RedirectURIs: []string{"https://b.example.org/cb"}})
	if err != nil || len(st.Clients) != 1 || st.Clients[0].Name != `Name mit "Anführung" \ und ä` {
		t.Fatalf("create in empty file: %+v %v", st, err)
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode changed: %v", fi.Mode())
	}
}

func TestOIDCRenderRoundTrip(t *testing.T) {
	cl := config.OIDCClient{ID: "x.y-1", Name: "Ä \"q\" \\ x", SecretFile: "/etc/nasportal/oidc/x.secret",
		RedirectURIs: []string{"https://a.example.org/cb?x=1&y=%20", "http://[::1]/cb"}, PostLogoutRedirectURIs: []string{"https://a.example.org/"},
		AllowedGroups: []string{"a", "b"}, RequirePKCE: true,
		Claims: map[string]config.OIDCClaim{"role.x:y": {Default: "u", ByGroup: []config.OIDCClaimRule{{Group: "a", Value: "admin \"x\""}}}, "z": {Default: "1"}}}
	c, err := config.Parse([]byte(strings.Join(renderClient(cl), "\n")))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(normClient(c.OIDC.Clients[0]), normClient(cl)) {
		t.Fatalf("round trip:\n%+v\n%+v", c.OIDC.Clients[0], cl)
	}
}

func TestScanTOML(t *testing.T) {
	lines := strings.Split(`a = [
  "[x]",
  ['[y]'],
]
b = """
[z]
"""
c = '''
[[w]]'''
d = "# [kein]" # [kommentar]
  [ oidc . "clients" . 'claims' ] # x
[[oidc.clients]]`, "\n")
	_, heads, err := scanTOML(lines)
	if err != nil {
		t.Fatal(err)
	}
	if len(heads) != 2 || !reflect.DeepEqual(heads[0].path, []string{"oidc", "clients", "claims"}) || heads[0].array ||
		!heads[1].array || heads[1].line != 11 {
		t.Fatalf("headers: %+v", heads)
	}
}

func TestCheckOIDCClientProblems(t *testing.T) {
	p := CheckOIDCClient(config.OIDCClient{ID: "ok", Public: true,
		RedirectURIs: []string{"https://a.example.org/cb", "ftp://x", "https://a.example.org/cb"}, AllowedGroups: []string{"gut", "9schlecht"}})
	got := map[string]bool{}
	for _, x := range p {
		got[x.Field+":"+string(rune('0'+x.Index))] = true
	}
	if !got["redirect_uris:1"] || !got["redirect_uris:2"] || !got["allowed_groups:1"] || len(p) != 3 {
		t.Fatalf("problems: %+v", p)
	}
	if p := CheckOIDCClient(config.OIDCClient{ID: "ok", Public: true, RedirectURIs: []string{"http://nas1:*/*", "http://localhost/cb"}}); len(p) != 0 {
		t.Fatalf("valid patterns refused: %+v", p)
	}
}
