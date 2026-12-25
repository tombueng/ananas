package backup

import (
	"context"
	"os"
	"testing"
	"time"

	"ananas-chronik/internal/store"
)

func TestParseSizesDone(t *testing.T) {
	g := ParseSizes("/a\t100\t5\t10\n/a\t200\t6\t20\n/a\t50\t1\t15\nmüll\n/b\t-1\t1\t1\n/c\t7\t1\t3\n")
	if len(g) != 2 || g["/a"].Bytes != 200 || g["/a"].Files != 6 || g["/c"].T != 3 {
		t.Fatalf("%+v", g)
	}
	f := ParseDone("10\t/a\t100\t5\t7\n30\t/b\t1\t1\t1\n20\t/a\t120\t6\t8\nkaputt\n5\t/c\tx\t1\t1\n")
	if len(f) != 2 || f[0].Path != "/a" || f[0].TotalB != 120 || f[1].Path != "/b" {
		t.Fatalf("%+v", f)
	}
}

func TestParseTc(t *testing.T) {
	q, ok := parseTc(`[{"kind":"tbf","handle":"8001:","root":true,"refcnt":2,"options":{"rate":2587500,"burst":129375,"lat":300000}}]`)
	if !ok || q.Kind != "tbf" || q.RateBit != 20_700_000 {
		t.Fatalf("%+v %v", q, ok)
	}
	q, ok = parseTc("qdisc tbf 8001: root refcnt 2 rate 20.7Mbit burst 129Kb lat 300ms\n")
	if !ok || q.RateBit != 20_700_000 {
		t.Fatalf("%+v", q)
	}
	q, ok = parseTc("qdisc tbf 8001: root refcnt 2 rate 20700Kbit burst 129Kb lat 300ms")
	if !ok || q.RateBit != 20_700_000 {
		t.Fatalf("%+v", q)
	}
	if q, ok = parseTc(`[{"kind":"noqueue","handle":"0:","root":true,"refcnt":2,"options":{}}]`); !ok || q.Kind != "noqueue" || q.RateBit != 0 {
		t.Fatalf("%+v", q)
	}
	if _, ok = parseTc("Cannot find device"); ok {
		t.Fatal("not tc")
	}
}

// Environment with three sources, interface, throttle and measurements of the tunnel.
func passEnvironment(t *testing.T, tc string) (*probe_, int64) {
	p := newEnvironment(t)
	d := p.service
	os.MkdirAll(p.root+"/sys/class/net/wg-nas2", 0o755)
	os.MkdirAll(p.root+"/etc/default", 0o755)
	os.WriteFile(p.root+"/etc/default/tunnel-drossel", []byte("ANTEIL_TAG=50\nANTEIL_NACHT=50\n"), 0o644)
	d.Tc = func(context.Context, string) (string, error) { return tc, nil }
	os.WriteFile(p.root+"/var/lib/kopia/nach-x.folders", []byte("/volume1/homes\n/volume1/photo\n/volume1/video\n"), 0o644)
	os.WriteFile(p.root+"/var/lib/kopia/nach-x.sizes", []byte(
		"/volume1/.kopia-stand/homes\t100000000000\t10\t1\n/volume1/.kopia-stand/photo\t200000000000\t20\t1\n/volume1/.kopia-stand/video\t300000000000\t30\t1\n"), 0o644)
	now := time.Now().Unix()
	// tunnel: 2 MB/s for 31 minutes, one peak with 2.5 MB/s
	var ps []store.Point
	for k := 0; k <= 30; k++ {
		w := 2e6
		if k == 10 {
			w = 2.5e6
		}
		ps = append(ps, store.Point{Series: "net.wg-nas2.tx", Unit: "B/s", T: now - int64(k)*60, Value: w})
	}
	if err := p.st.Add(ps...); err != nil {
		t.Fatal(err)
	}
	return p, now
}

const tcThrottle = `[{"kind":"tbf","handle":"8001:","root":true,"refcnt":2,"options":{"rate":2587500,"burst":129375,"lat":300000}}]`

