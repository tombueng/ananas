package storageassist

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"nasportal/internal/jobs"
	"nasportal/internal/model"
)

// Tests of disk manager, new volume, replace and shrink. A fake
// runner answers every program; none of these tests touches a real disk.

const sz4T = uint64(4000787030016)

func jdisk(name, serial, tran string, size uint64, extra string, kids ...string) string {
	s := fmt.Sprintf(`{"name":"%s","type":"disk","size":%d,"model":"Test SSD","serial":"%s","tran":"%s","rm":false,"ro":false,"hotplug":false,"mountpoints":[null]`, name, size, serial, tran)
	if extra != "" {
		s += "," + extra
	}
	if len(kids) > 0 {
		s += `,"children":[` + strings.Join(kids, ",") + `]`
	}
	return s + "}"
}

func jpart(name string, size uint64, extra string, kids ...string) string {
	s := fmt.Sprintf(`{"name":"%s","type":"part","size":%d,"mountpoints":[null]`, name, size)
	if extra != "" {
		s += "," + extra
	}
	if len(kids) > 0 {
		s += `,"children":[` + strings.Join(kids, ",") + `]`
	}
	return s + "}"
}

func jcrypt(name string, size uint64, extra string) string {
	s := fmt.Sprintf(`{"name":"%s","type":"crypt","size":%d,"mountpoints":[null]`, name, size)
	if extra != "" {
		s += "," + extra
	}
	return s + "}"
}

func jroot(disks ...string) string { return `{"blockdevices":[` + strings.Join(disks, ",") + `]}` }

// sysDisk is the system disk with the root file system and the data volume.
func sysDisk() string {
	return jdisk("/dev/sda", "SYS1", "sata", sz4T, `"pttype":"gpt"`,
		jpart("/dev/sda1", 68719476736, `"fstype":"crypto_LUKS","partlabel":"system","uuid":"u-sys"`,
			`{"name":"/dev/mapper/system","type":"crypt","size":68702699520,"fstype":"ext4","mountpoints":["/"]}`),
		jpart("/dev/sda2", 3932000000000, `"fstype":"crypto_LUKS","partlabel":"daten","uuid":"u-daten"`,
			`{"name":"/dev/mapper/daten","type":"crypt","size":3931983000000,"fstype":"btrfs","mountpoints":["/srv/dev-disk-by-uuid-X"]}`))
}

func freshDisk(name, serial string) string { return jdisk(name, serial, "sata", sz4T, "") }

const showDegraded = `Label: 'daten'  uuid: 11111111-2222-3333-4444-555555555555
	Total devices 2 FS bytes used 1000000000000
	devid    1 size 3931983000000 used 1010000000000 path /dev/mapper/daten
	devid    2 size 3931983000000 used 1010000000000 path /dev/mapper/daten2 MISSING
*** Some devices missing
`

type scenario struct {
	f    *fake
	m    *Manager
	mu   sync.Mutex
	hook func(line string)
	exec [][]string
	tmp  string
}

func newScenario(t *testing.T, lsblk string) *scenario {
	t.Helper()
	f := newFake()
	f.lsblk = lsblk
	m := newManager(t, f)
	s := &scenario{f: f, m: m, tmp: t.TempDir()}
	m.MountRoots = []string{s.tmp}
	m.Run = func(ctx context.Context, stdin, name string, args ...string) (string, error) {
		line := name + " " + strings.Join(args, " ")
		if name == "cryptsetup" && len(args) > 0 && args[0] == "luksUUID" {
			f.mu.Lock()
			f.calls = append(f.calls, line)
			f.mu.Unlock()
			return "aaaaaaaa-bbbb-4ccc-8ddd-" + fmt.Sprintf("%012d", len(args[1])) + "\n", nil
		}
		out, err := f.run(ctx, stdin, name, args...)
		if s.hook != nil {
			s.hook(line)
		}
		return out, err
	}
	return s
}

// setLsblk is used by hooks (the fake locks its own calls list only).
func (s *scenario) setLsblk(v string) { s.f.mu.Lock(); s.f.lsblk = v; s.f.mu.Unlock() }

// changes lists the programs that would change a disk or the volume.
func (s *scenario) changes() []string {
	s.f.mu.Lock()
	defer s.f.mu.Unlock()
	var r []string
	for _, c := range s.f.calls {
		for _, p := range []string{"sfdisk", "wipefs --all", "cryptsetup luksFormat", "cryptsetup open", "cryptsetup close", "mkfs.", "mkdir", "mount ",
			"btrfs device", "btrfs balance start", "btrfs balance cancel", "btrfs replace", "btrfs filesystem resize", "smartctl"} {
			if strings.HasPrefix(c, p) && !strings.HasPrefix(c, "btrfs device stats") {
				r = append(r, c)
			}
		}
	}
	return r
}

func (s *scenario) execFake(fn func(argv []string) error) {
	s.m.Exec = func(argv ...string) jobs.Runner {
		return func(ctx context.Context, emit func(string)) error {
			s.mu.Lock()
			s.exec = append(s.exec, argv)
			s.mu.Unlock()
			emit("$ " + strings.Join(argv, " "))
			if fn != nil {
				return fn(argv)
			}
			return nil
		}
	}
}

func runJob(t *testing.T, r jobs.Runner) ([]string, error) {
	t.Helper()
	var mu sync.Mutex
	var lines []string
	err := r(context.Background(), func(l string) { mu.Lock(); lines = append(lines, l); mu.Unlock() })
	return lines, err
}

func hasLine(lines []string, sub string) bool {
	for _, l := range lines {
		if strings.Contains(l, sub) {
			return true
		}
	}
	return false
}

func lsblkMgr() string {
	return jroot(sysDisk(), freshDisk("/dev/sdb", "NEW2"), freshDisk("/dev/sdc", "NEW3"),
		jdisk("/dev/sdd", "OLD4", "sata", sz4T, `"pttype":"gpt"`,
			jpart("/dev/sdd1", 1000000000, `"fstype":"btrfs","label":"alt","uuid":"u-old","fsused":"123456"`)),
		jdisk("/dev/sde", "USB5", "usb", 16000000000, `"pttype":"dos"`))
}

func TestParseReplaceAndWipefs(t *testing.T) {
	if s := ParseReplaceStatus("12.3% done, 0 write errs, 0 uncorr. read errs\n"); !s.Running || s.Percent != 12.3 {
		t.Errorf("%+v", s)
	}
	if s := ParseReplaceStatus("Started on  1.Dec 12:00:00, finished on  1.Dec 13:00:00, 0 write errs, 0 uncorr. read errs\n"); s.Running || !s.Finished || s.Percent != 100 {
		t.Errorf("%+v", s)
	}
	if s := ParseReplaceStatus("Never started\n"); s.Running || s.Finished {
		t.Errorf("%+v", s)
	}
	sigs := ParseWipefs(`{"signatures":[{"device":"sdb","offset":"0x200","type":"gpt","uuid":"x","label":null},{"device":"sdb","offset":"0x0","type":"PMBR","uuid":null,"label":null}]}`)
	if len(sigs) != 2 || sigs[0].Type != "gpt" || sigs[0].UUID != "x" || sigs[1].Offset != "0x0" {
		t.Errorf("%+v", sigs)
	}
	if ParseWipefs("garbage") != nil {
		t.Error("garbage parsed")
	}
}

