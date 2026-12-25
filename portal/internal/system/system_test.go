package system

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"nasportal/internal/model"
)

const aptConf = `// DS218+
Unattended-Upgrade::Remove-Unused-Dependencies "true";
Unattended-Upgrade::Automatic-Reboot "true";
Unattended-Upgrade::Automatic-Reboot-Time "04:30";
APT::Periodic::Unattended-Upgrade "1";
`

func TestRebootTime(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "52ds218plus-unattended")
	os.WriteFile(f, []byte(aptConf), 0o644)
	r := ReadReboot(f)
	if !r.AutoReboot || r.Time != "04:30" {
		t.Fatalf("%+v", r)
	}
	var dump string
	run := func(_ context.Context, _ string, name string, args ...string) (string, error) {
		b, _ := os.ReadFile(f)
		dump = string(b)
		return dump, nil
	}
	if err := SetRebootTime(context.Background(), run, f, filepath.Join(dir, "backup"), "03:15"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(f)
	if !strings.Contains(string(b), `Automatic-Reboot-Time "03:15";`) || strings.Count(string(b), "Reboot-Time") != 1 ||
		!strings.Contains(string(b), "Remove-Unused-Dependencies") {
		t.Fatalf("file:\n%s", b)
	}
	for _, bad := range []string{"24:00", "4:30", "04:60", "04:30\";x", ""} {
		if err := SetRebootTime(context.Background(), run, f, dir, bad); model.KindOf(err) != model.KindInvalid {
			t.Errorf("%q accepted", bad)
		}
	}
	// apt-config does not confirm -> restored
	bad := func(_ context.Context, _ string, name string, args ...string) (string, error) { return "nothing", nil }
	if err := SetRebootTime(context.Background(), bad, f, filepath.Join(dir, "backup"), "05:00"); err == nil {
		t.Fatal("expected failure")
	}
	if b2, _ := os.ReadFile(f); string(b2) != string(b) {
		t.Fatal("not restored")
	}
	if got := SetRebootTimeText("A \"1\";\n", "02:00"); !strings.HasSuffix(got, "Unattended-Upgrade::Automatic-Reboot-Time \"02:00\";\n") {
		t.Fatalf("append: %q", got)
	}
}

func TestTaskActionValidation(t *testing.T) {
	var calls []string
	run := func(_ context.Context, _ string, name string, args ...string) (string, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		if args[0] == "show" {
			return "btrbk.service\n", nil
		}
		return "", nil
	}
	timers := []string{"btrbk.timer", "fstrim.timer"}
	if err := TaskAction(context.Background(), run, timers, "ssh.service", "run"); model.KindOf(err) != model.KindInvalid {
		t.Fatal("unlisted unit accepted")
	}
	if err := TaskAction(context.Background(), run, timers, "btrbk.timer", "mask"); model.KindOf(err) != model.KindInvalid {
		t.Fatal("unknown action accepted")
	}
	if err := TaskAction(context.Background(), run, timers, "btrbk.timer", "run"); err != nil {
		t.Fatal(err)
	}
	if calls[len(calls)-1] != "systemctl start --no-block -- btrbk.service" {
		t.Fatalf("calls %v", calls)
	}
	TaskAction(context.Background(), run, timers, "fstrim.timer", "disable")
	if calls[len(calls)-1] != "systemctl disable --now -- fstrim.timer" {
		t.Fatalf("calls %v", calls)
	}
	if err := Power("halt", run); model.KindOf(err) != model.KindInvalid {
		t.Fatal("halt accepted")
	}
}
