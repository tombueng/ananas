package updater

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// FS answers questions about the file system (replaceable in tests).
type FS interface {
	// Subvolume returns the root of the btrfs subvolume containing path.
	Subvolume(path string) (string, error)
	// MountPoint returns the mount point of the file system containing path.
	MountPoint(path string) (string, error)
	// CheckInside fails if there is another subvolume or mount below path
	// (a snapshot would not contain it).
	CheckInside(path string) error
}

// RealFS reads the running system.
type RealFS struct{}

const btrfsMagic = 0x9123683e

func inoDev(p string) (uint64, uint64, error) {
	var st syscall.Stat_t
	if err := syscall.Stat(p, &st); err != nil {
		return 0, 0, err
	}
	return uint64(st.Ino), uint64(st.Dev), nil
}

// Subvolume walks up until it finds the subvolume root (inode 256).
func (RealFS) Subvolume(path string) (string, error) {
	var s syscall.Statfs_t
	if err := syscall.Statfs(path, &s); err != nil {
		return "", err
	}
	if uint32(s.Type) != btrfsMagic {
		return "", fmt.Errorf("%s liegt nicht auf Btrfs", path)
	}
	for p := filepath.Clean(path); ; p = filepath.Dir(p) {
		ino, _, err := inoDev(p)
		if err != nil {
			return "", err
		}
		if st, err := os.Stat(p); err == nil && st.IsDir() && ino == 256 {
			return p, nil
		}
		if p == "/" {
			return "", fmt.Errorf("keine Subvolume-Wurzel über %s", path)
		}
	}
}

var unescape = strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)

// MountPoint reads /proc/self/mountinfo.
func (RealFS) MountPoint(path string) (string, error) {
	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return "", err
	}
	defer f.Close()
	best := ""
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 5 {
			continue
		}
		m := unescape.Replace(fields[4])
		if under(path, m) && len(m) > len(best) {
			best = m
		}
	}
	if best == "" {
		return "", fmt.Errorf("kein Einhängepunkt für %s", path)
	}
	return best, sc.Err()
}

// CheckInside looks for directories on another device below path.
func (RealFS) CheckInside(path string) error {
	_, dev, err := inoDev(path)
	if err != nil {
		return err
	}
	return filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			return nil
		}
		_, dd, err := inoDev(p)
		if err != nil {
			return err
		}
		if dd != dev {
			return fmt.Errorf("%s ist ein eigenes Subvolume oder Dateisystem und wäre im Snapshot leer", p)
		}
		return nil
	})
}

// under reports whether p equals dir or lies below it.
func under(p, dir string) bool {
	p, dir = filepath.Clean(p), filepath.Clean(dir)
	return p == dir || dir == "/" || strings.HasPrefix(p, dir+"/")
}

func underAny(p string, dirs []string) bool {
	for _, d := range dirs {
		if under(p, d) {
			return true
		}
	}
	return false
}

