package memory

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"nasportal/internal/jobs"
	"nasportal/internal/model"
)

// fakeSys is a small simulated system below a temporary root; its command runner changes
// the files the way the real programs would.
type fakeSys struct {
	t     *testing.T
	root  string
	fs    string
	free  uint64
	total uint64
	mu    sync.Mutex
	calls []string
	fail  map[string]error // "program firstarg" -> error
	svc   *Service
}

func newFake(t *testing.T) *fakeSys {
	f := &fakeSys{t: t, root: t.TempDir(), fs: "btrfs", free: 100 * GiB, total: 200 * GiB, fail: map[string]error{}}
	f.w("proc/meminfo", meminfo(4096, 2048, 100, 3000, 0, 0))
	f.w("proc/swaps", "Filename\t\t\t\tType\t\tSize\t\tUsed\t\tPriority\n/dev/zram0\t\t\t\tpartition\t2097152\t\t100\t\t100\n")
	f.w("sys/block/zram0/disksize", "2147483648\n")
	f.w("sys/block/zram0/comp_algorithm", "lzo lzo-rle lz4 [zstd]\n")
	f.w("sys/block/zram0/mm_stat", "104857600 20971520 25165824 0 25165824 0 0 0 0\n")
	f.w("etc/systemd/zram-generator.conf", "[zram0]\nzram-size = min(ram / 2, 4096)\ncompression-algorithm = zstd\n")
	f.w("etc/fstab", "UUID=abc / btrfs defaults 0 0\n")
	for k, v := range map[string]string{"swappiness": "60", "vfs_cache_pressure": "100", "dirty_ratio": "20", "dirty_background_ratio": "10",
		"page-cluster": "3", "min_free_kbytes": "16384", "overcommit_memory": "0"} {
		f.w("proc/sys/vm/"+k, v+"\n")
	}
	f.w("sys/block/sda/queue/scheduler", "none [mq-deadline] kyber bfq\n")
	f.w("sys/block/sda/queue/rotational", "1\n")
	f.w("sys/block/loop0/queue/scheduler", "[none]\n")
	f.w("sys/block/zram0/queue/scheduler", "[none]\n")
	f.svc = &Service{Root: f.root, StateDir: filepath.Join(f.root, "state"), Run: f.cmd, Priv: f.cmd,
		Statfs: func(string) (uint64, uint64, error) { return f.free, f.total, nil }}
	return f
}

func meminfo(totalMiB, availMiB, freeMiB, cachedMiB, swapTotMiB, swapFreeMiB int) string {
	kb := func(m int) string { return strconv.Itoa(m*1024) + " kB" }
	return fmt.Sprintf("MemTotal: %s\nMemFree: %s\nMemAvailable: %s\nBuffers: 1024 kB\nCached: %s\nSwapTotal: %s\nSwapFree: %s\n",
		kb(totalMiB), kb(freeMiB), kb(availMiB), kb(cachedMiB), kb(swapTotMiB), kb(swapFreeMiB))
}

func (f *fakeSys) w(rel, content string) {
	f.t.Helper()
	p := filepath.Join(f.root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fakeSys) r(rel string) string {
	b, _ := os.ReadFile(filepath.Join(f.root, rel))
	return string(b)
}

func (f *fakeSys) has(rel string) bool {
	_, err := os.Stat(filepath.Join(f.root, rel))
	return err == nil
}

func (f *fakeSys) avail(mib int) { f.w("proc/meminfo", meminfo(4096, mib, 100, 3000, 0, 0)) }

func (f *fakeSys) called(prefix string) bool {
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			return true
		}
	}
	return false
}

func (f *fakeSys) index(prefix string) int {
	for i, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			return i
		}
	}
	return -1
}

