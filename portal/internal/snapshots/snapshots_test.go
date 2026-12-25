package snapshots

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"nasportal/internal/model"
)

func TestParseName(t *testing.T) {
	loc := time.FixedZone("CET", 3600)
	cases := map[string]struct {
		group string
		t     time.Time
	}{
		"share.20261128T0400":           {"share", time.Date(2026, 11, 28, 4, 0, 0, 0, loc)},
		"share.20261128T0400_1":         {"share", time.Date(2026, 11, 28, 4, 0, 0, 0, loc)},
		"homeassistant-backup.20261127": {"homeassistant-backup", time.Date(2026, 11, 27, 0, 0, 0, 0, loc)},
		"my.photos.20261128T153012":     {"my.photos", time.Date(2026, 11, 28, 15, 30, 12, 0, loc)},
		"video.20261128T040000+0000":    {"video", time.Date(2026, 11, 28, 4, 0, 0, 0, time.UTC)},
	}
	for name, want := range cases {
		g, tm, ok := ParseName(name, loc)
		if !ok || g != want.group || !tm.Equal(want.t) {
			t.Errorf("%s: got %q %v %v", name, g, tm, ok)
		}
	}
	for _, bad := range []string{"share", "share.2026", "share.20261340T0400", ".20261128", "share.20261128T04"} {
		if _, _, ok := ParseName(bad, loc); ok {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestGroup(t *testing.T) {
	now := time.Date(2026, 11, 28, 10, 30, 0, 0, time.UTC)
	names := []string{"share.20261128T1000", "share.20261127T0400", "share.20261128T0900", "video.20261128T0500", "lost+found", "notes"}
	groups, unknown := Group(names, now, 3*time.Hour, time.UTC)
	if len(groups) != 2 || len(unknown) != 2 {
		t.Fatalf("groups %+v unknown %v", groups, unknown)
	}
	s, v := groups[0], groups[1]
	if s.Name != "share" || s.Count != 3 || s.Stale || s.Snapshots[0].Name != "share.20261128T1000" || s.Oldest != time.Date(2026, 11, 27, 4, 0, 0, 0, time.UTC).Unix() {
		t.Errorf("share: %+v", s)
	}
	if v.Name != "video" || !v.Stale {
		t.Errorf("video should be stale: %+v", v)
	}
}

func TestList(t *testing.T) {
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, "share.20261128T0400"), 0o755)
	os.WriteFile(filepath.Join(dir, "README"), nil, 0o644)
	names, err := List(dir)
	if err != nil || len(names) != 1 || names[0] != "share.20261128T0400" {
		t.Fatalf("%v %v", names, err)
	}
	if _, err := List(filepath.Join(dir, "missing")); model.KindOf(err) != model.KindNotFound {
		t.Fatalf("missing dir: %v", err)
	}
}

func TestClearUnchanged(t *testing.T) {
	g := []model.SnapshotGroup{{Name: "share", Stale: true}, {Name: "homes", Stale: true}, {Name: "photo", Stale: false}}
	checks := []model.MelderCheck{
		{Key: "snapshots.share", Level: "ok"},
		{Key: "snapshots.homes", Level: "warn"},
		{Key: "filesystem./", Level: "ok"},
	}
	ClearUnchanged(g, checks)
	if g[0].Stale {
		t.Error("share: nasmelder reports ok (unchanged), must not be stale")
	}
	if !g[1].Stale {
		t.Error("homes: nasmelder warnt, muss veraltet bleiben")
	}
	if g[2].Stale {
		t.Error("photo: war nicht veraltet")
	}
}
