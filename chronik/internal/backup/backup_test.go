package backup

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"ananas-chronik/internal/config"
	"ananas-chronik/internal/store"
)

func TestParseProgress(t *testing.T) {
	f, ok := ParseProgress(" | 1 hashing, 5138 hashed (95 GB), 13206 cached (112.9 GB), uploaded 94.8 GB, estimated 258.9 GB (80.3%) 5h13m26s left\n")
	if !ok || f.Files != 5138 || f.ReadB != 95e9 || f.FilesUnchanged != 13206 || f.UnchangedB != 112_900_000_000 ||
		f.UploadedB != 94_800_000_000 || f.TotalB != 258_900_000_000 || f.Percent != 80.3 {
		t.Fatalf("%+v %v", f, ok)
	}
	f, ok = ParseProgress(" * 0 hashing, 3690 hashed (46.7 GB), 66395 cached (134.7 GB), uploaded 41.6 GB, estimating...")
	if !ok || f.TotalB != 0 || f.ReadB != 46_700_000_000 {
		t.Fatalf("%+v %v", f, ok)
	}
	if f, _ = ParseProgress("x hashed (1 KiB), 0 cached (0 B), uploaded 2 MiB"); f.UploadedB != 0 {
		// a line without a number before "hashed" does not match
		t.Fatalf("%+v", f)
	}
	f, ok = ParseProgress("1 hashed (1 KiB), 0 cached (0 B), uploaded 2 MiB")
	if !ok || f.ReadB != 1024 || f.UploadedB != 2<<20 {
		t.Fatalf("%+v %v", f, ok)
	}
	if _, ok = ParseProgress("Snapshotting x ..."); ok {
		t.Fatal("not a progress line")
	}
}

func TestHistoryRuns(t *testing.T) {
	z := " * 0 hashing, 10 hashed (1 GB), 5 cached (2 GB), uploaded 900 MB, estimated 3 GB (100%) 0s left"
	text := "1000\t/a\t" + z + "\n1010\t/b\t" + z + "\n2000\t/a\t" + z + "\nkaputt\n" + "200000\t/a\t" + z + "\n"
	ls := HistoryRuns(text)
	if len(ls) != 3 || len(ls[0].Sources) != 2 || ls[0].End != 1010 || ls[1].Start != 2000 {
		t.Fatalf("%+v", ls)
	}
	if g, u, h := ls[0].Sums(); g != 2e9 || u != 4e9 || h != 1_800_000_000 {
		t.Fatal(g, u, h)
	}
}

func TestParseRuns(t *testing.T) {
	ls := ParseRuns(`{"start":5,"ende":9,"rc":0,"quellen":[]}` + "\nmüll\n" + `{"start":1,"ende":3,"rc":1,"quellen":[{"pfad":"/x","done":false}]}` + "\n{}\n")
	if len(ls) != 2 || ls[0].End != 3 || ls[0].Sources[0].Done == nil || *ls[0].Sources[0].Done {
		t.Fatalf("%+v", ls)
	}
}

// ---- end to end with the real kopia-run and a stand-in for kopia

const script = "../../../melder/packaging/kopia-lauf"

type probe_ struct {
	t       *testing.T
	root    string
	bin     string
	service *Service
	st      *store.Store
	state   string
}

