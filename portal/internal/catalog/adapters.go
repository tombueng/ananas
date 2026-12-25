package catalog

// Adapters of the catalogue apps: the SSO settings of each app, taken from the
// source or documentation of the pinned image version. The adapters only name
// settings and read public info endpoints; the customization engine does the
// careful part (backup, restart, wait, check, roll back).

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

func init() {
	for _, a := range []Adapter{vikunja, gitea, forgejo, grafana, miniflux, gotify, mealie, linkding, paperless, komga, actual, readeck, linkwarden, karakeep, homebox, tandoor} {
		register(a)
	}
}

// ---------------- helpers ----------------

func tz(c *Ctx) string {
	if v := c.Env["TZ"]; v != "" {
		return v
	}
	return "Europe/Berlin"
}

// origin returns scheme://host[:port] of a URL.
func origin(u string) string {
	p, err := url.Parse(u)
	if err != nil || p.Host == "" {
		return u
	}
	return p.Scheme + "://" + p.Host
}

// getJSON decodes an answer into a generic map (nil on any problem).
func getJSON(ctx context.Context, c *Ctx, path string) map[string]any {
	var m map[string]any
	if c.JSON(ctx, path, &m) != nil {
		return nil
	}
	return m
}

// dig reads a.b.c of decoded JSON.
func dig(m any, path string) any {
	for _, k := range strings.Split(path, ".") {
		mm, ok := m.(map[string]any)
		if !ok {
			return nil
		}
		m = mm[k]
	}
	return m
}

func digBool(m any, path string) (val, found bool) {
	b, ok := dig(m, path).(bool)
	return b, ok
}

// page fetches an HTML page; "" if it does not answer 200.
func page(ctx context.Context, c *Ctx, path string) string {
	code, b, err := c.Get(ctx, path)
	if err != nil || code != 200 {
		return ""
	}
	return string(b)
}

func no(why string) Finding { return Finding{Text: why} }

// ---------------- Vikunja ----------------
// Providers by environment (VIKUNJA_AUTH_OPENID_PROVIDERS_<KEY>_*), checked live:
// /api/v1/info lists the provider as soon as the container can reach the
// discovery document, so the check proves the whole path.

var vikunja = Adapter{
	Name:         "vikunja",
	CallbackPath: "/auth/openid/portal",
	Basis: func(c *Ctx) map[string]string {
		return map[string]string{
			"VIKUNJA_SERVICE_TIMEZONE":           tz(c),
			"VIKUNJA_DEFAULTSETTINGS_TIMEZONE":   tz(c),
			"VIKUNJA_DEFAULTSETTINGS_LANGUAGE":   "de-DE",
			"VIKUNJA_DEFAULTSETTINGS_WEEK_START": "1",
		}
	},
	SSOEnv: func(c *Ctx, s SSOInfo) map[string]string {
		p := "VIKUNJA_AUTH_OPENID_PROVIDERS_PORTAL_"
		return map[string]string{
			"VIKUNJA_AUTH_OPENID_ENABLED": "true",
			p + "NAME":                    s.Name,
			p + "AUTHURL":                 s.Issuer,
			p + "CLIENTID":                s.ClientID,
			p + "CLIENTSECRET":            s.Secret,
			p + "SCOPE":                   "openid profile email",
			// an existing local account with the same e-mail address is taken over
			p + "EMAILFALLBACK": "true",
		}
	},
	Harden: func(c *Ctx, s SSOInfo, localOff bool) map[string]string {
		m := map[string]string{"VIKUNJA_SERVICE_ENABLEREGISTRATION": "false"}
		if localOff {
			m["VIKUNJA_AUTH_LOCAL_ENABLED"] = "false"
		}
		return m
	},
	Check: func(ctx context.Context, c *Ctx) Finding {
		info := getJSON(ctx, c, "/api/v1/info")
		if info == nil {
			return no("/api/v1/info antwortet nicht")
		}
		en, _ := digBool(info, "auth.openid_connect.enabled")
		provs, _ := dig(info, "auth.openid_connect.providers").([]any)
		if !en || len(provs) == 0 {
			return no("/api/v1/info nennt keinen OpenID-Anbieter (Anbieter vom Container aus nicht erreichbar?)")
		}
		reg, _ := digBool(info, "auth.local.registration_enabled")
		loc, ok := digBool(info, "auth.local.enabled")
		return Finding{SSOActive: true, RegistrationOff: !reg, LocalOff: ok && !loc}
	},
}

