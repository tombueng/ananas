package mock

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"nasportal/internal/model"
	"nasportal/internal/priv"
	"nasportal/internal/vms"
)

var _ priv.VMSnapBackend = (*Source)(nil)

// mockVMSnaps keeps the demo snapshots (no libvirt): homeassistant has
// qcow2 disks and a few snapshots, debian-test has a raw disk (the "not
// supported" hint).
type mockVMSnaps struct {
	mu       sync.Mutex
	init     bool
	snaps    map[string][]model.VMSnapshot
	settings map[string]model.VMSnapshotSettings
}

func (m *mockVMSnaps) load() {
	if m.init {
		return
	}
	m.init = true
	now := time.Now()
	mk := func(name, desc string, ago time.Duration, parent string) model.VMSnapshot {
		sn := model.VMSnapshot{Name: name, Description: desc, Created: now.Add(-ago).Unix(), State: "shutoff",
			Parent: parent, Auto: strings.HasPrefix(name, vms.AutoPrefix)}
		sn.Revert = vms.RevertCommands("homeassistant", name, false)
		return sn
	}
	m.snaps = map[string][]model.VMSnapshot{"homeassistant": {
		mk("auto-"+now.Add(-26*time.Hour).Format("20060102-150405"), "before shutdown from the portal", 26*time.Hour, "vor-haos-17"),
		mk("vor-haos-17", "Before the HAOS 17 update", 9*24*time.Hour, ""),
	}}
	m.settings = map[string]model.VMSnapshotSettings{}
}

func (s *Source) mockRawDisk(vm string) bool { return vm == "debian-test" }