func newEnvironment(t *testing.T) *probe_ {
	t.Helper()
	for _, p := range []string{"script", "stdbuf", "awk", "paste"} {
		if _, err := exec.LookPath(p); err != nil {
			t.Skipf("%s is missing", p)
		}
	}
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	os.MkdirAll(bin, 0o755)
	fake, _ := filepath.Abs("../../testdata/kopia-fake")
	os.Symlink(fake, bin+"/kopia")
	for _, d := range []string{"/run/kopia", "/var/lib/kopia", "/etc/systemd/system"} {
		os.MkdirAll(root+d, 0o755)
	}
	os.WriteFile(root+"/etc/systemd/system/kopia-nach-x.service", []byte("[Unit]\nDescription=Sicherung nach-x (Kopia nach 10.213.218.2)\n"), 0o644)
	st, err := store.Open(filepath.Join(root, "c.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	cfg := config.Standard()
	cfg.Targets["10.213.218.2"] = "nas2 (Remote)"
	p := &probe_{t: t, root: root, bin: bin, st: st, state: "inactive"}
	p.service = &Service{Store: st, Cfg: cfg, Root: root, Host: "nas1", Systemctl: func(ctx context.Context, args ...string) (string, error) {
		begin := time.Now().UTC().Add(-5 * time.Second).Format("Mon 2006-01-02 15:04:05 MST")
		a, s := "inactive", "dead"
		if p.state == "running" {
			a, s = "activating", "start"
		}
		return "Id=kopia-nach-x.service\nActiveState=" + a + "\nSubState=" + s + "\nResult=success\nExecMainStartTimestamp=" + begin +
			"\n\nId=kopia-nach-x.timer\nActiveState=active\nSubState=waiting\nNextElapseUSecRealtime=Wed 2030-01-02 01:36:45 UTC\n", nil
	}}
	return p
}

func (p *probe_) runState(extra []string, sources ...string) *exec.Cmd {
	c := exec.Command("sh", append([]string{script, "nach-x"}, sources...)...)
	c.Env = append(os.Environ(), "PATH="+p.bin+":"+os.Getenv("PATH"),
		"KOPIA_LAUF_RUN="+p.root+"/run/kopia", "KOPIA_LAUF_LIB="+p.root+"/var/lib/kopia")
	c.Env = append(c.Env, extra...)
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return c
}

func wait(t *testing.T, was string, f func() bool) {
	t.Helper()
	for i := 0; i < 150; i++ {
		if f() {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("timeout: %s", was)
}

func TestRunAndView(t *testing.T) {
	p := newEnvironment(t)
	os.WriteFile(p.root+"/var/lib/kopia/nach-x.folders", []byte("/volume1/homes\n/volume1/photo\n"), 0o644)

	// before the first run
	a, err := p.service.View(context.Background())
	if err != nil || len(a.Jobs) != 1 {
		t.Fatalf("%v %+v", err, a)
	}
	v := a.Jobs[0]
	if v.State != "never" || !v.FirstBackup || v.Destination.Name != "nas2 (Remote)" || v.From.Host != "nas1" ||
		len(v.From.Folders) != 2 || v.Next == 0 || len(v.Days) != 31 {
		t.Fatalf("%+v", v)
	}

	// a run, halted in the second source
	c := p.runState([]string{"FAKE_HALT=2", "FAKE_MARKE=" + p.root + "/marke"},
		"/volume1/.kopia-stand/homes", "/volume1/.kopia-stand/photo")
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	p.state = "running"
	lj := p.root + "/run/kopia/kopia-nach-x.run.json"
	wait(t, "second source", func() bool {
		b, _ := os.ReadFile(lj)
		_, e := os.Stat(p.root + "/run/kopia/kopia-nach-x.progress")
		return strings.Contains(string(b), `"nr":2`) && e == nil
	})
	a, _ = p.service.View(context.Background())
	v = a.Jobs[0]
	if v.State != "running" || v.Current == nil || v.Current.SourceNo != 2 || v.Current.Sources != 2 || v.Current.Source != "photo" ||
		v.Current.ReadB != 10_000_000 || v.Current.UploadedB != 9_500_000 || len(v.FinishedSources) != 1 ||
		v.FinishedSources[0].Source != "homes" || v.FinishedSources[0].ReadB != 640_000_000 || v.Begin == 0 {
		t.Fatalf("%+v %+v", v, v.Current)
	}
	if v.Total.ProcessedB != 640_000_000+1_500_000_000+10_000_000+1_000_000_000 || v.Total.UploadedB != 637_200_000+9_500_000 {
		t.Fatalf("Gesamt %+v", v.Total)
	}
	if v.From.Folders[0] != "/volume1/homes" {
		t.Fatalf("Ordner %v", v.From.Folders)
	}

	// the service is stopped (SIGTERM to the whole group like systemd does)
	syscall.Kill(-c.Process.Pid, syscall.SIGTERM)
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		syscall.Kill(-c.Process.Pid, syscall.SIGKILL)
		t.Fatal("kopia-run does not end")
	}
	p.state = "inactive"
	if _, err := os.Stat(lj); err == nil {
		t.Error("run.json stays after the run")
	}
	b, _ := os.ReadFile(p.root + "/var/lib/kopia/nach-x.runs")
	ls := ParseRuns(string(b))
	if len(ls) != 1 || ls[0].RC != 1 || len(ls[0].Sources) != 2 || ls[0].Sources[1].Done == nil || *ls[0].Sources[1].Done {
		t.Fatalf("aborted run not recorded: %s", b)
	}
	a, _ = p.service.View(context.Background())
	v = a.Jobs[0]
	if v.State != "error" || v.LastRun == nil || v.LastRun.RC != 1 || !v.FirstBackup || v.Current != nil ||
		v.Days[30].Runs != 1 || v.Days[30].Errors != 1 || v.Days[30].UploadedB != 637_200_000+9_500_000 {
		t.Fatalf("%+v", v)
	}

	// successful run (the job sets the marker .ok)
	c = p.runState(nil, "/volume1/.kopia-stand/homes", "/volume1/.kopia-stand/photo")
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	os.WriteFile(p.root+"/var/lib/kopia/nach-x.ok", nil, 0o644)
	a, _ = p.service.View(context.Background())
	v = a.Jobs[0]
	if v.State != "waiting" || v.FirstBackup || v.LastRun.RC != 0 || v.Total.ExpectedB != 2*(640_000_000+1_500_000_000) ||
		v.Days[30].Runs != 2 || v.LastSuccess == 0 {
		t.Fatalf("%+v", v)
	}
	// the series for the chart
	_, m, _ := p.st.Points([]string{"backup.nach-x.new_b", "backup.nach-x.uploaded_b", "backup.nach-x.total_b", "backup.nach-x.duration_s"},
		time.Now().Unix()-3600, time.Now().Unix()+3600, 900)
	var new float64
	for _, w := range m["backup.nach-x.new_b"] {
		new += w.Mean
	}
	if len(m["backup.nach-x.total_b"]) == 0 || new == 0 {
		t.Fatalf("series missing: %v", m)
	}
	// reading again must not duplicate
	p.service.Collect()
	p.service.Collect()
	es, _ := p.st.Events("backup.run", 0, 1<<40, 100)
	if len(es) != 2 {
		t.Fatalf("%d runs stored", len(es))
	}
}

// Output, return value and .verlauf/.history stay unchanged.
func TestKopiaRunUnchanged(t *testing.T) {
	old, _ := filepath.Abs("../../testdata/kopia-lauf.0.1.14")
	runState := func(script string) (string, int, string) {
		p := newEnvironment(t)
		os.WriteFile(p.root+"/var/lib/kopia/nach-x.ok", nil, 0o644) // follow-up run: .verlauf is written
		c := p.runState([]string{"FAKE_FAIL=3"}, "/s/a", "/s/b", "/s/c")
		c.Args[1] = script
		out, err := c.Output()
		rc := 0
		if ee, ok := err.(*exec.ExitError); ok {
			rc = ee.ExitCode()
		}
		// the older script writes .verlauf, the current one .history
		v, _ := os.ReadFile(p.root + "/var/lib/kopia/nach-x.history")
		if len(v) == 0 {
			v, _ = os.ReadFile(p.root + "/var/lib/kopia/nach-x.verlauf")
		}
		var s []string
		for _, z := range strings.Split(string(v), "\n") {
			if i := strings.Index(z, "\t"); i >= 0 {
				s = append(s, z[i+1:])
			}
		}
		for _, n := range []string{"progress", "fortschritt", "source", "quelle"} {
			if _, err := os.Stat(p.root + "/run/kopia/kopia-nach-x." + n); err == nil {
				t.Error(n + " stays behind")
			}
		}
		return string(out), rc, strings.Join(s, "\n")
	}
	o1, rc1, v1 := runState(old)
	o2, rc2, v2 := runState(script)
	if o1 != o2 || rc1 != rc2 || v1 != v2 || rc1 != 1 || !strings.Contains(v1, "/s/b") {
		t.Fatalf("Unterschied:\nalt  rc=%d\n%s\n%s\nneu  rc=%d\n%s\n%s", rc1, o1, v1, rc2, o2, v2)
	}
}

func TestRate(t *testing.T) {
	f := Progress{ReadB: 600e6, UnchangedB: 100e6, UploadedB: 500e6, TotalB: 1000e6}
	ps := []probe{{asOf: 1000, read: 0, up: 0}, {asOf: 1600, read: 600e6, up: 500e6}}
	bps, remaining, read := rate(f, 1600, 0, ps)
	if bps != 833333 || remaining != 300 || read != 1e6 { // 300 MB open at 1 MB/s
		t.Fatalf("%d %d %d", bps, remaining, read)
	}
	if bps, remaining, _ = rate(f, 1600, 0, ps[1:]); bps != 0 || remaining != 0 {
		t.Fatal("one sample is not enough")
	}
	if bps, _, _ = rate(f, 1600, 1000, nil); bps == 0 {
		t.Fatal("start of the source known")
	}
	// only skipped files were seen in the window: measurement since the start of the source
	still := []probe{{asOf: 1000, read: 600e6, up: 500e6}, {asOf: 1600, read: 600e6, up: 500e6}}
	if _, remaining, _ = rate(f, 1600, 1000, still); remaining != 300 {
		t.Fatalf("fallback to the start of the source: %d", remaining)
	}
	// without an estimate of Kopia (no total size): rate yes, remaining time no
	f.TotalB = 0
	if bps, remaining, _ = rate(f, 1600, 0, ps); bps == 0 || remaining != 0 {
		t.Fatalf("%d %d", bps, remaining)
	}
}

// Kopia's "left" is missing or useless: rate and remaining time come from the samples.
func TestViewRateWithoutLeft(t *testing.T) {
	p := newEnvironment(t)
	d := p.service
	d.Systemctl = func(ctx context.Context, args ...string) (string, error) {
		return "Id=kopia-nach-x.service\nActiveState=activating\nSubState=start\nResult=success\nExecMainStartTimestamp=" +
			time.Now().UTC().Add(-time.Hour).Format("Mon 2006-01-02 15:04:05 MST") +
			"\n\nId=kopia-nach-x.timer\nActiveState=active\nSubState=waiting\n", nil
	}
	start := time.Now().Add(-time.Hour).Unix()
	runs := `{"start":` + strconv.FormatInt(start-7200, 10) + `,"ende":` + strconv.FormatInt(start-3600, 10) + `,"rc":0,"quellen":[{"pfad":"/volume1/a","gelesen_b":1000000000,"unveraendert_b":3000000000,"hochgeladen_b":1,"dateien":1,"sekunden":1}]}` + "\n"
	os.WriteFile(p.root+"/var/lib/kopia/nach-x.runs", []byte(runs), 0o644)
	os.WriteFile(p.root+"/run/kopia/kopia-nach-x.source", []byte("1\t1\t/volume1/a"), 0o644)
	lj := `{"start":` + strconv.FormatInt(start, 10) + `,"quellen_gesamt":1,"ordner":["/volume1/a"],"quellen":[],"aktuell":{"nr":1,"pfad":"/volume1/a","start":` + strconv.FormatInt(start, 10) + `}}`
	os.WriteFile(p.root+"/run/kopia/kopia-nach-x.run.json", []byte(lj), 0o644)
	write := func(row string, age time.Duration) {
		f := p.root + "/run/kopia/kopia-nach-x.progress"
		os.WriteFile(f, []byte(row), 0o644)
		z := time.Now().Add(-age)
		os.Chtimes(f, z, z)
	}
	write(" * 0 hashing, 10 hashed (100 MB), 5 cached (500 MB), uploaded 90 MB, estimated 4 GB (15.0%)", 31*time.Minute)
	d.measureProgress("nach-x")
	write(" * 0 hashing, 50 hashed (1.2 GB), 5 cached (500 MB), uploaded 1.1 GB, estimated 4 GB (42.5%)", 0)
	a, _ := d.View(context.Background())
	v := a.Jobs[0]
	if v.Current == nil || v.Current.RateBps == 0 || v.Current.RemainingS == 0 {
		t.Fatalf("rate/remaining time missing: %+v", v.Current)
	}
	// 1.1 GB read in 31 min, 2.3 GB open: just over 65 min
	if r := v.Current.RemainingS; r < 3500 || r > 4400 {
		t.Fatalf("remaining time of the source %d s", r)
	}
	if v.Total.ExpectedB != 4_000_000_000 || v.Total.RemainingS < v.Current.RemainingS {
		t.Fatalf("Gesamt %+v", v.Total)
	}
}

func TestPaused(t *testing.T) {
	p := newEnvironment(t)
	d := p.service
	os.WriteFile(p.root+"/var/lib/kopia/nach-x.folders", []byte("/volume1/homes\n/volume1/photo\n"), 0o644)
	now := time.Now().Unix()
	runs := `{"start":1000,"ende":2000,"rc":0,"quellen":[{"pfad":"a","gelesen_b":10,"unveraendert_b":3000,"hochgeladen_b":1,"dateien":1,"sekunden":1}]}` + "\n" +
		`{"start":` + strconv.FormatInt(now-3600, 10) + `,"ende":` + strconv.FormatInt(now-5, 10) + `,"rc":1,"quellen":[` +
		`{"pfad":"/volume1/.kopia-stand/homes","gelesen_b":640000000,"unveraendert_b":1,"hochgeladen_b":600000000,"dateien":9,"sekunden":60},` +
		`{"pfad":"/volume1/.kopia-stand/photo","gelesen_b":10000000,"unveraendert_b":2,"hochgeladen_b":9000000,"dateien":3,"sekunden":5,"done":false}]}` + "\n"
	os.WriteFile(p.root+"/var/lib/kopia/nach-x.runs", []byte(runs), 0o644)
	os.WriteFile(p.root+"/var/lib/kopia/nach-x.paused", []byte(strconv.FormatInt(now-60, 10)+"\n"), 0o644)
	a, _ := d.View(context.Background())
	v := a.Jobs[0]
	if v.State != "paused" || v.PausedSince != now-60 || v.Next != 0 || v.Begin != now-3600 {
		t.Fatalf("%+v", v)
	}
	if v.Current == nil || v.Current.Source != "photo" || v.Current.SourceNo != 2 || v.Current.Sources != 2 ||
		v.Current.ReadB != 10_000_000 || v.Current.RateBps != 0 || v.Current.RemainingS != 0 {
		t.Fatalf("aktuell %+v", v.Current)
	}
	if len(v.FinishedSources) != 1 || v.FinishedSources[0].Source != "homes" || v.Total.UploadedB != 609_000_000 {
		t.Fatalf("%+v %+v", v.FinishedSources, v.Total)
	}
	if v.LastRun == nil || v.LastRun.RC != 1 {
		t.Fatalf("%+v", v.LastRun)
	}
	// unreadable content: modification time; normal again after resuming
	os.WriteFile(p.root+"/var/lib/kopia/nach-x.paused", []byte("?"), 0o644)
	if s := d.pausedSince("nach-x"); s < now-5 || s > now+5 {
		t.Fatalf("modification time: %d", s)
	}
	os.Remove(p.root + "/var/lib/kopia/nach-x.paused")
	a, _ = d.View(context.Background())
	if v = a.Jobs[0]; v.State == "paused" || v.PausedSince != 0 || v.Current != nil {
		t.Fatalf("%+v", v)
	}
}

func TestDisplayPath(t *testing.T) {
	if got := displayPath("/volume1/.kopia-stand/homes", nil); got != "/volume1/homes" {
		t.Fatal(got)
	}
	if got := displayPath("/volume1/.kopia-stand/homes", []string{"/srv/x/homes"}); got != "/srv/x/homes" {
		t.Fatal(got)
	}
	if got := displayPath("/volume1/photo", nil); got != "/volume1/photo" {
		t.Fatal(got)
	}
}

func TestHistoryOnceAdopted(t *testing.T) {
	p := newEnvironment(t)
	z := " * 0 hashing, 10 hashed (1 GB), 5 cached (2 GB), uploaded 900 MB, estimated 3 GB (100%) 0s left"
	now := time.Now().Unix()
	os.WriteFile(p.root+"/var/lib/kopia/nach-x.history", []byte(itoa(now-90000)+"\t/a\t"+z+"\n"+itoa(now-3600)+"\t/a\t"+z+"\n"), 0o644)
	p.service.Collect()
	p.service.Collect()
	es, _ := p.st.Events("backup.run", 0, 1<<40, 10)
	if len(es) != 2 {
		t.Fatalf("%d runs from the history", len(es))
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
