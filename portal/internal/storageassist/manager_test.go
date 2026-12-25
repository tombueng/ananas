package storageassist

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"nasportal/internal/jobs"
	"nasportal/internal/model"
)

// ---- a fake system: nothing here touches a real disk ----

const lsblkSystemOnly = `{"blockdevices":[
 {"name":"/dev/sda","type":"disk","size":4000787030016,"model":"Samsung SSD 870","serial":"SYS1","tran":"sata","rm":false,"ro":false,"hotplug":false,"fstype":null,"pttype":"gpt","mountpoints":[null],
  "children":[
   {"name":"/dev/sda1","type":"part","size":68719476736,"fstype":"crypto_LUKS","partlabel":"system","uuid":"u-sys","mountpoints":[null],
    "children":[{"name":"/dev/mapper/system","type":"crypt","size":68702699520,"fstype":"ext4","mountpoints":["/"]}]},
   {"name":"/dev/sda2","type":"part","size":3932000000000,"fstype":"crypto_LUKS","partlabel":"daten","uuid":"u-daten","mountpoints":[null],
    "children":[{"name":"/dev/mapper/daten","type":"crypt","size":3931983000000,"fstype":"btrfs","mountpoints":["/srv/dev-disk-by-uuid-X"]}]}]},
 {"name":"/dev/sdb","type":"disk","size":4000787030016,"model":"Samsung SSD 870","serial":"NEW2","tran":"sata","rm":"0","ro":"0","hotplug":"0","fstype":null,"pttype":null,"mountpoints":[null]},
 {"name":"/dev/sdc","type":"disk","size":16000000000,"model":"USB Stick","serial":"USB3","tran":"usb","rm":"1","ro":"0","hotplug":"1","fstype":null,"pttype":null,"mountpoints":[null]},
 {"name":"/dev/sr0","type":"rom","size":1073741312,"serial":null,"mountpoints":[null]}
]}`

const showOne = `Label: 'daten'  uuid: 11111111-2222-3333-4444-555555555555
	Total devices 1 FS bytes used 1000000000000
	devid    1 size 3931983000000 used 1010000000000 path /dev/mapper/daten
`

const showTwo = `Label: 'daten'  uuid: 11111111-2222-3333-4444-555555555555
	Total devices 2 FS bytes used 1000000000000
	devid    1 size 3931983000000 used 1010000000000 path /dev/mapper/daten
	devid    2 size 3999000000000 used 10000000000 path /dev/mapper/daten2
`

const dfSingle = `Data, single: total=1010000000000, used=1000000000000
System, DUP: total=33554432, used=262144
Metadata, DUP: total=20000000000, used=10000000000
GlobalReserve, single: total=536870912, used=0
`

const dfRaid1 = `Data, RAID1: total=1010000000000, used=1000000000000
System, RAID1: total=33554432, used=262144
Metadata, RAID1: total=20000000000, used=10000000000
GlobalReserve, single: total=536870912, used=0
`

const statsClean = `[/dev/mapper/daten].write_io_errs    0
[/dev/mapper/daten].read_io_errs     0
[/dev/mapper/daten].flush_io_errs    0
[/dev/mapper/daten].corruption_errs  0
[/dev/mapper/daten].generation_errs  0
`

const luksDump2 = "LUKS header information\nKeyslots:\n  0: luks2\n\tKey: 512 bits\n  1: luks2\n\tKey: 512 bits\nTokens:\nDigests:\n  0: pbkdf2\n"

type fake struct {
	mu     sync.Mutex
	calls  []string
	lsblk  string
	show   string
	df     string
	stats  string
	bal    string
	dump   string
	failOn string // prefix of a call that fails
}

func newFake() *fake {
	return &fake{lsblk: lsblkSystemOnly, show: showOne, df: dfSingle, stats: statsClean, bal: "No balance found on '/srv/dev-disk-by-uuid-X'\n", dump: luksDump2}
}

func (f *fake) run(_ context.Context, stdin string, name string, args ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	line := name + " " + strings.Join(args, " ")
	if stdin != "" {
		line += " <<" + strings.ReplaceAll(strings.TrimSpace(stdin), "\n", "|")
	}
	f.calls = append(f.calls, line)
	if f.failOn != "" && strings.HasPrefix(line, f.failOn) {
		return "boom", errors.New(name + ": boom")
	}
	switch {
	case strings.HasPrefix(line, "lsblk "):
		return f.lsblk, nil
	case strings.HasPrefix(line, "btrfs filesystem show"):
		return f.show, nil
	case strings.HasPrefix(line, "btrfs filesystem df"):
		return f.df, nil
	case strings.HasPrefix(line, "btrfs device stats"):
		return f.stats, nil
	case strings.HasPrefix(line, "btrfs balance status"):
		return f.bal, nil
	case strings.HasPrefix(line, "cryptsetup luksDump"):
		return f.dump, nil
	}
	return "", nil
}

// destructive lists the calls that would change a disk or the volume.
func (f *fake) destructive() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var r []string
	for _, c := range f.calls {
		for _, p := range []string{"sfdisk", "cryptsetup luksFormat", "cryptsetup open", "btrfs device add", "btrfs balance start", "btrfs balance resume", "btrfs balance cancel", "smartctl"} {
			if strings.HasPrefix(c, p) {
				r = append(r, c)
			}
		}
	}
	return r
}

