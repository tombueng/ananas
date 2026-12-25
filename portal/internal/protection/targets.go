package protection

import (
	"encoding/json"
	"sort"
	"time"

	"nasportal/internal/model"
)

// Job is a backup job as the history service reports it (GET /v1/backups).
type Job struct {
	Name        string
	Folders     []string
	JobState    string // running | waiting | paused | ...
	PausedSince int64
	FirstBackup bool
	LastSuccess int64
	LastRunEnd  int64
	LastRunRC   int
	HasLastRun  bool
}

// ParseJobs reads the answer of the history service.
func ParseJobs(body []byte) ([]Job, error) {
	var d struct {
		Jobs []struct {
			Name string `json:"name"`
			From struct {
				Folders []string `json:"folders"`
			} `json:"from"`
			State       string `json:"state"`
			PausedSince int64  `json:"paused_since"`
			FirstBackup bool   `json:"first_backup"`
			LastSuccess int64  `json:"last_success"`
			LastRun     *struct {
				End int64 `json:"end"`
				RC  int   `json:"rc"`
			} `json:"last_run"`
		} `json:"jobs"`
	}
	if err := json.Unmarshal(body, &d); err != nil {
		return nil, err
	}
	out := make([]Job, 0, len(d.Jobs))
	for _, j := range d.Jobs {
		x := Job{Name: j.Name, Folders: j.From.Folders, JobState: j.State, PausedSince: j.PausedSince,
			FirstBackup: j.FirstBackup, LastSuccess: j.LastSuccess}
		if j.LastRun != nil {
			x.HasLastRun, x.LastRunEnd, x.LastRunRC = true, j.LastRun.End, j.LastRun.RC
		}
		out = append(out, x)
	}
	return out, nil
}

type health struct {
	State string
	Last  int64
	Hints []Hint
}

type partnerJob struct {
	Job
	health
}

type cloudInfo struct {
	Job     string
	Folders []string
	health
}

// jobHealth judges one job by the age of its last success.
func (b *builder) jobHealth(j Job, warn, bad time.Duration, prefix string) health {
	h := health{State: StateOK, Last: j.LastSuccess}
	now := b.in.Now.Unix()
	failed := j.HasLastRun && j.LastRunRC != 0 && j.LastRunEnd >= j.LastSuccess
	switch {
	case j.JobState == "paused":
		h.State = StateWarn
		h.Hints = append(h.Hints, hint(prefix+"_paused", LevelWarn, "since", j.PausedSince))
	case j.LastSuccess == 0 && (j.FirstBackup || j.JobState == "running"):
		h.State = StateWarn
		h.Hints = append(h.Hints, hint(prefix+"_first_run", LevelInfo))
	case j.LastSuccess == 0:
		h.State = StateError
		h.Hints = append(h.Hints, hint(prefix+"_never", LevelError))
	case time.Duration(now-j.LastSuccess)*time.Second > bad:
		h.State = StateError
		h.Hints = append(h.Hints, hint(prefix+"_old", LevelError, "age_s", now-j.LastSuccess))
	case time.Duration(now-j.LastSuccess)*time.Second > warn:
		h.State = StateWarn
		h.Hints = append(h.Hints, hint(prefix+"_old", LevelWarn, "age_s", now-j.LastSuccess))
	case failed:
		h.State = StateWarn
		h.Hints = append(h.Hints, hint(prefix+"_last_failed", LevelWarn))
	}
	return h
}

func (b *builder) restoreFor(job string) *RestoreInfo {
	if b.in.Files == nil {
		return nil
	}
	for _, r := range b.in.Files.RestoreTests {
		if r.Job == job {
			r := r
			return &RestoreInfo{Job: r.Job, Time: r.Time, Result: r.Result, Error: r.Error}
		}
	}
	return nil
}

// restoreState: a failed restore test makes the target red, an old or missing
// one only informs (the test may not be installed).
func (b *builder) restoreHints(r *RestoreInfo, hs []Hint) (string, []Hint) {
	st := StateOK
	switch {
	case r == nil:
	case r.Result == "failed":
		st = StateError
		hs = addHint(hs, hint("restore_test_failed", LevelError, "job", r.Job, "time", r.Time))
	case r.Time > 0 && b.in.Now.Sub(time.Unix(r.Time, 0)) > b.in.Limits.RestoreTestWarn:
		st = StateWarn
		hs = addHint(hs, hint("restore_test_old", LevelWarn, "job", r.Job, "time", r.Time))
	}
	return st, hs
}

