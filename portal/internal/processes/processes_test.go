package processes

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"nasportal/internal/model"
)

func TestOrderZu(t *testing.T) {
	for in, want := range map[string]mapping{
		"0::/system.slice/smbd.service\n":                                           {"unit", "smbd.service"},
		"0::/system.slice/docker-0123456789abcdef0123.scope\n":                      {"docker", "0123456789ab"},
		"0::/user.slice/user-1026.slice/session-3.scope\n":                          {"user", "1026"},
		"0::/user.slice/user-1000.slice/user@1000.service/app.slice/x\n":            {"user", "1000"},
		"0::/machine.slice/machine-qemu\\x2d1\\x2dhome\\x2dassistant.scope/libvirt": {"vm", "home-assistant"},
		"0::/\n": {},
	} {
		if got := orderZu(in); got != want {
			t.Errorf("%q: %v, want %v", in, got, want)
		}
	}
}

func TestKernel(t *testing.T) {
	n, _, ok := kernelDescription("kworker/u8:3-events")
	if !ok || n.DE != "Kernel-Arbeiter u8:3-events" {
		t.Fatalf("%v %v", n, ok)
	}
	if n, _, ok := kernelDescription("jbd2/sda1-8"); !ok || n.EN != "File system journal (sda1-8)" {
		t.Fatalf("%v", n)
	}
	if _, _, ok := kernelDescription("irgendwas"); ok {
		t.Fatal("unknown matched")
	}
}

func TestHexAddress(t *testing.T) {
	if g := hexAddress("0100007F:1F90"); g != "127.0.0.1:8080" {
		t.Fatal(g)
	}
	if g := hexAddress("00000000000000000000000001000000:0050"); g != "[::1]:80" {
		t.Fatal(g)
	}
}

