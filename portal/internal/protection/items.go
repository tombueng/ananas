package protection

import (
	"path"
	"strings"
	"time"

	"nasportal/internal/model"
)

func (b *builder) isReplica(p string) bool {
	for _, r := range b.in.IncomingPaths {
		if within(p, path.Clean(r)) || within(path.Clean(r), p) {
			return true
		}
	}
	return false
}

func (b *builder) shares() {
	s := b.in.Shares
	if s == nil || !s.Available {
		return
	}
	for _, sh := range s.Shares {
		p := staticPath(sh.Path)
		if p == "" || !sh.Available {
			continue
		}
		it := b.newItem(KindShare, sh.Name, p, "/shares")
		mount := ""
		if sh.FS != nil {
			mount = sh.FS.Mount
		}
		b.fillLocalBtrfs(&it, p, mount)
		b.fillOffsite(&it, p)
		if b.isReplica(p) {
			it.Hints = addHint(it.Hints, hint("replica", LevelInfo))
		}
		b.add(it)
	}
}

func (b *builder) apps() {
	c := b.in.Catalog
	if c == nil || !c.Available {
		return
	}
	for _, a := range c.Apps {
		if !a.Installed {
			continue
		}
		dir := a.Dir
		if dir == "" {
			dir = path.Join(c.AppsDir, a.ID)
		}
		name := a.Name
		if name == "" {
			name = a.ID
		}
		it := b.newItem(KindApp, a.ID, dir, "/catalog")
		it.Name = name
		b.fillLocalBtrfs(&it, dir, "")
		b.fillOffsite(&it, dir)
		if a.Backup != nil && (a.Backup.DumpCommand != "" || a.Backup.DumpService != "" || a.Backup.DumpFile != "") {
			it.Dump = b.dump(a.Backup.LastDump, &it)
		}
		b.add(it)
	}
}

// sites: the folder of each website (<base>/<id> with www, data, logs). Read only: shows whether
// Btrfs snapshots and Kopia jobs cover it; a job reading only www or data counts as partial; logs are ignored.
func (b *builder) sites() {
	for _, s := range b.in.Sites {
		if s.Dir == "" {
			continue
		}
		dir := path.Clean(s.Dir)
		it := b.newItem(KindSite, s.ID, dir, "/hosting")
		if s.Name != "" {
			it.Name = s.Name
		}
		b.fillLocalBtrfs(&it, dir, "")
		b.fillOffsite(&it, dir)
		if s.Tenant != "" && s.Tenant != "system" {
			it.Hints = addHint(it.Hints, hint("site_tenant", LevelInfo, "tenant", s.Tenant))
		}
		if s.Databases > 0 {
			// the dumps (data/dumps) are inside the site folder and are saved with it; the live database files are not
			it.Hints = addHint(it.Hints, hint("site_databases", LevelInfo, "count", s.Databases))
		}
		b.add(it)
	}
}

func (b *builder) dump(d *model.CatalogDumpState, it *Item) *Dump {
	out := &Dump{State: StateWarn}
	if d == nil {
		it.Hints = addHint(it.Hints, hint("dump_never", LevelWarn))
		return out
	}
	out.SizeB, out.Error = d.Size, d.Error
	switch {
	case !d.OK && !d.Skipped:
		out.State = StateError
		out.LastSuccess = 0
		it.Hints = addHint(it.Hints, hint("dump_failed", LevelError, "error", d.Error, "time", d.Time))
	case d.Skipped:
		out.State = StateWarn
		out.LastSuccess = d.Time
		it.Hints = addHint(it.Hints, hint("dump_skipped", LevelWarn, "time", d.Time))
	default:
		out.State, out.LastSuccess = StateOK, d.Time
		out.AgeS = age(b.in.Now, d.Time)
		switch a := time.Duration(out.AgeS) * time.Second; {
		case a > b.in.Limits.DumpError:
			out.State = StateError
			it.Hints = addHint(it.Hints, hint("dump_old", LevelError, "age_s", out.AgeS))
		case a > b.in.Limits.DumpWarn:
			out.State = StateWarn
			it.Hints = addHint(it.Hints, hint("dump_old", LevelWarn, "age_s", out.AgeS))
		}
	}
	out.AgeS = age(b.in.Now, out.LastSuccess)
	return out
}

