package tenant

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"nasportal/internal/model"
)

func TestValidID(t *testing.T) {
	good := []string{"ab", "meier", "familie-m", "a1", "x2345678901234567890123"}
	bad := []string{"", "a", "A", "1abc", "-ab", "ab-", "a--b", "a.b", "a/b", "../x", "system", "root", "t-x", "tenants",
		"x234567890123456789012345", "ä", "a b", "a\x00"}
	for _, id := range good {
		if err := ValidID(id); err != nil {
			t.Errorf("%q should be valid: %v", id, err)
		}
	}
	for _, id := range bad {
		if err := ValidID(id); err == nil {
			t.Errorf("%q should be invalid", id)
		}
	}
}

func TestLinuxNameAndSplit(t *testing.T) {
	n, err := LinuxName("meier", "anna")
	if err != nil || n != "meier.anna" {
		t.Fatalf("%q %v", n, err)
	}
	if tn, l, ok := SplitName(n); !ok || tn != "meier" || l != "anna" {
		t.Fatalf("split: %q %q %v", tn, l, ok)
	}
	for _, l := range []string{"", "a", "A", "a.b", "../x", "a/b", "root.x", "a b", "x:y"} {
		if _, err := LinuxName("meier", l); err == nil && l != "root.x" {
			t.Errorf("local %q accepted", l)
		}
	}
	// a local part with a dot would make the name ambiguous
	if _, err := LinuxName("meier", "a.b"); err == nil {
		t.Error("dot in local part accepted")
	}
	// too long for useradd
	if _, err := LinuxName("x2345678901234567890123", "abcdefghijkl"); err == nil {
		t.Error("33+ characters accepted")
	}
	for _, bad := range []string{"anna", ".anna", "meier.", "meier.a.b", "MEIER.anna", "meier.Anna"} {
		if _, _, ok := SplitName(bad); ok {
			t.Errorf("SplitName(%q) ok", bad)
		}
	}
}

