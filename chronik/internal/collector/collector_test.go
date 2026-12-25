package collector

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"ananas-chronik/internal/store"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func value(ps []store.Point, n string) (float64, bool) {
	for _, p := range ps {
		if p.Series == n {
			return p.Value, true
		}
	}
	return 0, false
}

func TestSystem(t *testing.T) {
	r := t.TempDir()
	stat := func(busy, idle uint64) string {
		return "cpu  " + itoa(busy) + " 0 0 " + itoa(idle) + " 0 0 0 0 0 0\ncpu0 1 1 1 1\n"
	}
	write(t, r+"/proc/stat", stat(100, 900))
	write(t, r+"/proc/loadavg", "0.52 0.40 0.30 1/200 999\n")
	write(t, r+"/proc/meminfo", "MemTotal: 1000 kB\nMemAvailable: 400 kB\nSwapTotal: 200 kB\nSwapFree: 150 kB\n")
	write(t, r+"/sys/class/net/eth0/device/x", "")
	write(t, r+"/sys/class/net/eth0/statistics/rx_bytes", "1000\n")
	write(t, r+"/sys/class/net/eth0/statistics/tx_bytes", "500\n")
	write(t, r+"/sys/class/net/wg-x/statistics/rx_bytes", "10\n")
	write(t, r+"/sys/class/net/br0/statistics/rx_bytes", "10\n")
	write(t, r+"/sys/class/net/veth1/statistics/rx_bytes", "10\n")
	write(t, r+"/sys/block/sda/stat", "1 0 2000 0 1 0 4000 0 0 0 0\n")
	write(t, r+"/sys/block/dm-0/stat", "1 0 2000 0 1 0 4000 0 0 0 0\n")
	write(t, r+"/sys/class/hwmon/hwmon0/name", "f1072004mdiomii01\n")
	write(t, r+"/sys/class/hwmon/hwmon0/temp1_input", "99000\n")
	write(t, r+"/sys/class/hwmon/hwmon2/name", "f1018300.thermal\n")
	write(t, r+"/sys/class/hwmon/hwmon2/temp1_input", "68933\n")
	write(t, r+"/sys/class/hwmon/hwmon3/name", "drivetemp\n")
	write(t, r+"/sys/class/hwmon/hwmon3/temp1_input", "34000\n")
	os.MkdirAll(r+"/sys/class/hwmon/hwmon3/device/block/sda", 0o755)

	s := &System{Root: r}
	t0 := time.Unix(1_800_000_000, 0)
	p1 := s.Measure(t0)
	if v, _ := value(p1, "sys.temp.cpu"); v != 68.9 {
		t.Errorf("CPU temperature %v (the mdio PHY must not win)", v)
	}
	if v, _ := value(p1, "sys.disk.sda.temp"); v != 34 {
		t.Errorf("Plattentemperatur %v", v)
	}
	if v, _ := value(p1, "sys.mem_used"); v != 600*1024 {
		t.Errorf("Speicher %v", v)
	}
	if v, _ := value(p1, "sys.swap"); v != 50*1024 {
		t.Errorf("Swap %v", v)
	}
	if _, ok := value(p1, "sys.cpu"); ok {
		t.Error("CPU braucht zwei Messungen")
	}
	// second measurement after 60 s
	write(t, r+"/proc/stat", stat(130, 970)) // 100 Ticks: 30 used
	write(t, r+"/sys/class/net/eth0/statistics/rx_bytes", "7000\n")
	write(t, r+"/sys/block/sda/stat", "1 0 2120 0 1 0 4000 0 0 0 0\n")
	p2 := s.Measure(t0.Add(60 * time.Second))
	if v, _ := value(p2, "sys.cpu"); v != 30 {
		t.Errorf("CPU %v", v)
	}
	if v, _ := value(p2, "net.eth0.rx"); v != 100 {
		t.Errorf("rx %v", v)
	}
	if v, _ := value(p2, "disk.sda.read"); v != 1024 {
		t.Errorf("Lesen %v", v)
	}
	if _, ok := value(p2, "net.wg-x.rx"); !ok {
		t.Error("wg interface is missing")
	}
	for _, n := range []string{"net.br0.rx", "net.veth1.rx", "disk.dm-0.read"} {
		if _, ok := value(p2, n); ok {
			t.Errorf("%s must not be measured", n)
		}
	}
	if v, ok := value(p2, "fs.root.used"); !ok || v <= 0 {
		t.Errorf("fs.root.used %v %v", v, ok)
	}
}

