package hosting

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"nasportal/internal/fsx"
	"nasportal/internal/model"
	"nasportal/internal/tenant"
)

// Auth is what the Service needs to know about accounts and tenants.
type Auth interface {
	// IsSysadmin: the account is in an admin group of the device.
	IsSysadmin(user string) bool
	// Tenants returns the tenant state (memberships and limits).
	Tenants() (tenant.State, error)
}

// Host is the file system and identity side. The root helper uses OSHost; the
// demo source and tests use NoopHost or OSHost on a temporary folder.
type Host interface {
	// Identity returns the numeric user and group the containers of the site run as.
	// For a tenant it is the account and the tenant group t-<tenant>.
	Identity(tenantID, owner string) (uid, gid int, err error)
	// Prepare creates dir (root, 0755) with www, data, logs owned by uid:gid (0770) and
	// writes the starter files into www when it is empty.
	Prepare(dir string, uid, gid int, starter map[string][]byte) error
	// WriteConfig writes generated files into the root-owned folder dir.
	WriteConfig(dir string, files map[string]string) error
	// Remove deletes a site or configuration folder (only below the folders of the hosting).
	Remove(dir string) error
	// DiskUsage sums the file sizes below dir; partial is true when the time ran out.
	DiskUsage(ctx context.Context, dir string) (bytes int64, partial bool, err error)
	// PortFree says whether nothing listens on 127.0.0.1:port.
	PortFree(port int) bool
	// CheckFolder refuses a site folder whose www, data or logs is not a plain directory.
	CheckFolder(dir string) error
	// PrepareDir creates a root-owned folder tree for a service of the device (database data):
	// the parents with mode 0700, the last folder owned by uid:gid with mode mode. Links are refused.
	PrepareDir(dir string, uid, gid int, mode os.FileMode) error
	// WriteDump creates <dataDir>/dumps/<name> (owned by uid:gid, 0640) through fill and keeps only the newest
	// `keep` files that match prefix (a database name). The folder is opened without following links, so a
	// site owner cannot redirect the root helper out of the site's data folder.
	WriteDump(dataDir string, uid, gid int, prefix, name string, keep int, fill func(io.Writer) error) (string, error)
	// ListDumps lists <dataDir>/dumps (newest first); a missing folder is an empty list.
	ListDumps(dataDir string) ([]DumpFile, error)
}

// DumpFile is one database dump in the data folder of a site.
type DumpFile struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
	Time string `json:"time"` // RFC 3339
}

// OSHost works on the real file system; it must run as root to chown.
type OSHost struct {
	// Roots are the folders below which Remove may delete (hosting base, tenant base, state dir).
	Roots []string
	// MinUID refuses accounts below it (default 1000): containers never run as a system account.
	MinUID int
}

func (h OSHost) minUID() int {
	if h.MinUID > 0 {
		return h.MinUID
	}
	return 1000
}

func (h OSHost) Identity(tenantID, owner string) (int, int, error) {
	u, err := user.Lookup(owner)
	if err != nil {
		return 0, 0, model.Errorf(model.KindInvalid, "account %q does not exist on this device", owner)
	}
	uid, _ := strconv.Atoi(u.Uid)
	gid, _ := strconv.Atoi(u.Gid)
	if tenantID != "" && tenantID != System {
		g, err := user.LookupGroup(tenant.GroupName(tenantID))
		if err != nil {
			return 0, 0, model.Errorf(model.KindInvalid, "group %s does not exist", tenant.GroupName(tenantID))
		}
		gid, _ = strconv.Atoi(g.Gid)
	}
	if uid < h.minUID() || gid < 1 {
		return 0, 0, model.Errorf(model.KindInvalid, "account %q is a system account (uid %d); websites never run as one", owner, uid)
	}
	return uid, gid, nil
}

