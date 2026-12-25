package samba

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"nasportal/internal/fsx"
	"nasportal/internal/jobs"
	"nasportal/internal/model"
	"nasportal/internal/sysexec"
)

// Manager performs share changes (runs in the root helper).
type Manager struct {
	Lay       Layout
	BackupDir string
	Run       sysexec.Cmd
	// Testparm returns the effective configuration (testparm -s stdout).
	Testparm func(ctx context.Context, conf string) (string, error)
	// Exists reports whether a user ("user") or group ("group") exists.
	Exists func(kind, name string) bool
	Now    func() time.Time
	// ExportsDir is /etc/exports.d ("" = NFS switch refused).
	ExportsDir string
	// NFSInstalled reports whether nfs-kernel-server is installed.
	NFSInstalled func() bool
}

func NewManager(lay Layout, backupDir string, exists func(kind, name string) bool) *Manager {
	return &Manager{Lay: lay, BackupDir: backupDir, Run: sysexec.Run, Exists: exists, Now: time.Now,
		ExportsDir: "/etc/exports.d", NFSInstalled: NFSInstalled,
		Testparm: func(ctx context.Context, conf string) (string, error) {
			out, stderr, err := sysexec.Stdout(ctx, "testparm", "-s", conf)
			if err != nil {
				return "", fmt.Errorf("testparm: %s", strings.TrimSpace(stderr))
			}
			return out, nil
		}}
}

func (m *Manager) read(p string) ([]byte, error) { return os.ReadFile(p) }

func (m *Manager) conf() (Conf, []byte, error) {
	data, err := os.ReadFile(m.Lay.Conf)
	if err != nil {
		return Conf{}, nil, model.Errorf(model.KindUnavailable, "cannot read %s: %v", m.Lay.Conf, err)
	}
	c, err := Parse(data, os.ReadFile)
	return c, data, err
}

// Status describes whether shares can be managed.
func (m *Manager) Status() model.SambaManage {
	st := model.SambaManage{SharesDir: m.Lay.SharesDir, Volume: m.Lay.Volume, Managed: []string{}, Protected: []string{"home", "homes"}}
	data, err := os.ReadFile(m.Lay.Conf)
	if err != nil {
		st.Reason = err.Error()
		return st
	}
	st.Migrated = IsMigrated(data, m.Lay.Index)
	if st.Migrated {
		idx, _ := os.ReadFile(m.Lay.Index)
		for _, f := range IndexFiles(idx, m.Lay.SharesDir) {
			if b, err := os.ReadFile(filepath.Join(m.Lay.SharesDir, f)); err == nil {
				if c, err := Parse(b, nil); err == nil {
					for _, s := range c.Sections {
						st.Managed = append(st.Managed, s.Name)
					}
				}
			}
		}
		return st
	}
	if _, _, err := Split(data); err != nil {
		st.Reason = err.Error()
	} else if entries, err := os.ReadDir(m.Lay.SharesDir); err == nil && len(entries) > 0 {
		st.Reason = m.Lay.SharesDir + " is not empty"
	} else if _, err := os.Stat(m.Lay.Index); err == nil {
		st.Reason = m.Lay.Index + " already exists"
	} else {
		st.CanMigrate = true
	}
	return st
}

