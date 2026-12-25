package protection

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"nasportal/internal/model"
)

var now = time.Unix(1_800_000_000, 0)

func ago(d time.Duration) int64 { return now.Add(-d).Unix() }

func item(t *testing.T, o Overview, id string) Item {
	t.Helper()
	for _, it := range o.Items {
		if it.ID == id {
			return it
		}
	}
	t.Fatalf("item %s missing: %+v", id, o.Items)
	return Item{}
}

func has(hs []Hint, code string) bool {
	for _, h := range hs {
		if h.Code == code {
			return true
		}
	}
	return false
}

func tgt(it Item, id string) ItemTarget {
	for _, t := range it.Targets {
		if t.ID == id {
			return t
		}
	}
	return ItemTarget{}
}

func base() Inputs {
	return Inputs{
		Now: now,
		Shares: &model.Shares{Available: true, Shares: []model.Share{
			{Name: "Daten", Path: "/volume1/Daten", Available: true, FS: &model.Filesystem{Mount: "/volume1"}},
			{Name: "Video", Path: "/volume1/Video", Available: true, FS: &model.Filesystem{Mount: "/volume1"}},
			{Name: "Neu", Path: "/volume1/Neu", Available: true, FS: &model.Filesystem{Mount: "/volume1"}},
			{Name: "homes", Path: "/volume1/homes/%U", Available: true, FS: &model.Filesystem{Mount: "/volume1"}},
			{Name: "weg", Path: "/volume1/weg", Available: false},
			{Name: "Backup-Remote", Path: "/volume1/Backup-Remote", Available: true, FS: &model.Filesystem{Mount: "/volume1"}},
		}},
		Snapshots: &model.Snapshots{Available: true, Retention: "24h 14d 8w 6m", Timer: &model.TimerInfo{Found: true, Active: "active"},
			Groups: []model.SnapshotGroup{
				{Name: "Daten", Newest: ago(time.Hour), Count: 5},
				{Name: "Video", Newest: ago(30 * time.Hour), Count: 5, Stale: true},
				{Name: "homes", Newest: ago(time.Hour), Count: 5},
				{Name: "Backup-Remote", Newest: ago(time.Hour), Count: 5},
			}},
		Jobs: []Job{{Name: "nach-nas2", LastSuccess: ago(10 * time.Hour), Folders: []string{
			"/volume1/.kopia-stand/Daten", "/volume1/.kopia-stand/homes", "/var/backups/ananas-config", "/volume1/docker/paperless"}}},
		JobsKnown:     true,
		IncomingPaths: []string{"/volume1/Backup-Remote/kopia-nas2"},
	}
}

func TestSharesAndPartner(t *testing.T) {
	o := Build(base())
	if len(o.Targets) != 2 || o.Targets[0].ID != TargetLocal || o.Targets[1].ID != TargetPartner {
		t.Fatalf("targets: %+v", o.Targets)
	}
	d := item(t, o, "share:Daten")
	if d.State != StateOK || tgt(d, TargetPartner).Job != "nach-nas2" || tgt(d, TargetLocal).Method != "btrfs" {
		t.Errorf("Daten: %+v", d)
	}
	if d.AgeS != 3600 {
		t.Errorf("age: %d", d.AgeS)
	}
	// stale snapshot and not in the job
	v := item(t, o, "share:Video")
	if v.State != StateWarn || !has(v.Hints, "snapshot_stale") || !has(v.Hints, "not_offsite") {
		t.Errorf("Video: %+v", v)
	}
	if n := item(t, o, "share:Neu"); n.State != StateUnprotected || !has(n.Hints, "not_protected") {
		t.Errorf("Neu: %+v", n)
	}
	// placeholder in the path: /volume1/homes
	if h := item(t, o, "share:homes"); h.State != StateOK || h.Path != "/volume1/homes" {
		t.Errorf("homes: %+v", h)
	}
	for _, it := range o.Items {
		if it.Name == "weg" {
			t.Errorf("unavailable share must be left out")
		}
	}
	r := item(t, o, "share:Backup-Remote")
	if !has(r.Hints, "replica") || r.State != StateOK {
		t.Errorf("replica without an off-site copy is fine: %+v", r)
	}
	if o.State != StateUnprotected || o.Summary.Unprotected != 1 || o.Summary.Total != len(o.Items) {
		t.Errorf("summary: %+v %s", o.Summary, o.State)
	}
	if o.Items[0].ID != "share:Neu" {
		t.Errorf("worst first: %s", o.Items[0].ID)
	}
}

