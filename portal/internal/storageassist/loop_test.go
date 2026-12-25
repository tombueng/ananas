package storageassist

// Real btrfs, LUKS and sfdisk on loop devices. Skipped unless ANANAS_LOOP_TESTS=1
// and running as root; only devices the test created are ever used.
//
//	go test -c -o loop.test ./internal/storageassist
//	sudo ANANAS_LOOP_TESTS=1 ./loop.test -test.run Loop -test.v

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"nasportal/internal/model"
	"nasportal/internal/sysexec"
)

type loopEnv struct {
	t     *testing.T
	dir   string
	devs  map[string]string // loop device -> image file
	mu    sync.Mutex
	mount []string
	maps  []string
}

func skipUnlessLoop(t *testing.T) {
	t.Helper()
	if os.Getenv("ANANAS_LOOP_TESTS") != "1" || os.Geteuid() != 0 {
		t.Skip("loop-device tests need ANANAS_LOOP_TESTS=1 and root")
	}
	for _, tool := range []string{"losetup", "mkfs.btrfs", "btrfs", "cryptsetup", "sfdisk", "wipefs", "udevadm", "mount", "umount", "lsblk"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not installed", tool)
		}
	}
}

func (e *loopEnv) sh(name string, args ...string) string {
	e.t.Helper()
	out, err := sysexec.Run(context.Background(), "", name, args...)
	if err != nil {
		e.t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
	return out
}

func newLoopEnv(t *testing.T) *loopEnv {
	skipUnlessLoop(t)
	base := os.Getenv("ANANAS_LOOP_DIR")
	if base == "" {
		base = t.TempDir()
	}
	if err := os.MkdirAll(base, 0o755); err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp(base, "loop")
	if err != nil {
		t.Fatal(err)
	}
	e := &loopEnv{t: t, dir: dir, devs: map[string]string{}}
	t.Cleanup(e.cleanup)
	return e
}

// newLoop makes a sparse image and attaches it with partition scanning.
func (e *loopEnv) newLoop(mib int) string {
	f := filepath.Join(e.dir, fmt.Sprintf("img%d.raw", len(e.devs)))
	fh, err := os.Create(f)
	if err != nil {
		e.t.Fatal(err)
	}
	if err := fh.Truncate(int64(mib) << 20); err != nil {
		e.t.Fatal(err)
	}
	fh.Close()
	dev := strings.TrimSpace(e.sh("losetup", "--find", "--show", "--partscan", f))
	e.mu.Lock()
	e.devs[dev] = f
	e.mu.Unlock()
	return dev
}

func (e *loopEnv) ours(dev string) {
	e.t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, ok := e.devs[dev]; !ok {
		e.t.Fatalf("%s is not a loop device of this test", dev)
	}
}

func (e *loopEnv) detach(dev string) {
	e.ours(dev)
	e.sh("losetup", "--detach", dev)
	e.mu.Lock()
	delete(e.devs, dev)
	e.mu.Unlock()
}

func (e *loopEnv) cleanup() {
	run := func(name string, args ...string) { _, _ = sysexec.Run(context.Background(), "", name, args...) }
	for i := len(e.mount) - 1; i >= 0; i-- {
		run("umount", "--lazy", e.mount[i])
	}
	// a desktop automounter may have mounted a partition of ours
	if data, err := os.ReadFile("/proc/self/mounts"); err == nil {
		for _, l := range strings.Split(string(data), "\n") {
			f := strings.Fields(l)
			if len(f) < 2 {
				continue
			}
			for d := range e.devs {
				if strings.HasPrefix(f[0], d) {
					run("umount", "--lazy", f[1])
				}
			}
		}
	}
	for _, m := range e.maps {
		run("cryptsetup", "close", m)
	}
	// containers opened by the assistant are named after the test labels
	for _, m := range []string{"lenc_1", "lenc_2", "ltest2"} {
		run("cryptsetup", "close", m)
	}
	run("udevadm", "settle")
	for d := range e.devs {
		run("losetup", "--detach", d)
	}
	os.RemoveAll(e.dir)
}

func (e *loopEnv) mounted(mp string) { e.mount = append(e.mount, mp) }

func (e *loopEnv) manager(mount, mapper string) *Manager {
	key := filepath.Join(e.dir, "daten.key")
	if _, err := os.Stat(key); err != nil {
		k := make([]byte, 64)
		rand.Read(k)
		os.WriteFile(key, k, 0o400)
	}
	trace := filepath.Join(e.dir, "trace")
	os.MkdirAll(trace, 0o755)
	os.WriteFile(filepath.Join(trace, "job.ok"), nil, 0o644)
	return &Manager{
		S: Settings{Enabled: true, Mount: mount, KeyFile: key, Mapper: mapper, Crypttab: filepath.Join(e.dir, "crypttab"),
			Transports: []string{"sata"}, MaxBackupAge: 24 * time.Hour, TraceDir: trace},
		AllowLoop:  true,
		MountRoots: []string{e.dir},
		PollEvery:  200 * time.Millisecond,
	}
}

func (e *loopEnv) job(r func(context.Context, func(string)) error) []string {
	e.t.Helper()
	var lines []string
	var mu sync.Mutex
	if err := r(context.Background(), func(l string) { mu.Lock(); lines = append(lines, l); mu.Unlock() }); err != nil {
		e.t.Fatalf("job failed: %v\n%s", err, strings.Join(lines, "\n"))
	}
	return lines
}

func confirmFor(devs ...string) string {
	var p []string
	for _, d := range devs {
		p = append(p, d+" "+strings.TrimPrefix(d, "/dev/"))
	}
	return strings.Join(p, ", ")
}

func TestLoopDiskManagerAndVolumes(t *testing.T) {
	e := newLoopEnv(t)
	ctx := context.Background()
	// the data volume of this test: one btrfs on a loop device
	main := e.newLoop(600)
	e.sh("mkfs.btrfs", "-q", main)
	mainMp := filepath.Join(e.dir, "main")
	os.MkdirAll(mainMp, 0o755)
	e.sh("mount", "-t", "btrfs", main, mainMp)
	e.mounted(mainMp)
	m := e.manager(mainMp, "ltest2")

	l1, l2 := e.newLoop(600), e.newLoop(600)

	// disk manager: the volume device is locked, fresh devices are free
	dm, err := m.Disks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if dm.Error != "" {
		t.Fatalf("the data volume of the test is not readable: %s", dm.Error)
	}
	by := map[string]model.ManagedDisk{}
	for _, d := range dm.Disks {
		by[d.Path] = d
	}
	if d := by[main]; !d.Locked || len(d.Actions) != 0 {
		t.Errorf("volume device not locked: %+v", d)
	}
	if d := by[l1]; d.Locked || !d.NewVolume || d.Role != model.DiskRoleFree {
		t.Errorf("fresh loop device: %+v", d)
	}
	// real mounts of this machine are never changed: the test only names its own devices
	e.ours(l1)
	e.ours(l2)

	// gpt, partition, wipe on a real kernel
	if err := m.DiskOp(ctx, "gpt", l1, confirmFor(l1), DiskOpParams{}); err != nil {
		t.Fatal(err)
	}
	if err := m.DiskOp(ctx, "partition", l1, confirmFor(l1), DiskOpParams{SizeMiB: 100, Type: "linux", Name: "first"}); err != nil {
		t.Fatal(err)
	}
	if err := m.DiskOp(ctx, "partition", l1, confirmFor(l1), DiskOpParams{Type: "linux", Name: "rest"}); err != nil {
		t.Fatal(err)
	}
	dm, _ = m.Disks(ctx)
	for _, d := range dm.Disks {
		if d.Path == l1 && (len(d.Children) != 2 || d.PartTable != "gpt") {
			t.Fatalf("after gpt and two partitions: %+v", d)
		}
	}
	e.sh("mkswap", PartitionN(l1, 2)) // a signature to wipe (a file system would be mounted by a desktop's automounter)
	if err := m.DiskOp(ctx, "wipe", l1, confirmFor(l1), DiskOpParams{}); err != nil {
		t.Fatal(err)
	}
	dm, _ = m.Disks(ctx)
	for _, d := range dm.Disks {
		if d.Path == l1 && (len(d.Children) != 0 || d.PartTable != "" || d.FSType != "") {
			t.Fatalf("after wipe: %+v", d)
		}
	}

	// a RAID1 volume without LUKS, data on it
	mp1 := filepath.Join(e.dir, "v1")
	p := VolumeParams{Profile: "raid1", Devices: []string{l1, l2}, Label: "lraid", Mount: mp1}
	pl, err := m.VolumePlan(ctx, p)
	if err != nil || !pl.Allowed {
		t.Fatalf("%+v %v", pl, err)
	}
	r, err := m.VolumeRunner(ctx, p, confirmFor(l2, l1))
	if err != nil {
		t.Fatal(err)
	}
	lines := e.job(r)
	e.mounted(mp1)
	if !hasLine(lines, "proposal fstab: UUID=") {
		t.Errorf("no fstab proposal:\n%s", strings.Join(lines, "\n"))
	}
	out := e.sh("btrfs", "filesystem", "df", "-b", mp1)
	pr := ParseFSDf(out)
	if !AllMirrored(pr.Data) || !AllMirrored(pr.Metadata) {
		t.Fatalf("not RAID1: %s", out)
	}
	payload := make([]byte, 20<<20)
	rand.Read(payload)
	file := filepath.Join(mp1, "payload")
	os.WriteFile(file, payload, 0o644)
	e.sh("sync")
	sum := sha256.Sum256(payload)

	// shrink to one device with the volume as data volume of a second manager
	m2 := e.manager(mp1, "ltest2")
	sp, err := m2.ShrinkPlan(ctx, PartitionPath(l2))
	if err != nil || !sp.Allowed || sp.Confirm != l2+" "+strings.TrimPrefix(l2, "/dev/") {
		t.Fatalf("shrink plan: %+v %v", sp, err)
	}
	r, err = m2.ShrinkRunner(ctx, PartitionPath(l2), sp.Confirm, false)
	if err != nil {
		t.Fatal(err)
	}
	lines = e.job(r)
	if !hasLine(lines, "left the volume") {
		t.Errorf("job output:\n%s", strings.Join(lines, "\n"))
	}
	w, err := m2.readFS(ctx)
	if err != nil || len(w.devices) != 1 || AnyMirrored(w.profiles.Data) {
		t.Fatalf("after shrink: %+v %v", w, err)
	}
	got, _ := os.ReadFile(file)
	if sha256.Sum256(got) != sum {
		t.Error("data changed during the reduction")
	}
	// the removed disk can be cleared in the disk manager (it is not mounted)
	if err := m2.DiskOp(ctx, "wipe", l2, confirmFor(l2), DiskOpParams{}); err != nil {
		t.Fatalf("wipe of the removed disk: %v", err)
	}
	e.sh("umount", mp1)
	e.mount = e.mount[:len(e.mount)-1]
}

// LUKS2 RAID1, lose a disk, mount degraded, replace it
func TestLoopEncryptedReplace(t *testing.T) {
	e := newLoopEnv(t)
	ctx := context.Background()
	mainDev := e.newLoop(600)
	e.sh("mkfs.btrfs", "-q", mainDev)
	mainMp := filepath.Join(e.dir, "main")
	os.MkdirAll(mainMp, 0o755)
	e.sh("mount", "-t", "btrfs", mainDev, mainMp)
	e.mounted(mainMp)
	m := e.manager(mainMp, "ltest2")

	a, b, c := e.newLoop(700), e.newLoop(700), e.newLoop(700)
	mp := filepath.Join(e.dir, "enc")
	p := VolumeParams{Profile: "raid1", Devices: []string{a, b}, Encrypt: true, Label: "lenc", Mount: mp}
	r, err := m.VolumeRunner(ctx, p, confirmFor(a, b))
	if err != nil {
		t.Fatal(err)
	}
	lines := e.job(r)
	e.mounted(mp)
	if !hasLine(lines, "proposal crypttab: lenc_1 UUID=") || !hasLine(lines, "proposal crypttab: lenc_2 UUID=") {
		t.Errorf("crypttab proposals missing:\n%s", strings.Join(lines, "\n"))
	}
	payload := make([]byte, 16<<20)
	rand.Read(payload)
	file := filepath.Join(mp, "payload")
	os.WriteFile(file, payload, 0o644)
	e.sh("sync")
	sum := sha256.Sum256(payload)

	// lose the second disk
	e.sh("umount", mp)
	e.mount = e.mount[:len(e.mount)-1]
	e.sh("cryptsetup", "close", "lenc_2")
	e.detach(b)
	e.sh("mount", "-t", "btrfs", "-o", "degraded", "/dev/mapper/lenc_1", mp)
	e.mounted(mp)

	// the new disk gets the lost container's name
	m2 := e.manager(mp, "lenc_2")
	rp, err := m2.ReplacePlan(ctx, c, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !rp.Allowed {
		t.Fatalf("replace plan blocked: %s\n%+v", codes(rp.Blockers), rp)
	}
	if err := m2.ReplacePrepare(ctx, c, confirmFor(c)); err != nil {
		t.Fatal(err)
	}
	uuid := strings.TrimSpace(e.sh("cryptsetup", "luksUUID", PartitionPath(c)))
	os.WriteFile(m2.S.Crypttab, []byte("lenc_2 UUID="+uuid+" "+m2.S.KeyFile+" luks,discard\n"), 0o644)
	rr, err := m2.ReplaceRunner(ctx, c, 0, confirmFor(c), false)
	if err != nil {
		t.Fatal(err)
	}
	lines = e.job(rr)
	if !hasLine(lines, "mirrored again") {
		t.Errorf("job output:\n%s", strings.Join(lines, "\n"))
	}
	w, err := m2.readFS(ctx)
	if err != nil || len(w.devices) != 2 || w.missing != 0 || !AllMirrored(w.profiles.Data) {
		t.Fatalf("after replace: %+v %v", w, err)
	}
	got, _ := os.ReadFile(file)
	if sha256.Sum256(got) != sum {
		t.Error("data changed during the replacement")
	}
	e.sh("btrfs", "scrub", "start", "-B", mp)
}