func TestConfirmListAndDisplay(t *testing.T) {
	d := []model.PlanDisk{{Device: "/dev/sdb", Serial: "A1"}, {Device: "/dev/sdc", Serial: "B2"}}
	for text, want := range map[string]bool{"/dev/sdb A1, /dev/sdc B2": true, "sdc b2,sdb a1": true, "/dev/sdb A1": false, "/dev/sdb A1, /dev/sdb A1": false,
		"/dev/sdb A1, /dev/sdc WRONG": false, "": false, "/dev/sdb A1, /dev/sdc B2, /dev/sdd C3": false} {
		if got := ConfirmListOK(text, d); got != want {
			t.Errorf("%q: %v", text, got)
		}
	}
	if c := display([]string{"mount", "-o", "a b", "/dev/sdb1", "/it's"}, ""); c != `mount -o 'a b' /dev/sdb1 '/it'\''s'` {
		t.Error(c)
	}
	if c := display([]string{"sfdisk", "/dev/sdb"}, "label: gpt\n"); c != `printf 'label: gpt\n' | sfdisk /dev/sdb` {
		t.Error(c)
	}
	if PartitionN("/dev/loop3", 1) != "/dev/loop3p1" || PartitionN("/dev/sdb", 2) != "/dev/sdb2" || PartitionN("/dev/nvme0n1", 1) != "/dev/nvme0n1p1" {
		t.Error("PartitionN")
	}
}

func TestStorageManagerOff(t *testing.T) {
	s := newScenario(t, lsblkMgr())
	s.m.S.Enabled = false
	ctx := context.Background()
	if _, err := s.m.Disks(ctx); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("disks: %v", err)
	}
	if _, err := s.m.DiskPlan(ctx, "wipe", "/dev/sdb", DiskOpParams{}); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("plan: %v", err)
	}
	if err := s.m.DiskOp(ctx, "wipe", "/dev/sdd", "/dev/sdd OLD4", DiskOpParams{}); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("op: %v", err)
	}
	vp := VolumeParams{Profile: "single", Devices: []string{"/dev/sdb"}, Label: "neu", Mount: filepath.Join(s.tmp, "v")}
	if _, err := s.m.VolumeRunner(ctx, vp, "/dev/sdb NEW2"); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("volume: %v", err)
	}
	if _, err := s.m.ReplaceRunner(ctx, "/dev/sdb", 2, "/dev/sdb NEW2", true); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("replace: %v", err)
	}
	if err := s.m.ReplacePrepare(ctx, "/dev/sdb", "/dev/sdb NEW2"); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("replace prepare: %v", err)
	}
	if _, err := s.m.ShrinkRunner(ctx, "/dev/mapper/daten2", "/dev/sdb NEW2", true); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("shrink: %v", err)
	}
	if len(s.f.calls) != 0 {
		t.Fatalf("programs ran while off: %v", s.f.calls)
	}
}

func TestDisksList(t *testing.T) {
	s := newScenario(t, lsblkMgr())
	r, err := s.m.Disks(context.Background())
	if err != nil || len(r.Disks) != 5 {
		t.Fatalf("%+v %v", r, err)
	}
	by := map[string]model.ManagedDisk{}
	for _, d := range r.Disks {
		by[d.Path] = d
	}
	sys := by["/dev/sda"]
	if !sys.Locked || sys.Role != model.DiskRoleSystem || len(sys.Actions) != 0 || sys.LockReasons[0] != "system" {
		t.Errorf("system disk: %+v", sys)
	}
	if sys.Children[1].Children[0].Mounts[0] != "/srv/dev-disk-by-uuid-X" {
		t.Errorf("mount points missing: %+v", sys.Children)
	}
	free := by["/dev/sdb"]
	if free.Locked || free.Role != model.DiskRoleFree || !free.Fresh || !free.NewVolume || strings.Join(free.Actions, ",") != "gpt" {
		t.Errorf("free disk: %+v", free)
	}
	old := by["/dev/sdd"]
	if old.Locked || old.Role != model.DiskRoleSigned || strings.Join(old.Actions, ",") != "wipe,gpt,partition" || old.NewVolume ||
		old.Children[0].FSType != "btrfs" || old.Children[0].Label != "alt" || old.Children[0].Used != 123456 || old.Children[0].Signatures[0] != "btrfs" {
		t.Errorf("signed disk: %+v", old)
	}
	usb := by["/dev/sde"]
	if usb.Locked || usb.NewVolume || strings.Join(usb.Actions, ",") != "wipe,gpt" {
		t.Errorf("usb: %+v", usb)
	}
	// the volume device is locked even without the mount point
	s.setLsblk(jroot(jdisk("/dev/sdb", "NEW2", "sata", sz4T, `"pttype":"gpt"`, jpart("/dev/sdb1", 1000, `"fstype":"crypto_LUKS"`, jcrypt("/dev/mapper/daten", 900, ""))), sysDisk()))
	r, _ = s.m.Disks(context.Background())
	for _, d := range r.Disks {
		if d.Path == "/dev/sdb" && (!d.Locked || d.Role != model.DiskRoleVolume) {
			t.Errorf("volume member not locked: %+v", d)
		}
	}
	// an open container without mount: holder
	s.setLsblk(jroot(jdisk("/dev/sdb", "NEW2", "sata", sz4T, `"pttype":"gpt"`, jpart("/dev/sdb1", 1000, `"fstype":"crypto_LUKS"`, jcrypt("/dev/mapper/other", 900, ""))), sysDisk()))
	r, _ = s.m.Disks(context.Background())
	for _, d := range r.Disks {
		if d.Path == "/dev/sdb" && (!d.Locked || d.Role != model.DiskRoleHolder) {
			t.Errorf("holder not locked: %+v", d)
		}
	}
	// the volume cannot be read: everything is locked, the list still works
	s.f.failOn = "btrfs filesystem show"
	r, err = s.m.Disks(context.Background())
	if err != nil || r.Error == "" || !r.Disks[1].Locked {
		t.Errorf("volume unreadable: %+v %v", r, err)
	}
}