func TestPartnerHealth(t *testing.T) {
	cases := []struct {
		name  string
		job   Job
		state string
		code  string
	}{
		{"fresh", Job{LastSuccess: ago(2 * time.Hour)}, StateOK, ""},
		{"old", Job{LastSuccess: ago(50 * time.Hour)}, StateWarn, "partner_old"},
		{"very old", Job{LastSuccess: ago(9 * 24 * time.Hour)}, StateError, "partner_old"},
		{"never", Job{}, StateError, "partner_never"},
		{"first run", Job{FirstBackup: true}, StateWarn, "partner_first_run"},
		{"paused", Job{LastSuccess: ago(time.Hour), JobState: "paused", PausedSince: 5}, StateWarn, "partner_paused"},
		{"last failed", Job{LastSuccess: ago(3 * time.Hour), HasLastRun: true, LastRunRC: 1, LastRunEnd: ago(time.Hour)}, StateWarn, "partner_last_failed"},
		{"failed before success", Job{LastSuccess: ago(time.Hour), HasLastRun: true, LastRunRC: 1, LastRunEnd: ago(5 * time.Hour)}, StateOK, ""},
	}
	for _, c := range cases {
		in := base()
		c.job.Name, c.job.Folders = "nach-nas2", []string{"/volume1/Daten"}
		in.Jobs = []Job{c.job}
		d := item(t, Build(in), "share:Daten")
		pt := tgt(d, TargetPartner)
		if pt.State != c.state {
			t.Errorf("%s: target %s, want %s", c.name, pt.State, c.state)
		}
		if c.code != "" && !has(d.Hints, c.code) {
			t.Errorf("%s: hint %s missing: %+v", c.name, c.code, d.Hints)
		}
		if c.state == StateError && d.State != StateError {
			t.Errorf("%s: item %s", c.name, d.State)
		}
	}
}

func TestPartialCoverage(t *testing.T) {
	in := base()
	in.Shares.Shares = []model.Share{{Name: "docker", Path: "/volume1/docker", Available: true, FS: &model.Filesystem{Mount: "/volume1"}}}
	d := item(t, Build(in), "share:docker")
	if p := tgt(d, TargetPartner); !p.Partial || p.State != StateWarn || !has(d.Hints, "partner_partial") {
		t.Errorf("%+v", d)
	}
}

func TestLeftOutWhenUnavailable(t *testing.T) {
	o := Build(Inputs{Now: now})
	if len(o.Items) != 0 || len(o.Targets) != 0 || o.State != StateOK {
		t.Errorf("%+v", o)
	}
	// history service not reachable: no partner column, a note instead
	in := base()
	in.JobsKnown, in.Jobs = false, nil
	o = Build(in)
	if len(o.Targets) != 1 || !has(o.Notes, "history_unavailable") {
		t.Errorf("%+v %+v", o.Targets, o.Notes)
	}
	if d := item(t, o, "share:Daten"); d.State != StateWarn || !has(d.Hints, "no_offsite_target") {
		t.Errorf("only local: %+v", d)
	}
	// no Docker / no VMs: nothing listed
	in = base()
	in.Catalog, in.VMs = &model.Catalog{Available: false}, &model.VMs{Available: false}
	for _, it := range Build(in).Items {
		if it.Kind == KindApp || it.Kind == KindVM {
			t.Errorf("unexpected %s", it.ID)
		}
	}
}

