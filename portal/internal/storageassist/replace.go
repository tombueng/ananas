package storageassist

// Guided replacement of a degraded btrfs RAID1 disk and reduction to one disk.
// Preparing the new container is a separate step (crypttab is edited by hand).

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"nasportal/internal/jobs"
	"nasportal/internal/model"
)

const (
	// ReplaceJobTitle and ShrinkJobTitle are the titles of the jobs.
	ReplaceJobTitle = "Replace btrfs device"
	ShrinkJobTitle  = "Reduce btrfs volume to fewer devices"
)

var volDevRe = regexp.MustCompile(`^/dev/[A-Za-z0-9][A-Za-z0-9._/-]{0,79}$`)

func crypttabNames(data, mapper string) bool {
	for _, l := range strings.Split(data, "\n") {
		f := strings.Fields(strings.TrimSpace(l))
		if len(f) >= 2 && !strings.HasPrefix(f[0], "#") && f[0] == mapper {
			return true
		}
	}
	return false
}

// ---------------- replace ----------------

type plannedReplace struct {
	plan   model.StoragePlan
	w      *world
	disk   Block
	prep   *model.PreparedDisk
	devid  int
	srcSz  uint64
	dstSz  uint64
	steps  []opStep // what the job runs (needs a prepared disk)
	mapper string
}

func (m *Manager) replacePlan(ctx context.Context, device string, devid int) (*plannedReplace, error) {
	if err := m.enabled(); err != nil {
		return nil, err
	}
	if !m.validDev(device) {
		return nil, model.Errorf(model.KindInvalid, "invalid device %q", device)
	}
	if devid < 0 || devid > 1<<20 {
		return nil, model.Errorf(model.KindInvalid, "invalid devid")
	}
	w, err := m.read(ctx)
	if err != nil {
		return nil, err
	}
	disk := m.findDisk(w.blocks, device)
	if disk == nil {
		return nil, model.Errorf(model.KindNotFound, "%s is not a disk of this system", device)
	}
	p := &plannedReplace{w: w, disk: *disk, mapper: m.mapperPath()}
	p.prep = m.preparedOf(ctx, *disk, w)
	pl := &p.plan
	pl.Op, pl.Device, pl.Serial = "replace", device, m.serialOf(*disk)
	pl.Model, pl.Size = strings.TrimSpace(string(disk.Model)), disk.Size.num()
	pl.Blockers, pl.Warnings = []model.PlanFinding{}, []model.PlanFinding{}
	pl.Confirm = device + " " + pl.Serial
	pl.Mount = w.mp
	bk := m.backupCheck()
	pl.Backup, pl.NeedBackupConfirm = *bk, !bk.Fresh
	blk := func(code, f string, a ...any) { pl.Blockers = append(pl.Blockers, finding(code, f, a...)) }
	warn := func(code, f string, a ...any) { pl.Warnings = append(pl.Warnings, finding(code, f, a...)) }

	if w.missing == 0 {
		blk("not_degraded", "")
	}
	if !(AllMirrored(w.profiles.Data) && AllMirrored(w.profiles.Metadata)) {
		blk("not_mirrored", "")
	}
	if w.bal.Running || w.bal.Paused {
		blk("balance_running", "")
	}
	var missing []model.RaidDevice
	for _, d := range w.devices {
		if d.Missing && d.ID > 0 {
			missing = append(missing, d)
		}
	}
	switch {
	case devid > 0:
		for _, d := range missing {
			if d.ID == devid {
				p.devid, p.srcSz = d.ID, d.Size
			}
		}
		if p.devid == 0 {
			blk("source_unknown", "devid %d is not a missing device", devid)
		}
	case len(missing) == 1:
		p.devid, p.srcSz = missing[0].ID, missing[0].Size
	case len(missing) > 1:
		blk("source_ambiguous", "%d devices are missing, give the devid", len(missing))
	default:
		blk("source_unknown", "")
	}
	if p.prep == nil {
		for _, c := range m.reasonsBase(*disk, w.volumePaths()) {
			blk(c, "")
		}
		if k := m.keyFileProblem(); k != nil {
			pl.Blockers = append(pl.Blockers, *k)
		}
		p.dstSz = pl.Size
		if p.dstSz > OverheadBytes {
			p.dstSz -= OverheadBytes
		}
	} else {
		p.dstSz = m.preparedSize(*disk)
		if p.prep.InVolume {
			blk("already_in_volume", "")
		}
		if p.prep.Keyslots == 1 {
			warn("no_recovery_keyslot", "")
		}
	}
	if p.srcSz > 0 && p.dstSz > 0 && p.dstSz < p.srcSz {
		blk("target_too_small", "the new container holds %d bytes, the missing device had %d", p.dstSz, p.srcSz)
	}
	if !bk.Known {
		warn("backup_unknown", "")
	} else if !bk.Fresh {
		warn("backup_stale", "%.0f h", bk.AgeHours)
	}
	warn("window_unmirrored", "")
	warn("degraded_boot_manual", "")
	if data, err := m.readFile(m.S.Crypttab); err == nil && crypttabNames(string(data), m.S.Mapper) && (p.prep == nil || !p.prep.InCrypttab) {
		warn("crypttab_old_line", "%s", m.S.Mapper)
	}

	// what runs
	if p.devid > 0 {
		argv := []string{"btrfs", "replace", "start", "-B", fmt.Sprint(p.devid), p.mapper, w.mp}
		p.steps = append(p.steps, opStep{ID: "replace", Title: "btrfs replace", Destructive: true, Long: true, Argv: argv,
			CancelArgv: []string{"btrfs", "replace", "cancel", w.mp}, Poll: m.replacePoll(w.mp)})
		if p.dstSz > p.srcSz && p.srcSz > 0 {
			p.steps = append(p.steps, opStep{ID: "resize", Title: "resize", Argv: []string{"btrfs", "filesystem", "resize", fmt.Sprintf("%d:max", p.devid), w.mp}})
		}
	}
	softCmd := softConvertStep(w.mp, nil)
	// the plan shows the preparation too
	pl.Steps = append(pl.Steps, m.stepList(device, p.prep, w, false)[:5]...)
	for _, s := range groupSteps(p.steps, nil) {
		s.Done = false
		pl.Steps = append(pl.Steps, s)
	}
	if p.devid > 0 {
		pl.Steps = append(pl.Steps, model.PlanStep{ID: "balance_soft", Commands: []string{display(softCmd.Argv, "")}, Destructive: true})
	}
	pl.Allowed = len(pl.Blockers) == 0
	return p, nil
}

