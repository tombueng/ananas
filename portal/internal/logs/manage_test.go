package logs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"nasportal/internal/jobs"
	"nasportal/internal/model"
)

type fakeRun struct {
	mu    sync.Mutex
	calls []string
	out   map[string]string
	fail  map[string]error
}

func (f *fakeRun) cmd(_ context.Context, _ string, name string, args ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	line := strings.TrimSpace(name + " " + strings.Join(args, " "))
	f.calls = append(f.calls, line)
	for k, err := range f.fail {
		if strings.HasPrefix(line, k) {
			return "", err
		}
	}
	for k, v := range f.out {
		if strings.HasPrefix(line, k) {
			return v, nil
		}
	}
	return "", nil
}

func (f *fakeRun) called(prefix string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			return true
		}
	}
	return false
}

func put(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func newManager(t *testing.T, manage bool) (*Manager, *fakeRun, string) {
	t.Helper()
	root := t.TempDir()
	put(t, root, "etc/systemd/journald.conf", "[Journal]\n#Storage=auto\nStorage=persistent\n")
	if err := os.MkdirAll(filepath.Join(root, "var/log/journal/abc"), 0o755); err != nil {
		t.Fatal(err)
	}
	f := &fakeRun{out: map[string]string{"journalctl --disk-usage": "Archived and active journals take up 96.0M in the file system.\n"}}
	m := &Manager{Manage: manage, Root: root, StateDir: filepath.Join(root, "state"), Run: f.cmd, Now: func() time.Time { return time.Unix(1796331900, 0) }}
	return m, f, root
}

func runJob(t *testing.T, r jobs.Runner) []string {
	t.Helper()
	var out []string
	if err := r(context.Background(), func(l string) { out = append(out, l) }); err != nil {
		t.Fatalf("job: %v (%v)", err, out)
	}
	return out
}

func TestSettingsRefusedWhileOff(t *testing.T) {
	m, f, root := newManager(t, false)
	req := Request{MaxUseMiB: 500}
	if _, err := m.Plan(req); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("plan: %v", err)
	}
	if _, _, err := m.Prepare(req, "x", "alice"); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("apply: %v", err)
	}
	if _, _, err := m.PrepareRevert("x"); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("revert: %v", err)
	}
	if _, err := m.VacuumPlan(VacuumRequest{SizeMiB: 100}); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("vacuum plan: %v", err)
	}
	if _, _, err := m.PrepareVacuum(VacuumRequest{SizeMiB: 100}, "x"); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("vacuum: %v", err)
	}
	// reading works, and the drop-in was never written
	h := m.Health(context.Background())
	if h.Manage || h.Journal.Conf.Storage != "persistent" || !h.Journal.Conf.Persistent {
		t.Errorf("health: %+v", h.Journal.Conf)
	}
	if _, err := os.Stat(filepath.Join(root, dropinRel)); err == nil {
		t.Error("drop-in written while off")
	}
	if f.called("systemctl restart") || f.called("journalctl --vacuum") {
		t.Errorf("programs started while off: %v", f.calls)
	}
}