func (b *builder) targets() {
	in := b.in
	b.have = map[string]bool{}
	b.local = map[string]model.SnapshotGroup{}

	// local: Btrfs snapshots (and, per item, VM snapshots and the configuration archive)
	local := Target{ID: TargetLocal, State: StateNone, Link: "/snapshots"}
	if in.Snapshots != nil && in.Snapshots.Available {
		local.Configured, local.State = true, StateOK
		for _, g := range in.Snapshots.Groups {
			b.local[g.Name] = g
			if g.Newest > local.LastSuccess {
				local.LastSuccess = g.Newest
			}
			if g.Stale {
				local.State = StateWarn
			}
		}
		if in.Snapshots.Timer != nil && in.Snapshots.Timer.Found && in.Snapshots.Timer.Active != "active" {
			local.State = worse(local.State, StateWarn)
			local.Hints = addHint(local.Hints, hint("snapshot_timer_inactive", LevelWarn, "unit", in.Snapshots.Timer.Unit))
		}
		if len(in.Snapshots.Groups) == 0 {
			local.Hints = addHint(local.Hints, hint("snapshot_none", LevelWarn))
			local.State = StateWarn
		}
	}
	b.addTarget(local, in.Snapshots != nil || in.VMs != nil || in.Files != nil)

	// partner: the Kopia jobs of the history service except "cloud"
	partner := Target{ID: TargetPartner, State: StateNone, Link: "/backup"}
	if in.JobsKnown {
		for _, j := range in.Jobs {
			if j.Name == "cloud" {
				continue
			}
			h := b.jobHealth(j, in.Limits.PartnerWarn, in.Limits.PartnerError, "partner")
			b.partner = append(b.partner, partnerJob{j, h})
			partner.Jobs = append(partner.Jobs, j.Name)
		}
		if len(b.partner) > 0 {
			partner.Configured, partner.State = true, StateOK
			var oldest int64 = 1 << 62
			for _, p := range b.partner {
				partner.State = worse(partner.State, p.State)
				for _, h := range p.Hints {
					partner.Hints = addHint(partner.Hints, h)
				}
				if p.Last > 0 && p.Last < oldest {
					oldest = p.Last
				}
				if p.Last > partner.LastSuccess {
					partner.LastSuccess = p.Last
				}
			}
			// restore test: the newest result among the jobs
			for _, p := range b.partner {
				if r := b.restoreFor(p.Name); r != nil && (partner.RestoreTest == nil || r.Time > partner.RestoreTest.Time) {
					partner.RestoreTest = r
				}
			}
			var rs string
			rs, partner.Hints = b.restoreHints(partner.RestoreTest, partner.Hints)
			partner.State = worse(partner.State, rs)
		}
		b.addTarget(partner, true)
	} else {
		b.out.Notes = addHint(b.out.Notes, hint("history_unavailable", LevelWarn))
	}

	// cloud
	if in.Cloud != nil && in.Cloud.Enabled {
		cl := Target{ID: TargetCloud, State: StateNone, Link: "/backup"}
		var cj *Job
		for i := range in.Jobs {
			if in.Jobs[i].Name == "cloud" {
				cj = &in.Jobs[i]
			}
		}
		if in.Cloud.Configured || cj != nil {
			j := Job{Name: "cloud"}
			if cj != nil {
				j = *cj
			}
			if j.LastSuccess == 0 && in.Cloud.LastRun != nil && in.Cloud.LastRun.OK {
				j.LastSuccess = in.Cloud.LastRun.End
			}
			if in.Cloud.Paused && j.JobState != "paused" {
				j.JobState = "paused"
			}
			warn, bad := in.Limits.CloudWarn, in.Limits.CloudError
			if s := in.Cloud.Settings; s != nil && s.Day != "" && s.Day != "daily" {
				warn, bad = in.Limits.CloudWeeklyWarn, 2*in.Limits.CloudError
			}
			h := b.jobHealth(j, warn, bad, "cloud")
			ci := &cloudInfo{Job: "cloud", health: h}
			if s := in.Cloud.Settings; s != nil {
				ci.Folders = s.Sources
			}
			if len(ci.Folders) == 0 && cj != nil {
				ci.Folders = cj.Folders
			}
			b.cloud = ci
			cl.Configured, cl.State, cl.LastSuccess, cl.Jobs, cl.Hints = true, h.State, h.Last, []string{"cloud"}, h.Hints
			cl.RestoreTest = b.restoreFor("cloud")
			var rs string
			rs, cl.Hints = b.restoreHints(cl.RestoreTest, cl.Hints)
			cl.State = worse(cl.State, rs)
		}
		b.addTarget(cl, true)
	}

	// PCs
	if c := in.Clients; c != nil && c.Enabled {
		pc := Target{ID: TargetPC, State: StateNone, Link: "/client-backup"}
		if c.RepoReady {
			pc.Configured, pc.State = true, StateOK
			if !c.Server.Running {
				pc.State = StateWarn
				pc.Hints = addHint(pc.Hints, hint("pc_server_stopped", LevelWarn))
			}
			if c.Stale > 0 {
				pc.State = worse(pc.State, StateWarn)
			}
			for _, d := range c.Devices {
				if d.LastSnapshot > pc.LastSuccess {
					pc.LastSuccess = d.LastSnapshot
				}
			}
		}
		b.addTarget(pc, true)
	}
}