func TestApps(t *testing.T) {
	mk := func(id string, d *model.CatalogDumpState) model.CatalogApp {
		return model.CatalogApp{ID: id, Name: id, Installed: true, Dir: "/volume1/docker/" + id,
			Backup: &model.CatalogBackup{DumpCommand: "pg_dump", LastDump: d}}
	}
	in := base()
	in.Snapshots.Groups = append(in.Snapshots.Groups, model.SnapshotGroup{Name: "docker", Newest: ago(time.Hour)})
	in.Catalog = &model.Catalog{Available: true, AppsDir: "/volume1/docker", Apps: []model.CatalogApp{
		mk("paperless", &model.CatalogDumpState{Time: ago(5 * time.Hour), OK: true, Size: 10}),
		mk("immich", &model.CatalogDumpState{Time: ago(3 * 24 * time.Hour), OK: true}),
		mk("nextcloud", &model.CatalogDumpState{Time: ago(time.Hour), Error: "boom"}),
		mk("never", nil),
		mk("skipped", &model.CatalogDumpState{Time: ago(time.Hour), Skipped: true}),
		{ID: "plain", Name: "plain", Installed: true},
		{ID: "off", Name: "off"},
	}}
	o := Build(in)
	p := item(t, o, "app:paperless")
	if p.State != StateOK || p.Dump == nil || p.Dump.State != StateOK || tgt(p, TargetPartner).Job != "nach-nas2" {
		t.Errorf("paperless: %+v", p)
	}
	if i := item(t, o, "app:immich"); i.State != StateWarn || !has(i.Hints, "dump_old") {
		t.Errorf("immich: %+v", i)
	}
	if n := item(t, o, "app:nextcloud"); n.State != StateError || n.Dump.State != StateError || !has(n.Hints, "dump_failed") {
		t.Errorf("nextcloud: %+v", n)
	}
	if n := item(t, o, "app:never"); n.Dump == nil || !has(n.Hints, "dump_never") {
		t.Errorf("never: %+v", n)
	}
	if n := item(t, o, "app:skipped"); !has(n.Hints, "dump_skipped") {
		t.Errorf("skipped: %+v", n)
	}
	if n := item(t, o, "app:plain"); n.Dump != nil {
		t.Errorf("plain has no dump: %+v", n)
	}
	for _, it := range o.Items {
		if it.ID == "app:off" {
			t.Errorf("an app that is not installed is not listed")
		}
	}
}

func TestVMs(t *testing.T) {
	in := base()
	in.Jobs = append(in.Jobs, Job{Name: "ha-nach-nas2", LastSuccess: ago(time.Hour), Folders: []string{"/volume1/homeassistant-backup"}})
	in.VMs = &model.VMs{Available: true, VMs: []model.VM{{Name: "homeassistant"}, {Name: "debian-test"}, {Name: "alt"}}}
	in.VMSnaps = map[string]model.VMSnapshotInfo{
		"homeassistant": {Supported: true, Settings: model.VMSnapshotSettings{AutoBeforeStop: true, Keep: 3},
			Snapshots: []model.VMSnapshot{{Name: "a", Created: ago(2 * 24 * time.Hour)}}},
		"debian-test": {Supported: false, Reason: "not_qcow2"},
		"alt":         {Supported: true, Snapshots: []model.VMSnapshot{{Name: "a", Created: ago(100 * 24 * time.Hour)}}},
	}
	o := Build(in)
	if h := item(t, o, "vm:homeassistant"); h.State != StateOK || tgt(h, TargetPartner).Job != "ha-nach-nas2" || tgt(h, TargetLocal).Method != "vm" {
		t.Errorf("homeassistant: %+v", h)
	}
	if d := item(t, o, "vm:debian-test"); d.State != StateUnprotected || !has(d.Hints, "vm_unsupported") {
		t.Errorf("debian-test: %+v", d)
	}
	if a := item(t, o, "vm:alt"); a.State != StateWarn || !has(a.Hints, "vm_snapshot_old") {
		t.Errorf("alt: %+v", a)
	}
	var vm *Retention
	for i := range o.Retention {
		if o.Retention[i].Scope == "vm" {
			vm = &o.Retention[i]
		}
	}
	if vm == nil || vm.Count != 3 || len(vm.Scopes) != 1 {
		t.Errorf("vm retention: %+v", o.Retention)
	}
}

