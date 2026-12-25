package memory

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"syscall"

	"nasportal/internal/jobs"
	"nasportal/internal/model"
)

func osStatfs(path string) (uint64, uint64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, 0, err
	}
	bs := uint64(st.Bsize)
	return uint64(st.Bavail) * bs, uint64(st.Blocks) * bs, nil
}

// Prepare checks a request against the confirmation and returns the runner of the job. The
// confirmation is the title of the plan: it must be the one the caller was shown.
func (s *Service) Prepare(ctx context.Context, req Request, confirm, user string) (Plan, jobs.Runner, error) {
	p := s.Plan(ctx, req)
	if err := p.Err(); err != nil {
		return p, nil, err
	}
	if !p.OK {
		return p, nil, model.Errorf(model.KindInvalid, "nothing to do")
	}
	if confirm != p.Confirm {
		return p, nil, model.Errorf(model.KindInvalid, "the confirmation does not match the change (%q)", p.Confirm)
	}
	return p, func(ctx context.Context, emit func(string)) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		p, acts, sn := s.plan(ctx, req)
		if err := p.Err(); err != nil {
			return err
		}
		if p.Confirm != confirm {
			return model.Errorf(model.KindConflict, "the situation changed since the check: %s", p.Confirm)
		}
		sn.Time, sn.User, sn.Title = s.now().Unix(), user, p.Title
		if err := s.saveSnapshot(sn); err != nil {
			return fmt.Errorf("could not keep the previous state: %w", err)
		}
		for i, a := range acts {
			if err := ctx.Err(); err != nil {
				return err
			}
			emit(fmt.Sprintf("##step %d/%d: %s", i+1, len(acts), a.title))
			if err := a.run(ctx, emit); err != nil {
				return fmt.Errorf("%s: %w", a.title, err)
			}
		}
		emit("##progress 100")
		emit("done: " + p.Title)
		return nil
	}, nil
}

// ---------------------------------------------------------------- sysctl

type sysChange struct {
	key   string
	to    int64
	reset bool
}

func (s *Service) applySysctl(ctx context.Context, emit func(string), chg []sysChange) error {
	orig := s.loadOriginals()
	pers := s.persisted()
	set := map[string]int64{}
	var drops []string
	for _, c := range chg {
		if c.reset {
			drops = append(drops, c.key)
			delete(orig, c.key)
			continue
		}
		if _, has := pers[c.key]; !has {
			if _, h := orig[c.key]; !h {
				if cur, ok := s.readInt(sysctlPath(c.key)); ok {
					orig[c.key] = strconv.FormatInt(cur, 10)
				}
			}
		}
		set[c.key] = c.to
	}
	old, _ := os.ReadFile(s.p(memSysctl))
	content := string(old)
	if len(set) > 0 && strings.TrimSpace(content) == "" {
		content = memSysctlHeader
	}
	content = setConfLines(content, set)
	content = dropConfLines(content, drops...)
	if onlyComments(content) {
		content = ""
	}
	if err := s.putFile(memSysctl, content); err != nil {
		return err
	}
	// vm.swappiness lives in the older file of the swap set-up: the entry there is replaced
	for _, c := range chg {
		if c.key == "vm.swappiness" {
			if b, err := os.ReadFile(s.p(swapSysctl)); err == nil && strings.Contains(string(b), "vm.swappiness") {
				if err := s.putFile(swapSysctl, dropConfLines(string(b), "vm.swappiness")); err != nil {
					return err
				}
			}
		}
	}
	if err := s.saveOriginals(orig); err != nil {
		return err
	}
	for _, c := range chg {
		val := c.to
		emit(fmt.Sprintf("sysctl -w %s=%d", c.key, val))
		if _, err := s.priv()(ctx, "", "sysctl", "-w", c.key+"="+strconv.FormatInt(val, 10)); err != nil {
			return err
		}
	}
	return nil
}

// ---------------------------------------------------------------- scheduler