// Migrate splits smb.conf into one file per share. The effective
// configuration (testparm -s) must be identical before and after, otherwise
// everything is rolled back.
func (m *Manager) Migrate(ctx context.Context) error {
	st := m.Status()
	if st.Migrated {
		return model.Errorf(model.KindBusy, "already migrated")
	}
	if !st.CanMigrate {
		return model.Errorf(model.KindInvalid, "migration not possible: %s", st.Reason)
	}
	data, err := os.ReadFile(m.Lay.Conf)
	if err != nil {
		return err
	}
	before, err := m.Testparm(ctx, m.Lay.Conf)
	if err != nil {
		return model.Errorf(model.KindInvalid, "current configuration has errors, nothing changed: %v", err)
	}
	global, secs, err := Split(data)
	if err != nil {
		return err
	}
	bs, err := fsx.NewBackupSet(m.BackupDir, m.Now())
	if err != nil {
		return err
	}
	if _, err := bs.Save(m.Lay.Conf); err != nil {
		return err
	}
	createdDir := false
	if _, err := os.Stat(m.Lay.SharesDir); os.IsNotExist(err) {
		if err := os.MkdirAll(m.Lay.SharesDir, 0o755); err != nil {
			return err
		}
		createdDir = true
	}
	var written []string
	rollback := func(cause error) error {
		for _, f := range written {
			os.Remove(f)
		}
		os.Remove(m.Lay.Index)
		if createdDir {
			os.Remove(m.Lay.SharesDir)
		}
		if err := bs.Restore(m.Lay.Conf); err != nil {
			return fmt.Errorf("%v; RESTORE FAILED, backup in %s: %v", cause, bs.Dir, err)
		}
		return cause
	}
	var files []string
	for _, s := range secs {
		p := filepath.Join(m.Lay.SharesDir, s.File)
		if err := fsx.WriteFileAtomic(p, []byte(s.Text), 0o644); err != nil {
			return rollback(err)
		}
		written = append(written, p)
		files = append(files, s.File)
	}
	if err := fsx.WriteFileAtomic(m.Lay.Index, []byte(IndexText(m.Lay.SharesDir, files)), 0o644); err != nil {
		return rollback(err)
	}
	if err := fsx.WriteFileAtomic(m.Lay.Conf, []byte(GlobalWithInclude(global, m.Lay.Index)), 0o644); err != nil {
		return rollback(err)
	}
	after, err := m.Testparm(ctx, m.Lay.Conf)
	if err != nil {
		return rollback(model.Errorf(model.KindInternal, "testparm after migration failed, rolled back: %v", err))
	}
	// Samba lists the include lines of the share list as parameters in the preceding section
	// (testparm -s shows them); they have no effect at run time and do not count in the comparison.
	if withoutIncludes(after) != withoutIncludes(before) {
		return rollback(model.Errorf(model.KindInternal, "effective configuration would change, rolled back (backup %s)", bs.Dir))
	}
	return nil
}

func (m *Manager) requireMigrated() error {
	data, err := os.ReadFile(m.Lay.Conf)
	if err != nil {
		return err
	}
	if !IsMigrated(data, m.Lay.Index) {
		return model.Errorf(model.KindInvalid, "shares are not managed yet – run the migration first")
	}
	return nil
}

func (m *Manager) checkSpec(spec model.ShareSpec) error {
	if err := ValidValue(spec.Comment); err != nil {
		return err
	}
	if err := ValidTimeMachine(spec); err != nil {
		return err
	}
	if spec.NFS != nil && spec.NFS.Enabled {
		if err := ValidNFS(*spec.NFS); err != nil {
			return err
		}
	}
	if err := ValidUserList(spec.ValidUsers); err != nil {
		return err
	}
	for _, u := range spec.ValidUsers {
		name := strings.TrimLeft(u, "@+&")
		kind := "user"
		if name != u {
			kind = "group"
		}
		if m.Exists != nil && !m.Exists(kind, name) {
			return model.Errorf(model.KindInvalid, "%s %q does not exist", kind, name)
		}
	}
	return nil
}

func (m *Manager) checkACL(entries []model.ACLEntry) error {
	if err := ValidACL(entries); err != nil {
		return err
	}
	for _, e := range entries {
		if m.Exists != nil && !m.Exists(e.Type, e.Name) {
			return model.Errorf(model.KindInvalid, "%s %q does not exist", e.Type, e.Name)
		}
	}
	return nil
}

