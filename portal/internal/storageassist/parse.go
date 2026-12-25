// Package storageassist guides an administrator through putting a second disk
// into bay 2 and converting the btrfs data volume to RAID1. It only looks
// (lsblk, btrfs, smartctl, cryptsetup luksDump) until an administrator
// confirms a destructive step with the disk name and serial number. Every
// program is started through a sysexec.Cmd with an argument list (never a
// shell), so tests use a fake runner and never touch a real disk.
package storageassist

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"nasportal/internal/model"
)

// ---------------- lsblk ----------------

// flex reads a JSON scalar of lsblk as text: older and newer util-linux
// versions print the same field as string, number or boolean (or null).
type flex string

func (f *flex) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "null" {
		*f = ""
		return nil
	}
	if strings.HasPrefix(s, `"`) {
		var v string
		if err := json.Unmarshal(b, &v); err != nil {
			return err
		}
		*f = flex(v)
		return nil
	}
	*f = flex(s)
	return nil
}

func (f flex) on() bool { return f == "1" || f == "true" }

func (f flex) num() uint64 {
	n, _ := strconv.ParseUint(strings.TrimSpace(string(f)), 10, 64)
	return n
}

// Block is one node of the `lsblk -J` tree.
type Block struct {
	Name        string  `json:"name"`
	Type        string  `json:"type"`
	Size        flex    `json:"size"`
	Model       flex    `json:"model"`
	Serial      flex    `json:"serial"`
	Tran        flex    `json:"tran"`
	RM          flex    `json:"rm"`
	RO          flex    `json:"ro"`
	Hotplug     flex    `json:"hotplug"`
	FSType      flex    `json:"fstype"`
	PTType      flex    `json:"pttype"`
	PartLabel   flex    `json:"partlabel"`
	UUID        flex    `json:"uuid"`
	Label       flex    `json:"label"`
	FSUsed      flex    `json:"fsused"`
	Mountpoints []flex  `json:"mountpoints"`
	Children    []Block `json:"children"`
}

// LsblkColumns is the column list the assistant asks for.
const LsblkColumns = "NAME,TYPE,SIZE,MODEL,SERIAL,TRAN,RM,RO,HOTPLUG,FSTYPE,PTTYPE,PARTLABEL,UUID,LABEL,FSUSED,MOUNTPOINTS"

// ParseLsblk reads `lsblk -J -b -p -o <LsblkColumns>`.
func ParseLsblk(out string) ([]Block, error) {
	var v struct {
		Blockdevices []Block `json:"blockdevices"`
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		return nil, model.Errorf(model.KindInternal, "unexpected lsblk output: %v", err)
	}
	return v.Blockdevices, nil
}

func (b Block) mounted() bool {
	for _, m := range b.Mountpoints {
		if m != "" {
			return true
		}
	}
	return false
}

// walk visits b and all its descendants.
func (b Block) walk(f func(Block)) {
	f(b)
	for _, c := range b.Children {
		c.walk(f)
	}
}

// ---------------- btrfs ----------------

// FSShow is `btrfs filesystem show --raw <mount>`.
type FSShow struct {
	Label        string
	UUID         string
	TotalDevices int
	Used         uint64
	Devices      []model.RaidDevice
	MissingFlag  bool // "*** Some devices missing"
}

var (
	showHeadRe = regexp.MustCompile(`^Label:\s+(?:'(.*)'|(\S+))\s+uuid:\s+(\S+)`)
	showTotRe  = regexp.MustCompile(`^Total devices\s+(\d+)\s+FS bytes used\s+(\d+)`)
	showDevRe  = regexp.MustCompile(`^devid\s+(\d+)\s+size\s+(\d+)\s+used\s+(\d+)\s+path\s+(.+?)(\s+MISSING)?$`)
)

