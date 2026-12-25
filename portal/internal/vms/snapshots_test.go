package vms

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

	"nasportal/internal/model"
)

const qcowXML = `<domain type='kvm'><name>ha</name><devices>
<disk type='file' device='disk'><driver name='qemu' type='qcow2'/><source file='/var/lib/libvirt/images/ha.qcow2'/><target dev='vda' bus='virtio'/></disk>
<disk type='file' device='cdrom'><driver name='qemu' type='raw'/><target dev='sda' bus='sata'/></disk>
</devices></domain>`

const rawXML = `<domain type='kvm'><name>r</name><devices>
<disk type='file' device='disk'><driver name='qemu' type='raw'/><source file='/var/lib/libvirt/images/r.img'/><target dev='vda' bus='virtio'/></disk>
</devices></domain>`

func snapXMLText(name, parent, state string, t int64, ext bool) string {
	sn := ""
	if ext {
		sn = " snapshot='external'"
	}
	p := ""
	if parent != "" {
		p = "<parent><name>" + parent + "</name></parent>"
	}
	return fmt.Sprintf("<domainsnapshot><name>%s</name><description>d %s</description><state>%s</state>%s<creationTime>%d</creationTime><disks><disk name='vda'%s/></disks></domainsnapshot>", name, name, state, p, t, sn)
}

// fake is a scripted virsh: no real libvirt is ever involved.
type fake struct {
	mu        sync.Mutex
	calls     []string
	state     map[string]string // vm -> state
	xml       map[string]string // vm -> domain xml
	snaps     map[string][]string
	snapXML   map[string]string // vm/name -> xml
	failOn    string
	createSeq int64
}

func newFake() *fake {
	return &fake{state: map[string]string{"ha": "shut off", "r": "shut off", "run": "running"},
		xml: map[string]string{"ha": qcowXML, "r": rawXML, "run": qcowXML}, snaps: map[string][]string{}, snapXML: map[string]string{}}
}

func (f *fake) run(_ context.Context, uri string, args ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	line := strings.Join(args, " ")
	f.calls = append(f.calls, line)
	if uri != "qemu:///test" {
		return "", errors.New("unexpected uri " + uri)
	}
	if f.failOn != "" && strings.HasPrefix(line, f.failOn) {
		return "", model.Errorf(model.KindInternal, "virsh: boom")
	}
	vm := ""
	if len(args) > 1 {
		vm = args[1]
	}
	switch args[0] {
	case "domstate":
		s, ok := f.state[vm]
		if !ok {
			return "", model.Errorf(model.KindNotFound, "failed to get domain '%s'", vm)
		}
		return s + "\n", nil
	case "dumpxml":
		return f.xml[vm], nil
	case "list":
		return "ha\nr\nrun\n", nil
	case "snapshot-list":
		return strings.Join(f.snaps[vm], "\n"), nil
	case "snapshot-dumpxml":
		return f.snapXML[vm+"/"+args[2]], nil
	case "snapshot-create-as":
		f.createSeq++
		name := args[3]
		f.snaps[vm] = append(f.snaps[vm], name)
		f.snapXML[vm+"/"+name] = snapXMLText(name, "", "shutoff", 1000+f.createSeq, false)
	case "snapshot-delete":
		var keep []string
		for _, n := range f.snaps[vm] {
			if n != args[2] {
				keep = append(keep, n)
			}
		}
		f.snaps[vm] = keep
	case "shutdown":
		f.state[vm] = "shut off" // the fake guest stops at once
	case "start":
		f.state[vm] = "running"
	}
	return "", nil
}

func (f *fake) has(prefix string) bool {
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			return true
		}
	}
	return false
}