// managedFile returns the file of a managed share.
func (m *Manager) managedFile(name string) (string, error) {
	idx, err := os.ReadFile(m.Lay.Index)
	if err != nil {
		return "", err
	}
	for _, f := range IndexFiles(idx, m.Lay.SharesDir) {
		p := filepath.Join(m.Lay.SharesDir, f)
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		c, err := Parse(b, nil)
		if err != nil {
			continue
		}
		for _, s := range c.Sections {
			if s.Name == name {
				if len(c.Sections) != 1 {
					return "", model.Errorf(model.KindInvalid, "%s contains more than one share", p)
				}
				return p, nil
			}
		}
	}
	return "", model.Errorf(model.KindNotFound, "share %q is not managed by the portal", name)
}

// commit checks the new configuration and reloads Samba; on failure it
// restores the files from the backup set.
func (m *Manager) commit(ctx context.Context, bs *fsx.BackupSet, changed []string, created []string) error {
	if _, err := m.Testparm(ctx, m.Lay.Conf); err != nil {
		for _, f := range created {
			os.Remove(f)
		}
		for _, f := range changed {
			if err := bs.Restore(f); err != nil {
				return fmt.Errorf("configuration invalid AND restore failed (backup %s): %v", bs.Dir, err)
			}
		}
		return model.Errorf(model.KindInvalid, "Samba rejected the configuration, nothing changed: %v", err)
	}
	if _, err := m.Run(ctx, "", "smbcontrol", "all", "reload-config"); err != nil {
		return fmt.Errorf("configuration saved, but reload failed: %w", err)
	}
	return nil
}

func isBtrfs(path string) bool { return fsx.IsBtrfs(path) }

// IsSubvolume reports whether path is the root of a btrfs subvolume.
func IsSubvolume(path string) bool { return fsx.IsSubvolume(path) }

// Create adds a share: folder (btrfs subvolume), permissions, configuration.
func (m *Manager) Create(ctx context.Context, spec model.ShareSpec, acl []model.ACLEntry) error {
	if err := ValidShareName(spec.Name); err != nil {
		return err
	}
	if err := m.checkSpec(spec); err != nil {
		return err
	}
	if err := m.checkACL(acl); err != nil {
		return err
	}
	if err := m.requireMigrated(); err != nil {
		return err
	}
	c, _, err := m.conf()
	if err != nil {
		return err
	}
	for _, s := range c.Sections {
		if strings.EqualFold(s.Name, spec.Name) {
			return model.Errorf(model.KindInvalid, "share %q already exists", s.Name)
		}
	}
	file := filepath.Join(m.Lay.SharesDir, fileName(spec.Name)+".conf")
	if _, err := os.Stat(file); err == nil {
		return model.Errorf(model.KindInvalid, "%s already exists", file)
	}
	path := filepath.Join(m.Lay.Volume, spec.Name)
	created := false
	if fi, err := os.Lstat(path); err == nil {
		if !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
			return model.Errorf(model.KindInvalid, "%s exists and is not a folder", path)
		}
	} else {
		if isBtrfs(m.Lay.Volume) {
			if _, err := m.Run(ctx, "", "btrfs", "subvolume", "create", path); err != nil {
				return err
			}
		} else if err := os.Mkdir(path, 0o770); err != nil {
			return err
		}
		created = true
		if _, err := m.Run(ctx, "", "chown", "root:users", path); err != nil {
			return err
		}
		if _, err := m.Run(ctx, "", "chmod", "2770", path); err != nil {
			return err
		}
	}
	undoDir := func() {
		if !created {
			return
		}
		if IsSubvolume(path) {
			m.Run(ctx, "", "btrfs", "subvolume", "delete", path)
		} else {
			os.Remove(path)
		}
	}
	if len(acl) > 0 {
		if err := m.setRootACL(ctx, path, nil, acl); err != nil {
			undoDir()
			return err
		}
	}
	bs, err := fsx.NewBackupSet(m.BackupDir, m.Now())
	if err != nil {
		undoDir()
		return err
	}
	bs.Save(m.Lay.Index)
	text := NewSectionText(spec, path, c.Global, ShadowTemplate(c, spec.Name, m.Lay))
	if err := fsx.WriteFileAtomic(file, []byte(text), 0o644); err != nil {
		undoDir()
		return err
	}
	idx, _ := os.ReadFile(m.Lay.Index)
	files := append(IndexFiles(idx, m.Lay.SharesDir), filepath.Base(file))
	if err := fsx.WriteFileAtomic(m.Lay.Index, []byte(IndexText(m.Lay.SharesDir, files)), 0o644); err != nil {
		os.Remove(file)
		undoDir()
		return err
	}
	if err := m.commit(ctx, bs, []string{m.Lay.Index}, []string{file}); err != nil {
		undoDir()
		return err
	}
	if spec.NFS != nil && spec.NFS.Enabled {
		if _, err := m.applyNFS(ctx, spec.Name, path, spec.NFS); err != nil {
			// the share exists and works; only the export failed
			return fmt.Errorf("share created, but the NFS export failed: %w", err)
		}
	}
	return nil
}

