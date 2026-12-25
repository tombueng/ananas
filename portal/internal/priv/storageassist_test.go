package priv

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"nasportal/internal/audit"
	"nasportal/internal/config"
	"nasportal/internal/jobs"
	"nasportal/internal/model"
	"nasportal/internal/storageassist"
)

const saLsblk = `{"blockdevices":[
 {"name":"/dev/sda","type":"disk","size":4000787030016,"serial":"SYS1","tran":"sata","rm":false,"ro":false,"hotplug":false,"pttype":"gpt","mountpoints":[null],
  "children":[{"name":"/dev/sda2","type":"part","size":3932000000000,"fstype":"crypto_LUKS","partlabel":"daten","uuid":"u-daten","mountpoints":[null],
   "children":[{"name":"/dev/mapper/daten","type":"crypt","size":3931983000000,"fstype":"btrfs","mountpoints":["/srv/vol"]}]}]},
 {"name":"/dev/sdb","type":"disk","size":4000787030016,"serial":"NEW2","tran":"sata","rm":"0","ro":"0","hotplug":"0","mountpoints":[null]}
]}`

type saFake struct {
	mu          sync.Mutex
	calls       []string
	lsblk, show string // override the answers when set
}

func (f *saFake) run(_ context.Context, _ string, name string, args ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	line := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, line)
	switch {
	case strings.HasPrefix(line, "lsblk"):
		if f.lsblk != "" {
			return f.lsblk, nil
		}
		return saLsblk, nil
	case strings.HasPrefix(line, "btrfs filesystem show"):
		if f.show != "" {
			return f.show, nil
		}
		return "Label: 'daten'  uuid: aa\n\tTotal devices 1 FS bytes used 1000000000\n\tdevid    1 size 3931983000000 used 1000000000 path /dev/mapper/daten\n", nil
	case strings.HasPrefix(line, "btrfs filesystem df"):
		return "Data, single: total=2000000000, used=1000000000\nSystem, DUP: total=33554432, used=16384\nMetadata, DUP: total=1000000000, used=100000000\n", nil
	case strings.HasPrefix(line, "btrfs balance status"):
		return "No balance found on '/srv/vol'\n", nil
	}
	return "", nil
}

func (f *saFake) changing() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var r []string
	for _, c := range f.calls {
		for _, p := range []string{"sfdisk", "cryptsetup", "btrfs device add", "btrfs balance start", "btrfs balance cancel", "smartctl"} {
			if strings.HasPrefix(c, p) {
				r = append(r, c)
			}
		}
	}
	return r
}

