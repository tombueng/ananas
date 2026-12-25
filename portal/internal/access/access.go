// Package access holds the sign-in origin rules of the portal: from which
// classes of network (package herkunft: lan, tunnel, internet) and from which
// fixed addresses each user may sign in. The rules live in one root-owned
// JSON file next to the TOTP records; only the root helper and the command
// `nasportal access-reset` write it.
//
// A user without an entry may sign in from all origins.
// New users get the default, which starts as "home network only".
package access

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"nasportal/internal/legacyfields"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"nasportal/internal/fsx"
	"nasportal/internal/model"
	"nasportal/internal/origin"
)

// MaxAusnahmen limits the fixed addresses of one rule.
const MaxExceptions = 32

// Alle is the rule that allows every origin.
func All() model.LoginRule {
	r := model.LoginRule{Allowed: []string{}, Exceptions: []string{}}
	for _, a := range origin.All {
		r.Allowed = append(r.Allowed, string(a))
	}
	return r
}

// StandardVorgabe is the rule new users get until the default is changed:
// home network yes, tunnel no, internet no.
func StandardDefault() model.LoginRule {
	return model.LoginRule{Allowed: []string{string(origin.LAN)}, Exceptions: []string{}}
}

// Normalisieren checks a rule and returns it in canonical form (classes in
// the order lan, tunnel, internet without duplicates; exceptions as masked
// CIDR, sorted, without duplicates). A rule that allows nothing is refused.
func Normalize(r model.LoginRule) (model.LoginRule, error) {
	have := map[origin.Art]bool{}
	for _, s := range r.Allowed {
		a := origin.Art(s)
		if !a.Valid() {
			return r, model.Errorf(model.KindInvalid, "unknown origin %q (lan, tunnel or internet)", s)
		}
		have[a] = true
	}
	out := model.LoginRule{Allowed: []string{}, Exceptions: []string{}}
	for _, a := range origin.All {
		if have[a] {
			out.Allowed = append(out.Allowed, string(a))
		}
	}
	seen := map[string]bool{}
	for _, s := range r.Exceptions {
		p, err := parseNetwork(s)
		if err != nil {
			return r, model.Errorf(model.KindInvalid, "exception %q: not an address or network (CIDR)", s)
		}
		if seen[p.String()] {
			continue
		}
		seen[p.String()] = true
		out.Exceptions = append(out.Exceptions, p.String())
	}
	sort.Strings(out.Exceptions)
	if len(out.Exceptions) > MaxExceptions {
		return r, model.Errorf(model.KindInvalid, "at most %d exceptions", MaxExceptions)
	}
	if len(out.Allowed) == 0 && len(out.Exceptions) == 0 {
		return r, model.Errorf(model.KindInvalid, "at least one origin is needed – otherwise nobody can sign in")
	}
	return out, nil
}

func parseNetwork(s string) (netip.Prefix, error) {
	if p, err := netip.ParsePrefix(s); err == nil {
		return netip.PrefixFrom(p.Addr().Unmap(), unmapBits(p)).Masked(), nil
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Prefix{}, err
	}
	a = a.Unmap().WithZone("")
	return netip.PrefixFrom(a, a.BitLen()), nil
}

// unmapBits turns the length of an IPv4-in-IPv6 prefix into an IPv4 length.
func unmapBits(p netip.Prefix) int {
	if p.Addr().Is4In6() {
		return p.Bits() - 96
	}
	return p.Bits()
}

// Zulaessig reports whether a rule lets address a (class k) sign in. A nil
// rule allows everything. Exceptions count whatever the class.
func Allowed(r *model.LoginRule, k origin.Art, a netip.Addr) bool {
	if r == nil {
		return true
	}
	for _, e := range r.Allowed {
		if origin.Art(e) == k {
			return true
		}
	}
	a = a.Unmap().WithZone("")
	for _, e := range r.Exceptions {
		if p, err := parseNetwork(e); err == nil && p.Contains(a) {
			return true
		}
	}
	return false
}

// ErlaubtKlasse reports whether the rule lets the class in (exceptions ignored).
func AllowedClass(r *model.LoginRule, k origin.Art) bool {
	if r == nil {
		return true
	}
	for _, e := range r.Allowed {
		if origin.Art(e) == k {
			return true
		}
	}
	return false
}

// ---------------- file ----------------

// Daten is the content of the rules file.
type Data struct {
	Version int                        `json:"version"`
	Default *model.LoginRule           `json:"default,omitempty"`
	User    map[string]model.LoginRule `json:"users"`
}

// Store reads and writes the rules file. Path "" keeps everything in memory
// (demo, tests).
type Store struct {
	Path string

	mu  sync.Mutex
	mem *Data
}