func TestPassRunning(t *testing.T) {
	p, now := passEnvironment(t, tcThrottle)
	d := p.service
	start := now - 3600
	d.Systemctl = func(ctx context.Context, args ...string) (string, error) {
		return "Id=kopia-nach-x.service\nActiveState=activating\nSubState=start\nResult=success\nExecMainStartTimestamp=" +
			time.Unix(start, 0).UTC().Format("Mon 2006-01-02 15:04:05 MST") +
			"\n\nId=kopia-nach-x.timer\nActiveState=active\nSubState=waiting\n", nil
	}
	os.WriteFile(p.root+"/var/lib/kopia/nach-x.done", []byte(itoa(now-1800)+"\t/volume1/.kopia-stand/homes\t100000000000\t5000000000\t10\n"), 0o644)
	os.WriteFile(p.root+"/run/kopia/kopia-nach-x.source", []byte("2\t3\t/volume1/.kopia-stand/photo"), 0o644)
	os.WriteFile(p.root+"/run/kopia/kopia-nach-x.run.json", []byte(`{"start":`+itoa(start)+`,"quellen_gesamt":3,"ordner":[],"quellen":[],"aktuell":{"nr":2,"pfad":"/volume1/.kopia-stand/photo","start":`+itoa(now-1800)+`}}`), 0o644)
	os.WriteFile(p.root+"/run/kopia/kopia-nach-x.progress", []byte(" * 0 hashing, 50 hashed (4 GB), 5 cached (46 GB), uploaded 3 GB, estimated 200 GB (25.0%) 1h left"), 0o644)

	a, _ := d.View(context.Background())
	v := a.Jobs[0]
	g := v.Total
	if v.State != "running" || !g.Pass || g.ExpectedB != 600e9 || !g.ExpectedComplete || g.ExpectedSource != "estimated" ||
		g.BackedUpB != 150e9 || g.OpenB != 450e9 || g.Percent == nil || *g.Percent != 25 || g.UploadedB != 8e9 ||
		g.SourcesDone != 1 || g.SourcesTotal != 3 {
		t.Fatalf("%+v", g)
	}
	if g.NewShare == nil || *g.NewShare != 0.05 || g.ToTransferB == nil || *g.ToTransferB != 22_500_000_000 {
		t.Fatalf("share %v to %v", g.NewShare, g.ToTransferB)
	}
	if len(v.Sources) != 3 || v.Sources[0].State != "done" || v.Sources[1].State != "running" || v.Sources[2].State != "open" ||
		v.Sources[2].SizeB == nil || *v.Sources[2].SizeB != 300e9 || *v.Sources[1].Percent != 25 || v.Sources[0].Source != "homes" {
		t.Fatalf("%+v", v.Sources)
	}
	tp := v.Rate
	if tp == nil || tp.MeanBps == nil || *tp.MeanBps != int64(8e9)/3600 || tp.CurrentBps == nil || *tp.CurrentBps != 2_000_000 ||
		tp.PeakBps == nil || *tp.PeakBps != 2_500_000 || tp.RemainingSRough == nil || *tp.RemainingSRough != 22_500_000_000/(int64(8e9)/3600) {
		t.Fatalf("Tempo %+v", tp)
	}
	b := v.Bandwidth
	if b == nil || !b.Present || !b.Known || b.ThrottleBitS == nil || *b.ThrottleBitS != 20_700_000 || b.SharePercent != 50 ||
		b.LineBitS != 41_400_000 || b.Priority.Kind != "none" || b.Priority.Qdisc != "tbf" || b.Schedule.NightFrom != 1 {
		t.Fatalf("Bandbreite %+v", b)
	}
	// ANTEIL_TAG = ANTEIL_NACHT: a single value over the 24 h
	if len(b.LimitHistory) != 1 || b.LimitHistory[0][1] != 20_700_000 {
		t.Fatalf("Grenzverlauf %v", b.LimitHistory)
	}
	tv := v.RateHistory
	if tv == nil || len(tv.Points) < 6 || tv.Step != 300 {
		t.Fatalf("Verlauf %+v", tv)
	}
}

func TestLimitHistory(t *testing.T) {
	z := Schedule{ShareDay: 50, ShareNight: 80, NightFrom: 1, NightTo: 6}
	now := time.Date(2026, 12, 1, 10, 30, 0, 0, time.Local)
	g := z.limitHistory(now, 40_000_000)
	// since yesterday 10:30: day, 1 o'clock night, 6 o'clock day
	if len(g) != 3 || g[0][1] != 20_000_000 || g[1][1] != 32_000_000 || g[2][1] != 20_000_000 ||
		time.Unix(g[1][0], 0).Hour() != 1 || time.Unix(g[2][0], 0).Hour() != 6 {
		t.Fatalf("%v", g)
	}
}