func itoa(n uint64) string { return strconv.FormatUint(n, 10) }

func TestUnitName(t *testing.T) {
	id := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	names := map[string]string{id: "immich_server"}
	for in, want := range map[string]string{
		"nasportal.service":                        "nasportal",
		"docker-" + id + ".scope":                  "immich_server",
		"docker-ffff" + id[4:] + ".scope":          "docker-ffff456789ab",
		`machine-qemu\x2d1\x2dhomeassistant.scope`: "vm-homeassistant",
		"run-u123.service":                         "",
		"systemd-journald.service":                 "systemd-journald",
		"dev-zram0.swap":                           "dev-zram0.swap",
	} {
		if got := UnitName(in, names); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
}

func TestProcesses(t *testing.T) {
	r := t.TempDir()
	cg := r + "/sys/fs/cgroup/system.slice/"
	unit := func(n string, cpuUs, mem, inactive int) {
		write(t, cg+n+"/cpu.stat", "usage_usec "+itoa(uint64(cpuUs))+"\nuser_usec 1\n")
		write(t, cg+n+"/memory.current", itoa(uint64(mem))+"\n")
		write(t, cg+n+"/memory.stat", "anon 1\ninactive_file "+itoa(uint64(inactive))+"\n")
	}
	unit("busy.service", 0, 50<<20, 0)
	unit("still.service", 0, 1<<20, 0)
	unit("cache.service", 0, 100<<20, 99<<20)
	unit("run-u1.service", 0, 500<<20, 0)
	write(t, cg+"x.slice/in.service/cpu.stat", "usage_usec 0\n")
	write(t, cg+"x.slice/in.service/memory.current", "20971520\n")
	write(t, r+"/sys/fs/cgroup/machine.slice/machine-qemu\\x2d1\\x2dha.scope/cpu.stat", "usage_usec 0\n")
	write(t, r+"/sys/fs/cgroup/machine.slice/machine-qemu\\x2d1\\x2dha.scope/memory.current", "2147483648\n")
	names := r + "/namen.tsv"

	p := &Processes{Root: r, NamesFile: names, MinCPU: 1, MinMem: 8 << 20, MaxCount: 10, CPUs: 2}
	t0 := time.Unix(1_800_000_000, 0)
	if ps := p.Measure(t0); ps != nil {
		t.Fatalf("first measurement without rate: %v", ps)
	}
	// busy: 60 s * 2 CPUs; uses 12 CPU seconds -> 10 % of the machine
	unit("busy.service", 12_000_000, 50<<20, 0)
	write(t, cg+"x.slice/in.service/cpu.stat", "usage_usec 1200000\n")
	ps := p.Measure(t0.Add(time.Minute))
	if v, _ := value(ps, "proc.busy.cpu"); v != 10 {
		t.Errorf("busy.cpu %v", v)
	}
	if v, _ := value(ps, "proc.busy.mem"); v != 50<<20 {
		t.Errorf("busy.mem %v", v)
	}
	if v, _ := value(ps, "proc.in.cpu"); v != 1 {
		t.Errorf("in.cpu (verschachtelt) %v", v)
	}
	if v, _ := value(ps, "proc.vm-ha.mem"); v != 2<<30 {
		t.Errorf("vm.mem %v", v)
	}
	for _, n := range []string{"proc.still.cpu", "proc.cache.mem", "proc.run-u1.mem", "proc.run-u1.cpu"} {
		if _, ok := value(ps, n); ok {
			t.Errorf("%s is below the threshold or short-lived", n)
		}
	}
}

func TestApps(t *testing.T) {
	r := t.TempDir()
	idA := strings.Repeat("a", 64)
	idB := strings.Repeat("b", 64)
	idC := strings.Repeat("c", 64)
	idD := strings.Repeat("d", 64)
	cg := func(id string) string { return r + "/sys/fs/cgroup/system.slice/docker-" + id + ".scope/" }
	ctr := func(id string, cpuUs, mem, inactive, rd, wr int) {
		write(t, cg(id)+"cpu.stat", "usage_usec "+strconv.Itoa(cpuUs)+"\n")
		write(t, cg(id)+"memory.current", strconv.Itoa(mem)+"\n")
		write(t, cg(id)+"memory.stat", "anon 1\ninactive_file "+strconv.Itoa(inactive)+"\n")
		write(t, cg(id)+"io.stat", "8:0 rbytes="+strconv.Itoa(rd)+" wbytes="+strconv.Itoa(wr)+" rios=1 wios=1\n259:0 rbytes=0 wbytes=0\n")
	}
	names := r + "/container.tsv"
	nets := r + "/netz.tsv"
	// two containers of the project "paperless-ngx", one of "miniflux", one without project, one not running
	write(t, names, idA+"\tpaperless\tpaperless-ngx\n"+idB+"\tpaperless-redis\tpaperless-ngx\n"+idC+"\tminiflux\tminiflux\n"+idD+"\tmanual\t\nbad\tx\tevil/../x\n")
	ctr(idA, 0, 300<<20, 100<<20, 0, 0)
	ctr(idB, 0, 20<<20, 0, 0, 0)
	ctr(idD, 0, 5<<20, 0, 0, 0)
	write(t, nets, idA+"\t1000\t500\n"+idB+"\t0\t0\n"+idC+"\t7\t7\n")
	a := &Apps{Root: r, NamesFile: names, NetFile: nets}
	t0 := time.Unix(1_800_000_000, 0)
	ps := a.Measure(t0)
	if v, ok := value(ps, "app.paperless-ngx.mem"); !ok || v != float64(220<<20) {
		t.Errorf("mem %v %v (inactive cache is not counted, containers are summed)", v, ok)
	}
	for _, n := range []string{"app.paperless-ngx.cpu", "app.paperless-ngx.net_rx", "app.paperless-ngx.io_read"} {
		if _, ok := value(ps, n); ok {
			t.Errorf("%s needs two measurements", n)
		}
	}
	for _, n := range []string{"app.miniflux.mem", "app.manual.mem", "app.evil/../x.mem"} {
		if _, ok := value(ps, n); ok {
			t.Errorf("%s must not be measured (not running / no project / invalid)", n)
		}
	}
	// after 60 s: A used 30 CPU seconds, B 6; reads 6000 B, writes 12000 B; network 6000 B in, 3000 B out
	ctr(idA, 30_000_000, 310<<20, 100<<20, 6000, 12000)
	ctr(idB, 6_000_000, 20<<20, 0, 0, 0)
	write(t, nets, idA+"\t7000\t3500\n"+idB+"\t0\t0\n")
	ps = a.Measure(t0.Add(time.Minute))
	for n, want := range map[string]float64{"app.paperless-ngx.cpu": 60, "app.paperless-ngx.io_read": 100, "app.paperless-ngx.io_write": 200,
		"app.paperless-ngx.net_rx": 100, "app.paperless-ngx.net_tx": 50, "app.paperless-ngx.mem": float64(230 << 20)} {
		if v, ok := value(ps, n); !ok || v != want {
			t.Errorf("%s = %v (%v), want %v", n, v, ok, want)
		}
	}
	// counter reset (container restarted): no negative rate, series stay absent for this round
	ctr(idA, 1_000_000, 310<<20, 100<<20, 0, 0)
	ps = a.Measure(t0.Add(2 * time.Minute))
	if v, _ := value(ps, "app.paperless-ngx.io_read"); v < 0 {
		t.Errorf("negative rate %v", v)
	}
	// the old two-column table still names processes
	write(t, names, idA+"\tpaperless\n")
	if n, p := ContainerTable(names); n[idA] != "paperless" || len(p) != 0 {
		t.Errorf("two columns: %v %v", n, p)
	}
	// no network table: memory and processor only
	a2 := &Apps{Root: r, NamesFile: names, NetFile: r + "/missing"}
	write(t, names, idA+"\tpaperless\tp\n")
	a2.Measure(t0)
	ctr(idA, 10_000_000, 1<<20, 0, 0, 0)
	ps = a2.Measure(t0.Add(time.Minute))
	if _, ok := value(ps, "app.p.net_rx"); ok {
		t.Error("net without table")
	}
	if _, ok := value(ps, "app.p.cpu"); !ok {
		t.Error("cpu without table")
	}
}

const vmStatFull = `@homeassistant
actual 4194304
swap_in 0
swap_out 0
major_fault 100
minor_fault 2000
unused 150000
available 4046000
usable 2300000
last_update 1800000000
disk_caches 1500000
rss 4100000
@kaputt name/mit slash
actual abc
@ohnebalon
actual 1048576
rss 700000
@zuwenig
swap_in 0
`

func TestParseVMStats(t *testing.T) {
	st := ParseVMStats(vmStatFull)
	// blocks without a valid value ("kaputt …", "zuwenig") are dropped
	if len(st) != 2 {
		t.Fatalf("%d VMs: %+v", len(st), st)
	}
	if st[0].Name != "homeassistant" || st[0].Actual != 4194304 || st[0].RSS != 4100000 {
		t.Errorf("first VM: %+v", st[0])
	}
	if u, ok := st[0].Used(); !ok || u != 4046000-2300000 {
		t.Errorf("used = %d %v", u, ok)
	}
	if st[1].Name != "ohnebalon" {
		t.Fatalf("second: %+v", st[1])
	}
	if _, ok := st[1].Used(); ok {
		t.Error("without balloon statistics there must be no guest usage")
	}
	if got := ParseVMStats("@a/b c\nactual 5\n"); len(got) != 1 || got[0].Name != "a_b_c" {
		t.Errorf("name not made safe: %+v", got)
	}
}

func TestVMsMeasure(t *testing.T) {
	d := t.TempDir()
	f := d + "/vm-memstat.txt"
	write(t, f, vmStatFull)
	now := time.Now()
	v := &VMs{File: f}
	ps := v.Measure(now)
	if a, _ := value(ps, "vm.homeassistant.mem_assigned"); a != 4194304*1024 {
		t.Errorf("assigned %v", a)
	}
	if u, ok := value(ps, "vm.homeassistant.mem_used"); !ok || u != float64(4046000-2300000)*1024 {
		t.Errorf("used %v %v", u, ok)
	}
	if _, ok := value(ps, "vm.ohnebalon.mem_used"); ok {
		t.Error("mem_used without balloon data")
	}
	if a, ok := value(ps, "vm.ohnebalon.mem_assigned"); !ok || a != 1048576*1024 {
		t.Errorf("fallback assigned %v %v", a, ok)
	}
	// inconsistent statistics (usable > available) give no guest usage
	write(t, f, "@x\nactual 1000\navailable 100\nusable 200\n")
	if _, ok := value(v.Measure(now), "vm.x.mem_used"); ok {
		t.Error("usable > available accepted")
	}
	// frozen balloon statistics (old last_update): no mem_used, but the rest stays
	write(t, f, fmt.Sprintf("@y\nactual 1000\nrss 900\navailable 800\nusable 300\nlast_update %d\n", now.Unix()-86400))
	ps = v.Measure(now)
	if _, ok := value(ps, "vm.y.mem_used"); ok {
		t.Error("stale balloon statistics written as mem_used")
	}
	if _, ok := value(ps, "vm.y.mem_assigned"); !ok {
		t.Error("mem_assigned missing")
	}
	write(t, f, fmt.Sprintf("@y\nactual 1000\navailable 800\nusable 300\nlast_update %d\n", now.Unix()-10))
	if u, ok := value(v.Measure(now), "vm.y.mem_used"); !ok || u != 500*1024 {
		t.Errorf("fresh statistics: %v %v", u, ok)
	}
	// stale file: the helper has stopped
	old := now.Add(-time.Hour)
	if err := os.Chtimes(f, old, old); err != nil {
		t.Fatal(err)
	}
	if ps := v.Measure(now); len(ps) != 0 {
		t.Errorf("stale file measured: %v", ps)
	}
	// no file: nothing
	if ps := (&VMs{File: d + "/gibt-es-nicht"}).Measure(now); len(ps) != 0 {
		t.Error("missing file measured")
	}
	// bound
	write(t, f, "@a\nactual 1\n@b\nactual 2\n@c\nactual 3\n")
	if ps := (&VMs{File: f, MaxCount: 2}).Measure(now); len(ps) != 2 {
		t.Errorf("max count: %d points", len(ps))
	}
}

// the root helper with a fake virsh: running VMs are listed, each gets its block; the helper never
// writes a file without virsh
func TestHelperWithFakeVirsh(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	dir := t.TempDir()
	fake := dir + "/virsh"
	write(t, fake, `#!/bin/sh
case "$*" in
*"list --name"*) printf 'alpha\n\nbeta\n' ;;
*"dommemstat alpha"*) printf 'actual 2097152\navailable 2000000\nusable 500000\nrss 1900000\n' ;;
*"dommemstat beta"*) exit 1 ;;
esac
`)
	if err := os.Chmod(fake, 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(virsh string) string {
		out := dir + "/out"
		_ = os.RemoveAll(out)
		if err := os.MkdirAll(out, 0o755); err != nil {
			t.Fatal(err)
		}
		// the docker part of the helper is not under test: a fake docker and an empty cgroup directory
		write(t, dir+"/docker", "#!/bin/sh\nexit 0\n")
		_ = os.Chmod(dir+"/docker", 0o755)
		cmd := exec.Command("sh", "../../packaging/container-namen")
		cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"), "CHRONIK_NAMEN_DIR="+out, "CHRONIK_PROC="+dir+"/proc",
			"CHRONIK_CGROUP="+dir+"/cg", "CHRONIK_VIRSH="+virsh)
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("helper: %v\n%s", err, b)
		}
		b, _ := os.ReadFile(out + "/vm-memstat.txt")
		return string(b)
	}
	got := run("virsh")
	st := ParseVMStats(got)
	if len(st) != 1 || st[0].Name != "alpha" {
		t.Fatalf("helper output %q parsed to %+v", got, st)
	}
	if u, ok := st[0].Used(); !ok || u != 1500000 {
		t.Errorf("used %d %v", u, ok)
	}
	if got := run("gibt-es-nicht-xyz"); got != "" {
		t.Errorf("file written without virsh: %q", got)
	}
}

