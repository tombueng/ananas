package power

import (
	"math"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func writeProcStat(t *testing.T, root string, user, idle uint64) {
	t.Helper()
	os.MkdirAll(filepath.Join(root, "proc"), 0o755)
	s := "cpu  " + strconv.FormatUint(user, 10) + " 0 0 " + strconv.FormatUint(idle, 10) + " 0 0 0 0 0 0\n" +
		"cpu0 1 0 0 1 0 0 0 0 0 0\ncpu1 1 0 0 1 0 0 0 0 0 0\nintr 5\n"
	if err := os.WriteFile(filepath.Join(root, "proc/stat"), []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeCG(t *testing.T, root, rel string, usec uint64) {
	t.Helper()
	d := filepath.Join(root, "sys/fs/cgroup", rel)
	os.MkdirAll(d, 0o755)
	os.WriteFile(filepath.Join(d, "cpu.stat"), []byte("usage_usec "+strconv.FormatUint(usec, 10)+"\nuser_usec 1\n"), 0o644)
}

const dockerID = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func TestCPUSamplerGroups(t *testing.T) {
	root := t.TempDir()
	s := &CPUSampler{Root: root, Names: func() map[string][2]string {
		return map[string][2]string{dockerID: {"paperless-web", "paperless"}}
	}}
	writeProcStat(t, root, 1000, 9000)
	writeCG(t, root, "system.slice/docker-"+dockerID+".scope", 1_000_000)
	writeCG(t, root, `machine.slice/machine-qemu\x2d1\x2dhomeassistant.scope`, 2_000_000)
	writeCG(t, root, "system.slice/smbd.service", 0)
	if r, err := s.Sample(time.Unix(0, 0)); err != nil || r.Valid || r.CPUs != 2 {
		t.Fatalf("first: %+v %v", r, err)
	}
	// 10 s later: 2 CPUs = 2000 jiffies per 10 s ... busy +400 of total +2000 (20 %)
	writeProcStat(t, root, 1400, 10600)
	writeCG(t, root, "system.slice/docker-"+dockerID+".scope", 1_000_000+1_500_000) // 15 % of one CPU
	writeCG(t, root, `machine.slice/machine-qemu\x2d1\x2dhomeassistant.scope`, 2_000_000+1_000_000)
	writeCG(t, root, "system.slice/smbd.service", 500_000)
	r, err := s.Sample(time.Unix(10, 0))
	if err != nil || !r.Valid {
		t.Fatalf("second: %+v %v", r, err)
	}
	if math.Abs(r.BusyPct-20) > 0.01 || math.Abs(r.BusyCPU-40) > 0.01 {
		t.Fatalf("busy: %+v", r)
	}
	if math.Abs(r.Groups["docker:paperless-web"]-15) > 0.01 || math.Abs(r.Groups["vm:homeassistant"]-10) > 0.01 ||
		math.Abs(r.Groups["service:smbd.service"]-5) > 0.01 {
		t.Fatalf("groups: %v", r.Groups)
	}
	if r.Meta["docker:paperless-web"].Group != "paperless" {
		t.Fatalf("meta: %+v", r.Meta)
	}
	cs := Attribute(r, 4.0, 1.5)
	var sum float64
	for _, c := range cs {
		sum += c.Watts
	}
	if math.Abs(sum-4.0) > 1e-9 {
		t.Fatalf("shares must add up to the SoC power: %v (%+v)", sum, cs)
	}
	if cs[len(cs)-1].Kind != "idle" || cs[0].ID != "docker:paperless-web" {
		t.Fatalf("order: %+v", cs)
	}
	// 15/40 of 2.5 W
	if math.Abs(cs[0].Watts-2.5*15/40) > 1e-9 {
		t.Fatalf("docker watts: %v", cs[0].Watts)
	}
	// the rest (40 - 30 = 10) is "system"
	var sys float64
	for _, c := range cs {
		if c.ID == "system" {
			sys = c.Watts
		}
	}
	if math.Abs(sys-2.5*10/40) > 1e-9 {
		t.Fatalf("system watts: %v", sys)
	}
}

func TestAttributeIdle(t *testing.T) {
	cs := Attribute(CPUReading{Valid: true, Groups: map[string]float64{}}, 1.0, 1.5)
	if len(cs) != 1 || cs[0].Kind != "idle" || cs[0].Watts != 1.0 {
		t.Fatalf("%+v", cs)
	}
}

func TestNetRate(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "proc/net"), 0o755)
	write := func(rx, tx int) {
		os.WriteFile(filepath.Join(root, "proc/net/dev"), []byte("Inter-|   Receive\n face |bytes\n  eth0: "+strconv.Itoa(rx)+" 1 0 0 0 0 0 0 "+strconv.Itoa(tx)+" 1 0 0 0 0 0 0\n    lo: 99 1 0 0 0 0 0 0 99 1 0 0 0 0 0 0\n"), 0o644)
	}
	n := &NetRate{Root: root}
	write(0, 0)
	if v := n.KBps(time.Unix(0, 0), []string{"eth0"}); v != -1 {
		t.Fatal(v)
	}
	write(512*1024, 512*1024)
	if v := n.KBps(time.Unix(2, 0), []string{"eth0"}); math.Abs(v-512) > 0.01 {
		t.Fatal(v)
	}
}