func (f *fakeSys) cmd(ctx context.Context, stdin, name string, args ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, strings.TrimSpace(name+" "+strings.Join(args, " ")))
	key := name
	if len(args) > 0 {
		key += " " + args[0]
	}
	if err, ok := f.fail[key]; ok {
		return "", err
	}
	sparse := func(path, size string) error {
		n, _ := strconv.Atoi(strings.TrimSuffix(size, "M"))
		fh, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		defer fh.Close()
		return fh.Truncate(int64(n) * MiB)
	}
	switch name {
	case "findmnt":
		return f.fs, nil
	case "btrfs":
		if args[0] == "subvolume" {
			return "", os.MkdirAll(args[2], 0o755)
		}
		return "", sparse(args[4], args[3])
	case "fallocate":
		return "", sparse(args[2], args[1])
	case "swapon":
		path := args[len(args)-1]
		st, _ := os.Stat(path)
		sw := f.r("proc/swaps")
		sw += fmt.Sprintf("%s\t\tfile\t\t%d\t\t0\t\t10\n", strings.TrimPrefix(path, f.root), st.Size()/1024)
		f.w("proc/swaps", sw)
	case "swapoff":
		var keep []string
		for _, l := range strings.Split(f.r("proc/swaps"), "\n") {
			if l != "" && !strings.HasPrefix(l, strings.TrimPrefix(args[0], f.root)+"\t") {
				keep = append(keep, l)
			}
		}
		f.w("proc/swaps", strings.Join(keep, "\n")+"\n")
	case "sysctl":
		k, v, _ := strings.Cut(args[1], "=")
		f.w("proc/sys/vm/"+strings.TrimPrefix(k, "vm."), v+"\n")
	case "tee":
		cur := strings.TrimSpace(stdin)
		f.w(strings.TrimPrefix(args[0], f.root), "none mq-deadline kyber bfq\n")
		_ = cur
	}
	return "", nil
}

func (f *fakeSys) mustRun(r jobs.Runner) []string {
	f.t.Helper()
	var out []string
	if err := r(context.Background(), func(l string) { out = append(out, l) }); err != nil {
		f.t.Fatalf("job: %v\n%v", err, out)
	}
	return out
}

func (f *fakeSys) apply(req Request) []string {
	f.t.Helper()
	p := f.svc.Plan(context.Background(), req)
	if !p.OK {
		f.t.Fatalf("plan refused: %+v", p.Blockers)
	}
	_, run, err := f.svc.Prepare(context.Background(), req, p.Confirm, "tester")
	if err != nil {
		f.t.Fatal(err)
	}
	return f.mustRun(run)
}

func blocked(p Plan, code string) bool {
	for _, b := range p.Blockers {
		if b.Code == code {
			return true
		}
	}
	return false
}

func TestStatus(t *testing.T) {
	f := newFake(t)
	f.w("proc/4711/status", "Name:\tsmbd\nVmSwap:\t  2048 kB\n")
	f.w("proc/4711/cgroup", "0::/system.slice/smbd.service\n")
	id := strings.Repeat("ab", 32)
	f.w("proc/4712/status", "Name:\tpostgres\nVmSwap:\t 8192 kB\n")
	f.w("proc/4712/cgroup", "0::/system.slice/docker-"+id+".scope\n")
	f.w("proc/4713/status", "Name:\tidle\nVmSwap:\t 0 kB\n")
	f.svc.Names = func() map[string]string { return map[string]string{id: "paperless-db"} }
	st := f.svc.Status(context.Background())
	if !st.Enabled || st.RAM.Total != 4096*MiB || st.RAM.Available != 2048*MiB {
		t.Errorf("ram: %+v", st.RAM)
	}
	z := st.Zram
	if !z.Supported || !z.Active || z.Disksize != 2048*MiB || z.Algorithm != "zstd" || !z.AlgorithmsKnown || len(z.Algorithms) != 4 {
		t.Errorf("zram: %+v", z)
	}
	if z.Ratio != 5 || z.ConfigSize != "min(ram / 2, 4096)" || z.ConfigAlgorithm != "zstd" || z.MaxMiB != 4096 {
		t.Errorf("zram2: %+v", z)
	}
	if !st.SwapFile.Supported || st.SwapFile.Path != "/swap/swapfile" || st.SwapFile.Exists || st.SwapFile.Reserve != 5*GiB {
		t.Errorf("swapfile: %+v", st.SwapFile)
	}
	if len(st.Sysctl) != 7 || st.Sysctl[0].Key != "vm.swappiness" || st.Sysctl[0].Value != 60 || st.Sysctl[0].Changed {
		t.Errorf("sysctl: %+v", st.Sysctl)
	}
	if len(st.Schedulers) != 1 || st.Schedulers[0].Device != "sda" || st.Schedulers[0].Current != "mq-deadline" || !st.Schedulers[0].Rotational {
		t.Errorf("schedulers: %+v", st.Schedulers)
	}
	if len(st.Top) != 2 || st.Top[0].Name != "postgres" || st.Top[0].Container != "paperless-db" || st.Top[1].Unit != "smbd.service" {
		t.Errorf("top: %+v", st.Top)
	}
}

