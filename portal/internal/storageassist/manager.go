package storageassist

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"nasportal/internal/fsx"
	"nasportal/internal/jobs"
	"nasportal/internal/model"
	"nasportal/internal/storage"
	"nasportal/internal/sysexec"
)

const (
	// LUKSPartType is the GPT type of a LUKS partition (the one the installer used).
	LUKSPartType = "CA7D7CCB-63ED-4C53-861C-1742536059CC"
	// OverheadBytes is what a new disk needs on top of the largest volume
	// device: GPT (2 MiB) and the LUKS2 header (16 MiB) plus a margin.
	OverheadBytes = 32 << 20
	// SpaceMargin: the data must fit into this share of the smaller device.
	spaceMargin = 0.95
)

var deviceRe = regexp.MustCompile(`^/dev/(sd[a-z]{1,2}|nvme[0-9]{1,2}n[0-9]{1,2})$`)

// ValidDevice reports whether s is a whole-disk path the assistant accepts.
func ValidDevice(s string) bool { return deviceRe.MatchString(s) && storage.ValidDevice(s) }

// PartitionPath returns the first partition of a whole disk (sdb1, nvme0n1p1).
func PartitionPath(dev string) string { return PartitionN(dev, 1) }

// PartitionN returns partition n of a whole disk: sdb2, nvme0n1p2, loop3p2
// (a device name that ends in a digit gets a "p").
func PartitionN(dev string, n int) string {
	if dev != "" && dev[len(dev)-1] >= '0' && dev[len(dev)-1] <= '9' {
		return fmt.Sprintf("%sp%d", dev, n)
	}
	return fmt.Sprintf("%s%d", dev, n)
}

var loopRe = regexp.MustCompile(`^/dev/loop[0-9]{1,3}$`)

// validDev is ValidDevice plus loop devices when the manager was built for
// the loop-device tests (AllowLoop is never set from the configuration).
func (m *Manager) validDev(s string) bool {
	return ValidDevice(s) || (m.AllowLoop && loopRe.MatchString(s))
}

// Settings are the values of [storage_assistant].
type Settings struct {
	Enabled      bool
	Mount        string
	KeyFile      string
	Mapper       string // name of the new container (no path)
	Crypttab     string
	Transports   []string
	MaxBackupAge time.Duration
	TraceDir     string
	BackupJobs   []string
	SnapshotDir  string
}

// Manager reads the state and runs the steps. All fields marked "seam" can be
// replaced in tests.
type Manager struct {
	S          Settings
	Run        sysexec.Cmd                                        // seam: every short program
	Smart      func(context.Context, string) (model.SMART, error) // seam: smartctl
	Exec       func(argv ...string) jobs.Runner                   // seam: the long balance
	MountsFile string                                             // seam: /proc/self/mounts
	Now        func() time.Time
	PollEvery  time.Duration // how often the balance job asks for progress

	// AllowLoop accepts /dev/loopN as a whole disk. Only the loop-device tests
	// set it (ANANAS_LOOP_TESTS=1, root); the configuration has no such key.
	AllowLoop bool
	// MountRoots are the directories a new volume may be mounted below
	// (default /srv and /mnt); the mount point is one level below a root.
	MountRoots []string

	EvalSymlinks func(string) (string, error) // seam
	ReadFile     func(string) ([]byte, error) // seam
	Stat         func(string) (os.FileInfo, error)
	ReadDir      func(string) ([]os.DirEntry, error)

	mu        sync.Mutex // one destructive step at a time
	cancelled atomic.Bool

	omu         sync.Mutex // the running sequence job (new volume, replace, shrink)
	opCancel    context.CancelFunc
	opCancelArg []string
	opCancelled atomic.Bool
	jmu         sync.Mutex
	job         string
}

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Manager) run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	if m.Run != nil {
		return m.Run(ctx, stdin, name, args...)
	}
	return sysexec.Run(ctx, stdin, name, args...)
}

func (m *Manager) readFile(p string) ([]byte, error) {
	if m.ReadFile != nil {
		return m.ReadFile(p)
	}
	return os.ReadFile(p)
}

func (m *Manager) stat(p string) (os.FileInfo, error) {
	if m.Stat != nil {
		return m.Stat(p)
	}
	return os.Stat(p)
}

func (m *Manager) readDir(p string) ([]os.DirEntry, error) {
	if m.ReadDir != nil {
		return m.ReadDir(p)
	}
	return os.ReadDir(p)
}

func (m *Manager) mapperPath() string { return "/dev/mapper/" + m.S.Mapper }

// SetJob remembers the balance job of this process for the status page.
func (m *Manager) SetJob(id string) {
	m.jmu.Lock()
	m.job = id
	m.jmu.Unlock()
}

func (m *Manager) lastJob() string {
	m.jmu.Lock()
	defer m.jmu.Unlock()
	return m.job
}

