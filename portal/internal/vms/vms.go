// Package vms lists and controls libvirt domains through virsh.
package vms

import (
	"context"
	"errors"
	"net/netip"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"nasportal/internal/model"
)

var nameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.+-]{0,63}$`)

// ValidName reports whether s is an acceptable domain name.
func ValidName(s string) bool { return nameRe.MatchString(s) }

// Actions allowed on domains. "shutdown" asks the guest (ACPI), it never
// pulls the plug.
var Actions = map[string]bool{"start": true, "shutdown": true, "reboot": true}

func virsh(ctx context.Context, uri string, args ...string) (string, error) {
	if _, err := exec.LookPath("virsh"); err != nil {
		return "", model.Errorf(model.KindUnavailable, "virsh not installed (apt install libvirt-clients)")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "virsh", append([]string{"-c", uri, "-q"}, args...)...)
	cmd.Env = []string{"LC_ALL=C", "PATH=/usr/bin:/bin:/usr/sbin:/sbin"}
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		var ee *exec.ExitError
		if errors.As(err, &ee) && strings.Contains(msg, "failed to connect") {
			return "", model.Errorf(model.KindUnavailable, "libvirt not reachable: %s", msg)
		}
		if strings.Contains(msg, "failed to get domain") {
			return "", model.Errorf(model.KindNotFound, "%s", msg)
		}
		if strings.Contains(msg, "already active") || strings.Contains(msg, "not running") {
			return "", model.Errorf(model.KindBusy, "%s", msg)
		}
		return "", model.Errorf(model.KindInternal, "virsh: %s", msg)
	}
	return string(out), nil
}

// List returns all defined domains with their details.
func List(ctx context.Context, uri string) ([]model.VM, error) {
	out, err := virsh(ctx, uri, "list", "--all", "--name")
	if err != nil {
		return nil, err
	}
	var vms []model.VM
	for _, name := range strings.Fields(out) {
		if !ValidName(name) {
			continue
		}
		info, err := virsh(ctx, uri, "dominfo", name)
		if err != nil {
			vms = append(vms, model.VM{Name: name, State: "unknown"})
			continue
		}
		vm := ParseDominfo(info)
		vm.Name = name
		vms = append(vms, vm)
	}
	sort.Slice(vms, func(i, j int) bool { return vms[i].Name < vms[j].Name })
	return vms, nil
}

// ParseDominfo reads `virsh dominfo` output.
func ParseDominfo(out string) model.VM {
	var vm model.VM
	for _, line := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		num := func() uint64 { n, _ := strconv.ParseUint(strings.Fields(v + " 0")[0], 10, 64); return n }
		switch strings.TrimSpace(k) {
		case "Name":
			vm.Name = v
		case "UUID":
			vm.UUID = v
		case "State":
			vm.State = v
		case "CPU(s)":
			vm.VCPUs = int(num())
		case "Max memory":
			vm.MaxMemoryKiB = num()
		case "Used memory":
			vm.MemoryKiB = num()
		case "Autostart":
			vm.Autostart = v == "enable"
		case "Persistent":
			vm.Persistent = v == "yes"
		}
	}
	return vm
}

// Action starts, shuts down or reboots a domain.
func Action(ctx context.Context, uri, name, action string) error {
	if !ValidName(name) {
		return model.Errorf(model.KindInvalid, "invalid VM name")
	}
	if !Actions[action] {
		return model.Errorf(model.KindInvalid, "unknown action %q", action)
	}
	_, err := virsh(ctx, uri, action, name)
	return err
}

// BridgedTo lists the domains with an interface on the given bridge
// (`virsh domiflist`, Type bridge).
func BridgedTo(ctx context.Context, uri, bridge string) ([]string, error) {
	vmsList, err := List(ctx, uri)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, vm := range vmsList {
		res, err := virsh(ctx, uri, "domiflist", vm.Name)
		if err != nil {
			continue
		}
		if ParseDomiflistHasBridge(res, bridge) {
			out = append(out, vm.Name)
		}
	}
	return out, nil
}

// ParseDomiflistHasBridge reads `virsh -q domiflist` output.
func ParseDomiflistHasBridge(out, bridge string) bool {
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) >= 3 && f[1] == "bridge" && f[2] == bridge {
			return true
		}
	}
	return false
}

// ParseDomifaddr reads the addresses out of `virsh domifaddr` (-q: no
// header). Loopback and link-local addresses are dropped; the result is
// sorted with IPv4 first.
func ParseDomifaddr(out string) []string {
	seen := map[string]bool{}
	var v4, v6 []string
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 4 {
			continue
		}
		a, err := netip.ParsePrefix(f[3])
		if err != nil {
			continue
		}
		ip := a.Addr()
		if ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() || seen[ip.String()] {
			continue
		}
		seen[ip.String()] = true
		if ip.Is4() {
			v4 = append(v4, ip.String())
		} else {
			v6 = append(v6, ip.String())
		}
	}
	return append(v4, v6...)
}

// Addresses finds the addresses of a running domain: the DHCP lease first,
// then the guest agent, then the host's ARP table (the way for a VM on a
// bridge without libvirt's DHCP).
func Addresses(ctx context.Context, uri, name string) ([]string, error) {
	if !ValidName(name) {
		return nil, model.Errorf(model.KindInvalid, "invalid VM name")
	}
	var last error
	for _, src := range []string{"lease", "agent", "arp"} {
		out, err := virsh(ctx, uri, "domifaddr", name, "--source", src)
		if err != nil {
			last = err
			continue
		}
		if a := ParseDomifaddr(out); len(a) > 0 {
			return a, nil
		}
	}
	return nil, last
}