func TestStatusWithoutZramAndFiles(t *testing.T) {
	s := &Service{Root: t.TempDir(), Run: func(context.Context, string, string, ...string) (string, error) { return "", errors.New("no") }}
	st := s.Status(context.Background())
	if st.Zram.Supported || st.Zram.AlgorithmsKnown || len(st.Zram.Algorithms) == 0 || st.SwapFile.Supported || len(st.Sysctl) != 0 {
		t.Errorf("%+v", st)
	}
}

func TestZramLimitsAndAlgorithm(t *testing.T) {
	f := newFake(t)
	ctx := context.Background()
	for name, z := range map[string]ZramChange{
		"too small": {Mode: "mib", Value: 10},
		"too big":   {Mode: "mib", Value: 5000}, // RAM is 4096 MiB
		"percent":   {Mode: "percent", Value: 101},
		"mode":      {Mode: "bogus"},
		"algo":      {Algorithm: "snappy"},
		"algo evil": {Algorithm: "zstd; reboot"},
	} {
		z := z
		if p := f.svc.Plan(ctx, Request{Zram: &z}); p.OK || len(p.Blockers) == 0 {
			t.Errorf("%s: accepted: %+v", name, p)
		}
	}
	if p := f.svc.Plan(ctx, Request{Zram: &ZramChange{Mode: "mib", Value: 2048, Algorithm: "lz4"}}); !p.OK || p.Title != "zram 2048 MiB lz4" {
		t.Errorf("valid: %+v", p)
	}
	// the same as now: nothing to do
	if p := f.svc.Plan(ctx, Request{Zram: &ZramChange{Algorithm: "zstd"}}); p.OK || !blocked(p, "nothing_to_do") {
		t.Errorf("same: %+v", p)
	}
	// 8 GiB cap with a big machine
	f.w("proc/meminfo", meminfo(16384, 12000, 100, 3000, 0, 0))
	if p := f.svc.Plan(ctx, Request{Zram: &ZramChange{Mode: "mib", Value: 9000}}); p.OK {
		t.Error("9000 MiB accepted")
	}
	if p := f.svc.Plan(ctx, Request{Zram: &ZramChange{Mode: "mib", Value: 8192}}); !p.OK {
		t.Errorf("8192: %+v", p)
	}
}

func TestZramNeedsRoom(t *testing.T) {
	f := newFake(t)
	f.avail(300) // 100 MiB in zram + 256 reserve = 356 > 300
	p := f.svc.Plan(context.Background(), Request{Zram: &ZramChange{Mode: "mib", Value: 1024}})
	if p.OK || !blocked(p, "zram_no_room") {
		t.Fatalf("%+v", p)
	}
	if _, _, err := f.svc.Prepare(context.Background(), Request{Zram: &ZramChange{Mode: "mib", Value: 1024}}, p.Confirm, "u"); err == nil {
		t.Error("prepared although refused")
	}
	if f.called("swapoff") {
		t.Error("something ran")
	}
}