func (m *Manager) enabled() error {
	if !m.S.Enabled {
		return model.Errorf(model.KindUnavailable, "the storage assistant is off ([storage_assistant] enabled = false)")
	}
	return nil
}

// ---------------- reading the system ----------------

type world struct {
	mp       string
	show     FSShow
	devices  []model.RaidDevice
	profiles model.RaidProfiles
	bal      model.BalanceState
	missing  int
	blocks   []Block
	volErr   error // the data volume could not be read (assistant 2 reads on)
}

func (w *world) volumePaths() map[string]bool {
	r := map[string]bool{}
	for _, d := range w.devices {
		if !d.Missing {
			r[d.Path] = true
		}
	}
	return r
}

// largest returns the size of the largest present volume device.
func (w *world) largest() uint64 {
	var n uint64
	for _, d := range w.devices {
		if !d.Missing && d.Size > n {
			n = d.Size
		}
	}
	return n
}

func (m *Manager) resolveMount() (string, error) {
	p := m.S.Mount
	ev := m.EvalSymlinks
	if ev == nil {
		ev = filepath.EvalSymlinks
	}
	if r, err := ev(p); err == nil {
		p = r
	} else {
		return "", model.Errorf(model.KindUnavailable, "%s: %v", m.S.Mount, err)
	}
	mf := m.MountsFile
	if mf == "" {
		mf = "/proc/self/mounts"
	}
	data, err := m.readFile(mf)
	if err != nil {
		return "", err
	}
	best := ""
	for _, mt := range storage.ParseMounts(data) {
		if mt.FSType != "btrfs" {
			continue
		}
		base := strings.TrimSuffix(mt.Point, "/")
		if (p == mt.Point || strings.HasPrefix(p, base+"/")) && len(mt.Point) > len(best) {
			best = mt.Point
		}
	}
	if best == "" {
		return "", model.Errorf(model.KindUnavailable, "%s is not on a btrfs file system", m.S.Mount)
	}
	return best, nil
}

// readFS reads the btrfs side (no disk scan).
func (m *Manager) readFS(ctx context.Context) (*world, error) {
	mp, err := m.resolveMount()
	if err != nil {
		return nil, err
	}
	w := &world{mp: mp}
	out, err := m.run(ctx, "", "btrfs", "filesystem", "show", "--raw", mp)
	if err != nil {
		return nil, model.Errorf(model.KindUnavailable, "btrfs filesystem show: %v", err)
	}
	if w.show, err = ParseFSShow(out); err != nil {
		return nil, err
	}
	w.devices = w.show.Devices
	if out, err = m.run(ctx, "", "btrfs", "filesystem", "df", "-b", mp); err == nil {
		w.profiles = ParseFSDf(out)
	} else {
		w.profiles = ParseFSDf("")
	}
	stats := map[string]model.DeviceErrors{}
	if out, err = m.run(ctx, "", "btrfs", "device", "stats", mp); err == nil {
		stats = ParseDeviceStats(out)
	}
	for i := range w.devices {
		w.devices[i].Errors = stats[w.devices[i].Path]
		if w.devices[i].Missing {
			w.missing++
		}
	}
	if w.missing == 0 && w.show.MissingFlag {
		w.missing = 1
	}
	out, _ = m.run(ctx, "", "btrfs", "balance", "status", mp) // exit status is not reliable, the text is
	w.bal = ParseBalance(out)
	return w, nil
}

func (m *Manager) readDisks(ctx context.Context, w *world) error {
	out, err := m.run(ctx, "", "lsblk", "-J", "-b", "-p", "-o", LsblkColumns)
	if err != nil {
		return model.Errorf(model.KindUnavailable, "lsblk: %v", err)
	}
	w.blocks, err = ParseLsblk(out)
	return err
}

func (m *Manager) read(ctx context.Context) (*world, error) {
	w, err := m.readFS(ctx)
	if err != nil {
		return nil, err
	}
	if err := m.readDisks(ctx, w); err != nil {
		return nil, err
	}
	return w, nil
}

// ---------------- candidates, prepared disk ----------------

func (m *Manager) transportOK(t string) bool {
	for _, a := range m.S.Transports {
		if strings.EqualFold(a, t) {
			return true
		}
	}
	return false
}

// reasons says why a disk is not a usable new disk (empty = usable).
func (m *Manager) reasons(b Block, w *world) []string {
	r := m.reasonsBase(b, w.volumePaths())
	if len(r) == 1 && r[0] == "not_a_disk" {
		return r
	}
	if need := w.largest() + OverheadBytes; b.Size.num() < need {
		r = append(r, "too_small")
	}
	return r
}