type fileInfo struct {
	fs.FileInfo
	mode os.FileMode
	size int64
	mod  time.Time
}

func (i fileInfo) Mode() os.FileMode  { return i.mode }
func (i fileInfo) Size() int64        { return i.size }
func (i fileInfo) ModTime() time.Time { return i.mod }

var epoch = time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)

func newManager(t *testing.T, f *fake) *Manager {
	t.Helper()
	dir := t.TempDir()
	mounts := filepath.Join(dir, "mounts")
	os.WriteFile(mounts, []byte("/dev/mapper/system / ext4 rw 0 0\n/dev/mapper/daten /srv/dev-disk-by-uuid-X btrfs rw,relatime 0 0\n"), 0o644)
	crypttab := filepath.Join(dir, "crypttab")
	os.WriteFile(crypttab, []byte("# <name> <device> <key> <options>\nsystem UUID=u-sys none luks,discard,initramfs\ndaten UUID=u-daten /etc/luks-keys/daten.key luks,discard\n"), 0o644)
	trace := filepath.Join(dir, "kopia")
	os.MkdirAll(trace, 0o755)
	tf := filepath.Join(trace, "nas2.ok")
	os.WriteFile(tf, nil, 0o644)
	os.Chtimes(tf, epoch.Add(-3*time.Hour), epoch.Add(-3*time.Hour))
	key := filepath.Join(dir, "daten.key")
	os.WriteFile(key, []byte("0123456789"), 0o400)
	return &Manager{
		S: Settings{Enabled: true, Mount: "/volume1", KeyFile: key, Mapper: "daten2", Crypttab: crypttab,
			Transports: []string{"sata", "ata", "nvme"}, MaxBackupAge: 24 * time.Hour, TraceDir: trace},
		Run: f.run,
		Smart: func(context.Context, string) (model.SMART, error) {
			return model.SMART{Available: true, Passed: ptr(true)}, nil
		},
		MountsFile:   mounts,
		Now:          func() time.Time { return epoch },
		EvalSymlinks: func(string) (string, error) { return "/srv/dev-disk-by-uuid-X", nil },
		PollEvery:    5 * time.Millisecond,
	}
}

func ptr[T any](v T) *T { return &v }

func codes(fs []model.PlanFinding) string {
	var c []string
	for _, f := range fs {
		c = append(c, f.Code)
	}
	return strings.Join(c, ",")
}

// ---- parsers ----

func TestParsers(t *testing.T) {
	s, err := ParseFSShow(showTwo)
	if err != nil || s.UUID != "11111111-2222-3333-4444-555555555555" || s.Label != "daten" || s.TotalDevices != 2 || len(s.Devices) != 2 ||
		s.Devices[1].Path != "/dev/mapper/daten2" || s.Devices[1].Size != 3999000000000 || s.Used != 1000000000000 {
		t.Fatalf("show: %+v %v", s, err)
	}
	miss, _ := ParseFSShow("Label: none  uuid: aa\n\tTotal devices 2 FS bytes used 10\n\tdevid    1 size 100 used 10 path /dev/mapper/a\n\t*** Some devices missing\n")
	if len(miss.Devices) != 2 || !miss.Devices[1].Missing || miss.Label != "" {
		t.Fatalf("missing: %+v", miss)
	}
	m2, _ := ParseFSShow("Label: none  uuid: aa\n\tTotal devices 2 FS bytes used 10\n\tdevid    1 size 100 used 10 path /dev/mapper/a\n\tdevid    2 size 0 used 0 path /dev/mapper/b MISSING\n")
	if !m2.Devices[1].Missing {
		t.Fatalf("MISSING flag: %+v", m2)
	}
	if _, err := ParseFSShow("garbage"); err == nil {
		t.Error("garbage accepted")
	}
	p := ParseFSDf(dfSingle)
	if len(p.Data) != 1 || p.Data[0] != "single" || p.Metadata[0] != "DUP" || p.System[0] != "DUP" || AllMirrored(p.Data) {
		t.Fatalf("df: %+v", p)
	}
	half := ParseFSDf("Data, single: total=1, used=1\nData, RAID1: total=2, used=2\nMetadata, RAID1: total=1, used=1\n")
	if len(half.Data) != 2 || AllMirrored(half.Data) || !AnyMirrored(half.Data) || !AllMirrored(half.Metadata) {
		t.Fatalf("half: %+v", half)
	}
	e := ParseDeviceStats("[/dev/mapper/daten].write_io_errs    3\n[/dev/mapper/daten].corruption_errs  2\n[/dev/mapper/daten2].read_io_errs 1\n")
	if e["/dev/mapper/daten"].WriteIO != 3 || e["/dev/mapper/daten"].Total() != 5 || e["/dev/mapper/daten2"].ReadIO != 1 {
		t.Fatalf("stats: %+v", e)
	}
	b := ParseBalance("Balance on '/x' is running\n3 out of about 10 chunks balanced (4 considered),  70% left\n")
	if !b.Running || b.Done != 3 || b.Total != 10 || b.Percent != 30 {
		t.Fatalf("balance: %+v", b)
	}
	if b := ParseBalance("Balance on '/x' is paused\n"); !b.Paused || b.Running {
		t.Fatalf("paused: %+v", b)
	}
	if b := ParseBalance("No balance found on '/x'\n"); b.Running || b.Paused {
		t.Fatalf("none: %+v", b)
	}
	if n := CountKeyslots(luksDump2); n != 2 {
		t.Fatalf("keyslots %d", n)
	}
	ct := "# daten2 UUID=abc x\ndaten2 UUID=ABC /etc/luks-keys/daten.key luks,discard\n"
	if !CrypttabHas(ct, "daten2", "abc") || CrypttabHas(ct, "daten2", "other") || CrypttabHas(ct, "daten", "abc") || CrypttabHas("# daten2 UUID=abc\n", "daten2", "abc") || CrypttabHas(ct, "daten2", "") {
		t.Error("crypttab matching")
	}
	if !ConfirmOK("/dev/sdb NEW2", "/dev/sdb", "NEW2") || !ConfirmOK("sdb new2", "/dev/sdb", "NEW2") ||
		ConfirmOK("/dev/sdb", "/dev/sdb", "NEW2") || ConfirmOK("/dev/sda NEW2", "/dev/sdb", "NEW2") ||
		ConfirmOK("/dev/sdb NEW2 x", "/dev/sdb", "NEW2") || ConfirmOK("/dev/sdb ", "/dev/sdb", "") {
		t.Error("confirm text")
	}
	for _, d := range []string{"/dev/sdb", "/dev/nvme0n1", "/dev/sdaa"} {
		if !ValidDevice(d) {
			t.Errorf("%s rejected", d)
		}
	}
	for _, d := range []string{"", "sdb", "/dev/sdb1", "/dev/sdb; rm -rf /", "/dev/sdb x", "/dev/../etc", "-f", "/dev/mapper/daten", "/dev/loop0", "/dev/sd", "/dev/sdb\n"} {
		if ValidDevice(d) {
			t.Errorf("%q accepted", d)
		}
	}
	if PartitionPath("/dev/sdb") != "/dev/sdb1" || PartitionPath("/dev/nvme0n1") != "/dev/nvme0n1p1" {
		t.Error("partition path")
	}
}