func TestZramApply(t *testing.T) {
	f := newFake(t)
	f.w("etc/systemd/zram-generator.conf", "[zram0]\nzram-size = min(ram / 2, 4096)\ncompression-algorithm = zstd\nswap-priority = 100\n\n[zram1]\nzram-size = 64\n")
	f.apply(Request{Zram: &ZramChange{Mode: "mib", Value: 1024, Algorithm: "lz4"}})
	conf := f.r("etc/systemd/zram-generator.conf")
	for _, want := range []string{"zram-size = 1024", "compression-algorithm = lz4", "swap-priority = 100", "[zram1]", "zram-size = 64", "Managed by"} {
		if !strings.Contains(conf, want) {
			t.Errorf("config lacks %q:\n%s", want, conf)
		}
	}
	if strings.Contains(conf, "min(ram") {
		t.Errorf("old size remains:\n%s", conf)
	}
	if !strings.Contains(f.r("etc/systemd/zram-generator.conf.vor-ananas"), "min(ram / 2, 4096)") {
		t.Error("no backup of the original")
	}
	// order: empty the device, reload, restart
	a, b, c := f.index("swapoff /dev/zram0"), f.index("systemctl daemon-reload"), f.index("systemctl restart systemd-zram-setup@zram0.service")
	if a < 0 || b <= a || c <= b || !f.called("systemctl start dev-zram0.swap") {
		t.Errorf("calls: %v", f.calls)
	}
	// a second change keeps the first backup
	f.apply(Request{Zram: &ZramChange{Mode: "percent", Value: 25}})
	if !strings.Contains(f.r("etc/systemd/zram-generator.conf"), "zram-size = min(ram * 25 / 100, 8192)") {
		t.Errorf("percent: %s", f.r("etc/systemd/zram-generator.conf"))
	}
	if !strings.Contains(f.r("etc/systemd/zram-generator.conf.vor-ananas"), "min(ram / 2, 4096)") {
		t.Error("backup was overwritten")
	}
	// off removes the section and stops the unit
	f.calls = nil
	f.apply(Request{Zram: &ZramChange{Mode: "off"}})
	if strings.Contains(f.r("etc/systemd/zram-generator.conf"), "[zram0]") || !f.called("systemctl stop systemd-zram-setup@zram0.service") || f.called("systemctl restart") {
		t.Errorf("off: %s %v", f.r("etc/systemd/zram-generator.conf"), f.calls)
	}
}

func TestSwapfileBtrfsCreateResizeRemove(t *testing.T) {
	f := newFake(t)
	ctx := context.Background()
	if p := f.svc.Plan(ctx, Request{Swapfile: &SwapChange{SizeMiB: 100}}); p.OK || !blocked(p, "swap_range") {
		t.Errorf("small: %+v", p)
	}
	if p := f.svc.Plan(ctx, Request{Swapfile: &SwapChange{SizeMiB: 20000}}); p.OK || !blocked(p, "swap_range") {
		t.Errorf("big: %+v", p)
	}
	f.apply(Request{Swapfile: &SwapChange{SizeMiB: 1024}})
	if !f.called("btrfs subvolume create "+filepath.Join(f.root, "swap")) || !f.called("btrfs filesystem mkswapfile --size 1024M "+filepath.Join(f.root, "swap/swapfile.neu")) {
		t.Errorf("calls: %v", f.calls)
	}
	st, err := os.Stat(filepath.Join(f.root, "swap/swapfile"))
	if err != nil || st.Size() != 1024*MiB || f.has("swap/swapfile.neu") {
		t.Fatalf("file: %v %v", st, err)
	}
	if !f.called("swapon -p 10 " + filepath.Join(f.root, "swap/swapfile")) {
		t.Errorf("no swapon: %v", f.calls)
	}
	fstab := f.r("etc/fstab")
	if !strings.Contains(fstab, "UUID=abc / btrfs defaults 0 0\n") || !strings.Contains(fstab, "/swap/swapfile none swap sw,pri=10 0 0 # nasportal-memory\n") {
		t.Errorf("fstab: %s", fstab)
	}
	if f.r("etc/fstab.vor-ananas") != "UUID=abc / btrfs defaults 0 0\n" {
		t.Errorf("fstab backup: %q", f.r("etc/fstab.vor-ananas"))
	}
	// the same size again: nothing
	if p := f.svc.Plan(ctx, Request{Swapfile: &SwapChange{SizeMiB: 1024}}); p.OK {
		t.Errorf("no-op accepted: %+v", p)
	}
	// grow (the old file is switched off before the new one takes its place)
	f.calls = nil
	f.apply(Request{Swapfile: &SwapChange{SizeMiB: 2048}})
	st, _ = os.Stat(filepath.Join(f.root, "swap/swapfile"))
	if st.Size() != 2048*MiB || strings.Count(f.r("etc/fstab"), "/swap/swapfile") != 1 {
		t.Errorf("grown: %v fstab %q", st.Size(), f.r("etc/fstab"))
	}
	if f.index("btrfs filesystem mkswapfile") > f.index("swapoff") || f.index("swapoff") > f.index("swapon") {
		t.Errorf("order: %v", f.calls)
	}
	// remove
	f.apply(Request{Swapfile: &SwapChange{SizeMiB: 0}})
	if f.has("swap/swapfile") || strings.Contains(f.r("etc/fstab"), "swapfile") || !strings.Contains(f.r("etc/fstab"), "UUID=abc") {
		t.Errorf("removed: fstab %q", f.r("etc/fstab"))
	}
}