func TestDiskOps(t *testing.T) {
	s := newScenario(t, lsblkMgr())
	ctx := context.Background()
	// plan
	pl, err := s.m.DiskPlan(ctx, "wipe", "/dev/sdd", DiskOpParams{})
	if err != nil || !pl.Allowed || pl.Confirm != "/dev/sdd OLD4" || len(pl.Steps) != 1 || pl.Steps[0].ID != "wipe" ||
		pl.Steps[0].Commands[0] != "wipefs --all /dev/sdd1" || pl.Steps[0].Commands[1] != "wipefs --all /dev/sdd" {
		t.Fatalf("%+v %v", pl, err)
	}
	// nothing to wipe on a blank disk
	if pl, _ = s.m.DiskPlan(ctx, "wipe", "/dev/sdb", DiskOpParams{}); pl.Allowed || codes(pl.Blockers) != "nothing_to_wipe" {
		t.Errorf("%s", codes(pl.Blockers))
	}
	// system disk and volume: blocked, no program
	if pl, _ = s.m.DiskPlan(ctx, "wipe", "/dev/sda", DiskOpParams{}); pl.Allowed || !strings.Contains(codes(pl.Blockers), "system") {
		t.Errorf("system: %s", codes(pl.Blockers))
	}
	bad := []struct{ op, dev, confirm string }{
		{"wipe", "/dev/sda", "/dev/sda SYS1"},
	}
	for _, b := range bad {
		if err := s.m.DiskOp(ctx, b.op, b.dev, b.confirm, DiskOpParams{}); model.KindOf(err) != model.KindConflict {
			t.Errorf("%v: %v", b, err)
		}
	}
	// invalid input
	for _, dev := range []string{"/dev/sdd;reboot", "sdd", "/dev/sdd1", "--help", "", "/dev/loop0", "/dev/mapper/daten"} {
		if err := s.m.DiskOp(ctx, "wipe", dev, dev+" X", DiskOpParams{}); model.KindOf(err) != model.KindInvalid {
			t.Errorf("device %q: %v", dev, err)
		}
	}
	if err := s.m.DiskOp(ctx, "format", "/dev/sdd", "/dev/sdd OLD4", DiskOpParams{}); model.KindOf(err) != model.KindInvalid {
		t.Errorf("unknown action: %v", err)
	}
	for _, p := range []DiskOpParams{{Type: "ntfs", Name: "x"}, {Type: "linux", Name: "a b"}, {Type: "linux", Name: "x;y"}, {Type: "linux", Name: ""}, {Type: "linux", Name: "ok", SizeMiB: 1 << 40}} {
		if err := s.m.DiskOp(ctx, "partition", "/dev/sdd", "/dev/sdd OLD4", p); model.KindOf(err) != model.KindInvalid {
			t.Errorf("params %+v: %v", p, err)
		}
	}
	// wrong confirmation
	for _, c := range []string{"", "/dev/sdd", "/dev/sdd WRONG", "/dev/sdb OLD4", "/dev/sdd OLD4 more", "/dev/sdd OLD4; reboot"} {
		if err := s.m.DiskOp(ctx, "wipe", "/dev/sdd", c, DiskOpParams{}); model.KindOf(err) != model.KindInvalid {
			t.Errorf("confirm %q: %v", c, err)
		}
	}
	if ch := s.changes(); len(ch) != 0 {
		t.Fatalf("refused requests changed something: %v", ch)
	}
	// wipe: the disk is clean afterwards (the check reads lsblk again)
	s.hook = func(line string) {
		if strings.HasPrefix(line, "wipefs --all /dev/sdd ") || line == "wipefs --all /dev/sdd" {
			s.setLsblk(jroot(sysDisk(), freshDisk("/dev/sdd", "OLD4")))
		}
	}
	if err := s.m.DiskOp(ctx, "wipe", "/dev/sdd", "sdd old4", DiskOpParams{}); err != nil {
		t.Fatal(err)
	}
	if ch := s.changes(); len(ch) != 1+1 || ch[0] != "wipefs --all /dev/sdd1" || ch[1] != "wipefs --all /dev/sdd" {
		t.Fatalf("%q", ch)
	}
	// wipe that leaves signatures: reported
	s2 := newScenario(t, lsblkMgr())
	if err := s2.m.DiskOp(ctx, "wipe", "/dev/sdd", "/dev/sdd OLD4", DiskOpParams{}); err == nil || !strings.Contains(err.Error(), "still has signatures") {
		t.Errorf("failed wipe not noticed: %v", err)
	}
	// wipefs meets a device udev still probes: it waits and tries again
	s7 := newScenario(t, lsblkMgr())
	busy := 1
	inner := s7.m.Run
	s7.m.Run = func(ctx context.Context, stdin, name string, args ...string) (string, error) {
		if name == "wipefs" && len(args) == 2 && args[1] == "/dev/sdd1" && busy > 0 {
			busy--
			return "wipefs: error: /dev/sdd1: probing initialization failed: Device or resource busy", errors.New("exit status 1")
		}
		out, err := inner(ctx, stdin, name, args...)
		if name == "wipefs" && args[1] == "/dev/sdd" {
			s7.setLsblk(jroot(sysDisk(), freshDisk("/dev/sdd", "OLD4")))
		}
		return out, err
	}
	if err := s7.m.DiskOp(ctx, "wipe", "/dev/sdd", "/dev/sdd OLD4", DiskOpParams{}); err != nil || busy != 0 {
		t.Errorf("busy retry: %v (left %d)", err, busy)
	}
	// gpt on a blank disk
	s3 := newScenario(t, lsblkMgr())
	s3.hook = func(line string) {
		if strings.HasPrefix(line, "sfdisk") {
			s3.setLsblk(jroot(sysDisk(), jdisk("/dev/sdb", "NEW2", "sata", sz4T, `"pttype":"gpt"`)))
		}
	}
	if err := s3.m.DiskOp(ctx, "gpt", "/dev/sdb", "/dev/sdb NEW2", DiskOpParams{}); err != nil {
		t.Fatal(err)
	}
	if ch := s3.changes(); len(ch) != 1 || !strings.HasPrefix(ch[0], "sfdisk --quiet --wipe always --wipe-partitions always /dev/sdb") {
		t.Fatalf("%q", ch)
	}
	if !strings.Contains(strings.Join(s3.f.calls, "|"), "sfdisk --quiet --wipe always --wipe-partitions always /dev/sdb <<label: gpt") {
		t.Errorf("sfdisk stdin: %q", s3.f.calls)
	}
	// partition: needs a GPT, space and valid parameters
	if pl, _ = s3.m.DiskPlan(ctx, "partition", "/dev/sdb", DiskOpParams{Type: "linux", Name: "data"}); !pl.Allowed || len(pl.Steps) != 1 ||
		pl.Steps[0].Commands[0] != "printf 'type=0FC63DAF-8483-4772-8E79-3D69D8477DE4, name=data\\n' | sfdisk --quiet --append --wipe never --wipe-partitions always /dev/sdb" {
		t.Errorf("partition plan: %+v", pl)
	}
	s4 := newScenario(t, lsblkMgr()) // sdb has no table
	if pl, _ = s4.m.DiskPlan(ctx, "partition", "/dev/sdb", DiskOpParams{Type: "linux", Name: "data"}); pl.Allowed || codes(pl.Blockers) != "no_partition_table" {
		t.Errorf("no table: %s", codes(pl.Blockers))
	}
	if pl, _ = s3.m.DiskPlan(ctx, "partition", "/dev/sdb", DiskOpParams{Type: "luks", Name: "x", SizeMiB: 5 * 1024 * 1024 * 2}); pl.Allowed || codes(pl.Blockers) != "not_enough_space" {
		t.Errorf("too big: %s", codes(pl.Blockers))
	}
	if pl, _ = s3.m.DiskPlan(ctx, "partition", "/dev/sdb", DiskOpParams{Type: "luks", Name: "x", SizeMiB: 1024}); !pl.Allowed ||
		!strings.Contains(pl.Steps[0].Commands[0], "size=1024MiB, type="+LUKSPartType+", name=x") {
		t.Errorf("sized: %+v", pl)
	}
	// partition runs and is verified
	s5 := newScenario(t, jroot(sysDisk(), jdisk("/dev/sdb", "NEW2", "sata", sz4T, `"pttype":"gpt"`)))
	s5.hook = func(line string) {
		if strings.HasPrefix(line, "sfdisk") {
			s5.setLsblk(jroot(sysDisk(), jdisk("/dev/sdb", "NEW2", "sata", sz4T, `"pttype":"gpt"`, jpart("/dev/sdb1", 1<<30, ""))))
		}
	}
	if err := s5.m.DiskOp(ctx, "partition", "/dev/sdb", "/dev/sdb NEW2", DiskOpParams{Type: "linux", Name: "data", SizeMiB: 1024}); err != nil {
		t.Fatal(err)
	}
	// a failing sfdisk is an error and the check does not run on
	s6 := newScenario(t, jroot(sysDisk(), freshDisk("/dev/sdb", "NEW2")))
	s6.f.failOn = "sfdisk"
	if err := s6.m.DiskOp(ctx, "gpt", "/dev/sdb", "/dev/sdb NEW2", DiskOpParams{}); err == nil {
		t.Error("sfdisk failure not reported")
	}
	// USB stick: allowed with a warning
	if pl, _ = newScenario(t, lsblkMgr()).m.DiskPlan(ctx, "wipe", "/dev/sde", DiskOpParams{}); !pl.Allowed || !strings.Contains(codes(pl.Warnings), "removable") {
		t.Errorf("usb: %+v", pl)
	}
}