func TestConfigItem(t *testing.T) {
	in := base()
	in.Files = &Files{Config: &ConfigState{Installed: true, OK: true, LastOK: ago(5 * time.Hour), Encrypted: true, Keep: 8}}
	c := item(t, Build(in), "config:config")
	if c.State != StateOK || tgt(c, TargetPartner).Job != "nach-nas2" || tgt(c, TargetLocal).Method != "archive" {
		t.Errorf("%+v", c)
	}
	in.Files.Config.LastOK = ago(3 * 24 * time.Hour)
	if c := item(t, Build(in), "config:config"); c.State != StateWarn || !has(c.Hints, "config_old") {
		t.Errorf("old: %+v", c)
	}
	in.Files.Config.LastOK = ago(10 * 24 * time.Hour)
	if c := item(t, Build(in), "config:config"); c.State != StateError {
		t.Errorf("very old: %+v", c)
	}
	in.Files.Config = &ConfigState{}
	if c := item(t, Build(in), "config:config"); c.State != StateError || !has(c.Hints, "config_missing") {
		t.Errorf("missing: %+v", c)
	}
	in.Files.Config = &ConfigState{Installed: true, OK: true, LastOK: ago(time.Hour), Encrypted: false}
	if c := item(t, Build(in), "config:config"); !has(c.Hints, "config_plain") || c.State != StateWarn {
		t.Errorf("plain: %+v", c)
	}
	in.Files = nil
	for _, it := range Build(in).Items {
		if it.Kind == KindConfig {
			t.Errorf("without the helper the item is left out")
		}
	}
}

func TestClients(t *testing.T) {
	in := base()
	in.Clients = &model.ClientBackupOverview{Enabled: true, RepoReady: true, RepoDir: "/volume1/clients-backup/kopia-repo",
		Server: model.ClientBackupServer{Running: true}, Retention: model.ClientRetention{Daily: 14, Weekly: 8, Monthly: 12}, Stale: 1,
		Devices: []model.ClientBackupDevice{
			{Name: "a", LastSnapshot: ago(3 * time.Hour), State: "ok"},
			{Name: "b", LastSnapshot: ago(9 * 24 * time.Hour), State: "stale"},
			{Name: "c", State: "never"},
			{Name: "d", Locked: true, State: "locked"},
		}}
	o := Build(in)
	if a := item(t, o, "pc:a"); a.State != StateOK || !has(a.Hints, "repo_not_replicated") {
		t.Errorf("a: %+v", a)
	}
	if b := item(t, o, "pc:b"); b.State != StateWarn || !has(b.Hints, "pc_stale") {
		t.Errorf("b: %+v", b)
	}
	if c := item(t, o, "pc:c"); c.State != StateUnprotected {
		t.Errorf("c: %+v", c)
	}
	for _, it := range o.Items {
		if it.Name == "d" {
			t.Errorf("a locked device is not listed")
		}
	}
	// the repository is part of the partner job: replicated
	in.Jobs[0].Folders = append(in.Jobs[0].Folders, "/volume1")
	if a := item(t, Build(in), "pc:a"); has(a.Hints, "repo_not_replicated") || tgt(a, TargetPartner).State == StateNone {
		t.Errorf("a replicated: %+v", a)
	}
}