func (b *builder) addTarget(t Target, ok bool) {
	if !ok {
		return
	}
	if t.Hints == nil {
		t.Hints = nil
	}
	b.out.Targets = append(b.out.Targets, t)
	b.order = append(b.order, t.ID)
}

// ---- filling the entries of an item ----

func (b *builder) fillLocalBtrfs(it *Item, p, mount string) {
	t := it.target(TargetLocal)
	if t == nil || !b.targetConfigured(TargetLocal) {
		return
	}
	g, ok := b.local[subvolumeName(p, mount)]
	if !ok {
		return
	}
	t.Method, t.LastSuccess, t.State = "btrfs", g.Newest, StateOK
	if g.Stale {
		t.State = StateWarn
		it.Hints = addHint(it.Hints, hint("snapshot_stale", LevelWarn, "age_s", age(b.in.Now, g.Newest)))
	}
}

// fillOffsite sets the partner and cloud entries from the folders the jobs read.
func (b *builder) fillOffsite(it *Item, p string, extra ...string) {
	match := func(folders []string) (bool, bool) {
		full, part := coverage(p, folders)
		for _, e := range extra {
			if f2, p2 := coverage(e, folders); f2 {
				full = true
			} else if p2 {
				part = true
			}
		}
		return full, part
	}
	if t := it.target(TargetPartner); t != nil {
		var worst *partnerJob
		partial := false
		for i := range b.partner {
			pj := &b.partner[i]
			full, part := match(pj.Folders)
			if !full {
				partial = partial || part
				continue
			}
			if worst == nil || rank(pj.State) > rank(worst.State) || (pj.State == worst.State && pj.Last < worst.Last) {
				worst = pj
			}
		}
		switch {
		case worst != nil:
			t.State, t.Method, t.Job, t.LastSuccess = worst.State, "kopia", worst.Name, worst.Last
			t.RestoreTest = b.restoreFor(worst.Name)
			for _, h := range worst.Hints {
				it.Hints = addHint(it.Hints, h)
			}
			var rs string
			rs, it.Hints = b.restoreHints(t.RestoreTest, it.Hints)
			t.State = worse(t.State, rs)
		case partial:
			t.State, t.Method, t.Partial = StateWarn, "kopia", true
			it.Hints = addHint(it.Hints, hint("partner_partial", LevelWarn))
		default:
			if b.targetConfigured(TargetPartner) && it.Kind != KindPC {
				it.Hints = addHint(it.Hints, hint("partner_not_covered", LevelInfo))
			}
		}
	}
	if t := it.target(TargetCloud); t != nil && b.cloud != nil {
		full, part := match(b.cloud.Folders)
		switch {
		case full:
			t.State, t.Method, t.Job, t.LastSuccess = b.cloud.State, "kopia", b.cloud.Job, b.cloud.Last
			t.RestoreTest = b.restoreFor(b.cloud.Job)
			for _, h := range b.cloud.Hints {
				it.Hints = addHint(it.Hints, h)
			}
			var rs string
			rs, it.Hints = b.restoreHints(t.RestoreTest, it.Hints)
			t.State = worse(t.State, rs)
		case part:
			t.State, t.Method, t.Partial = StateWarn, "kopia", true
		}
	}
}

// sortHints puts the worst first so the interface can show the first one.
func sortHints(hs []Hint) {
	lv := func(l string) int {
		switch l {
		case LevelError:
			return 0
		case LevelWarn:
			return 1
		}
		return 2
	}
	sort.SliceStable(hs, func(i, j int) bool { return lv(hs[i].Level) < lv(hs[j].Level) })
}