// ParseFSShow reads the output of `btrfs filesystem show --raw`. Only the first
// file system in the output is read (the command is given one mount point).
func ParseFSShow(out string) (FSShow, error) {
	var r FSShow
	seen := false
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimSpace(l)
		switch {
		case strings.HasPrefix(l, "Label:"):
			if seen {
				return r, finishShow(&r)
			}
			if m := showHeadRe.FindStringSubmatch(l); m != nil {
				seen = true
				r.Label, r.UUID = m[1], m[3]
				if r.Label == "" && m[2] != "none" {
					r.Label = m[2]
				}
			}
		case strings.HasPrefix(l, "Total devices"):
			if m := showTotRe.FindStringSubmatch(l); m != nil {
				r.TotalDevices, _ = strconv.Atoi(m[1])
				r.Used, _ = strconv.ParseUint(m[2], 10, 64)
			}
		case strings.HasPrefix(l, "devid"):
			if m := showDevRe.FindStringSubmatch(l); m != nil {
				d := model.RaidDevice{Path: m[4], Missing: m[5] != ""}
				d.ID, _ = strconv.Atoi(m[1])
				d.Size, _ = strconv.ParseUint(m[2], 10, 64)
				d.Used, _ = strconv.ParseUint(m[3], 10, 64)
				if strings.Contains(d.Path, "missing") {
					d.Missing = true
				}
				r.Devices = append(r.Devices, d)
			}
		case strings.Contains(l, "Some devices missing"):
			r.MissingFlag = true
		}
	}
	return r, finishShow(&r)
}

func finishShow(r *FSShow) error {
	if r.UUID == "" || len(r.Devices) == 0 {
		return model.Errorf(model.KindInternal, "unexpected btrfs filesystem show output")
	}
	if r.TotalDevices == 0 {
		r.TotalDevices = len(r.Devices)
	}
	// devices that btrfs counts but does not list are gone
	if r.MissingFlag {
		for i := len(r.Devices); i < r.TotalDevices; i++ {
			r.Devices = append(r.Devices, model.RaidDevice{Path: "<missing>", Missing: true})
		}
	}
	return nil
}

var dfRe = regexp.MustCompile(`^(Data\+Metadata|Data|Metadata|System), ([A-Za-z0-9]+): total=`)

// ParseFSDf reads `btrfs filesystem df -b` and returns the profiles in use.
// A type has two entries while a conversion is half done.
func ParseFSDf(out string) model.RaidProfiles {
	p := model.RaidProfiles{Data: []string{}, Metadata: []string{}, System: []string{}}
	add := func(l *[]string, v string) {
		for _, x := range *l {
			if x == v {
				return
			}
		}
		*l = append(*l, v)
	}
	for _, l := range strings.Split(out, "\n") {
		m := dfRe.FindStringSubmatch(strings.TrimSpace(l))
		if m == nil {
			continue
		}
		switch m[1] {
		case "Data":
			add(&p.Data, m[2])
		case "Metadata":
			add(&p.Metadata, m[2])
		case "System":
			add(&p.System, m[2])
		case "Data+Metadata":
			add(&p.Data, m[2])
			add(&p.Metadata, m[2])
		}
	}
	return p
}

// IsMirrored reports whether a profile keeps at least two copies on different devices.
func IsMirrored(profile string) bool {
	switch strings.ToUpper(profile) {
	case "RAID1", "RAID1C3", "RAID1C4", "RAID10":
		return true
	}
	return false
}

// AllMirrored: every listed profile is mirrored (an empty list is not).
func AllMirrored(profiles []string) bool {
	if len(profiles) == 0 {
		return false
	}
	for _, p := range profiles {
		if !IsMirrored(p) {
			return false
		}
	}
	return true
}

// AnyMirrored: at least one listed profile is mirrored (half-done conversion).
func AnyMirrored(profiles []string) bool {
	for _, p := range profiles {
		if IsMirrored(p) {
			return true
		}
	}
	return false
}

var statsRe = regexp.MustCompile(`^\[(.+)\]\.(\w+)\s+(\d+)\s*$`)

// ParseDeviceStats reads `btrfs device stats` into counters per device path.
func ParseDeviceStats(out string) map[string]model.DeviceErrors {
	res := map[string]model.DeviceErrors{}
	for _, l := range strings.Split(out, "\n") {
		m := statsRe.FindStringSubmatch(strings.TrimSpace(l))
		if m == nil {
			continue
		}
		n, _ := strconv.ParseUint(m[3], 10, 64)
		e := res[m[1]]
		switch m[2] {
		case "write_io_errs":
			e.WriteIO = n
		case "read_io_errs":
			e.ReadIO = n
		case "flush_io_errs":
			e.Flush = n
		case "corruption_errs":
			e.Corruption = n
		case "generation_errs":
			e.Generation = n
		}
		res[m[1]] = e
	}
	return res
}