func newSnapper(f *fake, dir string) (*Snapper, *[]Event) {
	var evs []Event
	var mu sync.Mutex
	s := &Snapper{URI: "qemu:///test", Run: f.run, StatePath: filepath.Join(dir, "state.json"),
		Notify: func(e Event) { mu.Lock(); evs = append(evs, e); mu.Unlock() },
		Now:    func() time.Time { return time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC) },
		Sleep:  func(time.Duration) {}, LookPath: func(string) (string, error) { return "/usr/bin/virt-clone", nil }}
	return s, &evs
}

func TestSnapshotNames(t *testing.T) {
	for _, n := range []string{"vor-update", "a", "v1.2_x+y"} {
		if !ValidSnapshotName(n) {
			t.Errorf("%q should be valid", n)
		}
	}
	for _, n := range []string{"", "-x", "a b", "a/b", "../x", ";rm", strings.Repeat("a", 65), "a\nb"} {
		if ValidSnapshotName(n) {
			t.Errorf("%q should be invalid", n)
		}
	}
	for _, d := range []string{"-rf", "a\nb", strings.Repeat("x", 201)} {
		if _, err := CheckDescription(d); err == nil {
			t.Errorf("description %q should be refused", d)
		}
	}
}

func TestInfoAndSupport(t *testing.T) {
	f := newFake()
	s, _ := newSnapper(f, t.TempDir())
	f.snaps["ha"] = []string{"old", "auto-20261201-000009", "ext"}
	f.snapXML["ha/old"] = snapXMLText("old", "", "shutoff", 100, false)
	f.snapXML["ha/auto-20261201-000009"] = snapXMLText("auto-20261201-000009", "old", "shutoff", 200, false)
	f.snapXML["ha/ext"] = snapXMLText("ext", "", "disk-snapshot", 300, true)
	info, err := s.Info(context.Background(), "ha")
	if err != nil || !info.Supported || !info.CanClone {
		t.Fatalf("%+v %v", info, err)
	}
	if len(info.Snapshots) != 3 || info.Snapshots[0].Name != "ext" || !info.Snapshots[0].External || info.Snapshots[0].Revert != nil {
		t.Fatalf("order/external: %+v", info.Snapshots)
	}
	if !info.Snapshots[1].Auto || info.Snapshots[1].Parent != "old" || len(info.Snapshots[2].Revert) != 4 {
		t.Fatalf("%+v", info.Snapshots)
	}
	if info.Settings.Keep != 3 || info.Settings.AutoBeforeStop {
		t.Fatalf("defaults: %+v", info.Settings)
	}
	// raw disk: a hint, no error, no snapshot call
	ri, err := s.Info(context.Background(), "r")
	if err != nil || ri.Supported || ri.Reason != "not_qcow2" || ri.ReasonDetail != "vda: raw" {
		t.Fatalf("%+v %v", ri, err)
	}
	if err := s.Create(context.Background(), "r", "x", ""); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("raw create: %v", err)
	}
	if f.has("snapshot-create-as") {
		t.Fatal("no snapshot may be tried on raw disks")
	}
	// running: clone not offered
	if ri, _ := s.Info(context.Background(), "run"); ri.CanClone || ri.CloneReason != "running" {
		t.Fatalf("%+v", ri)
	}
	if _, err := s.Info(context.Background(), "nope"); model.KindOf(err) != model.KindNotFound {
		t.Fatal(err)
	}
	if _, err := s.Info(context.Background(), "a;b"); model.KindOf(err) != model.KindInvalid {
		t.Fatal(err)
	}
}