// ---- status, candidates ----

func TestStatusDisabledScansNoDisk(t *testing.T) {
	f := newFake()
	m := newManager(t, f)
	m.S.Enabled = false
	st := m.Status(context.Background())
	if st.Enabled || st.Stage != model.StageDisabled || !st.Available || len(st.Devices) != 1 || len(st.Candidates) != 0 || st.Backup != nil {
		t.Fatalf("%+v", st)
	}
	for _, c := range f.calls {
		if strings.HasPrefix(c, "lsblk") || strings.HasPrefix(c, "cryptsetup") {
			t.Errorf("disk scan while off: %s", c)
		}
	}
	// every operation is refused
	if _, err := m.Plan(context.Background(), "/dev/sdb"); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("plan: %v", err)
	}
	if err := m.Prepare(context.Background(), "/dev/sdb", "/dev/sdb NEW2"); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("prepare: %v", err)
	}
	if err := m.Add(context.Background(), "/dev/sdb", "/dev/sdb NEW2", true); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("add: %v", err)
	}
	if _, err := m.BalanceRunner(context.Background(), "/dev/sdb", "/dev/sdb NEW2", true); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("balance: %v", err)
	}
	if err := m.Cancel(context.Background()); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("cancel: %v", err)
	}
	if err := m.SmartShort(context.Background(), "/dev/sdb"); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("smart: %v", err)
	}
	if d := f.destructive(); len(d) != 0 {
		t.Fatalf("destructive calls while off: %v", d)
	}
}