func TestPlanChangeLimits(t *testing.T) {
	cur := Conf{Persistent: true, Overrides: []string{}}
	blocked := func(req Request, code string) {
		t.Helper()
		p, _ := PlanChange(cur, 0, req)
		if p.OK || len(p.Blockers) != 1 || p.Blockers[0].Code != code {
			t.Errorf("%+v: %+v", req, p)
		}
	}
	blocked(Request{}, "nothing_to_do")
	blocked(Request{MaxUseMiB: 49}, "range_max_use")
	blocked(Request{MaxUseMiB: 8193}, "range_max_use")
	blocked(Request{MaxUseMiB: -5}, "range_max_use")
	blocked(Request{RetentionDays: 731}, "range_retention")
	blocked(Request{RetentionDays: -1}, "range_retention")
	blocked(Request{Reset: true}, "nothing_to_do")
	blocked(Request{Reset: true, MaxUseMiB: 100}, "reset_with_values")
	for _, req := range []Request{{MaxUseMiB: 50}, {MaxUseMiB: 8192}, {RetentionDays: 1}, {RetentionDays: 730}} {
		if p, _ := PlanChange(cur, 0, req); !p.OK {
			t.Errorf("%+v refused: %+v", req, p.Blockers)
		}
	}
	p, content := PlanChange(cur, 600<<20, Request{MaxUseMiB: 200, RetentionDays: 3, Restart: true})
	if !p.OK || p.Confirm != "journald: SystemMaxUse=200M, MaxRetentionSec=3d (restart journald)" || p.Title != p.Confirm {
		t.Fatalf("%+v", p)
	}
	if !strings.Contains(content, "SystemMaxUse=200M\n") || !strings.Contains(content, "MaxRetentionSec=3day\n") || !strings.Contains(content, "[Journal]") {
		t.Errorf("content: %q", content)
	}
	codes := map[string]bool{}
	for _, w := range p.Warnings {
		codes[w.Code] = true
	}
	if !codes["shrinks"] || !codes["retention_short"] || codes["no_restart"] {
		t.Errorf("warnings: %+v", p.Warnings)
	}
	last := p.Steps[len(p.Steps)-1].Code
	if last != "restart" {
		t.Errorf("steps: %+v", p.Steps)
	}
	p, _ = PlanChange(Conf{Persistent: false, Overrides: []string{"99-local.conf"}}, 0, Request{MaxUseMiB: 100})
	codes = map[string]bool{}
	for _, w := range p.Warnings {
		codes[w.Code] = true
	}
	if !codes["no_restart"] || !codes["not_persistent"] || !codes["overridden"] || p.Steps[len(p.Steps)-1].Code != "restart_later" {
		t.Errorf("warnings: %+v steps %+v", p.Warnings, p.Steps)
	}
	// the second value of the drop-in is kept
	p, content = PlanChange(Conf{Ours: true, OurMaxUseMiB: 300, OurRetentionDays: 14}, 0, Request{RetentionDays: 30})
	if p.Title != "journald: SystemMaxUse=300M, MaxRetentionSec=30d" || !strings.Contains(content, "SystemMaxUse=300M") {
		t.Errorf("%q %q", p.Title, content)
	}
}