func (h OSHost) Prepare(dir string, uid, gid int, starter map[string][]byte) error {
	// Tenant members can replace entries of their tenant folder by links, so the
	// site folder is reached without following any link below the roots.
	d, err := fsx.OpenBeneath(h.Roots, dir, true, 0o755)
	if err != nil {
		return err
	}
	defer d.Close()
	var www *fsx.Dir
	for _, sub := range []string{"www", "data", "logs"} {
		sd, err := d.Sub(sub, true, 0o770)
		if err != nil {
			return fmt.Errorf("%s/%s is not a plain folder: %w", dir, sub, err)
		}
		err = sd.Chown(uid, gid)
		if err == nil {
			err = sd.Chmod(0o2770)
		}
		if err != nil {
			sd.Close()
			return err
		}
		if sub == "www" {
			www = sd
		} else {
			sd.Close()
		}
	}
	defer www.Close()
	if names, err := www.Names(); err == nil && len(names) == 0 {
		for name, b := range starter {
			if err := www.WriteNew(filepath.Base(name), b, 0o660, uid, gid); err != nil {
				return err
			}
		}
	}
	return nil
}

// noLinks refuses a path below the roots that has a link on the way (paths outside the roots are not checked).
func (h OSHost) noLinks(p string) error {
	if _, _, ok := fsx.SplitRoot(h.Roots, p); !ok {
		return nil
	}
	d, err := fsx.OpenBeneath(h.Roots, p, false, 0)
	if err != nil {
		return err
	}
	return d.Close()
}

func (h OSHost) CheckFolder(dir string) error {
	if err := h.noLinks(dir); err != nil {
		return model.Errorf(model.KindInvalid, "%s: %v", dir, err)
	}
	for _, sub := range []string{"www", "data", "logs"} {
		fi, err := os.Lstat(filepath.Join(dir, sub))
		if err != nil || !fi.IsDir() {
			return model.Errorf(model.KindInvalid, "%s/%s is missing or not a plain folder (a link is not accepted)", dir, sub)
		}
	}
	return nil
}

// SecretFile says whether a generated file holds secrets (passwords, keys): such files are written
// root-only (0600). That is every "*.env" file, every file whose name starts with "secret-" and the compose
// files ("compose-*.yaml"), which carry the environment variables of the site. Only the docker client of
// root reads the compose files; the containers never see them.
func SecretFile(name string) bool {
	return strings.HasSuffix(name, ".env") || strings.HasPrefix(name, "secret-") ||
		(strings.HasPrefix(name, "compose-") && strings.HasSuffix(name, ".yaml"))
}

func (h OSHost) WriteConfig(dir string, files map[string]string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for name, content := range files {
		if name != filepath.Base(name) || strings.HasPrefix(name, ".") {
			return fmt.Errorf("invalid config file name %q", name)
		}
		tmp, err := os.CreateTemp(dir, ".w-*")
		if err != nil {
			return err
		}
		if _, err := tmp.WriteString(content); err != nil {
			tmp.Close()
			os.Remove(tmp.Name())
			return err
		}
		mode := os.FileMode(0o644)
		if SecretFile(name) {
			mode = 0o600
		}
		if err := tmp.Chmod(mode); err != nil {
			tmp.Close()
			os.Remove(tmp.Name())
			return err
		}
		tmp.Close()
		if err := os.Rename(tmp.Name(), filepath.Join(dir, name)); err != nil {
			os.Remove(tmp.Name())
			return err
		}
	}
	return nil
}

func (h OSHost) Remove(dir string) error {
	dir = filepath.Clean(dir)
	if _, rel, ok := fsx.SplitRoot(h.Roots, dir); !ok || rel == "" {
		return model.Errorf(model.KindInvalid, "refusing to delete %s", dir)
	}
	// The parent is opened without following links, the last name is removed relative to it
	// (a link there is removed itself): a member cannot redirect the deletion by replacing
	// "sites" of the tenant folder with a link.
	parent, err := fsx.OpenBeneath(h.Roots, filepath.Dir(dir), false, 0)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	defer parent.Close()
	return parent.RemoveAll(filepath.Base(dir))
}