func TestStatusCandidates(t *testing.T) {
	f := newFake()
	m := newManager(t, f)
	st := m.Status(context.Background())
	if st.Stage != model.StageReadyPrepare || st.Level != model.RaidLevelOK || st.Redundant || st.Degraded {
		t.Fatalf("%+v", st)
	}
	by := map[string]model.DiskCandidate{}
	for _, c := range st.Candidates {
		by[c.Path] = c
	}
	if len(by) != 3 { // sr0 is not a disk
		t.Fatalf("candidates: %+v", st.Candidates)
	}
	if c := by["/dev/sdb"]; !c.Eligible || c.Serial != "NEW2" || c.Size != 4000787030016 {
		t.Errorf("sdb: %+v", c)
	}
	if c := by["/dev/sda"]; c.Eligible || !strings.Contains(strings.Join(c.Reasons, ","), "mounted") || !strings.Contains(strings.Join(c.Reasons, ","), "in_volume") {
		t.Errorf("system disk: %+v", c)
	}
	if c := by["/dev/sdc"]; c.Eligible || !strings.Contains(strings.Join(c.Reasons, ","), "removable") || !strings.Contains(strings.Join(c.Reasons, ","), "transport") ||
		!strings.Contains(strings.Join(c.Reasons, ","), "too_small") {
		t.Errorf("usb: %+v", c)
	}
	if !st.Backup.Fresh || st.Backup.Job != "nas2" || st.Backup.AgeHours != 3 {
		t.Errorf("backup: %+v", st.Backup)
	}

	// a disk of exactly the same size as the volume device is too small (LUKS header, GPT)
	f.lsblk = strings.Replace(lsblkSystemOnly, `"size":4000787030016,"model":"Samsung SSD 870","serial":"NEW2"`, `"size":3931983000000,"model":"Samsung SSD 870","serial":"NEW2"`, 1)
	if c := candidateOf(m.Status(context.Background()), "/dev/sdb"); c.Eligible || !strings.Contains(strings.Join(c.Reasons, ","), "too_small") {
		t.Errorf("same size: %+v", c)
	}
	// signatures and partitions are never overwritten
	for name, repl := range map[string]string{"has_filesystem": `"fstype":"ext4","pttype":null`, "has_partition_table": `"fstype":null,"pttype":"gpt"`} {
		f.lsblk = strings.Replace(lsblkSystemOnly, `"fstype":null,"pttype":null,"mountpoints":[null]},
 {"name":"/dev/sdc"`, repl+`,"mountpoints":[null]},
 {"name":"/dev/sdc"`, 1)
		if c := candidateOf(m.Status(context.Background()), "/dev/sdb"); c.Eligible || !strings.Contains(strings.Join(c.Reasons, ","), name) {
			t.Errorf("%s: %+v", name, c)
		}
	}
	// no serial number: identity cannot be confirmed
	f.lsblk = strings.Replace(lsblkSystemOnly, `"serial":"NEW2"`, `"serial":null`, 1)
	if c := candidateOf(m.Status(context.Background()), "/dev/sdb"); c.Eligible || !strings.Contains(strings.Join(c.Reasons, ","), "no_serial") {
		t.Errorf("no serial: %+v", c)
	}
	if d := f.destructive(); len(d) != 0 {
		t.Fatalf("status changed something: %v", d)
	}
}

func candidateOf(st model.StorageAssistStatus, path string) model.DiskCandidate {
	for _, c := range st.Candidates {
		if c.Path == path {
			return c
		}
	}
	return model.DiskCandidate{}
}

func TestStatusNoDiskAndDegraded(t *testing.T) {
	f := newFake()
	m := newManager(t, f)
	f.lsblk = strings.Replace(lsblkSystemOnly, `"serial":"NEW2"`, `"serial":null`, 1)
	if st := m.Status(context.Background()); st.Stage != model.StageNoDisk {
		t.Errorf("stage %s", st.Stage)
	}
	// RAID1 with a missing device: critical
	f.show = "Label: 'daten'  uuid: aa\n\tTotal devices 2 FS bytes used 10\n\tdevid    1 size 3931983000000 used 10 path /dev/mapper/daten\n\t*** Some devices missing\n"
	f.df = dfRaid1
	st := m.Status(context.Background())
	if !st.Degraded || st.Missing != 1 || st.Level != model.RaidLevelCritical || st.Redundant || st.Stage != model.StageDone {
		t.Fatalf("%+v", st)
	}
	p := Pulse(st, epoch)
	if p.Level != model.RaidLevelCritical || !p.Degraded || !strings.Contains(p.Message, "RAID1 degraded") || p.Devices != 2 {
		t.Fatalf("pulse: %+v", p)
	}
	// healthy RAID1
	f.show = showTwo
	st = m.Status(context.Background())
	if !st.Redundant || st.Degraded || st.Level != model.RaidLevelOK || st.Stage != model.StageDone {
		t.Fatalf("raid1: %+v", st)
	}
	// error counters: warning
	f.stats = statsClean + "[/dev/mapper/daten2].corruption_errs  4\n"
	st = m.Status(context.Background())
	if st.Errors != 4 || st.Level != model.RaidLevelWarning || st.Devices[1].Errors.Corruption != 4 {
		t.Fatalf("errors: %+v", st)
	}
	// two devices, still single: warning, ready to balance
	f.stats, f.df = statsClean, dfSingle
	if st = m.Status(context.Background()); st.Stage != model.StageReadyBalance || st.Level != model.RaidLevelWarning {
		t.Fatalf("not mirrored: %s %s", st.Stage, st.Level)
	}
	// balance running
	f.bal = "Balance on '/x' is running\n3 out of about 10 chunks balanced (4 considered),  70% left\n"
	if st = m.Status(context.Background()); st.Stage != model.StageBalancing || st.Level != model.RaidLevelInfo || st.Balance.Percent != 30 {
		t.Fatalf("balancing: %+v", st)
	}
	// not readable
	m.EvalSymlinks = func(string) (string, error) { return "", errors.New("no such file") }
	if st = m.Status(context.Background()); st.Available || st.Stage != model.StageUnavailable || st.Error == "" {
		t.Fatalf("unavailable: %+v", st)
	}
}