func (s *Service) applySched(ctx context.Context, emit func(string), chg []schedChange) error {
	rules := s.parseRules()
	orig := s.loadOriginals()
	for _, c := range chg {
		cur, _ := s.read("sys/block/" + c.dev + "/queue/scheduler")
		curName := ""
		for _, w := range strings.Fields(cur) {
			if strings.HasPrefix(w, "[") && strings.HasSuffix(w, "]") {
				curName = w[1 : len(w)-1]
			}
		}
		if c.reset {
			delete(rules, c.dev)
			delete(orig, "sched:"+c.dev)
			continue
		}
		if _, has := rules[c.dev]; !has {
			if _, h := orig["sched:"+c.dev]; !h && curName != "" {
				orig["sched:"+c.dev] = curName
			}
		}
		rules[c.dev] = c.to
	}
	if err := s.putFile(udevRules, renderRules(rules)); err != nil {
		return err
	}
	if err := s.saveOriginals(orig); err != nil {
		return err
	}
	for _, c := range chg {
		if c.to == "" {
			emit(c.dev + ": the rule is removed; the scheduler stays as it is until the next start")
			continue
		}
		emit(fmt.Sprintf("%s: scheduler %s", c.dev, c.to))
		if _, err := s.priv()(ctx, c.to+"\n", "tee", s.p("sys/block/"+c.dev+"/queue/scheduler")); err != nil {
			return err
		}
	}
	return nil
}

// ---------------------------------------------------------------- zram

const zramHeader = "# Managed by the nasportal page Settings > Memory. The file as it was is kept as zram-generator.conf.vor-ananas.\n"

// editZramConf sets (or removes) the [zram0] section and keeps everything else.
func editZramConf(content string, off bool, expr, algo string) string {
	var lines []string
	if strings.TrimSpace(content) != "" {
		lines = strings.Split(strings.TrimRight(content, "\n"), "\n")
	}
	start, end := -1, len(lines)
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") {
			if t == "[zram0]" {
				start = i
			} else if start >= 0 && end == len(lines) {
				end = i
			}
		}
	}
	var sec []string
	if !off {
		sec = []string{"[zram0]"}
		seen := map[string]bool{}
		if start >= 0 {
			for _, l := range lines[start+1 : end] {
				k, _, ok := strings.Cut(strings.TrimSpace(l), "=")
				k = strings.TrimSpace(k)
				switch {
				case ok && k == "zram-size" && expr != "":
					sec = append(sec, "zram-size = "+expr)
					seen[k] = true
				case ok && k == "compression-algorithm" && algo != "":
					sec = append(sec, "compression-algorithm = "+algo)
					seen[k] = true
				default:
					if strings.TrimSpace(l) != "" {
						sec = append(sec, l)
					}
				}
			}
		}
		if !seen["zram-size"] && expr != "" {
			sec = append(sec, "zram-size = "+expr)
		}
		if !seen["compression-algorithm"] && algo != "" {
			sec = append(sec, "compression-algorithm = "+algo)
		}
	}
	var out []string
	if start >= 0 {
		out = append(out, lines[:start]...)
		out = append(out, sec...)
		if end < len(lines) {
			out = append(out, "")
			out = append(out, lines[end:]...)
		}
	} else {
		out = append(out, lines...)
		if len(sec) > 0 {
			if len(out) > 0 {
				out = append(out, "")
			}
			out = append(out, sec...)
		}
	}
	res := strings.Join(out, "\n")
	if !strings.HasPrefix(res, "# Managed by the nasportal") {
		res = zramHeader + strings.TrimLeft(res, "\n")
	}
	return strings.TrimRight(res, "\n") + "\n"
}

func (s *Service) applyZram(ctx context.Context, emit func(string), _ ZramChange, expr, algo string, off bool) error {
	old, _ := os.ReadFile(s.p(zramConf))
	s.backupOnce(zramConf, zramBackup)
	// check before anything is written: the data of the device must fit into RAM
	if err := s.zramRoom(); err != nil {
		return err
	}
	if err := s.putFile(zramConf, editZramConf(string(old), off, expr, algo)); err != nil {
		return err
	}
	return s.zramReload(ctx, emit, !off)
}

func (s *Service) zramRoom() error {
	ram := s.meminfo()
	z := s.zram(s.swaps(), ram)
	if z.Active && ram.Available < z.Orig+roomReserveMiB*MiB {
		return model.Errorf(model.KindConflict, "not enough free RAM to empty zram (%d MiB in use, %d MiB available)", z.Orig/MiB, ram.Available/MiB)
	}
	return nil
}