// ---------------- Gitea and Forgejo ----------------
// The OpenID source lives in the database; the documented way is
// "<bin> admin auth add-oauth" in the running container.

func giteaLike(name, bin, prefix, localOffSetting string) Adapter {
	return Adapter{
		Name:         name,
		CallbackPath: "/user/oauth2/portal/callback",
		Basis: func(c *Ctx) map[string]string {
			return map[string]string{
				prefix + "time__DEFAULT_UI_LOCATION":    tz(c),
				prefix + "cron.update_checker__ENABLED": "false",
				prefix + "security__INSTALL_LOCK":       "true",
			}
		},
		Ready: func(ctx context.Context, c *Ctx) string {
			code, _, err := c.Get(ctx, "/user/login")
			if err != nil || code != 200 {
				return "Die Einrichtungsseite ist noch nicht durchlaufen (die App leitet auf /install). Erst das Administratorkonto anlegen, dann die Anpassung erneut ausführen."
			}
			return ""
		},
		SSOEnv: func(c *Ctx, s SSOInfo) map[string]string {
			return map[string]string{
				prefix + "oauth2_client__ENABLE_AUTO_REGISTRATION": "true",
				prefix + "oauth2_client__USERNAME":                 "preferred_username",
				prefix + "oauth2_client__ACCOUNT_LINKING":          "auto",
				prefix + "oauth2_client__OPENID_CONNECT_SCOPES":    "openid profile email groups",
				prefix + "oauth2_client__UPDATE_AVATAR":            "false",
			}
		},
		SSOExec: func(ctx context.Context, c *Ctx, s SSOInfo) error {
			out, err := c.Exec(ctx, "git", name, bin, "admin", "auth", "list")
			if err != nil {
				return fmt.Errorf("%s admin auth list: %w", bin, err)
			}
			id := ""
			for _, ln := range strings.Split(out, "\n") {
				f := strings.Fields(ln)
				if len(f) >= 2 && f[1] == "portal" {
					id = f[0]
				}
			}
			args := []string{bin, "admin", "auth", "add-oauth"}
			if id != "" {
				args = []string{bin, "admin", "auth", "update-oauth", "--id", id}
			}
			args = append(args, "--name", "portal", "--provider", "openidConnect", "--key", s.ClientID, "--secret", s.Secret,
				"--auto-discover-url", s.Issuer+"/.well-known/openid-configuration",
				"--scopes", "openid", "--scopes", "profile", "--scopes", "email", "--scopes", "groups",
				"--group-claim-name", "groups", "--admin-group", "administrators")
			if _, err := c.Exec(ctx, "git", name, args...); err != nil {
				return err
			}
			return nil
		},
		Harden: func(c *Ctx, s SSOInfo, localOff bool) map[string]string {
			m := map[string]string{prefix + "service__DISABLE_REGISTRATION": "true"}
			if localOff {
				m[prefix+localOffSetting[:strings.Index(localOffSetting, "=")]] = localOffSetting[strings.Index(localOffSetting, "=")+1:]
			}
			return m
		},
		Check: func(ctx context.Context, c *Ctx) Finding {
			p := page(ctx, c, "/user/login")
			if !strings.Contains(p, "/user/oauth2/portal") {
				return no("die Anmeldeseite zeigt keinen Portal-Knopf (Quelle fehlt oder Anbieter nicht erreichbar)")
			}
			return Finding{SSOActive: true, RegistrationOff: !strings.Contains(p, "/user/sign_up"),
				LocalOff: !strings.Contains(p, `name="password"`)}
		},
	}
}

var gitea = giteaLike("gitea", "gitea", "GITEA__", "service__ENABLE_PASSWORD_SIGNIN_FORM=false")
var forgejo = giteaLike("forgejo", "forgejo", "FORGEJO__", "service__ENABLE_INTERNAL_SIGNIN=false")