func TestCloudAndRestoreTest(t *testing.T) {
	in := base()
	in.Cloud = &model.CloudBackupOverview{Enabled: true, Configured: true,
		Settings: &model.CloudBackupSettings{Day: "sun", Sources: []string{"/volume1/Daten"}}, LastRun: &model.CloudBackupRun{End: ago(6 * 24 * time.Hour), OK: true}}
	in.Files = &Files{RestoreTests: []RestoreResult{
		{Job: "nach-nas2", Time: ago(3 * 24 * time.Hour), Result: "ok"},
		{Job: "cloud", Time: ago(2 * 24 * time.Hour), Result: "failed", Error: "wrong password"},
	}}
	o := Build(in)
	d := item(t, o, "share:Daten")
	c := tgt(d, TargetCloud)
	// weekly plan: six days are fine, but the failed restore test turns it red
	if c.State != StateError || c.RestoreTest == nil || c.RestoreTest.Result != "failed" || !has(d.Hints, "restore_test_failed") {
		t.Errorf("cloud: %+v %+v", c, d.Hints)
	}
	if p := tgt(d, TargetPartner); p.State != StateOK || p.RestoreTest == nil {
		t.Errorf("partner: %+v", p)
	}
	in.Files.RestoreTests[1].Result = "ok"
	o = Build(in)
	if c := tgt(item(t, o, "share:Daten"), TargetCloud); c.State != StateOK {
		t.Errorf("weekly plan fresh: %+v", c)
	}
	in.Files.RestoreTests[0].Time = ago(40 * 24 * time.Hour)
	if d := item(t, Build(in), "share:Daten"); !has(d.Hints, "restore_test_old") || tgt(d, TargetPartner).State != StateWarn {
		t.Errorf("old restore test: %+v", d)
	}
	// cloud set up but the card is not enabled: no column
	in.Cloud = &model.CloudBackupOverview{Enabled: false}
	for _, tt := range Build(in).Targets {
		if tt.ID == TargetCloud {
			t.Errorf("disabled cloud backup must not show up")
		}
	}
	// enabled but not set up: column with Configured=false
	in.Cloud = &model.CloudBackupOverview{Enabled: true}
	found := false
	for _, tt := range Build(in).Targets {
		if tt.ID == TargetCloud {
			found = !tt.Configured && tt.State == StateNone
		}
	}
	if !found {
		t.Errorf("cloud not set up should be a column")
	}
}

func TestRetention(t *testing.T) {
	o := Build(base())
	if len(o.Retention) < 2 {
		t.Fatalf("%+v", o.Retention)
	}
	r := o.Retention[0]
	if r.Scope != "btrfs" || r.Hourly != 24 || r.Daily != 14 || r.Weekly != 8 || r.Monthly != 6 || r.Source != "config" {
		t.Errorf("%+v", r)
	}
	if p := o.Retention[1]; p.Scope != "partner" || p.Latest != 10 || p.Annual != 3 || p.Source != "setup" {
		t.Errorf("%+v", p)
	}
	if _, ok := ParseRule("kaputt"); ok {
		t.Errorf("junk rule")
	}
}

func TestHelpers(t *testing.T) {
	if got := normFolder("/volume1/.kopia-stand/Daten"); got != "/volume1/Daten" {
		t.Errorf("%s", got)
	}
	if got := staticPath("/volume1/homes/%U/x"); got != "/volume1/homes" {
		t.Errorf("%s", got)
	}
	if got := staticPath("/volume1/%S"); got != "/volume1" {
		t.Errorf("%s", got)
	}
	if got := subvolumeName("/volume1/docker/paperless", "/volume1"); got != "docker" {
		t.Errorf("%s", got)
	}
	if got := subvolumeName("/volume1/docker/paperless", ""); got != "docker" {
		t.Errorf("%s", got)
	}
	if full, part := coverage("/volume1/Daten2", []string{"/volume1/Daten"}); full || part {
		t.Errorf("prefix without separator must not match")
	}
	if ParseKeep("# x\nKEEP=12 # c\n", 8) != 12 || ParseKeep("KEEP=abc", 8) != 8 || ParseKeep("", 8) != 8 {
		t.Errorf("keep")
	}
	jobs, err := ParseJobs([]byte(`{"jobs":[{"name":"a","from":{"folders":["/x"]},"state":"waiting","last_success":5,"last_run":{"end":7,"rc":1}}]}`))
	if err != nil || len(jobs) != 1 || jobs[0].LastSuccess != 5 || !jobs[0].HasLastRun || jobs[0].LastRunRC != 1 || jobs[0].Folders[0] != "/x" {
		t.Errorf("%+v %v", jobs, err)
	}
	if _, err := ParseJobs([]byte("{")); err == nil {
		t.Errorf("junk")
	}
}

