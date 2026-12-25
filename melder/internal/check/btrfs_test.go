package check

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"nasmelder/internal/model"
	"nasmelder/internal/sys"
)

const volume1 = "/srv/dev-disk-by-uuid-3f6c1d2a-8b4e-4c71-9a35-0e2d7b9f41c6"

func TestParseMountInfo(t *testing.T) {
	ms := ParseMountInfo(readTestdata(t, "proc-self-mountinfo.txt"))
	if len(ms) != 15 {
		t.Fatalf("got %d mounts", len(ms))
	}
	wd := mountAt(ms, "/mnt/WD Red")
	if wd == nil || wd.Source != "/dev/sdc1" || wd.Dev != "8:33" || wd.FSType != "btrfs" {
		t.Errorf("octal escape or fields: %+v", wd)
	}
	kopia := mountAt(ms, "/srv/sftp/nas2-backup/kopia")
	if kopia == nil || kopia.Root != "/Backup-Remote" || kopia.Dev != "0:38" || !strings.Contains(kopia.Super, "subvol=/Backup-Remote") {
		t.Errorf("bind mount: %+v", kopia)
	}
	if m := containingMount(ms, volume1+"/share/x"); m == nil || m.Point != volume1 {
		t.Errorf("containingMount: %+v", m)
	}
	if m := containingMount(ms, "/srv/other"); m == nil || m.Point != "/" {
		t.Errorf("containingMount root: %+v", m)
	}
	if mountAt(ms, "/volume1") != nil {
		t.Error("/volume1 is a symlink, not a mount point")
	}
}

