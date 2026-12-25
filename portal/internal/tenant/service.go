package tenant

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"nasportal/internal/model"
)

// Host is what the Service needs from the system. The root helper implements
// it with the accounts package, the mock source with its fake account list,
// tests with a map. Account arguments are always complete Linux names that the
// Service built itself.
type Host interface {
	// IsSysadmin: the account is in an admin group of the device.
	IsSysadmin(user string) bool
	// UserInfo: primary group of an existing account.
	UserInfo(user string) (primaryGroup string, exists bool)
	GroupExists(group string) bool
	CreateGroup(ctx context.Context, group string) error
	DeleteGroup(ctx context.Context, group string) error
	// CreateFolder makes the tenant folder (own subvolume where possible), mode 0770 root:<group>.
	CreateFolder(ctx context.Context, dir, group string) error
	// CreateUser makes a no-shell, no-sudo account with this primary group and no other group.
	CreateUser(ctx context.Context, u HostUser) error
	SetPassword(ctx context.Context, user, password string) error
	SetLocked(ctx context.Context, user string, lock bool) error
	DeleteUser(ctx context.Context, user string, deleteHome bool) error
	// SetQuota limits the tenant folder (gb = 0 removes the limit). Best effort: errors become warnings.
	SetQuota(ctx context.Context, tenantID string, gb int) error
	// ResetSecondFactor removes the one-time-code secret (and passkeys) of the account.
	ResetSecondFactor(ctx context.Context, user string) error
}

// HostUser describes the account to create.
type HostUser struct {
	Name         string
	FullName     string
	Password     string
	PrimaryGroup string
	Home         string
}

// Service changes tenants and their users. Every operation checks the rights
// of the acting account itself, so neither a browser nor a compromised web
// process can reach outside the tenant of the actor.
type Service struct {
	Store       *Store
	Host        Host
	Base        string // tenant folders live in Base/<id>
	MinPassword int
	Now         func() time.Time

	mu sync.Mutex
}

// Actions of Request.
const (
	ActTenantCreate = "tenant.create"
	ActTenantUpdate = "tenant.update"
	ActTenantDelete = "tenant.delete"
	ActUserCreate   = "user.create"
	ActUserUpdate   = "user.update"
	ActUserPassword = "user.password"
	ActUserDelete   = "user.delete"
	// ActUserMFAReset removes the second factor of a member of the tenant (lost phone).
	ActUserMFAReset = "user.mfa_reset"
	// ActSelfPassword: a member changes the own password (the caller checked the old one)
	ActSelfPassword = "user.self_password"
	// ActTenantEnter and ActTenantLeave change nothing; they exist so that a sysadmin
	// entering or leaving a tenant lands in the audit log.
	ActTenantEnter = "tenant.enter"
	ActTenantLeave = "tenant.leave"
	// ActQuotaSync applies the stored disk limits of all tenants as btrfs quota limits (sysadmin only).
	ActQuotaSync = "tenant.quota_sync"
)

// Request is one change. Tenant is the tenant ID; Name the display name of a
// tenant (tenant.*) or the local user name without prefix (user.*).
type Request struct {
	Action      string       `json:"action"`
	Tenant      string       `json:"tenant"`
	Name        string       `json:"name,omitempty"`
	Limits      *Limits      `json:"limits,omitempty"`
	Disabled    *bool        `json:"disabled,omitempty"`
	FullName    *string      `json:"full_name,omitempty"`
	Password    string       `json:"password,omitempty"`
	Role        Role         `json:"role,omitempty"`
	Permissions []Permission `json:"permissions,omitempty"`
	DeleteHome  bool         `json:"delete_home,omitempty"`
	// Confirm must equal the tenant ID for tenant.delete
	Confirm string `json:"confirm,omitempty"`
}