var balProgRe = regexp.MustCompile(`(\d+) out of about (\d+) chunks balanced.*?(\d+)% left`)

// ParseBalance reads `btrfs balance status`.
func ParseBalance(out string) model.BalanceState {
	var b model.BalanceState
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimSpace(l)
		switch {
		case strings.HasPrefix(l, "No balance found"):
			return model.BalanceState{}
		case strings.Contains(l, "is running"):
			b.Running = true
		case strings.Contains(l, "is paused"):
			b.Paused = true
		}
		if m := balProgRe.FindStringSubmatch(l); m != nil {
			b.Done, _ = strconv.ParseUint(m[1], 10, 64)
			b.Total, _ = strconv.ParseUint(m[2], 10, 64)
			left, _ := strconv.ParseFloat(m[3], 64)
			b.Percent = 100 - left
			if b.Percent < 0 {
				b.Percent = 0
			}
		}
	}
	return b
}

var slotRe = regexp.MustCompile(`^\s+\d+:\s+luks2\s*$`)

// CountKeyslots counts the used key slots in `cryptsetup luksDump` (LUKS2).
func CountKeyslots(out string) int {
	n, inKeyslots := 0, false
	for _, l := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(l, "Keyslots:"):
			inKeyslots = true
		case l != "" && l[0] != ' ' && l[0] != '\t':
			inKeyslots = false
		case inKeyslots && slotRe.MatchString(l):
			n++
		}
	}
	return n
}

// CrypttabHas reports whether crypttab names the mapper with this LUKS UUID
// (UUID=<uuid> or /dev/disk/by-uuid/<uuid>) as its source. Comments are ignored.
func CrypttabHas(data, mapper, uuid string) bool {
	if uuid == "" {
		return false
	}
	for _, l := range strings.Split(data, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		f := strings.Fields(l)
		if len(f) < 2 || f[0] != mapper {
			continue
		}
		if strings.EqualFold(f[1], "UUID="+uuid) || strings.EqualFold(f[1], "/dev/disk/by-uuid/"+uuid) {
			return true
		}
	}
	return false
}

// ---------------- btrfs replace, wipefs ----------------

var replPctRe = regexp.MustCompile(`(\d+(?:\.\d+)?)% done`)

// ReplaceState is `btrfs replace status -1`.
type ReplaceState struct {
	Running  bool
	Finished bool
	Percent  float64
}

// ParseReplaceStatus reads `btrfs replace status -1 <mount>`: "12.3% done, 0
// write errs, 0 uncorr. read errs" while it runs, "Started on …, finished on
// …" afterwards, "Never started" before.
func ParseReplaceStatus(out string) ReplaceState {
	var r ReplaceState
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimSpace(l)
		if m := replPctRe.FindStringSubmatch(l); m != nil {
			r.Running = true
			r.Percent, _ = strconv.ParseFloat(m[1], 64)
		}
		if strings.Contains(l, "finished on") {
			r.Running, r.Finished, r.Percent = false, true, 100
		}
	}
	return r
}

// ParseWipefs reads `wipefs --no-act --json <device>`.
func ParseWipefs(out string) []model.Signature {
	var v struct {
		Signatures []struct {
			Device flex `json:"device"`
			Offset flex `json:"offset"`
			Type   flex `json:"type"`
			UUID   flex `json:"uuid"`
			Label  flex `json:"label"`
		} `json:"signatures"`
	}
	if json.Unmarshal([]byte(out), &v) != nil {
		return nil
	}
	var r []model.Signature
	for _, s := range v.Signatures {
		r = append(r, model.Signature{Device: string(s.Device), Offset: string(s.Offset), Type: string(s.Type),
			UUID: string(s.UUID), Label: string(s.Label)})
	}
	return r
}
