package oidc

import "testing"

func TestClientAllowedUsersAndGroups(t *testing.T) {
	open := &Client{}
	if !open.Allowed("anna", nil) {
		t.Fatal("no restriction must allow everyone")
	}
	c := &Client{AllowedUsers: []string{"Anna"}, AllowedGroups: []string{"family"}}
	cases := []struct {
		login  string
		groups []string
		want   bool
	}{
		{"anna", nil, true},               // listed user, case-insensitive
		{"bob", []string{"family"}, true}, // group member
		{"bob", []string{"other"}, false},
	}
	for _, tc := range cases {
		if got := c.Allowed(tc.login, tc.groups); got != tc.want {
			t.Errorf("Allowed(%q,%v)=%v want %v", tc.login, tc.groups, got, tc.want)
		}
	}
	onlyUsers := &Client{AllowedUsers: []string{"anna"}}
	if onlyUsers.Allowed("bob", []string{"administrators"}) {
		t.Error("users-only list must not fall back to everyone")
	}
}

func TestClientNeedsMFA(t *testing.T) {
	cases := []struct {
		c      Client
		origin string
		want   bool
	}{
		{Client{}, "internet", false},
		{Client{MFA: "never"}, "internet", false},
		{Client{MFA: "always"}, "lan", true},
		{Client{MFA: "from_origins", MFAOrigins: []string{"tunnel", "internet"}}, "lan", false},
		{Client{MFA: "from_origins", MFAOrigins: []string{"tunnel", "internet"}}, "tunnel", true},
	}
	for i, tc := range cases {
		if got := tc.c.NeedsMFA(tc.origin); got != tc.want {
			t.Errorf("case %d: got %v want %v", i, got, tc.want)
		}
	}
	// a passkey that proved two factors (RFC 8176 "mfa") counts, one without does not
	if !HasSecondFactor([]string{"hwk", "user", "mfa"}) || HasSecondFactor([]string{"hwk", "user"}) {
		t.Error("HasSecondFactor and passkeys")
	}
	if HasSecondFactor([]string{"pwd"}) || !HasSecondFactor([]string{"pwd", "otp"}) || HasSecondFactor([]string{"pwd", "trusted_device"}) {
		t.Error("HasSecondFactor wrong")
	}
}

func TestClientAllowedTenants(t *testing.T) {
	// no tenant rule: everyone but tenant accounts (they need to be named)
	open := &Client{}
	if !open.AllowedIn("anna", nil, "") || open.AllowedIn("meier.anna", nil, "meier") {
		t.Error("open client")
	}
	c := &Client{AllowedTenants: []string{"meier"}}
	for _, tc := range []struct {
		login, tenant string
		want          bool
	}{{"meier.anna", "meier", true}, {"huber.hans", "huber", false}, {"admin", "", false}} {
		if got := c.AllowedIn(tc.login, nil, tc.tenant); got != tc.want {
			t.Errorf("AllowedIn(%q, %q)=%v want %v", tc.login, tc.tenant, got, tc.want)
		}
	}
	// the group rule still applies on top
	g := &Client{AllowedTenants: []string{"meier"}, AllowedGroups: []string{"t-meier"}}
	if g.AllowedIn("meier.anna", []string{"users"}, "meier") || !g.AllowedIn("meier.anna", []string{"t-meier"}, "meier") {
		t.Error("tenant and group rule")
	}
	// Allowed (no tenant known) is unchanged for clients without a tenant rule
	if !(&Client{AllowedGroups: []string{"x"}}).Allowed("a", []string{"x"}) {
		t.Error("Allowed")
	}
	if !policyChanged(&Client{}, &Client{AllowedTenants: []string{"a"}}) || policyChanged(&Client{AllowedTenants: []string{"a", "b"}}, &Client{AllowedTenants: []string{"b", "a"}}) {
		t.Error("policyChanged")
	}
}

func TestTenantClaimsOnlyForTenantAccounts(t *testing.T) {
	p := &Provider{}
	plain := p.userClaims(nil, []string{"openid", "profile", "groups"}, Identity{Login: "admin", Groups: []string{"administrators"}})
	for _, k := range []string{"tenant", "tenant_role", "permissions"} {
		if _, ok := plain[k]; ok {
			t.Errorf("claim %s for a non-tenant account", k)
		}
	}
	id := Identity{Login: "meier.anna", Groups: []string{"t-meier"}, Tenant: "meier", TenantRole: "admin", Permissions: []string{"files"}}
	c := p.userClaims(nil, []string{"openid", "groups"}, id)
	if c["tenant"] != "meier" || c["tenant_role"] != "admin" || len(c["permissions"].([]string)) != 1 {
		t.Errorf("claims %v", c)
	}
	if c := p.userClaims(nil, []string{"openid"}, id); c["tenant"] != nil {
		t.Errorf("tenant claim without scope: %v", c)
	}
}

func TestClientAllowedStandard(t *testing.T) {
	admins := []string{"administrators", "sudo"}
	cases := []struct {
		name   string
		c      Client
		login  string
		groups []string
		want   bool
	}{
		{"no list: closed for standard users", Client{}, "anna", []string{"users"}, false},
		{"listed login, other case", Client{AllowedUsers: []string{"Anna"}}, "anna", []string{"users"}, true},
		{"other login", Client{AllowedUsers: []string{"anna"}}, "bob", []string{"users"}, false},
		{"group the account has", Client{AllowedGroups: []string{"family"}}, "bob", []string{"users", "family"}, true},
		{"primary group counts like any other", Client{AllowedGroups: []string{"users"}}, "bob", []string{"users"}, true},
		{"group the account lacks", Client{AllowedGroups: []string{"family"}}, "bob", []string{"users"}, false},
		{"group names are case-sensitive", Client{AllowedGroups: []string{"Family"}}, "bob", []string{"family"}, false},
		{"admin group in the list opens nothing", Client{AllowedGroups: []string{"administrators"}}, "bob", []string{"users", "administrators"}, false},
		{"admin group next to a real one: only the real one counts", Client{AllowedGroups: []string{"sudo", "family"}}, "bob", []string{"sudo"}, false},
		{"tenant-restricted app", Client{AllowedUsers: []string{"anna"}, AllowedTenants: []string{"meier"}}, "anna", []string{"users"}, false},
	}
	for _, tc := range cases {
		if got := tc.c.AllowedStandard(tc.login, tc.groups, admins); got != tc.want {
			t.Errorf("%s: AllowedStandard=%v want %v", tc.name, got, tc.want)
		}
	}
	// the mark of the editor
	for c, want := range map[string]*Client{
		"": {}, "u": {AllowedUsers: []string{"a"}}, "g": {AllowedGroups: []string{"family"}},
	} {
		got := want.NamesStandardUsers(admins)
		if got != (c != "") {
			t.Errorf("NamesStandardUsers %q = %v", c, got)
		}
	}
	if (&Client{AllowedGroups: []string{"administrators"}}).NamesStandardUsers(admins) {
		t.Error("an admin group does not name standard users")
	}
	if (&Client{AllowedUsers: []string{"a"}, AllowedTenants: []string{"meier"}}).NamesStandardUsers(admins) {
		t.Error("a tenant-restricted app does not name standard users")
	}
	// administrators keep the old rule: an empty list is everybody
	if !(&Client{}).AllowedIn("admin", []string{"administrators"}, "") {
		t.Error("admin and an open app")
	}
}