func TestApplyAndRevert(t *testing.T) {
	m, f, root := newManager(t, true)
	ctx := context.Background()
	req := Request{MaxUseMiB: 256, RetentionDays: 30, Restart: true}
	p, err := m.Plan(req)
	if err != nil || !p.OK {
		t.Fatalf("%v %+v", err, p)
	}
	if _, _, err := m.Prepare(req, "wrong", "alice"); model.KindOf(err) != model.KindInvalid {
		t.Errorf("wrong confirmation: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, dropinRel)); err == nil {
		t.Fatal("written before the confirmation")
	}
	if _, _, err := m.Prepare(Request{MaxUseMiB: 10}, "x", "alice"); model.KindOf(err) != model.KindInvalid {
		t.Errorf("out of range: %v", err)
	}
	_, run, err := m.Prepare(req, p.Confirm, "alice")
	if err != nil {
		t.Fatal(err)
	}
	runJob(t, run)
	b, err := os.ReadFile(filepath.Join(root, dropinRel))
	if err != nil || !strings.Contains(string(b), "SystemMaxUse=256M") || !strings.Contains(string(b), "MaxRetentionSec=30day") {
		t.Fatalf("drop-in: %v %q", err, b)
	}
	if !f.called("systemctl restart systemd-journald") {
		t.Errorf("no restart: %v", f.calls)
	}
	// the files of the system itself are untouched
	if c, _ := os.ReadFile(filepath.Join(root, "etc/systemd/journald.conf")); !strings.Contains(string(c), "Storage=persistent") {
		t.Error("journald.conf changed")
	}
	h := m.Health(ctx)
	if !h.Journal.Conf.Ours || h.Journal.Conf.MaxUseMiB != 256 || h.Journal.Conf.RetentionDays != 30 || h.Journal.Conf.Storage != "persistent" || h.Revert == nil || h.Revert.User != "alice" {
		t.Errorf("health after: %+v %+v", h.Journal.Conf, h.Revert)
	}
	// a second change keeps the other value, then undo goes back one step
	f.calls = nil
	p2, _ := m.Plan(Request{MaxUseMiB: 512})
	if p2.Title != "journald: SystemMaxUse=512M, MaxRetentionSec=30d" || p2.Steps[len(p2.Steps)-1].Code != "restart_later" {
		t.Errorf("second plan: %+v", p2)
	}
	_, run, err = m.Prepare(Request{MaxUseMiB: 512}, p2.Confirm, "anna")
	if err != nil {
		t.Fatal(err)
	}
	runJob(t, run)
	if f.called("systemctl restart") {
		t.Errorf("restarted without being asked: %v", f.calls)
	}
	if _, _, err := m.PrepareRevert("nonsense"); model.KindOf(err) != model.KindInvalid {
		t.Errorf("revert confirmation: %v", err)
	}
	title, run, err := m.PrepareRevert(p2.Title)
	if err != nil || title != p2.Title {
		t.Fatalf("%v %q", err, title)
	}
	runJob(t, run)
	b, _ = os.ReadFile(filepath.Join(root, dropinRel))
	if !strings.Contains(string(b), "SystemMaxUse=256M") {
		t.Errorf("not restored: %q", b)
	}
	if f.called("systemctl restart") {
		t.Errorf("undo of a change without restart restarted: %v", f.calls)
	}
	// undo of the first change removes the file again (and restarts, because the change did)
	if _, _, err := m.PrepareRevert(p2.Title); err == nil {
		t.Error("the same undo twice")
	}
	_, run, _ = m.Prepare(Request{Reset: true, Restart: true}, "journald: remove the limits of the portal (restart journald)", "alice")
	runJob(t, run)
	if _, err := os.Stat(filepath.Join(root, dropinRel)); err == nil {
		t.Error("reset left the file")
	}
	f.calls = nil
	_, run, err = m.PrepareRevert("journald: remove the limits of the portal (restart journald)")
	if err != nil {
		t.Fatal(err)
	}
	runJob(t, run)
	if b, _ := os.ReadFile(filepath.Join(root, dropinRel)); !strings.Contains(string(b), "SystemMaxUse=256M") || !f.called("systemctl restart") {
		t.Errorf("undo of reset: %q %v", b, f.calls)
	}
}

func TestApplyFailsWhenRestartFails(t *testing.T) {
	m, f, _ := newManager(t, true)
	f.fail = map[string]error{"systemctl restart": errors.New("unit is masked")}
	p, _ := m.Plan(Request{MaxUseMiB: 100, Restart: true})
	_, run, err := m.Prepare(Request{MaxUseMiB: 100, Restart: true}, p.Confirm, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if err := run(context.Background(), func(string) {}); err == nil {
		t.Error("restart failure not reported")
	}
	// the state before is kept, so the user can still undo
	if _, ok := m.loadSnapshot(); !ok {
		t.Error("no snapshot after a failed restart")
	}
}

func TestOverrideDetectionAndParsing(t *testing.T) {
	root := t.TempDir()
	put(t, root, "etc/systemd/journald.conf", "[Journal]\nSystemMaxUse=1G\n")
	put(t, root, "usr/lib/systemd/journald.conf.d/10-vendor.conf", "[Journal]\nMaxRetentionSec=1month\n")
	put(t, root, dropinRel, dropin(300, 14))
	put(t, root, "etc/systemd/journald.conf.d/99-local.conf", "[Journal]\nSystemMaxUse=2G\n")
	c := ReadConf(root)
	if !c.Ours || c.OurMaxUseMiB != 300 || c.OurRetentionDays != 14 || c.MaxUseMiB != 2048 || c.RetentionDays != 14 || len(c.Overrides) != 1 || c.Overrides[0] != "99-local.conf" {
		t.Errorf("%+v", c)
	}
	for in, want := range map[string]float64{"30day": 30 * 86400, "1week 2days": 9 * 86400, "3600": 3600, "2h": 7200, "1month": 2629800, "": -1, "abc": -1, "5 parsecs": -1} {
		got, ok := ParseTimespan(in)
		if want < 0 && ok || want >= 0 && (!ok || got != want) {
			t.Errorf("%q: %v %v", in, got, ok)
		}
	}
	if n, ok := ParseSize("500M"); !ok || n != 500<<20 {
		t.Errorf("size %d", n)
	}
	if _, ok := ParseSize("x"); ok {
		t.Error("size x")
	}
}

func mkJournal(t *testing.T, root string) {
	t.Helper()
	dir := filepath.Join(root, "var/log/journal/abc")
	os.MkdirAll(dir, 0o755)
	now := time.Unix(1796331900, 0)
	mk := func(name string, mib int, age time.Duration) {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, make([]byte, mib<<10), 0o644); err != nil { // KiB: 1 "MiB" = 1 KiB in the test, scaled below
			t.Fatal(err)
		}
		os.Chtimes(p, now.Add(-age), now.Add(-age))
	}
	mk("system.journal", 10, 0)
	mk("system@1.journal", 40, 30*24*time.Hour)
	mk("system@2.journal", 40, 20*24*time.Hour)
	mk("system@3.journal", 40, 10*24*time.Hour)
	mk("user-1000.journal", 5, 0)
	mk("notes.txt", 1, 0)
}

func TestVacuumPlanAndJob(t *testing.T) {
	m, f, root := newManager(t, true)
	mkJournal(t, root)
	files := ListJournalFiles(root)
	if len(files) != 5 {
		t.Fatalf("%+v", files)
	}
	// the active files are named system.journal and user-1000.journal
	active := 0
	for _, x := range files {
		if x.Active {
			active++
		}
	}
	if active != 2 {
		t.Errorf("active: %d", active)
	}
	now := time.Unix(1796331900, 0)
	// time limit: only archived files older than the cut-off
	p := PlanVacuum([]JournalFile{
		{Path: "a", Size: 100 << 20, MTime: now.Add(-40 * 24 * time.Hour).Unix()},
		{Path: "b", Size: 50 << 20, MTime: now.Add(-5 * 24 * time.Hour).Unix()},
		{Path: "system.journal", Size: 70 << 20, MTime: now.Unix(), Active: true},
	}, VacuumRequest{Days: 30}, now)
	if !p.OK || p.Files != 1 || p.Freed != 100<<20 || p.After != 120<<20 || p.Current != 220<<20 || p.Confirm != "vacuum journal: older than 30 days" {
		t.Errorf("time: %+v", p)
	}
	// size limit: oldest first until it fits, never the active file
	p = PlanVacuum([]JournalFile{
		{Path: "a", Size: 100 << 20, MTime: 1}, {Path: "b", Size: 100 << 20, MTime: 2}, {Path: "c", Size: 100 << 20, MTime: 3},
		{Path: "system.journal", Size: 80 << 20, MTime: 9, Active: true},
	}, VacuumRequest{SizeMiB: 200}, now)
	if p.Files != 2 || p.Freed != 200<<20 || p.After != 180<<20 {
		t.Errorf("size: %+v", p)
	}
	p = PlanVacuum([]JournalFile{{Path: "system.journal", Size: 80 << 20, Active: true}}, VacuumRequest{SizeMiB: 50}, now)
	if p.OK || len(p.Blockers) != 1 || p.Blockers[0].Code != "nothing_to_free" || len(p.Warnings) == 0 {
		t.Errorf("only active: %+v", p)
	}
	for _, r := range []VacuumRequest{{}, {SizeMiB: 10}, {Days: 800}, {SizeMiB: -1}} {
		if q := PlanVacuum(files, r, now); q.OK || len(q.Blockers) == 0 {
			t.Errorf("%+v accepted", r)
		}
	}
	// the job: confirmation, then journalctl with fixed arguments
	if _, _, err := m.PrepareVacuum(VacuumRequest{Days: 15}, "nope"); model.KindOf(err) != model.KindInvalid {
		t.Errorf("confirmation: %v", err)
	}
	plan, _ := m.VacuumPlan(VacuumRequest{Days: 15, SizeMiB: 500})
	if !plan.OK {
		t.Fatalf("%+v", plan)
	}
	_, run, err := m.PrepareVacuum(VacuumRequest{Days: 15, SizeMiB: 500}, plan.Confirm)
	if err != nil {
		t.Fatal(err)
	}
	runJob(t, run)
	if !f.called("journalctl --vacuum-size=500M --vacuum-time=15d") {
		t.Errorf("calls: %v", f.calls)
	}
}

func TestHealth(t *testing.T) {
	m, f, root := newManager(t, true)
	mkJournal(t, root)
	put(t, root, "var/log/syslog", strings.Repeat("x", 50000))
	put(t, root, "var/log/nginx/access.log", strings.Repeat("x", 100000))
	for i := 0; i < 12; i++ {
		put(t, root, "var/log/apt/f"+string(rune('a'+i)), strings.Repeat("y", 10+i))
	}
	os.Symlink("/etc/shadow", filepath.Join(root, "var/log/link.log"))
	put(t, root, "etc/logrotate.conf", "weekly\n")
	put(t, root, "etc/logrotate.d/nginx", "x")
	put(t, root, "etc/logrotate.d/apt", "x")
	put(t, root, "var/lib/logrotate/status", "x")
	put(t, root, "etc/docker/daemon.json", `{"log-driver":"json-file","log-opts":{"max-size":"10m","max-file":"3"}}`)
	f.out["systemctl is-active logrotate.timer"] = "active\n"
	f.out["systemctl show logrotate.service"] = "Result=success\n"
	h := m.Health(context.Background())
	if h.Journal.Bytes != uint64(96*MiB) {
		t.Errorf("journal bytes: %d", h.Journal.Bytes)
	}
	if h.Journal.Files != 5 || h.Journal.Archived != 3 {
		t.Errorf("journal files: %+v", h.Journal)
	}
	if len(h.Files) != 10 || h.Files[0].Size < h.Files[1].Size {
		t.Fatalf("top files: %+v", h.Files)
	}
	if h.Files[0].Path != "/var/log/nginx/access.log" || h.Files[1].Path != "/var/log/syslog" {
		t.Errorf("order: %+v", h.Files[:2])
	}
	for _, x := range h.Files {
		if strings.Contains(x.Path, "link.log") {
			t.Error("symlink listed")
		}
		if !strings.HasPrefix(x.Path, "/var/log/") {
			t.Errorf("path: %q", x.Path)
		}
	}
	if !h.Logrotate.Installed || h.Logrotate.Configs != 2 || h.Logrotate.TimerActive != "active" || h.Logrotate.LastResult != "success" || h.Logrotate.LastRun == 0 {
		t.Errorf("logrotate: %+v", h.Logrotate)
	}
	if !h.Docker.Present || h.Docker.Driver != "json-file" || h.Docker.MaxSize != "10m" || h.Docker.MaxFile != "3" || h.Docker.Unbounded {
		t.Errorf("docker: %+v", h.Docker)
	}
	os.Remove(filepath.Join(root, "etc/docker/daemon.json"))
	if d := ReadDockerLog(root); d.Present || !d.Unbounded || d.Driver != "json-file" {
		t.Errorf("docker default: %+v", d)
	}
	// none of the programs the page runs changes anything
	for _, c := range f.calls {
		if !strings.HasPrefix(c, "journalctl --disk-usage") && !strings.HasPrefix(c, "systemctl is-active") && !strings.HasPrefix(c, "systemctl show") {
			t.Errorf("unexpected program: %s", c)
		}
	}
}

func TestParseDiskUsage(t *testing.T) {
	for in, want := range map[string]uint64{
		"Archived and active journals take up 96.0M in the file system.":    96 << 20,
		"Archived and active journals take up 1.5G in the file system.":     uint64(1.5 * (1 << 30)),
		"Archived and active journals take up 0B in the file system.":       0,
		"Archived and active journals take up 512.0K in the file system.\n": 512 << 10,
	} {
		if got, ok := ParseDiskUsage(in); !ok || got != want {
			t.Errorf("%q: %d %v", in, got, ok)
		}
	}
	if _, ok := ParseDiskUsage("nothing"); ok {
		t.Error("garbage parsed")
	}
}
