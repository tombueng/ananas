package vms

// VM snapshots and clones.
//
// The portal creates INTERNAL qcow2 snapshots of shut-off domains only: libvirt can revert and
// delete them itself, while external snapshots leave an overlay chain to merge by hand and live
// internal snapshots pause the guest and are unreliable with UEFI. Non-qcow2 disks are "not
// supported"; external snapshots are listed read-only; the portal never reverts (the UI shows the commands).

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"nasportal/internal/model"
)

// Runner runs one virsh command (tests replace it with a fake; nothing in
// the tests ever reaches a real libvirt).
type Runner func(ctx context.Context, uri string, args ...string) (string, error)

// Virsh is the real runner.
func Virsh(ctx context.Context, uri string, args ...string) (string, error) {
	return virsh(ctx, uri, args...)
}

const (
	// AutoPrefix marks snapshots made by the "before stop" switch; only these are pruned.
	AutoPrefix  = "auto-"
	DefaultKeep = 3
	MaxKeep     = 20
	// MaxSnapshots per VM: a long qcow2 snapshot chain slows the guest down.
	MaxSnapshots = 32
	maxDescLen   = 200
	// minFreeBytes stays free on the target volume after a clone.
	minFreeBytes = 1 << 30
)

// autoNameRe is exactly the name the portal gives its own snapshots
// (AutoPrefix + 20060102-150405); only these count as automatic.
var autoNameRe = regexp.MustCompile(`^auto-[0-9]{8}-[0-9]{6}$`)

// IsAutoName reports whether a snapshot name is the portal's automatic form.
func IsAutoName(name string) bool { return autoNameRe.MatchString(name) }

var snapNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.+-]{0,63}$`)

// ValidSnapshotName reports whether s is an acceptable snapshot name.
func ValidSnapshotName(s string) bool { return snapNameRe.MatchString(s) }

// CheckDescription validates the free text (no control characters, not
// starting with "-" so virsh never reads it as an option).
func CheckDescription(s string) (string, error) {
	s = strings.TrimSpace(s)
	if len(s) > maxDescLen {
		return "", model.Errorf(model.KindInvalid, "description too long (at most %d characters)", maxDescLen)
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return "", model.Errorf(model.KindInvalid, "description must not contain control characters")
		}
	}
	if strings.HasPrefix(s, "-") {
		return "", model.Errorf(model.KindInvalid, "description must not start with \"-\"")
	}
	return s, nil
}

// Event is reported for every snapshot or clone operation (history, audit).
type Event struct {
	Kind     string // vm.snapshot.create | .delete | .prune | .skipped, vm.clone
	VM       string
	Snapshot string
	Result   string // ok | error
	Detail   string
	Auto     bool // done by the portal on its own (not on a user request)
}

// Snapper manages snapshots and clones of domains.
type Snapper struct {
	URI       string
	Run       Runner // nil = Virsh
	StatePath string // JSON file with the per-VM switches ("" = RAM only)
	// Notify receives every operation; nil = nothing.
	Notify func(Event)
	Now    func() time.Time
	// hooks for tests
	LookPath func(string) (string, error)
	FileSize func(path string) (int64, error) // bytes on disk
	Free     func(dir string) (uint64, error) // free bytes of the volume
	Sleep    func(time.Duration)              // pause between polls
	PollN    int                              // polls while waiting for shutdown (default 90)
	PollGap  time.Duration                    // time between polls (default 2 s)
	wg       sync.WaitGroup
	mu       sync.Mutex // state file
	busy     sync.Map   // vm -> struct{}: one background sequence per VM
}

func (s *Snapper) run(ctx context.Context, args ...string) (string, error) {
	r := s.Run
	if r == nil {
		r = Virsh
	}
	return r(ctx, s.URI, args...)
}

func (s *Snapper) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Snapper) notify(e Event) {
	if s.Notify != nil {
		s.Notify(e)
	}
}

// Wait blocks until background sequences (auto snapshot after shutdown) end; for tests.
func (s *Snapper) Wait() { s.wg.Wait() }

// ---------------- domain XML ----------------

type domDisk struct {
	Device string `xml:"device,attr"`
	Type   string `xml:"type,attr"`
	Driver struct {
		Type string `xml:"type,attr"`
	} `xml:"driver"`
	Source struct {
		File string `xml:"file,attr"`
	} `xml:"source"`
	Target struct {
		Dev string `xml:"dev,attr"`
	} `xml:"target"`
}

type diskXML struct {
	Devices struct {
		Disks []domDisk `xml:"disk"`
	} `xml:"devices"`
}

// diskPlan reads the disks (device "disk") of a domain.
func (s *Snapper) disks(ctx context.Context, vm string) ([]domDisk, error) {
	out, err := s.run(ctx, "dumpxml", vm)
	if err != nil {
		return nil, err
	}
	var d diskXML
	if err := xml.Unmarshal([]byte(out), &d); err != nil {
		return nil, model.Errorf(model.KindInternal, "cannot read the domain definition: %v", err)
	}
	var disks []domDisk
	for _, dk := range d.Devices.Disks {
		if dk.Device == "disk" {
			disks = append(disks, dk)
		}
	}
	return disks, nil
}

// SnapshotSupport says whether internal snapshots work: every disk must be a
// qcow2 file. reason is a code (no_disk, not_qcow2), detail names the disk.
func SnapshotSupport(disks []domDisk) (ok bool, reason, detail string) {
	if len(disks) == 0 {
		return false, "no_disk", ""
	}
	for _, d := range disks {
		if d.Driver.Type != "qcow2" {
			f := d.Driver.Type
			if f == "" {
				f = "unknown format"
			}
			return false, "not_qcow2", d.Target.Dev + ": " + f
		}
	}
	return true, "", ""
}

func (s *Snapper) domState(ctx context.Context, vm string) (string, error) {
	out, err := s.run(ctx, "domstate", vm)
	return strings.TrimSpace(out), err
}

// ---------------- snapshot list ----------------

type snapXML struct {
	Name        string `xml:"name"`
	Description string `xml:"description"`
	State       string `xml:"state"`
	Created     int64  `xml:"creationTime"`
	Parent      struct {
		Name string `xml:"name"`
	} `xml:"parent"`
	Memory struct {
		Snapshot string `xml:"snapshot,attr"`
	} `xml:"memory"`
	Disks struct {
		Disk []struct {
			Snapshot string `xml:"snapshot,attr"`
		} `xml:"disk"`
	} `xml:"disks"`
}

// ParseSnapshotXML reads `virsh snapshot-dumpxml`.
func ParseSnapshotXML(vm, xmlText string) (model.VMSnapshot, error) {
	var x snapXML
	if err := xml.Unmarshal([]byte(xmlText), &x); err != nil {
		return model.VMSnapshot{}, err
	}
	sn := model.VMSnapshot{Name: x.Name, Description: strings.TrimSpace(x.Description), Created: x.Created,
		State: x.State, Parent: x.Parent.Name, Auto: IsAutoName(x.Name)}
	if x.Memory.Snapshot == "external" {
		sn.External = true
	}
	for _, d := range x.Disks.Disk {
		if d.Snapshot == "external" {
			sn.External = true
		}
	}
	if !sn.External && ValidName(vm) && ValidSnapshotName(sn.Name) {
		sn.Revert = RevertCommands(vm, sn.Name, sn.State == "running" || sn.State == "paused")
	}
	return sn, nil
}

// RevertCommands are the exact steps the UI shows; the portal never runs them.
func RevertCommands(vm, snap string, hadMemory bool) []string {
	c := []string{"virsh shutdown " + vm, "virsh domstate " + vm + "   # wait for: shut off", "virsh snapshot-revert " + vm + " " + snap}
	if !hadMemory {
		c = append(c, "virsh start "+vm)
	}
	return c
}

func (s *Snapper) list(ctx context.Context, vm string) ([]model.VMSnapshot, error) {
	out, err := s.run(ctx, "snapshot-list", vm, "--name")
	if err != nil {
		return nil, err
	}
	var res []model.VMSnapshot
	for _, n := range strings.Fields(out) {
		if !ValidSnapshotName(n) {
			continue
		}
		xmlText, err := s.run(ctx, "snapshot-dumpxml", vm, n)
		if err != nil {
			return nil, err
		}
		sn, err := ParseSnapshotXML(vm, xmlText)
		if err != nil {
			continue
		}
		res = append(res, sn)
	}
	sort.SliceStable(res, func(i, j int) bool {
		if res[i].Created != res[j].Created {
			return res[i].Created > res[j].Created
		}
		return res[i].Name > res[j].Name
	})
	return res, nil
}

// Info returns snapshots, settings and capabilities of one domain.
func (s *Snapper) Info(ctx context.Context, vm string) (model.VMSnapshotInfo, error) {
	if !ValidName(vm) {
		return model.VMSnapshotInfo{}, model.Errorf(model.KindInvalid, "invalid VM name")
	}
	st, err := s.domState(ctx, vm)
	if err != nil {
		return model.VMSnapshotInfo{}, err
	}
	disks, err := s.disks(ctx, vm)
	if err != nil {
		return model.VMSnapshotInfo{}, err
	}
	info := model.VMSnapshotInfo{VM: vm, State: st, Snapshots: []model.VMSnapshot{}, Settings: s.Settings(vm)}
	info.Supported, info.Reason, info.ReasonDetail = SnapshotSupport(disks)
	if snaps, err := s.list(ctx, vm); err == nil {
		info.Snapshots = append(info.Snapshots, snaps...)
	} else if info.Supported {
		return info, err
	}
	switch {
	case st != "shut off":
		info.CloneReason = "running"
	case !s.hasTool("virt-clone"):
		info.CloneReason = "no_tool"
	default:
		info.CanClone = true
	}
	return info, nil
}

func (s *Snapper) hasTool(name string) bool {
	lp := s.LookPath
	if lp == nil {
		lp = lookPath
	}
	_, err := lp(name)
	return err == nil
}

// ---------------- create and delete ----------------

// Create takes an internal snapshot of a domain that is shut off.
func (s *Snapper) Create(ctx context.Context, vm, name, desc string) error {
	return s.create(ctx, vm, name, desc, false)
}

func (s *Snapper) create(ctx context.Context, vm, name, desc string, auto bool) (err error) {
	defer func() { s.report("vm.snapshot.create", vm, name, err, auto) }()
	if !ValidName(vm) {
		return model.Errorf(model.KindInvalid, "invalid VM name")
	}
	if !ValidSnapshotName(name) {
		return model.Errorf(model.KindInvalid, "invalid snapshot name (letters, digits, . _ + -, at most 64 characters)")
	}
	if !auto && strings.HasPrefix(name, AutoPrefix) {
		return model.Errorf(model.KindInvalid, "names starting with %q are reserved for automatic snapshots", AutoPrefix)
	}
	if desc, err = CheckDescription(desc); err != nil {
		return err
	}
	st, err := s.domState(ctx, vm)
	if err != nil {
		return err
	}
	if st != "shut off" {
		return model.Errorf(model.KindBusy, "VM %q is %s: shut it down first (a snapshot of a running VM would pause it while the memory is written)", vm, st)
	}
	disks, err := s.disks(ctx, vm)
	if err != nil {
		return err
	}
	if ok, _, d := SnapshotSupport(disks); !ok {
		return model.Errorf(model.KindInvalid, "snapshots are not supported for this VM (all disks must be qcow2; %s)", d)
	}
	existing, err := s.list(ctx, vm)
	if err != nil {
		return err
	}
	if len(existing) >= MaxSnapshots {
		return model.Errorf(model.KindConflict, "VM %q already has %d snapshots: delete old ones first", vm, len(existing))
	}
	for _, e := range existing {
		if e.Name == name {
			return model.Errorf(model.KindConflict, "a snapshot named %q already exists", name)
		}
	}
	args := []string{"snapshot-create-as", vm, "--name", name}
	if desc != "" {
		args = append(args, "--description", desc)
	}
	_, err = s.run(ctx, args...)
	return err
}

// Delete removes an internal snapshot of a domain that is shut off. External
// snapshots are refused with the manual way.
func (s *Snapper) Delete(ctx context.Context, vm, name string) error {
	return s.delete(ctx, vm, name, false)
}

func (s *Snapper) delete(ctx context.Context, vm, name string, auto bool) (err error) {
	defer func() { s.report("vm.snapshot.delete", vm, name, err, auto) }()
	if !ValidName(vm) {
		return model.Errorf(model.KindInvalid, "invalid VM name")
	}
	if !ValidSnapshotName(name) {
		return model.Errorf(model.KindInvalid, "invalid snapshot name")
	}
	st, err := s.domState(ctx, vm)
	if err != nil {
		return err
	}
	if st != "shut off" {
		return model.Errorf(model.KindBusy, "VM %q is %s: shut it down before deleting snapshots", vm, st)
	}
	snaps, err := s.list(ctx, vm)
	if err != nil {
		return err
	}
	var found *model.VMSnapshot
	for i := range snaps {
		if snaps[i].Name == name {
			found = &snaps[i]
		}
	}
	if found == nil {
		return model.Errorf(model.KindNotFound, "snapshot %q does not exist", name)
	}
	if found.External {
		return model.Errorf(model.KindConflict, "%q is an external snapshot: the portal does not remove those. On the host: virsh domblklist %s, then virsh blockcommit %s <disk> --active --pivot (running) or merge the overlay with qemu-img commit (shut off), then virsh snapshot-delete %s %s --metadata", name, vm, vm, vm, name)
	}
	_, err = s.run(ctx, "snapshot-delete", vm, name)
	return err
}

func (s *Snapper) report(kind, vm, snap string, err error, auto bool) {
	e := Event{Kind: kind, VM: vm, Snapshot: snap, Result: "ok", Auto: auto}
	if err != nil {
		e.Result, e.Detail = "error", err.Error()
	}
	s.notify(e)
}

// Prune deletes automatic snapshots beyond the newest keep ones.
func (s *Snapper) Prune(ctx context.Context, vm string, keep int) error {
	snaps, err := s.list(ctx, vm)
	if err != nil {
		return err
	}
	n := 0
	var first error
	for _, sn := range snaps { // newest first
		if !sn.Auto || sn.External {
			continue
		}
		n++
		if n <= keep {
			continue
		}
		if err := s.delete(ctx, vm, sn.Name, true); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// ---------------- switches (state file) ----------------

type stateFile struct {
	VMs map[string]model.VMSnapshotSettings `json:"vms"`
}

func (s *Snapper) load() stateFile {
	st := stateFile{VMs: map[string]model.VMSnapshotSettings{}}
	if s.StatePath == "" {
		return st
	}
	if b, err := os.ReadFile(s.StatePath); err == nil {
		_ = json.Unmarshal(b, &st)
		if st.VMs == nil {
			st.VMs = map[string]model.VMSnapshotSettings{}
		}
	}
	return st
}

// Settings returns the switches of a VM (default: off, keep 3).
func (s *Snapper) Settings(vm string) model.VMSnapshotSettings {
	s.mu.Lock()
	defer s.mu.Unlock()
	set, ok := s.load().VMs[vm]
	if !ok || set.Keep < 1 || set.Keep > MaxKeep {
		set.Keep = DefaultKeep
	}
	return set
}

// SetSettings stores the switches of an existing VM.
func (s *Snapper) SetSettings(ctx context.Context, vm string, set model.VMSnapshotSettings) error {
	if !ValidName(vm) {
		return model.Errorf(model.KindInvalid, "invalid VM name")
	}
	if set.Keep < 1 || set.Keep > MaxKeep {
		return model.Errorf(model.KindInvalid, "keep: 1 to %d", MaxKeep)
	}
	if _, err := s.domState(ctx, vm); err != nil {
		return err
	}
	if s.StatePath == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.load()
	st.VMs[vm] = set
	b, _ := json.MarshalIndent(st, "", "  ")
	if err := os.MkdirAll(filepath.Dir(s.StatePath), 0o700); err != nil {
		return model.Errorf(model.KindInternal, "%v", err)
	}
	tmp := s.StatePath + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return model.Errorf(model.KindInternal, "%v", err)
	}
	return os.Rename(tmp, s.StatePath)
}

// ---------------- stop with snapshot ----------------

// AutoOn reports whether the portal snapshots this VM before it stops it.
func (s *Snapper) AutoOn(vm string) bool { return s.Settings(vm).AutoBeforeStop }

// StopWithSnapshot handles "shutdown" and "reboot" for a VM with the switch on: asks the guest to
// shut down (never forces it), waits in the background, takes an automatic snapshot, prunes old
// ones and, for "reboot", starts the VM again (a marker file lets ResumePending finish it).
func (s *Snapper) StopWithSnapshot(ctx context.Context, vm, action string) error {
	if action != "shutdown" && action != "reboot" {
		return model.Errorf(model.KindInvalid, "unknown action %q", action)
	}
	disks, err := s.disks(ctx, vm)
	if err != nil {
		return err
	}
	if ok, _, d := SnapshotSupport(disks); !ok {
		// not an error: the action itself still happens, the missing snapshot is noted
		s.notify(Event{Kind: "vm.snapshot.skipped", VM: vm, Result: "error", Auto: true, Detail: "snapshots not supported (" + d + ")"})
		_, err = s.run(ctx, action, vm)
		return err
	}
	if _, loaded := s.busy.LoadOrStore(vm, struct{}{}); loaded {
		return model.Errorf(model.KindBusy, "a stop with snapshot is already in progress for %q", vm)
	}
	// a reboot must end with a running VM even if this process or the wait is cut short
	if action == "reboot" {
		s.setPendingStart(vm, true)
	}
	if _, err := s.run(ctx, "shutdown", vm); err != nil {
		s.busy.Delete(vm)
		s.setPendingStart(vm, false)
		return err
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer s.busy.Delete(vm)
		s.afterShutdown(vm, action)
	}()
	return nil
}

func (s *Snapper) afterShutdown(vm, action string) {
	n, gap, sleep := s.PollN, s.PollGap, s.Sleep
	if n == 0 {
		n = 90
	}
	if gap == 0 {
		gap = 2 * time.Second
	}
	if sleep == nil {
		sleep = time.Sleep
	}
	ctx := context.Background()
	// phase 1: the normal wait (3 minutes). Phase 2, only for "reboot": the guest is
	// slow, so keep waiting (slowly) instead of leaving the VM off for good.
	lateN, lateGap := 0, 10*time.Second
	if action == "reboot" {
		lateN = 180 // 30 minutes
		if s.PollN != 0 {
			lateN = s.PollN // tests: short
		}
		if s.PollGap != 0 {
			lateGap = s.PollGap
		}
	}
	for i := 0; i < n+lateN; i++ {
		if i == n {
			s.notify(Event{Kind: "vm.snapshot.skipped", VM: vm, Result: "error", Auto: true,
				Detail: "the guest did not shut down in time yet: still waiting, the VM is started when it is off"})
		}
		st, err := s.domState(ctx, vm)
		if err == nil && st == "shut off" {
			set := s.Settings(vm)
			name := AutoPrefix + s.now().Format("20060102-150405")
			if err := s.create(ctx, vm, name, "before "+action+" from the portal", true); err == nil {
				_ = s.Prune(ctx, vm, set.Keep)
			}
			if action == "reboot" {
				// the VM is started again even if the snapshot failed: the user asked for a reboot
				if _, err := s.run(ctx, "start", vm); err != nil {
					// marker stays: ResumePending tries again
					s.report("vm.snapshot.skipped", vm, "", fmt.Errorf("start after reboot failed (will retry): %w", err), true)
					return
				}
				s.setPendingStart(vm, false)
			}
			return
		}
		if i < n {
			sleep(gap)
		} else {
			sleep(lateGap)
		}
	}
	s.notify(Event{Kind: "vm.snapshot.skipped", VM: vm, Result: "error", Auto: true,
		Detail: "the guest did not shut down in time: no snapshot taken" + map[bool]string{true: ", not started again (the portal retries when the VM is off)", false: ""}[action == "reboot"]})
}

// pendingPath is the marker of "start this VM when it is off" (reboot with
// snapshot); "" when there is no state directory.
func (s *Snapper) pendingPath(vm string) string {
	if s.StatePath == "" || !ValidName(vm) {
		return ""
	}
	return filepath.Join(filepath.Dir(s.StatePath), "vm-pending-start."+vm)
}

func (s *Snapper) setPendingStart(vm string, on bool) {
	p := s.pendingPath(vm)
	if p == "" {
		return
	}
	if !on {
		_ = os.Remove(p)
		return
	}
	_ = os.MkdirAll(filepath.Dir(p), 0o700)
	_ = os.WriteFile(p, []byte(s.now().UTC().Format(time.RFC3339)+"\n"), 0o600)
}

// PendingStartMaxAge: an older marker is dropped (the user has moved on).
const PendingStartMaxAge = 24 * time.Hour

// ResumePending starts VMs whose reboot was cut short (marker present, no
// background wait running for them) as soon as they are shut off. Called by
// the helper whenever it lists VMs; cheap without markers.
func (s *Snapper) ResumePending(ctx context.Context) {
	if s.StatePath == "" {
		return
	}
	files, _ := filepath.Glob(filepath.Join(filepath.Dir(s.StatePath), "vm-pending-start.*"))
	for _, f := range files {
		vm := strings.TrimPrefix(filepath.Base(f), "vm-pending-start.")
		if !ValidName(vm) {
			continue
		}
		if _, busy := s.busy.Load(vm); busy {
			continue
		}
		if fi, err := os.Stat(f); err != nil || time.Since(fi.ModTime()) > PendingStartMaxAge {
			_ = os.Remove(f)
			continue
		}
		st, err := s.domState(ctx, vm)
		switch {
		case err != nil:
		case st == "shut off":
			if _, err := s.run(ctx, "start", vm); err != nil {
				s.report("vm.snapshot.skipped", vm, "", fmt.Errorf("start after reboot failed (will retry): %w", err), true)
			} else {
				_ = os.Remove(f)
			}
		case st == "running":
			_ = os.Remove(f)
		}
	}
}

// ---------------- clone ----------------

// ClonePlan is the checked clone request.
type ClonePlan struct {
	Argv     []string // virt-clone …
	Required uint64   // bytes the copies need
}

// PrepareClone checks everything before the long copy starts: names, state
// (shut off), tool, free space. The caller runs Argv as a job.
func (s *Snapper) PrepareClone(ctx context.Context, vm, newName string) (ClonePlan, error) {
	if !ValidName(vm) || !ValidName(newName) {
		return ClonePlan{}, model.Errorf(model.KindInvalid, "invalid VM name (letters, digits, . _ + -, at most 64 characters)")
	}
	if vm == newName {
		return ClonePlan{}, model.Errorf(model.KindInvalid, "the clone needs a different name")
	}
	if !s.hasTool("virt-clone") {
		return ClonePlan{}, model.Errorf(model.KindUnavailable, "virt-clone is not installed (apt install virtinst)")
	}
	st, err := s.domState(ctx, vm)
	if err != nil {
		return ClonePlan{}, err
	}
	if st != "shut off" {
		return ClonePlan{}, model.Errorf(model.KindBusy, "VM %q is %s: only a VM that is shut off can be cloned", vm, st)
	}
	names, err := s.run(ctx, "list", "--all", "--name")
	if err != nil {
		return ClonePlan{}, err
	}
	for _, n := range strings.Fields(names) {
		if n == newName {
			return ClonePlan{}, model.Errorf(model.KindConflict, "a VM named %q already exists", newName)
		}
	}
	disks, err := s.disks(ctx, vm)
	if err != nil {
		return ClonePlan{}, err
	}
	need := map[string]uint64{} // directory -> bytes
	var total uint64
	for _, d := range disks {
		if d.Type != "file" || d.Source.File == "" {
			return ClonePlan{}, model.Errorf(model.KindInvalid, "disk %s is not a file: cloning is not supported", d.Target.Dev)
		}
		size, err := s.fileSize(d.Source.File)
		if err != nil {
			return ClonePlan{}, model.Errorf(model.KindInternal, "cannot read the size of %s: %v", d.Source.File, err)
		}
		need[filepath.Dir(d.Source.File)] += uint64(size)
		total += uint64(size)
	}
	for dir, n := range need {
		free, err := s.free(dir)
		if err != nil {
			return ClonePlan{}, model.Errorf(model.KindInternal, "cannot read the free space of %s: %v", dir, err)
		}
		if free < n+minFreeBytes {
			return ClonePlan{}, model.Errorf(model.KindConflict, "not enough free space in %s: the copy needs %s, %s are free (and 1 GiB must stay free)", dir, humanBytes(n), humanBytes(free))
		}
	}
	return ClonePlan{Required: total,
		Argv: []string{"virt-clone", "--connect", s.URI, "--original", vm, "--name", newName, "--auto-clone"}}, nil
}

// Cloned reports a finished clone job (history).
func (s *Snapper) Cloned(vm, newName string, err error) {
	s.report("vm.clone", vm, newName, err, false)
}

func (s *Snapper) fileSize(p string) (int64, error) {
	if s.FileSize != nil {
		return s.FileSize(p)
	}
	var st syscall.Stat_t
	if err := syscall.Stat(p, &st); err != nil {
		return 0, err
	}
	return st.Blocks * 512, nil
}

func (s *Snapper) free(dir string) (uint64, error) {
	if s.Free != nil {
		return s.Free(dir)
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return st.Bavail * uint64(st.Bsize), nil
}

func humanBytes(n uint64) string {
	switch {
	case n >= 1<<30:
		return strconv.FormatFloat(float64(n)/(1<<30), 'f', 1, 64) + " GiB"
	case n >= 1<<20:
		return strconv.FormatFloat(float64(n)/(1<<20), 'f', 1, 64) + " MiB"
	}
	return strconv.FormatUint(n, 10) + " B"
}

func lookPath(name string) (string, error) { return exec.LookPath(name) }