// ---------------- Grafana ----------------

var grafana = Adapter{
	Name:         "grafana",
	CallbackPath: "/login/generic_oauth",
	Basis: func(c *Ctx) map[string]string {
		return map[string]string{
			"GF_SERVER_ROOT_URL":                    c.Base + "/",
			"GF_USERS_DEFAULT_LANGUAGE":             "de-DE",
			"GF_DATE_FORMATS_DEFAULT_TIMEZONE":      tz(c),
			"GF_ANALYTICS_CHECK_FOR_UPDATES":        "false",
			"GF_ANALYTICS_CHECK_FOR_PLUGIN_UPDATES": "false",
		}
	},
	SSOEnv: func(c *Ctx, s SSOInfo) map[string]string {
		p := "GF_AUTH_GENERIC_OAUTH_"
		return map[string]string{
			p + "ENABLED":                    "true",
			p + "NAME":                       s.Name,
			p + "CLIENT_ID":                  s.ClientID,
			p + "CLIENT_SECRET":              s.Secret,
			p + "SCOPES":                     "openid profile email groups",
			p + "AUTH_URL":                   s.Auth,
			p + "TOKEN_URL":                  s.Token,
			p + "API_URL":                    s.Userinfo,
			p + "USE_PKCE":                   "true",
			p + "AUTH_STYLE":                 "InParams",
			p + "ALLOW_SIGN_UP":              "true",
			p + "LOGIN_ATTRIBUTE_PATH":       "preferred_username",
			p + "NAME_ATTRIBUTE_PATH":        "name",
			p + "EMAIL_ATTRIBUTE_PATH":       "email",
			p + "ROLE_ATTRIBUTE_PATH":        "contains(groups[*], 'administrators') && 'GrafanaAdmin' || 'Viewer'",
			p + "ALLOW_ASSIGN_GRAFANA_ADMIN": "true",
		}
	},
	Harden: func(c *Ctx, s SSOInfo, localOff bool) map[string]string {
		m := map[string]string{"GF_USERS_ALLOW_SIGN_UP": "false"}
		if localOff {
			m["GF_AUTH_DISABLE_LOGIN_FORM"] = "true"
		}
		return m
	},
	Check: func(ctx context.Context, c *Ctx) Finding {
		p := page(ctx, c, "/login")
		if !strings.Contains(p, "generic_oauth") {
			return no("die Anmeldeseite kennt generic_oauth nicht")
		}
		return Finding{SSOActive: true, RegistrationOff: true, LocalOff: strings.Contains(p, `"disableLoginForm":true`)}
	},
}

// ---------------- Miniflux ----------------

var miniflux = Adapter{
	Name:         "miniflux",
	CallbackPath: "/oauth2/oidc/callback",
	Basis: func(c *Ctx) map[string]string {
		return map[string]string{"BASE_URL": c.Base}
	},
	SSOEnv: func(c *Ctx, s SSOInfo) map[string]string {
		return map[string]string{
			"OAUTH2_PROVIDER":                "oidc",
			"OAUTH2_OIDC_DISCOVERY_ENDPOINT": s.Issuer,
			"OAUTH2_CLIENT_ID":               s.ClientID,
			"OAUTH2_CLIENT_SECRET":           s.Secret,
			"OAUTH2_REDIRECT_URL":            s.Callback,
			"OAUTH2_OIDC_PROVIDER_NAME":      s.Name,
			"OAUTH2_USER_CREATION":           "1",
			"OAUTH2_ADDITIONAL_SCOPES":       "groups",
			"OAUTH2_GROUP_CLAIM":             "groups",
			"OAUTH2_ADMIN_GROUP":             "administrators",
		}
	},
	Harden: func(c *Ctx, s SSOInfo, localOff bool) map[string]string {
		if localOff {
			return map[string]string{"DISABLE_LOCAL_AUTH": "1"}
		}
		return nil
	},
	Check: func(ctx context.Context, c *Ctx) Finding {
		p := page(ctx, c, "/login")
		if !strings.Contains(p, "/oauth2/oidc/redirect") {
			return no("die Anmeldeseite zeigt keinen Portal-Link")
		}
		return Finding{SSOActive: true, RegistrationOff: true, LocalOff: !strings.Contains(p, `name="password"`)}
	},
}

