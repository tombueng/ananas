package sftp

import "testing"

// Tenant accounts "<tenant>.<name>" contain a dot: the device SFTP service does not accept them as accounts
// (docs/admin/tenants.md, "SFTP and Samba"). The websites of a tenant have their own SFTP accounts.
func TestTenantAccountNamesAreRefused(t *testing.T) {
	for _, n := range []string{"meier.anna", "meier.ben", "a.b"} {
		if err := ValidName(n); err == nil {
			t.Errorf("%q accepted as an SFTP account", n)
		}
	}
	if err := ValidName("anna"); err != nil {
		t.Error(err)
	}
}