// Result of Apply: warnings are non-fatal (for example a quota that could not be set).
type Result struct {
	Warnings []string `json:"warnings,omitempty"`
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// State returns the current state.
func (s *Service) State() (State, error) { return s.Store.Load() }

func denied(format string, a ...any) error { return model.Errorf(model.KindDenied, format, a...) }

// authorize decides whether actor may run r. Tenant admins may only change
// users of their own tenant; everything else needs a sysadmin of the device.
func (s *Service) authorize(st State, actor model.Actor, r Request) error {
	if actor.User == "" {
		return denied("no acting user")
	}
	if s.Host.IsSysadmin(actor.User) {
		return nil
	}
	switch r.Action {
	case ActTenantCreate, ActTenantUpdate, ActTenantDelete, ActTenantEnter, ActTenantLeave, ActQuotaSync:
		return denied("only the device administrator manages tenants")
	case ActSelfPassword:
		t, m, ok := st.Resolve(actor.User)
		if !ok || t.Disabled || m.Disabled || m.Tenant != r.Tenant {
			return denied("not a member of an active tenant")
		}
		if want, err := LinuxName(r.Tenant, r.Name); err != nil || want != actor.User {
			return denied("you can only change your own password")
		}
		return nil
	case ActUserCreate, ActUserUpdate, ActUserPassword, ActUserDelete, ActUserMFAReset:
	default:
		return model.Errorf(model.KindInvalid, "unknown action %q", r.Action)
	}
	t, m, ok := st.Resolve(actor.User)
	if !ok || t.Disabled || m.Disabled {
		return denied("not a member of an active tenant")
	}
	if m.Tenant != r.Tenant {
		return denied("you can only manage users of your own tenant")
	}
	if m.Role != RoleAdmin || !m.Has(PermUsers) {
		return denied("only tenant administrators manage users")
	}
	return nil
}

// Apply runs one change under the rights of actor.
func (s *Service) Apply(ctx context.Context, actor model.Actor, r Request) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.Store.Load()
	if err != nil {
		return Result{}, err
	}
	if err := s.authorize(st, actor, r); err != nil {
		return Result{}, err
	}
	switch r.Action {
	case ActTenantCreate:
		return s.createTenant(ctx, r)
	case ActTenantUpdate:
		return s.updateTenant(ctx, st, r)
	case ActTenantDelete:
		return s.deleteTenant(ctx, st, r)
	case ActUserCreate:
		return s.createUser(ctx, st, r)
	case ActUserUpdate:
		return s.updateUser(ctx, st, actor, r)
	case ActUserPassword, ActSelfPassword:
		return s.setPassword(ctx, st, r)
	case ActTenantEnter:
		if _, ok := st.Tenant(r.Tenant); !ok {
			return Result{}, model.Errorf(model.KindNotFound, "tenant %q does not exist", r.Tenant)
		}
		return Result{}, nil
	case ActTenantLeave:
		return Result{}, nil
	case ActQuotaSync:
		return s.syncQuotas(ctx, st), nil
	case ActUserDelete:
		return s.deleteUser(ctx, st, actor, r)
	case ActUserMFAReset:
		return s.resetSecondFactor(ctx, st, r)
	}
	return Result{}, model.Errorf(model.KindInvalid, "unknown action %q", r.Action)
}

// syncQuotas sets the btrfs limit of every tenant with a disk limit. Errors are
// warnings (one tenant without a subvolume must not stop the others).
func (s *Service) syncQuotas(ctx context.Context, st State) Result {
	var res Result
	for _, t := range st.Tenants {
		if t.Limits.DiskGB <= 0 {
			continue
		}
		if err := s.Host.SetQuota(ctx, t.ID, t.Limits.DiskGB); err != nil {
			res.Warnings = append(res.Warnings, t.ID+": disk quota not set: "+err.Error())
		}
	}
	return res
}

// Dir is the folder of a tenant.
func (s *Service) Dir(id string) string { return filepath.Join(s.Base, id) }

