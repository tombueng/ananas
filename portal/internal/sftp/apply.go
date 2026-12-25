package sftp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"nasportal/internal/jobs"
	"nasportal/internal/model"
)

func ownerOf(st os.FileInfo) (int, bool) {
	if sys, ok := st.Sys().(*syscall.Stat_t); ok {
		return int(sys.Uid), true
	}
	return 0, false
}

// Prepare checks a request against the confirmation and returns the runner of the job. The confirmation is the
// title of the plan: it must be the one the caller was shown.
func (s *Service) Prepare(ctx context.Context, r Request, confirm, user string) (Plan, jobs.Runner, error) {
	if r.Action == ActTest {
		return Plan{}, nil, model.Errorf(model.KindInvalid, "a connection check changes nothing: use the plan")
	}
	p := s.plan(ctx, r)
	if err := p.Plan.Err(); err != nil {
		return p.Plan, nil, err
	}
	if !p.Plan.OK {
		return p.Plan, nil, model.Errorf(model.KindInvalid, "nothing to do")
	}
	if confirm != p.Plan.Confirm {
		return p.Plan, nil, model.Errorf(model.KindInvalid, "the confirmation does not match the change (%q)", p.Plan.Confirm)
	}
	return p.Plan, func(ctx context.Context, emit func(string)) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		q := s.plan(ctx, r)
		if err := q.Plan.Err(); err != nil {
			return err
		}
		if q.Plan.Confirm != confirm {
			return model.Errorf(model.KindConflict, "the situation changed since the check: %s", q.Plan.Confirm)
		}
		return s.run(ctx, emit, q, user)
	}, nil
}

// unitInfo reads the state of the second sshd.
func (s *Service) unitInfo(ctx context.Context) ServiceInfo {
	info := ServiceInfo{Active: "unknown"}
	if _, err := os.Stat(s.p("/" + unitFile)); err == nil {
		info.Installed = true
	}
	if s.Run == nil {
		return info
	}
	out, err := s.Run(ctx, "", "systemctl", "show", UnitName, "-p", "ActiveState", "-p", "UnitFileState", "-p", "LoadState")
	if err != nil {
		return info
	}
	for _, l := range strings.Split(out, "\n") {
		k, v, _ := strings.Cut(strings.TrimSpace(l), "=")
		switch k {
		case "ActiveState":
			info.Active = v
		case "UnitFileState":
			info.Enabled = v == "enabled"
		}
	}
	return info
}

func (s *Service) active(ctx context.Context) bool { return s.unitInfo(ctx).Active == "active" }

// ensureTree creates the chroot folders and the mount points: root-owned, not writable by others. The folder of
// an account and every mount point is created here and nowhere else, so nobody but the system can ever put a
// link or a file there.
func (s *Service) ensureTree(w wanted, owner int) error {
	own := func(path string) error {
		full := s.p(path)
		st, err := os.Lstat(full)
		if os.IsNotExist(err) {
			if err := os.Mkdir(full, 0o755); err != nil {
				return err
			}
			if os.Getuid() == 0 || owner != os.Getuid() {
				if err := os.Lchown(full, owner, owner); err != nil && os.Getuid() == 0 {
					return err
				}
			}
			return os.Chmod(full, 0o755)
		}
		if err != nil {
			return err
		}
		if st.Mode()&os.ModeSymlink != 0 || !st.IsDir() {
			return fmt.Errorf("%s exists and is not a plain folder", path)
		}
		// ours: tighten what is too open
		if st.Mode().Perm() != 0o755 {
			if err := os.Chmod(full, 0o755); err != nil {
				return err
			}
		}
		if uid, ok := ownerOf(st); ok && uid != owner && os.Getuid() == 0 {
			if err := os.Lchown(full, owner, owner); err != nil {
				return err
			}
		}
		return nil
	}
	base := "/" + chrootBase
	if err := os.MkdirAll(s.p(filepath.Dir(base)), 0o755); err != nil {
		return err
	}
	if err := own(base); err != nil {
		return err
	}
	for _, c := range w.chroots {
		if err := own(c); err != nil {
			return err
		}
	}
	for _, d := range w.dirs {
		if err := own(d); err != nil {
			return err
		}
	}
	// the chain up to the chroot must be root's and closed for others (sshd checks it as well)
	for _, c := range w.chroots {
		for d := c; d != "/" && d != "."; d = filepath.Dir(d) {
			if d == "/srv" || d == "/" {
				break
			}
			if err := s.checkDir(d); err != nil {
				return err
			}
		}
	}
	return nil
}

