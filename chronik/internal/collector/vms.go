package collector

import (
	"os"
	"strconv"
	"strings"
	"time"

	"ananas-chronik/internal/store"
)

// VMs measures the memory of libvirt VMs from the balloon statistics
// (`virsh dommemstat`). The unprivileged service cannot ask libvirt itself
// (ProtectProc, no socket); the root helper writes the raw output per VM into
// a file and this collector only reads it:
//
//	@<vm name>
//	actual 4194304      (KiB, what the host gave the VM = the balloon size)
//	available 4046000   (KiB, memory the guest sees)
//	unused 120000       (KiB, the guest's MemFree)
//	usable 2345000      (KiB, the guest's MemAvailable: free + reclaimable cache)
//	rss 3500000         (KiB, resident memory of the qemu process on the host)
//
// Series (bytes), per running VM:
//
//	vm.<name>.mem_assigned  the memory given to the VM ("actual")
//	vm.<name>.mem_rss       resident memory of the qemu process on the host
//	vm.<name>.mem_used      what the guest really uses: available - usable. Only when the
//	                        guest reports both (virtio balloon with stats period, see README);
//	                        without them there is no such series and nothing is invented.
type VMs struct {
	// File is the output of the root helper (vm-memstat.txt).
	File string
	// MaxCount bounds the number of VMs (0 = 16).
	MaxCount int
}

// VMStat is the parsed `virsh dommemstat` output of one VM, in KiB.
type VMStat struct {
	Name                                       string
	Actual, RSS, Available, Unused, Usable     uint64
	HaveActual, HaveRSS, HaveAvail, HaveUsable bool
	// LastUpdate is the Unix time of the last balloon statistics update of the
	// guest ("last_update"); 0 when virsh does not report it.
	LastUpdate uint64
}

// ParseVMStats reads the helper file. Unknown lines and VMs without a valid
// name are skipped; a VM block without any known value is dropped.
func ParseVMStats(text string) []VMStat {
	var out []VMStat
	var cur *VMStat
	flush := func() {
		if cur != nil && (cur.HaveActual || cur.HaveRSS) {
			out = append(out, *cur)
		}
		cur = nil
	}
	for _, z := range strings.Split(text, "\n") {
		z = strings.TrimSpace(z)
		if n, ok := strings.CutPrefix(z, "@"); ok {
			flush()
			n = foreignRe.ReplaceAllString(n, "_")
			if n != "" && len(n) <= 100 {
				cur = &VMStat{Name: n}
			}
			continue
		}
		if cur == nil {
			continue
		}
		f := strings.Fields(z)
		if len(f) != 2 {
			continue
		}
		v, err := strconv.ParseUint(f[1], 10, 64)
		if err != nil {
			continue
		}
		switch f[0] {
		case "actual":
			cur.Actual, cur.HaveActual = v, v > 0
		case "rss":
			cur.RSS, cur.HaveRSS = v, v > 0
		case "available":
			cur.Available, cur.HaveAvail = v, v > 0
		case "unused":
			cur.Unused = v
		case "last_update":
			cur.LastUpdate = v
		case "usable":
			cur.Usable, cur.HaveUsable = v, true
		}
	}
	flush()
	return out
}

// Used is the memory the guest really uses, in KiB (available - usable). ok is
// false when the guest sends no balloon statistics (or they are inconsistent).
func (s VMStat) Used() (kib uint64, ok bool) {
	if !s.HaveAvail || !s.HaveUsable || s.Usable > s.Available {
		return 0, false
	}
	return s.Available - s.Usable, true
}

// Measure returns the values at the time now (memory is written at once).
func (v *VMs) Measure(now time.Time) []store.Point {
	limit := v.MaxCount
	if limit <= 0 {
		limit = 16
	}
	// a file the helper has stopped writing would repeat old values
	if st, err := os.Stat(v.File); err != nil || now.Sub(st.ModTime()) > 5*time.Minute {
		return nil
	}
	stats := ParseVMStats(read(v.File))
	if len(stats) > limit {
		stats = stats[:limit]
	}
	var out []store.Point
	add := func(name, series string, kib uint64) {
		out = append(out, store.Point{Series: "vm." + name + "." + series, Unit: "B", T: now.Unix(), Value: float64(kib) * 1024})
	}
	for _, s := range stats {
		if s.HaveActual {
			add(s.Name, "mem_assigned", s.Actual)
		}
		if s.HaveRSS {
			add(s.Name, "mem_rss", s.RSS)
		}
		// balloon statistics of a guest without a statistics period stay
		// frozen at the last update: do not write that as a measurement
		stale := s.LastUpdate > 0 && now.Unix()-int64(s.LastUpdate) > 300
		if u, ok := s.Used(); ok && !stale {
			add(s.Name, "mem_used", u)
		}
	}
	return out
}
