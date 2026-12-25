package files

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

// Orte: besides the Samba shares, administrators see the mounted data
// volumes and the system volume as places of their own ("Orte"). The kernel
// still decides what the user may read or change, as everywhere else in the
// explorer; shares keep their Samba rules (veto files, recycle bin), places
// have none.

// IstAdmin: the account is a member of one of the admin groups.
func IsAdmin(group []byte, k Account, adminGroups []string) bool {
	for _, l := range strings.Split(string(group), "\n") {
		f := strings.Split(l, ":")
		if len(f) < 4 {
			continue
		}
		is := false
		for _, g := range adminGroups {
			if f[0] == g {
				is = true
			}
		}
		if !is {
			continue
		}
		for _, m := range strings.Split(f[3], ",") {
			if strings.TrimSpace(m) == k.Name {
				return true
			}
		}
		for _, g := range k.Groups {
			if fmt.Sprint(g) == f[2] {
				return true
			}
		}
	}
	return false
}

// dateisysteme: real, local file systems worth browsing.
var filesystems = map[string]bool{"ext2": true, "ext3": true, "ext4": true, "btrfs": true, "xfs": true,
	"f2fs": true, "ntfs": true, "ntfs3": true, "fuseblk": true, "exfat": true, "vfat": true, "zfs": true}

// nichtAnzeigen: mount points that are plumbing, not places.
var notShow = []string{"/boot", "/srv/sftp", "/var/lib/docker", "/var/lib/containers", "/snap", "/run", "/sys", "/proc", "/dev", "/tmp"}

// OrteAus builds the places from /proc/self/mountinfo. volumes maps the
// names of /volume* links to their targets, so the data volume is called
// "volume1" as everywhere else. Bind mounts of folders and hidden mount
// points (for example /.snapshots) are left out.
func PlacesOff(mountinfo []byte, volumes map[string]string, alreadyAssigned func(string) bool) map[string]RootInfo {
	type localOnly struct{ point, fs, source string }
	var places []localOnly
	for _, l := range strings.Split(string(mountinfo), "\n") {
		// id parent major:minor root mountpoint options [optional…] - fstype source superopts
		parts := strings.SplitN(l, " - ", 2)
		if len(parts) != 2 {
			continue
		}
		front, back := strings.Fields(parts[0]), strings.Fields(parts[1])
		if len(front) < 5 || len(back) < 2 {
			continue
		}
		root, point, fs, source := front[3], unescapeMount(front[4]), back[0], back[1]
		if !filesystems[fs] || !filepath.IsAbs(point) {
			continue
		}
		// whole file system or a Btrfs subvolume mount (/@root), not a bind mount of a folder
		if root != "/" && !(fs == "btrfs" && strings.Count(strings.Trim(root, "/"), "/") == 0 && strings.HasPrefix(strings.Trim(root, "/"), "@")) {
			continue
		}
		hidden := false
		for _, c := range strings.Split(strings.Trim(point, "/"), "/") {
			if strings.HasPrefix(c, ".") {
				hidden = true
			}
		}
		skip := hidden
		for _, p := range notShow {
			if point == p || strings.HasPrefix(point, p+"/") {
				skip = true
			}
		}
		if !skip {
			places = append(places, localOnly{point, fs, source})
		}
	}
	sort.Slice(places, func(i, j int) bool { return places[i].point < places[j].point })
	out := map[string]RootInfo{}
	for _, o := range places {
		name := "System"
		if o.point != "/" {
			name = filepath.Base(o.point)
			for v, target := range volumes {
				if target == o.point {
					name = v
				}
			}
		}
		if CheckShare(name) != nil {
			continue
		}
		basis := name
		for i := 2; alreadyAssigned(name) || out[name].Path != ""; i++ {
			name = fmt.Sprintf("%s (%d)", basis, i)
		}
		out[name] = RootInfo{Path: o.point, LocalOnly: true, Comment: fmt.Sprintf("%s (%s, %s)", o.point, o.fs, filepath.Base(o.source))}
	}
	return out
}

func unescapeMount(s string) string {
	r := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	return r.Replace(s)
}