// pruneTree removes mount points and folders that are not used any more. Only empty folders are removed (rmdir),
// never a tree.
func (s *Service) pruneTree(w wanted, emit func(string)) {
	keep := map[string]bool{}
	for _, d := range w.dirs {
		keep[d] = true
	}
	chroots := map[string]bool{}
	for _, c := range w.chroots {
		chroots[c] = true
	}
	es, err := os.ReadDir(s.p("/" + chrootBase))
	if err != nil {
		return
	}
	for _, e := range es {
		if !e.IsDir() {
			continue
		}
		c := "/" + chrootBase + "/" + e.Name()
		sub, _ := os.ReadDir(s.p(c))
		for _, m := range sub {
			if m.IsDir() && !keep[c+"/"+m.Name()] {
				_ = os.Remove(s.p(c + "/" + m.Name()))
			}
		}
		if !chroots[c] {
			if err := os.Remove(s.p(c)); err == nil {
				emit("removed folder " + c)
			}
		}
	}
}

func (s *Service) ensureHostKey(ctx context.Context, emit func(string)) error {
	if _, err := os.Stat(s.p("/" + hostKey)); err == nil {
		return nil
	}
	if err := os.MkdirAll(s.p("/"+confDir), 0o755); err != nil {
		return err
	}
	emit("creating the host key of the SFTP server")
	if _, err := s.Run(ctx, "", "ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", "ananas-sftp", "-f", s.p("/"+hostKey)); err != nil {
		return err
	}
	return nil
}

// restoreFiles puts old contents back.
func (s *Service) restoreFiles(files map[string]*string, state *string) error {
	var first error
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		if err := s.putFile(p, files[p], 0o644); err != nil && first == nil {
			first = err
		}
	}
	if s.hasStateDir() {
		var err error
		if state == nil {
			err = os.Remove(s.statePath())
			if os.IsNotExist(err) {
				err = nil
			}
		} else {
			err = writeAtomic(s.statePath(), []byte(*state), 0o600)
		}
		if err != nil && first == nil {
			first = err
		}
	}
	return first
}

// settle brings the service into the wanted state after files changed.
func (s *Service) settle(ctx context.Context, emit func(string), wantRun, wasActive, restart, reload, unitChanged bool) error {
	if unitChanged {
		emit("systemctl daemon-reload")
		if _, err := s.Run(ctx, "", "systemctl", "daemon-reload"); err != nil {
			return err
		}
	}
	switch {
	case wantRun && !wasActive:
		emit("starting " + UnitName)
		if _, err := s.Run(ctx, "", "systemctl", "enable", "--now", UnitName); err != nil {
			return err
		}
	case wantRun && restart:
		emit("restarting " + UnitName + " (open sessions end)")
		if _, err := s.Run(ctx, "", "systemctl", "restart", UnitName); err != nil {
			return err
		}
	case wantRun && reload:
		emit("reloading " + UnitName)
		if _, err := s.Run(ctx, "", "systemctl", "reload", UnitName); err != nil {
			return err
		}
	case !wantRun && (wasActive || s.unitInfo(ctx).Enabled):
		emit("stopping " + UnitName)
		if _, err := s.Run(ctx, "", "systemctl", "disable", "--now", UnitName); err != nil {
			return err
		}
	}
	if wantRun {
		if st := s.unitInfo(ctx).Active; st != "active" {
			return fmt.Errorf("%s is %s after the change", UnitName, st)
		}
	}
	return nil
}