// One target per filesystem: the configured /volume1 (resolved), not the
// shorter bind mount /srv/sftp/nas2-backup/kopia of the same filesystem.
func TestBtrfsAutoTargets(t *testing.T) {
	env := envOf(fake(t))
	ms := ParseMountInfo(readTestdata(t, "proc-self-mountinfo.txt"))
	got := autoTargets(env, ms, []string{"/", "/volume1"})
	want := []btrfsTarget{
		{Name: "/", Path: "/", Dev: "0:26"},
		{Name: "/mnt/WD Red", Path: "/mnt/WD Red", Dev: "8:33"},
		{Name: "/volume1", Path: volume1, Dev: "0:38"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("autoTargets =\n %+v\nwant\n %+v", got, want)
	}
	// Without preferred names the top-level subvolume mount wins.
	got = autoTargets(env, ms, nil)
	if len(got) != 3 || got[2].Name != volume1 {
		t.Errorf("without prefer: %+v", got)
	}
}

func TestBtrfsConfiguredMountsOncePerFilesystem(t *testing.T) {
	f := fake(t)
	c := &Btrfs{Cfg: defaults().Btrfs}
	c.Cfg.Mounts = []string{"/", "/volume1", "/srv/sftp/nas2-backup/kopia", "/home", "/boot"}
	env := envOf(f)
	var debug []string
	env.Debug = func(format string, a ...any) { debug = append(debug, fmt.Sprintf(format, a...)) }
	rs := run(t, c, env)
	want(t, rs, "btrfs.stats./volume1", model.OK)
	want(t, rs, "btrfs.scrub./volume1", model.OK)
	want(t, rs, "btrfs.stats./", model.OK)
	want(t, rs, "btrfs.stats./boot", model.Warn, "kein eingehängtes Btrfs", "ext4")
	for _, k := range []string{"btrfs.stats./srv/sftp/nas2-backup/kopia", "btrfs.stats./home"} {
		if _, ok := rs[k]; ok {
			t.Errorf("%s checked although its filesystem was already checked", k)
		}
	}
	if len(debug) != 2 || !strings.Contains(debug[0], "kopia übersprungen") {
		t.Errorf("debug: %q", debug)
	}
	calls := strings.Join(f.Calls(), "\n")
	if !strings.Contains(calls, "btrfs device stats "+volume1) || strings.Contains(calls, "btrfs device stats /volume1") {
		t.Errorf("commands must use the resolved path:\n%s", calls)
	}
}

func TestDeviceStats(t *testing.T) {
	clean := ParseDeviceStats(readTestdata(t, "btrfs-device-stats.txt"))
	if len(clean) != 5 {
		t.Fatalf("got %d counters", len(clean))
	}
	r := EvaluateDeviceStats("/volume1", clean)
	if r.Level != model.OK {
		t.Errorf("clean: %v", r.Level)
	}

	errs := ParseDeviceStats(readTestdata(t, "btrfs-device-stats-errors.txt"))
	if len(errs) != 10 || errs[1].Value != 17 || errs[1].Name != "read_io_errs" || errs[1].Device != "/dev/mapper/volume1" {
		t.Fatalf("parse: %+v", errs)
	}
	r = EvaluateDeviceStats("/volume1", errs)
	if r.Level != model.Critical {
		t.Errorf("corruption must be critical, got %v", r.Level)
	}
	want(t, map[string]model.Result{r.Key: r}, "btrfs.stats./volume1", model.Critical,
		"17 Lesefehler auf /dev/mapper/volume1", "3 Prüfsummenfehler", "btrfs device stats -z /volume1")

	r = EvaluateDeviceStats("/mnt/WD Red", ParseDeviceStats(readTestdata(t, "btrfs-device-stats-wd.txt")))
	if r.Level != model.Warn {
		t.Errorf("read errors only: %v", r.Level)
	}
}

func TestScrubParse(t *testing.T) {
	s := ParseScrub(readTestdata(t, "btrfs-scrub-status.txt"))
	exp := time.Date(2026, 11, 1, 3, 0, 2, 0, time.Local)
	if !s.Started.Equal(exp) || s.Status != "finished" || s.ErrorSummary != "no errors found" || s.Duration != "2:41:17" {
		t.Errorf("finished: %+v", s)
	}
	e := ParseScrub(readTestdata(t, "btrfs-scrub-status-errors.txt"))
	if e.Corrected != 4 || e.Uncorrectable != 3 || e.ErrorSummary != "read=2 csum=5" {
		t.Errorf("errors: %+v", e)
	}
	if n := ParseScrub(readTestdata(t, "btrfs-scrub-status-none.txt")); !n.NoStats {
		t.Errorf("none: %+v", n)
	}
}

func TestScrubEvaluate(t *testing.T) {
	c := &Btrfs{Cfg: defaults().Btrfs}
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.Local)
	cases := []struct {
		file string
		lvl  model.Level
		sub  string
	}{
		{"btrfs-scrub-status.txt", model.OK, "ohne Fehler"},
		{"btrfs-scrub-status-errors.txt", model.Critical, "3 beschädigte Stellen"},
		{"btrfs-scrub-status-none.txt", model.Info, "noch nie"},
		{"btrfs-scrub-status-old.txt", model.Warn, "vor 119 Tagen"},
		{"btrfs-scrub-status-aborted.txt", model.Info, "unterbrochen"},
	}
	for _, tc := range cases {
		r := c.EvaluateScrub("/volume1", ParseScrub(readTestdata(t, tc.file)), now)
		want(t, map[string]model.Result{r.Key: r}, "btrfs.scrub./volume1", tc.lvl, tc.sub)
	}
	// Corrected errors only: warning.
	r := c.EvaluateScrub("/volume1", Scrub{Status: "finished", Started: now.Add(-time.Hour), ErrorSummary: "csum=2", Corrected: 2}, now)
	if r.Level != model.Warn {
		t.Errorf("corrected: %v", r.Level)
	}
	r = c.EvaluateScrub("/volume1", Scrub{Status: "running", Started: now.Add(-time.Hour), ErrorSummary: "no errors found"}, now)
	if r.Level != model.OK {
		t.Errorf("running: %v", r.Level)
	}
}

