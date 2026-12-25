package sysinfo

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"nasportal/internal/model"
)

// placeholder values firmware vendors leave in DMI fields
var dmiJunk = map[string]bool{"": true, "To be filled by O.E.M.": true, "Default string": true, "Not Specified": true,
	"System Serial Number": true, "None": true, "0123456789": true}

// ReadDMI reads /sys/class/dmi/id below root. product_serial is readable
// by root only; without root Serial stays empty.
func ReadDMI(root string) model.DMI {
	rd := func(name string) string {
		b, err := os.ReadFile(filepath.Join(root, "sys/class/dmi/id", name))
		if err != nil {
			return ""
		}
		v := strings.TrimSpace(string(b))
		if dmiJunk[v] {
			return ""
		}
		return v
	}
	return model.DMI{Vendor: rd("sys_vendor"), Product: rd("product_name"), Version: rd("product_version"),
		Serial: rd("product_serial"), Board: rd("board_name"), BIOS: rd("bios_version"), BIOSDate: rd("bios_date")}
}

// ReadBootAttempt reads the boot-attempt counter written by
// ds218plus-start-ok: "0" = normal start, "2" = a fallback happened since
// the last successful start. Since is the time the start was confirmed.
func ReadBootAttempt(path string) model.BootAttempt {
	var b model.BootAttempt
	if path == "" {
		return b
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return b
	}
	b.Present = true
	b.Value = strings.TrimSpace(string(data))
	b.Fallback = b.Value == "2"
	if st, err := os.Stat(path); err == nil {
		b.Since = st.ModTime().Unix()
	}
	return b
}

// Details combines static information, DMI and the boot-attempt counter.
func (r *Reader) Details(dmi model.DMI, boot model.BootAttempt, modelName, version string) model.SystemDetails {
	info := r.Info()
	d := model.SystemDetails{Hostname: info.Hostname, OS: info.OS, Kernel: info.Kernel, Arch: info.Arch,
		CPUModel: info.CPUModel, Cores: info.Cores, MemTotal: info.Mem.Total, Uptime: info.Uptime,
		BootTime: info.BootTime, Model: modelName, DMI: dmi, BootAttempt: boot, Version: version}
	if d.BootTime == 0 {
		d.BootTime = time.Now().Unix() - int64(info.Uptime)
	}
	return d
}