// Update changes the managed parameters of an existing managed share.
func (m *Manager) Update(ctx context.Context, spec model.ShareSpec) error {
	if err := m.checkSpec(spec); err != nil {
		return err
	}
	if err := m.requireMigrated(); err != nil {
		return err
	}
	file, err := m.managedFile(spec.Name)
	if err != nil {
		return err
	}
	c, _, err := m.conf()
	if err != nil {
		return err
	}
	text, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	own, _ := Parse(text, nil)
	var sharePath string
	if spec.NFS != nil && (spec.NFS.Enabled || m.exportExists(spec.Name)) {
		if sharePath, err = m.exportPath(spec.Name); err != nil && spec.NFS.Enabled {
			return err
		}
	}
	bs, err := fsx.NewBackupSet(m.BackupDir, m.Now())
	if err != nil {
		return err
	}
	if _, err := bs.Save(file); err != nil {
		return err
	}
	// NFS first: it is the part that can be refused for outside reasons
	// (package missing); the Samba check below can still undo it.
	var undoNFS func()
	if spec.NFS != nil {
		if undoNFS, err = m.applyNFS(ctx, spec.Name, sharePath, spec.NFS); err != nil {
			return err
		}
	}
	out := ApplySpec(string(text), spec, own.Sections[0].Params, c.Global, ShadowTemplate(c, spec.Name, m.Lay))
	if err := fsx.WriteFileAtomic(file, []byte(out), 0o644); err != nil {
		if undoNFS != nil {
			undoNFS()
		}
		return err
	}
	if err := m.commit(ctx, bs, []string{file}, nil); err != nil {
		if undoNFS != nil && model.KindOf(err) == model.KindInvalid {
			undoNFS() // Samba refused: nothing changed, so the export stays as it was
		}
		return err
	}
	return nil
}

// exportPath returns the folder of a share if it may be exported: a fixed
// path inside the volume, an existing real folder (no symlink).
func (m *Manager) exportPath(name string) (string, error) {
	p, err := m.SharePath(name)
	if err != nil {
		return "", err
	}
	vol := filepath.Clean(m.Lay.Volume)
	if p == vol || !strings.HasPrefix(p, vol+"/") {
		return "", model.Errorf(model.KindInvalid, "NFS: %s is not inside %s", p, vol)
	}
	fi, err := os.Lstat(p)
	if err != nil || !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
		return "", model.Errorf(model.KindInvalid, "NFS: %s is not a folder", p)
	}
	return p, nil
}

func (m *Manager) exportExists(name string) bool {
	if m.ExportsDir == "" {
		return false
	}
	_, err := os.Stat(ExportFileName(m.ExportsDir, name))
	return err == nil
}

func (m *Manager) nfsInstalled() bool { return m.NFSInstalled != nil && m.NFSInstalled() }

