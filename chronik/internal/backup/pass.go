package backup

// Amount, rate and throttle of a job: how much of how much is backed up,
// what still has to be transferred (estimate), at what speed and
// whether the line is throttled. Everything stays visible
// while paused or waiting (state at the stop).

import (
	"cmp"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"ananas-chronik/internal/store"
)

const (
	// window for the current transfer rate
	currentWindow = 5 * 60
	// history of the chart
	historySpan = 24 * 3600
	historyStep = 300
	// from this amount of scanned data on, a running source is a usable sample for the share of new data
	probeMin = 1e9
)

// SourceRow is a source of the job with size, share and state.
type SourceRow struct {
	Source    string   `json:"source"`
	Path      string   `json:"path"`
	SizeB     *int64   `json:"size_b"` // null: not determined yet
	BackedUpB int64    `json:"backed_up_b"`
	UploadedB int64    `json:"uploaded_b"`
	Percent   *float64 `json:"percent"`
	Files     int64    `json:"files,omitempty"`
	// done | running | halted | open
	State string `json:"state"`
	// where the size comes from: done | estimated | last_run | kopia
	SizeFrom string `json:"size_from,omitempty"`
}

// Rate of the transfer in bytes per second; null = unknown.
type Rate struct {
	MeanBps         *int64 `json:"mean_bps"`
	CurrentBps      *int64 `json:"current_bps"`
	PeakBps         *int64 `json:"peak_bps"`
	RemainingSRough *int64 `json:"remaining_s_rough,omitempty"`
	// ActiveS: time in which the pass really ran (without pauses)
	ActiveS int64 `json:"active_s"`
	// Since: start of the pass
	Since int64 `json:"since,omitempty"`
	// CurrentAsOf: end of the window of the current rate (when stopped: the time of the pause)
	CurrentAsOf int64 `json:"current_at,omitempty"`
	// Series: where the rates come from (all data of the interface, not only Kopia)
	Series string `json:"series,omitempty"`
}

// Schedule of the throttle (/etc/default/tunnel-drossel).
type Schedule struct {
	ShareDay   int `json:"day_share"`
	ShareNight int `json:"night_share"`
	NightFrom  int `json:"night_from"`
	NightTo    int `json:"night_to"`
}

// Priority describes whether the traffic has precedence.
type Priority struct {
	// none | classes | unknown
	Kind  string `json:"kind"`
	Qdisc string `json:"qdisc,omitempty"`
	Text  string `json:"text"`
}

// Bandwidth describes the throttle of the tunnel.
type Bandwidth struct {
	Iface string `json:"interface"`
	// Present: the interface exists on this device
	Present bool `json:"present"`
	// Known: the queue could be read
	Known bool `json:"known"`
	// ThrottleBitS: limit in bit/s; null = unthrottled (or unknown, see Known)
	ThrottleBitS *int64 `json:"throttle_bit_s"`
	// UnthrottledReason: lan (throttle timer runs and has switched it off) | no_throttle (no timer, nothing set)
	UnthrottledReason string `json:"unthrottled_reason,omitempty"`
	// SharePercent: share of the upload rate the schedule provides now
	SharePercent int   `json:"share_percent,omitempty"`
	LineBitS     int64 `json:"line_bit_s,omitempty"`
	// LimitHistory: the throttle of the last 24 h by the schedule, as [time, bit/s] at every change
	// (only when throttled now; assumes yesterday's setting was the same)
	LimitHistory [][2]int64 `json:"limit_history,omitempty"`
	Schedule     *Schedule  `json:"schedule,omitempty"`
	Priority     Priority   `json:"priority"`
}

// History is the transfer rate of the last 24 hours for the chart.
type History struct {
	Series string `json:"series"`
	From   int64  `json:"from"`
	To     int64  `json:"to"`
	Step   int64  `json:"step"`
	// Points: [t, mean_bps, peak_bps]; gaps (service or interface off) are missing
	Points [][3]float64 `json:"points"`
}

var ifRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,15}$`)

// iface: tunnel interface the job sends over.
func (d *Service) iface(a job) string {
	n := ""
	for _, c := range d.Cfg.Job {
		if c.Name == a.name && c.Iface != "" {
			n = c.Iface
		}
	}
	if n == "" {
		n = d.Cfg.Ifaces[a.target]
	}
	if n == "" {
		switch a.target {
		case "10.213.218.2":
			n = "wg-nas2"
		case "10.213.218.1":
			n = "wg-nas1"
		}
	}
	if !ifRe.MatchString(n) {
		return ""
	}
	return n
}

// ---- read the throttle

// Tc runs "tc -j qdisc show dev <interface>".
func Tc(ctx context.Context, dev string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "tc", "-j", "qdisc", "show", "dev", dev)
	cmd.Env = []string{"LC_ALL=C", "PATH=/usr/sbin:/sbin:/usr/bin:/bin"}
	b, err := cmd.Output()
	return string(b), err
}

type qdisc struct {
	Kind    string
	RateBit int64 // 0 = no limit
}

var tcTextRe = regexp.MustCompile(`qdisc (\S+) .*?rate (\d+(?:\.\d+)?)([KMGkmg]?)bit`)
var tcKindRe = regexp.MustCompile(`qdisc (\S+)`)

// parseTc reads the output of tc (JSON, text as a fallback).
func parseTc(s string) (qdisc, bool) {
	var arr []struct {
		Kind    string `json:"kind"`
		Root    bool   `json:"root"`
		Options struct {
			Rate float64 `json:"rate"`
		} `json:"options"`
	}
	if json.Unmarshal([]byte(s), &arr) == nil && len(arr) > 0 {
		q := arr[0]
		for _, x := range arr {
			if x.Root {
				q = x
				break
			}
		}
		return qdisc{Kind: q.Kind, RateBit: int64(q.Options.Rate * 8)}, true
	}
	if m := tcTextRe.FindStringSubmatch(s); m != nil {
		f, _ := strconv.ParseFloat(m[2], 64)
		times := map[string]float64{"": 1, "k": 1e3, "m": 1e6, "g": 1e9}[strings.ToLower(m[3])]
		return qdisc{Kind: m[1], RateBit: int64(f*times + 0.5)}, true
	}
	if m := tcKindRe.FindStringSubmatch(s); m != nil {
		return qdisc{Kind: m[1]}, true
	}
	return qdisc{}, false
}

type tcRemember struct {
	t  time.Time
	q  qdisc
	ok bool
}

func (d *Service) throttle(ctx context.Context, dev string) (qdisc, bool) {
	d.mu.Lock()
	if m, ok := d.tcCache[dev]; ok && time.Since(m.t) < 15*time.Second {
		d.mu.Unlock()
		return m.q, m.ok
	}
	d.mu.Unlock()
	f := d.Tc
	if f == nil {
		f = Tc
	}
	var q qdisc
	ok := false
	if o, err := f(ctx, dev); err == nil {
		q, ok = parseTc(o)
	}
	d.mu.Lock()
	if d.tcCache == nil {
		d.tcCache = map[string]tcRemember{}
	}
	d.tcCache[dev] = tcRemember{time.Now(), q, ok}
	d.mu.Unlock()
	return q, ok
}

var scheduleRe = regexp.MustCompile(`(?m)^\s*(SHARE_DAY|SHARE_NIGHT|NIGHT_FROM|NIGHT_TO|ANTEIL_TAG|ANTEIL_NACHT|NACHT_VON|NACHT_BIS)=["']?(\d+)`)

// schedule reads the settings of the throttle (defaults as in the script).
func (d *Service) schedule() Schedule {
	z := Schedule{ShareDay: 50, ShareNight: 80, NightFrom: 1, NightTo: 6}
	for _, m := range scheduleRe.FindAllStringSubmatch(text(d.Root+"/etc/default/tunnel-drossel"), -1) {
		n, _ := strconv.Atoi(m[2])
		switch m[1] {
		case "SHARE_DAY", "ANTEIL_TAG":
			z.ShareDay = n
		case "SHARE_NIGHT", "ANTEIL_NACHT":
			z.ShareNight = n
		case "NIGHT_FROM", "NACHT_VON":
			z.NightFrom = n
		case "NIGHT_TO", "NACHT_BIS":
			z.NightTo = n
		}
	}
	return z
}

func (z Schedule) share(t time.Time) int {
	h := t.Local().Hour()
	if h >= z.NightFrom && h < z.NightTo {
		return z.ShareNight
	}
	return z.ShareDay
}

// limitHistory: the limit of the last 24 h, one entry at the start and at every change between day and night.
func (z Schedule) limitHistory(now time.Time, line int64) [][2]int64 {
	from := now.Add(-historySpan * time.Second).Local()
	var out [][2]int64
	t := from
	for !t.After(now) {
		if b := line * int64(z.share(t)) / 100; len(out) == 0 || out[len(out)-1][1] != b {
			out = append(out, [2]int64{t.Unix(), b})
		}
		t = time.Date(t.Year(), t.Month(), t.Day(), t.Hour()+1, 0, 0, 0, time.Local)
	}
	return out
}

func (d *Service) bandwidth(ctx context.Context, dev string, units unitState) *Bandwidth {
	b := &Bandwidth{Iface: dev, Priority: Priority{Kind: "unknown"}}
	if dev == "" {
		return b
	}
	if _, err := os.Stat(d.Root + "/sys/class/net/" + dev); err != nil {
		return b
	}
	b.Present = true
	q, ok := d.throttle(ctx, dev)
	if !ok {
		return b
	}
	b.Known = true
	z := d.schedule()
	b.Schedule = &z
	b.Priority.Qdisc = q.Kind
	switch q.Kind {
	case "prio", "htb", "hfsc", "cake", "drr", "ets", "mqprio", "dsmark":
		b.Priority.Kind = "classes"
	default:
		b.Priority.Kind = "none"
	}
	b.Priority.Text = priorityText(b.Priority.Kind, q.Kind, dev)
	if q.RateBit > 0 {
		r := q.RateBit
		b.ThrottleBitS = &r
		b.SharePercent = z.share(d.Store.Now())
		if b.SharePercent > 0 {
			b.LineBitS = r * 100 / int64(b.SharePercent)
			b.LimitHistory = z.limitHistory(d.Store.Now(), b.LineBitS)
		}
		return b
	}
	// unthrottled: when the throttle timer runs, the script switched it off because the remote station is in the same LAN
	if u := units["tunnel-drossel@"+dev+".timer"]; u["ActiveState"] == "active" {
		b.UnthrottledReason = "lan"
	} else {
		b.UnthrottledReason = "no_throttle"
	}
	return b
}

func priorityText(kind, queue, dev string) string {
	switch kind {
	case "classes":
		return "Priority classes are set up on " + dev + " (queue " + queue + ")."
	case "none":
		return "No priority marking (DSCP) and no priority classes on " + dev + " (queue " + queue +
			"). Video calls are protected by the throttle, not by priority."
	}
	return "Could not determine whether priorities are set."
}

// ---- Amount

type sourceSlot struct {
	z        SourceRow
	size     int64 // -1 = unknown
	done     bool
	runState bool // running or halted source
	seen     int64
}

// find looks for the source of a path: exactly (after mapping the intermediate states) or by the folder name.
func find(slots []*sourceSlot, p string, folders []string) int {
	q := displayPath(p, folders)
	for i, s := range slots {
		if s.z.Path == q {
			return i
		}
	}
	found := -1
	for i, s := range slots {
		if path.Base(s.z.Path) == path.Base(q) {
			if found >= 0 {
				return -1 // ambiguous
			}
			found = i
		}
	}
	return found
}

// pass adds amount, rate, throttle and history to v.
func (d *Service) pass(ctx context.Context, v *View, a job, runs []Run, oldExpected int64, units unitState, activeRunning bool) {
	now := d.Store.Now()
	paused := v.State == "paused"
	folders := v.From.Folders

	var slots []*sourceSlot
	new := func(p string) int {
		q := displayPath(p, folders)
		slots = append(slots, &sourceSlot{size: -1, z: SourceRow{Path: q, Source: path.Base(q), State: "open"}})
		return len(slots) - 1
	}
	for _, o := range folders {
		new(o)
	}
	fetch := func(p string) *sourceSlot {
		i := find(slots, p, folders)
		if i < 0 {
			i = new(p)
		}
		return slots[i]
	}

	// sizes (estimate of kopia-run), else the last complete run
	sizes := ParseSizes(text(d.lib(a.name, "sizes", "groessen")))
	paths := make([]string, 0, len(sizes))
	for p := range sizes {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	for _, p := range paths {
		s := fetch(p)
		s.size, s.z.SizeFrom = sizes[p].Bytes, "estimated"
		s.z.Files = sizes[p].Files
	}
	withoutSizes := len(sizes) == 0
	if len(slots) > 0 {
		for _, l := range runs { // newest first
			if l.RC != 0 {
				continue
			}
			for _, q := range l.Sources {
				i := find(slots, q.Path, folders)
				if i >= 0 && slots[i].size < 0 {
					slots[i].size, slots[i].z.SizeFrom = q.ReadB+q.UnchangedB, "last_run"
				}
			}
			break
		}
	}

	// finished sources: .done, else what the run reports itself
	doneFile := ParseDone(text(d.lib(a.name, "done", "fertig")))
	var finished []DoneRow
	finished = append(finished, doneFile...)
	for _, f := range v.FinishedSources {
		if i := slotDestinationName(slots, f.Source); i >= 0 && !slices.ContainsFunc(finished, func(x DoneRow) bool {
			return find(slots, x.Path, folders) == i
		}) {
			finished = append(finished, DoneRow{Path: slots[i].z.Path, TotalB: f.ReadB + f.UnchangedB,
				UpB: f.UploadedB, Files: f.Files})
		}
	}
	for _, f := range finished {
		s := fetch(f.Path)
		s.done = true
		s.seen = f.TotalB
		s.z.UploadedB, s.z.Files = f.UpB, f.Files
		s.size, s.z.SizeFrom, s.z.State = f.TotalB, "done", "done"
	}
	// running or halted source
	var runB, runUp int64
	if ak := v.Current; ak != nil && ak.Source != "" {
		if i := slotDestinationName(slots, ak.Source); i >= 0 {
			s := slots[i]
			s.runState, s.done = true, false
			s.seen = ak.ReadB + ak.UnchangedB
			s.z.UploadedB = ak.UploadedB
			s.z.State = "halted"
			if v.State == "running" {
				s.z.State = "running"
			}
			if s.z.SizeFrom != "estimated" && ak.EstimatedB > 0 {
				s.size, s.z.SizeFrom = ak.EstimatedB, "kopia"
			}
			if s.size >= 0 && s.seen > s.size {
				s.size = s.seen
			}
			runB, runUp = s.seen, ak.UploadedB
		}
	}
	hasPass := len(finished) > 0 || runB > 0 || v.Current != nil

	// Sums
	var expected, backedUp, up, known, nDone int64
	var doneTotal, doneUp int64
	complete := len(slots) > 0
	for _, s := range slots {
		if s.size >= 0 {
			expected += s.size
			known++
		} else {
			complete = false
		}
		if s.done || s.runState {
			backedUp += s.seen
			up += s.z.UploadedB
		}
		if s.done {
			nDone++
			doneTotal += s.seen
			doneUp += s.z.UploadedB
		}
		if s.size >= 0 {
			g := s.size
			s.z.SizeB = &g
			if g > 0 {
				p := min(100*float64(s.seen)/float64(g), 100)
				if s.z.State == "done" {
					p = 100
				}
				s.z.Percent = &p
			}
		}
		s.z.BackedUpB = s.seen
	}
	g := &v.Total
	g.SourcesTotal = len(slots)
	g.SourcesDone = int(nDone)
	g.ExpectedComplete = complete
	g.Pass = hasPass
	switch {
	case !complete && withoutSizes && oldExpected > 0:
		// no estimate and the sources of the last run cannot be matched: sum of the last run
		g.ExpectedB, g.ExpectedComplete, g.ExpectedSource = oldExpected, true, "last_run"
		complete = true
	case known > 0:
		g.ExpectedB, g.ExpectedSource = expected, "estimated"
		if withoutSizes {
			g.ExpectedSource = "last_run"
		}
	}
	if hasPass {
		v.Sources = make([]SourceRow, len(slots))
		for i, s := range slots {
			v.Sources[i] = s.z
		}
		g.BackedUpB, g.ProcessedB, g.UploadedB = backedUp, backedUp, up
		if g.ExpectedB > 0 && complete {
			g.OpenB = max(g.ExpectedB-backedUp, 0)
			p := min(100*float64(backedUp)/float64(g.ExpectedB), 100)
			g.Percent = &p
		}
	}

	// share of new data: the sources finished so far, else a sufficiently large running one
	// Without an earlier successful run a resumed source says nothing (uploaded/total is tiny
	// although further sources are entirely new): use finished sources, else all new (upper bound).
	pg, ph := doneTotal, doneUp
	if pg == 0 && runB >= probeMin && v.LastSuccess > 0 {
		pg, ph = runB, runUp
	}
	assumed := false
	if pg == 0 && hasPass && v.LastSuccess == 0 {
		pg, ph, assumed = 1, 1, true
	}
	if pg > 0 && hasPass {
		an := float64(ph) / float64(pg)
		g.NewShare = &an
		g.NewShareAssumed = assumed
		if complete {
			z := int64(float64(g.OpenB)*an + 0.5)
			g.ToTransferB = &z
		}
	}

	// ---- Rate and throttle
	dev := d.iface(a)
	v.Bandwidth = d.bandwidth(ctx, dev, units)
	if !hasPass && dev == "" {
		return
	}
	t := &Rate{}
	v.Rate = t
	var tx []store.Value
	to := now.Unix()
	if paused && v.PausedSince > 0 {
		to = min(v.PausedSince, to)
	}
	if dev != "" {
		t.Series = "net." + dev + ".tx"
		if _, m, err := d.Store.Points([]string{t.Series}, now.Unix()-historySpan, now.Unix(), historyStep); err == nil {
			tx = m[t.Series]
			v.RateHistory = history(t.Series, tx, now)
		}
		if _, m, err := d.Store.Points([]string{t.Series}, to-currentWindow, to, 60); err == nil {
			var sum float64
			n := 0
			var last int64
			for _, w := range m[t.Series] {
				sum += w.Mean
				n++
				last = w.T
			}
			if n > 0 && last >= to-180 {
				r := int64(sum/float64(n) + 0.5)
				t.CurrentBps, t.CurrentAsOf = &r, to
			}
		}
	}

	if !hasPass {
		return
	}
	// pass: the runs since the last successful one plus the running one
	since, active := int64(0), int64(0)
	for _, l := range runs { // newest first
		if l.RC == 0 {
			break
		}
		if paused && v.PausedSince > 0 && l.Start >= v.PausedSince {
			continue
		}
		active += max(l.End-l.Start, 0)
		since = l.Start
	}
	if activeRunning && v.Begin > 0 {
		active += max(now.Unix()-v.Begin, 0)
		if since == 0 {
			since = v.Begin
		}
	}
	if since == 0 {
		since = v.Begin
	}
	if len(doneFile) > 0 && (since == 0 || doneFile[0].T < since) && active == 0 {
		since = doneFile[0].T
	}
	t.ActiveS, t.Since = active, since
	if active >= 60 && up > 0 {
		m := up / active
		t.MeanBps = &m
	}
	if dev != "" && since > 0 {
		if _, m, err := d.Store.Points([]string{t.Series}, since, to, 0); err == nil {
			var sp float64
			for _, w := range m[t.Series] {
				sp = max(sp, w.Max)
			}
			if sp > 0 {
				s := int64(sp + 0.5)
				t.PeakBps = &s
			}
		}
	}
	if g.ToTransferB != nil && *g.ToTransferB > 0 {
		rate := int64(0)
		switch {
		case t.MeanBps != nil:
			rate = *t.MeanBps
		case activeRunning && t.CurrentBps != nil:
			rate = *t.CurrentBps
		}
		if rate > 0 {
			r := *g.ToTransferB / rate
			t.RemainingSRough = &r
		}
	}
}

func slotDestinationName(slots []*sourceSlot, name string) int {
	found := -1
	for i, s := range slots {
		if s.z.Source == name || s.z.Path == name {
			if found >= 0 && s.z.Path != slots[found].z.Path {
				return -1
			}
			found = i
		}
	}
	return found
}

// history: rate of the last 24 h (the throttle limit is in Bandwidth).
func history(series string, tx []store.Value, now time.Time) *History {
	v := &History{Series: series, From: now.Unix() - historySpan, To: now.Unix(), Step: historyStep, Points: [][3]float64{}}
	for _, w := range tx {
		v.Points = append(v.Points, [3]float64{float64(w.T), w.Mean, w.Max})
	}
	slices.SortFunc(v.Points, func(a, b [3]float64) int { return cmp.Compare(a[0], b[0]) })
	return v
}
