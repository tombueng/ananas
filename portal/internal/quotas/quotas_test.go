package quotas

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"nasportal/internal/model"
)

const qgroupOut = `Qgroupid    Referenced    Exclusive Max referenced Max exclusive
--------    ----------    --------- -------------- -------------
0/5              16384        16384           none          none
0/256      53687091200  53687091200    107374182400          none
0/257       1073741824   1073741824           none          none
0/258     100000000000    1000000    100000000000          none
1/100       5000000000   5000000000           none          none
`

// fake records every call and answers like btrfs-progs.
type fake struct {
	calls   []string
	enabled bool
	rescan  bool
	ids     map[string]string // path -> root id
	failOn  string
}

func (f *fake) run(_ context.Context, _ string, name string, args ...string) (string, error) {
	line := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, line)
	if f.failOn != "" && strings.Contains(line, f.failOn) {
		return "ERROR: boom", errors.New("btrfs: ERROR: boom")
	}
	switch {
	case strings.HasPrefix(line, "btrfs quota status"):
		if !f.enabled {
			return "ERROR: quotas not enabled", errors.New("btrfs: quotas not enabled")
		}
		return "Quota status:\t\tenabled\nMode:\t\t\tfull accounting\n", nil
	case strings.HasPrefix(line, "btrfs quota rescan -s"):
		if f.rescan {
			return "rescan operation running (current key 123)", nil
		}
		return "no rescan operation in progress", nil
	case strings.HasPrefix(line, "btrfs qgroup show"):
		return qgroupOut, nil
	case strings.HasPrefix(line, "btrfs inspect-internal rootid"):
		return f.ids[args[len(args)-1]] + "\n", nil
	}
	return "", nil
}

func (f *fake) mutations() []string {
	var out []string
	for _, c := range f.calls {
		if strings.HasPrefix(c, "btrfs quota enable") || strings.HasPrefix(c, "btrfs qgroup limit") {
			out = append(out, c)
		}
	}
	return out
}

func setup(t *testing.T) (*Manager, *fake, string) {
	dir := t.TempDir()
	homes := filepath.Join(dir, "homes")
	for _, d := range []string{"photo", "docs", "homes/anna", "homes/bert", "ext"} {
		os.MkdirAll(filepath.Join(dir, d), 0o755)
	}
	p := func(s string) string { return filepath.Join(dir, s) }
	f := &fake{enabled: true, ids: map[string]string{p("photo"): "256", p("homes/anna"): "257", p("docs"): "300"}}
	sub := map[string]bool{p("photo"): true, p("homes/anna"): true, p("docs"): true}
	m := &Manager{Run: f.run, HomeBase: homes, StatePath: filepath.Join(dir, "state", "quotas.json"), DefaultWarn: 90,
		Shares: func() ([]model.Share, error) {
			return []model.Share{
				{Name: "photo", Path: p("photo")}, {Name: "docs", Path: p("docs")}, {Name: "ext", Path: p("ext")},
				{Name: "foreign", Path: "/mnt/other"},
				{Name: "home", Path: "/srv/samba-home/%U", PerUser: true}, {Name: "homes", Path: "/x", Special: "homes"},
			}, nil
		},
		FS: func(path string) (*model.Filesystem, error) {
			if strings.HasPrefix(path, "/mnt/other") {
				return &model.Filesystem{Mount: "/mnt/other", FSType: "ext4"}, nil
			}
			return &model.Filesystem{Mount: "/volume1", FSType: "btrfs"}, nil
		},
		IsSubvolume: func(path string) bool { return sub[path] },
	}
	return m, f, dir
}

