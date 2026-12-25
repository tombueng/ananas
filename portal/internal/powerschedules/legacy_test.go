package powerschedules

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseUnitsOldAndNewDescription(t *testing.T) {
	for _, d := range []string{"nasportal Energie: Neustart – Wartung", "nasportal power: reboot – Wartung"} {
		a, c, l := parseUnits("[Unit]\nDescription="+d+"\n[Service]\nExecStart=/usr/bin/systemctl reboot\n", "[Timer]\nOnCalendar=Sun 04:30\n")
		if a != "reboot" || c != "Sun 04:30" || l != "Wartung" {
			t.Errorf("%q -> %q %q %q", d, a, c, l)
		}
	}
}

func TestOldPrefixUnitsAreStillManaged(t *testing.T) {
	m := &Manager{Dir: t.TempDir()}
	os.WriteFile(filepath.Join(m.Dir, OldPrefix+"abc123.timer"), []byte("x"), 0o644)
	if p := m.prefixFor("abc123"); p != OldPrefix {
		t.Fatalf("prefix %s", p)
	}
	if p := m.prefixFor("def456"); p != Prefix {
		t.Fatalf("prefix %s", p)
	}
	if got := len(m.timerFiles()); got != 1 {
		t.Fatalf("%d timers", got)
	}
}
