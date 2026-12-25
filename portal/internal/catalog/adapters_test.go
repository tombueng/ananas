package catalog

// Tests of the SSO adapters of Karakeep, Homebox and Tandoor with the
// simulated Docker of customization_test.go: the fake app derives its public
// info endpoint from the anpassung.env the manager wrote.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func envOf(dir string) map[string]string {
	b, _ := os.ReadFile(filepath.Join(dir, EnvFile))
	return ParseCustomizationEnv(b)
}

func karakeepApp(n *fakeNAS, dir, path string) (int, string) {
	e := envOf(dir)
	if path != "/api/auth/providers" {
		return 200, "ok"
	}
	m := map[string]any{}
	if e["DISABLE_PASSWORD_AUTH"] != "true" {
		m["credentials"] = map[string]any{"id": "credentials"}
	}
	if e["OAUTH_WELLKNOWN_URL"] != "" && e["OAUTH_CLIENT_ID"] != "" {
		m["custom"] = map[string]any{"id": "custom", "name": e["OAUTH_PROVIDER_NAME"]}
	}
	b, _ := json.Marshal(m)
	return 200, string(b)
}

func homeboxApp(n *fakeNAS, dir, path string) (int, string) {
	e := envOf(dir)
	if path != "/api/v1/status" {
		return 200, "ok"
	}
	b, _ := json.Marshal(map[string]any{"allowRegistration": true, "oidc": map[string]any{
		"enabled": e["HBOX_OIDC_ENABLED"] == "true" && e["HBOX_OIDC_ISSUER_URL"] != "", "allowLocal": e["HBOX_OIDC_ALLOW_LOCAL_LOGIN"] != "false"}})
	return 200, string(b)
}

func tandoorApp(n *fakeNAS, dir, path string) (int, string) {
	e := envOf(dir)
	if path != "/accounts/login/" {
		return 200, "ok"
	}
	if strings.Contains(e["SOCIALACCOUNT_PROVIDERS"], `"provider_id":"portal"`) && strings.Contains(e["SOCIAL_PROVIDERS"], "openid_connect") {
		return 200, `<a href="/accounts/oidc/portal/login/?process=login">Portal</a>`
	}
	return 200, `<form></form>`
}

func TestSSOAdapters(t *testing.T) {
	const issuer = "https://nas.example.org:5001"
	const secret = "S3cretS3cretS3cretS3cretS3cretS3cretS3cr"
	cases := []struct {
		id, port, callback string
		app                func(*fakeNAS, string, string) (int, string)
		want               map[string]string
		absent             []string // keys that must not be set on a fresh run
	}{
		{"karakeep", "3041", "/api/auth/callback/custom", karakeepApp, map[string]string{
			"OAUTH_WELLKNOWN_URL": issuer + "/.well-known/openid-configuration", "OAUTH_CLIENT_ID": "karakeep",
			"OAUTH_CLIENT_SECRET": secret, "OAUTH_PROVIDER_NAME": "Portal", "DISABLE_NEW_RELEASE_CHECK": "true"},
			[]string{"DISABLE_PASSWORD_AUTH", "DISABLE_SIGNUPS"}},
		{"homebox", "7745", "/api/v1/users/login/oidc/callback", homeboxApp, map[string]string{
			"HBOX_OIDC_ENABLED": "true", "HBOX_OIDC_ISSUER_URL": issuer, "HBOX_OIDC_CLIENT_ID": "homebox",
			"HBOX_OIDC_CLIENT_SECRET": secret, "HBOX_OPTIONS_CHECK_GITHUB_RELEASE": "false"},
			[]string{"HBOX_OIDC_ALLOW_LOCAL_LOGIN"}},
		{"tandoor", "8109", "/accounts/oidc/portal/login/callback/", tandoorApp, map[string]string{
			"SOCIAL_PROVIDERS": "allauth.socialaccount.providers.openid_connect", "SOCIAL_DEFAULT_ACCESS": "1", "SOCIAL_DEFAULT_GROUP": "user"},
			nil},
	}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			sso := &fakeSSO{issuer: issuer, secret: secret}
			n := &fakeNAS{t: t, app: tc.app}
			m, dir := newTestManager(t, tc.id, sso, n)
			var lines []string
			st, err := m.PostRun(context.Background(), tc.id, PostRunOpts{Fresh: true}, func(s string) { lines = append(lines, s) })
			if err != nil || st.SSO != "active" {
				t.Fatalf("%v %+v", err, st)
			}
			env := envOf(dir)
			for k, v := range tc.want {
				if env[k] != v {
					t.Errorf("%s = %q, want %q", k, env[k], v)
				}
			}
			for _, k := range tc.absent {
				if _, ok := env[k]; ok {
					t.Errorf("%s must not be set without request", k)
				}
			}
			if tc.id == "tandoor" {
				// Tandoor reads the value with ast.literal_eval: valid JSON without true/false/null
				v := env["SOCIALACCOUNT_PROVIDERS"]
				var any map[string]any
				if json.Unmarshal([]byte(v), &any) != nil || strings.Contains(v, "true") || strings.Contains(v, "false") || strings.Contains(v, "null") {
					t.Errorf("SOCIALACCOUNT_PROVIDERS not a plain literal: %s", v)
				}
				if !strings.Contains(v, `"secret":"`+secret+`"`) || !strings.Contains(v, issuer+"/.well-known/openid-configuration") {
					t.Errorf("SOCIALACCOUNT_PROVIDERS: %s", v)
				}
			}
			// redirect URIs: LAN address and host name, with the callback path of the app
			c := sso.got[0]
			if c.ID != tc.id || len(c.AllowedGroups) != 1 || c.AllowedGroups[0] != "administrators" {
				t.Fatalf("client %+v", c)
			}
			want := map[string]bool{"http://192.168.1.52:" + tc.port + tc.callback: true, "http://nas1:" + tc.port + tc.callback: true}
			for _, u := range c.RedirectURIs {
				delete(want, u)
			}
			if len(want) != 0 {
				t.Fatalf("redirect URIs %v", c.RedirectURIs)
			}
			if ParseEnv(readFile(filepath.Join(dir, ".env")))["SSO_HOST"] != "nas.example.org" {
				t.Fatalf(".env: %s", readFile(filepath.Join(dir, ".env")))
			}
			// the secret is neither in the state file nor in the protocol
			raw := string(readFile(filepath.Join(dir, CustomizationFile)))
			if strings.Contains(raw, secret) || strings.Contains(strings.Join(lines, "\n"), secret) {
				t.Fatal("secret in protocol")
			}
			// the second run changes nothing and restarts nothing
			before := len(n.calls)
			st2, err := m.PostRun(context.Background(), tc.id, PostRunOpts{}, nil)
			if err != nil || st2.SSO != "active" {
				t.Fatalf("%v %+v", err, st2)
			}
			for _, call := range n.calls[before:] {
				if strings.Contains(call, " up ") {
					t.Fatalf("second run restarted the app: %s", call)
				}
			}
		})
	}
}