func TestCreateDelete(t *testing.T) {
	f := newFake()
	s, evs := newSnapper(f, t.TempDir())
	ctx := context.Background()
	if err := s.Create(ctx, "ha", "vor-update", "HAOS 17"); err != nil {
		t.Fatal(err)
	}
	if got := f.calls[len(f.calls)-1]; got != "snapshot-create-as ha --name vor-update --description HAOS 17" {
		t.Fatalf("call: %q", got)
	}
	if err := s.Create(ctx, "ha", "vor-update", ""); model.KindOf(err) != model.KindConflict {
		t.Fatalf("duplicate: %v", err)
	}
	if err := s.Create(ctx, "run", "x", ""); model.KindOf(err) != model.KindBusy {
		t.Fatalf("running: %v", err)
	}
	if err := s.Create(ctx, "ha", "bad name", ""); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("name: %v", err)
	}
	if err := s.Delete(ctx, "run", "x"); model.KindOf(err) != model.KindBusy {
		t.Fatalf("delete running: %v", err)
	}
	if err := s.Delete(ctx, "ha", "gibts-nicht"); model.KindOf(err) != model.KindNotFound {
		t.Fatalf("delete unknown: %v", err)
	}
	f.snaps["ha"] = append(f.snaps["ha"], "ext")
	f.snapXML["ha/ext"] = snapXMLText("ext", "", "disk-snapshot", 5, true)
	err := s.Delete(ctx, "ha", "ext")
	if model.KindOf(err) != model.KindConflict || !strings.Contains(err.Error(), "blockcommit") || f.has("snapshot-delete") {
		t.Fatalf("external: %v", err)
	}
	if err := s.Delete(ctx, "ha", "vor-update"); err != nil || !f.has("snapshot-delete ha vor-update") {
		t.Fatal(err)
	}
	var kinds []string
	for _, e := range *evs {
		kinds = append(kinds, e.Kind+":"+e.Result)
	}
	if strings.Join(kinds[:2], ",") != "vm.snapshot.create:ok,vm.snapshot.create:error" {
		t.Fatalf("events: %v", kinds)
	}
	// no virsh call outside the allowed verbs ever carries a revert
	for _, c := range f.calls {
		if strings.Contains(c, "revert") || strings.Contains(c, "blockcommit") || strings.Contains(c, "destroy") {
			t.Fatalf("forbidden call: %s", c)
		}
	}
}

func TestSnapshotLimit(t *testing.T) {
	f := newFake()
	s, _ := newSnapper(f, t.TempDir())
	for i := 0; i < MaxSnapshots; i++ {
		n := fmt.Sprintf("s%d", i)
		f.snaps["ha"] = append(f.snaps["ha"], n)
		f.snapXML["ha/"+n] = snapXMLText(n, "", "shutoff", int64(i), false)
	}
	if err := s.Create(context.Background(), "ha", "more", ""); model.KindOf(err) != model.KindConflict {
		t.Fatal(err)
	}
}

func TestSettings(t *testing.T) {
	f := newFake()
	dir := t.TempDir()
	s, _ := newSnapper(f, dir)
	ctx := context.Background()
	if err := s.SetSettings(ctx, "ha", model.VMSnapshotSettings{AutoBeforeStop: true, Keep: 5}); err != nil {
		t.Fatal(err)
	}
	s2, _ := newSnapper(f, dir) // survives a restart
	if g := s2.Settings("ha"); !g.AutoBeforeStop || g.Keep != 5 {
		t.Fatalf("%+v", g)
	}
	if g := s2.Settings("r"); g.AutoBeforeStop || g.Keep != DefaultKeep {
		t.Fatalf("%+v", g)
	}
	for _, k := range []int{0, 21, -1} {
		if err := s.SetSettings(ctx, "ha", model.VMSnapshotSettings{Keep: k}); model.KindOf(err) != model.KindInvalid {
			t.Fatalf("keep %d: %v", k, err)
		}
	}
	if err := s.SetSettings(ctx, "nope", model.VMSnapshotSettings{Keep: 3}); model.KindOf(err) != model.KindNotFound {
		t.Fatal(err)
	}
}