func TestVolumePlan(t *testing.T) {
	s := newScenario(t, lsblkMgr())
	ctx := context.Background()
	mp := filepath.Join(s.tmp, "vol1")
	two := []string{"/dev/sdb", "/dev/sdc"}
	pl, err := s.m.VolumePlan(ctx, VolumeParams{Profile: "raid1", Devices: two, Encrypt: true, Label: "vol1", Mount: mp})
	if err != nil || !pl.Allowed || pl.Confirm != "/dev/sdb NEW2, /dev/sdc NEW3" || len(pl.Devices) != 2 {
		t.Fatalf("%+v %v", pl, err)
	}
	var ids []string
	for _, st := range pl.Steps {
		ids = append(ids, st.ID)
	}
	if strings.Join(ids, ",") != "partition,luks_format,luks_open,mkfs,mkdir,mount,crypttab,fstab" {
		t.Fatalf("steps %v", ids)
	}
	all := ""
	for _, st := range pl.Steps {
		all += strings.Join(st.Commands, "\n") + "\n"
	}
	for _, want := range []string{
		"printf 'label: gpt\\ntype=" + LUKSPartType + ", name=vol1_1\\n' | sfdisk --quiet --wipe never --wipe-partitions never /dev/sdb",
		"cryptsetup luksFormat --batch-mode --type luks2 --label vol1_2 --key-file " + s.m.S.KeyFile + " /dev/sdc1",
		"cryptsetup open --allow-discards --type luks2 --key-file " + s.m.S.KeyFile + " /dev/sdb1 vol1_1",
		"mkfs.btrfs -L vol1 -d raid1 -m raid1 /dev/mapper/vol1_1 /dev/mapper/vol1_2",
		"btrfs device scan /dev/mapper/vol1_1 /dev/mapper/vol1_2",
		"mount -t btrfs -o noatime /dev/mapper/vol1_1 " + mp,
		"echo 'vol1_1 UUID=<uuid> " + s.m.S.KeyFile + " luks,discard' >> " + s.m.S.Crypttab,
		"echo 'UUID=<uuid> " + mp + " btrfs noatime,nofail 0 0' >> /etc/fstab",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("plan lacks %q in\n%s", want, all)
		}
	}
	if len(pl.Proposals) != 3 || !pl.Proposals[0].Placeholder || pl.Proposals[2].Kind != "fstab" {
		t.Errorf("proposals %+v", pl.Proposals)
	}
	if !strings.Contains(codes(pl.Warnings), "not_persistent") || strings.Contains(codes(pl.Warnings), "unencrypted") {
		t.Errorf("warnings %s", codes(pl.Warnings))
	}
	if len(s.changes()) != 0 {
		t.Fatalf("the plan changed something: %v", s.changes())
	}
	// profile rules
	cases := []struct {
		p    VolumeParams
		want string
	}{
		{VolumeParams{Profile: "raid1", Devices: []string{"/dev/sdb"}, Label: "vol1", Mount: mp}, "too_few_devices"},
		{VolumeParams{Profile: "raid10", Devices: two, Label: "vol1", Mount: mp}, "too_few_devices"},
		{VolumeParams{Profile: "single", Devices: two, Label: "vol1", Mount: mp}, "too_many_devices"},
		{VolumeParams{Profile: "single", Devices: []string{"/dev/sda"}, Label: "vol1", Mount: mp}, "has_partitions"},
		{VolumeParams{Profile: "single", Devices: []string{"/dev/sdd"}, Label: "vol1", Mount: mp}, "has_partitions"},
		{VolumeParams{Profile: "single", Devices: []string{"/dev/sde"}, Label: "vol1", Mount: mp}, "transport"},
	}
	for _, c := range cases {
		pl, err := s.m.VolumePlan(ctx, c.p)
		if err != nil || pl.Allowed || !strings.Contains(codes(pl.Blockers), c.want) {
			t.Errorf("%+v: %v blockers=%s", c.p, err, codes(pl.Blockers))
		}
	}
	// the system disk shows its reasons
	if pl, _ := s.m.VolumePlan(ctx, VolumeParams{Profile: "single", Devices: []string{"/dev/sda"}, Label: "vol1", Mount: mp}); !strings.Contains(codes(pl.Blockers), "system") {
		t.Errorf("system disk: %s", codes(pl.Blockers))
	}
	// raid10 with four
	if pl, _ := s.m.VolumePlan(ctx, VolumeParams{Profile: "raid10", Devices: []string{"/dev/sdb", "/dev/sdc", "/dev/sdd", "/dev/sde"}, Label: "vol1", Mount: mp}); pl.Allowed {
		t.Error("raid10 with used disks allowed")
	}
	s4 := newScenario(t, jroot(sysDisk(), freshDisk("/dev/sdb", "A"), freshDisk("/dev/sdc", "B"), freshDisk("/dev/sdd", "C"), freshDisk("/dev/sde", "D")))
	pl, err = s4.m.VolumePlan(ctx, VolumeParams{Profile: "raid10", Devices: []string{"/dev/sdb", "/dev/sdc", "/dev/sdd", "/dev/sde"}, Label: "big", Mount: filepath.Join(s4.tmp, "big")})
	if err != nil || !pl.Allowed || !strings.Contains(pl.Steps[1].Commands[0], "-d raid10 -m raid10") || !strings.Contains(codes(pl.Warnings), "unencrypted") {
		t.Errorf("raid10: %+v %v", pl, err)
	}
	// invalid input: never planned
	bad := []VolumeParams{
		{Profile: "raid5", Devices: two, Label: "vol1", Mount: mp},
		{Profile: "single", Devices: []string{"/dev/sdb;rm"}, Label: "vol1", Mount: mp},
		{Profile: "single", Devices: []string{"/dev/sdb", "/dev/sdb"}, Label: "vol1", Mount: mp},
		{Profile: "single", Devices: nil, Label: "vol1", Mount: mp},
		{Profile: "single", Devices: []string{"/dev/sdb"}, Label: "Vol 1", Mount: mp},
		{Profile: "single", Devices: []string{"/dev/sdb"}, Label: "daten", Mount: mp},
		{Profile: "single", Devices: []string{"/dev/sdb"}, Label: "daten2", Mount: mp},
		{Profile: "single", Devices: []string{"/dev/sdb"}, Label: "vol1", Mount: "/etc"},
		{Profile: "single", Devices: []string{"/dev/sdb"}, Label: "vol1", Mount: s.tmp + "/../etc"},
		{Profile: "single", Devices: []string{"/dev/sdb"}, Label: "vol1", Mount: s.tmp + "/a/b"},
		{Profile: "single", Devices: []string{"/dev/sdb"}, Label: "vol1", Mount: s.tmp + "/a b"},
		{Profile: "single", Devices: []string{"/dev/sdb"}, Label: "vol1", Mount: s.tmp + "/-x"},
		{Profile: "single", Devices: []string{"/dev/sdb"}, Label: "vol1", Mount: "/srv"},
	}
	for _, b := range bad {
		if _, err := s.m.VolumePlan(ctx, b); model.KindOf(err) != model.KindInvalid {
			t.Errorf("%+v: %v", b, err)
		}
	}
	// mount point: not empty, mounted, a file
	os.MkdirAll(filepath.Join(s.tmp, "full"), 0o755)
	os.WriteFile(filepath.Join(s.tmp, "full", "x"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(s.tmp, "file"), []byte("x"), 0o644)
	os.MkdirAll(filepath.Join(s.tmp, "empty"), 0o755)
	for name, want := range map[string]string{"full": "mount_not_empty", "file": "mount_not_a_directory"} {
		pl, _ := s.m.VolumePlan(ctx, VolumeParams{Profile: "single", Devices: []string{"/dev/sdb"}, Label: "vol1", Mount: filepath.Join(s.tmp, name)})
		if pl.Allowed || !strings.Contains(codes(pl.Blockers), want) {
			t.Errorf("%s: %s", name, codes(pl.Blockers))
		}
	}
	if pl, _ := s.m.VolumePlan(ctx, VolumeParams{Profile: "single", Devices: []string{"/dev/sdb"}, Label: "vol1", Mount: filepath.Join(s.tmp, "empty")}); !pl.Allowed {
		t.Errorf("empty directory refused: %s", codes(pl.Blockers))
	}
	// key file problems block only with LUKS
	s.m.S.KeyFile = filepath.Join(s.tmp, "missing.key")
	if pl, _ := s.m.VolumePlan(ctx, VolumeParams{Profile: "single", Devices: []string{"/dev/sdb"}, Label: "vol1", Mount: mp, Encrypt: true}); !strings.Contains(codes(pl.Blockers), "key_file_missing") {
		t.Errorf("key: %s", codes(pl.Blockers))
	}
	if pl, _ := s.m.VolumePlan(ctx, VolumeParams{Profile: "single", Devices: []string{"/dev/sdb"}, Label: "vol1", Mount: mp}); !pl.Allowed {
		t.Errorf("plain volume needs no key: %s", codes(pl.Blockers))
	}
}

