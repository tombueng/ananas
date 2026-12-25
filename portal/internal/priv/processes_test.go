package priv

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"nasportal/internal/config"
	"nasportal/internal/model"
)

func TestCheckProcess(t *testing.T) {
	d := t.TempDir()
	proc := func(pid, stat, cmd string) {
		os.MkdirAll(filepath.Join(d, pid), 0o755)
		os.WriteFile(filepath.Join(d, pid, "stat"), []byte(stat), 0o644)
		os.WriteFile(filepath.Join(d, pid, "cmdline"), []byte(cmd), 0o644)
	}
	proc("100", "100 (kopia) S 1 100 100 0", "kopia\x00snapshot")
	proc("45", "45 (kswapd0) S 2 0 0 0", "")
	proc("50", "50 (systemd-journal) S 1 50 50 0", "/lib/systemd/systemd-journald")
	ok := func(a ProcessArgs) model.Kind {
		_, err := CheckProcess(d, a, 7, 6)
		if err == nil {
			return ""
		}
		return model.KindOf(err)
	}
	if k := ok(ProcessArgs{PID: 100, Name: "kopia", Signal: "term"}); k != "" {
		t.Fatalf("kopia: %s", k)
	}
	for name, c := range map[string]struct {
		a    ProcessArgs
		want model.Kind
	}{
		"pid 1":      {ProcessArgs{PID: 1, Name: "systemd", Signal: "term"}, model.KindDenied},
		"self":       {ProcessArgs{PID: 7, Name: "x", Signal: "term"}, model.KindDenied},
		"parent":     {ProcessArgs{PID: 6, Name: "x", Signal: "term"}, model.KindDenied},
		"kernel":     {ProcessArgs{PID: 45, Name: "kswapd0", Signal: "kill"}, model.KindDenied},
		"protected":  {ProcessArgs{PID: 50, Name: "systemd-journal", Signal: "term"}, model.KindDenied},
		"reused pid": {ProcessArgs{PID: 100, Name: "smbd", Signal: "term"}, model.KindConflict},
		"gone":       {ProcessArgs{PID: 999, Name: "x", Signal: "term"}, model.KindNotFound},
		"bad signal": {ProcessArgs{PID: 100, Name: "kopia", Signal: "hup"}, model.KindInvalid},
	} {
		if k := ok(c.a); k != c.want {
			t.Errorf("%s: %q, want %q", name, k, c.want)
		}
	}
}

func TestCheckUnit(t *testing.T) {
	kind := func(a ProcessArgs) model.Kind {
		if err := CheckUnit(a); err != nil {
			return model.KindOf(err)
		}
		return ""
	}
	for _, c := range []struct {
		a    ProcessArgs
		want model.Kind
	}{
		{ProcessArgs{Unit: "cron.service", Action: "restart"}, ""},
		{ProcessArgs{Unit: "wg-quick@wg0.service", Action: "restart"}, model.KindDenied},
		{ProcessArgs{Unit: "wg-quick@wg0.service", Action: "restart", Extra: true}, ""},
		{ProcessArgs{Unit: "docker.service", Action: "stop"}, model.KindDenied},
		{ProcessArgs{Unit: "systemd-journald.service", Action: "restart", Extra: true}, model.KindDenied},
		{ProcessArgs{Unit: "nasportal-helper.service", Action: "restart", Extra: true}, model.KindDenied},
		{ProcessArgs{Unit: "cron.service", Action: "mask"}, model.KindInvalid},
		{ProcessArgs{Unit: "--now cron.service", Action: "stop"}, model.KindInvalid},
		{ProcessArgs{Unit: "cron.timer", Action: "stop"}, model.KindInvalid},
	} {
		if got := kind(c.a); got != c.want {
			t.Errorf("%+v: %q, want %q", c.a, got, c.want)
		}
	}
}

func TestCheckNice(t *testing.T) {
	d := t.TempDir()
	os.MkdirAll(filepath.Join(d, "100"), 0o755)
	os.WriteFile(filepath.Join(d, "100/stat"), []byte("100 (kopia) S 1 100 100 0"), 0o644)
	os.WriteFile(filepath.Join(d, "100/cmdline"), []byte("kopia\x00"), 0o644)
	if err := CheckNice(d, ProcessArgs{PID: 100, Name: "kopia", Nice: 10}, 7, 6); err != nil {
		t.Fatal(err)
	}
	if err := CheckNice(d, ProcessArgs{PID: 100, Name: "kopia", Nice: -11}, 7, 6); model.KindOf(err) != model.KindInvalid {
		t.Fatal(err)
	}
	if err := CheckNice(d, ProcessArgs{PID: 100, Name: "andere", Nice: 5}, 7, 6); model.KindOf(err) != model.KindConflict {
		t.Fatal(err)
	}
}

// The read operations travel through the helper's JSON path (local mode).
func TestProcessReadOverHelper(t *testing.T) {
	c := NewLocal(NewDirect(config.Config{}), nil)
	ctx := context.Background()
	io, err := c.ProcessIO(ctx)
	if err != nil || len(io) == 0 {
		t.Fatalf("io: %v %v", len(io), err)
	}
	d, err := c.ProcessDetail(ctx, os.Getpid())
	if err != nil || d.PID != os.Getpid() || len(d.Arguments) == 0 {
		t.Fatalf("detail: %+v %v", d, err)
	}
	if _, err := c.ProcessDetail(ctx, 0x7ffffff0); model.KindOf(err) != model.KindNotFound {
		t.Fatalf("unknown pid: %v", err)
	}
	if err := c.ProcessUnit(ctx, ProcessArgs{Unit: "nasportal-helper.service", Action: "stop", Extra: true}); model.KindOf(err) != model.KindDenied {
		t.Fatalf("protected unit: %v", err)
	}
}
