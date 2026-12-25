package netedit

// Regression tests: the helper must not trust a pending-change file it did not write itself.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"nasportal/internal/model"
)

// forged writes a state file and the "backup" it points to, like the
// evidence test TestNachweisZustandsdateiGefaelscht did.
func forged(t *testing.T, m *Manager, st State, mode os.FileMode) {
	t.Helper()
	b, _ := json.Marshal(st)
	os.MkdirAll(filepath.Dir(m.StateFile), 0o700)
	if err := os.WriteFile(m.StateFile, b, mode); err != nil {
		t.Fatal(err)
	}
	os.Chmod(m.StateFile, mode)
}

func TestH2ForgedStateRejected(t *testing.T) {
	m, r, dir, _ := setup(t)
	target := filepath.Join(dir, "etc", "sudoers.d", "nasportal") // stands for /etc/sudoers.d/nasportal
	os.MkdirAll(filepath.Dir(target), 0o755)
	victim := filepath.Join(dir, "etc", "wichtig.conf")
	os.WriteFile(victim, []byte("x\n"), 0o644)
	evil := filepath.Join(dir, "boese")
	copyPath := filepath.Join(evil, strings.TrimPrefix(target, "/"))
	os.MkdirAll(filepath.Dir(copyPath), 0o700)
	os.WriteFile(copyPath, []byte("nasportal ALL=(ALL) NOPASSWD: ALL\n"), 0o440)

	cases := map[string]State{
		"foreign target":      {BackupSet: "20261128T103000", Files: []FileEntry{{Path: target, Existed: true}, {Path: victim}}},
		"backup set escapes":  {BackupSet: "../../boese", Files: []FileEntry{{Path: m.Cfg.NetworkFile, Existed: true}}},
		"absolute backup set": {BackupSet: evil, Files: []FileEntry{{Path: m.Cfg.NetworkFile, Existed: true}}},
		"unclean path":        {BackupSet: "20261128T103000", Files: []FileEntry{{Path: m.Cfg.NetworkFile + "/../../etc/wichtig.conf"}}},
		"bad host name":       {BackupSet: "20261128T103000", OldHostname: "x\nInjected"},
	}
	for name, st := range cases {
		st.NetPending = model.NetPending{ID: "gefaelscht1"}
		forged(t, m, st, 0o600)
		if err := m.Revert(context.Background(), "gefaelscht1"); err == nil {
			t.Errorf("%s: forged state accepted", name)
		}
	}
	// a bad id
	forged(t, m, State{NetPending: model.NetPending{ID: "x/../y"}, BackupSet: "20261128T103000"}, 0o600)
	if err := m.Revert(context.Background(), "x/../y"); err == nil {
		t.Error("bad id accepted")
	}
	if b, err := os.ReadFile(target); err == nil {
		t.Fatalf("target written: %q", b)
	}
	if _, err := os.Stat(victim); err != nil {
		t.Fatal("victim deleted")
	}
	for _, c := range r.calls {
		if strings.Contains(c, "systemctl stop") && !strings.Contains(c, "nasportal-net-rollback-") {
			t.Fatalf("foreign unit stopped: %s", c)
		}
	}
}

func TestH2StateFileProperties(t *testing.T) {
	m, _, _, _ := setup(t)
	good := State{NetPending: model.NetPending{ID: "abcdef12"}, BackupSet: "20261128T103000",
		Files: []FileEntry{{Path: m.Cfg.NetworkFile, Existed: true}}}
	// readable or writable by others → ignored
	forged(t, m, good, 0o644)
	if st, err := LoadState(m.env()); st != nil || err == nil {
		t.Fatal("world-readable state file accepted")
	}
	// a symlink → ignored
	os.Remove(m.StateFile)
	real := m.StateFile + ".real"
	b, _ := json.Marshal(good)
	os.WriteFile(real, b, 0o600)
	os.Symlink(real, m.StateFile)
	if st, err := LoadState(m.env()); st != nil || err == nil {
		t.Fatal("symlinked state file accepted")
	}
	os.Remove(m.StateFile)
	// directory writable by others → ignored
	forged(t, m, good, 0o600)
	os.Chmod(filepath.Dir(m.StateFile), 0o777)
	if st, err := LoadState(m.env()); st != nil || err == nil {
		t.Fatal("state in a world-writable directory accepted")
	}
	os.Chmod(filepath.Dir(m.StateFile), 0o700)
	// the proper file is accepted
	if st, err := LoadState(m.env()); st == nil || err != nil {
		t.Fatalf("valid state refused: %v", err)
	}
}

// The timer command only carries the id; everything else comes from config.
func TestH2TimerCommand(t *testing.T) {
	m, r, _, _ := setup(t)
	res, err := m.Apply(context.Background(), newSettings, "admin")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(m.StateFile)
	for _, forbidden := range []string{"backup_dir", "audit_log", "timer_unit", m.BackupDir} {
		if strings.Contains(string(raw), forbidden) {
			t.Errorf("state file contains %q", forbidden)
		}
	}
	if !r.has("net-rollback --config /etc/nasportal/config.toml " + res.Pending.ID) {
		t.Fatalf("calls %v", r.calls)
	}
}