func TestSwapfileExt4(t *testing.T) {
	f := newFake(t)
	f.fs = "ext4"
	f.apply(Request{Swapfile: &SwapChange{SizeMiB: 512}})
	if f.called("btrfs") || !f.called("fallocate -l 512M "+filepath.Join(f.root, "swapfile.neu")) || !f.called("mkswap "+filepath.Join(f.root, "swapfile.neu")) {
		t.Errorf("calls: %v", f.calls)
	}
	if !f.has("swapfile") || !strings.Contains(f.r("etc/fstab"), "/swapfile none swap") {
		t.Errorf("fstab %q", f.r("etc/fstab"))
	}
	st, _ := os.Stat(filepath.Join(f.root, "swapfile"))
	if st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode())
	}
}

func TestSwapfileUnsupportedFS(t *testing.T) {
	f := newFake(t)
	f.fs = "zfs"
	if p := f.svc.Plan(context.Background(), Request{Swapfile: &SwapChange{SizeMiB: 512}}); p.OK || !blocked(p, "swap_unsupported") {
		t.Errorf("%+v", p)
	}
}

func TestSwapfileNeedsSpace(t *testing.T) {
	f := newFake(t)
	f.free, f.total = 5*GiB+500*MiB, 100*GiB // reserve = 5 GiB
	if p := f.svc.Plan(context.Background(), Request{Swapfile: &SwapChange{SizeMiB: 1024}}); p.OK || !blocked(p, "swap_no_space") {
		t.Errorf("%+v", p)
	}
	if p := f.svc.Plan(context.Background(), Request{Swapfile: &SwapChange{SizeMiB: 256}}); !p.OK {
		t.Errorf("256: %+v", p)
	}
	// small disk: the reserve is 10 %
	f.free, f.total = 1*GiB, 4*GiB // reserve 409 MiB
	if p := f.svc.Plan(context.Background(), Request{Swapfile: &SwapChange{SizeMiB: 512}}); !p.OK {
		t.Errorf("small disk: %+v", p)
	}
	if p := f.svc.Plan(context.Background(), Request{Swapfile: &SwapChange{SizeMiB: 800}}); p.OK {
		t.Errorf("small disk 800: %+v", p)
	}
}

func TestSwapfileInUseMustFit(t *testing.T) {
	f := newFake(t)
	f.apply(Request{Swapfile: &SwapChange{SizeMiB: 2048}})
	// 1.5 GiB of the file is in use, free RAM is only 1 GiB
	sw := strings.Replace(f.r("proc/swaps"), "\t\t0\t\t10", fmt.Sprintf("\t\t%d\t\t10", 1536*1024), 1)
	f.w("proc/swaps", sw)
	f.avail(1024)
	for _, c := range []*SwapChange{{SizeMiB: 0}, {SizeMiB: 1024}, {SizeMiB: 4096}} {
		p := f.svc.Plan(context.Background(), Request{Swapfile: c})
		if p.OK || !blocked(p, "swap_in_use") {
			t.Errorf("%+v: %+v", c, p)
		}
	}
	f.avail(3000)
	if p := f.svc.Plan(context.Background(), Request{Swapfile: &SwapChange{SizeMiB: 0}}); !p.OK || len(p.Warnings) == 0 {
		t.Errorf("fits: %+v", p)
	}
}

func TestSwapfileJobFailsCleanly(t *testing.T) {
	f := newFake(t)
	f.apply(Request{Swapfile: &SwapChange{SizeMiB: 512}})
	f.fail["swapoff "+filepath.Join(f.root, "swap/swapfile")] = errors.New("busy")
	req := Request{Swapfile: &SwapChange{SizeMiB: 1024}}
	p := f.svc.Plan(context.Background(), req)
	_, run, err := f.svc.Prepare(context.Background(), req, p.Confirm, "u")
	if err != nil {
		t.Fatal(err)
	}
	if err := run(context.Background(), func(string) {}); err == nil {
		t.Fatal("no error")
	}
	st, _ := os.Stat(filepath.Join(f.root, "swap/swapfile"))
	if st.Size() != 512*MiB || f.has("swap/swapfile.neu") {
		t.Errorf("the old file must stay, the new one must go: %v", st.Size())
	}
}