func TestStorageAssistOverHelper(t *testing.T) {
	for op, mut := range map[string]bool{"storage_assist.status": false, "storage_assist.plan": false, "storage_assist.smart_test": true,
		"storage_assist.prepare": true, "storage_assist.add": true, "storage_assist.balance": true, "storage_assist.cancel": true} {
		def, ok := adminOps[op]
		if !ok || def.mutating != mut {
			t.Fatalf("%s: registered=%v mutating=%v", op, ok, def.mutating)
		}
	}
	dir := t.TempDir()
	mounts := filepath.Join(dir, "mounts")
	os.WriteFile(mounts, []byte("/dev/mapper/daten /srv/vol btrfs rw 0 0\n"), 0o644)
	key := filepath.Join(dir, "daten.key")
	os.WriteFile(key, []byte("k"), 0o400)
	trace := filepath.Join(dir, "kopia")
	os.MkdirAll(trace, 0o755)
	os.WriteFile(filepath.Join(trace, "nas2.ok"), nil, 0o644)

	cfg := config.Defaults()
	cfg.Admin.AuditLog = filepath.Join(dir, "audit.log")
	cfg.Admin.JobsDir = ""
	cfg.StorageAssist.KeyFile = key
	cfg.StorageAssist.Crypttab = filepath.Join(dir, "crypttab")
	cfg.StorageAssist.BackupTraceDir = trace
	d := NewDirect(cfg)
	f := &saFake{}
	enabled := false
	d.sassist.tweak = func(m *storageassist.Manager) {
		m.S.Enabled = enabled
		m.Run = f.run
		m.MountsFile = mounts
		m.EvalSymlinks = func(string) (string, error) { return "/srv/vol", nil }
		m.Smart = func(context.Context, string) (model.SMART, error) { return model.SMART{}, os.ErrNotExist }
		m.Exec = func(argv ...string) jobs.Runner {
			return func(_ context.Context, emit func(string)) error {
				emit("$ " + strings.Join(argv, " "))
				return os.ErrInvalid
			}
		}
	}
	sock := filepath.Join(dir, "h.sock")
	ln, _, err := Listen(sock, "")
	if err != nil {
		t.Fatal(err)
	}
	go (&Server{Backend: d, AllowGID: os.Getgid(), Audit: &audit.Log{Path: cfg.Admin.AuditLog}}).Serve(ln)
	defer ln.Close()
	c := Client{Socket: sock}
	ctx := WithActor(context.Background(), model.Actor{User: "alice", IP: "192.168.1.30"})

	// off (default): reads work, every step is refused, no program runs
	st, err := c.StorageAssistStatus(ctx)
	if err != nil || st.Enabled || st.Stage != model.StageDisabled || len(st.Candidates) != 0 {
		t.Fatalf("%+v %v", st, err)
	}
	conf := "/dev/sdb NEW2"
	if err := c.StorageAssistPrepare(ctx, "/dev/sdb", conf); model.KindOf(err) != model.KindUnavailable {
		t.Fatalf("prepare while off: %v", err)
	}
	if _, err := c.StorageAssistBalance(ctx, "/dev/sdb", conf, true); model.KindOf(err) != model.KindUnavailable {
		t.Fatalf("balance while off: %v", err)
	}
	if err := c.StorageAssistCancel(ctx); model.KindOf(err) != model.KindUnavailable {
		t.Fatalf("cancel while off: %v", err)
	}
	if ch := f.changing(); len(ch) != 0 {
		t.Fatalf("programs ran while off: %v", ch)
	}

	// on: a fresh helper (the settings are read once)
	enabled = true
	d.sassist = storageAssistState{tweak: d.sassist.tweak}
	st, err = c.StorageAssistStatus(ctx)
	if err != nil || st.Stage != model.StageReadyPrepare || len(st.Candidates) != 2 {
		t.Fatalf("%+v %v", st, err)
	}
	pl, err := c.StorageAssistPlan(ctx, "/dev/sdb")
	if err != nil || !pl.Allowed || pl.Confirm != conf {
		t.Fatalf("%+v %v", pl, err)
	}
	// bad input never reaches a program
	for _, dev := range []string{"/dev/sdb;reboot", "sdb", "/dev/sdb1", "/dev/mapper/daten", "--help", ""} {
		if err := c.StorageAssistPrepare(ctx, dev, dev+" NEW2"); model.KindOf(err) != model.KindInvalid {
			t.Errorf("device %q: %v", dev, err)
		}
	}
	if err := c.StorageAssistPrepare(ctx, "/dev/sdb", "/dev/sdb WRONG"); model.KindOf(err) != model.KindInvalid {
		t.Errorf("wrong serial: %v", err)
	}
	if err := c.StorageAssistPrepare(ctx, "/dev/sda", "/dev/sda SYS1"); model.KindOf(err) != model.KindConflict {
		t.Errorf("system disk: %v", err)
	}
	if err := c.StorageAssistSmartTest(ctx, "/dev/sda"); model.KindOf(err) != model.KindConflict {
		t.Errorf("smart on the system disk: %v", err)
	}
	if ch := f.changing(); len(ch) != 0 {
		t.Fatalf("refused requests ran programs: %v", ch)
	}
	// the volume is single and the disk is not prepared: no device add, no balance
	if err := c.StorageAssistAdd(ctx, "/dev/sdb", conf, true); model.KindOf(err) != model.KindConflict {
		t.Errorf("add unprepared: %v", err)
	}
	if _, err := c.StorageAssistBalance(ctx, "/dev/sdb", conf, true); model.KindOf(err) != model.KindConflict {
		t.Errorf("balance unprepared: %v", err)
	}
	if ch := f.changing(); len(ch) != 0 {
		t.Fatalf("programs ran: %v", ch)
	}
	// a short self-test of the usable disk is allowed
	if err := c.StorageAssistSmartTest(ctx, "/dev/sdb"); err != nil {
		t.Fatal(err)
	}
	if ch := f.changing(); len(ch) != 1 || ch[0] != "smartctl -t short /dev/sdb" {
		t.Fatalf("smart: %v", ch)
	}
	// audit: refused and accepted steps are written, reads are not
	b, _ := os.ReadFile(cfg.Admin.AuditLog)
	for _, want := range []string{`"action":"storage_assist.prepare"`, `"action":"storage_assist.balance"`, `"action":"storage_assist.smart_test"`, `"action":"storage_assist.cancel"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("audit log lacks %s:\n%s", want, b)
		}
	}
	if strings.Contains(string(b), `"action":"storage_assist.status"`) || strings.Contains(string(b), `"action":"storage_assist.plan"`) {
		t.Error("read operation audited")
	}
}

// the balance is a job of the helper: it starts, reports and ends
func TestStorageAssistBalanceJob(t *testing.T) {
	dir := t.TempDir()
	mounts := filepath.Join(dir, "mounts")
	os.WriteFile(mounts, []byte("/dev/mapper/daten /srv/vol btrfs rw 0 0\n"), 0o644)
	key := filepath.Join(dir, "daten.key")
	os.WriteFile(key, []byte("k"), 0o400)
	trace := filepath.Join(dir, "kopia")
	os.MkdirAll(trace, 0o755)
	os.WriteFile(filepath.Join(trace, "nas2.ok"), nil, 0o644)
	cfg := config.Defaults()
	cfg.Admin.AuditLog = filepath.Join(dir, "audit.log")
	cfg.Admin.JobsDir = ""
	cfg.StorageAssist.Enabled = true
	cfg.StorageAssist.KeyFile = key
	cfg.StorageAssist.BackupTraceDir = trace
	d := NewDirect(cfg)
	f := &saFake{
		lsblk: strings.Replace(saLsblk, `"mountpoints":[null]}
]}`, `"mountpoints":[null],"children":[{"name":"/dev/sdb1","type":"part","size":4000000000000,"fstype":"crypto_LUKS","partlabel":"daten2","uuid":"u2","mountpoints":[null],
  "children":[{"name":"/dev/mapper/daten2","type":"crypt","size":3999990000000,"mountpoints":[null]}]}]}
]}`, 1),
		show: "Label: 'daten'  uuid: aa\n\tTotal devices 2 FS bytes used 1000000000\n\tdevid    1 size 3931983000000 used 1000000000 path /dev/mapper/daten\n\tdevid    2 size 3999990000000 used 0 path /dev/mapper/daten2\n"}
	var argv []string
	d.sassist.tweak = func(m *storageassist.Manager) {
		m.Run = f.run
		m.MountsFile = mounts
		m.EvalSymlinks = func(string) (string, error) { return "/srv/vol", nil }
		m.Exec = func(a ...string) jobs.Runner {
			argv = a
			return func(_ context.Context, emit func(string)) error { emit("$ " + strings.Join(a, " ")); return nil }
		}
	}
	ctx := WithActor(context.Background(), model.Actor{User: "alice"})
	// the volume stays single-profile in the fake, so the job ends with the verification error
	ref, err := d.StorageAssistBalance(ctx, "/dev/sdb", "/dev/sdb NEW2", true)
	if err != nil || ref.Job == "" {
		t.Fatalf("%+v %v", ref, err)
	}
	if !d.jobs.Wait(ref.Job, 5*time.Second) {
		t.Fatal("job did not end")
	}
	out, _ := d.JobGet(ctx, ref.Job, 0)
	if out.Job.Kind != "storage-balance" || out.Job.State != "failed" || !strings.Contains(out.Job.Error, "not RAID1") {
		t.Fatalf("job: %+v", out.Job)
	}
	if strings.Join(argv, " ") != "btrfs balance start -dconvert=raid1 -mconvert=raid1 /srv/vol" {
		t.Errorf("argv: %v", argv)
	}
	if st, _ := d.StorageAssistStatus(ctx); st.Job != ref.Job {
		t.Errorf("status job %q", st.Job)
	}
}