// zramReload empties the device, lets the generator read the file again and starts it (or stops it).
func (s *Service) zramReload(ctx context.Context, emit func(string), want bool) error {
	if err := s.zramRoom(); err != nil {
		return err
	}
	z := s.zram(s.swaps(), s.meminfo())
	if z.Active {
		emit("swapoff /dev/zram0")
		if _, err := s.priv()(ctx, "", "swapoff", "/dev/zram0"); err != nil {
			return err
		}
	}
	if _, err := s.Run(ctx, "", "systemctl", "daemon-reload"); err != nil {
		return err
	}
	if !want {
		emit("systemctl stop systemd-zram-setup@zram0.service")
		_, err := s.Run(ctx, "", "systemctl", "stop", "systemd-zram-setup@zram0.service")
		return err
	}
	emit("systemctl restart systemd-zram-setup@zram0.service")
	if _, err := s.Run(ctx, "", "systemctl", "restart", "systemd-zram-setup@zram0.service"); err != nil {
		return err
	}
	if _, err := s.Run(ctx, "", "systemctl", "start", "dev-zram0.swap"); err != nil {
		emit("note: dev-zram0.swap did not start (" + err.Error() + ")")
	}
	return nil
}

// ---------------------------------------------------------------- swap file

func (s *Service) applySwap(ctx context.Context, emit func(string), sizeMiB int, fstab bool) error {
	swaps := s.swaps()
	sf := s.swapFile(ctx, swaps)
	if !sf.Supported {
		return model.Errorf(model.KindUnavailable, "a swap file is not possible here (file system %q)", sf.FS)
	}
	dir, rel := swapLayout(sf.FS)
	abs := s.p(rel)
	ram := s.meminfo()
	// swapoff moves the used pages into RAM or other swap: check again right before
	offCheck := func() error {
		if !(sf.Exists && sf.Active) {
			return nil
		}
		var others uint64
		for _, d := range swaps {
			if d.Name != sf.Path && d.Kind != "zram" && d.Size > d.Used {
				others += d.Size - d.Used
			}
		}
		if sf.Used+roomReserveMiB*MiB > ram.Available+others {
			return model.Errorf(model.KindConflict, "the swap in use (%d MiB) does not fit into free RAM (%d MiB) and other swap", sf.Used/MiB, ram.Available/MiB)
		}
		return nil
	}
	if err := offCheck(); err != nil {
		return err
	}
	if sizeMiB == 0 {
		if sf.Active {
			emit("swapoff " + abs)
			if _, err := s.priv()(ctx, "", "swapoff", abs); err != nil {
				return err
			}
		}
		if err := os.Remove(abs); err != nil && !os.IsNotExist(err) {
			return err
		}
		if fstab {
			return s.fstabUpdate(sf.Path, false)
		}
		return nil
	}
	need := uint64(sizeMiB) * MiB
	if sf.Free < need+sf.Reserve {
		return model.Errorf(model.KindConflict, "not enough free space: %d MiB needed, %d MiB free, %d MiB must stay free", need/MiB, sf.Free/MiB, sf.Reserve/MiB)
	}
	if dir != "" && !s.exists(dir) {
		emit("btrfs subvolume create " + s.p(dir))
		if _, err := s.Run(ctx, "", "btrfs", "subvolume", "create", s.p(dir)); err != nil {
			return err
		}
	}
	neu := abs + ".neu"
	_ = os.Remove(neu)
	size := strconv.Itoa(sizeMiB) + "M"
	emit(fmt.Sprintf("creating %s (%d MiB)", neu, sizeMiB))
	var err error
	if sf.FS == "btrfs" {
		_, err = s.Run(ctx, "", "btrfs", "filesystem", "mkswapfile", "--size", size, neu)
	} else {
		if _, err = s.Run(ctx, "", "fallocate", "-l", size, neu); err == nil {
			if err = os.Chmod(neu, 0o600); err == nil {
				_, err = s.Run(ctx, "", "mkswap", neu)
			}
		}
	}
	if err != nil {
		_ = os.Remove(neu)
		return err
	}
	// last point to stop: afterwards the old file is switched off
	if err := ctx.Err(); err != nil {
		_ = os.Remove(neu)
		return err
	}
	if sf.Active {
		emit("swapoff " + abs)
		if _, err := s.priv()(ctx, "", "swapoff", abs); err != nil {
			_ = os.Remove(neu)
			return err
		}
	}
	if err := os.Rename(neu, abs); err != nil {
		return err
	}
	emit("swapon " + abs)
	if _, err := s.priv()(ctx, "", "swapon", "-p", strconv.Itoa(swapPriority), abs); err != nil {
		return err
	}
	if fstab {
		return s.fstabUpdate(sf.Path, true)
	}
	return nil
}