func TestReadFiles(t *testing.T) {
	dir := t.TempDir()
	p := Paths{ConfigState: filepath.Join(dir, "state.json"), ConfigConf: filepath.Join(dir, "c.conf"), KopiaLib: dir}
	f := ReadFiles(p)
	if f.Config == nil || f.Config.Installed || len(f.RestoreTests) != 0 {
		t.Errorf("nothing installed: %+v", f)
	}
	os.WriteFile(p.ConfigState, []byte(`{"start":1,"end":2,"ok":true,"rc":0,"size_b":99,"encrypted":true,"kept":4,"last_ok":2,"error":""}`+"\n"), 0o644)
	os.WriteFile(p.ConfigConf, []byte("KEEP=5\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "nach-x.restore-test.json"), []byte(`{"version":1,"job":"nach-x","time":9,"result":"ok","restored":3}`), 0o644)
	os.WriteFile(filepath.Join(dir, "kaputt.restore-test.json"), []byte(`{`), 0o644)
	f = ReadFiles(p)
	c := f.Config
	if !c.Installed || !c.OK || c.LastOK != 2 || c.Kept != 4 || c.Keep != 5 || !c.Encrypted || c.SizeB != 99 {
		t.Errorf("%+v", c)
	}
	if len(f.RestoreTests) != 1 || f.RestoreTests[0].Job != "nach-x" || f.RestoreTests[0].Time != 9 {
		t.Errorf("%+v", f.RestoreTests)
	}
}

func TestSitesAreSourcesWithKopiaCoverage(t *testing.T) {
	in := base()
	in.Jobs[0].Folders = append(in.Jobs[0].Folders, "/volume1/.kopia-stand/hosting/covered", "/volume1/hosting/half/www")
	in.Snapshots.Groups = append(in.Snapshots.Groups, model.SnapshotGroup{Name: "hosting", Newest: ago(time.Hour), Count: 3})
	in.Sites = []Site{
		{ID: "covered", Name: "Covered site", Dir: "/volume1/hosting/covered", Tenant: "system"},
		{ID: "half", Dir: "/volume1/hosting/half", Tenant: "system"},
		{ID: "bare", Dir: "/volume1/hosting/bare", Tenant: "system"},
		{ID: "kita", Dir: "/volume1/tenants/meier/sites/kita", Tenant: "meier"},
		{ID: "nodir"},
	}
	o := Build(in)
	c := item(t, o, "site:covered")
	if c.Kind != KindSite || c.Name != "Covered site" || c.Path != "/volume1/hosting/covered" || c.Link != "/hosting" ||
		tgt(c, TargetPartner).Job != "nach-nas2" || tgt(c, TargetPartner).Partial || tgt(c, TargetLocal).Method != "btrfs" {
		t.Errorf("covered: %+v", c)
	}
	h := item(t, o, "site:half")
	if p := tgt(h, TargetPartner); !p.Partial || p.State != StateWarn || !has(h.Hints, "partner_partial") {
		t.Errorf("only www is read: %+v", h)
	}
	// nothing covers the folder: unprotected, like a share without a job
	if b := item(t, o, "site:bare"); b.State != StateWarn && b.State != StateUnprotected || tgt(b, TargetPartner).State != StateNone {
		t.Errorf("bare: %+v", b)
	}
	k := item(t, o, "site:kita")
	if k.State != StateUnprotected || !has(k.Hints, "site_tenant") || !has(k.Hints, "not_protected") {
		t.Errorf("tenant site: %+v", k)
	}
	for _, it := range o.Items {
		if it.ID == "site:nodir" {
			t.Error("a site without a folder was listed")
		}
	}
	// the app is off: nothing is added
	in.Sites = nil
	for _, it := range Build(in).Items {
		if it.Kind == KindSite {
			t.Errorf("site item without sites: %+v", it)
		}
	}
}