func TestBackupCheck(t *testing.T) {
	f := newFake()
	m := newManager(t, f)
	old := filepath.Join(m.S.TraceDir, "cloud.ok")
	os.WriteFile(old, nil, 0o644)
	os.Chtimes(old, epoch.Add(-80*time.Hour), epoch.Add(-80*time.Hour))
	if b := m.backupCheck(); !b.Fresh || b.Job != "nas2" { // newest of all
		t.Errorf("newest: %+v", b)
	}
	m.S.BackupJobs = []string{"nas2", "cloud"} // oldest of the listed decides
	if b := m.backupCheck(); b.Fresh || b.Job != "cloud" || b.AgeHours != 80 {
		t.Errorf("listed: %+v", b)
	}
	m.S.BackupJobs = []string{"nas2", "nope"} // a listed job without trace: unknown
	if b := m.backupCheck(); b.Known || b.Fresh {
		t.Errorf("unknown: %+v", b)
	}
	m.S.BackupJobs = nil
	m.S.TraceDir = filepath.Join(t.TempDir(), "none")
	if b := m.backupCheck(); b.Known || b.Fresh {
		t.Errorf("no dir: %+v", b)
	}
}

// ---- plan ----

func TestPlan(t *testing.T) {
	f := newFake()
	m := newManager(t, f)
	pl, err := m.Plan(context.Background(), "/dev/sdb")
	if err != nil || !pl.Allowed || pl.Confirm != "/dev/sdb NEW2" || pl.NeedBackupConfirm || pl.SMART == nil {
		t.Fatalf("%+v %v", pl, err)
	}
	var ids []string
	for _, s := range pl.Steps {
		ids = append(ids, s.ID)
		if s.Done {
			t.Errorf("step %s done before anything ran", s.ID)
		}
	}
	if strings.Join(ids, ",") != "partition,luks_format,luks_open,keyslot,crypttab,device_add,balance" {
		t.Errorf("steps: %v", ids)
	}
	if !strings.Contains(pl.Steps[1].Commands[0], "cryptsetup luksFormat --batch-mode --type luks2 --label daten2 --key-file "+m.S.KeyFile+" /dev/sdb1") ||
		pl.Steps[5].Commands[0] != "btrfs device add /dev/mapper/daten2 /srv/dev-disk-by-uuid-X" ||
		pl.Steps[6].Commands[0] != "btrfs balance start -dconvert=raid1 -mconvert=raid1 /srv/dev-disk-by-uuid-X" {
		t.Errorf("commands: %+v", pl.Steps)
	}
	if !pl.Steps[0].Destructive || pl.Steps[3].Destructive || !pl.Steps[3].Manual || !pl.Steps[4].Manual {
		t.Errorf("flags: %+v", pl.Steps)
	}
	if !strings.Contains(codes(pl.Warnings), "system_not_mirrored") || !strings.Contains(codes(pl.Warnings), "window_unmirrored") {
		t.Errorf("warnings: %s", codes(pl.Warnings))
	}
	// the system disk, an unknown disk and a bad name
	if pl, _ := m.Plan(context.Background(), "/dev/sda"); pl.Allowed || !strings.Contains(codes(pl.Blockers), "in_volume") || !strings.Contains(codes(pl.Blockers), "mounted") {
		t.Errorf("system disk plan: %+v", pl)
	}
	if _, err := m.Plan(context.Background(), "/dev/sdz"); model.KindOf(err) != model.KindNotFound {
		t.Errorf("unknown disk: %v", err)
	}
	if _, err := m.Plan(context.Background(), "/dev/sdb; reboot"); model.KindOf(err) != model.KindInvalid {
		t.Errorf("injection: %v", err)
	}
	// stale backup: warning plus confirmation needed
	old := filepath.Join(m.S.TraceDir, "nas2.ok")
	os.Chtimes(old, epoch.Add(-30*time.Hour), epoch.Add(-30*time.Hour))
	if pl, _ := m.Plan(context.Background(), "/dev/sdb"); !pl.NeedBackupConfirm || !strings.Contains(codes(pl.Warnings), "backup_stale") {
		t.Errorf("stale: %+v", pl)
	}
	// SMART failure blocks, unreadable SMART only warns
	m.Smart = func(context.Context, string) (model.SMART, error) {
		return model.SMART{Available: true, Passed: ptr(false)}, nil
	}
	if pl, _ := m.Plan(context.Background(), "/dev/sdb"); pl.Allowed || !strings.Contains(codes(pl.Blockers), "smart_failed") {
		t.Errorf("smart failed: %+v", pl)
	}
	m.Smart = func(context.Context, string) (model.SMART, error) { return model.SMART{}, errors.New("no smartctl") }
	if pl, _ := m.Plan(context.Background(), "/dev/sdb"); !pl.Allowed || !strings.Contains(codes(pl.Warnings), "smart_unknown") {
		t.Errorf("smart unknown: %+v", pl)
	}
	// key file problems block the preparation
	if err := os.Chmod(m.S.KeyFile, 0o644); err != nil {
		t.Fatal(err)
	}
	if pl, _ := m.Plan(context.Background(), "/dev/sdb"); pl.Allowed || !strings.Contains(codes(pl.Blockers), "key_file_permissions") {
		t.Errorf("key permissions: %+v", pl)
	}
	os.Remove(m.S.KeyFile)
	if pl, _ := m.Plan(context.Background(), "/dev/sdb"); pl.Allowed || !strings.Contains(codes(pl.Blockers), "key_file_missing") {
		t.Errorf("key missing: %+v", pl)
	}
	// data does not fit
	f.show = strings.Replace(showOne, "FS bytes used 1000000000000", "FS bytes used 3990000000000", 1)
	if pl, _ := m.Plan(context.Background(), "/dev/sdb"); !strings.Contains(codes(pl.Blockers), "not_enough_space") {
		t.Errorf("space: %+v", pl.Blockers)
	}
	if d := f.destructive(); len(d) != 0 {
		t.Fatalf("a plan changed something: %v", d)
	}
}

