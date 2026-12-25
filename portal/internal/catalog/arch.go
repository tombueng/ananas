package catalog

import (
	"fmt"
	"runtime"
	"slices"

	"nasportal/internal/model"
)

// Architectures a template can name in meta.toml (arch = [...]).
var knownArch = []string{"amd64", "arm64", "armv7"}

// HostArch returns the architecture of this device in the vocabulary of the
// catalogue: amd64, arm64 or armv7 (32-bit ARM). Other Go architectures are
// returned unchanged.
func HostArch() string { return archName(runtime.GOARCH) }

func archName(goarch string) string {
	if goarch == "arm" {
		return "armv7"
	}
	return goarch
}

func (m Meta) archErrors() []string {
	var errs []string
	seen := map[string]bool{}
	for _, a := range m.Arch {
		if !slices.Contains(knownArch, a) {
			errs = append(errs, fmt.Sprintf("arch %q: expected one of %v", a, knownArch))
		}
		if seen[a] {
			errs = append(errs, fmt.Sprintf("arch %q listed twice", a))
		}
		seen[a] = true
	}
	return errs
}

// RunsOn reports whether the app is published for the architecture. An app
// without an arch list is offered everywhere (nothing is known).
func (m Meta) RunsOn(arch string) bool { return len(m.Arch) == 0 || slices.Contains(m.Arch, arch) }

func (m *Manager) arch() string {
	if m.Arch != "" {
		return m.Arch
	}
	return HostArch()
}

// archError is the refusal for an app that does not run on this device.
func (m *Manager) archError(meta Meta) error {
	if meta.RunsOn(m.arch()) {
		return nil
	}
	return model.Errorf(model.KindInvalid, "%s does not run on this device: the image exists for %v, the device is %s",
		meta.Name, meta.Arch, m.arch())
}
