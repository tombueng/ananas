package check

import (
	"path"
	"strconv"
	"strings"
)

// Mount is one line of /proc/self/mountinfo.
type Mount struct {
	Dev    string // major:minor of the filesystem (st_dev of the superblock): one value per filesystem, also for Btrfs subvolumes and bind mounts
	Root   string // path inside the filesystem (Btrfs subvolume or bind source)
	Point  string // mount point
	FSType string
	Source string // e.g. /dev/mapper/volume1
	Super  string // superblock options (subvolid=…)
}

// mountinfoPath is read instead of /proc/mounts because it carries the
// filesystem identity (major:minor) and the mounted root.
const mountinfoPath = "/proc/self/mountinfo"

// unescapeMount decodes the octal escapes of mountinfo (\040 = space).
func unescapeMount(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+4 <= len(s) {
			if v, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// ParseMountInfo parses /proc/self/mountinfo:
//
//	36 35 98:0 /mnt1 /mnt2 rw,noatime master:1 - ext3 /dev/root rw,errors=continue
func ParseMountInfo(data []byte) []Mount {
	var out []Mount
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(line)
		sep := -1
		for i := 6; i < len(f); i++ {
			if f[i] == "-" {
				sep = i
				break
			}
		}
		if len(f) < 7 || sep < 0 || sep+2 >= len(f) {
			continue
		}
		m := Mount{Dev: f[2], Root: unescapeMount(f[3]), Point: unescapeMount(f[4]), FSType: f[sep+1], Source: unescapeMount(f[sep+2])}
		if sep+3 < len(f) {
			m.Super = f[sep+3]
		}
		out = append(out, m)
	}
	return out
}

func readMounts(env *Env) ([]Mount, error) {
	data, err := env.Sys.ReadFile(mountinfoPath)
	if err != nil {
		return nil, err
	}
	return ParseMountInfo(data), nil
}

// mountAt returns the mount whose mount point is exactly p (the last one if
// mounts are stacked), or nil.
func mountAt(mounts []Mount, p string) *Mount {
	var m *Mount
	for i := range mounts {
		if mounts[i].Point == p {
			m = &mounts[i]
		}
	}
	return m
}

// containingMount returns the mount that contains path p (longest mount
// point prefix), or nil.
func containingMount(mounts []Mount, p string) *Mount {
	p = path.Clean(p)
	var best *Mount
	for i := range mounts {
		mp := mounts[i].Point
		if p == mp || mp == "/" || strings.HasPrefix(p, mp+"/") {
			if best == nil || len(mp) >= len(best.Point) {
				best = &mounts[i]
			}
		}
	}
	return best
}

// shownPath is the path shown to the user: always the configured name
// (/volume1), never the resolved target (/srv/dev-disk-by-uuid-…), which
// says nothing to a person. With --debug the target is logged.
func shownPath(env *Env, name, real string) string {
	if real != "" && real != name {
		env.Debugf("%s zeigt auf %s", name, real)
	}
	return name
}