// fstabUpdate sets or removes the own line; the first version of the file is kept as fstab.vor-ananas.
func (s *Service) fstabUpdate(path string, add bool) error {
	old, err := os.ReadFile(s.p(fstabFile))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	var neu string
	if add {
		neu = fstabSet(string(old), path)
	} else {
		neu = fstabDrop(string(old), path)
	}
	if neu == string(old) {
		return nil
	}
	s.backupOnce(fstabFile, fstabBackup)
	if neu == "" {
		neu = "\n"
	}
	return s.putFile(fstabFile, neu)
}

// ---------------------------------------------------------------- undo

// PrepareRevert returns the runner that restores the state before the last change. The
// confirmation is the title of that change.
func (s *Service) PrepareRevert(confirm string) (string, jobs.Runner, error) {
	sn, ok := s.loadSnapshot()
	if !ok {
		return "", nil, model.Errorf(model.KindNotFound, "there is no change to undo")
	}
	if confirm != sn.Title {
		return sn.Title, nil, model.Errorf(model.KindInvalid, "the confirmation does not match the change (%q)", sn.Title)
	}
	return sn.Title, func(ctx context.Context, emit func(string)) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		sn, ok := s.loadSnapshot()
		if !ok {
			return model.Errorf(model.KindNotFound, "there is no change to undo")
		}
		// the RAM check of zram comes first, before any file is touched
		if sn.Zram != nil {
			if err := s.zramRoom(); err != nil {
				return err
			}
		}
		emit("##step 1/3: files")
		rels := make([]string, 0, len(sn.Files))
		for r := range sn.Files {
			rels = append(rels, r)
		}
		sort.Strings(rels)
		for _, r := range rels {
			c := ""
			if sn.Files[r] != nil {
				c = *sn.Files[r]
			}
			emit("restore " + r)
			if err := s.putFile(r, c); err != nil {
				return err
			}
		}
		if len(sn.Originals) > 0 {
			orig := s.loadOriginals()
			for _, k := range sn.Originals {
				delete(orig, k)
			}
			if err := s.saveOriginals(orig); err != nil {
				return err
			}
		}
		emit("##step 2/3: kernel values")
		keys := make([]string, 0, len(sn.Sysctl))
		for k := range sn.Sysctl {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			emit(fmt.Sprintf("sysctl -w %s=%d", k, sn.Sysctl[k]))
			if _, err := s.priv()(ctx, "", "sysctl", "-w", k+"="+strconv.FormatInt(sn.Sysctl[k], 10)); err != nil {
				return err
			}
		}
		devs := make([]string, 0, len(sn.Sched))
		for d := range sn.Sched {
			devs = append(devs, d)
		}
		sort.Strings(devs)
		for _, d := range devs {
			if sn.Sched[d] == "" {
				continue
			}
			emit(d + ": scheduler " + sn.Sched[d])
			if _, err := s.priv()(ctx, sn.Sched[d]+"\n", "tee", s.p("sys/block/"+d+"/queue/scheduler")); err != nil {
				return err
			}
		}
		emit("##step 3/3: zram and swap file")
		if sn.Zram != nil {
			if err := s.zramReload(ctx, emit, sn.Zram.Active); err != nil {
				return err
			}
		}
		if sn.Swap != nil {
			if err := s.applySwap(ctx, emit, sn.Swap.SizeMiB, true); err != nil {
				return err
			}
		}
		_ = os.Remove(s.snapshotPath())
		emit("##progress 100")
		emit("undone: " + sn.Title)
		return nil
	}, nil
}