func TestStopWithSnapshotPrunes(t *testing.T) {
	f := newFake()
	s, evs := newSnapper(f, t.TempDir())
	ctx := context.Background()
	f.state["ha"] = "running"
	// three older automatic snapshots and one manual one
	for i, n := range []string{"auto-20261201-000001", "auto-20261201-000002", "auto-20261201-000003", "manual"} {
		f.snaps["ha"] = append(f.snaps["ha"], n)
		f.snapXML["ha/"+n] = snapXMLText(n, "", "shutoff", int64(10+i), false)
	}
	if err := s.SetSettings(ctx, "ha", model.VMSnapshotSettings{AutoBeforeStop: true, Keep: 2}); err != nil {
		t.Fatal(err)
	}
	if err := s.StopWithSnapshot(ctx, "ha", "reboot"); err != nil {
		t.Fatal(err)
	}
	s.Wait()
	if !f.has("shutdown ha") || f.has("reboot ") || f.has("destroy") {
		t.Fatalf("calls: %v", f.calls)
	}
	if !f.has("snapshot-create-as ha --name auto-20261202-100000") {
		t.Fatalf("calls: %v", f.calls)
	}
	// newest 2 automatic kept: the new one and auto-20261201-000003; auto-a, auto-b deleted; manual untouched
	if !f.has("snapshot-delete ha auto-20261201-000001") || !f.has("snapshot-delete ha auto-20261201-000002") || f.has("snapshot-delete ha auto-20261201-000003") || f.has("snapshot-delete ha manual") {
		t.Fatalf("prune: %v", f.calls)
	}
	if f.state["ha"] != "running" || f.calls[len(f.calls)-1] != "start ha" {
		t.Fatalf("reboot must start again: %v", f.calls)
	}
	autos := 0
	for _, e := range *evs {
		if e.Auto {
			autos++
		}
	}
	if autos != 3 { // create + 2 prunes
		t.Fatalf("events: %+v", *evs)
	}
}

func TestStopWithSnapshotShutdownOnlyAndTimeout(t *testing.T) {
	f := newFake()
	s, evs := newSnapper(f, t.TempDir())
	ctx := context.Background()
	f.state["ha"] = "running"
	if err := s.StopWithSnapshot(ctx, "ha", "shutdown"); err != nil {
		t.Fatal(err)
	}
	s.Wait()
	if f.has("start ") || !f.has("snapshot-create-as") {
		t.Fatalf("calls: %v", f.calls)
	}
	// guest that never stops: no snapshot, no start
	g := newFake()
	g.state["ha"] = "running"
	stuck := func(c context.Context, u string, a ...string) (string, error) {
		if a[0] == "shutdown" {
			g.calls = append(g.calls, "shutdown ha")
			return "", nil
		}
		return g.run(c, u, a...)
	}
	s2, evs2 := newSnapper(g, t.TempDir())
	s2.Run, s2.PollN = stuck, 3
	if err := s2.StopWithSnapshot(ctx, "ha", "reboot"); err != nil {
		t.Fatal(err)
	}
	s2.Wait()
	if g.has("snapshot-create-as") || g.has("start ") {
		t.Fatalf("calls: %v", g.calls)
	}
	last := (*evs2)[len(*evs2)-1]
	if last.Kind != "vm.snapshot.skipped" || !last.Auto {
		t.Fatalf("%+v", last)
	}
	_ = evs
}

func TestStopWithSnapshotUnsupportedStillStops(t *testing.T) {
	f := newFake()
	s, evs := newSnapper(f, t.TempDir())
	f.state["r"] = "running"
	if err := s.StopWithSnapshot(context.Background(), "r", "reboot"); err != nil {
		t.Fatal(err)
	}
	s.Wait()
	if !f.has("reboot r") || f.has("snapshot-create-as") || len(*evs) != 1 || (*evs)[0].Kind != "vm.snapshot.skipped" {
		t.Fatalf("%v %+v", f.calls, *evs)
	}
}

