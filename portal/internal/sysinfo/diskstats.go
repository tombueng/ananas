package sysinfo

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// wholeDisk matches whole disks (no partitions, no device-mapper, no loop).
var wholeDisk = regexp.MustCompile(`^(sd[a-z]+|nvme[0-9]+n[0-9]+|vd[a-z]+|mmcblk[0-9]+)$`)

// DiskCounters are cumulative bytes read/written per whole disk.
type DiskCounters map[string][2]uint64

// ParseDiskstats reads /proc/diskstats. Sector counts are always in units
// of 512 bytes, independent of the device's sector size.
func ParseDiskstats(data []byte) DiskCounters {
	out := DiskCounters{}
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(line)
		if len(f) < 10 || !wholeDisk.MatchString(f[2]) {
			continue
		}
		rd, err1 := strconv.ParseUint(f[5], 10, 64)
		wr, err2 := strconv.ParseUint(f[9], 10, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		out[f[2]] = [2]uint64{rd * 512, wr * 512}
	}
	return out
}

// DiskRates returns read/write bytes per second per disk since the last
// call. The first call only primes the counters and returns nil.
func (r *Reader) DiskRates() map[string][2]float64 {
	now := time.Now()
	c := ParseDiskstats(r.read("proc/diskstats"))
	r.mu.Lock()
	defer r.mu.Unlock()
	var out map[string][2]float64
	if !r.lastDiskAt.IsZero() {
		dt := now.Sub(r.lastDiskAt).Seconds()
		out = map[string][2]float64{}
		for name, v := range c {
			p, ok := r.lastDisk[name]
			if !ok || dt <= 0 || v[0] < p[0] || v[1] < p[1] {
				continue
			}
			out[name] = [2]float64{float64(v[0]-p[0]) / dt, float64(v[1]-p[1]) / dt}
		}
	}
	r.lastDisk, r.lastDiskAt = c, now
	return out
}