// ---------------- Gotify ----------------
// Gotify stops at start when the provider cannot be reached; the restart
// policy of the template starts it again, and the engine rolls back when the
// check after the change fails.

var gotify = Adapter{
	Name:         "gotify",
	CallbackPath: "/auth/oidc/callback",
	SSOEnv: func(c *Ctx, s SSOInfo) map[string]string {
		return map[string]string{
			"GOTIFY_OIDC_ENABLED":       "true",
			"GOTIFY_OIDC_ISSUER":        s.Issuer,
			"GOTIFY_OIDC_CLIENTID":      s.ClientID,
			"GOTIFY_OIDC_CLIENTSECRET":  s.Secret,
			"GOTIFY_OIDC_REDIRECTURL":   s.Callback,
			"GOTIFY_OIDC_SCOPES":        "openid,profile,email,groups",
			"GOTIFY_OIDC_USERNAMECLAIM": "preferred_username",
			"GOTIFY_OIDC_AUTOREGISTER":  "true",
			"GOTIFY_OIDC_GROUPS_CLAIM":  "groups",
			"GOTIFY_OIDC_GROUPS_ADMIN":  "administrators",
			"GOTIFY_OIDC_IDP_NAME":      s.Name,
		}
	},
	Harden: func(c *Ctx, s SSOInfo, localOff bool) map[string]string {
		m := map[string]string{"GOTIFY_REGISTRATION": "false"}
		if localOff {
			m["GOTIFY_LOCALAUTH_ENABLED"] = "false"
		}
		return m
	},
	Check: func(ctx context.Context, c *Ctx) Finding {
		info := getJSON(ctx, c, "/gotifyinfo")
		if on, _ := digBool(info, "oidc"); !on {
			return no("/gotifyinfo meldet oidc: false")
		}
		reg, _ := digBool(info, "register")
		loc, ok := digBool(info, "localAuth")
		return Finding{SSOActive: true, RegistrationOff: !reg, LocalOff: ok && !loc}
	},
}

// ---------------- Mealie ----------------

var mealie = Adapter{
	Name:         "mealie",
	CallbackPath: "/login",
	SSOEnv: func(c *Ctx, s SSOInfo) map[string]string {
		return map[string]string{
			"OIDC_AUTH_ENABLED":      "true",
			"OIDC_CONFIGURATION_URL": s.Issuer + "/.well-known/openid-configuration",
			"OIDC_CLIENT_ID":         s.ClientID,
			"OIDC_CLIENT_SECRET":     s.Secret,
			"OIDC_PROVIDER_NAME":     s.Name,
			"OIDC_SIGNUP_ENABLED":    "true",
			"OIDC_ADMIN_GROUP":       "administrators",
			"OIDC_GROUPS_CLAIM":      "groups",
			"OIDC_USER_CLAIM":        "email",
			"OIDC_NAME_CLAIM":        "name",
		}
	},
	Harden: func(c *Ctx, s SSOInfo, localOff bool) map[string]string {
		if localOff {
			return map[string]string{"ALLOW_PASSWORD_LOGIN": "false"}
		}
		return nil
	},
	Check: func(ctx context.Context, c *Ctx) Finding {
		info := getJSON(ctx, c, "/api/app/about")
		if on, _ := digBool(info, "enableOidc"); !on {
			return no("/api/app/about meldet enableOidc: false")
		}
		reg, _ := digBool(info, "allowSignup")
		loc, ok := digBool(info, "allowPasswordLogin")
		return Finding{SSOActive: true, RegistrationOff: !reg, LocalOff: ok && !loc}
	},
}

// ---------------- linkding ----------------

