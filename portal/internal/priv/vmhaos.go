package priv

// Home Assistant OS assistant: downloads the official image from GitHub, defines the VM with
// libvirt and starts it. The helper validates every value again and only talks to the fixed
// GitHub project, virsh and xz.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"nasportal/internal/haos"
	"nasportal/internal/model"
	"nasportal/internal/vms"
)

// VMHAOSBackend is the privileged Home Assistant OS assistant.
type VMHAOSBackend interface {
	VMHAOSInfo(ctx context.Context) (model.HAOSInfo, error)
	VMHAOSCreate(ctx context.Context, p model.HAOSParams) (model.JobRef, error)
}

var (
	_ VMHAOSBackend = (*Direct)(nil)
	_ VMHAOSBackend = Client{}
)

const sysClassNet = "/sys/class/net"

func freeBytes(dir string) uint64 {
	for d := dir; d != "/" && d != "."; d = filepath.Dir(d) {
		var st syscall.Statfs_t
		if syscall.Statfs(d, &st) == nil {
			return st.Bavail * uint64(st.Bsize)
		}
	}
	return 0
}

func (d *Direct) haosDir() string {
	if d.cfg.VMs.ImageDir != "" {
		return d.cfg.VMs.ImageDir
	}
	return "/var/lib/libvirt/images"
}

func (d *Direct) VMHAOSInfo(ctx context.Context) (model.HAOSInfo, error) {
	in := model.HAOSInfo{Name: "homeassistant", MemoryMB: 2048, CPUs: 2, Dir: d.haosDir(), NeedBytes: haos.NeedBytes, Bridges: haos.Bridges(sysClassNet)}
	in.FreeBytes = freeBytes(in.Dir)
	no := func(s string) { in.Reasons = append(in.Reasons, s) }
	if runtime.GOARCH != "amd64" {
		no("The Home Assistant OS image for virtual machines is offered here for amd64 machines only.")
	}
	if _, err := os.Stat("/dev/kvm"); err != nil {
		no("No hardware virtualisation (/dev/kvm) on this machine.")
	}
	for _, bin := range []string{"virsh", "xz"} {
		if !haosHave(bin) {
			no(fmt.Sprintf("%s is not installed.", bin))
		}
	}
	if m, _ := filepath.Glob("/usr/share/OVMF/OVMF_CODE*.fd"); len(m) == 0 {
		no("The UEFI firmware is missing (apt install ovmf).")
	}
	if len(in.Bridges) == 0 {
		no("No network bridge found: the VM needs one to appear in your network (see the network page).")
	} else {
		in.Bridge = in.Bridges[0]
	}
	if in.FreeBytes < in.NeedBytes {
		no(fmt.Sprintf("Less than %d GB free in %s.", in.NeedBytes>>30, in.Dir))
	}
	if list, err := vms.List(ctx, d.cfg.VMs.URI); err == nil {
		taken := map[string]bool{}
		for _, v := range list {
			taken[v.Name] = true
			n := strings.ToLower(v.Name)
			if strings.Contains(n, "homeassistant") || strings.Contains(n, "haos") || strings.Contains(n, "hassio") {
				in.Existing = append(in.Existing, v.Name)
			}
		}
		for i := 2; taken[in.Name]; i++ {
			in.Name = fmt.Sprintf("homeassistant-%d", i)
		}
	} else {
		no("libvirt is not reachable.")
	}
	if rel, err := (haos.Client{}).Latest(ctx); err == nil {
		in.Version, in.DownloadURL = rel.Version, rel.URL
	}
	in.Available = len(in.Reasons) == 0
	return in, nil
}

