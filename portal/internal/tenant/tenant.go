// Package tenant is the multi-tenancy model of the portal: tenants, memberships, roles, permissions
// and limits, the persistent state file, the Scope resolved once per request, and the Service
// that changes tenants and their users.
//
// Everything is off unless [tenants] enabled = true. Existing accounts and apps
// belong to the implicit tenant "system" (the device level).
package tenant

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"nasportal/internal/model"
)

// System is the implicit tenant of everything outside a tenant.
const System = "system"

// Role of a user inside a tenant. RoleSysadmin is never stored: it is derived
// from the admin groups of the device.
type Role string

const (
	RoleSysadmin Role = "sysadmin"
	RoleAdmin    Role = "admin"
	RoleUser     Role = "user"
)

// Permission is granted per user; the tenant admin has all of them.
type Permission string

const (
	PermHosting Permission = "hosting"
	PermFiles   Permission = "files"
	PermApps    Permission = "apps"
	PermUsers   Permission = "users"
)

// AllPermissions in display order.
var AllPermissions = []Permission{PermHosting, PermFiles, PermApps, PermUsers}

// Limits of a tenant; 0 = unlimited.
type Limits struct {
	Users      int `json:"users"`
	Sites      int `json:"sites"`
	Apps       int `json:"apps"`
	RAMMB      int `json:"ram_mb"`
	DiskGB     int `json:"disk_gb"`
	CPUPercent int `json:"cpu_percent"`
}

// Tenant is one customer area.
type Tenant struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Created  string `json:"created"` // RFC 3339
	Limits   Limits `json:"limits"`
	Disabled bool   `json:"disabled"`
}

// Membership ties one Linux account to its tenant. User is the full Linux name
// "<tenant>.<name>".
type Membership struct {
	User        string       `json:"user"`
	Tenant      string       `json:"tenant"`
	Role        Role         `json:"role"`
	Permissions []Permission `json:"permissions"`
	FullName    string       `json:"full_name,omitempty"`
	Disabled    bool         `json:"disabled,omitempty"`
	Created     string       `json:"created,omitempty"`
}

// Local is the part of the account name after the tenant prefix.
func (m Membership) Local() string {
	_, l, _ := SplitName(m.User)
	return l
}

// State is the content of tenants.json.
type State struct {
	Version int          `json:"version"`
	Tenants []Tenant     `json:"tenants"`
	Members []Membership `json:"members"`
}

// Tenant returns a copy of the tenant with this ID.
func (st State) Tenant(id string) (Tenant, bool) {
	for _, t := range st.Tenants {
		if t.ID == id {
			return t, true
		}
	}
	return Tenant{}, false
}

// Member returns the membership of a Linux account.
func (st State) Member(user string) (Membership, bool) {
	for _, m := range st.Members {
		if m.User == user {
			return m, true
		}
	}
	return Membership{}, false
}

// MembersOf lists the members of a tenant sorted by name.
func (st State) MembersOf(id string) []Membership {
	var out []Membership
	for _, m := range st.Members {
		if m.Tenant == id {
			out = append(out, m)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].User < out[j].User })
	return out
}

// Resolve answers "which tenant, role and permissions does this account have".
// ok is false for accounts that are in no tenant.
func (st State) Resolve(user string) (t Tenant, m Membership, ok bool) {
	m, ok = st.Member(user)
	if !ok {
		return Tenant{}, Membership{}, false
	}
	t, ok = st.Tenant(m.Tenant)
	if !ok {
		return Tenant{}, Membership{}, false
	}
	return t, m, true
}

var (
	idRe    = regexp.MustCompile(`^[a-z][a-z0-9-]{1,23}$`)
	localRe = regexp.MustCompile(`^[a-z][a-z0-9_-]{1,23}$`)
	nameRe  = regexp.MustCompile(`^[^\x00-\x1f\x7f]{1,64}$`)
	fullRe  = regexp.MustCompile(`^[^:,\x00-\x1f\x7f]{0,64}$`)
)

// MaxLinuxName is the longest account name useradd accepts.
const MaxLinuxName = 32

// reservedIDs can never be tenant IDs: they are device-level names or would
// collide with groups and folders the system uses.
var reservedIDs = map[string]bool{"system": true, "root": true, "admin": true, "administrators": true,
	"sudo": true, "users": true, "all": true, "default": true, "nasportal": true, "docker": true, "libvirt": true,
	"homes": true, "shared": true, "public": true, "tenants": true, "tenant": true, "daemon": true, "nobody": true,
	"backup": true, "www": true, "mail": true, "quotas": true, "activity": true}