// the new volume: partitions appear, containers open, mkfs, mount, check, proposals
func TestVolumeRunner(t *testing.T) {
	ctx := context.Background()
	mk := func(t *testing.T) (*scenario, VolumeParams) {
		s := newScenario(t, jroot(sysDisk(), freshDisk("/dev/sdb", "NEW2"), freshDisk("/dev/sdc", "NEW3")))
		parted := map[string]bool{}
		s.hook = func(line string) {
			f := strings.Fields(line)
			switch {
			case f[0] == "sfdisk":
				parted[f[len(f)-1]] = true
				var ds []string
				for _, d := range []string{"/dev/sdb", "/dev/sdc"} {
					if parted[d] {
						ds = append(ds, jdisk(d, map[string]string{"/dev/sdb": "NEW2", "/dev/sdc": "NEW3"}[d], "sata", sz4T, `"pttype":"gpt"`, jpart(PartitionPath(d), 1<<40, `"partlabel":"x"`)))
					} else {
						ds = append(ds, freshDisk(d, map[string]string{"/dev/sdb": "NEW2", "/dev/sdc": "NEW3"}[d]))
					}
				}
				s.setLsblk(jroot(append([]string{sysDisk()}, ds...)...))
			case f[0] == "mkfs.btrfs":
				s.f.mu.Lock()
				s.f.show = "Label: 'vol1'  uuid: 99999999-8888-4777-8666-555555555555\n\tTotal devices 2 FS bytes used 1000000\n\tdevid    1 size 1000000000 used 1000000 path /dev/mapper/vol1_1\n\tdevid    2 size 1000000000 used 1000000 path /dev/mapper/vol1_2\n"
				s.f.df = "Data, RAID1: total=1000000, used=1000\nSystem, RAID1: total=1000000, used=1000\nMetadata, RAID1: total=1000000, used=1000\n"
				s.f.mu.Unlock()
			}
		}
		return s, VolumeParams{Profile: "raid1", Devices: []string{"/dev/sdb", "/dev/sdc"}, Encrypt: true, Label: "vol1", Mount: filepath.Join(s.tmp, "vol1")}
	}
	s, p := mk(t)
	// refused without the full confirmation: nothing runs
	for _, c := range []string{"", "/dev/sdb NEW2", "/dev/sdb NEW2, /dev/sdc WRONG", "/dev/sdb NEW2 /dev/sdc NEW3"} {
		if _, err := s.m.VolumeRunner(ctx, p, c); model.KindOf(err) != model.KindInvalid {
			t.Errorf("confirm %q: %v", c, err)
		}
	}
	if len(s.changes()) != 0 {
		t.Fatalf("refused: %v", s.changes())
	}
	r, err := s.m.VolumeRunner(ctx, p, "/dev/sdc NEW3,/dev/sdb NEW2")
	if err != nil {
		t.Fatal(err)
	}
	if len(s.changes()) != 0 {
		t.Fatalf("creating the runner changed something: %v", s.changes())
	}
	lines, err := runJob(t, r)
	if err != nil {
		t.Fatal(err, lines)
	}
	ch := s.changes()
	want := []string{
		"sfdisk --quiet --wipe never --wipe-partitions never /dev/sdb",
		"sfdisk --quiet --wipe never --wipe-partitions never /dev/sdc",
		"cryptsetup luksFormat --batch-mode --type luks2 --label vol1_1 --key-file " + s.m.S.KeyFile + " /dev/sdb1",
		"cryptsetup luksFormat --batch-mode --type luks2 --label vol1_2 --key-file " + s.m.S.KeyFile + " /dev/sdc1",
		"cryptsetup open --allow-discards --type luks2 --key-file " + s.m.S.KeyFile + " /dev/sdb1 vol1_1",
		"cryptsetup open --allow-discards --type luks2 --key-file " + s.m.S.KeyFile + " /dev/sdc1 vol1_2",
		"mkfs.btrfs -L vol1 -d raid1 -m raid1 /dev/mapper/vol1_1 /dev/mapper/vol1_2",
		"btrfs device scan /dev/mapper/vol1_1 /dev/mapper/vol1_2",
		"mkdir -p " + p.Mount,
		"mount -t btrfs -o noatime /dev/mapper/vol1_1 " + p.Mount,
	}
	if len(ch) != len(want) {
		t.Fatalf("calls:\n%s", strings.Join(ch, "\n"))
	}
	for i := range want {
		if !strings.HasPrefix(ch[i], want[i]) {
			t.Errorf("call %d: %s, want %s", i, ch[i], want[i])
		}
	}
	for _, sub := range []string{"##progress 100", "proposal crypttab: vol1_1 UUID=aaaaaaaa-", "proposal crypttab: vol1_2", "proposal fstab: UUID=99999999-8888-4777-8666-555555555555 " + p.Mount + " btrfs noatime,nofail 0 0", "never writes"} {
		if !hasLine(lines, sub) && sub != "never writes" {
			t.Errorf("job output lacks %q:\n%s", sub, strings.Join(lines, "\n"))
		}
	}
	// the partition did not appear: nothing is formatted
	s2 := newScenario(t, jroot(sysDisk(), freshDisk("/dev/sdb", "NEW2")))
	p2 := VolumeParams{Profile: "single", Devices: []string{"/dev/sdb"}, Encrypt: true, Label: "vol1", Mount: filepath.Join(s2.tmp, "v")}
	r, err = s2.m.VolumeRunner(ctx, p2, "/dev/sdb NEW2")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = runJob(t, r); err == nil || !strings.Contains(err.Error(), "did not appear") {
		t.Fatalf("missing partition: %v", err)
	}
	for _, c := range s2.changes() {
		if strings.HasPrefix(c, "cryptsetup luksFormat") || strings.HasPrefix(c, "mkfs") {
			t.Errorf("formatted without partition: %s", c)
		}
	}
	// wrong profiles after mkfs: the job fails
	s3, p3 := mk(t)
	s3.f.mu.Lock()
	s3.f.df = ""
	s3.f.mu.Unlock()
	h := s3.hook
	s3.hook = func(line string) {
		h(line)
		if strings.HasPrefix(line, "mkfs.btrfs") {
			s3.f.mu.Lock()
			s3.f.df = "Data, single: total=1, used=1\nMetadata, DUP: total=1, used=1\n"
			s3.f.mu.Unlock()
		}
	}
	r, _ = s3.m.VolumeRunner(ctx, p3, "/dev/sdb NEW2, /dev/sdc NEW3")
	if _, err = runJob(t, r); err == nil || !strings.Contains(err.Error(), "profiles differ") {
		t.Errorf("profile check: %v", err)
	}
	// mkfs fails: containers are closed again
	s4, p4 := mk(t)
	s4.f.failOn = "mkfs.btrfs"
	r, _ = s4.m.VolumeRunner(ctx, p4, "/dev/sdb NEW2, /dev/sdc NEW3")
	if _, err = runJob(t, r); err == nil || !strings.Contains(err.Error(), "mkfs.btrfs failed") {
		t.Fatalf("mkfs error: %v", err)
	}
	if ch := strings.Join(s4.changes(), "|"); !strings.Contains(ch, "cryptsetup close vol1_1") || !strings.Contains(ch, "cryptsetup close vol1_2") || strings.Contains(ch, "mount ") {
		t.Errorf("cleanup: %s", ch)
	}
	// cancel between two programs: later programs do not run
	s5, p5 := mk(t)
	h5 := s5.hook
	s5.hook = func(line string) {
		h5(line)
		if strings.HasPrefix(line, "cryptsetup open") && strings.HasSuffix(line, "vol1_1") {
			if err := s5.m.Cancel(ctx); err != nil {
				t.Errorf("cancel: %v", err)
			}
		}
	}
	r, _ = s5.m.VolumeRunner(ctx, p5, "/dev/sdb NEW2, /dev/sdc NEW3")
	lines, err = runJob(t, r)
	if err == nil || !strings.Contains(err.Error(), "cancelled by an administrator") {
		t.Fatalf("cancel: %v", err)
	}
	ch = s5.changes()
	for _, c := range ch {
		if strings.HasPrefix(c, "mkfs") || strings.HasPrefix(c, "mount ") {
			t.Errorf("ran after cancel: %s", c)
		}
	}
	if !strings.Contains(strings.Join(ch, "|"), "cryptsetup close vol1_1") {
		t.Errorf("no cleanup after cancel: %v", ch)
	}
	// nothing to cancel any more
	if err := s5.m.Cancel(ctx); model.KindOf(err) != model.KindConflict {
		t.Errorf("cancel without job: %v", err)
	}
}