func TestPower(t *testing.T) {
	r := t.TempDir()
	f := r + "/power.json"
	now := time.Unix(1_800_000_000, 0)
	body := `{"version":1,"updated":1799999990,"watts":9.8,"soc_watts":4.2,"cost_per_day":0.082,"currency":"EUR",
	  "consumers":[{"kind":"docker","name":"paperless-web","watts":1.2},{"kind":"vm","name":"homeassistant","watts":0.7},
	  {"kind":"service","name":"smbd","watts":0.1},{"kind":"idle","name":"idle","watts":1.8},{"kind":"docker","name":"we ird/name","watts":0.1}],
	  "disks":[{"name":"sda","state_code":0},{"name":"sdb","state_code":1},{"name":"sdc","state_code":-1},{"name":"../x","state_code":0}]}`
	write(t, f, body)
	p := &Power{File: f}
	ps := p.Measure(now)
	for series, want := range map[string]float64{"power.watts": 9.8, "power.soc_watts": 4.2, "power.cost_day": 0.08,
		"power.app.paperless-web.watts": 1.2, "power.app.vm-homeassistant.watts": 0.7, "power.app.svc-smbd.watts": 0.1,
		"power.app.idle.watts": 1.8, "power.app.we_ird_name.watts": 0.1, "power.disk.sda.state": 0, "power.disk.sdb.state": 1} {
		if v, ok := value(ps, series); !ok || v != want {
			t.Errorf("%s = %v (%v), want %v", series, v, ok, want)
		}
	}
	for _, series := range []string{"power.disk.sdc.state", "power.disk...x.state"} {
		if _, ok := value(ps, series); ok {
			t.Errorf("%s must not exist", series)
		}
	}
	if p.Measure(now.Add(6*time.Minute)) != nil {
		t.Fatal("a stale file must give nothing")
	}
	write(t, f, `{"version":2,"updated":1799999990}`)
	if p.Measure(now) != nil {
		t.Fatal("unknown version")
	}
	if (&Power{File: r + "/missing.json"}).Measure(now) != nil {
		t.Fatal("no file")
	}
	write(t, f, body)
	if got := (&Power{File: f, MaxCount: 1}).Measure(now); len(got) != 3+1+2 {
		t.Fatalf("max count: %d points", len(got))
	}
}