// ---- destructive steps ----

func preparedFake() (*fake, string) {
	f := newFake()
	f.lsblk = strings.Replace(lsblkSystemOnly, `"fstype":null,"pttype":null,"mountpoints":[null]},
 {"name":"/dev/sdc"`, `"fstype":null,"pttype":"gpt","mountpoints":[null],
  "children":[{"name":"/dev/sdb1","type":"part","size":4000000000000,"fstype":"crypto_LUKS","partlabel":"daten2","uuid":"u-new","mountpoints":[null],
   "children":[{"name":"/dev/mapper/daten2","type":"crypt","size":3999990000000,"fstype":null,"mountpoints":[null]}]}]},
 {"name":"/dev/sdc"`, 1)
	return f, f.lsblk
}

func TestPrepare(t *testing.T) {
	f := newFake()
	m := newManager(t, f)
	ctx := context.Background()
	// wrong confirmations never reach a disk
	for _, c := range []string{"", "/dev/sdb", "/dev/sda SYS1", "/dev/sdb WRONG", "sdb NEW2; reboot", "/dev/sdb NEW2 extra"} {
		if err := m.Prepare(ctx, "/dev/sdb", c); model.KindOf(err) != model.KindInvalid {
			t.Errorf("confirm %q: %v", c, err)
		}
	}
	// the system disk is refused even with the right confirmation
	if err := m.Prepare(ctx, "/dev/sda", "/dev/sda SYS1"); model.KindOf(err) != model.KindConflict {
		t.Errorf("system disk: %v", err)
	}
	if err := m.Prepare(ctx, "/dev/sdb && echo", "x y"); model.KindOf(err) != model.KindInvalid {
		t.Errorf("injection: %v", err)
	}
	if d := f.destructive(); len(d) != 0 {
		t.Fatalf("refused requests changed something: %v", d)
	}

	// the right request: partition table appears after sfdisk
	after := strings.Replace(lsblkSystemOnly, `"fstype":null,"pttype":null,"mountpoints":[null]},
 {"name":"/dev/sdc"`, `"fstype":null,"pttype":"gpt","mountpoints":[null],"children":[{"name":"/dev/sdb1","type":"part","size":4000000000000,"partlabel":"daten2","mountpoints":[null]}]},
 {"name":"/dev/sdc"`, 1)
	m.Run = func(ctx context.Context, stdin, name string, args ...string) (string, error) {
		out, err := f.run(ctx, stdin, name, args...)
		if name == "sfdisk" {
			f.mu.Lock()
			f.lsblk = after
			f.mu.Unlock()
		}
		return out, err
	}
	if err := m.Prepare(ctx, "/dev/sdb", "/dev/sdb NEW2"); err != nil {
		t.Fatal(err)
	}
	d := f.destructive()
	if len(d) != 3 ||
		d[0] != "sfdisk --quiet --wipe never --wipe-partitions never /dev/sdb <<label: gpt|type="+LUKSPartType+", name=daten2" ||
		d[1] != "cryptsetup luksFormat --batch-mode --type luks2 --label daten2 --key-file "+m.S.KeyFile+" /dev/sdb1" ||
		d[2] != "cryptsetup open --allow-discards --type luks2 --key-file "+m.S.KeyFile+" /dev/sdb1 daten2" {
		t.Fatalf("calls: %q", d)
	}
	for _, c := range f.calls {
		if strings.HasPrefix(c, "btrfs device add") || strings.HasPrefix(c, "btrfs balance start") {
			t.Errorf("prepare touched the volume: %s", c)
		}
	}
	// a failed luksFormat stops before open
	f2 := newFake()
	m2 := newManager(t, f2)
	f2.failOn = "cryptsetup luksFormat"
	m2.Run = func(ctx context.Context, stdin, name string, args ...string) (string, error) {
		out, err := f2.run(ctx, stdin, name, args...)
		if name == "sfdisk" {
			f2.lsblk = after
		}
		return out, err
	}
	if err := m2.Prepare(ctx, "/dev/sdb", "/dev/sdb NEW2"); err == nil || !strings.Contains(err.Error(), "luksFormat") {
		t.Fatalf("luksFormat error: %v", err)
	}
	for _, c := range f2.calls {
		if strings.HasPrefix(c, "cryptsetup open") {
			t.Error("opened after a failed format")
		}
	}
	// the partition did not appear: nothing is formatted
	f3 := newFake()
	m3 := newManager(t, f3)
	if err := m3.Prepare(ctx, "/dev/sdb", "/dev/sdb NEW2"); err == nil {
		t.Fatal("no partition appeared but no error")
	}
	for _, c := range f3.calls {
		if strings.HasPrefix(c, "cryptsetup luksFormat") {
			t.Error("formatted without a verified partition")
		}
	}
	// prepared already
	fp, _ := preparedFake()
	mp := newManager(t, fp)
	if err := mp.Prepare(ctx, "/dev/sdb", "/dev/sdb NEW2"); model.KindOf(err) != model.KindConflict {
		t.Errorf("prepared twice: %v", err)
	}
}