func TestSwapfileCancelBeforeSwitch(t *testing.T) {
	f := newFake(t)
	req := Request{Swapfile: &SwapChange{SizeMiB: 512}}
	p := f.svc.Plan(context.Background(), req)
	_, run, _ := f.svc.Prepare(context.Background(), req, p.Confirm, "u")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := run(ctx, func(string) {}); err == nil {
		t.Fatal("no error")
	}
	if f.has("swap/swapfile") || f.has("swap/swapfile.neu") || f.called("swapon") {
		t.Error("something was switched")
	}
}

func TestSysctlBounds(t *testing.T) {
	f := newFake(t)
	ctx := context.Background()
	bad := []map[string]int64{
		{"vm.swappiness": 201}, {"vm.swappiness": -1}, {"vm.vfs_cache_pressure": 0}, {"vm.vfs_cache_pressure": 1001},
		{"vm.dirty_ratio": 61}, {"vm.page-cluster": 7}, {"vm.overcommit_memory": 3},
		{"vm.min_free_kbytes": 64}, {"vm.min_free_kbytes": 4096 * 1024 / 20 * 2}, // 5 % of 4 GiB = 209715 KiB
		{"kernel.panic": 1}, {"vm.nr_hugepages": 5}, {"vm.swappiness; reboot": 1},
		{"vm.dirty_background_ratio": 30}, // above dirty_ratio (20)
	}
	for _, m := range bad {
		if p := f.svc.Plan(ctx, Request{Sysctl: m}); p.OK {
			t.Errorf("accepted %v", m)
		}
	}
	for _, m := range []map[string]int64{{"vm.swappiness": 200}, {"vm.swappiness": 0}, {"vm.min_free_kbytes": 65536},
		{"vm.dirty_ratio": 40, "vm.dirty_background_ratio": 30}, {"vm.page-cluster": 0}, {"vm.overcommit_memory": 1}} {
		if p := f.svc.Plan(ctx, Request{Sysctl: m}); !p.OK {
			t.Errorf("refused %v: %+v", m, p.Blockers)
		}
	}
	// lowering the ratio under the background value
	if p := f.svc.Plan(ctx, Request{Sysctl: map[string]int64{"vm.dirty_ratio": 5}}); p.OK || !blocked(p, "dirty_order") {
		t.Errorf("%+v", p)
	}
	if p := f.svc.Plan(ctx, Request{Sysctl: map[string]int64{"vm.overcommit_memory": 2}}); !p.OK || p.Warnings[0].Code != "overcommit2" {
		t.Errorf("overcommit 2: %+v", p)
	}
	if p := f.svc.Plan(ctx, Request{Sysctl: map[string]int64{"vm.swappiness": 10}, SysctlReset: []string{"vm.swappiness"}}); p.OK {
		t.Error("set and reset of one key accepted")
	}
}