func TestPassPausedAndLan(t *testing.T) {
	p, now := passEnvironment(t, `[{"kind":"noqueue","handle":"0:","root":true,"refcnt":2,"options":{}}]`)
	d := p.service
	d.Systemctl = func(ctx context.Context, args ...string) (string, error) {
		return "Id=kopia-nach-x.service\nActiveState=inactive\nSubState=dead\nResult=success\n\n" +
			"Id=kopia-nach-x.timer\nActiveState=active\nSubState=waiting\n\n" +
			"Id=tunnel-drossel@wg-nas2.timer\nActiveState=active\nSubState=waiting\n", nil
	}
	pause := now - 120
	runs := `{"start":` + itoa(now-3600) + `,"ende":` + itoa(pause) + `,"rc":1,"quellen":[` +
		`{"pfad":"/volume1/.kopia-stand/homes","gelesen_b":5000000000,"unveraendert_b":95000000000,"hochgeladen_b":4000000000,"dateien":9,"sekunden":60},` +
		`{"pfad":"/volume1/.kopia-stand/photo","gelesen_b":10000000000,"unveraendert_b":20000000000,"hochgeladen_b":8000000000,"dateien":3,"sekunden":5,"done":false}]}` + "\n"
	os.WriteFile(p.root+"/var/lib/kopia/nach-x.runs", []byte(runs), 0o644)
	os.WriteFile(p.root+"/var/lib/kopia/nach-x.paused", []byte(itoa(pause)+"\n"), 0o644)
	os.WriteFile(p.root+"/var/lib/kopia/nach-x.done", []byte(itoa(now-1800)+"\t/volume1/.kopia-stand/homes\t100000000000\t4000000000\t9\n"), 0o644)

	a, _ := d.View(context.Background())
	v := a.Jobs[0]
	g := v.Total
	if v.State != "paused" || !g.Pass || g.BackedUpB != 130e9 || g.OpenB != 470e9 || g.UploadedB != 12e9 ||
		g.ToTransferB == nil || *g.ToTransferB != 18_800_000_000 {
		t.Fatalf("%+v", g)
	}
	if len(v.Sources) != 3 || v.Sources[1].State != "halted" || v.Sources[1].BackedUpB != 30e9 {
		t.Fatalf("%+v", v.Sources)
	}
	tp := v.Rate
	// the run took 3480 s; 12 GB transferred
	if tp == nil || tp.ActiveS != 3480 || tp.MeanBps == nil || *tp.MeanBps != int64(12e9)/3480 || tp.CurrentAsOf != pause {
		t.Fatalf("Tempo %+v", tp)
	}
	// unthrottled because the throttle timer runs: remote station in the same LAN
	b := v.Bandwidth
	if b == nil || !b.Known || b.ThrottleBitS != nil || b.UnthrottledReason != "lan" || b.Priority.Kind != "none" {
		t.Fatalf("Bandbreite %+v", b)
	}
	if v.RateHistory == nil || len(v.RateHistory.Points) == 0 {
		t.Fatalf("history missing: %+v", v.RateHistory)
	}
}

// Without the new files and without a tunnel everything stays as it was, nothing is invented.
func TestPassAgeJob(t *testing.T) {
	p := newEnvironment(t)
	a, _ := p.service.View(context.Background())
	v := a.Jobs[0]
	if v.Total.Pass || v.Total.Percent != nil || v.Total.ToTransferB != nil || len(v.Sources) != 0 || (v.Rate != nil && v.Rate.MeanBps != nil) {
		t.Fatalf("%+v %+v", v.Total, v.Rate)
	}
	if v.Bandwidth == nil || v.Bandwidth.Present || v.Bandwidth.Priority.Kind != "unknown" {
		t.Fatalf("%+v", v.Bandwidth)
	}
	// only sizes, nothing backed up yet: size known, no pass
	os.WriteFile(p.root+"/var/lib/kopia/nach-x.folders", []byte("/volume1/a\n/volume1/b\n"), 0o644)
	os.WriteFile(p.root+"/var/lib/kopia/nach-x.sizes", []byte("/volume1/a\t10\t1\t5\n"), 0o644)
	a, _ = p.service.View(context.Background())
	g := a.Jobs[0].Total
	if g.Pass || g.ExpectedB != 10 || g.ExpectedComplete || g.SourcesTotal != 2 || g.Percent != nil {
		t.Fatalf("%+v", g)
	}
}