// degraded RAID1: replace the missing device by a prepared new disk
func TestReplace(t *testing.T) {
	ctx := context.Background()
	prepared := jroot(sysDisk(), jdisk("/dev/sdb", "NEW2", "sata", sz4T, `"pttype":"gpt"`,
		jpart("/dev/sdb1", 4000000000000, `"fstype":"crypto_LUKS","partlabel":"daten2","uuid":"u-new"`, jcrypt("/dev/mapper/daten2", 3999990000000, ""))))
	mk := func(t *testing.T, lsblk string) *scenario {
		s := newScenario(t, lsblk)
		s.f.show, s.f.df = showDegraded, dfRaid1
		return s
	}
	// the plan of a blank disk shows preparation and replacement
	s := mk(t, jroot(sysDisk(), freshDisk("/dev/sdb", "NEW2")))
	pl, err := s.m.ReplacePlan(ctx, "/dev/sdb", 0)
	if err != nil || !pl.Allowed || pl.Confirm != "/dev/sdb NEW2" || pl.Op != "replace" {
		t.Fatalf("%+v %v", pl, err)
	}
	var ids []string
	for _, st := range pl.Steps {
		ids = append(ids, st.ID)
	}
	if strings.Join(ids, ",") != "partition,luks_format,luks_open,keyslot,crypttab,replace,resize,balance_soft" {
		t.Errorf("steps %v", ids)
	}
	if got := pl.Steps[5].Commands[0]; got != "btrfs replace start -B 2 /dev/mapper/daten2 /srv/dev-disk-by-uuid-X" {
		t.Error(got)
	}
	// blockers
	for _, c := range []struct {
		name   string
		mutate func(*scenario)
		devid  int
		want   string
	}{
		{"healthy volume", func(s *scenario) { s.f.show = showTwo }, 0, "not_degraded"},
		{"not mirrored", func(s *scenario) { s.f.df = dfSingle }, 0, "not_mirrored"},
		{"balance", func(s *scenario) {
			s.f.bal = "Balance on 'x' is running\n1 out of about 10 chunks balanced (1 considered), 90% left\n"
		}, 0, "balance_running"},
		{"wrong devid", func(s *scenario) {}, 1, "source_unknown"},
		{"no key file", func(s *scenario) { s.m.S.KeyFile = "/nonexistent/key" }, 0, "key_file_missing"},
	} {
		s := mk(t, jroot(sysDisk(), freshDisk("/dev/sdb", "NEW2")))
		c.mutate(s)
		pl, err := s.m.ReplacePlan(ctx, "/dev/sdb", c.devid)
		if err != nil || pl.Allowed || !strings.Contains(codes(pl.Blockers), c.want) {
			t.Errorf("%s: %v %s", c.name, err, codes(pl.Blockers))
		}
	}
	// the new disk must not be smaller than the lost device
	small := jroot(sysDisk(), jdisk("/dev/sdb", "NEW2", "sata", 3931983000000+OverheadBytes/2, ""))
	if pl, _ := mk(t, small).m.ReplacePlan(ctx, "/dev/sdb", 0); !strings.Contains(codes(pl.Blockers), "target_too_small") {
		t.Errorf("small: %s", codes(pl.Blockers))
	}
	// the system disk and used disks are refused
	if pl, _ := mk(t, lsblkMgr()).m.ReplacePlan(ctx, "/dev/sda", 0); pl.Allowed {
		t.Error("system disk allowed")
	}
	if _, err := mk(t, lsblkMgr()).m.ReplacePlan(ctx, "/dev/sdb;x", 0); model.KindOf(err) != model.KindInvalid {
		t.Errorf("injection: %v", err)
	}

	// prepare while degraded
	s = mk(t, jroot(sysDisk(), freshDisk("/dev/sdb", "NEW2")))
	if err := s.m.ReplacePrepare(ctx, "/dev/sdb", "/dev/sdb WRONG"); model.KindOf(err) != model.KindInvalid {
		t.Errorf("confirm: %v", err)
	}
	if len(s.changes()) != 0 {
		t.Fatal("refused prepare changed something")
	}
	s.hook = func(line string) {
		if strings.HasPrefix(line, "sfdisk") {
			s.setLsblk(jroot(sysDisk(), jdisk("/dev/sdb", "NEW2", "sata", sz4T, `"pttype":"gpt"`, jpart("/dev/sdb1", 1<<40, ""))))
		}
	}
	if err := s.m.ReplacePrepare(ctx, "/dev/sdb", "/dev/sdb NEW2"); err != nil {
		t.Fatal(err)
	}
	if ch := s.changes(); len(ch) != 3 || !strings.HasPrefix(ch[1], "cryptsetup luksFormat") || !strings.HasPrefix(ch[2], "cryptsetup open") {
		t.Errorf("prepare: %v", ch)
	}
	for _, c := range s.f.calls {
		if strings.HasPrefix(c, "btrfs replace") {
			t.Error("prepare started the replacement")
		}
	}

	// the job: needs the container, the crypttab line, the confirmation and the backup decision
	s = mk(t, prepared)
	s.execFake(func(argv []string) error {
		s.f.mu.Lock()
		s.f.show = showTwo
		s.f.mu.Unlock()
		return nil
	})
	if _, err := s.m.ReplaceRunner(ctx, "/dev/sdb", 0, "/dev/sdb NEW2", true); model.KindOf(err) != model.KindConflict || !strings.Contains(err.Error(), "crypttab") {
		t.Fatalf("no crypttab line: %v", err)
	}
	os.WriteFile(s.m.S.Crypttab, []byte("daten UUID=u-daten /k luks\ndaten2 UUID=u-new "+s.m.S.KeyFile+" luks,discard\n"), 0o644)
	if _, err := s.m.ReplaceRunner(ctx, "/dev/sdb", 0, "/dev/sdb WRONG", true); model.KindOf(err) != model.KindInvalid {
		t.Errorf("confirm: %v", err)
	}
	s.m.Now = func() time.Time { return epoch.Add(100 * time.Hour) } // the backup is old now
	if _, err := s.m.ReplaceRunner(ctx, "/dev/sdb", 0, "/dev/sdb NEW2", false); model.KindOf(err) != model.KindInvalid || !strings.Contains(err.Error(), "confirm_backup") {
		t.Errorf("old backup: %v", err)
	}
	if len(s.changes()) != 0 || len(s.exec) != 0 {
		t.Fatalf("refused: %v %v", s.changes(), s.exec)
	}
	r, err := s.m.ReplaceRunner(ctx, "/dev/sdb", 0, "sdb new2", true)
	if err != nil {
		t.Fatal(err)
	}
	lines, err := runJob(t, r)
	if err != nil {
		t.Fatal(err, lines)
	}
	if len(s.exec) != 1 || strings.Join(s.exec[0], " ") != "btrfs replace start -B 2 /dev/mapper/daten2 /srv/dev-disk-by-uuid-X" {
		t.Fatalf("exec %v", s.exec)
	}
	if !hasLine(lines, "mirrored again") || !hasLine(lines, "##progress 100") {
		t.Errorf("output %v", lines)
	}
	// chunks written while degraded are single: the job converts them
	s = mk(t, prepared)
	os.WriteFile(s.m.S.Crypttab, []byte("daten2 UUID=u-new k luks\n"), 0o644)
	s.execFake(func(argv []string) error {
		s.f.mu.Lock()
		defer s.f.mu.Unlock()
		if argv[1] == "replace" {
			s.f.show = showTwo
			s.f.df = "Data, single: total=1, used=1\nData, RAID1: total=1, used=1\nMetadata, RAID1: total=1, used=1\n"
		} else {
			s.f.df = dfRaid1
		}
		return nil
	})
	r, _ = s.m.ReplaceRunner(ctx, "/dev/sdb", 2, "/dev/sdb NEW2", true)
	if lines, err = runJob(t, r); err != nil || len(s.exec) != 2 || !strings.Contains(strings.Join(s.exec[1], " "), "balance start -f -dconvert=raid1,soft -mconvert=raid1,soft -sconvert=raid1,soft") {
		t.Errorf("soft conversion: %v %v %v", err, s.exec, lines)
	}
	// replace does not finish properly: the device is still missing
	s = mk(t, prepared)
	os.WriteFile(s.m.S.Crypttab, []byte("daten2 UUID=u-new k luks\n"), 0o644)
	s.execFake(nil)
	r, _ = s.m.ReplaceRunner(ctx, "/dev/sdb", 2, "/dev/sdb NEW2", true)
	if _, err = runJob(t, r); err == nil || !strings.Contains(err.Error(), "still missing") {
		t.Errorf("verification: %v", err)
	}
	// a failing replace reports and keeps the volume as it is
	s = mk(t, prepared)
	os.WriteFile(s.m.S.Crypttab, []byte("daten2 UUID=u-new k luks\n"), 0o644)
	s.execFake(func([]string) error { return errors.New("exit status 1") })
	r, _ = s.m.ReplaceRunner(ctx, "/dev/sdb", 2, "/dev/sdb NEW2", true)
	if lines, err = runJob(t, r); err == nil || !strings.Contains(err.Error(), "btrfs replace failed") || !hasLine(lines, "stays degraded") {
		t.Errorf("failure: %v %v", err, lines)
	}
	// cancel runs `btrfs replace cancel` and stops the program
	s = mk(t, prepared)
	os.WriteFile(s.m.S.Crypttab, []byte("daten2 UUID=u-new k luks\n"), 0o644)
	started := make(chan struct{})
	s.m.Exec = func(argv ...string) jobs.Runner {
		return func(ctx context.Context, emit func(string)) error {
			close(started)
			<-ctx.Done()
			return ctx.Err()
		}
	}
	r, _ = s.m.ReplaceRunner(ctx, "/dev/sdb", 2, "/dev/sdb NEW2", true)
	done := make(chan error, 1)
	go func() { _, e := runJob(t, r); done <- e }()
	<-started
	if err := s.m.Cancel(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err == nil || !strings.Contains(err.Error(), "cancelled by an administrator") {
		t.Errorf("cancel: %v", err)
	}
	if ch := strings.Join(s.changes(), "|"); !strings.Contains(ch, "btrfs replace cancel /srv/dev-disk-by-uuid-X") {
		t.Errorf("no replace cancel: %s", ch)
	}
}

func lsblkTwoMembers() string {
	return jroot(sysDisk(), jdisk("/dev/sdb", "NEW2", "sata", sz4T, `"pttype":"gpt"`,
		jpart("/dev/sdb1", 4000000000000, `"fstype":"crypto_LUKS","partlabel":"daten2","uuid":"u-new"`, jcrypt("/dev/mapper/daten2", 3999990000000, ""))))
}

func TestShrink(t *testing.T) {
	ctx := context.Background()
	mk := func(t *testing.T) *scenario {
		s := newScenario(t, lsblkTwoMembers())
		s.f.show, s.f.df = showTwo, dfRaid1
		return s
	}
	s := mk(t)
	pl, err := s.m.ShrinkPlan(ctx, "/dev/mapper/daten2")
	if err != nil || !pl.Allowed || pl.Confirm != "/dev/sdb NEW2" || pl.Op != "shrink" {
		t.Fatalf("%+v %v", pl, err)
	}
	if len(pl.Steps) != 3 || pl.Steps[0].ID != "convert" || pl.Steps[1].ID != "device_remove" || !pl.Steps[2].Manual {
		t.Fatalf("steps %+v", pl.Steps)
	}
	if pl.Steps[0].Commands[0] != "btrfs balance start -f -dconvert=single,soft -mconvert=dup,soft -sconvert=dup,soft /srv/dev-disk-by-uuid-X" ||
		pl.Steps[1].Commands[0] != "btrfs device remove /dev/mapper/daten2 /srv/dev-disk-by-uuid-X" {
		t.Errorf("commands %v %v", pl.Steps[0].Commands, pl.Steps[1].Commands)
	}
	if !strings.Contains(strings.Join(pl.Steps[2].Commands, "\n"), "cryptsetup close daten2") || !strings.Contains(codes(pl.Warnings), "mirror_lost") {
		t.Errorf("manual %v / %s", pl.Steps[2].Commands, codes(pl.Warnings))
	}
	// the device on the system disk stays
	if pl, _ := s.m.ShrinkPlan(ctx, "/dev/mapper/daten"); pl.Allowed || !strings.Contains(codes(pl.Blockers), "system_disk") {
		t.Errorf("system: %s", codes(pl.Blockers))
	}
	for _, c := range []struct {
		name   string
		mutate func(*scenario)
		want   string
	}{
		{"degraded", func(s *scenario) { s.f.show = showDegraded }, "volume_degraded"},
		{"one device", func(s *scenario) { s.f.show = showOne }, "single_device"},
		{"raid10", func(s *scenario) { s.f.df = "Data, RAID10: total=1, used=1\nMetadata, RAID10: total=1, used=1\n" }, "unsupported_profile"},
		{"balance", func(s *scenario) { s.f.bal = "Balance on 'x' is paused\n" }, "balance_running"},
		{"space", func(s *scenario) {
			s.f.show = strings.Replace(showTwo, "FS bytes used 1000000000000", "FS bytes used 3900000000000", 1)
		}, "not_enough_space"},
	} {
		s := mk(t)
		c.mutate(s)
		pl, err := s.m.ShrinkPlan(ctx, "/dev/mapper/daten2")
		if err != nil || pl.Allowed || !strings.Contains(codes(pl.Blockers), c.want) {
			t.Errorf("%s: %v %s", c.name, err, codes(pl.Blockers))
		}
	}
	if pl, _ := s.m.ShrinkPlan(ctx, "/dev/mapper/unknown"); pl.Allowed || !strings.Contains(codes(pl.Blockers), "device_not_in_volume") {
		t.Errorf("unknown: %s", codes(pl.Blockers))
	}
	for _, dev := range []string{"/dev/mapper/daten2;x", "daten2", "/dev/../etc/passwd", "", "-f", "/dev/ma per"} {
		if _, err := s.m.ShrinkPlan(ctx, dev); model.KindOf(err) != model.KindInvalid {
			t.Errorf("device %q: %v", dev, err)
		}
	}
	// the job
	s = mk(t)
	s.execFake(func(argv []string) error {
		if argv[1] == "device" {
			s.f.mu.Lock()
			s.f.show, s.f.df = showOne, dfSingle
			s.f.mu.Unlock()
		}
		return nil
	})
	if _, err := s.m.ShrinkRunner(ctx, "/dev/mapper/daten2", "/dev/sda SYS1", true); model.KindOf(err) != model.KindInvalid {
		t.Errorf("wrong disk confirmed: %v", err)
	}
	if len(s.exec) != 0 || len(s.changes()) != 0 {
		t.Fatal("refused request ran something")
	}
	r, err := s.m.ShrinkRunner(ctx, "/dev/mapper/daten2", "/dev/sdb NEW2", true)
	if err != nil {
		t.Fatal(err)
	}
	lines, err := runJob(t, r)
	if err != nil {
		t.Fatal(err, lines)
	}
	if len(s.exec) != 2 || s.exec[0][2] != "start" || s.exec[1][2] != "remove" || !hasLine(lines, "left the volume") {
		t.Errorf("exec %v / %v", s.exec, lines)
	}
	// three devices: only the removal, the mirror stays
	s = mk(t)
	s.f.show = strings.Replace(showTwo, "\tdevid    2", "\tdevid    3 size 1 used 1 path /dev/mapper/x3\n\tdevid    2", 1)
	s.f.show = strings.Replace(s.f.show, "Total devices 2", "Total devices 3", 1)
	pl, err = s.m.ShrinkPlan(ctx, "/dev/mapper/daten2")
	if err != nil || len(pl.Steps) != 2 || pl.Steps[0].ID != "device_remove" || strings.Contains(codes(pl.Warnings), "mirror_lost") {
		t.Errorf("three devices: %+v %v", pl, err)
	}
	// a failing removal keeps what exists; the job reports it
	s = mk(t)
	s.execFake(func(argv []string) error {
		if argv[1] == "device" {
			return errors.New("exit status 1")
		}
		return nil
	})
	r, _ = s.m.ShrinkRunner(ctx, "/dev/mapper/daten2", "/dev/sdb NEW2", true)
	if lines, err = runJob(t, r); err == nil || !strings.Contains(err.Error(), "device remove failed") || !hasLine(lines, "stays consistent") {
		t.Errorf("failure: %v %v", err, lines)
	}
	// cancel during the conversion runs balance cancel
	s = mk(t)
	started := make(chan struct{})
	s.m.Exec = func(argv ...string) jobs.Runner {
		return func(ctx context.Context, emit func(string)) error {
			close(started)
			<-ctx.Done()
			return ctx.Err()
		}
	}
	r, _ = s.m.ShrinkRunner(ctx, "/dev/mapper/daten2", "/dev/sdb NEW2", true)
	done := make(chan error, 1)
	go func() { _, e := runJob(t, r); done <- e }()
	<-started
	if err := s.m.Cancel(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err == nil || !strings.Contains(err.Error(), "cancelled by an administrator") {
		t.Errorf("cancel: %v", err)
	}
	if ch := strings.Join(s.changes(), "|"); !strings.Contains(ch, "btrfs balance cancel /srv/dev-disk-by-uuid-X") {
		t.Errorf("no balance cancel: %s", ch)
	}
}
