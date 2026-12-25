package storageassist

// New volume on fresh disks: single, btrfs RAID1 or RAID10, optionally with a
// LUKS2 container per disk (key file procedure).
// The plan lists every command; fstab and crypttab lines are only proposals.

import (
	"context"
	"fmt"
	"path"
	"regexp"
	"strings"

	"nasportal/internal/jobs"
	"nasportal/internal/model"
)

var (
	volLabelRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,15}$`)
	volSegRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)
	uuidRe     = regexp.MustCompile(`^[0-9A-Fa-f]{8}(-[0-9A-Fa-f]{4}){3}-[0-9A-Fa-f]{12}$`)
)

const maxVolumeDevices = 8

// VolumeParams describes a new volume.
type VolumeParams struct {
	Profile string // single, raid1, raid10
	Devices []string
	Encrypt bool
	Label   string
	Mount   string
}

// VolumeJobTitle is the title of the new-volume job.
const VolumeJobTitle = "Create btrfs volume"

func (m *Manager) mountRoots() []string {
	if len(m.MountRoots) > 0 {
		return m.MountRoots
	}
	return []string{"/srv", "/mnt"}
}

// mountPointOK: one level below an allowed root, a plain name.
func (m *Manager) mountPointOK(mp string) bool {
	if strings.Contains(mp, "..") || mp != path.Clean(mp) {
		return false
	}
	for _, r := range m.mountRoots() {
		if dir, name := path.Split(mp); path.Clean(dir) == path.Clean(r) && volSegRe.MatchString(name) {
			return true
		}
	}
	return false
}

func (m *Manager) mountsData() string {
	mf := m.MountsFile
	if mf == "" {
		mf = "/proc/self/mounts"
	}
	data, _ := m.readFile(mf)
	return string(data)
}

func mountedAt(mounts, mp string) bool {
	for _, l := range strings.Split(mounts, "\n") {
		if f := strings.Fields(l); len(f) >= 2 && f[1] == mp {
			return true
		}
	}
	return false
}

func volumeProfiles(profile string) (data, meta string) {
	switch profile {
	case "raid1":
		return "raid1", "raid1"
	case "raid10":
		return "raid10", "raid10"
	}
	return "single", "dup"
}

type plannedVolume struct {
	plan    model.StoragePlan
	disks   []Block
	steps   []opStep
	parts   []string // first partition of each disk
	mappers []string // "" without LUKS
	members []string // what mkfs.btrfs gets
	mp      string
}

func (m *Manager) mapperOf(label string, i int) string { return fmt.Sprintf("%s_%d", label, i+1) }

// volumePlan checks the request and builds the step list.
func (m *Manager) volumePlan(ctx context.Context, p VolumeParams) (*plannedVolume, error) {
	if err := m.enabled(); err != nil {
		return nil, err
	}
	switch p.Profile {
	case "single", "raid1", "raid10":
	default:
		return nil, model.Errorf(model.KindInvalid, "invalid profile %q (single, raid1 or raid10)", p.Profile)
	}
	if !volLabelRe.MatchString(p.Label) || p.Label == "daten" || p.Label == "system" || p.Label == m.S.Mapper {
		return nil, model.Errorf(model.KindInvalid, "invalid label %q (a-z, 0-9, _; not daten, system or %s)", p.Label, m.S.Mapper)
	}
	if !m.mountPointOK(p.Mount) {
		return nil, model.Errorf(model.KindInvalid, "invalid mount point %q: one directory below %s", p.Mount, strings.Join(m.mountRoots(), " or "))
	}
	if len(p.Devices) == 0 || len(p.Devices) > maxVolumeDevices {
		return nil, model.Errorf(model.KindInvalid, "between 1 and %d devices are needed", maxVolumeDevices)
	}
	seen := map[string]bool{}
	for _, d := range p.Devices {
		if !m.validDev(d) || seen[d] {
			return nil, model.Errorf(model.KindInvalid, "invalid or repeated device %q", d)
		}
		seen[d] = true
	}
	w, err := m.readSoft(ctx)
	if err != nil {
		return nil, err
	}
	pv := &plannedVolume{mp: p.Mount}
	pl := &pv.plan
	pl.Op, pl.Profile, pl.Mount = "volume", p.Profile, p.Mount
	pl.Blockers, pl.Warnings = []model.PlanFinding{}, []model.PlanFinding{}
	blk := func(code, f string, a ...any) { pl.Blockers = append(pl.Blockers, finding(code, f, a...)) }
	warn := func(code, f string, a ...any) { pl.Warnings = append(pl.Warnings, finding(code, f, a...)) }
	n := len(p.Devices)
	switch {
	case p.Profile == "single" && n != 1:
		blk("too_many_devices", "single takes exactly one device, got %d", n)
	case p.Profile == "raid1" && n < 2:
		blk("too_few_devices", "RAID1 needs at least 2 devices")
	case p.Profile == "raid10" && n < 4:
		blk("too_few_devices", "RAID10 needs at least 4 devices")
	}
	if w.volErr != nil {
		blk("volume_unreadable", "%v", w.volErr)
	}
	if p.Encrypt {
		if k := m.keyFileProblem(); k != nil {
			pl.Blockers = append(pl.Blockers, *k)
		}
	}
	// mount point
	if mountedAt(m.mountsData(), p.Mount) {
		blk("mount_in_use", "%s", p.Mount)
	} else if fi, err := m.stat(p.Mount); err == nil {
		if !fi.IsDir() {
			blk("mount_not_a_directory", "%s", p.Mount)
		} else if ents, err := m.readDir(p.Mount); err != nil || len(ents) > 0 {
			blk("mount_not_empty", "%s", p.Mount)
		}
	}
	// mapper names must be free
	taken := map[string]bool{}
	for _, b := range w.blocks {
		b.walk(func(c Block) {
			if c.Type == "crypt" {
				taken[c.Name] = true
			}
		})
	}
	var sizes []uint64
	for i, dev := range p.Devices {
		b := m.findDisk(w.blocks, dev)
		if b == nil {
			return nil, model.Errorf(model.KindNotFound, "%s is not a disk of this system", dev)
		}
		pv.disks = append(pv.disks, *b)
		for _, c := range m.reasonsBase(*b, w.volumePaths()) {
			blk(c, "%s", dev)
		}
		for _, c := range m.diskLocks(*b, w) {
			if c != "volume_unreadable" {
				blk(c, "%s", dev)
			}
		}
		mp := m.mapperOf(p.Label, i)
		if p.Encrypt && taken["/dev/mapper/"+mp] {
			blk("mapper_in_use", "%s", mp)
		}
		part := PartitionPath(dev)
		pv.parts = append(pv.parts, part)
		if p.Encrypt {
			pv.mappers = append(pv.mappers, mp)
			pv.members = append(pv.members, "/dev/mapper/"+mp)
		} else {
			pv.mappers = append(pv.mappers, "")
			pv.members = append(pv.members, part)
		}
		sizes = append(sizes, b.Size.num())
		pl.Devices = append(pl.Devices, model.PlanDisk{Device: dev, Serial: m.serialOf(*b), Model: strings.TrimSpace(string(b.Model)), Size: b.Size.num()})
	}
	dedupBlockers(pl)
	var confirms []string
	for _, d := range pl.Devices {
		confirms = append(confirms, d.Device+" "+d.Serial)
	}
	pl.Confirm = strings.Join(confirms, ", ")
	for i := 1; i < len(sizes); i++ {
		if sizes[i] != sizes[0] {
			warn("unequal_sizes", "")
			break
		}
	}
	if !p.Encrypt {
		warn("unencrypted", "")
	}
	if p.Profile == "single" {
		warn("no_redundancy", "")
	}
	warn("not_persistent", "")
	warn("raid_is_no_backup", "")
	pv.steps = m.volumeSteps(p, pv)
	pl.Steps = groupSteps(pv.steps, nil)
	// manual steps and proposals
	if p.Encrypt {
		var cmds []string
		for i := range p.Devices {
			line := m.volCrypttab(pv.mappers[i], "", true)
			pl.Proposals = append(pl.Proposals, model.PlanProposal{Kind: "crypttab", Line: line, Placeholder: true})
			cmds = append(cmds, fmt.Sprintf("echo '%s' >> %s", line, m.S.Crypttab))
		}
		pl.Steps = append(pl.Steps, model.PlanStep{ID: "crypttab", Manual: true, Commands: cmds})
	}
	fl := volFstab("", p.Mount, true)
	pl.Proposals = append(pl.Proposals, model.PlanProposal{Kind: "fstab", Line: fl, Placeholder: true})
	pl.Steps = append(pl.Steps, model.PlanStep{ID: "fstab", Manual: true, Commands: []string{fmt.Sprintf("echo '%s' >> /etc/fstab", fl)}})
	pl.Allowed = len(pl.Blockers) == 0
	return pv, nil
}

// dedupBlockers removes repeated findings (the same code and detail twice).
func dedupBlockers(pl *model.StoragePlan) {
	seen := map[string]bool{}
	var r []model.PlanFinding
	for _, f := range pl.Blockers {
		k := f.Code + "|" + f.Detail
		if !seen[k] {
			seen[k] = true
			r = append(r, f)
		}
	}
	pl.Blockers = r
}

func (m *Manager) volCrypttab(mapper, uuid string, placeholder bool) string {
	if placeholder || uuid == "" {
		uuid = "<uuid>"
	}
	return fmt.Sprintf("%s UUID=%s %s luks,discard", mapper, uuid, m.S.KeyFile)
}

func volFstab(uuid, mp string, placeholder bool) string {
	if placeholder || uuid == "" {
		uuid = "<uuid>"
	}
	return fmt.Sprintf("UUID=%s %s btrfs noatime,nofail 0 0", uuid, mp)
}

func (m *Manager) volumeSteps(p VolumeParams, pv *plannedVolume) []opStep {
	var st []opStep
	ptype := partTypes["linux"]
	if p.Encrypt {
		ptype = LUKSPartType
	}
	for i, dev := range p.Devices {
		part := pv.parts[i]
		name := m.mapperOf(p.Label, i)
		st = append(st,
			opStep{ID: "partition", Title: "partition " + dev, Destructive: true,
				Argv:  []string{"sfdisk", "--quiet", "--wipe", "never", "--wipe-partitions", "never", dev},
				Stdin: fmt.Sprintf("label: gpt\ntype=%s, name=%s\n", ptype, name)},
			opStep{ID: "partition", Title: "wait for udev", Argv: []string{"udevadm", "settle"}},
			opStep{Title: "check partition of " + dev, Check: m.checkDisk(dev, func(b Block) error {
				if len(b.Children) != 1 || b.Children[0].Name != part {
					return fmt.Errorf("partition %s did not appear after partitioning; nothing was formatted", part)
				}
				return nil
			})})
	}
	if p.Encrypt {
		for i := range p.Devices {
			st = append(st, opStep{ID: "luks_format", Title: "luksFormat " + pv.parts[i], Destructive: true,
				Argv: []string{"cryptsetup", "luksFormat", "--batch-mode", "--type", "luks2", "--label", pv.mappers[i], "--key-file", m.S.KeyFile, pv.parts[i]}})
		}
		for i := range p.Devices {
			st = append(st, opStep{ID: "luks_open", Title: "open " + pv.mappers[i],
				Argv: []string{"cryptsetup", "open", "--allow-discards", "--type", "luks2", "--key-file", m.S.KeyFile, pv.parts[i], pv.mappers[i]}})
		}
	}
	dp, mp := volumeProfiles(p.Profile)
	argv := append([]string{"mkfs.btrfs", "-L", p.Label, "-d", dp, "-m", mp}, pv.members...)
	st = append(st, opStep{ID: "mkfs", Title: "mkfs.btrfs", Destructive: true, Argv: argv})
	if len(pv.members) > 1 {
		st = append(st, opStep{ID: "mkfs", Title: "btrfs device scan", Argv: append([]string{"btrfs", "device", "scan"}, pv.members...)})
	}
	st = append(st,
		opStep{ID: "mkdir", Title: "mkdir " + p.Mount, Argv: []string{"mkdir", "-p", p.Mount}},
		opStep{ID: "mount", Title: "mount " + p.Mount, Argv: []string{"mount", "-t", "btrfs", "-o", "noatime", pv.members[0], p.Mount}})
	return st
}

// VolumePlan is the dry run for a new volume. Nothing is changed.
func (m *Manager) VolumePlan(ctx context.Context, p VolumeParams) (model.StoragePlan, error) {
	pv, err := m.volumePlan(ctx, p)
	if err != nil {
		return model.StoragePlan{}, err
	}
	return pv.plan, nil
}

// VolumeRunner checks everything again and returns the job runner that
// creates the volume. Cancelling it stops between programs; opened containers
// of an unfinished volume are closed again.
func (m *Manager) VolumeRunner(ctx context.Context, p VolumeParams, confirm string) (jobs.Runner, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	pv, err := m.volumePlan(ctx, p)
	if err != nil {
		return nil, err
	}
	if err := m.blocked(&planned{plan: pv.plan}); err != nil {
		return nil, err
	}
	if !ConfirmListOK(confirm, pv.plan.Devices) {
		return nil, model.Errorf(model.KindInvalid, "confirmation missing or wrong: type every disk name and serial number (%s)", pv.plan.Confirm)
	}
	steps := append([]opStep(nil), pv.steps...)
	mkfsDone := false
	for i := range steps {
		if steps[i].ID == "mkfs" && len(steps[i].Argv) > 0 && steps[i].Argv[0] == "mkfs.btrfs" {
			steps[i].Check = func(context.Context) error { mkfsDone = true; return nil }
		}
	}
	finish := func(ctx context.Context, emit func(string)) error {
		out, err := m.run(ctx, "", "btrfs", "filesystem", "show", "--raw", p.Mount)
		if err != nil {
			return fmt.Errorf("the volume was made, but %s cannot be read: %w", p.Mount, err)
		}
		sh, err := ParseFSShow(out)
		if err != nil {
			return err
		}
		if len(sh.Devices) != len(pv.members) {
			return fmt.Errorf("the volume has %d devices, expected %d", len(sh.Devices), len(pv.members))
		}
		dfOut, derr := m.run(ctx, "", "btrfs", "filesystem", "df", "-b", p.Mount)
		if derr != nil {
			return fmt.Errorf("the volume was made, but the profiles could not be checked: %w", derr)
		}
		pr := ParseFSDf(dfOut)
		dp, mp := volumeProfiles(p.Profile)
		if len(pr.Data) != 1 || !strings.EqualFold(pr.Data[0], dp) || len(pr.Metadata) != 1 || !strings.EqualFold(pr.Metadata[0], mp) {
			return fmt.Errorf("the volume was made, but the profiles differ: data %v, metadata %v", pr.Data, pr.Metadata)
		}
		emit(fmt.Sprintf("volume %s: %d device(s), data %s, metadata %s, mounted at %s", p.Label, len(sh.Devices), dp, mp, p.Mount))
		emit("The mount is not permanent. Review and append these lines yourself (the portal never writes them):")
		if p.Encrypt {
			for i := range pv.parts {
				u, _ := m.run(ctx, "", "cryptsetup", "luksUUID", pv.parts[i])
				u = strings.TrimSpace(u)
				emit("proposal crypttab: " + m.volCrypttab(pv.mappers[i], u, !uuidRe.MatchString(u)))
			}
		}
		emit("proposal fstab: " + volFstab(sh.UUID, p.Mount, !uuidRe.MatchString(sh.UUID)))
		return nil
	}
	cleanup := func(ctx context.Context, emit func(string)) {
		if mkfsDone || !p.Encrypt {
			emit("The disks keep what was written so far; see the plan and the manual to undo it (disk manager: wipe).")
			return
		}
		for _, mp := range pv.mappers {
			if _, err := m.run(ctx, "", "cryptsetup", "close", mp); err == nil {
				emit("closed " + mp)
			}
		}
		emit("The containers were closed; the disks keep their partitions (disk manager: wipe).")
	}
	return m.jobRunner(steps, finish, cleanup), nil
}
