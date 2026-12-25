package priv

import (
	"strings"
	"testing"

	"nasportal/internal/config"
)

func TestNormClientPolicyFields(t *testing.T) {
	c := normClient(config.OIDCClient{ID: "x", MFA: "never", MFAOrigins: []string{"lan"}})
	if c.MFA != "" || len(c.MFAOrigins) != 0 {
		t.Fatalf("never must clear the origins: %+v", c)
	}
	c = normClient(config.OIDCClient{ID: "x", MFA: "from_origins", MFAOrigins: []string{"tunnel"}, AllowedUsers: []string{"anna"}})
	out := strings.Join(renderClient(c), "\n")
	for _, want := range []string{`mfa = "from_origins"`, `mfa_origins`, `allowed_users`} {
		if !strings.Contains(out, want) {
			t.Errorf("TOML lacks %q:\n%s", want, out)
		}
	}
}

func TestOIDCClientAllowedTenants(t *testing.T) {
	old := config.OIDCClient{ID: "wiki", AllowedTenants: []string{"meier"}}
	// the page does not send the field: the stored list stays
	if cl := NewOIDCClient(OIDCClientSpec{ID: "wiki", RedirectURIs: []string{"https://w.example.org/cb"}}, &old); len(cl.AllowedTenants) != 1 {
		t.Errorf("kept: %+v", cl)
	}
	// an empty list clears it
	if cl := NewOIDCClient(OIDCClientSpec{ID: "wiki", AllowedTenants: []string{}}, &old); len(cl.AllowedTenants) != 0 {
		t.Errorf("cleared: %+v", cl)
	}
	out := strings.Join(renderClient(normClient(config.OIDCClient{ID: "wiki", AllowedTenants: []string{"meier", "huber"}})), "\n")
	if !strings.Contains(out, `allowed_tenants = ["meier", "huber"]`) {
		t.Errorf("TOML:\n%s", out)
	}
}

func TestOIDCClientAllowedTenantsValidation(t *testing.T) {
	cl := config.OIDCClient{ID: "wiki", RedirectURIs: []string{"https://w.example.org/cb"}, AllowedTenants: []string{"Meier", "../x", "ok-1", "ok-1"}}
	var fields []string
	for _, p := range CheckOIDCClient(cl) {
		if p.Field == "allowed_tenants" {
			fields = append(fields, p.Msg)
		}
	}
	if len(fields) != 3 {
		t.Errorf("problems %v", fields)
	}
}
