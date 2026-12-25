package power

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"nasportal/internal/sysexec"
)

var (
	diskNameRe = regexp.MustCompile(`^(sd[a-z]{1,2}|nvme[0-9]+n[0-9]+|vd[a-z])$`)
)

// DiskInfo is a block device the power page looks at.
type DiskInfo struct {
	Name       string
	Model      string
	Rotational bool
	Transport  string // ata, usb, nvme, virtio, other
}

// ListDisks reads /sys/block. Partitions, device-mapper, md, loop and optical
// devices are left out.
func ListDisks(root string) []DiskInfo {
	ents, _ := os.ReadDir(filepath.Join(root, "sys/block"))
	var out []DiskInfo
	for _, e := range ents {
		n := e.Name()
		if !diskNameRe.MatchString(n) {
			continue
		}
		dir := filepath.Join(root, "sys/block", n)
		d := DiskInfo{Name: n, Transport: "other"}
		if b, err := os.ReadFile(filepath.Join(dir, "queue/rotational")); err == nil {
			d.Rotational = strings.TrimSpace(string(b)) == "1"
		}
		if b, err := os.ReadFile(filepath.Join(dir, "device/model")); err == nil {
			d.Model = strings.TrimSpace(string(b))
		}
		link, _ := os.Readlink(filepath.Join(dir, "device"))
		real, err := filepath.EvalSymlinks(filepath.Join(dir, "device"))
		if err != nil {
			real = link
		}
		switch {
		case strings.HasPrefix(n, "nvme"):
			d.Transport = "nvme"
		case strings.HasPrefix(n, "vd"):
			d.Transport = "virtio"
		case strings.Contains(real, "/usb"):
			d.Transport = "usb"
		case strings.Contains(real, "/ata"):
			d.Transport = "ata"
		}
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// ParseStandby reads the output of `smartctl -n standby -i /dev/X`: a disk in standby is not
// touched ("Device is in STANDBY mode, exit(2)"); an awake one ends with "Power mode is: ACTIVE or IDLE".
func ParseStandby(out string) (state, reason string) {
	u := strings.ToUpper(out)
	switch {
	case strings.Contains(u, "DEVICE IS IN STANDBY MODE"):
		return "standby", ""
	case strings.Contains(u, "DEVICE IS IN SLEEP MODE"):
		return "sleep", ""
	case strings.Contains(u, "DEVICE IS IN IDLE") && strings.Contains(u, "MODE"):
		return "active", ""
	case strings.Contains(u, "POWER MODE IS:") || strings.Contains(u, "POWER MODE WAS:"):
		if strings.Contains(u, "STANDBY") {
			return "standby", ""
		}
		return "active", ""
	case strings.Contains(u, "UNKNOWN USB BRIDGE") || strings.Contains(u, "PLEASE SPECIFY DEVICE TYPE"):
		return "unknown", "usb_bridge"
	case strings.Contains(u, "PERMISSION DENIED") || strings.Contains(u, "OPERATION NOT PERMITTED"):
		return "unknown", "permission"
	case strings.Contains(u, "NO SUCH DEVICE") || strings.Contains(u, "CAN'T OPEN DEVICE"):
		return "unknown", "gone"
	case strings.Contains(u, "SMART SUPPORT IS:") || strings.Contains(u, "DEVICE MODEL:"):
		// information section without a power line (NVMe, some bridges): the disk answered, so it is awake
		return "active", ""
	}
	return "unknown", "unparsed"
}

// ProbeDisk asks one disk without waking it. USB bridges are not probed: they
// need -d options and the boot flash must never be touched.
func ProbeDisk(ctx context.Context, run sysexec.Cmd, d DiskInfo) (state, reason string) {
	if !diskNameRe.MatchString(d.Name) {
		return "unknown", "name"
	}
	if d.Transport == "usb" {
		return "skipped", "usb"
	}
	if d.Transport == "nvme" {
		return "active", "nvme_no_standby_probe"
	}
	out, _ := run(ctx, "", "smartctl", "-n", "standby", "-i", "/dev/"+d.Name)
	return ParseStandby(out)
}

// StandbyCode converts minutes into the ATA standby timer value (hdparm -S): 1-240 are
// multiples of 5 s, 241-251 multiples of 30 min (up to 20 min fine, longer rounded to
// 30 min, at most 330). 0 switches the timer off.
func StandbyCode(minutes int) int {
	switch {
	case minutes <= 0:
		return 0
	case minutes <= 20:
		return minutes * 12
	}
	n := (minutes + 15) / 30
	if n < 1 {
		n = 1
	}
	if n > 11 {
		n = 11
	}
	return 240 + n
}
