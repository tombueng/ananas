package access

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"nasportal/internal/model"
	"nasportal/internal/origin"
	"net/netip"
)

func TestNormalize(t *testing.T) {
	r, err := Normalize(model.LoginRule{Allowed: []string{"internet", "lan", "lan"}, Exceptions: []string{"203.0.113.5", "10.0.0.7/8", "203.0.113.5/32"}})
	if err != nil {
		t.Fatal(err)
	}
	want := model.LoginRule{Allowed: []string{"lan", "internet"}, Exceptions: []string{"10.0.0.0/8", "203.0.113.5/32"}}
	if !reflect.DeepEqual(r, want) {
		t.Errorf("%+v, want %+v", r, want)
	}
	for _, bad := range []model.LoginRule{
		{Allowed: []string{"mond"}},
		{Allowed: []string{}, Exceptions: []string{}},
		{Allowed: []string{"lan"}, Exceptions: []string{"nope"}},
		{Allowed: []string{"lan"}, Exceptions: []string{"1.2.3.4/33"}},
	} {
		if _, err := Normalize(bad); model.KindOf(err) != model.KindInvalid {
			t.Errorf("%+v: %v", bad, err)
		}
	}
	// exceptions only is fine
	if _, err := Normalize(model.LoginRule{Exceptions: []string{"192.0.2.1"}}); err != nil {
		t.Error(err)
	}
}

func TestAllowed(t *testing.T) {
	a := func(s string) netip.Addr { return netip.MustParseAddr(s) }
	if !Allowed(nil, origin.Internet, a("8.8.8.8")) {
		t.Error("nil rule = everything (migration)")
	}
	r := &model.LoginRule{Allowed: []string{"lan"}, Exceptions: []string{"203.0.113.0/24", "2001:db8::/32"}}
	for _, c := range []struct {
		k    origin.Art
		ip   string
		want bool
	}{
		{origin.LAN, "192.168.1.1", true},
		{origin.Tunnel, "10.213.218.2", false},
		{origin.Internet, "8.8.8.8", false},
		{origin.Internet, "203.0.113.9", true},
		{origin.Internet, "::ffff:203.0.113.9", true},
		{origin.Internet, "2001:db8::5", true},
		{origin.Internet, "2001:db9::5", false},
	} {
		if got := Allowed(r, c.k, a(c.ip)); got != c.want {
			t.Errorf("%s/%s: %v", c.k, c.ip, got)
		}
	}
	if Allowed(&model.LoginRule{}, origin.LAN, a("10.0.0.1")) {
		t.Error("an empty rule allows nothing")
	}
}

func TestStoreFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x", "herkunft.json")
	s := &Store{Path: p}
	if r, err := s.Rule("anna"); r != nil || err != nil {
		t.Fatalf("no file = no entry = everything: %v %v", r, err)
	}
	if v := s.Default(); !reflect.DeepEqual(v.Allowed, []string{"lan"}) {
		t.Errorf("default of the default: %+v", v)
	}
	if err := s.Set("anna", StandardDefault()); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(p)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("file mode: %v %v", err, st)
	}
	// another instance sees it
	if r, _ := (&Store{Path: p}).Rule("anna"); r == nil || r.Allowed[0] != "lan" {
		t.Errorf("%+v", r)
	}
	if err := s.Remove("anna"); err != nil {
		t.Fatal(err)
	}
	if r, _ := s.Rule("anna"); r != nil {
		t.Error("removed")
	}
	// damaged file: reading fails (the helper then refuses sign-ins), the reset replaces it
	os.WriteFile(p, []byte("{kaputt"), 0o600)
	if _, err := s.Rule("anna"); err == nil {
		t.Fatal("damaged file must be an error")
	}
	if err := s.Reset("anna"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p + ".kaputt"); err != nil {
		t.Error("damaged file must be kept aside")
	}
	r, err := s.Rule("anna")
	if err != nil || r == nil || len(r.Allowed) != 3 {
		t.Errorf("after the reset: %+v %v", r, err)
	}
}

func service(admins ...string) (*Service, *[]Account) {
	accounts := []Account{{Name: "alice", Admin: true}, {Name: "anna", Admin: true}, {Name: "svetlana"}, {Name: "gesperrt", Admin: true, Blocked: true}}
	_ = admins
	return &Service{Store: &Store{}, Accounts: func(context.Context) ([]Account, error) { return accounts, nil }}, &accounts
}

func TestServiceLastAdminKeepsLAN(t *testing.T) {
	ctx := context.Background()
	d, accounts := service()
	internet := model.LoginRule{Allowed: []string{"internet"}}
	if err := d.Set(ctx, "alice", internet); err != nil { // anna (no entry) still has everything
		t.Fatal(err)
	}
	if err := d.Set(ctx, "anna", internet); model.KindOf(err) != model.KindConflict {
		t.Fatalf("the last administrator in the lan: %v", err)
	}
	// a locked administrator does not count, and neither does a normal user
	if err := d.Store.Set("gesperrt", All()); err != nil {
		t.Fatal(err)
	}
	if err := d.Set(ctx, "anna", internet); model.KindOf(err) != model.KindConflict {
		t.Fatalf("locked administrators do not count: %v", err)
	}
	// non-administrators may be restricted freely
	if err := d.Set(ctx, "svetlana", internet); err != nil {
		t.Fatal(err)
	}
	// with lan kept it works
	if err := d.Set(ctx, "anna", model.LoginRule{Allowed: []string{"lan", "internet"}}); err != nil {
		t.Fatal(err)
	}
	if err := d.Set(ctx, "niemand", internet); model.KindOf(err) != model.KindNotFound {
		t.Errorf("unknown: %v", err)
	}
	_ = accounts
}

func TestServiceDefaultForNewUsers(t *testing.T) {
	d, _ := service()
	if err := d.NewUser("neu"); err != nil {
		t.Fatal(err)
	}
	if r, _ := d.Store.Rule("neu"); r == nil || !reflect.DeepEqual(r.Allowed, []string{"lan"}) {
		t.Errorf("new user: %+v", r)
	}
	if err := d.SetDefault(model.LoginRule{Allowed: []string{"tunnel", "lan"}}); err != nil {
		t.Fatal(err)
	}
	_ = d.NewUser("neu2")
	if r, _ := d.Store.Rule("neu2"); r == nil || !reflect.DeepEqual(r.Allowed, []string{"lan", "tunnel"}) {
		t.Errorf("new user after the change: %+v", r)
	}
	if err := d.SetDefault(model.LoginRule{}); err == nil {
		t.Error("empty default must be refused")
	}
	var acc model.Accounts
	acc.Users = []model.User{{Name: "neu"}, {Name: "alt"}}
	d.Annotate(&acc)
	if acc.Users[0].Origin == nil || acc.Users[1].Origin != nil || acc.OriginDefault == nil {
		t.Errorf("annotation: %+v", acc)
	}
}
