package tenant

import (
	"context"

	"nasportal/internal/model"
)

// Scope says what one request may see and do; the auth layer resolves it once per request.
// Tenant == "" is the device level (the sysadmin sees everything); otherwise access is limited
// to that tenant. A sysadmin acting in a tenant has Sysadmin true and ActingAs "admin".
type Scope struct {
	// User is the signed-in account (the sysadmin when acting in a tenant).
	User string
	// Tenant is "" at device level, otherwise the tenant ID.
	Tenant string
	// Role is the effective role: sysadmin at device level, admin or user in a tenant.
	Role        Role
	Permissions []Permission
	// Sysadmin: the account is an administrator of the device (also while it acts in a tenant).
	Sysadmin bool
	// ActingAs is "admin" while a sysadmin acts in a tenant, otherwise "".
	ActingAs string
}

type scopeKey struct{}

// WithScope attaches the scope to a context.
func WithScope(ctx context.Context, s Scope) context.Context {
	return context.WithValue(ctx, scopeKey{}, s)
}

// FromContext returns the scope of the request. Without one (a call that did
// not go through the auth layer) the result is the empty Scope, which can do
// and see nothing.
func FromContext(ctx context.Context) Scope {
	s, _ := ctx.Value(scopeKey{}).(Scope)
	return s
}

// Valid reports whether the scope belongs to a signed-in account.
func (s Scope) Valid() bool { return s.User != "" && s.Role != "" }

// IsSystem: the request works on the device level (a sysadmin who did not enter a tenant).
func (s Scope) IsSystem() bool { return s.Valid() && s.Tenant == "" && s.Sysadmin }

// IsAdmin: the effective role may administrate its area (device or tenant).
func (s Scope) IsAdmin() bool { return s.Role == RoleSysadmin || s.Role == RoleAdmin }

// RequireAdmin returns a "denied" error unless the scope administrates its area.
func (s Scope) RequireAdmin() error {
	if !s.Valid() || !s.IsAdmin() {
		return model.Errorf(model.KindDenied, "administrators only")
	}
	return nil
}

// RequireSystem returns a "denied" error unless this is the device level.
func (s Scope) RequireSystem() error {
	if !s.IsSystem() {
		return model.Errorf(model.KindDenied, "only for the device administrator outside of a tenant")
	}
	return nil
}

// Has reports whether the scope may use a feature: the device level and tenant
// admins always, tenant users by permission.
func (s Scope) Has(p Permission) bool {
	if !s.Valid() {
		return false
	}
	if s.IsAdmin() {
		return true
	}
	for _, x := range s.Permissions {
		if x == p {
			return true
		}
	}
	return false
}

// RequirePermission returns a "denied" error when Has(p) is false.
func (s Scope) RequirePermission(p Permission) error {
	if !s.Has(p) {
		return model.Errorf(model.KindDenied, "no permission for %s", string(p))
	}
	return nil
}

// CanSee reports whether an object with this owner is visible. The owner is a
// tenant ID; "" and "system" are the device level and visible only there.
func (s Scope) CanSee(owner string) bool {
	if !s.Valid() {
		return false
	}
	if owner == System {
		owner = ""
	}
	if s.Tenant == "" {
		return s.Sysadmin // device level: sees everything
	}
	return owner == s.Tenant
}

// Owner is the owner value new objects get in this scope ("" = system).
func (s Scope) Owner() string { return s.Tenant }

// Actor adds the tenant fields to the acting user for the audit log.
func (s Scope) Actor(a model.Actor) model.Actor {
	a.Tenant, a.ActingAs = s.Tenant, s.ActingAs
	return a
}