func TestStoreAtomicAndMode(t *testing.T) {
	dir := t.TempDir()
	s := &Store{Path: filepath.Join(dir, "sub", "tenants.json")}
	st, err := s.Load()
	if err != nil || len(st.Tenants) != 0 {
		t.Fatalf("empty: %v %v", st, err)
	}
	err = s.Update(func(st *State) error {
		st.Tenants = append(st.Tenants, Tenant{ID: "meier", Name: "Meier"})
		st.Members = append(st.Members, Membership{User: "meier.anna", Tenant: "meier", Role: RoleAdmin})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(s.Path)
	if err != nil || fi.Mode().Perm() != 0o640 {
		t.Fatalf("mode: %v %v", fi, err)
	}
	st, _ = s.Load()
	if len(st.Tenants) != 1 || len(st.Members) != 1 || st.Version != StateVersion {
		t.Fatalf("%+v", st)
	}
	// an error in fn saves nothing
	_ = s.Update(func(st *State) error { st.Tenants = nil; return os.ErrInvalid })
	st, _ = s.Load()
	if len(st.Tenants) != 1 {
		t.Fatal("failed update was saved")
	}
	// unreadable file: never overwritten
	os.WriteFile(s.Path, []byte("{nope"), 0o640)
	if err := s.Update(func(st *State) error { return nil }); err == nil {
		t.Fatal("garbage file overwritten")
	}
	b, _ := os.ReadFile(s.Path)
	if string(b) != "{nope" {
		t.Fatal("garbage file changed")
	}
}

// ---------------- fake host ----------------

type fakeHost struct {
	admins    map[string]bool
	users     map[string]string // name -> primary group
	groups    map[string]bool
	locked    map[string]bool
	pw        map[string]string
	folders   []string
	quota     map[string]int
	deleted   []string
	failQuota bool
	mfaReset  []string
}

func newHost() *fakeHost {
	return &fakeHost{admins: map[string]bool{"root2": true}, users: map[string]string{"root2": "users", "alice": "users"},
		groups: map[string]bool{"users": true}, locked: map[string]bool{}, pw: map[string]string{}, quota: map[string]int{}}
}
func (h *fakeHost) IsSysadmin(u string) bool { return h.admins[u] }
func (h *fakeHost) UserInfo(u string) (string, bool) {
	g, ok := h.users[u]
	return g, ok
}
func (h *fakeHost) GroupExists(g string) bool { return h.groups[g] }
func (h *fakeHost) CreateGroup(_ context.Context, g string) error {
	h.groups[g] = true
	return nil
}
func (h *fakeHost) DeleteGroup(_ context.Context, g string) error {
	delete(h.groups, g)
	return nil
}
func (h *fakeHost) CreateFolder(_ context.Context, d, g string) error {
	h.folders = append(h.folders, d)
	return nil
}
func (h *fakeHost) CreateUser(_ context.Context, u HostUser) error {
	h.users[u.Name] = u.PrimaryGroup
	h.pw[u.Name] = u.Password
	return nil
}
func (h *fakeHost) SetPassword(_ context.Context, u, p string) error {
	h.pw[u] = p
	return nil
}
func (h *fakeHost) SetLocked(_ context.Context, u string, l bool) error {
	h.locked[u] = l
	return nil
}
func (h *fakeHost) DeleteUser(_ context.Context, u string, _ bool) error {
	delete(h.users, u)
	h.deleted = append(h.deleted, u)
	return nil
}
func (h *fakeHost) SetQuota(_ context.Context, id string, gb int) error {
	if h.failQuota {
		return os.ErrPermission
	}
	h.quota[id] = gb
	return nil
}

func (h *fakeHost) ResetSecondFactor(_ context.Context, u string) error {
	h.mfaReset = append(h.mfaReset, u)
	return nil
}

func newService(t *testing.T) (*Service, *fakeHost) {
	h := newHost()
	return &Service{Store: &Store{}, Host: h, Base: "/volume1/tenants", MinPassword: 10}, h
}

var sysadmin = model.Actor{User: "root2"}

func mustApply(t *testing.T, s *Service, a model.Actor, r Request) Result {
	t.Helper()
	res, err := s.Apply(context.Background(), a, r)
	if err != nil {
		t.Fatalf("%s: %v", r.Action, err)
	}
	return res
}

func kindOf(err error) model.Kind { return model.KindOf(err) }

func setup(t *testing.T) (*Service, *fakeHost) {
	s, h := newService(t)
	mustApply(t, s, sysadmin, Request{Action: ActTenantCreate, Tenant: "meier", Name: "Familie Meier", Limits: &Limits{Users: 3, DiskGB: 20}})
	mustApply(t, s, sysadmin, Request{Action: ActTenantCreate, Tenant: "huber", Name: "Huber"})
	fn := "Anna"
	mustApply(t, s, sysadmin, Request{Action: ActUserCreate, Tenant: "meier", Name: "anna", FullName: &fn, Password: "geheim-geheim-1", Role: RoleAdmin})
	mustApply(t, s, sysadmin, Request{Action: ActUserCreate, Tenant: "meier", Name: "ben", Password: "geheim-geheim-2", Role: RoleUser, Permissions: []Permission{PermFiles}})
	mustApply(t, s, sysadmin, Request{Action: ActUserCreate, Tenant: "huber", Name: "hans", Password: "geheim-geheim-3", Role: RoleAdmin})
	return s, h
}

func TestCreateTenantAndUsers(t *testing.T) {
	s, h := setup(t)
	if !h.groups["t-meier"] || !h.groups["t-huber"] {
		t.Fatal("groups missing")
	}
	if len(h.folders) != 2 || h.folders[0] != "/volume1/tenants/meier" {
		t.Fatalf("folders %v", h.folders)
	}
	if h.quota["meier"] != 20 {
		t.Fatalf("quota %v", h.quota)
	}
	if h.users["meier.anna"] != "t-meier" || h.users["huber.hans"] != "t-huber" {
		t.Fatalf("users %v", h.users)
	}
	st, _ := s.State()
	tt, m, ok := st.Resolve("meier.ben")
	if !ok || tt.ID != "meier" || m.Role != RoleUser || !m.Has(PermFiles) || m.Has(PermUsers) {
		t.Fatalf("resolve: %+v %+v %v", tt, m, ok)
	}
	if _, m, _ := st.Resolve("meier.anna"); !m.Has(PermUsers) || !m.Has(PermHosting) {
		t.Fatal("admin lacks permissions")
	}
	if _, _, ok := st.Resolve("alice"); ok {
		t.Fatal("system account resolved to a tenant")
	}
	// duplicates, bad names, reserved IDs
	for _, r := range []Request{
		{Action: ActTenantCreate, Tenant: "meier", Name: "x"},
		{Action: ActTenantCreate, Tenant: "system", Name: "x"},
		{Action: ActTenantCreate, Tenant: "../x", Name: "x"},
		{Action: ActTenantCreate, Tenant: "alice", Name: "x"},
		{Action: ActTenantCreate, Tenant: "neu", Name: ""},
		{Action: ActTenantCreate, Tenant: "neu", Name: "x", Limits: &Limits{Users: -1}},
		{Action: ActUserCreate, Tenant: "meier", Name: "anna", Password: "geheim-geheim-1"},
		{Action: ActUserCreate, Tenant: "meier", Name: "a.b", Password: "geheim-geheim-1"},
		{Action: ActUserCreate, Tenant: "meier", Name: "kurz", Password: "kurz"},
		{Action: ActUserCreate, Tenant: "nope", Name: "xx", Password: "geheim-geheim-1"},
		{Action: ActUserCreate, Tenant: "meier", Name: "xx", Password: "geheim-geheim-1", Role: Role("sysadmin")},
		{Action: ActUserCreate, Tenant: "meier", Name: "xx", Password: "geheim-geheim-1", Permissions: []Permission{"root"}},
	} {
		if _, err := s.Apply(context.Background(), sysadmin, r); err == nil {
			t.Errorf("accepted %+v", r)
		}
	}
	// the user limit (3) is reached with a third user, the fourth fails
	mustApply(t, s, sysadmin, Request{Action: ActUserCreate, Tenant: "meier", Name: "cara", Password: "geheim-geheim-4"})
	_, err := s.Apply(context.Background(), sysadmin, Request{Action: ActUserCreate, Tenant: "meier", Name: "dora", Password: "geheim-geheim-5"})
	if err == nil || kindOf(err) != model.KindConflict {
		t.Fatalf("limit: %v", err)
	}
}

func TestQuotaFailureIsOnlyAWarning(t *testing.T) {
	s, h := newService(t)
	h.failQuota = true
	res := mustApply(t, s, sysadmin, Request{Action: ActTenantCreate, Tenant: "meier", Name: "M", Limits: &Limits{DiskGB: 5}})
	if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "quota") {
		t.Fatalf("%v", res.Warnings)
	}
	if st, _ := s.State(); len(st.Tenants) != 1 {
		t.Fatal("tenant not created")
	}
}

func TestTenantAdminCannotLeaveTheTenant(t *testing.T) {
	s, h := setup(t)
	anna := model.Actor{User: "meier.anna"}
	ctx := context.Background()
	// other tenant
	for _, r := range []Request{
		{Action: ActUserCreate, Tenant: "huber", Name: "xx", Password: "geheim-geheim-9"},
		{Action: ActUserUpdate, Tenant: "huber", Name: "hans", Role: RoleUser},
		{Action: ActUserPassword, Tenant: "huber", Name: "hans", Password: "geheim-geheim-9"},
		{Action: ActUserDelete, Tenant: "huber", Name: "hans", Confirm: "hans"},
		// tenant level
		{Action: ActTenantCreate, Tenant: "neu", Name: "x"},
		{Action: ActTenantUpdate, Tenant: "meier", Limits: &Limits{}},
		{Action: ActTenantUpdate, Tenant: "huber", Name: "x"},
		{Action: ActTenantDelete, Tenant: "huber", Confirm: "huber"},
		{Action: ActTenantEnter, Tenant: "huber"},
		{Action: ActTenantLeave, Tenant: "huber"},
	} {
		_, err := s.Apply(ctx, anna, r)
		if err == nil || kindOf(err) != model.KindDenied {
			t.Errorf("%s %s: want denied, got %v", r.Action, r.Tenant, err)
		}
	}
	if h.pw["huber.hans"] != "geheim-geheim-3" {
		t.Fatal("password of another tenant changed")
	}
	// the account must really belong to the tenant: an account in a foreign primary group is refused
	h.users["meier.ben"] = "users"
	_, err := s.Apply(ctx, anna, Request{Action: ActUserPassword, Tenant: "meier", Name: "ben", Password: "geheim-geheim-9"})
	if err == nil || kindOf(err) != model.KindDenied {
		t.Fatalf("foreign primary group: %v", err)
	}
	_, err = s.Apply(ctx, anna, Request{Action: ActUserDelete, Tenant: "meier", Name: "ben", Confirm: "ben"})
	if err == nil || len(h.deleted) != 0 {
		t.Fatalf("deleted a foreign account: %v %v", err, h.deleted)
	}
	h.users["meier.ben"] = "t-meier"
	// names that try to escape: a dot, a path, another tenant's prefix
	for _, n := range []string{"huber.hans", "../huber", "hans.x", "anna/../x", "", "alice", "root"} {
		for _, act := range []string{ActUserUpdate, ActUserPassword, ActUserDelete} {
			_, err := s.Apply(ctx, anna, Request{Action: act, Tenant: "meier", Name: n, Password: "geheim-geheim-9", Confirm: n, Role: RoleUser})
			if err == nil {
				t.Errorf("%s with name %q accepted", act, n)
			}
		}
	}
	if len(h.deleted) != 0 || h.users["alice"] != "users" {
		t.Fatal("something outside the tenant was touched")
	}
	// tenant users (not admins) manage nobody
	ben := model.Actor{User: "meier.ben"}
	_, err = s.Apply(ctx, ben, Request{Action: ActUserCreate, Tenant: "meier", Name: "xx", Password: "geheim-geheim-9"})
	if err == nil || kindOf(err) != model.KindDenied {
		t.Fatalf("plain user created a user: %v", err)
	}
	// unknown accounts and the empty actor
	for _, a := range []model.Actor{{User: "alice"}, {User: ""}, {User: "nobody.x"}} {
		if _, err := s.Apply(ctx, a, Request{Action: ActUserCreate, Tenant: "meier", Name: "xx", Password: "geheim-geheim-9"}); err == nil {
			t.Errorf("actor %q accepted", a.User)
		}
	}
	// a tenant admin of a disabled tenant is locked out
	mustApply(t, s, sysadmin, Request{Action: ActTenantUpdate, Tenant: "meier", Disabled: ptr(true)})
	if _, err := s.Apply(ctx, anna, Request{Action: ActUserCreate, Tenant: "meier", Name: "xx", Password: "geheim-geheim-9"}); err == nil {
		t.Fatal("disabled tenant still manages users")
	}
}

func ptr[T any](v T) *T { return &v }

func TestSelfProtectionAndRoles(t *testing.T) {
	s, h := setup(t)
	anna := model.Actor{User: "meier.anna"}
	ctx := context.Background()
	for _, r := range []Request{
		{Action: ActUserDelete, Tenant: "meier", Name: "anna", Confirm: "anna"},
		{Action: ActUserUpdate, Tenant: "meier", Name: "anna", Disabled: ptr(true)},
		{Action: ActUserUpdate, Tenant: "meier", Name: "anna", Role: RoleUser},
	} {
		if _, err := s.Apply(ctx, anna, r); err == nil {
			t.Errorf("self action %s accepted", r.Action)
		}
	}
	// promote ben, change his permissions, lock, reset the password, delete
	mustApply(t, s, anna, Request{Action: ActUserUpdate, Tenant: "meier", Name: "ben", Role: RoleAdmin})
	st, _ := s.State()
	if m, _ := st.Member("meier.ben"); m.Role != RoleAdmin || len(m.Permissions) != len(AllPermissions) {
		t.Fatalf("%+v", m)
	}
	mustApply(t, s, anna, Request{Action: ActUserUpdate, Tenant: "meier", Name: "ben", Role: RoleUser, Permissions: []Permission{PermHosting}})
	st, _ = s.State()
	if m, _ := st.Member("meier.ben"); m.Role != RoleUser || !m.Has(PermHosting) || m.Has(PermFiles) {
		t.Fatalf("%+v", m)
	}
	mustApply(t, s, anna, Request{Action: ActUserUpdate, Tenant: "meier", Name: "ben", Disabled: ptr(true)})
	if !h.locked["meier.ben"] {
		t.Fatal("not locked")
	}
	mustApply(t, s, anna, Request{Action: ActUserPassword, Tenant: "meier", Name: "ben", Password: "neues-passwort-1"})
	if h.pw["meier.ben"] != "neues-passwort-1" {
		t.Fatal("password not set")
	}
	if _, err := s.Apply(ctx, anna, Request{Action: ActUserDelete, Tenant: "meier", Name: "ben", Confirm: "falsch"}); err == nil {
		t.Fatal("deleted without confirmation")
	}
	mustApply(t, s, anna, Request{Action: ActUserDelete, Tenant: "meier", Name: "ben", Confirm: "ben"})
	if st, _ := s.State(); len(st.MembersOf("meier")) != 1 {
		t.Fatal("member not removed")
	}
	if len(h.deleted) != 1 || h.deleted[0] != "meier.ben" {
		t.Fatalf("%v", h.deleted)
	}
}

func TestSelfPassword(t *testing.T) {
	s, h := setup(t)
	ben := model.Actor{User: "meier.ben"}
	ctx := context.Background()
	mustApply(t, s, ben, Request{Action: ActSelfPassword, Tenant: "meier", Name: "ben", Password: "mein-neues-pw-1"})
	if h.pw["meier.ben"] != "mein-neues-pw-1" {
		t.Fatal("not set")
	}
	if _, err := s.Apply(ctx, ben, Request{Action: ActSelfPassword, Tenant: "meier", Name: "anna", Password: "mein-neues-pw-1"}); err == nil {
		t.Fatal("changed the password of someone else")
	}
	if _, err := s.Apply(ctx, ben, Request{Action: ActSelfPassword, Tenant: "huber", Name: "ben", Password: "mein-neues-pw-1"}); err == nil {
		t.Fatal("other tenant")
	}
}

func TestDeleteTenant(t *testing.T) {
	s, h := setup(t)
	ctx := context.Background()
	if _, err := s.Apply(ctx, sysadmin, Request{Action: ActTenantDelete, Tenant: "meier", Confirm: "meier"}); err == nil || kindOf(err) != model.KindConflict {
		t.Fatalf("deleted a tenant with users: %v", err)
	}
	mustApply(t, s, sysadmin, Request{Action: ActTenantCreate, Tenant: "leer", Name: "Leer"})
	if _, err := s.Apply(ctx, sysadmin, Request{Action: ActTenantDelete, Tenant: "leer"}); err == nil {
		t.Fatal("deleted without confirmation")
	}
	res := mustApply(t, s, sysadmin, Request{Action: ActTenantDelete, Tenant: "leer", Confirm: "leer"})
	if h.groups["t-leer"] {
		t.Fatal("group kept")
	}
	if len(res.Warnings) == 0 {
		t.Fatal("no hint about the kept folder")
	}
}

func TestOrphanedMembership(t *testing.T) {
	s, h := setup(t)
	delete(h.users, "meier.ben") // account removed behind our back
	mustApply(t, s, sysadmin, Request{Action: ActUserDelete, Tenant: "meier", Name: "ben", Confirm: "ben"})
	if st, _ := s.State(); len(st.MembersOf("meier")) != 1 {
		t.Fatal("orphan not removed")
	}
}

func TestScope(t *testing.T) {
	sys := Scope{User: "root2", Role: RoleSysadmin, Sysadmin: true}
	acting := Scope{User: "root2", Tenant: "meier", Role: RoleAdmin, Sysadmin: true, ActingAs: "admin", Permissions: AllPermissions}
	adm := Scope{User: "meier.anna", Tenant: "meier", Role: RoleAdmin, Permissions: AllPermissions}
	usr := Scope{User: "meier.ben", Tenant: "meier", Role: RoleUser, Permissions: []Permission{PermFiles}}
	var none Scope
	if !sys.IsSystem() || acting.IsSystem() || adm.IsSystem() || none.IsSystem() {
		t.Fatal("IsSystem")
	}
	if sys.RequireAdmin() != nil || adm.RequireAdmin() != nil || acting.RequireAdmin() != nil || usr.RequireAdmin() == nil || none.RequireAdmin() == nil {
		t.Fatal("RequireAdmin")
	}
	if sys.RequireSystem() != nil || acting.RequireSystem() == nil || adm.RequireSystem() == nil {
		t.Fatal("RequireSystem")
	}
	for _, c := range []struct {
		s     Scope
		owner string
		want  bool
	}{
		{sys, "", true}, {sys, "system", true}, {sys, "meier", true}, {sys, "huber", true},
		{acting, "meier", true}, {acting, "huber", false}, {acting, "", false}, {acting, "system", false},
		{adm, "meier", true}, {adm, "huber", false}, {adm, "", false}, {adm, "system", false},
		{usr, "meier", true}, {usr, "huber", false},
		{none, "", false}, {none, "meier", false},
	} {
		if got := c.s.CanSee(c.owner); got != c.want {
			t.Errorf("%+v CanSee(%q) = %v", c.s, c.owner, got)
		}
	}
	if !usr.Has(PermFiles) || usr.Has(PermHosting) || !adm.Has(PermHosting) || none.Has(PermFiles) {
		t.Fatal("Has")
	}
	a := acting.Actor(model.Actor{User: "root2"})
	if a.Tenant != "meier" || a.ActingAs != "admin" {
		t.Fatalf("%+v", a)
	}
	if a := sys.Actor(model.Actor{User: "root2"}); a.Tenant != "" || a.ActingAs != "" {
		t.Fatalf("%+v", a)
	}
	ctx := WithScope(context.Background(), adm)
	if FromContext(ctx).Tenant != "meier" || FromContext(context.Background()).Valid() {
		t.Fatal("context")
	}
}

func TestLimitsValidate(t *testing.T) {
	if (Limits{}).Validate() != nil || (Limits{Users: 5, CPUPercent: 800}).Validate() != nil {
		t.Fatal("valid limits refused")
	}
	if (Limits{DiskGB: -1}).Validate() == nil || (Limits{CPUPercent: 900}).Validate() == nil || (Limits{RAMMB: 2_000_000}).Validate() == nil {
		t.Fatal("invalid limits accepted")
	}
}