func resolve(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

// dataPaths decides which folders belong to the recovery point of a
// project. Any doubt is an error, which means: only report.
//
// own are the project's containers, all every container of the host.
func dataPaths(p Project, spec ComposeSpec, catalog bool, appsDir string, own, all []Container) ([]string, error) {
	var noData, data []string
	for _, d := range p.NoData {
		noData = append(noData, resolve(d))
	}
	for _, d := range p.Data {
		data = append(data, resolve(d))
	}
	folder := resolve(spec.Folder)
	explicit := len(data) > 0
	var found []string
	for _, c := range own {
		for _, m := range c.Mounts {
			if !m.RW || (m.Type != "bind" && m.Type != "volume") {
				continue
			}
			src := resolve(m.Source)
			if src == "/etc/localtime" || src == "/etc/timezone" || underAny(src, []string{"/run", "/var/run", "/proc", "/sys", "/dev"}) {
				continue
			}
			if st, err := os.Stat(src); err != nil {
				return nil, fmt.Errorf("Ordner %s ist nicht lesbar", src)
			} else if !st.IsDir() && !st.Mode().IsRegular() {
				continue // sockets, devices
			}
			if underAny(src, noData) {
				continue
			}
			switch {
			case explicit && underAny(src, data):
			case explicit:
				return nil, fmt.Errorf("beschreibbarer Ordner %s steht weder in data noch in exclude_data", src)
			case m.Type == "volume" || under(src, folder):
				found = append(found, src)
			default:
				return nil, fmt.Errorf("beschreibbarer Ordner %s liegt außerhalb des Projektordners: in data oder exclude_data eintragen", src)
			}
		}
	}
	if explicit {
		for _, d := range data {
			if _, err := os.Stat(d); err != nil {
				return nil, fmt.Errorf("Datenordner %s fehlt", d)
			}
		}
		found = data
	}
	// drop duplicates and folders contained in others
	var out []string
	for i, a := range found {
		covered := false
		for j, b := range found {
			if i != j && under(a, b) && (a != b || j < i) {
				covered = true
			}
		}
		if !covered {
			out = append(out, a)
		}
	}
	apps := resolve(appsDir)
	for _, d := range out {
		if under(apps, d) {
			return nil, fmt.Errorf("Datenordner %s enthält den ganzen App-Ordner %s", d, apps)
		}
		for _, n := range noData {
			if under(n, d) {
				return nil, fmt.Errorf("exclude_data %s liegt innerhalb des Datenordners %s: dann bitte die Unterordner einzeln in data eintragen", n, d)
			}
		}
		for _, c := range all {
			if c.Project() == spec.Name {
				continue
			}
			if w := c.label("project.working_dir"); w != "" && under(resolve(w), d) {
				return nil, fmt.Errorf("Datenordner %s enthält das Projekt %s", d, c.Project())
			}
			for _, m := range c.Mounts {
				// a parent folder mounted by a file manager is fine, writing into our data is not
				if m.RW && (m.Type == "bind" || m.Type == "volume") && under(resolve(m.Source), d) {
					return nil, fmt.Errorf("Datenordner %s wird auch von %s beschrieben", d, strings.TrimPrefix(c.Name, "/"))
				}
			}
		}
	}
	return out, nil
}

// RecoveryPoint is one read-only snapshot.
type RecoveryPoint struct {
	Subvolume string   `json:"subvolume"`
	Snapshot  string   `json:"snapshot"`
	Paths     []string `json:"paths"`
}

// planSnapshots groups the data folders by subvolume.
func planSnapshots(f FS, project, stamp string, paths []string) ([]RecoveryPoint, error) {
	var out []RecoveryPoint
	for _, p := range paths {
		if st, err := os.Stat(p); err != nil {
			return nil, err
		} else if st.IsDir() {
			if err := f.CheckInside(p); err != nil {
				return nil, err
			}
		}
		sub, err := f.Subvolume(p)
		if err != nil {
			return nil, err
		}
		i := 0
		for ; i < len(out) && out[i].Subvolume != sub; i++ {
		}
		if i == len(out) {
			mp, err := f.MountPoint(sub)
			if err != nil {
				return nil, err
			}
			name := fmt.Sprintf("%s-%d", stamp, i+1)
			out = append(out, RecoveryPoint{Subvolume: sub, Snapshot: filepath.Join(mp, ".ananas", "appupdate", project, name)})
		}
		out[i].Paths = append(out[i].Paths, p)
	}
	return out, nil
}

func (d *Updater) snapshot(ctx context.Context, subvolume, dest string) error {
	dir := filepath.Dir(dest)       // …/.ananas/appupdate/<project>
	private := filepath.Dir(dir)    // …/.ananas/appupdate
	shared := filepath.Dir(private) // …/.ananas
	for _, m := range []struct {
		p    string
		mode os.FileMode
	}{{shared, 0o755}, {private, 0o700}, {dir, 0o700}} {
		if err := os.Mkdir(m.p, m.mode); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
	}
	_, err := d.Exec(ctx, "btrfs", "subvolume", "snapshot", "-r", subvolume, dest)
	return err
}

// restore puts the data folders back to the state of the recovery point.
// Before anything is touched, the current state is kept in a second
// snapshot ("…-fehlgeschlagen"), so nothing is lost.
func (d *Updater) restore(ctx context.Context, rp RecoveryPoint) (string, error) {
	after := rp.Snapshot + "-fehlgeschlagen"
	if _, err := os.Stat(after); errors.Is(err, os.ErrNotExist) {
		if err := d.snapshot(ctx, rp.Subvolume, after); err != nil {
			return "", fmt.Errorf("Zustand nach dem Fehlschlag konnte nicht gesichert werden, Daten bleiben unverändert: %w", err)
		}
	}
	for _, p := range rp.Paths {
		rel, err := filepath.Rel(rp.Subvolume, p)
		if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
			return after, fmt.Errorf("%s liegt nicht in %s", p, rp.Subvolume)
		}
		src := filepath.Join(rp.Snapshot, rel)
		st, err := os.Lstat(src)
		if err != nil {
			return after, fmt.Errorf("im Wiederherstellungspunkt fehlt %s: %w", rel, err)
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return after, fmt.Errorf("%s ist ein symbolischer Link", src)
		}
		if _, err := os.Lstat(filepath.Join(after, rel)); err != nil {
			return after, fmt.Errorf("%s fehlt in der Sicherung des Fehlerzustands, nicht angefasst: %w", rel, err)
		}
		if cur, err := os.Lstat(p); err != nil || cur.Mode()&os.ModeSymlink != 0 || cur.IsDir() != st.IsDir() {
			return after, fmt.Errorf("%s hat seine Art geändert, nicht angefasst", p)
		}
		if st.IsDir() {
			entries, err := os.ReadDir(p)
			if err != nil {
				return after, err
			}
			for _, e := range entries {
				if err := os.RemoveAll(filepath.Join(p, e.Name())); err != nil {
					return after, err
				}
			}
			src += "/."
		}
		if _, err := d.Exec(ctx, "cp", "-a", "--reflink=auto", src, p); err != nil {
			return after, err
		}
	}
	return after, nil
}
