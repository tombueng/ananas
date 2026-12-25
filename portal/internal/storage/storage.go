// Package storage lists file systems (statfs), block devices (/sys/block),
// btrfs usage (btrfs filesystem usage -b) and SMART data (smartctl -j).
package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"nasportal/internal/model"
)

// Real (disk-backed) file system types worth showing.
var realFS = map[string]bool{"ext2": true, "ext3": true, "ext4": true, "btrfs": true, "xfs": true,
	"f2fs": true, "vfat": true, "exfat": true, "zfs": true, "jfs": true, "ntfs3": true, "ntfs": true}

// Mount is one line of /proc/self/mounts.
type Mount struct{ Device, Point, FSType string }

// ParseMounts reads /proc/self/mounts, keeps real file systems and drops
// duplicate mounts of the same device (btrfs subvolumes, bind mounts),
// keeping the shortest mount point.
func ParseMounts(data []byte) []Mount {
	byDev := map[string]Mount{}
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(line)
		if len(f) < 3 || !realFS[f[2]] {
			continue
		}
		m := Mount{Device: unescape(f[0]), Point: unescape(f[1]), FSType: f[2]}
		if strings.HasPrefix(m.Point, "/var/lib/docker/") || strings.HasPrefix(m.Point, "/snap/") {
			continue
		}
		if old, ok := byDev[m.Device]; !ok || len(m.Point) < len(old.Point) {
			byDev[m.Device] = m
		}
	}
	out := make([]Mount, 0, len(byDev))
	for _, m := range byDev {
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Point < out[j].Point })
	return out
}

func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if v, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// Filesystems returns usage for all real mounts.
func Filesystems(mountsFile string) ([]model.Filesystem, error) {
	data, err := os.ReadFile(mountsFile)
	if err != nil {
		return nil, err
	}
	var out []model.Filesystem
	for _, m := range ParseMounts(data) {
		var st syscall.Statfs_t
		if err := syscall.Statfs(m.Point, &st); err != nil {
			continue
		}
		bs := uint64(st.Bsize)
		fs := model.Filesystem{Mount: m.Point, Device: m.Device, FSType: m.FSType,
			Size: st.Blocks * bs, Avail: st.Bavail * bs}
		if st.Blocks >= st.Bfree {
			fs.Used = (st.Blocks - st.Bfree) * bs
		}
		out = append(out, fs)
	}
	return out, nil
}

var diskNameRe = regexp.MustCompile(`^(sd[a-z]+|nvme[0-9]+n[0-9]+|vd[a-z]+|mmcblk[0-9]+)$`)

// ValidDevice reports whether path names a whole disk we may query.
func ValidDevice(path string) bool {
	name, ok := strings.CutPrefix(path, "/dev/")
	return ok && diskNameRe.MatchString(name)
}

// Disks lists whole disks from sysfs (root "/" normally).
func Disks(root string) []model.Disk {
	entries, _ := os.ReadDir(filepath.Join(root, "sys/block"))
	var out []model.Disk
	for _, e := range entries {
		name := e.Name()
		if !diskNameRe.MatchString(name) {
			continue
		}
		base := filepath.Join(root, "sys/block", name)
		rd := func(rel string) string {
			b, _ := os.ReadFile(filepath.Join(base, rel))
			return strings.TrimSpace(string(b))
		}
		sectors, _ := strconv.ParseUint(rd("size"), 10, 64)
		if sectors == 0 {
			continue // empty card reader etc.
		}
		d := model.Disk{Name: name, Path: "/dev/" + name, Size: sectors * 512,
			Model:      strings.TrimSpace(rd("device/vendor") + " " + rd("device/model")),
			Rotational: rd("queue/rotational") == "1"}
		if d.Model == "" {
			d.Model = rd("device/model")
		}
		if strings.HasPrefix(d.Model, "ATA ") {
			d.Model = strings.TrimPrefix(d.Model, "ATA ")
		}
		out = append(out, d)
	}
	return out
}

// ---- btrfs ----