func (s *Source) mockVM(vm string) (model.VM, error) {
	if !vms.ValidName(vm) {
		return model.VM{}, model.Errorf(model.KindInvalid, "invalid VM name")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, v := range s.vms {
		if v.Name == vm {
			return v, nil
		}
	}
	return model.VM{}, model.Errorf(model.KindNotFound, "error: failed to get domain '%s'", vm)
}

func (s *Source) VMSnapshots(_ context.Context, vm string) (model.VMSnapshotInfo, error) {
	v, err := s.mockVM(vm)
	if err != nil {
		return model.VMSnapshotInfo{}, err
	}
	m := &s.vmSnaps
	m.mu.Lock()
	defer m.mu.Unlock()
	m.load()
	info := model.VMSnapshotInfo{VM: vm, State: v.State, Supported: true, Snapshots: append([]model.VMSnapshot{}, m.snaps[vm]...),
		Settings: m.settings[vm], CanClone: v.State == "shut off"}
	if info.Settings.Keep == 0 {
		info.Settings.Keep = vms.DefaultKeep
	}
	if !info.CanClone {
		info.CloneReason = "running"
	}
	if s.mockRawDisk(vm) {
		info.Supported, info.Reason, info.ReasonDetail = false, "not_qcow2", "vda: raw"
	}
	sort.SliceStable(info.Snapshots, func(i, j int) bool { return info.Snapshots[i].Created > info.Snapshots[j].Created })
	return info, nil
}

func (s *Source) VMSnapshotCreate(_ context.Context, vm, name, description string) error {
	v, err := s.mockVM(vm)
	if err != nil {
		return err
	}
	if !vms.ValidSnapshotName(name) {
		return model.Errorf(model.KindInvalid, "invalid snapshot name (letters, digits, . _ + -, at most 64 characters)")
	}
	if description, err = vms.CheckDescription(description); err != nil {
		return err
	}
	if v.State != "shut off" {
		return model.Errorf(model.KindBusy, "VM %q is %s: shut it down first (a snapshot of a running VM would pause it while the memory is written)", vm, v.State)
	}
	if s.mockRawDisk(vm) {
		return model.Errorf(model.KindInvalid, "snapshots are not supported for this VM (all disks must be qcow2; vda: raw)")
	}
	m := &s.vmSnaps
	m.mu.Lock()
	defer m.mu.Unlock()
	m.load()
	for _, e := range m.snaps[vm] {
		if e.Name == name {
			return model.Errorf(model.KindConflict, "a snapshot named %q already exists", name)
		}
	}
	parent := ""
	if l := m.snaps[vm]; len(l) > 0 {
		parent = l[len(l)-1].Name
	}
	m.snaps[vm] = append(m.snaps[vm], model.VMSnapshot{Name: name, Description: description, Created: time.Now().Unix(),
		State: "shutoff", Parent: parent, Auto: strings.HasPrefix(name, vms.AutoPrefix), Revert: vms.RevertCommands(vm, name, false)})
	return nil
}

func (s *Source) VMSnapshotDelete(_ context.Context, vm, name string) error {
	v, err := s.mockVM(vm)
	if err != nil {
		return err
	}
	if !vms.ValidSnapshotName(name) {
		return model.Errorf(model.KindInvalid, "invalid snapshot name")
	}
	if v.State != "shut off" {
		return model.Errorf(model.KindBusy, "VM %q is %s: shut it down before deleting snapshots", vm, v.State)
	}
	m := &s.vmSnaps
	m.mu.Lock()
	defer m.mu.Unlock()
	m.load()
	l := m.snaps[vm]
	for i := range l {
		if l[i].Name == name {
			m.snaps[vm] = append(l[:i:i], l[i+1:]...)
			return nil
		}
	}
	return model.Errorf(model.KindNotFound, "snapshot %q does not exist", name)
}

func (s *Source) VMSnapshotSettings(_ context.Context, vm string, set model.VMSnapshotSettings) error {
	if _, err := s.mockVM(vm); err != nil {
		return err
	}
	if set.Keep < 1 || set.Keep > vms.MaxKeep {
		return model.Errorf(model.KindInvalid, "keep: 1 to %d", vms.MaxKeep)
	}
	m := &s.vmSnaps
	m.mu.Lock()
	defer m.mu.Unlock()
	m.load()
	m.settings[vm] = set
	return nil
}

// mockAutoSnapshot mimics "snapshot before the portal stops the VM".
func (s *Source) mockAutoSnapshot(vm, action string) {
	if s.mockRawDisk(vm) {
		return
	}
	m := &s.vmSnaps
	m.mu.Lock()
	defer m.mu.Unlock()
	m.load()
	set := m.settings[vm]
	if !set.AutoBeforeStop {
		return
	}
	if set.Keep == 0 {
		set.Keep = vms.DefaultKeep
	}
	now := time.Now()
	m.snaps[vm] = append(m.snaps[vm], model.VMSnapshot{Name: vms.AutoPrefix + now.Format("20060102-150405"),
		Description: "before " + action + " from the portal", Created: now.Unix(), State: "shutoff", Auto: true,
		Revert: vms.RevertCommands(vm, vms.AutoPrefix+now.Format("20060102-150405"), false)})
	sort.SliceStable(m.snaps[vm], func(i, j int) bool { return m.snaps[vm][i].Created > m.snaps[vm][j].Created })
	n := 0
	var keep []model.VMSnapshot
	for _, sn := range m.snaps[vm] { // newest first
		if sn.Auto {
			n++
			if n > set.Keep {
				continue
			}
		}
		keep = append(keep, sn)
	}
	m.snaps[vm] = keep
}

func (s *Source) VMClone(ctx context.Context, vm, newName string) (model.JobRef, error) {
	v, err := s.mockVM(vm)
	if err != nil {
		return model.JobRef{}, err
	}
	if !vms.ValidName(newName) || newName == vm {
		return model.JobRef{}, model.Errorf(model.KindInvalid, "invalid VM name (letters, digits, . _ + -, at most 64 characters), different from the original")
	}
	if v.State != "shut off" {
		return model.JobRef{}, model.Errorf(model.KindBusy, "VM %q is %s: only a VM that is shut off can be cloned", vm, v.State)
	}
	if _, err := s.mockVM(newName); err == nil {
		return model.JobRef{}, model.Errorf(model.KindConflict, "a VM named %q already exists", newName)
	}
	run := fakeJob([]string{"$ virt-clone --connect qemu:///system --original " + vm + " --name " + newName + " --auto-clone",
		"Allocating '" + newName + ".qcow2'", "Clone '" + newName + "' created successfully."}, 700*time.Millisecond, "")
	return s.start(ctx, "vm-clone", "Clone VM "+vm+" to "+newName, "vm-clone:"+vm, func(c context.Context, emit func(string)) error {
		if err := run(c, emit); err != nil {
			return err
		}
		s.mu.Lock()
		s.vms = append(s.vms, model.VM{Name: newName, UUID: "00000000-0000-4000-8000-" + "000000000042", State: "shut off",
			VCPUs: v.VCPUs, MemoryKiB: v.MemoryKiB, MaxMemoryKiB: v.MaxMemoryKiB, Persistent: true})
		s.mu.Unlock()
		return nil
	}, newName)
}