// applyNFS writes (or removes) the exports file of a share and activates it
// with exportfs -ra. It returns a function that puts the previous state back.
func (m *Manager) applyNFS(ctx context.Context, name, path string, n *model.NFSSpec) (func(), error) {
	noop := func() {}
	if n == nil {
		return noop, nil
	}
	if m.ExportsDir == "" {
		return nil, model.Errorf(model.KindUnavailable, "NFS is switched off in the configuration (samba.exports_dir)")
	}
	file := ExportFileName(m.ExportsDir, name)
	old, oldErr := os.ReadFile(file)
	had := oldErr == nil
	// "a b" and "a_b" map to the same file name: never touch the export of another share
	if had {
		if tag, _, _ := strings.Cut(string(old), "\n"); strings.HasPrefix(tag, "# Managed by nasportal (share ") && tag != strings.TrimSuffix(fmt.Sprintf(exportTag, name), "\n") {
			if !n.Enabled {
				return noop, nil // not ours: leave it
			}
			return nil, model.Errorf(model.KindInvalid, "NFS: the export file %s belongs to another share (names that differ only in special characters collide)", filepath.Base(file))
		}
	}
	var text string
	if n.Enabled {
		if !m.nfsInstalled() {
			return nil, model.Errorf(model.KindUnavailable, "NFS: package nfs-kernel-server is not installed")
		}
		var err error
		if text, err = ExportText(name, path, *n); err != nil {
			return nil, err
		}
		if had && string(old) == text {
			return noop, nil
		}
	} else if !had {
		return noop, nil
	}
	reexport := func() error {
		if !m.nfsInstalled() {
			return nil
		}
		_, err := m.Run(ctx, "", "exportfs", "-ra")
		return err
	}
	restore := func() {
		if had {
			fsx.WriteFileAtomic(file, old, 0o644)
		} else {
			os.Remove(file)
		}
		reexport()
	}
	if n.Enabled {
		if err := os.MkdirAll(m.ExportsDir, 0o755); err != nil {
			return nil, err
		}
		if err := fsx.WriteFileAtomic(file, []byte(text), 0o644); err != nil {
			return nil, err
		}
	} else if err := os.Remove(file); err != nil {
		return nil, err
	}
	if err := reexport(); err != nil {
		restore()
		return nil, model.Errorf(model.KindInvalid, "exportfs refused the configuration, nothing changed: %v", err)
	}
	return restore, nil
}

// Preview renders what saving the spec would write, without writing.
func (m *Manager) Preview(spec model.ShareSpec) (model.SharePreview, error) {
	if err := m.checkSpec(spec); err != nil {
		return model.SharePreview{}, err
	}
	c, _, err := m.conf()
	if err != nil {
		return model.SharePreview{}, err
	}
	pv := model.SharePreview{Share: spec.Name}
	var sharePath string
	if file, err := m.managedFile(spec.Name); err == nil {
		text, err := os.ReadFile(file)
		if err != nil {
			return pv, err
		}
		own, _ := Parse(text, nil)
		pv.SMB = ApplySpec(string(text), spec, own.Sections[0].Params, c.Global, ShadowTemplate(c, spec.Name, m.Lay))
		sharePath = own.Sections[0].Params["path"]
	} else {
		if err := ValidShareName(spec.Name); err != nil {
			return pv, err
		}
		for _, s := range c.Sections {
			if strings.EqualFold(s.Name, spec.Name) {
				return pv, err // exists, but not managed by the portal
			}
		}
		sharePath = filepath.Join(m.Lay.Volume, spec.Name)
		pv.SMB = NewSectionText(spec, sharePath, c.Global, ShadowTemplate(c, spec.Name, m.Lay))
	}
	if spec.NFS != nil && spec.NFS.Enabled {
		pv.NFSMissing = !m.nfsInstalled()
		pv.NFSFile = ExportFileName(m.ExportsDir, spec.Name)
		if pv.NFS, err = ExportText(spec.Name, sharePath, *spec.NFS); err != nil {
			return pv, err
		}
	}
	return pv, nil
}