func TestBtrfsRun(t *testing.T) {
	rs := run(t, &Btrfs{Cfg: defaults().Btrfs, Prefer: defaults().Filesystem.Mounts}, envOf(fake(t)))
	want(t, rs, "btrfs.stats./", model.OK)
	want(t, rs, "btrfs.scrub./volume1", model.OK, "01.11.2026 03:00")
	want(t, rs, "btrfs.stats./mnt/WD Red", model.Warn, "4 Lesefehler")
	want(t, rs, "btrfs.scrub./mnt/WD Red", model.Info, "noch nie")
	if len(rs) != 6 {
		t.Errorf("got %d results", len(rs))
	}
}

func TestBtrfsCommandFails(t *testing.T) {
	f := emptyFake()
	f.Commands = []sys.FakeCommand{
		{Args: []string{"btrfs", "device", "stats", "/data"}, Exit: 1, Stderr: "ERROR: not a btrfs filesystem: /data"},
		{Args: []string{"btrfs", "scrub", "status", "/data"}, Missing: true},
	}
	f.Texts = map[string]string{"/proc/self/mountinfo": "40 1 0:38 / /data rw - btrfs /dev/sdx rw,subvol=/\n"}
	c := &Btrfs{Cfg: defaults().Btrfs}
	c.Cfg.Mounts = []string{"/data"}
	rs := run(t, c, envOf(f))
	want(t, rs, "btrfs.stats./data", model.Warn, "not a btrfs filesystem")
	want(t, rs, "btrfs.scrub./data", model.Warn, "btrfs-progs")

	// mountinfo unreadable: previous entries are kept.
	rs = run(t, c, envOf(emptyFake()))
	want(t, rs, "btrfs", model.Warn, "Dateisysteme nicht lesbar")
	if !rs["btrfs.*"].Keep {
		t.Error("keep missing")
	}
}

func TestFilesystem(t *testing.T) {
	c := &Filesystem{Cfg: defaults().Filesystem}
	rs := run(t, c, envOf(fake(t)))
	want(t, rs, "filesystem./", model.OK, "41 % belegt")
	r := want(t, rs, "filesystem./volume1", model.OK, "/volume1: 78 % belegt")
	if !strings.HasPrefix(r.Title, "/volume1") || !strings.HasPrefix(r.Text, "/volume1 (btrfs) ") || strings.Contains(r.Text, volume1) {
		t.Errorf("configured name must be shown: %q / %q", r.Title, r.Text)
	}

	f := fake(t)
	f.Usage[volume1] = sys.FakeUsage{Total: 1000, Free: 120, Avail: 120} // 88 %
	rs = run(t, c, envOf(f))
	want(t, rs, "filesystem./volume1", model.Warn, "/volume1 zu 88 % voll", "Snapshots", "du -xh --max-depth=2 /volume1/ ")
	f.Usage[volume1] = sys.FakeUsage{Total: 1000, Free: 40, Avail: 30} // like df: 960/(960+30) = 97 %
	rs = run(t, c, envOf(f))
	want(t, rs, "filesystem./volume1", model.Critical, "zu 97 % voll")

	c.Cfg.Mounts = []string{"/volume2"}
	rs = run(t, c, envOf(f))
	want(t, rs, "filesystem./volume2", model.Critical, "nicht eingehängt")

	// Symlink target exists but nothing is mounted there (volume locked).
	f.Links["/volume1"] = "/srv/dev-disk-by-uuid-0000"
	c.Cfg.Mounts = []string{"/volume1"}
	want(t, run(t, c, envOf(f)), "filesystem./volume1", model.Critical, "/volume1 ist nicht eingehängt", "/volume1 ist kein Einhängepunkt")
	// Dangling symlink.
	f.Links["/volume1"] = ""
	want(t, run(t, c, envOf(f)), "filesystem./volume1", model.Critical, "nicht erreichbar")
}

func TestUsedPercentLikeDf(t *testing.T) {
	u := sys.Usage{Total: 100, Free: 10, Avail: 5} // 90 used, 5 avail → 94,7 %
	if p := u.UsedPercent(); p < 94.7 || p > 94.8 {
		t.Errorf("UsedPercent = %v", p)
	}
}
