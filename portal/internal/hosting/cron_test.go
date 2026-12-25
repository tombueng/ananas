package hosting

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"nasportal/internal/model"
)

func at(s string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04", s, time.UTC)
	if err != nil {
		panic(err)
	}
	return t
}

func TestParseScheduleAndMatches(t *testing.T) {
	cases := []struct {
		spec string
		when string
		want bool
	}{
		{"* * * * *", "2026-12-03 10:17", true},
		{"*/15 * * * *", "2026-12-03 10:30", true},
		{"*/15 * * * *", "2026-12-03 10:31", false},
		{"0 3 * * *", "2026-12-03 03:00", true},
		{"0 3 * * *", "2026-12-03 03:01", false},
		{"@daily", "2026-12-03 00:00", true},
		{"@hourly", "2026-12-03 07:00", true},
		{"@hourly", "2026-12-03 07:05", false},
		{"@weekly", "2026-12-06 00:00", true},  // a Sunday
		{"@weekly", "2026-12-07 00:00", false}, // a Monday
		{"@monthly", "2026-12-01 00:00", true},
		{"@yearly", "2026-01-01 00:00", true},
		{"30 4 1,15 * *", "2026-12-15 04:30", true},
		{"30 4 1,15 * *", "2026-12-14 04:30", false},
		{"0 9-17/2 * * 1-5", "2026-12-03 11:00", true}, // Thursday
		{"0 9-17/2 * * 1-5", "2026-12-03 10:00", false},
		{"0 9-17/2 * * 1-5", "2026-12-05 11:00", false}, // Saturday
		{"0 0 * * 7", "2026-12-06 00:00", true},         // 7 is Sunday
		{"0 0 13 * 5", "2026-12-04 00:00", true},        // day of month or day of week when both are set: a Friday
		{"0 0 13 * 5", "2026-12-13 00:00", true},        // the 13th
		{"0 0 13 * 5", "2026-12-14 00:00", false},
		{"5/20 * * * *", "2026-12-03 10:45", true},
		{"5/20 * * * *", "2026-12-03 10:25", true},
		{"5/20 * * * *", "2026-12-03 10:26", false},
	}
	for _, c := range cases {
		sc, err := ParseSchedule(c.spec)
		if err != nil {
			t.Errorf("%q: %v", c.spec, err)
			continue
		}
		if got := sc.Matches(at(c.when)); got != c.want {
			t.Errorf("%q at %s = %v, want %v", c.spec, c.when, got, c.want)
		}
	}
	for _, bad := range []string{"", "* * * *", "* * * * * *", "60 * * * *", "* 24 * * *", "* * 0 * *", "* * 32 * *", "* * * 13 *", "* * * * 8",
		"*/0 * * * *", "a * * * *", "5-1 * * * *", "@reboot", "@sometimes", "1,,2 * * * *", "*/x * * * *", "mon * * * *", "* * * jan *"} {
		if _, err := ParseSchedule(bad); model.KindOf(err) != model.KindInvalid {
			t.Errorf("%q should be invalid, got %v", bad, err)
		}
	}
}

