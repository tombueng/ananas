package sysinfo

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParsers(t *testing.T) {
	st := ParseStat([]byte("cpu  100 0 50 800 50 0 0 0 0 0\ncpu0 1 2 3 4 5 6 7 8\n"))
	if st.Total != 1000 || st.Busy != 150 {
		t.Errorf("stat: %+v", st)
	}
	m := ParseMeminfo([]byte("MemTotal:       10000 kB\nMemFree: 1000 kB\nMemAvailable:    6000 kB\nBuffers: 100 kB\nCached: 2000 kB\nSReclaimable: 500 kB\nSwapTotal: 4000 kB\nSwapFree: 3000 kB\n"))
	if m.Total != 10000*1024 || m.Used != 4000*1024 || m.Cached != 2500*1024 || m.SwapUsed != 1000*1024 {
		t.Errorf("meminfo: %+v", m)
	}
	n := ParseNetDev([]byte("Inter-|   Receive |  Transmit\n face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets\n    lo: 500 5 0 0 0 0 0 0 500 5 0 0 0 0 0 0\n  eth0: 123456 100 0 0 0 0 0 0 654321 90 0 0 0 0 0 0\n"))
	if n["eth0"] != [2]uint64{123456, 654321} || n["lo"][0] != 500 {
		t.Errorf("netdev: %+v", n)
	}
	if l := ParseLoadavg([]byte("0.52 0.31 0.20 1/234 5678\n")); l != [3]float64{0.52, 0.31, 0.20} {
		t.Errorf("loadavg: %v", l)
	}
	if u := ParseUptime([]byte("12345.67 23456.78\n")); u != 12345.67 {
		t.Errorf("uptime: %v", u)
	}
	if os := ParseOSRelease([]byte("NAME=Debian\nPRETTY_NAME=\"Debian GNU/Linux 13 (trixie)\"\n")); os != "Debian GNU/Linux 13 (trixie)" {
		t.Errorf("os-release: %q", os)
	}
	name, cores := ParseCPUInfo([]byte("processor\t: 0\nmodel name\t: Intel(R) Celeron(R) CPU J3355 @ 2.00GHz\n\nprocessor\t: 1\nmodel name\t: Intel(R) Celeron(R) CPU J3355 @ 2.00GHz\n"))
	if cores != 2 || name != "Intel(R) Celeron(R) CPU J3355 @ 2.00GHz" {
		t.Errorf("cpuinfo: %q %d", name, cores)
	}
}

func TestSampleRates(t *testing.T) {
	root := t.TempDir()
	write := func(rel, s string) {
		p := filepath.Join(root, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(s), 0o644)
	}
	write("proc/stat", "cpu 100 0 0 900 0 0 0 0\n")
	write("proc/net/dev", "h\nh\n eth0: 1000 0 0 0 0 0 0 0 2000 0 0 0 0 0 0 0\n veth1: 5 0 0 0 0 0 0 0 5 0 0 0 0 0 0 0\n")
	write("proc/meminfo", "MemTotal: 100 kB\nMemAvailable: 40 kB\n")
	write("proc/loadavg", "1 2 3 1/1 1\n")
	write("proc/uptime", "100.0 1\n")
	r := NewReader(root, []string{"veth", "lo"})
	s := r.Sample()
	if s.CPU != 0 || len(s.Net) != 0 || s.MemUsed != 60*1024 {
		t.Fatalf("first sample: %+v", s)
	}
	write("proc/stat", "cpu 150 0 0 950 0 0 0 0\n")
	write("proc/net/dev", "h\nh\n eth0: 999999 0 0 0 0 0 0 0 999999 0 0 0 0 0 0 0\n veth1: 9 0 0 0 0 0 0 0 9 0 0 0 0 0 0 0\n")
	s = r.Sample()
	if s.CPU != 50 {
		t.Errorf("cpu: %v", s.CPU)
	}
	if _, ok := s.Net["veth1"]; ok {
		t.Error("hidden interface reported")
	}
	if s.Net["eth0"].RX <= 0 || s.Net["eth0"].TX <= 0 {
		t.Errorf("rates: %+v", s.Net)
	}
}

func TestDiskstats(t *testing.T) {
	data := []byte(`   8       0 sda 1000 0 2048 10 500 0 4096 20 0 30 30 0 0 0 0
   8       1 sda1 900 0 1024 10 400 0 2048 20 0 30 30 0 0 0 0
 253       0 dm-0 900 0 1024 10 400 0 2048 20 0 30 30 0 0 0 0
   7       0 loop0 1 0 8 0 0 0 0 0 0 0 0
 259       0 nvme0n1 1 0 10 0 1 0 20 0 0 0 0
`)
	c := ParseDiskstats(data)
	if len(c) != 2 || c["sda"] != [2]uint64{2048 * 512, 4096 * 512} || c["nvme0n1"][1] != 20*512 {
		t.Fatalf("diskstats: %v", c)
	}
	root := t.TempDir()
	p := filepath.Join(root, "proc/diskstats")
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(p, data, 0o644)
	r := NewReader(root, nil)
	if r.DiskRates() != nil {
		t.Fatal("first call must prime only")
	}
	os.WriteFile(p, []byte("   8       0 sda 1000 0 4096 10 500 0 4096 20 0 30 30 0 0 0 0\n"), 0o644)
	rates := r.DiskRates()
	if rates["sda"][0] <= 0 || rates["sda"][1] != 0 {
		t.Fatalf("rates: %v", rates)
	}
}

func TestDMIAndBootAttempt(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "sys/class/dmi/id")
	os.MkdirAll(dir, 0o755)
	for k, v := range map[string]string{"sys_vendor": "Example Corp.\n", "product_name": "DS218+\n",
		"product_serial": "1980PDN123456\n", "board_name": "Default string\n", "bios_version": "M.204\n"} {
		os.WriteFile(filepath.Join(dir, k), []byte(v), 0o644)
	}
	d := ReadDMI(root)
	if d.Vendor != "Example Corp." || d.Product != "DS218+" || d.Serial != "1980PDN123456" || d.Board != "" || d.BIOS != "M.204" {
		t.Fatalf("dmi: %+v", d)
	}
	p := filepath.Join(root, "startversuch")
	if b := ReadBootAttempt(p); b.Present {
		t.Fatal("missing file present")
	}
	os.WriteFile(p, []byte("2\n"), 0o644)
	if b := ReadBootAttempt(p); !b.Present || !b.Fallback || b.Value != "2" || b.Since == 0 {
		t.Fatalf("boot attempt: %+v", b)
	}
}
