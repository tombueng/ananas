package check

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"nasmelder/internal/model"
	"nasmelder/internal/sys"
)

func TestStart(t *testing.T) {
	f := fake(t)
	boot := "aaaaaaaa-1111-2222-3333-444444444444"
	f.Texts["/proc/sys/kernel/random/boot_id"] = boot + "\n"
	f.Texts["/proc/uptime"] = "600 1000\n"
	env := envOf(f)
	key := "start.unsauber.aaaaaaaa"
	if r := run(t, &Start{}, env); r["start.sauber"].Level != model.OK {
		t.Errorf("without file: %+v", r)
	}
	lastSeen := env.Now.Add(-40 * 60 * 1e9).Unix()
	f.Texts[uncleanFile] = "boot=" + boot + "\nvorher=bbbb-cccc\nzuletzt=" + strconv.FormatInt(lastSeen, 10) + "\n"
	f.Commands = append(f.Commands,
		sys.FakeCommand{Args: []string{"journalctl", "--no-pager", "--quiet", "-o", "short-iso", "-n", "12", "_BOOT_ID=bbbbcccc"},
			Text: "2026-11-28T09:20:00+01:00 nas kernel: last words\n"},
		sys.FakeCommand{Args: []string{"journalctl", "--no-pager", "--quiet", "-b", "-n", "12", "-o", "short-iso", "--case-sensitive=false", "--grep=recovery|orphan|unclean|not properly", "-k"},
			Text: "2026-11-28T10:00:00+01:00 nas kernel: EXT4-fs (md2): recovery complete\n"})
	r := run(t, &Start{}, env)[key]
	if r.Level != model.Warn || !strings.Contains(r.Title, "Unerwarteter Neustart am") || !strings.Contains(r.Text, "30 Min. vor dem Neustart") ||
		!strings.Contains(r.Log, "last words") || !strings.Contains(r.Log, "recovery complete") {
		t.Errorf("unsauber: %+v", r)
	}
	// another boot (clean restart since) or a day later: fine again
	f.Texts["/proc/uptime"] = "90000 1\n"
	if _, ok := run(t, &Start{}, env)[key]; ok {
		t.Error("no message any more after one day")
	}
	f.Texts["/proc/uptime"] = "600 1\n"
	f.Texts["/proc/sys/kernel/random/boot_id"] = "ffffffff-0000\n"
	if r := run(t, &Start{}, env); r["start.sauber"].Level != model.OK {
		t.Errorf("later clean start: %+v", r)
	}
}

func TestStartNewUncleanFile(t *testing.T) {
	f := fake(t)
	boot := "aaaaaaaa-1111"
	f.Texts["/proc/sys/kernel/random/boot_id"] = boot + "\n"
	f.Texts["/proc/uptime"] = "600 1000\n"
	env := envOf(f)
	f.Texts[uncleanFile] = "boot=" + boot + "\nbefore=bbbb-cccc\nlast=" + strconv.FormatInt(env.Now.Add(-time.Hour).Unix(), 10) + "\n"
	got := run(t, &Start{}, env)
	found := false
	for k := range got {
		if strings.HasPrefix(k, "start.unsauber") {
			found = true
		}
	}
	if !found {
		t.Errorf("no unclean result: %+v", got)
	}
}