// softConvertStep converts the chunks that are not RAID1 yet.
func softConvertStep(mp string, poll func(context.Context) (float64, string, bool)) opStep {
	return opStep{ID: "balance_soft", Title: "balance convert", Destructive: true, Long: true, Poll: poll,
		Argv:       []string{"btrfs", "balance", "start", "-f", "-dconvert=raid1,soft", "-mconvert=raid1,soft", "-sconvert=raid1,soft", mp},
		CancelArgv: []string{"btrfs", "balance", "cancel", mp}}
}

func (m *Manager) replacePoll(mp string) func(context.Context) (float64, string, bool) {
	return func(ctx context.Context) (float64, string, bool) {
		out, _ := m.run(ctx, "", "btrfs", "replace", "status", "-1", mp)
		st := ParseReplaceStatus(out)
		if !st.Running {
			return 0, "", false
		}
		return st.Percent, fmt.Sprintf("replace: %.1f %%", st.Percent), true
	}
}

// ReplacePlan is the dry run for replacing a missing device by a new disk.
func (m *Manager) ReplacePlan(ctx context.Context, device string, devid int) (model.StoragePlan, error) {
	p, err := m.replacePlan(ctx, device, devid)
	if err != nil {
		return model.StoragePlan{}, err
	}
	return p.plan, nil
}