func TestSysctlApplyReplacesSwappinessAndResets(t *testing.T) {
	f := newFake(t)
	f.w("etc/sysctl.d/90-ananas-swap.conf", "# swap set-up\nvm.swappiness = 100\n")
	f.w("proc/sys/vm/swappiness", "100\n")
	st := f.svc.Status(context.Background())
	if st.Sysctl[0].Persisted == nil || *st.Sysctl[0].Persisted != 100 {
		t.Fatalf("persisted: %+v", st.Sysctl[0])
	}
	f.apply(Request{Sysctl: map[string]int64{"vm.swappiness": 30, "vm.vfs_cache_pressure": 50}})
	conf := f.r("etc/sysctl.d/91-ananas-memory.conf")
	if !strings.Contains(conf, "vm.swappiness = 30\n") || !strings.Contains(conf, "vm.vfs_cache_pressure = 50\n") {
		t.Errorf("91: %q", conf)
	}
	if strings.Contains(f.r("etc/sysctl.d/90-ananas-swap.conf"), "swappiness") || !strings.Contains(f.r("etc/sysctl.d/90-ananas-swap.conf"), "# swap set-up") {
		t.Errorf("90: %q", f.r("etc/sysctl.d/90-ananas-swap.conf"))
	}
	if f.r("proc/sys/vm/swappiness") != "30\n" || !f.called("sysctl -w vm.vfs_cache_pressure=50") {
		t.Errorf("runtime: %q %v", f.r("proc/sys/vm/swappiness"), f.calls)
	}
	// the value in the old swap file was not noted (it was not ours to remember): the kernel default applies
	st = f.svc.Status(context.Background())
	if st.Sysctl[0].Default != 60 || !st.Sysctl[0].Changed || st.Sysctl[1].Default != 100 {
		t.Errorf("defaults: %+v", st.Sysctl[:2])
	}
	// reset: line removed, runtime back to the remembered value
	f.apply(Request{SysctlReset: []string{"vm.swappiness"}})
	if strings.Contains(f.r("etc/sysctl.d/91-ananas-memory.conf"), "swappiness") || f.r("proc/sys/vm/swappiness") != "60\n" {
		t.Errorf("reset: %q %q", f.r("etc/sysctl.d/91-ananas-memory.conf"), f.r("proc/sys/vm/swappiness"))
	}
	// resetting the last value removes the file
	f.apply(Request{SysctlReset: []string{"vm.vfs_cache_pressure"}})
	if f.has("etc/sysctl.d/91-ananas-memory.conf") || f.r("proc/sys/vm/vfs_cache_pressure") != "100\n" {
		t.Errorf("file remains: %q", f.r("etc/sysctl.d/91-ananas-memory.conf"))
	}
	// nothing to reset now
	if p := f.svc.Plan(context.Background(), Request{SysctlReset: []string{"vm.vfs_cache_pressure"}}); p.OK {
		t.Errorf("%+v", p)
	}
}

func TestSchedulerRules(t *testing.T) {
	f := newFake(t)
	ctx := context.Background()
	for name, m := range map[string]map[string]string{
		"unknown scheduler": {"sda": "cfq"}, "partition": {"sda1": "bfq"}, "zram": {"zram0": "none"}, "loop": {"loop0": "none"}, "path": {"../sda": "bfq"},
	} {
		if p := f.svc.Plan(ctx, Request{Scheduler: m}); p.OK {
			t.Errorf("%s accepted", name)
		}
	}
	f.apply(Request{Scheduler: map[string]string{"sda": "bfq"}})
	rules := f.r("etc/udev/rules.d/60-ananas-ioscheduler.rules")
	if !strings.Contains(rules, `KERNEL=="sda"`) || !strings.Contains(rules, `ATTR{queue/scheduler}="bfq"`) {
		t.Errorf("rules: %q", rules)
	}
	if !f.called("tee " + filepath.Join(f.root, "sys/block/sda/queue/scheduler")) {
		t.Errorf("calls: %v", f.calls)
	}
	st := f.svc.Status(ctx)
	if st.Schedulers[0].Persisted != "bfq" || st.Schedulers[0].Default != "mq-deadline" {
		t.Errorf("status: %+v", st.Schedulers[0])
	}
	f.apply(Request{SchedulerReset: []string{"sda"}})
	if f.has("etc/udev/rules.d/60-ananas-ioscheduler.rules") {
		t.Error("rule remains")
	}
}