// reasonsBase is reasons without the size check: what makes a disk unusable
// as a new, empty disk. vol holds the device paths of the data volume.
func (m *Manager) reasonsBase(b Block, vol map[string]bool) []string {
	var r []string
	if !m.validDev(b.Name) {
		return []string{"not_a_disk"}
	}
	if b.RO.on() {
		r = append(r, "read_only")
	}
	if b.RM.on() || b.Hotplug.on() {
		r = append(r, "removable")
	}
	if !m.transportOK(string(b.Tran)) && !(m.AllowLoop && b.Type == "loop") {
		r = append(r, "transport")
	}
	inVol, mounted := false, false
	b.walk(func(c Block) {
		if vol[c.Name] {
			inVol = true
		}
		if c.mounted() || c.FSType == "swap" {
			mounted = true
		}
	})
	if inVol {
		r = append(r, "in_volume")
	}
	if mounted {
		r = append(r, "mounted")
	}
	if len(b.Children) > 0 {
		r = append(r, "has_partitions")
	}
	if b.FSType != "" {
		r = append(r, "has_filesystem")
	}
	if b.PTType != "" {
		r = append(r, "has_partition_table")
	}
	if m.serialOf(b) == "" {
		r = append(r, "no_serial")
	}
	return r
}

// serialOf is the serial number lsblk reports. Loop devices have none; with
// AllowLoop the device name stands in (tests only).
func (m *Manager) serialOf(b Block) string {
	s := strings.TrimSpace(string(b.Serial))
	if s == "" && m.AllowLoop && b.Type == "loop" {
		return path.Base(b.Name)
	}
	return s
}

func (m *Manager) candidate(b Block, w *world) model.DiskCandidate {
	c := model.DiskCandidate{Path: b.Name, Name: path.Base(b.Name), Model: strings.TrimSpace(string(b.Model)),
		Serial: strings.TrimSpace(string(b.Serial)), Transport: string(b.Tran), Size: b.Size.num()}
	c.Reasons = m.reasons(b, w)
	c.Eligible = len(c.Reasons) == 0
	return c
}

func (m *Manager) crypttabLine(uuid string) string {
	u := uuid
	if u == "" {
		u = "<uuid>"
	}
	return fmt.Sprintf("%s UUID=%s %s luks,discard", m.S.Mapper, u, m.S.KeyFile)
}

// preparedOf looks for the container the assistant made on disk b.
func (m *Manager) preparedOf(ctx context.Context, b Block, w *world) *model.PreparedDisk {
	for _, p := range b.Children {
		if p.Type != "part" || p.FSType != "crypto_LUKS" || string(p.PartLabel) != m.S.Mapper {
			continue
		}
		pd := &model.PreparedDisk{Device: b.Name, Partition: p.Name, Serial: strings.TrimSpace(string(b.Serial)),
			Mapper: m.mapperPath(), UUID: string(p.UUID)}
		for _, c := range p.Children {
			if c.Type == "crypt" && c.Name == pd.Mapper {
				pd.Open = true
			}
		}
		pd.InVolume = w.volumePaths()[pd.Mapper]
		if data, err := m.readFile(m.S.Crypttab); err == nil {
			pd.InCrypttab = CrypttabHas(string(data), m.S.Mapper, pd.UUID)
		}
		pd.CrypttabRow = m.crypttabLine(pd.UUID)
		if out, err := m.run(ctx, "", "cryptsetup", "luksDump", p.Name); err == nil {
			pd.Keyslots = CountKeyslots(out)
		}
		return pd
	}
	return nil
}

// ---------------- backup ----------------

func (m *Manager) backupCheck() *model.BackupCheck {
	b := &model.BackupCheck{MaxHours: int(m.S.MaxBackupAge / time.Hour)}
	var times []time.Time
	var names []string
	if len(m.S.BackupJobs) > 0 {
		for _, j := range m.S.BackupJobs {
			fi, err := m.stat(filepath.Join(m.S.TraceDir, j+".ok"))
			if err != nil {
				times = nil // a listed job without a trace: unknown
				break
			}
			times = append(times, fi.ModTime())
			names = append(names, j)
		}
	} else if ents, err := m.readDir(m.S.TraceDir); err == nil {
		for _, e := range ents {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".ok") {
				continue
			}
			if fi, err := e.Info(); err == nil {
				times = append(times, fi.ModTime())
				names = append(names, strings.TrimSuffix(e.Name(), ".ok"))
			}
		}
	}
	if len(times) > 0 {
		// listed jobs: the oldest decides; otherwise the newest of all
		idx := 0
		for i, t := range times {
			if len(m.S.BackupJobs) > 0 && t.Before(times[idx]) || len(m.S.BackupJobs) == 0 && t.After(times[idx]) {
				idx = i
			}
		}
		b.Known, b.LastOK, b.Job = true, times[idx].Unix(), names[idx]
		b.AgeHours = m.now().Sub(times[idx]).Hours()
		b.Fresh = m.now().Sub(times[idx]) <= m.S.MaxBackupAge
	}
	b.LatestSnapshot = m.newestSnapshot()
	return b
}

