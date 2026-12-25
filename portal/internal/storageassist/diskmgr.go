package storageassist

// Disk manager: every block device with partitions, signatures, usage and
// mount points, and three small destructive actions (wipe signatures, new
// GPT, new partition) for disks that are neither system, volume nor mounted.

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"nasportal/internal/model"
)

// partTypes are the GPT type GUIDs a new partition may get.
var partTypes = map[string]string{
	"linux": "0FC63DAF-8483-4772-8E79-3D69D8477DE4",
	"luks":  LUKSPartType,
	"efi":   "C12A7328-F81F-11D2-BA4B-00A0C93EC93B",
	"swap":  "0657FD6D-A4AB-43C4-84E5-0933C84B4F4F",
}

var partNameRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,36}$`)

const (
	miB          = uint64(1) << 20
	maxPartMiB   = uint64(1) << 24 // 16 TiB, sanity limit for the parameter
	gptReserveMB = 2               // MiB the GPT and the alignment take
)

// DiskOpParams are the parameters of the "partition" action.
type DiskOpParams struct {
	SizeMiB uint64 // 0 = the rest of the disk
	Type    string // linux, luks, efi, swap
	Name    string
}

// systemMount reports whether a mount point belongs to the running system.
func systemMount(mp string) bool {
	for _, p := range []string{"/boot", "/efi", "/usr", "/var", "/etc", "/home", "/opt", "/bin", "/sbin", "/lib", "/root"} {
		if mp == p || strings.HasPrefix(mp, p+"/") {
			return true
		}
	}
	return mp == "/"
}

// findDisk finds a whole disk in the lsblk tree (a loop device only in the loop tests).
func (m *Manager) findDisk(blocks []Block, dev string) *Block {
	for i := range blocks {
		if blocks[i].Name == dev && (blocks[i].Type == "disk" || m.AllowLoop && blocks[i].Type == "loop") {
			return &blocks[i]
		}
	}
	return nil
}

func (m *Manager) isWholeDisk(b Block) bool {
	return b.Type == "disk" || m.AllowLoop && b.Type == "loop"
}

// readSoft reads lsblk and, when it works, the data volume. A volume that
// cannot be read is remembered (volErr): destructive actions then refuse.
func (m *Manager) readSoft(ctx context.Context) (*world, error) {
	w, err := m.readFS(ctx)
	if err != nil {
		w = &world{volErr: err}
	}
	if err := m.readDisks(ctx, w); err != nil {
		return nil, err
	}
	return w, nil
}

// diskLocks lists why a disk must not be changed (empty = may be changed).
func (m *Manager) diskLocks(b Block, w *world) []string {
	if !m.validDev(b.Name) {
		return []string{"not_a_disk"}
	}
	vol := w.volumePaths()
	var sys, inVol, mounted, swap, holder bool
	b.walk(func(c Block) {
		if vol[c.Name] {
			inVol = true
		}
		for _, mp := range c.Mountpoints {
			switch {
			case mp == "":
			case mp == "[SWAP]":
				swap = true
			case systemMount(string(mp)):
				sys = true
			default:
				mounted = true
			}
		}
		if c.Name != b.Name {
			switch c.Type {
			case "part", "disk", "loop":
			default:
				holder = true
			}
		}
	})
	var r []string
	add := func(on bool, code string) {
		if on {
			r = append(r, code)
		}
	}
	add(sys, "system")
	add(inVol, "in_volume")
	add(mounted, "mounted")
	add(swap, "swap")
	add(holder && !sys && !inVol && !mounted && !swap, "holder_active")
	add(b.RO.on(), "read_only")
	add(m.serialOf(b) == "", "no_serial")
	add(w.volErr != nil, "volume_unreadable")
	return r
}

func hasSignature(b Block) bool {
	return len(b.Children) > 0 || b.FSType != "" || b.PTType != ""
}

func (m *Manager) toNode(b Block) model.DiskNode {
	n := model.DiskNode{Path: b.Name, Type: b.Type, Size: b.Size.num(), Model: strings.TrimSpace(string(b.Model)),
		Serial: m.serialOf(b), Transport: string(b.Tran), FSType: string(b.FSType), Label: string(b.Label),
		UUID: string(b.UUID), PartLabel: string(b.PartLabel), PartTable: string(b.PTType), Used: b.FSUsed.num(),
		Mounts: []string{}, Signatures: []string{}}
	for _, mp := range b.Mountpoints {
		if mp != "" {
			n.Mounts = append(n.Mounts, string(mp))
		}
	}
	if b.FSType != "" {
		n.Signatures = append(n.Signatures, string(b.FSType))
	}
	if b.PTType != "" {
		n.Signatures = append(n.Signatures, string(b.PTType))
	}
	for _, c := range b.Children {
		n.Children = append(n.Children, m.toNode(c))
	}
	return n
}

func (m *Manager) managed(b Block, w *world) model.ManagedDisk {
	d := model.ManagedDisk{DiskNode: m.toNode(b), LockReasons: m.diskLocks(b, w), Actions: []string{}}
	d.Locked = len(d.LockReasons) > 0
	has := func(code string) bool {
		for _, r := range d.LockReasons {
			if r == code {
				return true
			}
		}
		return false
	}
	switch {
	case has("system"):
		d.Role = model.DiskRoleSystem
	case has("in_volume"):
		d.Role = model.DiskRoleVolume
	case has("mounted"), has("swap"):
		d.Role = model.DiskRoleMounted
	case has("holder_active"):
		d.Role = model.DiskRoleHolder
	case hasSignature(b):
		d.Role = model.DiskRoleSigned
	default:
		d.Role = model.DiskRoleFree
	}
	d.FreshReason = m.reasonsBase(b, w.volumePaths())
	d.NewVolume = len(d.FreshReason) == 0 && w.volErr == nil
	d.Fresh = !hasSignature(b) && !d.Locked
	if !d.Locked {
		if hasSignature(b) {
			d.Actions = append(d.Actions, "wipe")
		}
		d.Actions = append(d.Actions, "gpt")
		if b.PTType == "gpt" {
			d.Actions = append(d.Actions, "partition")
		}
	}
	return d
}

// Disks lists every whole disk with its partitions and verdict. Read only.
func (m *Manager) Disks(ctx context.Context) (model.DiskManager, error) {
	if err := m.enabled(); err != nil {
		return model.DiskManager{}, err
	}
	r := model.DiskManager{Enabled: true, Checked: m.now().Unix(), Disks: []model.ManagedDisk{}}
	w, err := m.readSoft(ctx)
	if err != nil {
		return r, err
	}
	if w.volErr != nil {
		r.Error = w.volErr.Error()
	}
	for _, b := range w.blocks {
		if m.isWholeDisk(b) {
			r.Disks = append(r.Disks, m.managed(b, w))
		}
	}
	sort.Slice(r.Disks, func(i, j int) bool { return r.Disks[i].Path < r.Disks[j].Path })
	return r, nil
}

// ---------------- disk actions ----------------

type plannedDisk struct {
	plan  model.StoragePlan
	disk  Block
	steps []opStep
}

func (m *Manager) diskSnapshot(ctx context.Context, dev string) (*Block, error) {
	w := &world{}
	if err := m.readDisks(ctx, w); err != nil {
		return nil, err
	}
	return m.findDisk(w.blocks, dev), nil
}

// DiskPlan is the dry run of one action ("wipe", "gpt", "partition") on one
// disk. Nothing is changed.
func (m *Manager) DiskPlan(ctx context.Context, op, device string, p DiskOpParams) (model.StoragePlan, error) {
	d, err := m.diskPlan(ctx, op, device, p, true)
	if err != nil {
		return model.StoragePlan{}, err
	}
	return d.plan, nil
}

func (m *Manager) diskPlan(ctx context.Context, op, device string, p DiskOpParams, withSigs bool) (*plannedDisk, error) {
	if err := m.enabled(); err != nil {
		return nil, err
	}
	if !m.validDev(device) {
		return nil, model.Errorf(model.KindInvalid, "invalid device %q", device)
	}
	switch op {
	case "wipe", "gpt":
	case "partition":
		if _, ok := partTypes[p.Type]; !ok {
			return nil, model.Errorf(model.KindInvalid, "invalid partition type %q", p.Type)
		}
		if !partNameRe.MatchString(p.Name) {
			return nil, model.Errorf(model.KindInvalid, "invalid partition name %q", p.Name)
		}
		if p.SizeMiB > maxPartMiB {
			return nil, model.Errorf(model.KindInvalid, "invalid partition size")
		}
	default:
		return nil, model.Errorf(model.KindInvalid, "invalid action %q", op)
	}
	w, err := m.readSoft(ctx)
	if err != nil {
		return nil, err
	}
	disk := m.findDisk(w.blocks, device)
	if disk == nil {
		return nil, model.Errorf(model.KindNotFound, "%s is not a disk of this system", device)
	}
	pd := &plannedDisk{disk: *disk}
	pl := &pd.plan
	pl.Op, pl.Device, pl.Serial = op, device, m.serialOf(*disk)
	pl.Model, pl.Size = strings.TrimSpace(string(disk.Model)), disk.Size.num()
	pl.Blockers, pl.Warnings = []model.PlanFinding{}, []model.PlanFinding{}
	pl.Confirm = device + " " + pl.Serial
	pl.Backup = model.BackupCheck{}
	for _, c := range m.diskLocks(*disk, w) {
		pl.Blockers = append(pl.Blockers, finding(c, ""))
	}
	warn := func(code, f string, a ...any) { pl.Warnings = append(pl.Warnings, finding(code, f, a...)) }
	if disk.RM.on() || disk.Hotplug.on() || string(disk.Tran) == "usb" {
		warn("removable", "")
	}
	if withSigs && len(pl.Blockers) == 0 {
		if out, err := m.run(ctx, "", "wipefs", "--no-act", "--json", device); err == nil {
			pl.Signatures = ParseWipefs(out)
		}
	}
	var parts []Block
	for _, c := range disk.Children {
		if c.Type == "part" {
			parts = append(parts, c)
		}
	}
	dev := device
	switch op {
	case "wipe":
		if !hasSignature(*disk) {
			pl.Blockers = append(pl.Blockers, finding("nothing_to_wipe", ""))
		}
		for _, c := range parts {
			pd.steps = append(pd.steps, opStep{ID: "wipe", Title: "wipe " + c.Name, Argv: []string{"wipefs", "--all", c.Name}, Destructive: true, Retries: 5})
		}
		pd.steps = append(pd.steps,
			opStep{ID: "wipe", Title: "wipe " + dev, Argv: []string{"wipefs", "--all", dev}, Destructive: true, Retries: 5},
			opStep{ID: "wipe", Title: "wait for udev", Argv: []string{"udevadm", "settle"}},
			opStep{Title: "check", Check: m.checkDisk(dev, func(b Block) error {
				if hasSignature(b) {
					return fmt.Errorf("%s still has signatures or partitions after wipefs", dev)
				}
				return nil
			})})
		warn("data_unrecoverable", "")
	case "gpt":
		if len(parts) > 0 || disk.FSType != "" {
			warn("partitions_lost", "%d", len(parts))
		}
		pd.steps = append(pd.steps,
			opStep{ID: "gpt", Title: "new GPT on " + dev, Argv: []string{"sfdisk", "--quiet", "--wipe", "always", "--wipe-partitions", "always", dev},
				Stdin: "label: gpt\n", Destructive: true},
			opStep{ID: "gpt", Title: "wait for udev", Argv: []string{"udevadm", "settle"}},
			opStep{Title: "check", Check: m.checkDisk(dev, func(b Block) error {
				if b.PTType != "gpt" || len(b.Children) != 0 {
					return fmt.Errorf("%s has no empty GPT after sfdisk", dev)
				}
				return nil
			})})
	case "partition":
		if disk.PTType != "gpt" {
			pl.Blockers = append(pl.Blockers, finding("no_partition_table", ""))
		}
		if len(parts) >= 128 {
			pl.Blockers = append(pl.Blockers, finding("too_many_partitions", ""))
		}
		var usedBytes uint64
		for _, c := range parts {
			usedBytes += c.Size.num()
		}
		reserve := gptReserveMB * miB
		var free uint64
		if disk.Size.num() > usedBytes+reserve {
			free = disk.Size.num() - usedBytes - reserve
		}
		want := p.SizeMiB * miB
		switch {
		case p.SizeMiB == 0 && free < miB:
			pl.Blockers = append(pl.Blockers, finding("no_free_space", ""))
		case p.SizeMiB > 0 && want > free:
			pl.Blockers = append(pl.Blockers, finding("not_enough_space", "wanted %d bytes, about %d bytes are free", want, free))
		}
		script := ""
		if p.SizeMiB > 0 {
			script = fmt.Sprintf("size=%dMiB, ", p.SizeMiB)
		}
		script += fmt.Sprintf("type=%s, name=%s\n", partTypes[p.Type], p.Name)
		before := len(parts)
		pd.steps = append(pd.steps,
			opStep{ID: "new_partition", Title: "new partition on " + dev, Argv: []string{"sfdisk", "--quiet", "--append", "--wipe", "never", "--wipe-partitions", "always", dev},
				Stdin: script, Destructive: true},
			opStep{ID: "new_partition", Title: "wait for udev", Argv: []string{"udevadm", "settle"}},
			opStep{Title: "check", Check: m.checkDisk(dev, func(b Block) error {
				n := 0
				for _, c := range b.Children {
					if c.Type == "part" {
						n++
					}
				}
				if n != before+1 {
					return fmt.Errorf("%s has %d partitions after sfdisk, expected %d", dev, n, before+1)
				}
				return nil
			})})
	}
	pl.Steps = groupSteps(pd.steps, nil)
	pl.Allowed = len(pl.Blockers) == 0
	return pd, nil
}

// checkDisk re-reads the disk and applies f to it.
func (m *Manager) checkDisk(dev string, f func(Block) error) func(context.Context) error {
	return func(ctx context.Context) error {
		b, err := m.diskSnapshot(ctx, dev)
		if err != nil {
			return err
		}
		if b == nil {
			return fmt.Errorf("%s disappeared", dev)
		}
		return f(*b)
	}
}

// DiskOp runs one action. It reads the system again, refuses locked disks and
// checks the typed "<device> <serial>" against the serial number lsblk reports.
func (m *Manager) DiskOp(ctx context.Context, op, device, confirm string, p DiskOpParams) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, err := m.diskPlan(ctx, op, device, p, false)
	if err != nil {
		return err
	}
	if err := m.blocked(&planned{plan: d.plan}); err != nil {
		return err
	}
	if err := m.confirm(&planned{plan: d.plan}, confirm); err != nil {
		return err
	}
	return m.runSteps(ctx, d.steps, func(string) {})
}

// diskSerialOf finds the whole disk that carries the device node name
// (a partition, a mapper device) and returns it with its serial number.
func (m *Manager) diskOfNode(blocks []Block, node string) *Block {
	for i := range blocks {
		if !m.isWholeDisk(blocks[i]) {
			continue
		}
		found := false
		blocks[i].walk(func(c Block) {
			if c.Name == node {
				found = true
			}
		})
		if found {
			return &blocks[i]
		}
	}
	return nil
}