func TestPrepareClone(t *testing.T) {
	f := newFake()
	s, _ := newSnapper(f, t.TempDir())
	s.FileSize = func(string) (int64, error) { return 10 << 30, nil }
	s.Free = func(string) (uint64, error) { return 50 << 30, nil }
	ctx := context.Background()
	plan, err := s.PrepareClone(ctx, "ha", "ha-kopie")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(plan.Argv, " ") != "virt-clone --connect qemu:///test --original ha --name ha-kopie --auto-clone" || plan.Required != 10<<30 {
		t.Fatalf("%+v", plan)
	}
	cases := map[string]struct {
		vm, name string
		want     model.Kind
	}{
		"running":   {"run", "x1", model.KindBusy},
		"same name": {"ha", "ha", model.KindInvalid},
		"exists":    {"ha", "r", model.KindConflict},
		"bad name":  {"ha", "a b", model.KindInvalid},
		"bad vm":    {"../x", "ok", model.KindInvalid},
		"unknown":   {"nope", "x2", model.KindNotFound},
	}
	for n, c := range cases {
		if _, err := s.PrepareClone(ctx, c.vm, c.name); model.KindOf(err) != c.want {
			t.Errorf("%s: %v", n, err)
		}
	}
	s.Free = func(string) (uint64, error) { return 10<<30 + 1<<29, nil } // less than copy + 1 GiB
	if _, err := s.PrepareClone(ctx, "ha", "ha-kopie"); model.KindOf(err) != model.KindConflict || !strings.Contains(err.Error(), "free space") {
		t.Fatalf("space: %v", err)
	}
	s.Free = func(string) (uint64, error) { return 50 << 30, nil }
	s.LookPath = func(string) (string, error) { return "", errors.New("no") }
	if _, err := s.PrepareClone(ctx, "ha", "ha-kopie"); model.KindOf(err) != model.KindUnavailable {
		t.Fatalf("tool: %v", err)
	}
	if f.has("snapshot") || f.has("start") {
		t.Fatalf("clone preparation must only read: %v", f.calls)
	}
}

func TestManualCreateCannotUseAutoPrefix(t *testing.T) {
	f := newFake()
	s, _ := newSnapper(f, t.TempDir())
	f.state["ha"] = "shut off"
	if err := s.Create(context.Background(), "ha", "auto-vor-upgrade", ""); err == nil {
		t.Fatal("auto- name accepted for a manual snapshot")
	}
	if IsAutoName("auto-vor-upgrade") || !IsAutoName("auto-20261202-100000") {
		t.Fatal("IsAutoName")
	}
}

func TestRebootStartsLateAndResumesAfterRestart(t *testing.T) {
	ctx := context.Background()
	// guest shuts down only after the normal wait: still started
	g := newFake()
	g.state["ha"] = "running"
	polls := 0
	slow := func(c context.Context, u string, a ...string) (string, error) {
		if a[0] == "shutdown" {
			return "", nil
		}
		if a[0] == "domstate" {
			polls++
			if polls > 5 {
				g.state["ha"] = "shut off"
			}
		}
		return g.run(c, u, a...)
	}
	dir := t.TempDir()
	s, _ := newSnapper(g, dir)
	s.Run, s.PollN = slow, 3
	if err := s.SetSettings(ctx, "ha", model.VMSnapshotSettings{AutoBeforeStop: true, Keep: 2}); err != nil {
		t.Fatal(err)
	}
	if err := s.StopWithSnapshot(ctx, "ha", "reboot"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.pendingPath("ha")); err != nil {
		t.Fatal("marker missing during the wait")
	}
	s.Wait()
	if !g.has("start ha") {
		t.Fatalf("late guest not started: %v", g.calls)
	}
	if _, err := os.Stat(s.pendingPath("ha")); err == nil {
		t.Fatal("marker left after the start")
	}
	// process died: marker on disk, VM off -> ResumePending starts it
	h := newFake()
	h.state["ha"] = "shut off"
	s2, _ := newSnapper(h, dir)
	s2.setPendingStart("ha", true)
	s2.ResumePending(ctx)
	if !h.has("start ha") {
		t.Fatalf("not resumed: %v", h.calls)
	}
	if _, err := os.Stat(s2.pendingPath("ha")); err == nil {
		t.Fatal("marker left after resume")
	}
}
