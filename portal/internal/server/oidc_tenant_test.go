package server

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"nasportal/internal/config"
)

const wikiCB = "https://wiki.meier.example.org/cb"

// Tenant accounts in the sign-in service: claims, groups and the policy "allowed_tenants".
func writeSecret(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(strings.TrimSuffix(filepath.Base(path), ".secret")+"-geheimnis-0123456789\n"), 0o640); err != nil {
		t.Fatal(err)
	}
}

func newOIDCTenantEnv(t *testing.T) *oidcEnv {
	e := newOIDCEnvWith(t, func(cfg *config.Config) {
		cfg.Tenants.Enabled = true
		dir := cfg.Server.StateDir
		for _, id := range []string{"wiki", "wiki2", "offen"} {
			writeSecret(t, filepath.Join(dir, id+".secret"))
		}
		cfg.OIDC.Clients = append(cfg.OIDC.Clients,
			config.OIDCClient{ID: "wiki", SecretFile: filepath.Join(dir, "wiki.secret"), RedirectURIs: []string{wikiCB}, AllowedTenants: []string{"meier"}},
			config.OIDCClient{ID: "wiki2", SecretFile: filepath.Join(dir, "wiki2.secret"), RedirectURIs: []string{wikiCB}, AllowedTenants: []string{"werkstatt"}},
			config.OIDCClient{ID: "offen", SecretFile: filepath.Join(dir, "offen.secret"), RedirectURIs: []string{wikiCB}})
	})
	for _, id := range []string{"wiki", "wiki2", "offen"} {
		e.secrets[id] = id + "-geheimnis-0123456789"
	}
	return e
}

func (e *oidcEnv) authFor(client, scope string) string {
	return authorizeURL(e.iss, map[string]string{"client_id": client, "redirect_uri": wikiCB, "response_type": "code", "scope": scope, "state": "z"})
}

func TestOIDCTenantClaimsAndPolicy(t *testing.T) {
	e := newOIDCTenantEnv(t)
	ben, _ := e.login("meier.ben", pwBen, "")
	anna, _ := e.login("meier.anna", pwAnna, "")
	adm, _ := e.login("admin", "admin", "")

	code := e.code(e.authFor("wiki", "openid profile"), ben, wikiCB)
	tok := e.tokenBasic("wiki", e.secrets["wiki"], codeForm(code, wikiCB))
	if tok.code != 200 {
		t.Fatalf("token: %d %s", tok.code, tok.body)
	}
	idc := verifyRS256(t, e.jwks(), tok.json["id_token"].(string))
	if idc["tenant"] != "meier" || idc["tenant_role"] != "user" || strings.Join(groupsOf(idc["permissions"]), ",") != "files" {
		t.Errorf("claims: %v", idc)
	}
	if g := groupsOf(idc["groups"]); !containsStr(g, "t-meier") {
		t.Errorf("groups %v lack t-meier", g)
	}
	ui := e.do("GET", "/oidc/userinfo", "", nil, map[string]string{"Authorization": "Bearer " + tok.json["access_token"].(string)})
	if ui.json["tenant"] != "meier" || ui.json["tenant_role"] != "user" {
		t.Errorf("userinfo: %v", ui.json)
	}
	code = e.code(e.authFor("wiki", "openid groups"), anna, wikiCB)
	tok = e.tokenBasic("wiki", e.secrets["wiki"], codeForm(code, wikiCB))
	idc = verifyRS256(t, e.jwks(), tok.json["id_token"].(string))
	if idc["tenant_role"] != "admin" || len(groupsOf(idc["permissions"])) != 4 {
		t.Errorf("admin claims: %v", idc)
	}
	code = e.code(e.authFor("wiki", "openid"), ben, wikiCB)
	tok = e.tokenBasic("wiki", e.secrets["wiki"], codeForm(code, wikiCB))
	if idc = verifyRS256(t, e.jwks(), tok.json["id_token"].(string)); idc["tenant"] != nil || idc["groups"] != nil {
		t.Errorf("claims without a scope: %v", idc)
	}
	code = e.code(e.authFor("wiki", "openid tenant"), ben, wikiCB)
	tok = e.tokenBasic("wiki", e.secrets["wiki"], codeForm(code, wikiCB))
	if idc = verifyRS256(t, e.jwks(), tok.json["id_token"].(string)); idc["tenant"] != "meier" || idc["groups"] != nil {
		t.Errorf("tenant scope: %v", idc)
	}

	for _, c := range []struct{ name, url, cookie string }{
		{"meier user in the app of werkstatt", e.authFor("wiki2", "openid"), ben},
		{"meier admin in the app of werkstatt", e.authFor("wiki2", "openid"), anna},
		{"tenant user in an open app", e.authFor("offen", "openid"), ben},
		{"tenant admin in an app of the device", e.immichAuth(nil), anna},
		{"device admin in a tenant app", e.authFor("wiki", "openid"), adm},
	} {
		r := e.do("GET", c.url, c.cookie, nil, nil)
		if r.code != http.StatusFound || !strings.Contains(r.hdr.Get("Location"), "error=access_denied") {
			t.Errorf("%s: %d %s", c.name, r.code, r.hdr.Get("Location"))
		}
	}
	code = e.code(e.authFor("offen", "openid profile groups"), adm, wikiCB)
	tok = e.tokenBasic("offen", e.secrets["offen"], codeForm(code, wikiCB))
	idc = verifyRS256(t, e.jwks(), tok.json["id_token"].(string))
	if idc["tenant"] != nil || idc["tenant_role"] != nil || idc["permissions"] != nil || idc["groups"] == nil {
		t.Errorf("admin claims: %v", idc)
	}
	d := e.do("GET", "/.well-known/openid-configuration", "", nil, nil)
	if !containsStr(groupsOf(d.json["scopes_supported"]), "tenant") || !containsStr(groupsOf(d.json["claims_supported"]), "tenant_role") {
		t.Errorf("discovery: %s", d.body)
	}
}

// With tenants off nothing about tenants appears.
func TestOIDCNoTenantClaimsWhenOff(t *testing.T) {
	e := newOIDCEnv(t)
	adm, _ := e.login("admin", "admin", "")
	code := e.code(e.immichAuth(map[string]string{"scope": "openid profile groups"}), adm, immichCB)
	tok := e.tokenBasic("immich", e.secrets["immich"], codeForm(code, immichCB))
	idc := verifyRS256(t, e.jwks(), tok.json["id_token"].(string))
	if idc["tenant"] != nil || idc["tenant_role"] != nil || idc["permissions"] != nil {
		t.Errorf("tenant claims with tenants off: %v", idc)
	}
}