func TestParsers(t *testing.T) {
	for in, want := range map[string]uint64{"500": 500 << 30, "500 GB": 500 << 30, "1.5 TB": 3 << 39, "2tib": 2 << 40, "1,5T": 3 << 39, " 10g ": 10 << 30} {
		if got, err := ParseSize(in); err != nil || got != want {
			t.Errorf("ParseSize(%q) = %d %v, want %d", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "abc", "-5 GB", "0", "0.5 GB", "2000000 TB", "5 MB", "1e3", "5 GB; rm"} {
		if _, err := ParseSize(bad); err == nil {
			t.Errorf("ParseSize(%q) accepted", bad)
		}
	}
	g := ParseQgroups(qgroupOut)
	if len(g) != 4 || g[256].MaxRfer != 100<<30 || g[256].Rfer != 50<<30 || g[257].MaxRfer != 0 || g[5].Rfer != 16384 {
		t.Fatalf("%+v", g)
	}
	if !ParseQuotaStatus("Quota status:\t\tenabled\n") || ParseQuotaStatus("Quota status:\t\tdisabled\n") || ParseQuotaStatus("") {
		t.Error("quota status")
	}
	if !ParseRescan("rescan operation running (current key 1)") || ParseRescan("no rescan operation in progress") {
		t.Error("rescan")
	}
}

func TestOverview(t *testing.T) {
	m, f, _ := setup(t)
	f.rescan = true
	o := m.Overview(context.Background())
	if !o.Available || o.HomesTotal != 2 || o.HomesSubvol != 1 || len(o.Mounts) != 1 || !o.Mounts[0].Enabled || !o.Mounts[0].Rescan {
		t.Fatalf("%+v", o)
	}
	by := map[string]model.QuotaTarget{}
	for _, tg := range o.Targets {
		by[tg.ID] = tg
	}
	if len(by) != 5 {
		t.Fatalf("targets: %+v", o.Targets)
	}
	if p := by["share:photo"]; p.State != "ok" || p.Used != 50<<30 || p.Limit != 100<<30 || p.Percent != 50 || p.WarnPercent != 90 {
		t.Errorf("photo %+v", p)
	}
	if h := by["home:anna"]; h.State != "nolimit" || h.Used != 1<<30 {
		t.Errorf("anna %+v", h)
	}
	if d := by["share:docs"]; d.State != "unavailable" || d.Reason != "no_data" {
		t.Errorf("docs (id without qgroup) %+v", d)
	}
	if e := by["share:ext"]; e.State != "unavailable" || e.Reason != "not_subvolume" || e.Subvolume {
		t.Errorf("ext %+v", e)
	}
	if x := by["share:foreign"]; x.Reason != "not_btrfs" {
		t.Errorf("foreign %+v", x)
	}
	if _, ok := by["home:bert"]; ok {
		t.Error("plain home folder listed")
	}
	if len(f.mutations()) != 0 {
		t.Fatalf("overview changed something: %v", f.mutations())
	}
}

func TestOverviewDisabled(t *testing.T) {
	m, f, _ := setup(t)
	f.enabled = false
	o := m.Overview(context.Background())
	if len(o.Mounts) != 1 || o.Mounts[0].Enabled || o.Mounts[0].Error != "" {
		t.Fatalf("%+v", o.Mounts)
	}
	for _, tg := range o.Targets {
		if tg.Subvolume && tg.Reason != "quota_disabled" {
			t.Errorf("%s: %s", tg.ID, tg.Reason)
		}
	}
	for _, c := range f.calls {
		if strings.Contains(c, "qgroup show") {
			t.Errorf("qgroup show although quotas are off: %s", c)
		}
	}
}

func TestStates(t *testing.T) {
	for _, c := range []struct {
		used, limit uint64
		warn        int
		want        string
	}{{50, 100, 90, "ok"}, {90, 100, 90, "warn"}, {89, 100, 90, "ok"}, {100, 100, 90, "full"}, {150, 100, 90, "full"}, {5, 0, 90, "nolimit"}, {80, 100, 75, "warn"}} {
		if s, _ := classify(c.used, c.limit, c.warn); s != c.want {
			t.Errorf("%+v = %s", c, s)
		}
	}
}

func TestSetAndRemoveLimit(t *testing.T) {
	m, f, dir := setup(t)
	ctx := context.Background()
	if err := m.SetLimit(ctx, "share:photo", "200 GB", 80); err != nil {
		t.Fatal(err)
	}
	want := "btrfs qgroup limit 214748364800 " + filepath.Join(dir, "photo")
	if got := f.mutations(); len(got) != 1 || got[0] != want {
		t.Fatalf("calls: %v", got)
	}
	if o := m.Overview(ctx); o.Targets[0].WarnPercent != 80 && o.Targets[1].WarnPercent != 80 {
		// photo is one of the first two targets (sorted by name: docs, ext, foreign, photo ...)
		var w int
		for _, tg := range o.Targets {
			if tg.ID == "share:photo" {
				w = tg.WarnPercent
			}
		}
		if w != 80 {
			t.Errorf("warn not stored: %d", w)
		}
	}
	f.calls = nil
	if err := m.RemoveLimit(ctx, "share:photo"); err != nil {
		t.Fatal(err)
	}
	if got := f.mutations(); len(got) != 1 || got[0] != "btrfs qgroup limit none "+filepath.Join(dir, "photo") {
		t.Fatalf("calls: %v", got)
	}
	b, _ := os.ReadFile(m.StatePath)
	var st state
	json.Unmarshal(b, &st)
	if _, ok := st.Warn["share:photo"]; ok {
		t.Errorf("warn kept after removal: %s", b)
	}
	// home subvolume
	if err := m.SetLimit(ctx, "home:anna", "50", 0); err != nil {
		t.Fatal(err)
	}
}

func TestSetLimitRefusals(t *testing.T) {
	m, f, dir := setup(t)
	ctx := context.Background()
	cases := []struct {
		id, size string
		warn     int
	}{
		{"share:ext", "10 GB", 0},     // not a subvolume: no auto conversion
		{"share:foreign", "10 GB", 0}, // not btrfs
		{"home:bert", "10 GB", 0},     // plain home folder
		{"home:../etc", "10 GB", 0},   // bad id
		{"share:nope", "10 GB", 0},    // unknown
		{"/etc", "10 GB", 0},          // a path is no id
		{"share:photo;x", "10 GB", 0}, // injection
		{"share:photo", "0.1 GB", 0},  // too small
		{"share:photo", "10 MB", 0},   // unit
		{"share:photo", "10 GB", 100}, // threshold range
		{"share:photo", "10 GB", -1},
	}
	for _, c := range cases {
		if err := m.SetLimit(ctx, c.id, c.size, c.warn); err == nil {
			t.Errorf("%+v accepted", c)
		}
	}
	if len(f.mutations()) != 0 {
		t.Fatalf("mutations despite refusals: %v", f.mutations())
	}
	// share is not a subvolume: clear message
	if err := m.SetLimit(ctx, "share:ext", "10 GB", 0); err == nil || !strings.Contains(err.Error(), "not a subvolume") {
		t.Errorf("message: %v", err)
	}
	// quotas off: refuse
	f.enabled = false
	if err := m.SetLimit(ctx, "share:photo", "10 GB", 0); model.KindOf(err) != model.KindConflict {
		t.Errorf("quotas off: %v", err)
	}
	// symlinked home folder pointing outside the home base
	os.RemoveAll(filepath.Join(dir, "homes", "anna"))
	os.Symlink("/", filepath.Join(dir, "homes", "anna"))
	f.enabled = true
	m.IsSubvolume = func(string) bool { return true }
	if err := m.SetLimit(ctx, "home:anna", "10 GB", 0); err == nil {
		t.Error("home escaping the base accepted")
	}
	if len(f.mutations()) != 0 {
		t.Fatalf("mutations: %v", f.mutations())
	}
}

func TestEnable(t *testing.T) {
	m, f, _ := setup(t)
	f.enabled = false
	ctx := context.Background()
	if err := m.Enable(ctx, "/volume1", false); err == nil {
		t.Error("enabled without confirmation")
	}
	for _, bad := range []string{"/", "/etc", "/volume1; x", "", "/mnt/other"} {
		if err := m.Enable(ctx, bad, true); err == nil {
			t.Errorf("mount %q accepted", bad)
		}
	}
	if len(f.mutations()) != 0 {
		t.Fatalf("mutations: %v", f.mutations())
	}
	if err := m.Enable(ctx, "/volume1", true); err != nil {
		t.Fatal(err)
	}
	if got := f.mutations(); len(got) != 1 || got[0] != "btrfs quota enable -- /volume1" {
		t.Fatalf("%v", got)
	}
	f.enabled = true
	if err := m.Enable(ctx, "/volume1", true); model.KindOf(err) != model.KindConflict {
		t.Errorf("twice: %v", err)
	}
	// a failing btrfs call is reported
	f.enabled, f.failOn = false, "quota enable"
	if err := m.Enable(ctx, "/volume1", true); err == nil {
		t.Error("error swallowed")
	}
}

func TestPulseFile(t *testing.T) {
	m, f, _ := setup(t)
	_ = f
	o := m.Overview(context.Background())
	path := filepath.Join(t.TempDir(), "run", "quotas.json")
	if err := WriteStatus(path, o); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	var p model.QuotaPulse
	if err := json.Unmarshal(b, &p); err != nil {
		t.Fatal(err)
	}
	// 0/256 has a 100 GiB limit and 50 GiB used; no other target has a limit
	if p.Version != 1 || !p.Enabled || len(p.Targets) != 1 || p.Targets[0].ID != "share:photo" || p.Targets[0].Percent != 50 || p.Warnings != 0 {
		t.Fatalf("%s", b)
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o644 {
		t.Errorf("mode %v", st.Mode())
	}
	if WriteStatus("", o) != nil {
		t.Error("empty path")
	}
}