func TestAddNeedsCrypttabBackupAndConfirmation(t *testing.T) {
	f, _ := preparedFake()
	m := newManager(t, f)
	ctx := context.Background()
	st := m.Status(ctx)
	if st.Stage != model.StageReadyAdd || st.Prepared == nil || !st.Prepared.Open || st.Prepared.InCrypttab || st.Prepared.UUID != "u-new" || st.Prepared.Keyslots != 2 ||
		st.Prepared.CrypttabRow != "daten2 UUID=u-new "+m.S.KeyFile+" luks,discard" {
		t.Fatalf("%+v", st.Prepared)
	}
	// without the crypttab line nothing is added
	if err := m.Add(ctx, "/dev/sdb", "/dev/sdb NEW2", true); model.KindOf(err) != model.KindConflict || !strings.Contains(err.Error(), "crypttab") {
		t.Fatalf("crypttab: %v", err)
	}
	os.WriteFile(m.S.Crypttab, []byte("daten UUID=u-daten /k luks\ndaten2 UUID=u-new /k luks,discard\n"), 0o644)
	if err := m.Add(ctx, "/dev/sdb", "/dev/sdb WRONG", true); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("confirm: %v", err)
	}
	// a stale backup needs its own confirmation
	os.Chtimes(filepath.Join(m.S.TraceDir, "nas2.ok"), epoch.Add(-48*time.Hour), epoch.Add(-48*time.Hour))
	if err := m.Add(ctx, "/dev/sdb", "/dev/sdb NEW2", false); model.KindOf(err) != model.KindInvalid || !strings.Contains(err.Error(), "backup") {
		t.Fatalf("backup: %v", err)
	}
	if d := f.destructive(); len(d) != 0 {
		t.Fatalf("refused add changed something: %v", d)
	}
	if err := m.Add(ctx, "/dev/sdb", "/dev/sdb NEW2", true); err != nil {
		t.Fatal(err)
	}
	if d := f.destructive(); len(d) != 1 || d[0] != "btrfs device add /dev/mapper/daten2 /srv/dev-disk-by-uuid-X" {
		t.Fatalf("calls: %q", d)
	}
	// already two devices: refuse a second add
	f.show = showTwo
	if err := m.Add(ctx, "/dev/sdb", "/dev/sdb NEW2", true); model.KindOf(err) != model.KindConflict {
		t.Errorf("second add: %v", err)
	}
	// the system disk and an unprepared disk can not be added
	if err := m.Add(ctx, "/dev/sda", "/dev/sda SYS1", true); err == nil {
		t.Error("system disk added")
	}
}

func TestBalanceRunner(t *testing.T) {
	f, _ := preparedFake()
	f.show = showTwo
	m := newManager(t, f)
	ctx := context.Background()
	if st := m.Status(ctx); st.Stage != model.StageReadyBalance || st.Prepared == nil || !st.Prepared.InVolume {
		t.Fatalf("%+v", st)
	}
	if _, err := m.BalanceRunner(ctx, "/dev/sdb", "/dev/sdb NOPE", true); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("confirm: %v", err)
	}
	if _, err := m.BalanceRunner(ctx, "/dev/sda", "/dev/sda SYS1", true); err == nil {
		t.Fatal("system disk accepted")
	}
	if d := f.destructive(); len(d) != 0 {
		t.Fatalf("refused request ran: %v", d)
	}
	run, err := m.BalanceRunner(ctx, "/dev/sdb", "/dev/sdb NEW2", false)
	if err != nil {
		t.Fatal(err)
	}
	// the fake balance takes a while, reports progress, then the volume is RAID1
	var lines []string
	var mu sync.Mutex
	emit := func(l string) { mu.Lock(); lines = append(lines, l); mu.Unlock() }
	var got []string
	m.Exec = func(argv ...string) jobs.Runner {
		got = argv
		return func(ctx context.Context, emit func(string)) error {
			f.mu.Lock()
			f.bal = "Balance on '/x' is running\n3 out of about 10 chunks balanced (4 considered),  70% left\n"
			f.mu.Unlock()
			time.Sleep(60 * time.Millisecond)
			f.mu.Lock()
			f.df, f.bal = dfRaid1, "No balance found on '/x'\n"
			f.mu.Unlock()
			return nil
		}
	}
	run, err = m.BalanceRunner(ctx, "/dev/sdb", "/dev/sdb NEW2", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := run(ctx, emit); err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, " ") != "btrfs balance start -dconvert=raid1 -mconvert=raid1 /srv/dev-disk-by-uuid-X" {
		t.Errorf("argv: %v", got)
	}
	mu.Lock()
	all := strings.Join(lines, "\n")
	mu.Unlock()
	if !strings.Contains(all, "##step 1/1: balance") || !strings.Contains(all, "##progress 30.0") || !strings.Contains(all, "balance: 3 of about 10 chunks (30 %)") || !strings.Contains(all, "##progress 100") {
		t.Errorf("output:\n%s", all)
	}
	// finished but not RAID1: the job fails
	f.df = dfSingle
	m.Exec = func(argv ...string) jobs.Runner { return func(context.Context, func(string)) error { return nil } }
	run, _ = m.BalanceRunner(ctx, "/dev/sdb", "/dev/sdb NEW2", false)
	if err := run(ctx, emit); err == nil || !strings.Contains(err.Error(), "not RAID1") {
		t.Errorf("verify: %v", err)
	}
	// failure of btrfs is passed on
	m.Exec = func(argv ...string) jobs.Runner {
		return func(context.Context, func(string)) error {
			return errors.New("ERROR: error during balancing: No space left")
		}
	}
	run, _ = m.BalanceRunner(ctx, "/dev/sdb", "/dev/sdb NEW2", false)
	if err := run(ctx, emit); err == nil || !strings.Contains(err.Error(), "No space left") {
		t.Errorf("btrfs error: %v", err)
	}
}