// Remove deletes the share from the configuration; the data stays.
func (m *Manager) Remove(ctx context.Context, name string) error {
	if ProtectedShares[strings.ToLower(name)] {
		return model.Errorf(model.KindDenied, "share %q cannot be removed", name)
	}
	if err := m.requireMigrated(); err != nil {
		return err
	}
	file, err := m.managedFile(name)
	if err != nil {
		return err
	}
	bs, err := fsx.NewBackupSet(m.BackupDir, m.Now())
	if err != nil {
		return err
	}
	bs.Save(file)
	bs.Save(m.Lay.Index)
	idx, _ := os.ReadFile(m.Lay.Index)
	var keep []string
	for _, f := range IndexFiles(idx, m.Lay.SharesDir) {
		if f != filepath.Base(file) {
			keep = append(keep, f)
		}
	}
	if err := fsx.WriteFileAtomic(m.Lay.Index, []byte(IndexText(m.Lay.SharesDir, keep)), 0o644); err != nil {
		return err
	}
	if err := os.Remove(file); err != nil {
		bs.Restore(m.Lay.Index)
		return err
	}
	if err := m.commit(ctx, bs, []string{m.Lay.Index, file}, nil); err != nil {
		return err
	}
	// an export of a removed share would keep the folder reachable
	if m.exportExists(name) {
		if _, err := m.applyNFS(ctx, name, "", &model.NFSSpec{}); err != nil {
			return fmt.Errorf("share removed, but the NFS export could not be removed: %w", err)
		}
	}
	return nil
}

// protectedFolders may never be deleted through the portal.
var protectedFolders = map[string]bool{"homes": true, "docker": true, "home": true}

// DataPathForDeletion checks that a share's folder may be deleted: no share
// uses it any more, it is a btrfs subvolume directly below the volume.
func (m *Manager) DataPathForDeletion(name, confirm string) (string, error) {
	if protectedFolders[strings.ToLower(name)] {
		return "", model.Errorf(model.KindDenied, "folder %q is protected", name)
	}
	if err := ValidShareName(name); err != nil {
		return "", err
	}
	if confirm != name {
		return "", model.Errorf(model.KindInvalid, "type the exact name to confirm")
	}
	c, _, err := m.conf()
	if err != nil {
		return "", err
	}
	path := filepath.Join(m.Lay.Volume, name)
	for _, s := range c.Sections {
		p := filepath.Clean(s.Params["path"])
		if strings.EqualFold(s.Name, name) || p == path || strings.HasPrefix(p, path+"/") || strings.HasPrefix(path, p+"/") {
			return "", model.Errorf(model.KindInvalid, "share %q still uses this folder – remove it first", s.Name)
		}
	}
	fi, err := os.Lstat(path)
	if err != nil {
		return "", model.Errorf(model.KindNotFound, "%s does not exist", path)
	}
	if !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
		return "", model.Errorf(model.KindInvalid, "%s is not a folder", path)
	}
	if !IsSubvolume(path) {
		return "", model.Errorf(model.KindInvalid, "%s is not a btrfs subvolume – delete it on the console", path)
	}
	return path, nil
}

// DeleteData removes the subvolume (fast: btrfs frees the space in the background).
func (m *Manager) DeleteData(ctx context.Context, name, confirm string) error {
	path, err := m.DataPathForDeletion(name, confirm)
	if err != nil {
		return err
	}
	_, err = m.Run(ctx, "", "btrfs", "subvolume", "delete", "--", path)
	return err
}

// SharePath returns the folder of a share (static part of path).
func (m *Manager) SharePath(name string) (string, error) {
	c, _, err := m.conf()
	if err != nil {
		return "", err
	}
	for _, s := range c.Sections {
		if s.Name == name {
			p := s.Params["path"]
			if p == "" || strings.Contains(p, "%") {
				return "", model.Errorf(model.KindInvalid, "share %q has no fixed folder", name)
			}
			return filepath.Clean(p), nil
		}
	}
	return "", model.Errorf(model.KindNotFound, "share %q does not exist", name)
}