func TestNormalizeCronValidation(t *testing.T) {
	ok := []CronJob{{Schedule: "*/5 * * * *", Command: "php artisan schedule:run", Enabled: true}, {Schedule: "@daily", Command: "echo hi", TimeoutSeconds: 3600}}
	got, err := NormalizeCron(ok)
	if err != nil || len(got) != 2 || got[0].ID == "" || got[0].ID == got[1].ID {
		t.Fatalf("%v %+v", err, got)
	}
	// IDs stay when they are given
	keep, _ := NormalizeCron([]CronJob{{ID: "abc123", Schedule: "@daily", Command: "x"}})
	if keep[0].ID != "abc123" {
		t.Errorf("id changed: %+v", keep)
	}
	long := strings.Repeat("x", MaxCronCommand)
	if _, err := NormalizeCron([]CronJob{{Schedule: "@daily", Command: long}}); err != nil {
		t.Errorf("500 characters are fine: %v", err)
	}
	bad := map[string]CronJob{
		"501 characters": {Schedule: "@daily", Command: long + "x"},
		"empty command":  {Schedule: "@daily", Command: "  "},
		"newline":        {Schedule: "@daily", Command: "a\nb"},
		"control":        {Schedule: "@daily", Command: "a\x00b"},
		"bad schedule":   {Schedule: "every day", Command: "x"},
		"timeout low":    {Schedule: "@daily", Command: "x", TimeoutSeconds: 1},
		"timeout 1h+":    {Schedule: "@daily", Command: "x", TimeoutSeconds: 3601},
		"bad id":         {ID: "../x", Schedule: "@daily", Command: "x"},
	}
	for name, j := range bad {
		if _, err := NormalizeCron([]CronJob{j}); model.KindOf(err) != model.KindInvalid {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := NormalizeCron([]CronJob{{ID: "dup", Schedule: "@daily", Command: "x"}, {ID: "dup", Schedule: "@daily", Command: "y"}}); err == nil {
		t.Error("duplicate IDs accepted")
	}
	many := make([]CronJob, MaxCronJobs+1)
	for i := range many {
		many[i] = CronJob{Schedule: "@daily", Command: "x"}
	}
	if _, err := NormalizeCron(many); err == nil {
		t.Error("too many jobs accepted")
	}
	if (CronJob{}).Timeout() != 5*time.Minute || (CronJob{TimeoutSeconds: 3600}).Timeout() != time.Hour {
		t.Error("timeouts")
	}
}

// cronRig has a running PHP site "shop" and a static site "blog" of tenant meier.
func cronRig(t *testing.T) *rig {
	t.Helper()
	r := newRig(t)
	r.must(anna, create("blog", "static"))
	r.must(anna, create("shop", "php"))
	return r
}

func setCron(t *testing.T, r *rig, a model.Actor, id string, jobs ...CronJob) []CronJob {
	t.Helper()
	r.must(a, Request{Action: ActSettings, ID: id, Cron: &jobs})
	return r.site(id).Cron
}

func TestCronSettingsAreSavedWithoutRestart(t *testing.T) {
	r := cronRig(t)
	before := len(r.eng.CallLog())
	jobs := setCron(t, r, anna, "blog", CronJob{Schedule: "*/5 * * * *", Command: "echo hi", Enabled: true})
	if len(jobs) != 1 || jobs[0].ID == "" || !jobs[0].Enabled {
		t.Fatalf("%+v", jobs)
	}
	for _, c := range r.eng.CallLog()[before:] {
		if strings.HasPrefix(c, "up ") || strings.HasPrefix(c, "down ") {
			t.Errorf("cron change touched the containers: %s", c)
		}
	}
	if _, err := r.do(anna, Request{Action: ActSettings, ID: "blog", Cron: &[]CronJob{{Schedule: "nonsense", Command: "x"}}}); model.KindOf(err) != model.KindInvalid {
		t.Errorf("invalid schedule: %v", err)
	}
	if got := r.site("blog").Cron; !reflect.DeepEqual(got, jobs) {
		t.Errorf("a refused change altered the jobs: %+v", got)
	}
}

func TestRunCronExecutesInTheContainerNotOnTheHost(t *testing.T) {
	r := cronRig(t)
	jobs := setCron(t, r, anna, "blog", CronJob{Schedule: "@daily", Command: "echo 'a b' > /tmp/x; ls", Enabled: true, TimeoutSeconds: 120})
	r.eng.ExecHook = func(context.Context, string, []string) (ExecResult, error) {
		return ExecResult{Output: "line1\nline2\n"}, nil
	}
	out := r.must(anna, Request{Action: ActCronRun, ID: "blog", Job: jobs[0].ID})
	if len(r.eng.Execs) != 1 {
		t.Fatalf("execs: %+v", r.eng.Execs)
	}
	e := r.eng.Execs[0]
	if e.Container != "ws-blog-a" {
		t.Errorf("container %q", e.Container)
	}
	// the command is one argument of busybox "timeout ... sh -c": no host shell is involved
	want := []string{"timeout", "-k", "10", "120", "sh", "-c", "echo 'a b' > /tmp/x; ls"}
	if !reflect.DeepEqual(e.Argv, want) {
		t.Errorf("argv %v", e.Argv)
	}
	if !strings.Contains(out, "line2") {
		t.Errorf("job log: %s", out)
	}
	runs, err := r.svc.CronRuns(context.Background(), anna, "blog")
	if err != nil || len(runs) != 1 || runs[0].Status != CronOK || runs[0].Trigger != "manual" || !reflect.DeepEqual(runs[0].Output, []string{"line1", "line2"}) {
		t.Errorf("%v %+v", err, runs)
	}
	// PHP: the command runs in the php-fpm container
	pj := setCron(t, r, anna, "shop", CronJob{Schedule: "@hourly", Command: "php -v", Enabled: true})
	r.must(anna, Request{Action: ActCronRun, ID: "shop", Job: pj[0].ID})
	if got := r.eng.Execs[len(r.eng.Execs)-1].Container; got != "ws-shop-a-php" {
		t.Errorf("php container %q", got)
	}
}

func TestRunCronFailureAndTimeout(t *testing.T) {
	r := cronRig(t)
	j := setCron(t, r, anna, "blog", CronJob{Schedule: "@daily", Command: "false", Enabled: true, TimeoutSeconds: 30})[0]
	run := func() (string, CronRun) {
		_, err := r.do(anna, Request{Action: ActCronRun, ID: "blog", Job: j.ID})
		if err == nil {
			t.Error("a failing command ends the job with an error")
		}
		runs, _ := r.svc.CronRuns(context.Background(), anna, "blog")
		return fmt.Sprint(err), runs[0]
	}
	r.eng.ExecHook = func(context.Context, string, []string) (ExecResult, error) {
		return ExecResult{Output: "boom\n", ExitCode: 3}, nil
	}
	if msg, rec := run(); rec.Status != CronFailed || rec.ExitCode != 3 || !strings.Contains(msg, "exit code 3") {
		t.Errorf("%s %+v", msg, rec)
	}
	// busybox timeout answers 124; with -k after the grace period 137
	for _, code := range []int{124, 137} {
		r.eng.ExecHook = func(context.Context, string, []string) (ExecResult, error) {
			return ExecResult{Output: "slow\n", ExitCode: code}, nil
		}
		if _, rec := run(); rec.Status != CronTimeout {
			t.Errorf("exit %d: %+v", code, rec)
		}
	}
	// docker itself says no (container gone)
	r.eng.ExecHook = func(context.Context, string, []string) (ExecResult, error) {
		return ExecResult{}, model.Errorf(model.KindUnavailable, "no such container")
	}
	if _, rec := run(); rec.Status != CronError || !strings.Contains(rec.Error, "no such container") {
		t.Errorf("%+v", rec)
	}
	// the outer deadline ends a run whose command ignores the signals
	r.eng.ExecHook = func(ctx context.Context, _ string, _ []string) (ExecResult, error) {
		return ExecResult{}, context.DeadlineExceeded
	}
	if _, rec := run(); rec.Status != CronTimeout {
		t.Errorf("%+v", rec)
	}
}

func TestCronKeepsLast50LinesAnd20Runs(t *testing.T) {
	r := cronRig(t)
	j := setCron(t, r, anna, "blog", CronJob{Schedule: "@daily", Command: "x", Enabled: true})[0]
	var big strings.Builder
	for i := 1; i <= 120; i++ {
		fmt.Fprintf(&big, "line %d\n", i)
	}
	n := 0
	r.eng.ExecHook = func(context.Context, string, []string) (ExecResult, error) {
		n++
		return ExecResult{Output: big.String()}, nil
	}
	for i := 0; i < CronRunsKept+7; i++ {
		r.must(anna, Request{Action: ActCronRun, ID: "blog", Job: j.ID})
		r.svc.now() // no-op, keeps the clock honest
		time.Sleep(time.Millisecond)
	}
	runs, _ := r.svc.CronRuns(context.Background(), anna, "blog")
	if len(runs) != CronRunsKept {
		t.Fatalf("runs kept: %d", len(runs))
	}
	out := runs[0].Output
	if len(out) != CronLinesKept || out[0] != "line 71" || out[len(out)-1] != "line 120" {
		t.Errorf("lines: %d %q..%q", len(out), out[0], out[len(out)-1])
	}
	long := strings.Repeat("y", 1000)
	r.eng.ExecHook = func(context.Context, string, []string) (ExecResult, error) { return ExecResult{Output: long}, nil }
	r.must(anna, Request{Action: ActCronRun, ID: "blog", Job: j.ID})
	runs, _ = r.svc.CronRuns(context.Background(), anna, "blog")
	if len([]rune(runs[0].Output[0])) > cronLineMax+1 {
		t.Errorf("a line was not cut: %d", len(runs[0].Output[0]))
	}
}

func TestCronNoDoubleRun(t *testing.T) {
	r := cronRig(t)
	j := setCron(t, r, anna, "blog", CronJob{Schedule: "* * * * *", Command: "sleep 100", Enabled: true})[0]
	release := make(chan struct{})
	started := make(chan struct{}, 2)
	r.eng.ExecHook = func(context.Context, string, []string) (ExecResult, error) {
		started <- struct{}{}
		<-release
		return ExecResult{Output: "done"}, nil
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = r.svc.RunCron(context.Background(), func(string) {}, "blog", j.ID, "schedule")
	}()
	<-started
	// the second attempt while the first runs is skipped, many times, as one record
	for i := 0; i < 3; i++ {
		err := r.svc.RunCron(context.Background(), func(string) {}, "blog", j.ID, "schedule")
		if model.KindOf(err) != model.KindBusy {
			t.Errorf("second run: %v", err)
		}
	}
	if len(r.eng.Execs) != 1 {
		t.Errorf("the command ran %d times", len(r.eng.Execs))
	}
	// a manual run is refused by the job lock of the plan only; RunCron itself says busy as well
	close(release)
	wg.Wait()
	runs, _ := r.svc.CronRuns(context.Background(), anna, "blog")
	skipped := 0
	for _, x := range runs {
		if x.Status == CronSkipped {
			skipped++
			if x.Count != 3 {
				t.Errorf("skipped count %d", x.Count)
			}
		}
	}
	if skipped != 1 || len(runs) != 2 {
		t.Errorf("records: %+v", runs)
	}
	// after the first run ended the next one starts again
	r.eng.ExecHook = nil
	if err := r.svc.RunCron(context.Background(), func(string) {}, "blog", j.ID, "schedule"); err != nil {
		t.Errorf("run after the lock was released: %v", err)
	}
}

func TestCronDueAndTick(t *testing.T) {
	r := cronRig(t)
	setCron(t, r, anna, "blog",
		CronJob{ID: "every5", Schedule: "*/5 * * * *", Command: "a", Enabled: true},
		CronJob{ID: "off", Schedule: "* * * * *", Command: "b", Enabled: false},
		CronJob{ID: "nightly", Schedule: "30 3 * * *", Command: "c", Enabled: true})
	due := func(s string) []string {
		var ids []string
		for _, d := range r.svc.CronDue(at(s)) {
			ids = append(ids, d.Site+"/"+d.Job)
		}
		return ids
	}
	if got := due("2026-12-03 10:05"); !reflect.DeepEqual(got, []string{"blog/every5"}) {
		t.Errorf("10:05 %v", got)
	}
	if got := due("2026-12-03 10:06"); len(got) != 0 {
		t.Errorf("10:06 %v", got)
	}
	// the same minute again does not run twice
	if got := due("2026-12-03 10:06"); len(got) != 0 {
		t.Errorf("again %v", got)
	}
	// a late tick looks at the minutes in between and finds the run once
	if got := due("2026-12-03 10:11"); !reflect.DeepEqual(got, []string{"blog/every5"}) {
		t.Errorf("late tick %v", got)
	}
	if got := due("2026-12-03 03:30"); len(got) != 0 { // the clock went back: nothing to catch up
		t.Logf("clock jump: %v", got)
	}
	// a stopped site does not run
	r.must(anna, Request{Action: ActStop, ID: "blog"})
	if got := due("2026-12-03 10:15"); len(got) != 0 {
		t.Errorf("stopped: %v", got)
	}
	r.must(anna, Request{Action: ActStart, ID: "blog"})
	// CronTick runs in the background and records
	r.svc.cron.mu.Lock()
	r.svc.cron.last = time.Time{}
	r.svc.cron.mu.Unlock()
	if n := r.svc.CronTick(context.Background(), at("2026-12-03 10:20")); n != 1 {
		t.Fatalf("started %d", n)
	}
	r.svc.CronWait()
	runs, _ := r.svc.CronRuns(context.Background(), anna, "blog")
	if len(runs) != 1 || runs[0].Trigger != "schedule" || runs[0].Job != "every5" {
		t.Errorf("%+v", runs)
	}
}

func TestCronIsolationBetweenTenants(t *testing.T) {
	r := cronRig(t)
	j := setCron(t, r, anna, "blog", CronJob{Schedule: "@daily", Command: "x", Enabled: true})[0]
	ctx := context.Background()
	for name, who := range map[string]model.Actor{"hans": hans, "sysadmin in another tenant": {User: "admin", Tenant: "huber", ActingAs: "admin"}} {
		if _, err := r.do(who, Request{Action: ActSettings, ID: "blog", Cron: &[]CronJob{{Schedule: "@daily", Command: "evil"}}}); model.KindOf(err) != model.KindNotFound {
			t.Errorf("%s changes cron: %v", name, err)
		}
		if _, err := r.do(who, Request{Action: ActCronRun, ID: "blog", Job: j.ID}); model.KindOf(err) != model.KindNotFound {
			t.Errorf("%s runs cron: %v", name, err)
		}
		if _, err := r.svc.CronRuns(ctx, who, "blog"); model.KindOf(err) != model.KindNotFound {
			t.Errorf("%s reads runs: %v", name, err)
		}
	}
	// without the permission: denied; with it: allowed
	if _, err := r.do(cora, Request{Action: ActCronRun, ID: "blog", Job: j.ID}); model.KindOf(err) != model.KindDenied {
		t.Errorf("cora: %v", err)
	}
	r.must(ben, Request{Action: ActCronRun, ID: "blog", Job: j.ID})
	if len(r.eng.Execs) != 1 {
		t.Errorf("execs: %d", len(r.eng.Execs))
	}
	// an unknown job
	if _, err := r.do(anna, Request{Action: ActCronRun, ID: "blog", Job: "nope1234"}); model.KindOf(err) != model.KindNotFound {
		t.Errorf("unknown job: %v", err)
	}
}

func TestCronRunNeedsRunningSiteAndHistoryPersists(t *testing.T) {
	r := cronRig(t)
	dir := filepath.Join(r.dir, "cron")
	r.svc.CronDir = dir
	j := setCron(t, r, anna, "blog", CronJob{Schedule: "@daily", Command: "x", Enabled: true})[0]
	r.must(anna, Request{Action: ActCronRun, ID: "blog", Job: j.ID})
	r.must(anna, Request{Action: ActStop, ID: "blog"})
	if _, err := r.do(anna, Request{Action: ActCronRun, ID: "blog", Job: j.ID}); model.KindOf(err) != model.KindBusy {
		t.Errorf("stopped site: %v", err)
	}
	// a second service on the same folders reads the history
	other := &Service{Config: r.svc.Config, Store: r.svc.Store, Engine: r.svc.Engine, Gateway: r.svc.Gateway, Host: r.svc.Host, Auth: r.svc.Auth}
	runs, err := other.CronRuns(context.Background(), anna, "blog")
	if err != nil || len(runs) != 1 || runs[0].Status != CronOK {
		t.Errorf("%v %+v", err, runs)
	}
	// deleting the site removes the history
	r.must(anna, Request{Action: ActDelete, ID: "blog", Confirm: "blog"})
	if m, _ := filepath.Glob(filepath.Join(dir, "*.json")); len(m) != 0 {
		t.Errorf("history left: %v", m)
	}
}
