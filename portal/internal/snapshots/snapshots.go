// Package snapshots reads btrbk snapshot directories. btrbk names snapshots
// <name>.<timestamp>[_N], e.g. share.20261128T0400 (timestamp_format long),
// share.20261128 (short) or share.20261128T040000+0100 (long-iso).
package snapshots

import (
	"errors"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"nasportal/internal/model"
)

var nameRe = regexp.MustCompile(`^(.+)\.(\d{8})(?:T(\d{4})(\d{2})?)?([+-]\d{4})?(?:_\d+)?$`)

// ParseName splits a snapshot directory name into group and time.
// btrbk writes local time unless the long-iso format carries an offset.
func ParseName(name string, loc *time.Location) (string, time.Time, bool) {
	m := nameRe.FindStringSubmatch(name)
	if m == nil {
		return "", time.Time{}, false
	}
	ts, layout := m[2], "20060102"
	if m[3] != "" {
		ts += m[3]
		layout += "1504"
		if m[4] != "" {
			ts += m[4]
			layout += "05"
		}
	}
	var t time.Time
	var err error
	if m[5] != "" {
		t, err = time.Parse(layout+"-0700", ts+m[5])
	} else {
		t, err = time.ParseInLocation(layout, ts, loc)
	}
	if err != nil {
		return "", time.Time{}, false
	}
	return m[1], t, true
}

// Group sorts names into groups (newest first). A group is stale when its
// newest snapshot is older than maxAge.
func Group(names []string, now time.Time, maxAge time.Duration, loc *time.Location) ([]model.SnapshotGroup, []string) {
	byName := map[string]*model.SnapshotGroup{}
	var unknown []string
	for _, n := range names {
		g, t, ok := ParseName(n, loc)
		if !ok {
			unknown = append(unknown, n)
			continue
		}
		grp := byName[g]
		if grp == nil {
			grp = &model.SnapshotGroup{Name: g}
			byName[g] = grp
		}
		grp.Snapshots = append(grp.Snapshots, model.Snapshot{Name: n, Time: t.Unix()})
	}
	out := make([]model.SnapshotGroup, 0, len(byName))
	for _, g := range byName {
		sort.Slice(g.Snapshots, func(i, j int) bool { return g.Snapshots[i].Time > g.Snapshots[j].Time })
		g.Count = len(g.Snapshots)
		g.Newest = g.Snapshots[0].Time
		g.Oldest = g.Snapshots[g.Count-1].Time
		g.Stale = maxAge > 0 && now.Sub(time.Unix(g.Newest, 0)) > maxAge
		out = append(out, *g)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	sort.Strings(unknown)
	return out, unknown
}

// List returns the names of all subdirectories (btrfs subvolumes appear as
// directories). Needs read permission on dir.
func List(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, model.Errorf(model.KindNotFound, "snapshot directory %s does not exist", dir)
		}
		if errors.Is(err, os.ErrPermission) {
			return nil, model.Errorf(model.KindDenied, "no permission to read %s", dir)
		}
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	return names, nil
}

// ClearUnchanged clears Stale for groups that nasmelder reports as fine
// (check "snapshots.<share>" level "ok"): btrbk takes no snapshot while a share
// is unchanged, so an old newest snapshot alone is no problem.
func ClearUnchanged(groups []model.SnapshotGroup, checks []model.MelderCheck) {
	ok := map[string]bool{}
	for _, c := range checks {
		if strings.HasPrefix(c.Key, "snapshots.") && c.Level == "ok" {
			ok[strings.TrimPrefix(c.Key, "snapshots.")] = true
		}
	}
	for i := range groups {
		if groups[i].Stale && ok[groups[i].Name] {
			groups[i].Stale = false
		}
	}
}