func (h OSHost) DiskUsage(ctx context.Context, dir string) (int64, bool, error) {
	var total int64
	deadline := time.Now().Add(2 * time.Second)
	partial := false
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			partial = true
			return fs.SkipAll
		}
		if !d.IsDir() {
			if fi, err := d.Info(); err == nil {
				total += fi.Size()
			}
		}
		return nil
	})
	return total, partial, err
}

func (h OSHost) PortFree(port int) bool {
	l, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		return false
	}
	l.Close()
	return true
}

// NoopHost touches no files: the demo source. Folder sizes are simulated.
type NoopHost struct{}

func (NoopHost) Identity(tenantID, owner string) (int, int, error) { return 2001, 2001, nil }
func (NoopHost) Prepare(string, int, int, map[string][]byte) error { return nil }
func (NoopHost) WriteConfig(string, map[string]string) error       { return nil }
func (NoopHost) Remove(string) error                               { return nil }
func (NoopHost) CheckFolder(string) error                          { return nil }
func (NoopHost) PrepareDir(string, int, int, os.FileMode) error    { return nil }
func (NoopHost) ListDumps(string) ([]DumpFile, error)              { return []DumpFile{}, nil }
func (NoopHost) WriteDump(dataDir string, _, _ int, _, name string, _ int, fill func(io.Writer) error) (string, error) {
	if err := fill(io.Discard); err != nil {
		return "", err
	}
	return dataDir + "/dumps/" + name, nil
}
func (NoopHost) PortFree(int) bool { return true }
func (NoopHost) DiskUsage(_ context.Context, dir string) (int64, bool, error) {
	return int64(fnv(dir)%180+12) << 20, false, nil
}

// Gateway is the vhost side (the existing app gateway).
type Gateway interface {
	// Available says whether nginx and a certificate exist.
	Available() (ok bool, why string)
	// Apply writes (or updates) the vhost of a site: hosts -> 127.0.0.1:port.
	Apply(ctx context.Context, s GatewaySite) error
	Remove(ctx context.Context, id string) error
	// Reserved are the host names other gateway services already use.
	Reserved() []string
	// Cert says whether a valid certificate covers the host.
	Cert(host string) CertStatus
	// Activity is the time of the last request of the site (unix seconds, 0 = unknown).
	Activity(id string) int64
}

// GatewaySite is what the gateway needs of a site.
type GatewaySite struct {
	ID     string // site ID; the gateway names it ws-<id>
	Name   string
	Hosts  []string
	Target string // 127.0.0.1:<port>
	Public bool
}

// CertStatus of a host name.
type CertStatus struct {
	OK      bool   `json:"ok"`
	Expires string `json:"expires,omitempty"` // RFC 3339
}

// ---------------- database data folders and dumps ----------------

func (h OSHost) PrepareDir(dir string, uid, gid int, mode os.FileMode) error {
	dir = filepath.Clean(dir)
	parent := filepath.Dir(dir)
	for _, p := range []string{parent, dir} {
		fi, err := os.Lstat(p)
		switch {
		case err == nil && !fi.IsDir():
			return fmt.Errorf("%s exists and is not a plain folder", p)
		case err != nil && !os.IsNotExist(err):
			return err
		case err != nil:
			if p == dir {
				if err := os.Mkdir(p, mode); err != nil {
					return err
				}
			} else if err := os.MkdirAll(p, 0o700); err != nil {
				return err
			}
		}
	}
	if err := os.Chown(dir, uid, gid); err != nil {
		return err
	}
	return os.Chmod(dir, mode)
}