var linkding = Adapter{
	Name:         "linkding",
	CallbackPath: "/oidc/callback/",
	SSOEnv: func(c *Ctx, s SSOInfo) map[string]string {
		return map[string]string{
			"LD_ENABLE_OIDC":                 "True",
			"OIDC_OP_AUTHORIZATION_ENDPOINT": s.Auth,
			"OIDC_OP_TOKEN_ENDPOINT":         s.Token,
			"OIDC_OP_USER_ENDPOINT":          s.Userinfo,
			"OIDC_OP_JWKS_ENDPOINT":          s.JWKS,
			"OIDC_RP_CLIENT_ID":              s.ClientID,
			"OIDC_RP_CLIENT_SECRET":          s.Secret,
			"OIDC_RP_SIGN_ALGO":              "RS256",
			"OIDC_USERNAME_CLAIM":            "preferred_username",
			"LD_CSRF_TRUSTED_ORIGINS":        origin(c.Base),
		}
	},
	Harden: func(c *Ctx, s SSOInfo, localOff bool) map[string]string {
		if localOff {
			// hides the form only; the account password keeps working (documented)
			return map[string]string{"LD_DISABLE_LOGIN_FORM": "True"}
		}
		return nil
	},
	Check: func(ctx context.Context, c *Ctx) Finding {
		p := page(ctx, c, "/login/")
		if !strings.Contains(p, "/oidc/authenticate/") {
			return no("die Anmeldeseite zeigt keinen OIDC-Link")
		}
		return Finding{SSOActive: true, RegistrationOff: true}
	},
}

// ---------------- Paperless-ngx ----------------

var paperless = Adapter{
	Name:         "paperless",
	CallbackPath: "/accounts/oidc/portal/login/callback/",
	SSOEnv: func(c *Ctx, s SSOInfo) map[string]string {
		prov := map[string]any{"openid_connect": map[string]any{
			"SCOPE":              []string{"openid", "profile", "email", "groups"},
			"OAUTH_PKCE_ENABLED": true,
			"APPS": []any{map[string]any{"provider_id": "portal", "name": s.Name, "client_id": s.ClientID, "secret": s.Secret,
				"settings": map[string]any{"server_url": s.Issuer + "/.well-known/openid-configuration", "token_auth_method": "client_secret_basic"}}},
		}}
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(prov)
		return map[string]string{
			"PAPERLESS_APPS":                                "allauth.socialaccount.providers.openid_connect",
			"PAPERLESS_SOCIALACCOUNT_PROVIDERS":             strings.TrimSpace(b.String()),
			"PAPERLESS_SOCIAL_AUTO_SIGNUP":                  "true",
			"PAPERLESS_SOCIAL_ACCOUNT_SYNC_SUPERUSER_GROUP": "administrators",
		}
	},
	Harden: func(c *Ctx, s SSOInfo, localOff bool) map[string]string {
		if localOff {
			return map[string]string{"PAPERLESS_DISABLE_REGULAR_LOGIN": "true"}
		}
		return nil
	},
	Check: func(ctx context.Context, c *Ctx) Finding {
		cfg := getJSON(ctx, c, "/api/auth/headless/browser/v1/config")
		provs, _ := dig(cfg, "data.socialaccount.providers").([]any)
		if len(provs) == 0 {
			provs, _ = dig(cfg, "socialaccount.providers").([]any)
		}
		for _, p := range provs {
			if id, _ := dig(p, "id").(string); id == "portal" {
				return Finding{SSOActive: true, RegistrationOff: true}
			}
		}
		return no("die Konfiguration nennt den Anbieter portal nicht")
	},
}

// ---------------- Komga ----------------
// Komga reads the discovery document at start and exits when that fails;
// the check after the change catches it and the engine rolls back.