// GetACL reads owner, mode and named ACL entries of the share folder.
func (m *Manager) GetACL(ctx context.Context, name string) (model.ShareACL, error) {
	path, err := m.SharePath(name)
	if err != nil {
		return model.ShareACL{}, err
	}
	fi, err := os.Stat(path)
	if err != nil {
		return model.ShareACL{}, model.Errorf(model.KindNotFound, "%s: %v", path, err)
	}
	out, err := m.Run(ctx, "", "getfacl", "-c", "-p", "--", path)
	if err != nil {
		return model.ShareACL{}, err
	}
	entries, def := ParseGetfacl(out)
	if entries == nil {
		entries = []model.ACLEntry{}
	}
	res := model.ShareACL{Path: path, Mode: fmt.Sprintf("%04o", fi.Mode().Perm()), Entries: entries, Default: def}
	if s, ok := fi.Sys().(*syscall.Stat_t); ok {
		res.Owner, res.Group = fmt.Sprint(s.Uid), fmt.Sprint(s.Gid)
	}
	return res, nil
}

func (m *Manager) setRootACL(ctx context.Context, path string, old, entries []model.ACLEntry) error {
	if rm := ACLRemoveSpec(old, entries, false); rm != "" {
		if _, err := m.Run(ctx, "", "setfacl", "-P", "-x", rm+","+ACLRemoveSpec(old, entries, true), "--", path); err != nil {
			return err
		}
	}
	if len(entries) > 0 {
		if _, err := m.Run(ctx, "", "setfacl", "-P", "-m", ACLSpec(entries, false)+","+ACLSpec(entries, true), "--", path); err != nil {
			return err
		}
	}
	return nil
}

// SetACL changes the share folder's permissions. With recursive=true it also
// returns a job runner that applies them to everything below.
func (m *Manager) SetACL(ctx context.Context, name string, entries []model.ACLEntry, recursive bool) (jobs.Runner, error) {
	if err := m.checkACL(entries); err != nil {
		return nil, err
	}
	cur, err := m.GetACL(ctx, name)
	if err != nil {
		return nil, err
	}
	if err := m.setRootACL(ctx, cur.Path, cur.Entries, entries); err != nil {
		return nil, err
	}
	if !recursive {
		return nil, nil
	}
	var steps []jobs.Runner
	for _, argv := range RecursiveACLCommands(cur.Path, cur.Entries, entries) {
		steps = append(steps, jobs.Exec("", sysexec.Env, argv...))
	}
	return jobs.Sequence(steps...), nil
}

// RecursiveACLCommands are the argument lists of the recursive ACL job.
// setfacl -P walks physically and skips symlink arguments, so a folder
// swapped for a symlink during the job is not followed.
func RecursiveACLCommands(path string, old, entries []model.ACLEntry) [][]string {
	var out [][]string
	if rm := ACLRemoveSpec(old, entries, false); rm != "" {
		out = append(out, []string{"setfacl", "-R", "-P", "-x", rm, "--", path},
			[]string{"find", path, "-xdev", "-type", "d", "-exec", "setfacl", "-P", "-x", ACLRemoveSpec(old, entries, true), "--", "{}", "+"})
	}
	if len(entries) > 0 {
		out = append(out, []string{"setfacl", "-R", "-P", "-m", ACLSpec(entries, false), "--", path},
			[]string{"find", path, "-xdev", "-type", "d", "-exec", "setfacl", "-P", "-m", ACLSpec(entries, true), "--", "{}", "+"})
	}
	return out
}

// ErrNotManaged is returned for shares that still live in smb.conf.
var ErrNotManaged = errors.New("share not managed")

// withoutIncludes removes "include = …" lines from a testparm output.
func withoutIncludes(conf string) string {
	var b strings.Builder
	for _, l := range strings.Split(conf, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "include = ") {
			continue
		}
		b.WriteString(l)
		b.WriteByte('\n')
	}
	return b.String()
}