// newestSnapshot is the newest modification time two levels below SnapshotDir.
func (m *Manager) newestSnapshot() int64 {
	if m.S.SnapshotDir == "" {
		return 0
	}
	var newest int64
	top, err := m.readDir(m.S.SnapshotDir)
	if err != nil {
		return 0
	}
	see := func(e os.DirEntry) {
		if fi, err := e.Info(); err == nil && fi.ModTime().Unix() > newest {
			newest = fi.ModTime().Unix()
		}
	}
	for _, e := range top {
		see(e)
		if e.IsDir() {
			if sub, err := m.readDir(filepath.Join(m.S.SnapshotDir, e.Name())); err == nil {
				for _, s := range sub {
					see(s)
				}
			}
		}
	}
	return newest
}

// ---------------- status ----------------

// Status is read only. With the assistant off it still shows the volume
// (profiles, devices, error counters) but scans no disk.
func (m *Manager) Status(ctx context.Context) model.StorageAssistStatus {
	st := model.StorageAssistStatus{Enabled: m.S.Enabled, Mount: m.S.Mount, Checked: m.now().Unix(), Stage: model.StageDisabled,
		Level: model.RaidLevelInfo, Devices: []model.RaidDevice{}, Candidates: []model.DiskCandidate{}, Job: m.lastJob()}
	st.Profiles = ParseFSDf("")
	w, err := m.readFS(ctx)
	if err != nil {
		st.Error = err.Error()
		if m.S.Enabled {
			st.Stage = model.StageUnavailable
		}
		return st
	}
	st.Available = true
	st.UUID, st.Label = w.show.UUID, w.show.Label
	st.Used, st.Devices, st.Profiles, st.Balance, st.Missing = w.show.Used, w.devices, w.profiles, w.bal, w.missing
	st.Degraded = w.missing > 0
	for _, d := range w.devices {
		st.Errors += d.Errors.Total()
	}
	mirrored := AllMirrored(w.profiles.Data) && AllMirrored(w.profiles.Metadata)
	st.Redundant = len(w.devices) >= 2 && mirrored && !st.Degraded
	multi := len(w.devices) >= 2

	if m.S.Enabled {
		if err := m.readDisks(ctx, w); err != nil {
			st.Error = err.Error()
		} else {
			for _, b := range w.blocks {
				if b.Type != "disk" {
					continue
				}
				st.Candidates = append(st.Candidates, m.candidate(b, w))
				if st.Prepared == nil {
					st.Prepared = m.preparedOf(ctx, b, w)
				}
			}
			sort.Slice(st.Candidates, func(i, j int) bool { return st.Candidates[i].Path < st.Candidates[j].Path })
		}
		st.Backup = m.backupCheck()
	}

	switch {
	case !m.S.Enabled:
		st.Stage = model.StageDisabled
	case w.bal.Running || w.bal.Paused:
		st.Stage = model.StageBalancing
	case multi && mirrored:
		st.Stage = model.StageDone
	case multi:
		st.Stage = model.StageReadyBalance
	case st.Prepared != nil && !st.Prepared.InVolume:
		st.Stage = model.StageReadyAdd
	default:
		st.Stage = model.StageNoDisk
		for _, c := range st.Candidates {
			if c.Eligible {
				st.Stage = model.StageReadyPrepare
			}
		}
	}
	// health first: a missing device is critical; counters and an unmirrored
	// second device are warnings; a running conversion is information
	switch {
	case st.Degraded:
		st.Level = model.RaidLevelCritical
	case st.Errors > 0, multi && !mirrored && !w.bal.Running && !w.bal.Paused:
		st.Level = model.RaidLevelWarning
	case w.bal.Running || w.bal.Paused:
		st.Level = model.RaidLevelInfo
	default:
		st.Level = model.RaidLevelOK
	}
	return st
}

// Pulse condenses a status for the status file nasmelder reads.
func Pulse(st model.StorageAssistStatus, now time.Time) model.RaidPulse {
	p := model.RaidPulse{Version: model.StorageAssistVersion, Updated: now.Unix(), Enabled: st.Enabled, Level: st.Level,
		Stage: st.Stage, Redundant: st.Redundant, Degraded: st.Degraded, Missing: st.Missing, Devices: len(st.Devices),
		Errors: st.Errors, Balancing: st.Balance.Running || st.Balance.Paused, Profiles: st.Profiles}
	if p.Level == model.RaidLevelInfo || p.Level == "" {
		p.Level = model.RaidLevelOK
	}
	switch {
	case !st.Available:
		p.Level, p.Message = model.RaidLevelOK, "volume not readable: "+st.Error
	case st.Degraded && AnyMirrored(st.Profiles.Data):
		p.Message = fmt.Sprintf("RAID1 degraded: %d of %d devices missing", st.Missing, len(st.Devices))
	case st.Degraded:
		p.Message = fmt.Sprintf("%d of %d devices missing", st.Missing, len(st.Devices))
	case st.Errors > 0:
		p.Message = fmt.Sprintf("btrfs device error counters: %d", st.Errors)
	case len(st.Devices) >= 2 && !st.Redundant && !p.Balancing:
		p.Message = "second device present, data not mirrored yet"
	case p.Balancing:
		p.Message = fmt.Sprintf("balance running (%.0f %%)", st.Balance.Percent)
	default:
		p.Message = "ok"
	}
	return p
}

