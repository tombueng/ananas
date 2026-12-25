package main

import (
	"os"
	"strings"
	"testing"
)

// systemd 257 drops CAP_SETUID when a unit has User=root together with
// NoNewPrivileges=yes; the explorer's per-user child then fails with
// "fork/exec: operation not permitted".
func TestHelperUnitKeepsSetuid(t *testing.T) {
	b, err := os.ReadFile("../../packaging/nasportal-helper.service")
	if err != nil {
		t.Fatal(err)
	}
	user, nnp := false, false
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "User=") && strings.TrimPrefix(l, "User=") != "" {
			user = true
		}
		if l == "NoNewPrivileges=yes" {
			nnp = true
		}
		if strings.HasPrefix(l, "CapabilityBoundingSet=") && !strings.Contains(l, "CAP_SETUID") {
			t.Errorf("bounding set without CAP_SETUID: %s", l)
		}
	}
	if user && nnp {
		t.Error("helper unit sets User= together with NoNewPrivileges=yes: systemd then drops CAP_SETUID")
	}
}

func TestCanIdentitySwitch(t *testing.T) {
	_ = canIdentitySwitch() // must not panic; the value depends on the test environment
}