func (s *Service) run(ctx context.Context, emit func(string), p planned, user string) error {
	w := p.want
	wasActive := s.active(ctx)
	steps := 3
	step := func(i int, what string) { emit(fmt.Sprintf("##step %d/%d: %s", i, steps, what)) }

	// 1. everything that can fail without changing the running service: host key, folders, the new configuration checked
	step(1, "check")
	confPath := "/" + confFile
	tmpConf := confPath + ".new"
	if c := w.files[confPath]; c != nil {
		if err := s.ensureHostKey(ctx, emit); err != nil {
			return fmt.Errorf("host key: %w", err)
		}
		if err := writeAtomic(s.p(tmpConf), []byte(*c), 0o644); err != nil {
			return err
		}
		out, err := s.Run(ctx, "", "sshd", "-t", "-f", s.p(tmpConf))
		_ = os.Remove(s.p(tmpConf))
		if err != nil {
			return fmt.Errorf("the new configuration is not valid, nothing was changed: %s", firstLine(out, err))
		}
		emit("sshd -t: the new configuration is valid")
	}
	if err := s.ensureTree(w, s.Owner); err != nil {
		return fmt.Errorf("folders for the accounts: %w", err)
	}

	// 2. keep the old state, then replace the files
	step(2, "files")
	sn := Snapshot{Time: s.now().Unix(), User: user, Title: p.Plan.Title, Files: map[string]*string{}, WasActive: wasActive}
	for path := range w.files {
		sn.Files[path] = s.readOld(path)
	}
	oldState := s.readState()
	if s.hasStateDir() {
		sn.Files["state"] = oldState
	}
	if err := s.saveSnapshot(sn); err != nil {
		return fmt.Errorf("could not keep the previous state: %w", err)
	}
	paths := make([]string, 0, len(w.files))
	for path := range w.files {
		paths = append(paths, path)
	}
	// keys first, then the configuration and the unit
	sort.Slice(paths, func(i, j int) bool {
		return rank(paths[i]) < rank(paths[j]) || rank(paths[i]) == rank(paths[j]) && paths[i] < paths[j]
	})
	rollback := func(cause error) error {
		emit("error: " + cause.Error() + " - putting the previous files back")
		rest := map[string]*string{}
		for k, v := range sn.Files {
			if k != "state" {
				rest[k] = v
			}
		}
		if err := s.restoreFiles(rest, oldState); err != nil {
			emit("could not restore everything: " + err.Error())
		}
		_, _ = s.Run(ctx, "", "systemctl", "daemon-reload")
		if wasActive {
			if _, err := s.Run(ctx, "", "systemctl", "restart", UnitName); err != nil {
				emit("could not restart the previous service: " + err.Error())
			}
		} else {
			_, _ = s.Run(ctx, "", "systemctl", "disable", "--now", UnitName)
		}
		_ = os.Remove(s.snapshotPath())
		return cause
	}
	for _, path := range paths {
		emit("write " + path)
		if err := s.putFile(path, w.files[path], 0o644); err != nil {
			return rollback(err)
		}
	}
	if s.hasStateDir() {
		if err := writeAtomic(s.statePath(), marshalState(p.state), 0o600); err != nil {
			return rollback(err)
		}
	}
	s.pruneTree(w, emit)

	// 3. the service
	step(3, "service")
	if err := s.settle(ctx, emit, p.wantRun, wasActive, p.restart, p.confNew, p.unitNew); err != nil {
		return rollback(err)
	}
	emit("##progress 100")
	emit("done: " + p.Plan.Title)
	return nil
}

func rank(path string) int {
	switch {
	case strings.HasSuffix(path, "/sshd_config"):
		return 2
	case strings.HasSuffix(path, ".service"):
		return 3
	}
	return 1
}

func firstLine(out string, err error) string {
	l := strings.TrimSpace(strings.SplitN(out, "\n", 2)[0])
	if l == "" {
		return err.Error()
	}
	return l
}

func (s *Service) readState() *string {
	if !s.hasStateDir() {
		return nil
	}
	b, err := os.ReadFile(s.statePath())
	if err != nil {
		return nil
	}
	c := string(b)
	return &c
}

// PrepareRevert returns the runner that restores the state before the last change. The confirmation is the title of
// that change.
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
		wasActive := s.active(ctx)
		emit("##step 1/2: files")
		files := map[string]*string{}
		var state *string
		for k, v := range sn.Files {
			if k == "state" {
				state = v
				continue
			}
			files[k] = v
			emit("restore " + k)
		}
		// the old configuration must still be valid before it replaces the current one
		if c := files["/"+confFile]; c != nil {
			if err := s.ensureHostKey(ctx, emit); err != nil {
				return err
			}
			tmp := "/" + confFile + ".new"
			if err := writeAtomic(s.p(tmp), []byte(*c), 0o644); err != nil {
				return err
			}
			out, err := s.Run(ctx, "", "sshd", "-t", "-f", s.p(tmp))
			_ = os.Remove(s.p(tmp))
			if err != nil {
				return fmt.Errorf("the previous configuration is not valid any more, nothing was changed: %s", firstLine(out, err))
			}
		}
		if err := s.restoreFiles(files, state); err != nil {
			return err
		}
		e, err := s.env()
		if err != nil {
			return err
		}
		st := s.loadState()
		w, err := s.compute(st, e)
		if err != nil {
			return err
		}
		if err := s.ensureTree(w, s.Owner); err != nil {
			return err
		}
		s.pruneTree(w, emit)
		emit("##step 2/2: service")
		wantRun := st.ServiceOn && len(w.eff) > 0
		if err := s.settle(ctx, emit, wantRun, wasActive, true, true, true); err != nil {
			return err
		}
		_ = os.Remove(s.snapshotPath())
		emit("##progress 100")
		emit("done: undo: " + sn.Title)
		return nil
	}, nil
}