func (h OSHost) WriteDump(dataDir string, uid, gid int, prefix, name string, keep int, fill func(io.Writer) error) (string, error) {
	if name != filepath.Base(name) || strings.HasPrefix(name, ".") || prefix == "" || !strings.HasPrefix(name, prefix+"-") {
		return "", fmt.Errorf("invalid dump name %q", name)
	}
	if err := checkPlainDir(dataDir); err != nil {
		return "", err
	}
	if err := h.noLinks(dataDir); err != nil {
		return "", err
	}
	root, err := os.OpenRoot(dataDir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	fi, err := root.Lstat("dumps")
	switch {
	case err == nil && !fi.IsDir():
		return "", fmt.Errorf("%s/dumps is not a plain folder (a link is not accepted)", dataDir)
	case err != nil && os.IsNotExist(err):
		if err := root.Mkdir("dumps", 0o770); err != nil {
			return "", err
		}
		if err := root.Chown("dumps", uid, gid); err != nil {
			return "", err
		}
		if err := root.Chmod("dumps", 0o2770); err != nil {
			return "", err
		}
	case err != nil:
		return "", err
	}
	tmpName := "dumps/.tmp-" + name
	f, err := root.OpenFile(tmpName, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o640)
	if err != nil {
		return "", err
	}
	fail := func(e error) (string, error) {
		f.Close()
		_ = root.Remove(tmpName)
		return "", e
	}
	if err := f.Chown(uid, gid); err != nil {
		return fail(err)
	}
	if err := fill(f); err != nil {
		return fail(err)
	}
	if err := f.Sync(); err != nil {
		return fail(err)
	}
	if err := f.Close(); err != nil {
		_ = root.Remove(tmpName)
		return "", err
	}
	if err := root.Rename(tmpName, "dumps/"+name); err != nil {
		_ = root.Remove(tmpName)
		return "", err
	}
	// rotation: the newest `keep` dumps of this database stay
	if keep > 0 {
		if d, err := root.Open("dumps"); err == nil {
			names, _ := d.Readdirnames(-1)
			d.Close()
			var mine []string
			for _, n := range names {
				if dumpNameOf(n, prefix) {
					mine = append(mine, n)
				}
			}
			sort.Strings(mine) // the time stamp sorts like the time
			for len(mine) > keep {
				_ = root.Remove("dumps/" + mine[0])
				mine = mine[1:]
			}
		}
	}
	return filepath.Join(dataDir, "dumps", name), nil
}

// dumpNameOf reports whether name is "<prefix>-<yyyymmddThhmmssZ>.sql.gz".
func dumpNameOf(name, prefix string) bool {
	rest, ok := strings.CutPrefix(name, prefix+"-")
	if !ok {
		return false
	}
	rest, ok = strings.CutSuffix(rest, ".sql.gz")
	if !ok || len(rest) != 16 || rest[8] != 'T' || rest[15] != 'Z' {
		return false
	}
	for i, c := range rest {
		if i != 8 && i != 15 && (c < '0' || c > '9') {
			return false
		}
	}
	return true
}

func (h OSHost) ListDumps(dataDir string) ([]DumpFile, error) {
	out := []DumpFile{}
	if err := checkPlainDir(dataDir); err != nil || h.noLinks(dataDir) != nil {
		return out, nil
	}
	root, err := os.OpenRoot(dataDir)
	if err != nil {
		return out, nil
	}
	defer root.Close()
	if fi, err := root.Lstat("dumps"); err != nil || !fi.IsDir() {
		return out, nil
	}
	d, err := root.Open("dumps")
	if err != nil {
		return out, nil
	}
	defer d.Close()
	ents, _ := d.ReadDir(-1)
	for _, e := range ents {
		if !strings.HasSuffix(e.Name(), ".sql.gz") || strings.HasPrefix(e.Name(), ".") || !e.Type().IsRegular() {
			continue
		}
		if fi, err := e.Info(); err == nil {
			out = append(out, DumpFile{Name: e.Name(), Size: fi.Size(), Time: fi.ModTime().UTC().Format(time.RFC3339)})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name > out[j].Name })
	return out, nil
}

func checkPlainDir(p string) error {
	fi, err := os.Lstat(p)
	if err != nil || !fi.IsDir() {
		return fmt.Errorf("%s is missing or not a plain folder (a link is not accepted)", p)
	}
	return nil
}