func (s *Service) createTenant(ctx context.Context, r Request) (Result, error) {
	var res Result
	if err := ValidID(r.Tenant); err != nil {
		return res, err
	}
	if err := ValidDisplayName(r.Name); err != nil {
		return res, err
	}
	var lim Limits
	if r.Limits != nil {
		lim = *r.Limits
	}
	if err := lim.Validate(); err != nil {
		return res, err
	}
	if s.Base == "" || !filepath.IsAbs(s.Base) {
		return res, model.Errorf(model.KindUnavailable, "tenants.base is not set")
	}
	st, err := s.Store.Load()
	if err != nil {
		return res, err
	}
	if _, ok := st.Tenant(r.Tenant); ok {
		return res, model.Errorf(model.KindConflict, "tenant %q already exists", r.Tenant)
	}
	g := GroupName(r.Tenant)
	if s.Host.GroupExists(g) {
		return res, model.Errorf(model.KindConflict, "group %q already exists", g)
	}
	if _, exists := s.Host.UserInfo(r.Tenant); exists {
		return res, model.Errorf(model.KindConflict, "an account named %q exists already", r.Tenant)
	}
	if err := s.Host.CreateGroup(ctx, g); err != nil {
		return res, err
	}
	if err := s.Host.CreateFolder(ctx, s.Dir(r.Tenant), g); err != nil {
		_ = s.Host.DeleteGroup(ctx, g)
		return res, err
	}
	t := Tenant{ID: r.Tenant, Name: strings.TrimSpace(r.Name), Created: s.now().Format(time.RFC3339), Limits: lim}
	if err := s.Store.Update(func(st *State) error {
		st.Tenants = append(st.Tenants, t)
		return nil
	}); err != nil {
		_ = s.Host.DeleteGroup(ctx, g)
		return res, err
	}
	if lim.DiskGB > 0 {
		if err := s.Host.SetQuota(ctx, t.ID, lim.DiskGB); err != nil {
			res.Warnings = append(res.Warnings, "disk quota not set: "+err.Error())
		}
	}
	return res, nil
}

func (s *Service) updateTenant(ctx context.Context, st State, r Request) (Result, error) {
	var res Result
	old, ok := st.Tenant(r.Tenant)
	if !ok {
		return res, model.Errorf(model.KindNotFound, "tenant %q does not exist", r.Tenant)
	}
	nt := old
	if r.Name != "" {
		if err := ValidDisplayName(r.Name); err != nil {
			return res, err
		}
		nt.Name = strings.TrimSpace(r.Name)
	}
	if r.Limits != nil {
		if err := r.Limits.Validate(); err != nil {
			return res, err
		}
		nt.Limits = *r.Limits
	}
	if r.Disabled != nil {
		nt.Disabled = *r.Disabled
	}
	err := s.Store.Update(func(st *State) error {
		for i := range st.Tenants {
			if st.Tenants[i].ID == nt.ID {
				st.Tenants[i] = nt
			}
		}
		return nil
	})
	if err != nil {
		return res, err
	}
	if nt.Limits.DiskGB != old.Limits.DiskGB {
		if err := s.Host.SetQuota(ctx, nt.ID, nt.Limits.DiskGB); err != nil {
			res.Warnings = append(res.Warnings, "disk quota not set: "+err.Error())
		}
	}
	return res, nil
}

func (s *Service) deleteTenant(ctx context.Context, st State, r Request) (Result, error) {
	var res Result
	if _, ok := st.Tenant(r.Tenant); !ok {
		return res, model.Errorf(model.KindNotFound, "tenant %q does not exist", r.Tenant)
	}
	if r.Confirm != r.Tenant {
		return res, model.Errorf(model.KindInvalid, "type the tenant ID to confirm")
	}
	if n := len(st.MembersOf(r.Tenant)); n > 0 {
		return res, model.Errorf(model.KindConflict, "tenant %q still has %d user(s): delete them first", r.Tenant, n)
	}
	err := s.Store.Update(func(st *State) error {
		out := st.Tenants[:0]
		for _, t := range st.Tenants {
			if t.ID != r.Tenant {
				out = append(out, t)
			}
		}
		st.Tenants = out
		return nil
	})
	if err != nil {
		return res, err
	}
	if err := s.Host.DeleteGroup(ctx, GroupName(r.Tenant)); err != nil {
		res.Warnings = append(res.Warnings, "group not removed: "+err.Error())
	}
	// the folder and its data stay: deleting data is a separate, deliberate step
	res.Warnings = append(res.Warnings, "folder "+s.Dir(r.Tenant)+" was kept")
	return res, nil
}