func TestRevert(t *testing.T) {
	f := newFake(t)
	f.w("etc/sysctl.d/90-ananas-swap.conf", "vm.swappiness = 100\n")
	f.w("proc/sys/vm/swappiness", "100\n")
	origConf := f.r("etc/systemd/zram-generator.conf")
	if _, _, err := f.svc.PrepareRevert("x"); err == nil {
		t.Error("revert without a change")
	}
	req := Request{
		Zram:      &ZramChange{Mode: "mib", Value: 512},
		Swapfile:  &SwapChange{SizeMiB: 512},
		Sysctl:    map[string]int64{"vm.swappiness": 10},
		Scheduler: map[string]string{"sda": "bfq"},
	}
	f.apply(req)
	st := f.svc.Status(context.Background())
	if st.Revert == nil || st.Revert.User != "tester" || st.Revert.Title == "" {
		t.Fatalf("revert info: %+v", st.Revert)
	}
	if _, _, err := f.svc.PrepareRevert("something else"); err == nil {
		t.Error("revert with a wrong confirmation")
	}
	f.calls = nil
	_, run, err := f.svc.PrepareRevert(st.Revert.Title)
	if err != nil {
		t.Fatal(err)
	}
	f.mustRun(run)
	if f.r("etc/systemd/zram-generator.conf") != origConf {
		t.Errorf("zram config: %q", f.r("etc/systemd/zram-generator.conf"))
	}
	if f.r("etc/sysctl.d/90-ananas-swap.conf") != "vm.swappiness = 100\n" || f.has("etc/sysctl.d/91-ananas-memory.conf") || f.r("proc/sys/vm/swappiness") != "100\n" {
		t.Errorf("sysctl: 90=%q 91=%v run=%q", f.r("etc/sysctl.d/90-ananas-swap.conf"), f.has("etc/sysctl.d/91-ananas-memory.conf"), f.r("proc/sys/vm/swappiness"))
	}
	if f.has("etc/udev/rules.d/60-ananas-ioscheduler.rules") || f.has("swap/swapfile") || strings.Contains(f.r("etc/fstab"), "swapfile") {
		t.Error("scheduler rule, swap file or fstab line remain")
	}
	if !f.called("systemctl restart systemd-zram-setup@zram0.service") {
		t.Errorf("zram not restarted: %v", f.calls)
	}
	if f.svc.Status(context.Background()).Revert != nil {
		t.Error("the undo is offered twice")
	}
	if o := f.svc.loadOriginals(); len(o) != 0 {
		t.Errorf("originals: %v", o)
	}
}

func TestApplyNeedsMatchingConfirmation(t *testing.T) {
	f := newFake(t)
	req := Request{Sysctl: map[string]int64{"vm.swappiness": 10}}
	if _, _, err := f.svc.Prepare(context.Background(), req, "", "u"); model.KindOf(err) != model.KindInvalid {
		t.Errorf("empty: %v", err)
	}
	if _, _, err := f.svc.Prepare(context.Background(), req, "vm.swappiness=11", "u"); err == nil {
		t.Error("other text accepted")
	}
	if _, _, err := f.svc.Prepare(context.Background(), Request{}, "", "u"); err == nil {
		t.Error("empty request accepted")
	}
	for _, c := range f.calls {
		if !strings.HasPrefix(c, "findmnt") {
			t.Errorf("calls: %v", f.calls)
		}
	}
	if false {
		t.Errorf("calls: %v", f.calls)
	}
}

func TestParsersAndEditors(t *testing.T) {
	if got := editZramConf("", false, "512", "zstd"); !strings.Contains(got, "[zram0]\nzram-size = 512\ncompression-algorithm = zstd\n") {
		t.Errorf("new file: %q", got)
	}
	if got := editZramConf("[zram1]\nzram-size = 1\n", false, "", "lz4"); !strings.Contains(got, "[zram1]") || strings.Contains(got, "zram-size = \n") || !strings.Contains(got, "compression-algorithm = lz4") {
		t.Errorf("keep size: %q", got)
	}
	if got := dropConfLines("# c\nvm.a = 1\nvm.b = 2\n", "vm.a"); got != "# c\nvm.b = 2\n" {
		t.Errorf("drop: %q", got)
	}
	if got := setConfLines("# c\nvm.a = 1\n", map[string]int64{"vm.a": 5, "vm.c": 7}); got != "# c\nvm.a = 5\nvm.c = 7\n" {
		t.Errorf("set: %q", got)
	}
	if got := fstabSet("a / ext4 defaults 0 0\n/swapfile none swap sw 0 0\n", "/swapfile"); got != "a / ext4 defaults 0 0\n/swapfile none swap sw,pri=10 0 0 # nasportal-memory\n" {
		t.Errorf("fstab adopt: %q", got)
	}
	if got := fstabDrop("a / ext4 defaults 0 0\n/swapfile none swap sw 0 0\n/swapfile2 none swap sw 0 0\n", "/swapfile"); got != "a / ext4 defaults 0 0\n/swapfile2 none swap sw 0 0\n" {
		t.Errorf("fstab drop: %q", got)
	}
	d := defs(512 * MiB)
	mf, _ := findDef(d, "vm.min_free_kbytes")
	if mf.def != 2896 || mf.max != 26214 {
		t.Errorf("min_free_kbytes for 512 MiB: %+v", mf)
	}
}