// WriteStatus writes the Pulse file atomically (mode 0644).
func WriteStatus(p string, st model.StorageAssistStatus, now time.Time) error {
	if p == "" {
		return nil
	}
	data, err := json.MarshalIndent(Pulse(st, now), "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return fsx.WriteFileAtomic(p, data, 0o644)
}

// ---------------- plan (dry run) ----------------

func finding(code, format string, a ...any) model.PlanFinding {
	f := model.PlanFinding{Code: code}
	if format != "" {
		f.Detail = fmt.Sprintf(format, a...)
	}
	return f
}

// keyFileProblem checks the key file without reading it.
func (m *Manager) keyFileProblem() *model.PlanFinding {
	fi, err := m.stat(m.S.KeyFile)
	switch {
	case err != nil:
		f := finding("key_file_missing", "%s", m.S.KeyFile)
		return &f
	case !fi.Mode().IsRegular() || fi.Size() == 0:
		f := finding("key_file_invalid", "%s", m.S.KeyFile)
		return &f
	case fi.Mode().Perm()&0o077 != 0:
		f := finding("key_file_permissions", "%s is %o, expected 0400 or 0600", m.S.KeyFile, fi.Mode().Perm())
		return &f
	}
	return nil
}

type planned struct {
	plan model.StoragePlan
	w    *world
	disk Block
	prep *model.PreparedDisk
	cand model.DiskCandidate
	mp   string
}

func (m *Manager) stepList(dev string, prep *model.PreparedDisk, w *world, done bool) []model.PlanStep {
	part := PartitionPath(dev)
	uuid := ""
	if prep != nil {
		part, uuid = prep.Partition, prep.UUID
	}
	kf, mapper := m.S.KeyFile, m.S.Mapper
	steps := []model.PlanStep{
		{ID: "partition", Destructive: true, Done: prep != nil, Commands: []string{
			fmt.Sprintf("printf 'label: gpt\\ntype=%s, name=%s\\n' | sfdisk --quiet --wipe never --wipe-partitions never %s", LUKSPartType, mapper, dev)}},
		{ID: "luks_format", Destructive: true, Done: prep != nil, Commands: []string{
			fmt.Sprintf("cryptsetup luksFormat --batch-mode --type luks2 --label %s --key-file %s %s", mapper, kf, part)}},
		{ID: "luks_open", Done: prep != nil && prep.Open, Commands: []string{
			fmt.Sprintf("cryptsetup open --allow-discards --type luks2 --key-file %s %s %s", kf, part, mapper)}},
		{ID: "keyslot", Manual: true, Done: prep != nil && prep.Keyslots >= 2, Commands: []string{
			fmt.Sprintf("cryptsetup luksAddKey --key-file %s %s", kf, part)}},
		{ID: "crypttab", Manual: true, Done: prep != nil && prep.InCrypttab, Commands: []string{
			fmt.Sprintf("echo '%s' >> %s", m.crypttabLine(uuid), m.S.Crypttab)}},
		{ID: "device_add", Destructive: true, Done: prep != nil && prep.InVolume, Commands: []string{
			fmt.Sprintf("btrfs device add %s %s", m.mapperPath(), w.mp)}},
		{ID: "balance", Destructive: true, Done: done, Commands: []string{
			"btrfs balance start -dconvert=raid1 -mconvert=raid1 " + w.mp}},
	}
	return steps
}

// plan builds the dry run and everything the destructive operations check
// again. Nothing is changed.
func (m *Manager) plan(ctx context.Context, device string, withSMART bool) (*planned, error) {
	if err := m.enabled(); err != nil {
		return nil, err
	}
	if !m.validDev(device) {
		return nil, model.Errorf(model.KindInvalid, "invalid device %q", device)
	}
	w, err := m.read(ctx)
	if err != nil {
		return nil, err
	}
	var disk *Block
	for i := range w.blocks {
		if w.blocks[i].Type == "disk" && w.blocks[i].Name == device {
			disk = &w.blocks[i]
		}
	}
	if disk == nil {
		return nil, model.Errorf(model.KindNotFound, "%s is not a disk of this system", device)
	}
	p := &planned{w: w, disk: *disk, mp: w.mp}
	p.prep = m.preparedOf(ctx, *disk, w)
	c := m.candidate(*disk, w)
	p.cand = c
	pl := &p.plan
	pl.Device, pl.Serial, pl.Model, pl.Size = device, c.Serial, c.Model, c.Size
	pl.Blockers, pl.Warnings = []model.PlanFinding{}, []model.PlanFinding{}
	pl.Confirm = device + " " + c.Serial
	bk := m.backupCheck()
	pl.Backup, pl.NeedBackupConfirm = *bk, !bk.Fresh
	blk := func(f model.PlanFinding) { pl.Blockers = append(pl.Blockers, f) }
	warn := func(f model.PlanFinding) { pl.Warnings = append(pl.Warnings, f) }

	mirrored := AllMirrored(w.profiles.Data) && AllMirrored(w.profiles.Metadata)
	done := len(w.devices) >= 2 && mirrored
	prepared := p.prep != nil

	// the disk itself
	if !prepared {
		for _, r := range c.Reasons {
			blk(finding(r, ""))
		}
		if len(w.devices) >= 2 {
			blk(finding("volume_has_multiple_devices", "%d devices", len(w.devices)))
		}
		if k := m.keyFileProblem(); k != nil {
			blk(*k)
		}
	} else if c.Serial == "" {
		blk(finding("no_serial", ""))
	}
	// the volume
	if w.missing > 0 {
		blk(finding("volume_degraded", "%d missing", w.missing))
	}
	if w.bal.Running {
		blk(finding("balance_running", ""))
	}
	if done && !w.bal.Running {
		blk(finding("already_raid1", ""))
	}
	if w.show.Used > 0 && !(prepared && p.prep.InVolume) {
		usable := c.Size
		if prepared {
			usable = m.preparedSize(*disk)
		} else if usable > OverheadBytes {
			usable -= OverheadBytes
		}
		small := usable
		for _, d := range w.devices {
			if !d.Missing && d.Size < small {
				small = d.Size
			}
		}
		if float64(w.show.Used) > float64(small)*spaceMargin {
			blk(finding("not_enough_space", "used %d bytes, the smaller device holds %d", w.show.Used, small))
		}
	}
	// SMART
	if withSMART {
		sf := m.Smart
		if sf == nil {
			sf = storage.Smart
		}
		s, err := sf(ctx, device)
		switch {
		case err != nil || !s.Available:
			d := ""
			if err != nil {
				d = err.Error()
			} else if s.Error != "" {
				d = s.Error
			}
			warn(finding("smart_unknown", "%s", d))
		default:
			pl.SMART = &s
			if s.Passed != nil && !*s.Passed {
				blk(finding("smart_failed", ""))
			}
			if bad := s.Reallocated + s.Pending + s.Uncorrectable; bad > 0 {
				warn(finding("smart_sectors", "%d", bad))
			}
			if s.SelfTest != nil && s.SelfTest.LastOK != nil && !*s.SelfTest.LastOK {
				blk(finding("smart_selftest_failed", "%s", s.SelfTest.LastState))
			} else if s.SelfTest == nil || s.SelfTest.LastOK == nil {
				warn(finding("smart_no_selftest", ""))
			}
		}
	}
	// warnings that always apply
	if !bk.Known {
		warn(finding("backup_unknown", ""))
	} else if !bk.Fresh {
		warn(finding("backup_stale", "%.0f h", bk.AgeHours))
	}
	warn(finding("system_not_mirrored", ""))
	warn(finding("window_unmirrored", ""))
	warn(finding("degraded_boot_manual", ""))
	if prepared && p.prep.Keyslots == 1 {
		warn(finding("no_recovery_keyslot", ""))
	}
	pl.Steps = m.stepList(device, p.prep, w, done)
	pl.Allowed = len(pl.Blockers) == 0
	return p, nil
}

// preparedSize is the size of the opened container (or the partition).
func (m *Manager) preparedSize(b Block) uint64 {
	var n uint64
	b.walk(func(c Block) {
		if c.Type == "crypt" && c.Name == m.mapperPath() {
			n = c.Size.num()
		}
	})
	if n == 0 {
		for _, c := range b.Children {
			if c.Type == "part" && c.Size.num() > OverheadBytes {
				n = c.Size.num() - OverheadBytes/2
			}
		}
	}
	return n
}

// Plan is the dry run for one disk: checks, warnings, the exact commands and
// the text an administrator has to type. Nothing is changed.
func (m *Manager) Plan(ctx context.Context, device string) (model.StoragePlan, error) {
	p, err := m.plan(ctx, device, true)
	if err != nil {
		return model.StoragePlan{}, err
	}
	return p.plan, nil
}

// ---------------- confirmations ----------------

// ConfirmOK reports whether text is "<device> <serial>" (the disk name with or
// without /dev/, the serial number as lsblk reports it).
func ConfirmOK(text, device, serial string) bool {
	f := strings.Fields(text)
	if len(f) != 2 || serial == "" {
		return false
	}
	return (f[0] == device || f[0] == path.Base(device)) && strings.EqualFold(f[1], serial)
}

func (m *Manager) confirm(p *planned, text string) error {
	if !ConfirmOK(text, p.plan.Device, p.plan.Serial) {
		return model.Errorf(model.KindInvalid, "confirmation missing or wrong: type the disk name and serial number (%s)", p.plan.Confirm)
	}
	return nil
}

func (m *Manager) backupOK(p *planned, confirmed bool) error {
	if p.plan.NeedBackupConfirm && !confirmed {
		return model.Errorf(model.KindInvalid, "the last backup is older than %d h or unknown: confirm that you accept this (confirm_backup)", p.plan.Backup.MaxHours)
	}
	return nil
}

func (m *Manager) blocked(p *planned) error {
	if len(p.plan.Blockers) == 0 {
		return nil
	}
	var codes []string
	for _, b := range p.plan.Blockers {
		codes = append(codes, b.Code)
	}
	return model.Errorf(model.KindConflict, "not possible: %s", strings.Join(codes, ", "))
}

// SmartShort starts the short self-test of a usable or prepared disk.
func (m *Manager) SmartShort(ctx context.Context, device string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := m.plan(ctx, device, false)
	if err != nil {
		return err
	}
	if p.prep == nil && !p.cand.Eligible {
		return model.Errorf(model.KindConflict, "%s is not a usable new disk: %s", device, strings.Join(p.cand.Reasons, ", "))
	}
	return storage.SmartTest(ctx, m.run, device, "short")
}

// Prepare partitions the new disk and creates the LUKS2 container with the
// key of the existing data container. It never touches the volume.
func (m *Manager) Prepare(ctx context.Context, device, confirm string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := m.plan(ctx, device, false)
	if err != nil {
		return err
	}
	if p.prep != nil {
		return model.Errorf(model.KindConflict, "%s is prepared already", device)
	}
	if err := m.blocked(p); err != nil {
		return err
	}
	if err := m.confirm(p, confirm); err != nil {
		return err
	}
	return m.prepareDisk(ctx, device)
}

// prepareDisk runs the checked steps partition, luksFormat and open. The
// caller holds m.mu and has checked plan, blockers and confirmation.
func (m *Manager) prepareDisk(ctx context.Context, device string) error {
	part := PartitionPath(device)
	script := fmt.Sprintf("label: gpt\ntype=%s, name=%s\n", LUKSPartType, m.S.Mapper)
	if _, err := m.run(ctx, script, "sfdisk", "--quiet", "--wipe", "never", "--wipe-partitions", "never", device); err != nil {
		return fmt.Errorf("partitioning %s failed (the disk may be partly written, see the manual): %w", device, err)
	}
	_, _ = m.run(ctx, "", "udevadm", "settle")
	// the partition must exist, and be the only one, before anything is formatted
	w := &world{}
	if err := m.readDisks(ctx, w); err != nil {
		return err
	}
	okPart := false
	for _, b := range w.blocks {
		if b.Name == device && len(b.Children) == 1 && b.Children[0].Name == part {
			okPart = true
		}
	}
	if !okPart {
		return model.Errorf(model.KindInternal, "partition %s did not appear after partitioning; nothing was formatted", part)
	}
	if _, err := m.run(ctx, "", "cryptsetup", "luksFormat", "--batch-mode", "--type", "luks2", "--label", m.S.Mapper,
		"--key-file", m.S.KeyFile, part); err != nil {
		return fmt.Errorf("luksFormat %s failed: %w", part, err)
	}
	if _, err := m.run(ctx, "", "cryptsetup", "open", "--allow-discards", "--type", "luks2", "--key-file", m.S.KeyFile,
		part, m.S.Mapper); err != nil {
		return fmt.Errorf("opening the container failed: %w", err)
	}
	return nil
}

// Add puts the opened container into the volume (`btrfs device add`). It
// needs a fresh backup (or an explicit confirmation), the crypttab entry and
// the typed disk name and serial number.
func (m *Manager) Add(ctx context.Context, device, confirm string, confirmBackup bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := m.plan(ctx, device, false)
	if err != nil {
		return err
	}
	if err := m.blocked(p); err != nil {
		return err
	}
	switch {
	case p.prep == nil:
		return model.Errorf(model.KindConflict, "%s was not prepared by the assistant", device)
	case p.prep.InVolume:
		return model.Errorf(model.KindConflict, "%s is a device of the volume already", device)
	case !p.prep.Open:
		return model.Errorf(model.KindConflict, "the container %s is not open", m.mapperPath())
	case !p.prep.InCrypttab:
		return model.Errorf(model.KindConflict, "%s does not name %s with UUID=%s: add the line, otherwise the volume would be incomplete after a reboot", m.S.Crypttab, m.S.Mapper, p.prep.UUID)
	case len(p.w.devices) != 1:
		return model.Errorf(model.KindConflict, "the volume has %d devices, expected 1", len(p.w.devices))
	}
	if err := m.confirm(p, confirm); err != nil {
		return err
	}
	if err := m.backupOK(p, confirmBackup); err != nil {
		return err
	}
	if _, err := m.run(ctx, "", "btrfs", "device", "add", m.mapperPath(), p.mp); err != nil {
		return err
	}
	return nil
}

// BalanceTitle is the title of the balance job.
const BalanceTitle = "Btrfs RAID1 conversion"

// BalanceArgv returns the command line for the current state of the volume:
// the exact conversion, a soft conversion when some chunks are RAID1
// already, or a resume of a paused balance.
func BalanceArgv(mp string, profiles model.RaidProfiles, paused bool) []string {
	if paused {
		return []string{"btrfs", "balance", "resume", mp}
	}
	if AnyMirrored(profiles.Data) || AnyMirrored(profiles.Metadata) {
		return []string{"btrfs", "balance", "start", "-dconvert=raid1,soft", "-mconvert=raid1,soft", mp}
	}
	return []string{"btrfs", "balance", "start", "-dconvert=raid1", "-mconvert=raid1", mp}
}

// BalanceRunner checks everything and returns the job runner of the
// conversion. The runner reports progress as "##progress <percent>" lines.
func (m *Manager) BalanceRunner(ctx context.Context, device, confirm string, confirmBackup bool) (jobs.Runner, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := m.plan(ctx, device, false)
	if err != nil {
		return nil, err
	}
	paused := p.w.bal.Paused
	if paused {
		// a paused balance may be resumed: it is not a blocker
		var rest []model.PlanFinding
		for _, b := range p.plan.Blockers {
			if b.Code != "already_raid1" {
				rest = append(rest, b)
			}
		}
		p.plan.Blockers = rest
	}
	if err := m.blocked(p); err != nil {
		return nil, err
	}
	switch {
	case p.prep == nil || !p.prep.InVolume:
		return nil, model.Errorf(model.KindConflict, "%s is not a device of the volume yet: add it first", device)
	case len(p.w.devices) < 2:
		return nil, model.Errorf(model.KindConflict, "the volume has only one device")
	}
	if err := m.confirm(p, confirm); err != nil {
		return nil, err
	}
	if err := m.backupOK(p, confirmBackup); err != nil {
		return nil, err
	}
	argv := BalanceArgv(p.mp, p.w.profiles, paused)
	return m.balanceRunner(p.mp, argv), nil
}

func (m *Manager) balanceRunner(mp string, argv []string) jobs.Runner {
	every := m.PollEvery
	if every <= 0 {
		every = 15 * time.Second
	}
	exec := m.Exec
	if exec == nil {
		exec = func(a ...string) jobs.Runner { return jobs.Exec("", sysexec.Env, a...) }
	}
	return func(ctx context.Context, emit func(string)) error {
		m.cancelled.Store(false)
		emit("##step 1/1: balance")
		stop := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			t := time.NewTicker(every)
			defer t.Stop()
			last := ""
			for {
				select {
				case <-stop:
					return
				case <-ctx.Done():
					return
				case <-t.C:
					cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
					out, _ := m.run(cctx, "", "btrfs", "balance", "status", mp)
					cancel()
					b := ParseBalance(out)
					if !b.Running || b.Total == 0 {
						continue
					}
					line := fmt.Sprintf("balance: %d of about %d chunks (%.0f %%)", b.Done, b.Total, b.Percent)
					if line != last {
						last = line
						emit(fmt.Sprintf("##progress %.1f", b.Percent))
						emit(line)
					}
				}
			}
		}()
		err := exec(argv...)(ctx, emit)
		close(stop)
		wg.Wait()
		if m.cancelled.Load() {
			return errors.New("cancelled by an administrator; the volume is consistent, start the conversion again to continue")
		}
		if err != nil {
			return err
		}
		// verify the result: both chunk types must be mirrored now
		out, derr := m.run(ctx, "", "btrfs", "filesystem", "df", "-b", mp)
		if derr != nil {
			return fmt.Errorf("balance finished, but the profiles could not be checked: %w", derr)
		}
		for _, l := range strings.Split(out, "\n") {
			emit(l)
		}
		pr := ParseFSDf(out)
		if !AllMirrored(pr.Data) || !AllMirrored(pr.Metadata) {
			return fmt.Errorf("balance finished, but the profiles are not RAID1: data %v, metadata %v", pr.Data, pr.Metadata)
		}
		emit("##progress 100")
		return nil
	}
}

// Cancel asks the kernel to stop a running or paused balance. The volume
// stays consistent; chunks already converted stay converted.
func (m *Manager) Cancel(ctx context.Context) error {
	if err := m.enabled(); err != nil {
		return err
	}
	if m.cancelOp(ctx) {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	mp, err := m.resolveMount()
	if err != nil {
		return err
	}
	out, _ := m.run(ctx, "", "btrfs", "balance", "status", mp)
	b := ParseBalance(out)
	if !b.Running && !b.Paused {
		return model.Errorf(model.KindConflict, "no balance is running")
	}
	m.cancelled.Store(true)
	if _, err := m.run(ctx, "", "btrfs", "balance", "cancel", mp); err != nil {
		m.cancelled.Store(false)
		return err
	}
	return nil
}
