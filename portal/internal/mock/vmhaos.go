package mock

import (
	"context"
	"time"

	"nasportal/internal/haos"
	"nasportal/internal/model"
	"nasportal/internal/priv"
)

var _ priv.VMHAOSBackend = (*Source)(nil)

func (s *Source) VMHAOSInfo(context.Context) (model.HAOSInfo, error) {
	return model.HAOSInfo{Available: true, Version: "15.2", Bridges: []string{"br0"}, Bridge: "br0", Dir: "/var/lib/libvirt/images",
		FreeBytes: 412 << 30, NeedBytes: haos.NeedBytes, Name: "homeassistant-2", MemoryMB: 2048, CPUs: 2, Existing: []string{"homeassistant"},
		DownloadURL: "https://github.com/home-assistant/operating-system/releases/download/15.2/haos_ova-15.2.qcow2.xz"}, nil
}

func (s *Source) VMHAOSCreate(ctx context.Context, p model.HAOSParams) (model.JobRef, error) {
	if err := haos.ValidParams(p, []string{"br0"}); err != nil {
		return model.JobRef{}, err
	}
	if _, err := s.mockVM(p.Name); err == nil {
		return model.JobRef{}, model.Errorf(model.KindConflict, "a VM named %q already exists", p.Name)
	}
	run := fakeJob([]string{"Home Assistant OS 15.2: downloading https://github.com/home-assistant/operating-system/releases/download/15.2/haos_ova-15.2.qcow2.xz",
		"downloaded 120 of 420 MB", "downloaded 420 MB", "Checksum (SHA-256) matches.", "Unpacking the image …", "Defining the VM …", "Starting the VM …",
		"Done. The VM starts for the first time; Home Assistant answers on port 8123 of its address after a few minutes."}, 600*time.Millisecond, "")
	return s.start(ctx, "vm-haos", "Create Home Assistant OS VM "+p.Name, "vm-haos:"+p.Name, func(c context.Context, emit func(string)) error {
		if err := run(c, emit); err != nil {
			return err
		}
		s.mu.Lock()
		s.vms = append(s.vms, model.VM{Name: p.Name, UUID: "00000000-0000-4000-8000-000000000043", State: "running",
			VCPUs: p.CPUs, MemoryKiB: uint64(p.MemoryMB) * 1024, MaxMemoryKiB: uint64(p.MemoryMB) * 1024, Persistent: true, Autostart: true})
		s.mu.Unlock()
		return nil
	}, p.Name)
}