// ValidID checks a tenant ID: a lowercase letter, then letters, digits and "-" (2 to 24 characters).
func ValidID(id string) error {
	if !idRe.MatchString(id) {
		return model.Errorf(model.KindInvalid, "tenant ID must start with a lowercase letter and contain only a-z, 0-9 and - (2 to 24 characters)")
	}
	if strings.HasSuffix(id, "-") || strings.Contains(id, "--") {
		return model.Errorf(model.KindInvalid, "tenant ID must not end with - or contain --")
	}
	if reservedIDs[id] || strings.HasPrefix(id, "t-") {
		return model.Errorf(model.KindInvalid, "tenant ID %q is reserved", id)
	}
	return nil
}

// ValidLocal checks the user part of a tenant account name. It never contains a
// dot, so "<tenant>.<name>" always splits at the first dot.
func ValidLocal(n string) error {
	if !localRe.MatchString(n) {
		return model.Errorf(model.KindInvalid, "user name must start with a lowercase letter and contain only a-z, 0-9, _ and - (2 to 24 characters)")
	}
	return nil
}

// LinuxName builds the account name "<tenant>.<name>".
func LinuxName(tenantID, local string) (string, error) {
	if err := ValidID(tenantID); err != nil {
		return "", err
	}
	if err := ValidLocal(local); err != nil {
		return "", err
	}
	n := tenantID + "." + local
	if len(n) > MaxLinuxName {
		return "", model.Errorf(model.KindInvalid, "account name %q would have more than %d characters: use a shorter user name", n, MaxLinuxName)
	}
	return n, nil
}

// SplitName splits "<tenant>.<name>"; ok is false for names of any other shape.
func SplitName(linux string) (tenantID, local string, ok bool) {
	i := strings.IndexByte(linux, '.')
	if i < 0 {
		return "", "", false
	}
	tenantID, local = linux[:i], linux[i+1:]
	if idRe.MatchString(tenantID) && localRe.MatchString(local) {
		return tenantID, local, true
	}
	return "", "", false
}

// GroupName is the primary group of all accounts of a tenant.
func GroupName(tenantID string) string { return "t-" + tenantID }

// ValidDisplayName checks the free-text tenant name.
func ValidDisplayName(n string) error {
	if !nameRe.MatchString(strings.TrimSpace(n)) {
		return model.Errorf(model.KindInvalid, "name must have 1 to 64 characters without control characters")
	}
	return nil
}

// ValidFullName checks the optional full name of an account (passwd GECOS).
func ValidFullName(n string) error {
	if !fullRe.MatchString(n) {
		return model.Errorf(model.KindInvalid, "full name must not contain : , or control characters (max. 64)")
	}
	return nil
}

// Validate checks limits (all >= 0, sane upper bounds).
func (l Limits) Validate() error {
	for name, v := range map[string]int{"users": l.Users, "sites": l.Sites, "apps": l.Apps,
		"ram_mb": l.RAMMB, "disk_gb": l.DiskGB, "cpu_percent": l.CPUPercent} {
		if v < 0 || v > 1_000_000 {
			return model.Errorf(model.KindInvalid, "limit %s must be between 0 (unlimited) and 1000000", name)
		}
	}
	if l.CPUPercent > 800 {
		return model.Errorf(model.KindInvalid, "limit cpu_percent must be at most 800")
	}
	return nil
}

// NormalizePermissions drops unknown and duplicate entries, in display order.
// ok is false when an unknown permission was given.
func NormalizePermissions(in []Permission) (out []Permission, err error) {
	have := map[Permission]bool{}
	for _, p := range in {
		known := false
		for _, a := range AllPermissions {
			if a == p {
				known = true
			}
		}
		if !known {
			return nil, model.Errorf(model.KindInvalid, "unknown permission %q", string(p))
		}
		have[p] = true
	}
	out = []Permission{}
	for _, a := range AllPermissions {
		if have[a] {
			out = append(out, a)
		}
	}
	return out, nil
}

// Has reports whether the membership grants p (admins have everything).
func (m Membership) Has(p Permission) bool {
	if m.Role == RoleAdmin {
		return true
	}
	for _, x := range m.Permissions {
		if x == p {
			return true
		}
	}
	return false
}

func (t Tenant) String() string { return fmt.Sprintf("%s (%s)", t.ID, t.Name) }