// member checks that name is a member of the tenant and that the account behind
// it really belongs to the tenant (primary group), and returns the Linux name.
func (s *Service) member(st State, r Request) (Membership, error) {
	linux, err := LinuxName(r.Tenant, r.Name)
	if err != nil {
		return Membership{}, err
	}
	m, ok := st.Member(linux)
	if !ok || m.Tenant != r.Tenant {
		return Membership{}, model.Errorf(model.KindNotFound, "user %q does not exist in tenant %q", r.Name, r.Tenant)
	}
	return m, nil
}

// checkAccount refuses to touch an account whose primary group is not the tenant's.
func (s *Service) checkAccount(m Membership) error {
	pg, exists := s.Host.UserInfo(m.User)
	if !exists {
		return model.Errorf(model.KindNotFound, "account %q does not exist", m.User)
	}
	if pg != GroupName(m.Tenant) {
		return denied("account %q does not belong to tenant %q", m.User, m.Tenant)
	}
	return nil
}

func (s *Service) validPassword(pw string) error {
	min := s.MinPassword
	if min < 8 {
		min = 8
	}
	if utf8.RuneCountInString(pw) < min {
		return model.Errorf(model.KindInvalid, "password must have at least %d characters", min)
	}
	if len(pw) > 256 || strings.ContainsAny(pw, "\n\r\x00") {
		return model.Errorf(model.KindInvalid, "password is too long or contains line breaks")
	}
	return nil
}

// roleAndPerms validates the role (admin or user, never sysadmin) and the permissions.
func roleAndPerms(role Role, perms []Permission) (Role, []Permission, error) {
	if role == "" {
		role = RoleUser
	}
	if role != RoleAdmin && role != RoleUser {
		return "", nil, model.Errorf(model.KindInvalid, "role must be admin or user")
	}
	p, err := NormalizePermissions(perms)
	if err != nil {
		return "", nil, err
	}
	if role == RoleAdmin {
		p = append([]Permission{}, AllPermissions...)
	}
	return role, p, nil
}

func (s *Service) createUser(ctx context.Context, st State, r Request) (Result, error) {
	var res Result
	t, ok := st.Tenant(r.Tenant)
	if !ok {
		return res, model.Errorf(model.KindNotFound, "tenant %q does not exist", r.Tenant)
	}
	linux, err := LinuxName(r.Tenant, r.Name)
	if err != nil {
		return res, err
	}
	full := ""
	if r.FullName != nil {
		full = *r.FullName
	}
	if err := ValidFullName(full); err != nil {
		return res, err
	}
	if err := s.validPassword(r.Password); err != nil {
		return res, err
	}
	role, perms, err := roleAndPerms(r.Role, r.Permissions)
	if err != nil {
		return res, err
	}
	if t.Limits.Users > 0 && len(st.MembersOf(t.ID)) >= t.Limits.Users {
		return res, model.Errorf(model.KindConflict, "tenant %q reached its limit of %d user(s)", t.ID, t.Limits.Users)
	}
	if _, exists := s.Host.UserInfo(linux); exists {
		return res, model.Errorf(model.KindConflict, "account %q already exists", linux)
	}
	g := GroupName(t.ID)
	if !s.Host.GroupExists(g) {
		return res, model.Errorf(model.KindUnavailable, "group %q is missing", g)
	}
	err = s.Host.CreateUser(ctx, HostUser{Name: linux, FullName: full, Password: r.Password, PrimaryGroup: g,
		Home: filepath.Join(s.Dir(t.ID), "home", r.Name)})
	if err != nil {
		return res, err
	}
	mem := Membership{User: linux, Tenant: t.ID, Role: role, Permissions: perms, FullName: full, Created: s.now().Format(time.RFC3339)}
	if err := s.Store.Update(func(st *State) error {
		st.Members = append(st.Members, mem)
		return nil
	}); err != nil {
		_ = s.Host.DeleteUser(ctx, linux, true)
		return res, err
	}
	return res, nil
}

