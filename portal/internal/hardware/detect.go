package hardware

import (
	"os"
	"path/filepath"
	"strings"
)

// DefaultModel is the model named in the shipped configuration.
const DefaultModel = "DS218+"

// Places Detect looks at (changed by tests).
var (
	unitFiles  = []string{"/etc/systemd/system/ds218plus-hw.service", "/usr/lib/systemd/system/ds218plus-hw.service"}
	modelFiles = []string{"/proc/device-tree/model", "/sys/class/dmi/id/product_name"}
)

// Detect tells a machine without a hardware service apart from a device that has one:
// generic when the model is the default (or empty), the state file folder is missing
// and the hardware service is not installed; then the host's own model name is returned.
func Detect(configured, stateFile string) (name string, generic bool) {
	if configured != "" && configured != DefaultModel {
		return configured, false
	}
	if stateFile != "" {
		if _, err := os.Stat(filepath.Dir(stateFile)); err == nil {
			return configured, false
		}
	}
	for _, u := range unitFiles {
		if _, err := os.Stat(u); err == nil {
			return configured, false
		}
	}
	return hostModel(), true
}

// hostModel reads the name the machine gives itself; empty when it says nothing useful.
func hostModel() string {
	for _, f := range modelFiles {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		s := strings.TrimSpace(strings.Trim(string(b), "\x00"))
		switch strings.ToLower(s) {
		case "", "default string", "to be filled by o.e.m.", "system product name", "system name", "not specified":
			continue
		}
		return s
	}
	return ""
}