func (b *builder) vms() {
	v := b.in.VMs
	if v == nil || !v.Available {
		return
	}
	for _, vm := range v.VMs {
		it := b.newItem(KindVM, vm.Name, "", "/vms")
		info, haveInfo := b.in.VMSnaps[vm.Name]
		if t := it.target(TargetLocal); t != nil && b.targetConfigured(TargetLocal) && haveInfo {
			switch {
			case !info.Supported:
				it.Hints = addHint(it.Hints, hint("vm_unsupported", LevelWarn, "reason", info.Reason, "detail", info.ReasonDetail))
			case len(info.Snapshots) == 0:
				it.Hints = addHint(it.Hints, hint("vm_no_snapshot", LevelWarn))
			default:
				var newest int64
				for _, s := range info.Snapshots {
					if s.Created > newest {
						newest = s.Created
					}
				}
				t.Method, t.LastSuccess, t.State = "vm", newest, StateOK
				if time.Duration(age(b.in.Now, newest))*time.Second > b.in.Limits.VMSnapshotWarn {
					t.State = StateWarn
					it.Hints = addHint(it.Hints, hint("vm_snapshot_old", LevelWarn, "age_s", age(b.in.Now, newest)))
				}
			}
			if info.Supported && !info.Settings.AutoBeforeStop {
				it.Hints = addHint(it.Hints, hint("vm_auto_off", LevelInfo))
			}
		}
		// the disk path is not known here: a job that reads a folder named like the VM counts
		b.fillOffsiteByName(&it, vm.Name)
		b.add(it)
	}
}

// fillOffsiteByName treats a job folder whose last component contains the name as coverage.
func (b *builder) fillOffsiteByName(it *Item, name string) {
	ln := strings.ToLower(name)
	var folders []string
	for _, pj := range b.partner {
		for _, f := range pj.Folders {
			if strings.Contains(strings.ToLower(path.Base(f)), ln) {
				folders = append(folders, f)
			}
		}
	}
	for _, f := range cloudFolders(b) {
		if strings.Contains(strings.ToLower(path.Base(f)), ln) {
			folders = append(folders, f)
		}
	}
	if len(folders) == 0 {
		return
	}
	// reuse the normal matching with the folder itself as the path
	b.fillOffsite(it, normFolder(folders[0]))
}

func cloudFolders(b *builder) []string {
	if b.cloud == nil {
		return nil
	}
	return b.cloud.Folders
}

func (b *builder) config() {
	f := b.in.Files
	if f == nil {
		return
	}
	it := b.newItem(KindConfig, "config", ConfigDir, "/backup")
	if t := it.target(TargetLocal); t != nil && b.targetConfigured(TargetLocal) {
		c := f.Config
		switch {
		case c == nil || !c.Installed:
			it.Hints = addHint(it.Hints, hint("config_missing", LevelError))
		case c.LastOK == 0:
			t.Method, t.State = "archive", StateError
			it.Hints = addHint(it.Hints, hint("config_never", LevelError, "error", c.Error))
		default:
			t.Method, t.LastSuccess, t.State = "archive", c.LastOK, StateOK
			a := time.Duration(age(b.in.Now, c.LastOK)) * time.Second
			switch {
			case a > b.in.Limits.ConfigError:
				t.State = StateError
				it.Hints = addHint(it.Hints, hint("config_old", LevelError, "age_s", int64(a/time.Second)))
			case a > b.in.Limits.ConfigWarn:
				t.State = StateWarn
				it.Hints = addHint(it.Hints, hint("config_old", LevelWarn, "age_s", int64(a/time.Second)))
			case !c.OK:
				t.State = StateWarn
				it.Hints = addHint(it.Hints, hint("config_last_failed", LevelWarn, "error", c.Error))
			}
			if !c.Encrypted {
				it.Hints = addHint(it.Hints, hint("config_plain", LevelWarn))
				t.State = worse(t.State, StateWarn)
			}
		}
	}
	b.fillOffsite(&it, ConfigDir)
	b.add(it)
}

func (b *builder) clients() {
	c := b.in.Clients
	if c == nil || !c.Enabled || !c.RepoReady {
		return
	}
	for _, d := range c.Devices {
		if d.Locked {
			continue
		}
		it := b.newItem(KindPC, d.Name, "", "/client-backup")
		if t := it.target(TargetPC); t != nil {
			t.Method, t.LastSuccess = "pc", d.LastSnapshot
			switch {
			case d.LastSnapshot == 0:
				it.Hints = addHint(it.Hints, hint("pc_never", LevelError))
			case d.State == "stale":
				t.State = StateWarn
				if time.Duration(age(b.in.Now, d.LastSnapshot))*time.Second > b.in.Limits.PCError {
					t.State = StateError
				}
				it.Hints = addHint(it.Hints, hint("pc_stale", LevelWarn, "age_s", age(b.in.Now, d.LastSnapshot)))
			default:
				t.State = StateOK
			}
		}
		// the repository itself on the partner / in the cloud
		repo := b.in.ClientRepoDir
		if repo == "" {
			repo = c.RepoDir
		}
		if repo != "" {
			b.fillOffsite(&it, repo)
			pt, ct := it.target(TargetPartner), it.target(TargetCloud)
			if (pt == nil || pt.State == StateNone) && (ct == nil || ct.State == StateNone) && (len(b.partner) > 0 || b.cloud != nil) {
				it.Hints = addHint(it.Hints, hint("repo_not_replicated", LevelInfo))
			}
		}
		b.add(it)
	}
}