var komga = Adapter{
	Name:         "komga",
	CallbackPath: "/login/oauth2/code/portal",
	SSOEnv: func(c *Ctx, s SSOInfo) map[string]string {
		r := "SPRING_SECURITY_OAUTH2_CLIENT_REGISTRATION_PORTAL_"
		return map[string]string{
			"SPRING_SECURITY_OAUTH2_CLIENT_PROVIDER_PORTAL_ISSUER_URI": s.Issuer,
			r + "PROVIDER":                  "portal",
			r + "CLIENT_ID":                 s.ClientID,
			r + "CLIENT_SECRET":             s.Secret,
			r + "SCOPE":                     "openid,profile,email",
			r + "CLIENT_NAME":               s.Name,
			r + "AUTHORIZATION_GRANT_TYPE":  "authorization_code",
			"KOMGA_OAUTH2_ACCOUNT_CREATION": "true",
		}
	},
	Check: func(ctx context.Context, c *Ctx) Finding {
		code, b, err := c.Get(ctx, "/api/v1/oauth2/providers")
		if err != nil || code != 200 || !bytes.Contains(b, []byte(`"portal"`)) {
			return no("/api/v1/oauth2/providers nennt den Anbieter portal nicht")
		}
		return Finding{SSOActive: true, RegistrationOff: true}
	},
}

// ---------------- Actual Budget ----------------
// With OpenID the app switches its own login method at start. A budget
// already protected by a password is therefore only converted on request
// (--force); the first OpenID user then becomes the owner.

var actual = Adapter{
	Name:         "actual-budget",
	CallbackPath: "/openid/callback",
	Ready: func(ctx context.Context, c *Ctx) string {
		info := getJSON(ctx, c, "/account/needs-bootstrap")
		boot, _ := digBool(info, "data.bootstrapped")
		method, _ := dig(info, "data.loginMethod").(string)
		if boot && method != "openid" && !c.Enforce {
			return "Das Haushaltsbuch ist schon mit einem Passwort eingerichtet; die App schaltet bei OpenID ihre Anmeldeart um. Nur auf Anforderung (Anpassung mit --erzwingen); der erste Portal-Nutzer wird dann Eigentümer."
		}
		return ""
	},
	SSOEnv: func(c *Ctx, s SSOInfo) map[string]string {
		return map[string]string{
			"ACTUAL_OPENID_DISCOVERY_URL":   s.Issuer + "/.well-known/openid-configuration",
			"ACTUAL_OPENID_CLIENT_ID":       s.ClientID,
			"ACTUAL_OPENID_CLIENT_SECRET":   s.Secret,
			"ACTUAL_OPENID_SERVER_HOSTNAME": c.Base,
			"ACTUAL_USER_CREATION_MODE":     "login",
		}
	},
	Check: func(ctx context.Context, c *Ctx) Finding {
		info := getJSON(ctx, c, "/account/needs-bootstrap")
		meths, _ := dig(info, "data.availableLoginMethods").([]any)
		open, pw := false, false
		for _, m := range meths {
			name, _ := dig(m, "method").(string)
			act := dig(m, "active")
			on := act == true || act == float64(1)
			if name == "openid" && on {
				open = true
			}
			if name == "password" && on {
				pw = true
			}
		}
		if !open {
			return no("needs-bootstrap nennt openid nicht als aktive Anmeldeart")
		}
		return Finding{SSOActive: true, RegistrationOff: true, LocalOff: !pw}
	},
}

// ---------------- Readeck ----------------
// Providers by environment READECK_AUTH_OIDC_PROVIDERS_<ID>_{NAME,URL,CLIENT_ID,CLIENT_SECRET,
// GROUPS,PROVISIONING} (configs/oidc.go of the tag); the callback is /login/oidc. The provider's
// discovery document is read at the first sign-in, not at start, so the check only proves that
// the sign-in page offers the provider. GROUPS maps a claim value to a Readeck group
// ("administrators=admin"); without a match the user gets the group "user".

var readeck = Adapter{
	Name:         "readeck",
	CallbackPath: "/login/oidc",
	SSOEnv: func(c *Ctx, s SSOInfo) map[string]string {
		p := "READECK_AUTH_OIDC_PROVIDERS_PORTAL_"
		return map[string]string{
			p + "NAME":          s.Name,
			p + "URL":           s.Issuer,
			p + "CLIENT_ID":     s.ClientID,
			p + "CLIENT_SECRET": s.Secret,
			p + "GROUPS":        "administrators=admin",
			p + "PROVISIONING":  "true",
		}
	},
	Check: func(ctx context.Context, c *Ctx) Finding {
		// before the set-up the sign-in page redirects to /onboarding, which carries the same form
		for _, path := range []string{"/login", "/onboarding"} {
			if strings.Contains(page(ctx, c, path), `action="/login/oidc"`) {
				return Finding{SSOActive: true, RegistrationOff: true}
			}
		}
		return no("die Anmeldeseite zeigt keinen OpenID-Knopf")
	},
}