// ParseBtrfsUsage parses `btrfs filesystem usage -b <mount>`.
func ParseBtrfsUsage(out []byte) (model.Btrfs, error) {
	var b model.Btrfs
	found := false
	for _, line := range strings.Split(string(out), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok {
			continue
		}
		f := strings.Fields(v)
		if len(f) == 0 {
			continue
		}
		num := func() uint64 { n, _ := strconv.ParseUint(f[0], 10, 64); return n }
		flt := func() float64 { n, _ := strconv.ParseFloat(f[0], 64); return n }
		switch k {
		case "Device size":
			b.DeviceSize, found = num(), true
		case "Device allocated":
			b.Allocated = num()
		case "Device unallocated":
			b.Unallocated = num()
		case "Used":
			if b.Used == 0 {
				b.Used = num()
			}
		case "Free (estimated)":
			b.FreeEstimated = num()
		case "Data ratio":
			b.DataRatio = flt()
		case "Metadata ratio":
			b.MetadataRatio = flt()
		}
	}
	if !found {
		return b, errors.New("unexpected btrfs output")
	}
	return b, nil
}

// BtrfsUsage runs btrfs for a mount point (needs root).
func BtrfsUsage(ctx context.Context, mount string) (model.Btrfs, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "btrfs", "filesystem", "usage", "-b", mount).Output()
	if err != nil {
		return model.Btrfs{}, fmt.Errorf("btrfs filesystem usage: %w", err)
	}
	return ParseBtrfsUsage(out)
}

// ---- SMART ----

type smartJSON struct {
	Smartctl struct {
		ExitStatus int `json:"exit_status"`
		Messages   []struct {
			String   string `json:"string"`
			Severity string `json:"severity"`
		} `json:"messages"`
	} `json:"smartctl"`
	ModelName       string `json:"model_name"`
	SerialNumber    string `json:"serial_number"`
	FirmwareVersion string `json:"firmware_version"`
	SmartStatus     *struct {
		Passed bool `json:"passed"`
	} `json:"smart_status"`
	Temperature *struct {
		Current float64 `json:"current"`
	} `json:"temperature"`
	PowerOnTime *struct {
		Hours int64 `json:"hours"`
	} `json:"power_on_time"`
	PowerCycleCount    int64 `json:"power_cycle_count"`
	ATASmartAttributes *struct {
		Table []struct {
			ID    int    `json:"id"`
			Name  string `json:"name"`
			Value int    `json:"value"`
			Raw   struct {
				Value int64 `json:"value"`
			} `json:"raw"`
		} `json:"table"`
	} `json:"ata_smart_attributes"`
	NVMe *struct {
		PercentageUsed int     `json:"percentage_used"`
		MediaErrors    int64   `json:"media_errors"`
		Temperature    float64 `json:"temperature"`
	} `json:"nvme_smart_health_information_log"`
	ATASmartData *struct {
		SelfTest struct {
			Status struct {
				Value            int    `json:"value"`
				String           string `json:"string"`
				RemainingPercent int    `json:"remaining_percent"`
			} `json:"status"`
		} `json:"self_test"`
	} `json:"ata_smart_data"`
	SelfTestLog *struct {
		Standard struct {
			Table []struct {
				Type struct {
					String string `json:"string"`
				} `json:"type"`
				Status struct {
					String string `json:"string"`
					Passed *bool  `json:"passed"`
				} `json:"status"`
				LifetimeHours int64 `json:"lifetime_hours"`
			} `json:"table"`
		} `json:"standard"`
	} `json:"ata_smart_self_test_log"`
}