func (d *Direct) VMHAOSCreate(ctx context.Context, p model.HAOSParams) (model.JobRef, error) {
	info, _ := d.VMHAOSInfo(ctx)
	if !info.Available {
		return model.JobRef{}, model.Errorf(model.KindUnavailable, "%s", strings.Join(info.Reasons, " "))
	}
	if err := haos.ValidParams(p, info.Bridges); err != nil {
		return model.JobRef{}, err
	}
	list, err := vms.List(ctx, d.cfg.VMs.URI)
	if err != nil {
		return model.JobRef{}, err
	}
	for _, v := range list {
		if v.Name == p.Name {
			return model.JobRef{}, model.Errorf(model.KindConflict, "a VM named %q already exists", p.Name)
		}
	}
	dir := d.haosDir()
	image := filepath.Join(dir, p.Name+".qcow2")
	if _, err := os.Stat(image); err == nil {
		return model.JobRef{}, model.Errorf(model.KindConflict, "%s already exists", image)
	}
	var rel haos.Release
	if p.Version != "" {
		rel, err = haos.ReleaseFor(p.Version)
	} else {
		rel, err = (haos.Client{}).Latest(ctx)
		if err != nil {
			err = model.Errorf(model.KindUnavailable, "GitHub is not reachable: %v", err)
		}
	}
	if err != nil {
		return model.JobRef{}, err
	}
	p.Version = rel.Version
	uri := d.cfg.VMs.URI
	return d.startJob(ctx, "vm-haos", "Create Home Assistant OS VM "+p.Name, "vm-haos:"+p.Name,
		func(c context.Context, emit func(string)) (err error) {
			if err := os.MkdirAll(dir, 0o711); err != nil {
				return err
			}
			xzFile := image + ".xz.part"
			defined := false
			defer func() {
				os.Remove(xzFile)
				if err != nil {
					if defined {
						_, _ = vms.Virsh(context.Background(), uri, "undefine", "--nvram", p.Name)
					}
					os.Remove(image)
					emit("Cleaned up the partial result.")
				}
			}()
			emit("Home Assistant OS " + rel.Version + ": downloading " + rel.URL)
			sum, err := (haos.Client{}).Download(c, rel.URL, xzFile, emit)
			if err != nil {
				return err
			}
			switch {
			case rel.SHA256 == "":
				emit("GitHub publishes no checksum for this release; the download could not be verified.")
			case sum != rel.SHA256:
				return fmt.Errorf("checksum mismatch: expected %s, got %s", rel.SHA256, sum)
			default:
				emit("Checksum (SHA-256) matches.")
			}
			emit("Unpacking the image …")
			if err := haos.Unpack(c, xzFile, image); err != nil {
				return err
			}
			xml := filepath.Join(dir, "."+p.Name+".xml")
			if err := os.WriteFile(xml, []byte(haos.DomainXML(p, image)), 0o600); err != nil {
				return err
			}
			defer os.Remove(xml)
			emit("Defining the VM …")
			if _, err := vms.Virsh(c, uri, "define", xml); err != nil {
				return err
			}
			defined = true
			if _, err := vms.Virsh(c, uri, "autostart", p.Name); err != nil {
				return err
			}
			emit("Starting the VM …")
			if _, err := vms.Virsh(c, uri, "start", p.Name); err != nil {
				return err
			}
			emit("Done. The VM starts for the first time; Home Assistant answers on port 8123 of its address after a few minutes.")
			return nil
		}, p.Name)
}

func haosHave(bin string) bool {
	for _, d := range []string{"/usr/bin", "/bin", "/usr/sbin", "/sbin"} {
		if _, err := os.Stat(filepath.Join(d, bin)); err == nil {
			return true
		}
	}
	return false
}

func init() {
	need := func(b Backend) (VMHAOSBackend, error) {
		hb, ok := b.(VMHAOSBackend)
		if !ok {
			return nil, model.Errorf(model.KindUnavailable, "the helper cannot create Home Assistant OS VMs")
		}
		return hb, nil
	}
	adminOps["vm.haos_info"] = opDef{false, func(ctx context.Context, b Backend, a Args) (any, error) {
		hb, err := need(b)
		if err != nil {
			return nil, err
		}
		return hb.VMHAOSInfo(ctx)
	}}
	adminOps["vm.haos_create"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		hb, err := need(b)
		if err != nil {
			return nil, err
		}
		if a.HAOS == nil {
			return nil, model.Errorf(model.KindInvalid, "missing arguments")
		}
		return hb.VMHAOSCreate(ctx, *a.HAOS)
	}}
}

func (c Client) VMHAOSInfo(ctx context.Context) (model.HAOSInfo, error) {
	var out model.HAOSInfo
	err := c.call(ctx, "vm.haos_info", Args{}, &out)
	return out, err
}

func (c Client) VMHAOSCreate(ctx context.Context, p model.HAOSParams) (model.JobRef, error) {
	var out model.JobRef
	err := c.call(ctx, "vm.haos_create", Args{HAOS: &p}, &out)
	return out, err
}