// ReplacePrepare partitions the new disk and makes its LUKS2 container, like
// Prepare but for a degraded volume. It never touches the volume.
func (m *Manager) ReplacePrepare(ctx context.Context, device, confirm string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := m.replacePlan(ctx, device, 0)
	if err != nil {
		return err
	}
	if p.prep != nil {
		return model.Errorf(model.KindConflict, "%s is prepared already", device)
	}
	// the later steps depend on the container; only the disk itself decides here
	pl := &planned{plan: p.plan}
	if err := m.blocked(pl); err != nil {
		return err
	}
	if err := m.confirm(pl, confirm); err != nil {
		return err
	}
	return m.prepareDisk(ctx, device)
}

// ReplaceRunner checks everything and returns the job runner of the replacement.
func (m *Manager) ReplaceRunner(ctx context.Context, device string, devid int, confirm string, confirmBackup bool) (jobs.Runner, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := m.replacePlan(ctx, device, devid)
	if err != nil {
		return nil, err
	}
	pl := &planned{plan: p.plan}
	if err := m.blocked(pl); err != nil {
		return nil, err
	}
	switch {
	case p.prep == nil:
		return nil, model.Errorf(model.KindConflict, "%s was not prepared by the assistant", device)
	case !p.prep.Open:
		return nil, model.Errorf(model.KindConflict, "the container %s is not open", m.mapperPath())
	case !p.prep.InCrypttab:
		return nil, model.Errorf(model.KindConflict, "%s does not name %s with UUID=%s: add the line, otherwise the volume would be incomplete after a reboot", m.S.Crypttab, m.S.Mapper, p.prep.UUID)
	case p.devid == 0:
		return nil, model.Errorf(model.KindConflict, "no missing device to replace")
	}
	if err := m.confirm(pl, confirm); err != nil {
		return nil, err
	}
	if err := m.backupOK(pl, confirmBackup); err != nil {
		return nil, err
	}
	mp, mapper := p.w.mp, p.mapper
	finish := func(ctx context.Context, emit func(string)) error {
		w, err := m.readFS(ctx)
		if err != nil {
			return fmt.Errorf("the replacement finished, but the volume cannot be read: %w", err)
		}
		in := false
		for _, d := range w.devices {
			if d.Missing {
				return fmt.Errorf("the replacement finished, but a device is still missing")
			}
			if d.Path == mapper {
				in = true
			}
		}
		if !in {
			return fmt.Errorf("the replacement finished, but %s is not a device of %s", mapper, mp)
		}
		if !(AllMirrored(w.profiles.Data) && AllMirrored(w.profiles.Metadata)) {
			// a volume mounted degraded writes new chunks as "single" (seen with btrfs
			// on loop devices): convert what is left, chunks that are RAID1 already are skipped
			emit("some chunks are not mirrored (written while the volume was degraded); converting them")
			conv := softConvertStep(mp, m.balancePoll(mp))
			if err := m.runStep(ctx, conv, emit); err != nil {
				return fmt.Errorf("the replacement finished, but converting the remaining chunks failed: %w", err)
			}
			if w, err = m.readFS(ctx); err != nil {
				return fmt.Errorf("the replacement finished, but the volume cannot be read: %w", err)
			}
			if !(AllMirrored(w.profiles.Data) && AllMirrored(w.profiles.Metadata)) {
				return fmt.Errorf("the replacement finished, but the profiles are not mirrored: data %v, metadata %v", w.profiles.Data, w.profiles.Metadata)
			}
		}
		emit(fmt.Sprintf("%s replaced device %d; the volume is mirrored again. Run a scrub next (btrfs scrub start -B %s).", mapper, p.devid, mp))
		return nil
	}
	cleanup := func(_ context.Context, emit func(string)) {
		emit("The volume stays degraded and consistent. Check `btrfs replace status " + mp + "`; start the replacement again after the cause is fixed.")
	}
	return m.jobRunner(p.steps, finish, cleanup), nil
}

// ---------------- shrink ----------------

type plannedShrink struct {
	plan    model.StoragePlan
	w       *world
	remove  string
	dev     model.RaidDevice
	disk    *Block
	remains int
	convert bool
	steps   []opStep
}

