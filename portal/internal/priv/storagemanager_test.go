package priv

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nasportal/internal/audit"
	"nasportal/internal/config"
	"nasportal/internal/jobs"
	"nasportal/internal/model"
	"nasportal/internal/storageassist"
)

// Storage assistant 2 over the helper wire. A fake runner answers every
// program; nothing here touches a real disk.

func TestStorageManagerOps(t *testing.T) {
	for op, mut := range map[string]bool{
		"storage_manager.disks": false, "storage_manager.disk_plan": false, "storage_manager.disk_op": true,
		"storage_manager.volume_plan": false, "storage_manager.volume_create": true,
		"storage_manager.replace_plan": false, "storage_manager.replace_prepare": true, "storage_manager.replace": true,
		"storage_manager.shrink_plan": false, "storage_manager.shrink": true} {
		def, ok := adminOps[op]
		if !ok || def.mutating != mut {
			t.Errorf("%s: registered=%v mutating=%v", op, ok, def.mutating)
		}
	}
}

func TestStorageManagerOverHelper(t *testing.T) {
	dir := t.TempDir()
	mounts := filepath.Join(dir, "mounts")
	os.WriteFile(mounts, []byte("/dev/mapper/daten /srv/vol btrfs rw 0 0\n"), 0o644)
	key := filepath.Join(dir, "daten.key")
	os.WriteFile(key, []byte("k"), 0o400)
	cfg := config.Defaults()
	cfg.Admin.AuditLog = filepath.Join(dir, "audit.log")
	cfg.Admin.JobsDir = ""
	cfg.StorageAssist.KeyFile = key
	cfg.StorageAssist.Crypttab = filepath.Join(dir, "crypttab")
	cfg.StorageAssist.BackupTraceDir = dir
	d := NewDirect(cfg)
	f := &saFake{}
	enabled := false
	d.sassist.tweak = func(m *storageassist.Manager) {
		m.S.Enabled = enabled
		m.MountRoots = []string{dir}
		m.Run = f.run
		m.MountsFile = mounts
		m.EvalSymlinks = func(string) (string, error) { return "/srv/vol", nil }
		m.Exec = func(argv ...string) jobs.Runner {
			return func(_ context.Context, emit func(string)) error { return os.ErrInvalid }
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
	vol := StorageOpArgs{Profile: "single", Devices: []string{"/dev/sdb"}, Label: "neu", Mount: filepath.Join(dir, "neu"), Confirm: "/dev/sdb NEW2"}

	// off (default): nothing is read from disks, nothing runs
	refuse := func(label string) {
		t.Helper()
		if _, err := c.StorageDisks(ctx); model.KindOf(err) != model.KindUnavailable {
			t.Errorf("%s disks: %v", label, err)
		}
		if _, err := c.StorageDiskPlan(ctx, StorageOpArgs{Op: "wipe", Device: "/dev/sdb"}); model.KindOf(err) != model.KindUnavailable {
			t.Errorf("%s disk plan: %v", label, err)
		}
		if err := c.StorageDiskOp(ctx, StorageOpArgs{Op: "wipe", Device: "/dev/sdb", Confirm: "/dev/sdb NEW2"}); model.KindOf(err) != model.KindUnavailable {
			t.Errorf("%s disk op: %v", label, err)
		}
		if _, err := c.StorageVolumeCreate(ctx, vol); model.KindOf(err) != model.KindUnavailable {
			t.Errorf("%s volume: %v", label, err)
		}
		if err := c.StorageReplacePrepare(ctx, StorageOpArgs{Device: "/dev/sdb", Confirm: "/dev/sdb NEW2"}); model.KindOf(err) != model.KindUnavailable {
			t.Errorf("%s replace prepare: %v", label, err)
		}
		if _, err := c.StorageReplace(ctx, StorageOpArgs{Device: "/dev/sdb", Confirm: "/dev/sdb NEW2", ConfirmBackup: true}); model.KindOf(err) != model.KindUnavailable {
			t.Errorf("%s replace: %v", label, err)
		}
		if _, err := c.StorageShrink(ctx, StorageOpArgs{Remove: "/dev/mapper/daten2", Confirm: "/dev/sdb NEW2", ConfirmBackup: true}); model.KindOf(err) != model.KindUnavailable {
			t.Errorf("%s shrink: %v", label, err)
		}
	}
	refuse("off")
	if len(f.calls) != 0 {
		t.Fatalf("programs ran while off: %v", f.calls)
	}

	// on
	enabled = true
	d.sassist = storageAssistState{tweak: d.sassist.tweak}
	disks, err := c.StorageDisks(ctx)
	if err != nil || len(disks.Disks) != 2 || !disks.Disks[0].Locked || disks.Disks[1].Locked || disks.Disks[1].Role != model.DiskRoleFree {
		t.Fatalf("%+v %v", disks, err)
	}
	pl, err := c.StorageVolumePlan(ctx, vol)
	if err != nil || !pl.Allowed || pl.Confirm != "/dev/sdb NEW2" {
		t.Fatalf("%+v %v", pl, err)
	}
	// bad input never reaches a program
	for _, dev := range []string{"/dev/sdb;reboot", "sdb", "/dev/sdb1", "/dev/mapper/daten", "--help", "", "/dev/loop0"} {
		if err := c.StorageDiskOp(ctx, StorageOpArgs{Op: "wipe", Device: dev, Confirm: dev + " NEW2"}); model.KindOf(err) != model.KindInvalid {
			t.Errorf("device %q: %v", dev, err)
		}
		v := vol
		v.Devices = []string{dev}
		if _, err := c.StorageVolumeCreate(ctx, v); model.KindOf(err) != model.KindInvalid {
			t.Errorf("volume device %q: %v", dev, err)
		}
	}
	if err := c.StorageDiskOp(ctx, StorageOpArgs{Op: "wipe", Device: "/dev/sda", Confirm: "/dev/sda SYS1"}); model.KindOf(err) != model.KindConflict {
		t.Errorf("system disk: %v", err)
	}
	if err := c.StorageDiskOp(ctx, StorageOpArgs{Op: "gpt", Device: "/dev/sdb", Confirm: "/dev/sdb WRONG"}); model.KindOf(err) != model.KindInvalid {
		t.Errorf("wrong serial: %v", err)
	}
	for _, m := range []string{"/etc", "/srv/../etc", dir + "/a b", dir + "/a;b"} {
		v := vol
		v.Mount = m
		if _, err := c.StorageVolumeCreate(ctx, v); model.KindOf(err) != model.KindInvalid {
			t.Errorf("mount %q: %v", m, err)
		}
	}
	v := vol
	v.Confirm = "/dev/sdb WRONG"
	if _, err := c.StorageVolumeCreate(ctx, v); model.KindOf(err) != model.KindInvalid {
		t.Errorf("volume confirm: %v", err)
	}
	// a single-device healthy volume: replace and shrink are refused
	if _, err := c.StorageReplace(ctx, StorageOpArgs{Device: "/dev/sdb", Confirm: "/dev/sdb NEW2", ConfirmBackup: true}); model.KindOf(err) != model.KindConflict {
		t.Errorf("replace on a healthy volume: %v", err)
	}
	if _, err := c.StorageShrink(ctx, StorageOpArgs{Remove: "/dev/mapper/daten", Confirm: "/dev/sda SYS1", ConfirmBackup: true}); model.KindOf(err) != model.KindConflict {
		t.Errorf("shrink the only device: %v", err)
	}
	if _, err := c.StorageShrink(ctx, StorageOpArgs{Remove: "/dev/mapper/x;rm", Confirm: "x"}); model.KindOf(err) != model.KindInvalid {
		t.Errorf("shrink injection: %v", err)
	}
	for _, ch := range f.changing() {
		t.Errorf("a refused request ran: %s", ch)
	}
	for _, c := range f.calls {
		for _, p := range []string{"mkfs", "wipefs --all", "mount ", "mkdir", "btrfs replace", "btrfs device remove"} {
			if strings.HasPrefix(c, p) {
				t.Errorf("a refused request ran: %s", c)
			}
		}
	}

	// a job starts, runs under the shared lock and ends with the verification error of the fake
	ref, err := c.StorageVolumeCreate(ctx, vol)
	if err != nil || ref.Job == "" {
		// sfdisk of the fake never makes the partition appear: the job fails, starting it works
		t.Fatalf("%+v %v", ref, err)
	}
	if !d.jobs.Wait(ref.Job, 5*time.Second) {
		t.Fatal("job did not end")
	}
	out, _ := d.JobGet(ctx, ref.Job, 0)
	if out.Job.Kind != "storage-volume" || out.Job.State != "failed" || !strings.Contains(out.Job.Error, "did not appear") {
		t.Fatalf("job: %+v", out.Job)
	}
	b, _ := os.ReadFile(cfg.Admin.AuditLog)
	for _, want := range []string{`"action":"storage_manager.disk_op"`, `"action":"storage_manager.volume_create"`, `"action":"storage_manager.replace"`, `"action":"storage_manager.shrink"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("audit log lacks %s", want)
		}
	}
	for _, no := range []string{`"action":"storage_manager.disks"`, `"action":"storage_manager.volume_plan"`, `"action":"storage_manager.disk_plan"`} {
		if strings.Contains(string(b), no) {
			t.Errorf("read operation audited: %s", no)
		}
	}
}