// First backup, resumed first source: "uploaded/total" of the running source is tiny (most was
// already uploaded), but must not be extrapolated to the further, entirely new sources.
func TestPassFirstBackupWithoutFinishedSources(t *testing.T) {
	p, now := passEnvironment(t, tcThrottle)
	d := p.service
	start := now - 3600
	d.Systemctl = func(ctx context.Context, args ...string) (string, error) {
		return "Id=kopia-nach-x.service\nActiveState=activating\nSubState=start\nResult=success\nExecMainStartTimestamp=" +
			time.Unix(start, 0).UTC().Format("Mon 2006-01-02 15:04:05 MST") +
			"\n\nId=kopia-nach-x.timer\nActiveState=active\nSubState=waiting\n", nil
	}
	os.WriteFile(p.root+"/run/kopia/kopia-nach-x.source", []byte("1\t3\t/volume1/.kopia-stand/homes"), 0o644)
	os.WriteFile(p.root+"/run/kopia/kopia-nach-x.run.json", []byte(`{"start":`+itoa(start)+`,"quellen_gesamt":3,"ordner":[],"quellen":[],"aktuell":{"nr":1,"pfad":"/volume1/.kopia-stand/homes","start":`+itoa(start)+`}}`), 0o644)
	os.WriteFile(p.root+"/run/kopia/kopia-nach-x.progress", []byte(" * 0 hashing, 50 hashed (14 GB), 500 cached (200 GB), uploaded 4 GB, estimated 259 GB (82.9%) 6m left"), 0o644)
	os.Remove(p.root + "/var/lib/kopia/nach-x.done")
	a, _ := d.View(context.Background())
	g := a.Jobs[0].Total
	if g.NewShare == nil || *g.NewShare != 1 || !g.NewShareAssumed || g.ToTransferB == nil || *g.ToTransferB != g.OpenB {
		t.Fatalf("share %v assumed %v to %v open %d", g.NewShare, g.NewShareAssumed, g.ToTransferB, g.OpenB)
	}
}

// The readers accept old German file names and JSON keys: same scenario as TestPassPausedAndLan.
func TestOldFileNamesAndKeys(t *testing.T) {
	p, now := passEnvironment(t, `[{"kind":"noqueue","handle":"0:","root":true,"refcnt":2,"options":{}}]`)
	d := p.service
	d.Systemctl = func(ctx context.Context, args ...string) (string, error) {
		return "Id=kopia-nach-x.service\nActiveState=inactive\nSubState=dead\nResult=success\n\n" +
			"Id=kopia-nach-x.timer\nActiveState=active\nSubState=waiting\n", nil
	}
	pause := now - 120
	runs := `{"start":` + itoa(now-3600) + `,"ende":` + itoa(pause) + `,"rc":1,"quellen":[` +
		`{"pfad":"/volume1/.kopia-stand/homes","gelesen_b":5000000000,"unveraendert_b":95000000000,"hochgeladen_b":4000000000,"dateien":9,"sekunden":60},` +
		`{"pfad":"/volume1/.kopia-stand/photo","gelesen_b":10000000000,"unveraendert_b":20000000000,"hochgeladen_b":8000000000,"dateien":3,"sekunden":5,"fertig":false}]}` + "\n"
	lib := p.root + "/var/lib/kopia/nach-x."
	for suffix, content := range map[string]string{
		"laeufe":   runs,
		"pausiert": itoa(pause) + "\n",
		"fertig":   itoa(now-1800) + "\t/volume1/.kopia-stand/homes\t100000000000\t4000000000\t9\n",
	} {
		os.WriteFile(lib+suffix, []byte(content), 0o644)
	}
	os.Remove(lib + "runs")
	os.Remove(lib + "paused")
	os.Remove(lib + "done")
	os.WriteFile(p.root+"/run/kopia/kopia-nach-x.lauf.json", []byte(`{"start":`+itoa(now-100)+`,"quellen_gesamt":3,"ordner":[],"quellen":[],"aktuell":{"nr":2,"pfad":"/volume1/.kopia-stand/photo","start":`+itoa(now-50)+`}}`), 0o644)
	a, _ := d.View(context.Background())
	v := a.Jobs[0]
	if v.State != "paused" || v.PausedSince != pause || !v.Total.Pass || v.Total.BackedUpB != 130e9 {
		t.Fatalf("%s %d %+v", v.State, v.PausedSince, v.Total)
	}
	if v.LastRun == nil || v.LastRun.RC != 1 || v.Days[30].Runs != 1 {
		t.Fatalf("old .laeufe with old keys not read: %+v", v.LastRun)
	}
	if _, ok := d.runState("nach-x"); !ok {
		t.Fatal("old lauf.json with old keys not read")
	}
}