// Local sign-in goes off only on request, and only where the app can do it.
func TestSSOAdaptersLocalOff(t *testing.T) {
	const issuer = "https://nas.example.org:5001"
	for _, tc := range []struct {
		id  string
		app func(*fakeNAS, string, string) (int, string)
		key string
	}{{"karakeep", karakeepApp, "DISABLE_PASSWORD_AUTH"}, {"homebox", homeboxApp, "HBOX_OIDC_ALLOW_LOCAL_LOGIN"}} {
		t.Run(tc.id, func(t *testing.T) {
			sso := &fakeSSO{issuer: issuer, secret: "S3cretS3cretS3cretS3cretS3cretS3cretS3cr"}
			n := &fakeNAS{t: t, app: tc.app}
			m, dir := newTestManager(t, tc.id, sso, n)
			off := true
			st, err := m.PostRun(context.Background(), tc.id, PostRunOpts{LocalOff: &off}, nil)
			if err != nil || st.SSO != "active" || !st.LocalOff {
				t.Fatalf("%v %+v", err, st)
			}
			if _, ok := envOf(dir)[tc.key]; !ok {
				t.Fatalf("%s missing", tc.key)
			}
			on := false
			st, err = m.PostRun(context.Background(), tc.id, PostRunOpts{LocalOff: &on}, nil)
			if err != nil || st.LocalOff {
				t.Fatalf("%v %+v", err, st)
			}
			if _, ok := envOf(dir)[tc.key]; ok {
				t.Fatalf("%s still set after --lokal-an", tc.key)
			}
		})
	}
}

// A check that does not show the provider rolls the app back (Tandoor page without the link).
func TestSSOAdapterRollsBackWhenCheckFails(t *testing.T) {
	sso := &fakeSSO{issuer: "https://nas.example.org:5001", secret: "S3cretS3cretS3cretS3cretS3cretS3cretS3cr"}
	n := &fakeNAS{t: t, app: func(*fakeNAS, string, string) (int, string) { return 200, "<form></form>" }}
	m, dir := newTestManager(t, "tandoor", sso, n)
	st, err := m.PostRun(context.Background(), "tandoor", PostRunOpts{Fresh: true}, nil)
	if err != nil || st.SSO != "incomplete" {
		t.Fatalf("%v %+v", err, st)
	}
	if _, ok := envOf(dir)["SOCIALACCOUNT_PROVIDERS"]; ok {
		t.Fatal("settings not rolled back")
	}
}
