package protection

import (
	"sort"
	"strconv"
	"strings"
)

// Retention rules written by the setup scripts (hw/sicherung). Kopia keeps its
// policy inside the repository; the portal does not open the repositories, so
// these are the values the scripts set (Source "setup").
var (
	partnerKeep = Retention{Latest: 10, Daily: 14, Weekly: 8, Monthly: 12, Annual: 3}
	cloudKeep   = Retention{Latest: 4, Daily: 7, Weekly: 12, Monthly: 12, Annual: 3}
)

// ParseRule reads a btrbk style rule such as "24h 14d 8w 6m".
func ParseRule(rule string) (r Retention, ok bool) {
	for _, w := range strings.Fields(rule) {
		if len(w) < 2 {
			continue
		}
		n, err := strconv.Atoi(w[:len(w)-1])
		if err != nil || n < 0 {
			continue
		}
		switch w[len(w)-1] {
		case 'h':
			r.Hourly = n
		case 'd':
			r.Daily = n
		case 'w':
			r.Weekly = n
		case 'm':
			r.Monthly = n
		case 'y':
			r.Annual = n
		default:
			continue
		}
		ok = true
	}
	return
}

func (b *builder) retention() {
	in := b.in
	var out []Retention
	if in.Snapshots != nil && in.Snapshots.Available {
		r := Retention{}
		if p, ok := ParseRule(in.Snapshots.Retention); ok {
			r = p
		}
		r.Target, r.Scope, r.Rule, r.Source = TargetLocal, "btrfs", in.Snapshots.Retention, "config"
		if in.Snapshots.Retention != "" {
			out = append(out, r)
		}
	}
	if len(b.partner) > 0 {
		r := partnerKeep
		r.Target, r.Scope, r.Source = TargetPartner, "partner", "setup"
		out = append(out, r)
	}
	if b.cloud != nil {
		r := cloudKeep
		r.Target, r.Scope, r.Source = TargetCloud, "cloud", "setup"
		out = append(out, r)
	}
	if c := in.Clients; c != nil && c.Enabled && c.RepoReady {
		out = append(out, Retention{Target: TargetPC, Scope: "pc", Source: "config",
			Daily: c.Retention.Daily, Weekly: c.Retention.Weekly, Monthly: c.Retention.Monthly})
	}
	if in.VMs != nil && in.VMs.Available {
		keep := map[int][]string{}
		for _, vm := range in.VMs.VMs {
			if i, ok := in.VMSnaps[vm.Name]; ok && i.Supported && i.Settings.Keep > 0 {
				keep[i.Settings.Keep] = append(keep[i.Settings.Keep], vm.Name)
			}
		}
		var ks []int
		for k := range keep {
			ks = append(ks, k)
		}
		sort.Ints(ks)
		for _, k := range ks {
			out = append(out, Retention{Target: TargetLocal, Scope: "vm", Count: k, Scopes: keep[k], Source: "config"})
		}
	}
	if f := in.Files; f != nil && f.Config != nil && f.Config.Installed {
		out = append(out, Retention{Target: TargetLocal, Scope: "config", Count: f.Config.Keep, Source: "config"})
	}
	if out == nil {
		out = []Retention{}
	}
	b.out.Retention = out
}
