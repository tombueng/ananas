package access

import (
	"os"
	"path/filepath"
	"testing"
)

// The rules file of the German versions (benutzer/erlaubt/ausnahmen) is read.
func TestOldRulesFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "anmeldeherkunft.json")
	os.WriteFile(p, []byte(`{"version":1,"benutzer":{"neu":{"erlaubt":["lan"],"ausnahmen":["10.0.0.0/8"]}}}`), 0o600)
	d, err := (&Store{Path: p}).load()
	if err != nil {
		t.Fatal(err)
	}
	r, ok := d.User["neu"] // a user name that is also an old field name must survive
	if !ok || len(r.Allowed) != 1 || r.Allowed[0] != "lan" || len(r.Exceptions) != 1 {
		t.Fatalf("%+v", d)
	}
}