func (m *Manager) shrinkPlan(ctx context.Context, remove string) (*plannedShrink, error) {
	if err := m.enabled(); err != nil {
		return nil, err
	}
	if !volDevRe.MatchString(remove) || strings.Contains(remove, "..") {
		return nil, model.Errorf(model.KindInvalid, "invalid device %q", remove)
	}
	w, err := m.read(ctx)
	if err != nil {
		return nil, err
	}
	p := &plannedShrink{w: w, remove: remove}
	pl := &p.plan
	pl.Op, pl.Mount = "shrink", w.mp
	pl.Blockers, pl.Warnings = []model.PlanFinding{}, []model.PlanFinding{}
	bk := m.backupCheck()
	pl.Backup, pl.NeedBackupConfirm = *bk, !bk.Fresh
	blk := func(code, f string, a ...any) { pl.Blockers = append(pl.Blockers, finding(code, f, a...)) }
	warn := func(code, f string, a ...any) { pl.Warnings = append(pl.Warnings, finding(code, f, a...)) }

	present := 0
	found := false
	var sumRemain uint64
	for _, d := range w.devices {
		if d.Missing {
			continue
		}
		present++
		if d.Path == remove {
			found, p.dev = true, d
		} else {
			sumRemain += d.Size
		}
	}
	if !found {
		blk("device_not_in_volume", "%s", remove)
	}
	if w.missing > 0 {
		blk("volume_degraded", "%d missing: replace the device first", w.missing)
	}
	if present < 2 {
		blk("single_device", "")
	}
	if w.bal.Running || w.bal.Paused {
		blk("balance_running", "")
	}
	for _, list := range [][]string{w.profiles.Data, w.profiles.Metadata, w.profiles.System} {
		for _, pr := range list {
			switch strings.ToLower(pr) {
			case "single", "dup", "raid1":
			default:
				blk("unsupported_profile", "%s", pr)
			}
		}
	}
	p.remains = present - 1
	p.convert = p.remains == 1
	// the disk that carries the device decides the confirmation
	p.disk = m.diskOfNode(w.blocks, remove)
	if p.disk == nil {
		blk("disk_unknown", "%s", remove)
	} else {
		pl.Device, pl.Serial = p.disk.Name, m.serialOf(*p.disk)
		pl.Model, pl.Size = strings.TrimSpace(string(p.disk.Model)), p.disk.Size.num()
		pl.Confirm = pl.Device + " " + pl.Serial
		if pl.Serial == "" {
			blk("no_serial", "")
		}
		sys := false
		p.disk.walk(func(c Block) {
			for _, mp := range c.Mountpoints {
				if mp != "" && systemMount(string(mp)) {
					sys = true
				}
			}
		})
		if sys {
			blk("system_disk", "")
		}
	}
	// capacity of what stays
	need := w.show.Used
	if p.remains >= 2 && AllMirrored(w.profiles.Data) {
		need *= 2
	}
	if found && present >= 2 && sumRemain > 0 && float64(need) > float64(sumRemain)*spaceMargin {
		blk("not_enough_space", "need about %d bytes, the remaining devices hold %d", need, sumRemain)
	}
	if !bk.Known {
		warn("backup_unknown", "")
	} else if !bk.Fresh {
		warn("backup_stale", "%.0f h", bk.AgeHours)
	}
	if p.convert {
		warn("mirror_lost", "")
		warn("window_unmirrored", "")
	}
	warn("crypttab_manual", "")

	if p.convert {
		conv := []string{"btrfs", "balance", "start", "-f", "-dconvert=single,soft", "-mconvert=dup,soft", "-sconvert=dup,soft", w.mp}
		p.steps = append(p.steps, opStep{ID: "convert", Title: "balance convert", Destructive: true, Long: true, Argv: conv,
			CancelArgv: []string{"btrfs", "balance", "cancel", w.mp}, Poll: m.balancePoll(w.mp)})
	}
	p.steps = append(p.steps, opStep{ID: "device_remove", Title: "btrfs device remove", Destructive: true, Long: true,
		Argv: []string{"btrfs", "device", "remove", remove, w.mp}, Poll: m.removePoll(w.mp, remove, p.dev.Used)})
	pl.Steps = groupSteps(p.steps, nil)
	var manual []string
	if strings.HasPrefix(remove, "/dev/mapper/") {
		name := strings.TrimPrefix(remove, "/dev/mapper/")
		manual = append(manual, "# remove the line that names "+name+" from "+m.S.Crypttab, "cryptsetup close "+name)
	}
	manual = append(manual, "# then clear the disk in the disk manager (wipe) or with wipefs --all")
	pl.Steps = append(pl.Steps, model.PlanStep{ID: "cleanup", Manual: true, Commands: manual})
	pl.Allowed = len(pl.Blockers) == 0
	return p, nil
}