func (s *Service) updateUser(ctx context.Context, st State, actor model.Actor, r Request) (Result, error) {
	var res Result
	m, err := s.member(st, r)
	if err != nil {
		return res, err
	}
	if err := s.checkAccount(m); err != nil {
		return res, err
	}
	nm := m
	self := actor.User == m.User
	if r.Role != "" || r.Permissions != nil {
		role := r.Role
		if role == "" {
			role = m.Role
		}
		perms := r.Permissions
		if perms == nil {
			perms = m.Permissions
		}
		nr, np, err := roleAndPerms(role, perms)
		if err != nil {
			return res, err
		}
		if self && nr != m.Role {
			return res, denied("you cannot change your own role")
		}
		nm.Role, nm.Permissions = nr, np
		if self && !nm.Has(PermUsers) {
			return res, denied("you cannot remove your own user management")
		}
	}
	if r.FullName != nil {
		if err := ValidFullName(*r.FullName); err != nil {
			return res, err
		}
		nm.FullName = *r.FullName
	}
	if r.Disabled != nil {
		if self && *r.Disabled {
			return res, denied("you cannot disable your own account")
		}
		nm.Disabled = *r.Disabled
	}
	if nm.Disabled != m.Disabled {
		if err := s.Host.SetLocked(ctx, m.User, nm.Disabled); err != nil {
			return res, err
		}
	}
	err = s.Store.Update(func(st *State) error {
		for i := range st.Members {
			if st.Members[i].User == m.User {
				st.Members[i] = nm
			}
		}
		return nil
	})
	if err != nil && nm.Disabled != m.Disabled {
		_ = s.Host.SetLocked(ctx, m.User, m.Disabled)
	}
	return res, err
}

func (s *Service) setPassword(ctx context.Context, st State, r Request) (Result, error) {
	var res Result
	m, err := s.member(st, r)
	if err != nil {
		return res, err
	}
	if err := s.checkAccount(m); err != nil {
		return res, err
	}
	if err := s.validPassword(r.Password); err != nil {
		return res, err
	}
	return res, s.Host.SetPassword(ctx, m.User, r.Password)
}

func (s *Service) resetSecondFactor(ctx context.Context, st State, r Request) (Result, error) {
	var res Result
	m, err := s.member(st, r)
	if err != nil {
		return res, err
	}
	if err := s.checkAccount(m); err != nil {
		return res, err
	}
	return res, s.Host.ResetSecondFactor(ctx, m.User)
}

func (s *Service) deleteUser(ctx context.Context, st State, actor model.Actor, r Request) (Result, error) {
	var res Result
	m, err := s.member(st, r)
	if err != nil {
		return res, err
	}
	if actor.User == m.User {
		return res, denied("you cannot delete your own account")
	}
	if r.Confirm != r.Name {
		return res, model.Errorf(model.KindInvalid, "type the exact user name to confirm")
	}
	// an orphaned membership (account gone) may be removed; a foreign account never
	if _, exists := s.Host.UserInfo(m.User); exists {
		if err := s.checkAccount(m); err != nil {
			return res, err
		}
		if err := s.Host.DeleteUser(ctx, m.User, r.DeleteHome); err != nil {
			return res, err
		}
	}
	err = s.Store.Update(func(st *State) error {
		out := st.Members[:0]
		for _, x := range st.Members {
			if x.User != m.User {
				out = append(out, x)
			}
		}
		st.Members = out
		return nil
	})
	return res, err
}