func file(t *testing.T, p, s string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLies(t *testing.T) {
	d := t.TempDir()
	file(t, filepath.Join(d, "stat"), "cpu  100 0 100 800 0 0 0 0 0 0\ncpu0 100 0 100 800 0 0 0 0 0 0\nbtime 1000\n")
	file(t, filepath.Join(d, "meminfo"), "MemTotal:  1024 kB\nMemFree: 100 kB\nCached: 200 kB\nSReclaimable: 50 kB\n")
	file(t, filepath.Join(d, "loadavg"), "0.5 0.4 0.3 1/100 5\n")
	// comm with a space and a parenthesis
	file(t, filepath.Join(d, "42/stat"), "42 (kopia (x) y) R 1 42 42 0 -1 0 0 0 0 0 50 10 0 0 20 0 3 0 500 0 25 0 0\n")
	file(t, filepath.Join(d, "42/cmdline"), "kopia\x00snapshot\x00create\x00")
	file(t, filepath.Join(d, "42/status"), "Name:\tkopia\nUid:\t0\t0\t0\t0\n")
	file(t, filepath.Join(d, "42/cgroup"), "0::/system.slice/kopia-nach-nas2.service\n")
	file(t, filepath.Join(d, "43/stat"), "43 (qemu-system-x86) S 1 43 43 0 -1 0 0 0 0 0 5 5 0 0 20 0 9 0 500 0 1000 0 0\n")
	file(t, filepath.Join(d, "43/cmdline"), "/usr/bin/qemu-system-x86_64\x00-name\x00guest=homeassistant,debug-threads=on\x00")
	file(t, filepath.Join(d, "43/status"), "Uid:\t0\t0\t0\t0\n")
	file(t, filepath.Join(d, "43/cgroup"), "0::/machine.slice/machine-qemu\\x2d1\\x2dhomeassistant.scope/libvirt\n")
	file(t, filepath.Join(d, "44/stat"), "44 (postgres) S 1 44 44 0 -1 0 0 0 0 0 5 5 0 0 20 0 1 0 500 0 100 0 0\n")
	file(t, filepath.Join(d, "44/cmdline"), "postgres: paperless\x00")
	file(t, filepath.Join(d, "44/status"), "Uid:\t999\t0\t0\t0\n")
	file(t, filepath.Join(d, "44/cgroup"), "0::/system.slice/docker-aa01bb02cc03dd.scope\n")
	file(t, filepath.Join(d, "45/stat"), "45 (kworker/0:1) I 2 0 0 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 500 0 0 0 0\n")
	l := NewReader()
	l.Proc, l.Sys = d, filepath.Join(d, "sys")
	l.Units = func(context.Context) (string, error) {
		return "kopia-nach-nas2.service loaded active running Kopia nach Remote\n", nil
	}
	l.Container = func() []model.Container {
		return []model.Container{{ID: "aa01bb02cc03", Name: "paperless-db-1", Image: "postgres:16", Project: "paperless", Service: "db"}}
	}
	l.Lies(context.Background(), "de", 0)
	l.snap = nil // the next call measures again
	file(t, filepath.Join(d, "stat"), "cpu  150 0 150 800 0 0 0 0 0 0\ncpu0 150 0 150 800 0 0 0 0 0 0\nbtime 1000\n")
	file(t, filepath.Join(d, "42/stat"), "42 (kopia (x) y) R 1 42 42 0 -1 0 0 0 0 0 70 20 0 0 20 0 3 0 500 0 25 0 0\n")
	a := l.Lies(context.Background(), "de", 0)
	if len(a.P) != 4 || a.Sys.Mem.Total != 1024 || a.Sys.Mem.Cache != 250 || a.Sys.Load[0] != 0.5 || len(a.Sys.Cores) != 1 {
		t.Fatalf("%+v", a)
	}
	st := map[int]Static{}
	for _, s := range a.Fresh {
		st[s.PID] = s
	}
	k := st[42]
	if k.Comm != "kopia (x) y" || k.Command != "kopia snapshot create" || k.Unit != "kopia-nach-nas2.service" || k.User != "root" || k.Start != 1005 || k.Source != "u" && k.Source != "k" {
		t.Fatalf("%+v", k)
	}
	if k.Source == "k" && k.Name != "Kopia-Sicherung" {
		t.Fatalf("%+v", k)
	}
	if v := st[43]; v.Name != "VM „homeassistant“" || v.Group != "a:v:homeassistant" {
		t.Fatalf("%+v", v)
	}
	if v := st[44]; v.Group != "a:c:paperless" || v.Name != "Datenbank (PostgreSQL)" || v.CName != "paperless-db-1" {
		t.Fatalf("%+v", v)
	}
	if v := st[45]; !v.Kernel || v.Group != "k:kernel" || v.Name != "Kernel-Arbeiter 0:1" {
		t.Fatalf("%+v", v)
	}
	if a.Groups["a:c:paperless"].Name != "Paperless-ngx" || a.Groups["a:v:homeassistant"].Cat != "a" {
		t.Fatalf("%+v", a.Groups)
	}
	// 30 more jiffies out of 100 in total: 30 % of the machine = 3000
	for _, z := range a.P {
		if z[0] == 42 && (z[1] < 2990 || z[1] > 3010) {
			t.Fatalf("cpu %v", z)
		}
	}
	// incremental: nothing new for the same generation, English on request
	b := l.Lies(context.Background(), "en", a.Gen)
	if len(b.Fresh) != 0 || len(b.Groups) != 0 {
		t.Fatalf("%+v", b.Fresh)
	}
	if c := l.Lies(context.Background(), "en", 0); c.Groups["a:v:homeassistant"].Name != "VM “homeassistant”" {
		t.Fatalf("%+v", c.Groups)
	}
}

func TestDetail(t *testing.T) {
	d := t.TempDir()
	file(t, filepath.Join(d, "7/cmdline"), "a\x00b c\x00")
	file(t, filepath.Join(d, "7/status"), "VmRSS:\t100 kB\nName:\tx\n")
	os.MkdirAll(filepath.Join(d, "7/fd"), 0o755)
	os.Symlink("/etc/hosts", filepath.Join(d, "7/fd/3"))
	os.Symlink("socket:[555]", filepath.Join(d, "7/fd/4"))
	file(t, filepath.Join(d, "7/net/tcp"), "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n   0: 0100007F:1F90 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 555 1 0\n")
	det, ok := LiesDetail(d, 7)
	if !ok || len(det.Arguments) != 2 || det.Status["VmRSS"] != "100 kB" || len(det.Files) != 2 || len(det.Connections) != 1 || det.Connections[0].State != "LISTEN" || det.Connections[0].Local != "127.0.0.1:8080" {
		t.Fatalf("%+v", det)
	}
}