// ---------------- Linkwarden ----------------
// The generic provider "oidc" of NextAuth (docs.linkwarden.app/self-hosting/sso-oauth):
// NEXT_PUBLIC_OIDC_ENABLED, OIDC_CUSTOM_NAME, OIDC_WELLKNOWN_URL, OIDC_CLIENT_ID/SECRET;
// callback /api/v1/auth/callback/oidc. Checked live: /api/v1/auth/providers lists "oidc".
// Registration stays open (the first account is created that way); no group mapping.

var linkwarden = Adapter{
	Name:         "linkwarden",
	CallbackPath: "/api/v1/auth/callback/oidc",
	SSOEnv: func(c *Ctx, s SSOInfo) map[string]string {
		return map[string]string{
			"NEXT_PUBLIC_OIDC_ENABLED": "true",
			"OIDC_CUSTOM_NAME":         s.Name,
			"OIDC_WELLKNOWN_URL":       s.Issuer + "/.well-known/openid-configuration",
			"OIDC_CLIENT_ID":           s.ClientID,
			"OIDC_CLIENT_SECRET":       s.Secret,
		}
	},
	Check: func(ctx context.Context, c *Ctx) Finding {
		if dig(getJSON(ctx, c, "/api/v1/auth/providers"), "oidc") == nil {
			return no("/api/v1/auth/providers nennt den Anbieter oidc nicht")
		}
		return Finding{SSOActive: true}
	},
}

// ---------------- Karakeep ----------------
// NextAuth generic provider "custom" (docs.karakeep.app, configuration/oauth): OAUTH_WELLKNOWN_URL,
// OAUTH_CLIENT_ID/SECRET, OAUTH_SCOPE, OAUTH_PROVIDER_NAME; callback /api/auth/callback/custom.
// An existing local account with the same e-mail address is linked (portal-issued addresses).
// The public NextAuth endpoint /api/auth/providers lists "custom" and, unless
// DISABLE_PASSWORD_AUTH is set, "credentials". No group mapping: the first user of the
// installation is the Karakeep administrator, nobody is promoted here. DISABLE_SIGNUPS is
// left alone: it is not documented whether it also blocks new OAuth users.

var karakeep = Adapter{
	Name:         "karakeep",
	CallbackPath: "/api/auth/callback/custom",
	Basis: func(c *Ctx) map[string]string {
		return map[string]string{"DISABLE_NEW_RELEASE_CHECK": "true"}
	},
	SSOEnv: func(c *Ctx, s SSOInfo) map[string]string {
		return map[string]string{
			"OAUTH_WELLKNOWN_URL":                         s.Issuer + "/.well-known/openid-configuration",
			"OAUTH_CLIENT_ID":                             s.ClientID,
			"OAUTH_CLIENT_SECRET":                         s.Secret,
			"OAUTH_SCOPE":                                 "openid email profile",
			"OAUTH_PROVIDER_NAME":                         s.Name,
			"OAUTH_ALLOW_DANGEROUS_EMAIL_ACCOUNT_LINKING": "true",
		}
	},
	Harden: func(c *Ctx, s SSOInfo, localOff bool) map[string]string {
		if localOff {
			return map[string]string{"DISABLE_PASSWORD_AUTH": "true"}
		}
		return nil
	},
	Check: func(ctx context.Context, c *Ctx) Finding {
		provs := getJSON(ctx, c, "/api/auth/providers")
		if dig(provs, "custom") == nil {
			return no("/api/auth/providers nennt den Anbieter custom nicht")
		}
		return Finding{SSOActive: true, LocalOff: dig(provs, "credentials") == nil}
	},
}