// ParseSmartctl interprets `smartctl -j -a` output. exit is smartctl's exit
// status (a bit mask, see smartctl(8)).
func ParseSmartctl(data []byte, exit int) model.SMART {
	s := model.SMART{Checked: time.Now().Unix()}
	var j smartJSON
	if err := json.Unmarshal(data, &j); err != nil {
		s.Error = "smartctl output unreadable"
		return s
	}
	if exit&2 != 0 { // device open failed, or in standby with -n standby
		for _, m := range j.Smartctl.Messages {
			if strings.Contains(strings.ToLower(m.String), "standby") {
				s.Standby = true
			}
		}
		if !s.Standby {
			s.Error = "device could not be opened"
			if len(j.Smartctl.Messages) > 0 {
				s.Error = j.Smartctl.Messages[0].String
			}
		}
		return s
	}
	s.Available = j.SmartStatus != nil
	s.Model, s.Serial, s.Firmware = j.ModelName, j.SerialNumber, j.FirmwareVersion
	if j.SmartStatus != nil {
		p := j.SmartStatus.Passed && exit&8 == 0
		s.Passed = &p
	}
	if j.Temperature != nil && j.Temperature.Current > 0 {
		t := j.Temperature.Current
		s.Temp = &t
	}
	if j.PowerOnTime != nil {
		s.PowerOnHours = j.PowerOnTime.Hours
	}
	s.PowerCycles = j.PowerCycleCount
	if a := j.ATASmartAttributes; a != nil {
		for _, at := range a.Table {
			switch at.ID {
			case 5:
				s.Reallocated = at.Raw.Value
			case 197:
				s.Pending = at.Raw.Value
			case 198:
				s.Uncorrectable = at.Raw.Value
			case 177, 233, 231: // Wear_Leveling_Count (Samsung), Media_Wearout_Indicator, SSD_Life_Left
				if s.WearUsedPercent == nil && at.Value > 0 && at.Value <= 100 {
					w := 100 - at.Value
					s.WearUsedPercent = &w
				}
			}
		}
	}
	if d := j.ATASmartData; d != nil || j.SelfTestLog != nil {
		st := &model.SelfTest{}
		if d != nil {
			// value 241..249: test in progress (low nibble = remaining tenths)
			v := d.SelfTest.Status.Value
			st.Running = v >= 241 && v <= 249 || strings.Contains(d.SelfTest.Status.String, "progress")
			if st.Running {
				st.Remaining = d.SelfTest.Status.RemainingPercent
				if st.Remaining == 0 && v >= 241 {
					st.Remaining = (v - 240) * 10
				}
			}
		}
		if l := j.SelfTestLog; l != nil && len(l.Standard.Table) > 0 {
			e := l.Standard.Table[0]
			st.LastType, st.LastState, st.LastOK, st.LastHours = e.Type.String, e.Status.String, e.Status.Passed, e.LifetimeHours
		}
		s.SelfTest = st
	}
	if n := j.NVMe; n != nil {
		w := n.PercentageUsed
		s.WearUsedPercent = &w
		s.Uncorrectable = n.MediaErrors
		if s.Temp == nil && n.Temperature > 0 {
			t := n.Temperature
			s.Temp = &t
		}
	}
	return s
}

// SmartctlTimeout bounds one smartctl run.
const SmartctlTimeout = 20 * time.Second

// Smart runs smartctl for a disk (needs root). "-n standby" avoids waking
// sleeping hard disks just to show a status page.
func Smart(ctx context.Context, dev string) (model.SMART, error) {
	if !ValidDevice(dev) {
		return model.SMART{}, model.Errorf(model.KindInvalid, "invalid device %q", dev)
	}
	if _, err := exec.LookPath("smartctl"); err != nil {
		return model.SMART{}, model.Errorf(model.KindUnavailable, "smartctl not installed (apt install smartmontools)")
	}
	ctx, cancel := context.WithTimeout(ctx, SmartctlTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "smartctl", "-j", "-a", "-n", "standby", dev).Output()
	exit := 0
	if err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			return model.SMART{}, err
		}
		exit = ee.ExitCode()
	}
	return ParseSmartctl(out, exit), nil
}

// FilesystemOf returns the usage of the file system that holds path (the
// mount point with the longest matching prefix). Used for share sizes.
func FilesystemOf(mountsFile, path string) (*model.Filesystem, error) {
	data, err := os.ReadFile(mountsFile)
	if err != nil {
		return nil, err
	}
	path = filepath.Clean(path)
	var best Mount
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(line)
		if len(f) < 3 || !realFS[f[2]] {
			continue
		}
		m := Mount{Device: unescape(f[0]), Point: unescape(f[1]), FSType: f[2]}
		if m.Point != "/" && path != m.Point && !strings.HasPrefix(path, m.Point+"/") {
			continue
		}
		if len(m.Point) > len(best.Point) {
			best = m
		}
	}
	if best.Point == "" {
		return nil, fmt.Errorf("no file system found for %s", path)
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		if err := syscall.Statfs(best.Point, &st); err != nil {
			return nil, err
		}
	}
	bs := uint64(st.Bsize)
	fs := &model.Filesystem{Mount: best.Point, Device: best.Device, FSType: best.FSType, Size: st.Blocks * bs, Avail: st.Bavail * bs}
	if st.Blocks >= st.Bfree {
		fs.Used = (st.Blocks - st.Bfree) * bs
	}
	return fs, nil
}
