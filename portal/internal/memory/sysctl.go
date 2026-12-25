package memory

import (
	"math"
	"sort"
	"strconv"
	"strings"
)

// def is one allowed kernel value.
type def struct {
	key           string
	min, max, def int64
	step          int64
	unit          string
	enum          bool
	warnAbove     int64 // values above warn (0 = none)
	warnEnum      int64 // an enum value that warns (-1 = none)
}

// defs returns the allow-list; min_free_kbytes depends on the RAM size.
func defs(totalBytes uint64) []def {
	kib := int64(totalBytes / 1024)
	if kib == 0 {
		kib = 512 * 1024
	}
	// the kernel's own default: sqrt(RAM in KiB * 16), between 128 KiB and 256 MiB
	mfk := int64(math.Sqrt(float64(kib) * 16))
	if mfk < 128 {
		mfk = 128
	}
	if mfk > 262144 {
		mfk = 262144
	}
	mfkMax := kib / 20 // 5 % of the RAM
	if mfkMax < mfk {
		mfkMax = mfk
	}
	mfkMin := int64(128)
	return []def{
		{key: "vm.swappiness", min: 0, max: 200, def: 60, step: 1, warnEnum: -1},
		{key: "vm.vfs_cache_pressure", min: 1, max: 1000, def: 100, step: 1, warnEnum: -1},
		{key: "vm.dirty_ratio", min: 1, max: 60, def: 20, step: 1, unit: "%", warnAbove: 40, warnEnum: -1},
		{key: "vm.dirty_background_ratio", min: 1, max: 60, def: 10, step: 1, unit: "%", warnEnum: -1},
		{key: "vm.page-cluster", min: 0, max: 6, def: 3, step: 1, warnEnum: -1},
		{key: "vm.min_free_kbytes", min: mfkMin, max: mfkMax, def: mfk, step: 128, unit: "KiB", warnAbove: kib / 40, warnEnum: -1},
		{key: "vm.overcommit_memory", min: 0, max: 2, def: 0, step: 1, enum: true, warnEnum: 2},
	}
}

func findDef(ds []def, key string) (def, bool) {
	for _, d := range ds {
		if d.key == key {
			return d, true
		}
	}
	return def{}, false
}

// sysctlPath is the path below /proc/sys of an allow-listed key.
func sysctlPath(key string) string {
	return "proc/sys/vm/" + strings.TrimPrefix(key, "vm.")
}

// parseConf reads "key = value" lines of a sysctl.d file (comments ignored).
func parseConf(content string) map[string]int64 {
	out := map[string]int64{}
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		if err == nil {
			out[strings.TrimSpace(k)] = n
		}
	}
	return out
}

// persisted merges the two files; the later one (91) wins like sysctl --system does.
func (s *Service) persisted() map[string]int64 {
	out := map[string]int64{}
	for _, f := range []string{swapSysctl, memSysctl} {
		if c, ok := s.read(f); ok {
			for k, v := range parseConf(c) {
				out[k] = v
			}
		}
	}
	return out
}

func (s *Service) sysctls(ram RAM) []Sysctl {
	pers := s.persisted()
	orig := s.loadOriginals()
	var out []Sysctl
	for _, d := range defs(ram.Total) {
		v, ok := s.readInt(sysctlPath(d.key))
		if !ok {
			continue
		}
		x := Sysctl{Key: d.key, Value: v, Default: d.def, Min: d.min, Max: d.max, Step: d.step, Unit: d.unit, Enum: d.enum}
		if o, ok := orig[d.key]; ok {
			if n, err := strconv.ParseInt(o, 10, 64); err == nil {
				x.Default = n
			}
		}
		if p, ok := pers[d.key]; ok {
			pp := p
			x.Persisted = &pp
		}
		x.Changed = v != x.Default
		x.Warn = (d.warnAbove > 0 && v > d.warnAbove) || (d.enum && d.warnEnum >= 0 && v == d.warnEnum)
		out = append(out, x)
	}
	return out
}

// setConfLines returns content with key = value set (added when missing) for every key of vals;
// a nil value map entry is not used – use dropConfLines to remove. Comments are kept.
func setConfLines(content string, vals map[string]int64) string {
	done := map[string]bool{}
	var out []string
	for _, line := range strings.Split(strings.TrimRight(content, "\n"), "\n") {
		t := strings.TrimSpace(line)
		if t != "" && t[0] != '#' && t[0] != ';' {
			if k, _, ok := strings.Cut(t, "="); ok {
				k = strings.TrimSpace(k)
				if v, has := vals[k]; has {
					if !done[k] {
						out = append(out, k+" = "+strconv.FormatInt(v, 10))
						done[k] = true
					}
					continue
				}
			}
		}
		out = append(out, line)
	}
	keys := make([]string, 0, len(vals))
	for k := range vals {
		if !done[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		out = append(out, k+" = "+strconv.FormatInt(vals[k], 10))
	}
	res := strings.Join(out, "\n")
	if strings.TrimSpace(res) == "" {
		return ""
	}
	return strings.TrimLeft(res, "\n") + "\n"
}

// dropConfLines removes the lines of the given keys.
func dropConfLines(content string, keys ...string) string {
	drop := map[string]bool{}
	for _, k := range keys {
		drop[k] = true
	}
	var out []string
	for _, line := range strings.Split(strings.TrimRight(content, "\n"), "\n") {
		t := strings.TrimSpace(line)
		if t != "" && t[0] != '#' && t[0] != ';' {
			if k, _, ok := strings.Cut(t, "="); ok && drop[strings.TrimSpace(k)] {
				continue
			}
		}
		out = append(out, line)
	}
	res := strings.Join(out, "\n")
	if strings.TrimSpace(res) == "" {
		return ""
	}
	return res + "\n"
}

// onlyComments: nothing but blank lines and comments is left.
func onlyComments(content string) bool {
	for _, line := range strings.Split(content, "\n") {
		t := strings.TrimSpace(line)
		if t != "" && t[0] != '#' && t[0] != ';' {
			return false
		}
	}
	return true
}

const memSysctlHeader = "# Written by the nasportal page Settings > Memory. Remove a line (or use \"reset\" there) to return to the default.\n"