func (s *Store) load() (Data, error) {
	d := Data{Version: 1, User: map[string]model.LoginRule{}}
	if s.Path == "" {
		if s.mem != nil {
			d = *s.mem
			d.User = map[string]model.LoginRule{}
			for k, v := range s.mem.User {
				d.User[k] = v
			}
		}
		return d, nil
	}
	b, err := os.ReadFile(s.Path)
	if errors.Is(err, os.ErrNotExist) {
		return d, nil
	}
	if err != nil {
		return d, err
	}
	b = legacyfields.TranslateJSON(b, "users", "benutzer") // file of the German versions
	if err := json.Unmarshal(b, &d); err != nil || d.Version != 1 {
		return Data{}, fmt.Errorf("%s: unreadable origin rules", s.Path)
	}
	if d.User == nil {
		d.User = map[string]model.LoginRule{}
	}
	return d, nil
}

func (s *Store) save(d Data) error {
	d.Version = 1
	if s.Path == "" {
		s.mem = &d
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o750); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(d, "", "  ")
	if err := fsx.WriteFileAtomic(s.Path, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Chmod(s.Path, 0o600)
}

// Lesen returns the whole file content.
func (s *Store) Read() (Data, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.load()
}

// Regel returns the rule of a user; nil = no entry = all origins. A file that
// cannot be read gives nil as well (a broken file must not lock everybody out)
// together with the error.
func (s *Store) Rule(user string) (*model.LoginRule, error) {
	d, err := s.Read()
	if err != nil {
		return nil, err
	}
	if r, ok := d.User[user]; ok {
		return &r, nil
	}
	return nil, nil
}

// Vorgabe returns the rule new users get.
func (s *Store) Default() model.LoginRule {
	d, _ := s.Read()
	if d.Default != nil {
		return *d.Default
	}
	return StandardDefault()
}

func (s *Store) update(f func(*Data) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.load()
	if err != nil {
		return err
	}
	if err := f(&d); err != nil {
		return err
	}
	return s.save(d)
}

// Setzen stores the (already normalized) rule of a user.
func (s *Store) Set(user string, r model.LoginRule) error {
	return s.update(func(d *Data) error { d.User[user] = r; return nil })
}

// Entfernen forgets the entry of a user (deleted account).
func (s *Store) Remove(user string) error {
	return s.update(func(d *Data) error { delete(d.User, user); return nil })
}

// SetzeVorgabe stores the default for new users.
func (s *Store) SetDefault(r model.LoginRule) error {
	return s.update(func(d *Data) error { d.Default = &r; return nil })
}

// Zuruecksetzen is the emergency way: the user may sign in from everywhere
// again (used by `nasportal access-reset`, works without the portal).
// A damaged file is replaced after being moved aside.
func (s *Store) Reset(user string) error {
	err := s.update(func(d *Data) error { d.User[user] = All(); return nil })
	if err != nil && s.Path != "" {
		if _, serr := os.Stat(s.Path); serr == nil {
			if rerr := os.Rename(s.Path, s.Path+".kaputt"); rerr != nil {
				return err
			}
			return s.update(func(d *Data) error { d.User[user] = All(); return nil })
		}
	}
	return err
}

// ---------------- service (rules with the safety checks) ----------------

// Konto is what the lock-out check needs to know about an account.
type Account struct {
	Name    string
	Admin   bool
	Blocked bool
}

// Dienst changes rules with the safety checks of the helper.
type Service struct {
	Store *Store
	// Konten lists the regular accounts.
	Accounts func(ctx context.Context) ([]Account, error)
}

// Setzen validates and stores the rule of user. Besides the format it makes
// sure that at least one active administrator can still sign in from the
// home network (lan), so the portal stays reachable.
func (d *Service) Set(ctx context.Context, user string, r model.LoginRule) error {
	n, err := Normalize(r)
	if err != nil {
		return err
	}
	accounts, err := d.Accounts(ctx)
	if err != nil {
		return err
	}
	found := false
	for _, k := range accounts {
		found = found || k.Name == user
	}
	if !found {
		return model.Errorf(model.KindNotFound, "user %q does not exist", user)
	}
	data, err := d.Store.Read()
	if err != nil {
		return err
	}
	data.User[user] = n
	if !adminMitLAN(accounts, data) {
		return model.Errorf(model.KindConflict, "at least one active administrator must be able to sign in from the home network (lan)")
	}
	return d.Store.Set(user, n)
}

func adminMitLAN(accounts []Account, d Data) bool {
	for _, k := range accounts {
		if !k.Admin || k.Blocked {
			continue
		}
		r, ok := d.User[k.Name]
		if !ok || AllowedClass(&r, origin.LAN) {
			return true
		}
	}
	return false
}

// SetzeVorgabe validates and stores the default for new users.
func (d *Service) SetDefault(r model.LoginRule) error {
	n, err := Normalize(r)
	if err != nil {
		return err
	}
	return d.Store.SetDefault(n)
}

// NeuerBenutzer gives a new account the default rule.
func (d *Service) NewUser(user string) error {
	return d.Store.Set(user, d.Store.Default())
}

// Annotieren fills the rules into an account list (nil rule = no entry).
func (d *Service) Annotate(a *model.Accounts) {
	data, err := d.Store.Read()
	if err != nil {
		return
	}
	for i := range a.Users {
		if r, ok := data.User[a.Users[i].Name]; ok {
			r := r
			a.Users[i].Origin = &r
		}
	}
	v := d.Store.Default()
	a.OriginDefault = &v
}