func (m *Manager) balancePoll(mp string) func(context.Context) (float64, string, bool) {
	return func(ctx context.Context) (float64, string, bool) {
		out, _ := m.run(ctx, "", "btrfs", "balance", "status", mp)
		b := ParseBalance(out)
		if !b.Running || b.Total == 0 {
			return 0, "", false
		}
		return b.Percent, fmt.Sprintf("balance: %d of about %d chunks (%.0f %%)", b.Done, b.Total, b.Percent), true
	}
}

// removePoll estimates the progress of `btrfs device remove` from the bytes
// still stored on the device.
func (m *Manager) removePoll(mp, dev string, start uint64) func(context.Context) (float64, string, bool) {
	return func(ctx context.Context) (float64, string, bool) {
		if start == 0 {
			return 0, "", false
		}
		out, err := m.run(ctx, "", "btrfs", "filesystem", "show", "--raw", mp)
		if err != nil {
			return 0, "", false
		}
		sh, err := ParseFSShow(out)
		if err != nil {
			return 0, "", false
		}
		left := uint64(0)
		for _, d := range sh.Devices {
			if d.Path == dev {
				left = d.Used
			}
		}
		if left > start {
			left = start
		}
		pct := float64(start-left) * 100 / float64(start)
		return pct, fmt.Sprintf("device remove: %d of %d bytes moved (%.0f %%)", start-left, start, pct), true
	}
}

// ShrinkPlan is the dry run for taking one device out of the volume.
func (m *Manager) ShrinkPlan(ctx context.Context, remove string) (model.StoragePlan, error) {
	p, err := m.shrinkPlan(ctx, remove)
	if err != nil {
		return model.StoragePlan{}, err
	}
	return p.plan, nil
}

// ShrinkRunner checks everything and returns the job runner. The typed
// confirmation names the disk that carries the device.
func (m *Manager) ShrinkRunner(ctx context.Context, remove, confirm string, confirmBackup bool) (jobs.Runner, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := m.shrinkPlan(ctx, remove)
	if err != nil {
		return nil, err
	}
	pl := &planned{plan: p.plan}
	if err := m.blocked(pl); err != nil {
		return nil, err
	}
	if err := m.confirm(pl, confirm); err != nil {
		return nil, err
	}
	if err := m.backupOK(pl, confirmBackup); err != nil {
		return nil, err
	}
	mp := p.w.mp
	want := p.remains
	finish := func(ctx context.Context, emit func(string)) error {
		w, err := m.readFS(ctx)
		if err != nil {
			return fmt.Errorf("the device was removed, but the volume cannot be read: %w", err)
		}
		if len(w.devices) != want {
			return fmt.Errorf("the volume has %d devices, expected %d", len(w.devices), want)
		}
		for _, d := range w.devices {
			if d.Path == remove {
				return fmt.Errorf("%s is still a device of the volume", remove)
			}
		}
		emit(fmt.Sprintf("%s left the volume; %d device(s) remain. Now: remove its crypttab line, close the container, clear the disk.", remove, want))
		return nil
	}
	cleanup := func(_ context.Context, emit func(string)) {
		emit("The volume stays consistent. Check `btrfs filesystem show " + mp + "` and `btrfs balance status " + mp + "`; starting again continues (converted chunks are skipped).")
	}
	return m.jobRunner(p.steps, finish, cleanup), nil
}