func TestBalanceArgvAndGuards(t *testing.T) {
	single := ParseFSDf(dfSingle)
	half := ParseFSDf("Data, single: total=1, used=1\nData, RAID1: total=2, used=2\nMetadata, DUP: total=1, used=1\n")
	if got := strings.Join(BalanceArgv("/m", single, false), " "); got != "btrfs balance start -dconvert=raid1 -mconvert=raid1 /m" {
		t.Error(got)
	}
	if got := strings.Join(BalanceArgv("/m", half, false), " "); got != "btrfs balance start -dconvert=raid1,soft -mconvert=raid1,soft /m" {
		t.Error(got)
	}
	if got := strings.Join(BalanceArgv("/m", half, true), " "); got != "btrfs balance resume /m" {
		t.Error(got)
	}

	ctx := context.Background()
	f, _ := preparedFake()
	f.show = showTwo
	m := newManager(t, f)
	// a balance that is running already
	f.bal = "Balance on '/x' is running\n"
	if _, err := m.BalanceRunner(ctx, "/dev/sdb", "/dev/sdb NEW2", true); model.KindOf(err) != model.KindConflict {
		t.Errorf("running: %v", err)
	}
	// paused: resumed, not restarted
	f.bal = "Balance on '/x' is paused\n"
	var got []string
	m.Exec = func(argv ...string) jobs.Runner {
		got = argv
		return func(context.Context, func(string)) error { return nil }
	}
	if _, err := m.BalanceRunner(ctx, "/dev/sdb", "/dev/sdb NEW2", true); err != nil {
		t.Fatal(err)
	}
	f.bal = "No balance found on 'x'\n"
	// already RAID1
	f.df = dfRaid1
	if _, err := m.BalanceRunner(ctx, "/dev/sdb", "/dev/sdb NEW2", true); model.KindOf(err) != model.KindConflict {
		t.Errorf("already raid1: %v", err)
	}
	// degraded volume
	f.df = dfSingle
	f.show = "Label: 'daten'  uuid: aa\n\tTotal devices 2 FS bytes used 10\n\tdevid    1 size 3931983000000 used 10 path /dev/mapper/daten\n\t*** Some devices missing\n"
	if _, err := m.BalanceRunner(ctx, "/dev/sdb", "/dev/sdb NEW2", true); model.KindOf(err) != model.KindConflict {
		t.Errorf("degraded: %v", err)
	}
	_ = got
}

func TestCancelAndSmart(t *testing.T) {
	f, _ := preparedFake()
	m := newManager(t, f)
	ctx := context.Background()
	if err := m.Cancel(ctx); model.KindOf(err) != model.KindConflict {
		t.Errorf("nothing to cancel: %v", err)
	}
	f.bal = "Balance on '/x' is running\n"
	if err := m.Cancel(ctx); err != nil {
		t.Fatal(err)
	}
	if d := f.destructive(); len(d) != 1 || d[0] != "btrfs balance cancel /srv/dev-disk-by-uuid-X" {
		t.Errorf("cancel: %q", d)
	}
	// short self-test: only on a usable or prepared disk
	f2 := newFake()
	m2 := newManager(t, f2)
	if err := m2.SmartShort(ctx, "/dev/sdb"); err != nil {
		t.Fatal(err)
	}
	if d := f2.destructive(); len(d) != 1 || d[0] != "smartctl -t short /dev/sdb" {
		t.Errorf("smart: %q", d)
	}
	if err := m2.SmartShort(ctx, "/dev/sda"); model.KindOf(err) != model.KindConflict {
		t.Errorf("smart on the system disk: %v", err)
	}
}

func TestWriteStatus(t *testing.T) {
	f := newFake()
	m := newManager(t, f)
	st := m.Status(context.Background())
	p := filepath.Join(t.TempDir(), "run", "storage-raid.json")
	if err := WriteStatus(p, st, epoch); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if !strings.Contains(string(b), `"version": 1`) || !strings.Contains(string(b), `"level": "ok"`) {
		t.Errorf("%s", b)
	}
	fi, _ := os.Stat(p)
	if fi.Mode().Perm() != 0o644 {
		t.Errorf("mode %v", fi.Mode())
	}
	if err := WriteStatus("", st, epoch); err != nil {
		t.Error(err)
	}
}