// ---------------- Homebox ----------------
// HBOX_OIDC_* (homebox.software, configure/oidc): ISSUER_URL (discovery), CLIENT_ID/SECRET, SCOPE,
// BUTTON_TEXT, ALLOW_LOCAL_LOGIN; callback /api/v1/users/login/oidc/callback. The public
// /api/v1/status carries oidc.{enabled,allowLocal} and allowRegistration. Registration is not
// switched off: it is not documented whether OIDC sign-in still creates accounts without it.

var homebox = Adapter{
	Name:         "homebox",
	CallbackPath: "/api/v1/users/login/oidc/callback",
	Basis: func(c *Ctx) map[string]string {
		return map[string]string{"HBOX_OPTIONS_CHECK_GITHUB_RELEASE": "false"}
	},
	SSOEnv: func(c *Ctx, s SSOInfo) map[string]string {
		return map[string]string{
			"HBOX_OIDC_ENABLED":       "true",
			"HBOX_OIDC_ISSUER_URL":    s.Issuer,
			"HBOX_OIDC_CLIENT_ID":     s.ClientID,
			"HBOX_OIDC_CLIENT_SECRET": s.Secret,
			"HBOX_OIDC_SCOPE":         "openid profile email",
			"HBOX_OIDC_BUTTON_TEXT":   "Mit " + s.Name + " anmelden",
		}
	},
	Harden: func(c *Ctx, s SSOInfo, localOff bool) map[string]string {
		if localOff {
			return map[string]string{"HBOX_OIDC_ALLOW_LOCAL_LOGIN": "false"}
		}
		return nil
	},
	Check: func(ctx context.Context, c *Ctx) Finding {
		st := getJSON(ctx, c, "/api/v1/status")
		if on, _ := digBool(st, "oidc.enabled"); !on {
			return no("/api/v1/status meldet oidc.enabled: false")
		}
		reg, rok := digBool(st, "allowRegistration")
		loc, lok := digBool(st, "oidc.allowLocal")
		return Finding{SSOActive: true, RegistrationOff: rok && !reg, LocalOff: lok && !loc}
	},
}

// ---------------- Tandoor Recipes ----------------
// django-allauth openid_connect (docs.tandoor.dev, system/configuration): SOCIAL_PROVIDERS and
// SOCIALACCOUNT_PROVIDERS. Tandoor reads the latter with ast.literal_eval, so the value must
// not contain JSON true/false/null (hence no PKCE switch). Callback
// /accounts/oidc/<provider_id>/login/callback/. New social users are put into space 1 with the
// group "user" (SOCIAL_DEFAULT_ACCESS/GROUP; never admin: administrators are made in Tandoor).
// Registration is closed by default (ENABLE_SIGNUP), local sign-in cannot be switched off.

var tandoor = Adapter{
	Name:         "tandoor",
	CallbackPath: "/accounts/oidc/portal/login/callback/",
	SSOEnv: func(c *Ctx, s SSOInfo) map[string]string {
		prov := map[string]any{"openid_connect": map[string]any{
			"SCOPE": []string{"openid", "profile", "email"},
			"APPS": []any{map[string]any{"provider_id": "portal", "name": s.Name, "client_id": s.ClientID, "secret": s.Secret,
				"settings": map[string]any{"server_url": s.Issuer + "/.well-known/openid-configuration", "token_auth_method": "client_secret_basic"}}},
		}}
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(prov)
		return map[string]string{
			"SOCIAL_PROVIDERS":        "allauth.socialaccount.providers.openid_connect",
			"SOCIALACCOUNT_PROVIDERS": strings.TrimSpace(b.String()),
			"SOCIAL_DEFAULT_ACCESS":   "1",
			"SOCIAL_DEFAULT_GROUP":    "user",
		}
	},
	Check: func(ctx context.Context, c *Ctx) Finding {
		if !strings.Contains(page(ctx, c, "/accounts/login/"), "/accounts/oidc/portal/login/") {
			return no("die Anmeldeseite zeigt keinen Portal-Link")
		}
		return Finding{SSOActive: true, RegistrationOff: true}
	},
}

var _ = strconv.Itoa
