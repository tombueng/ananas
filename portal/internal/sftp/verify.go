package sftp

// Check of the mounts at every start of ananas-sftp.service (ExecStartPre= "nasportal sftp verify").
//
// systemd resolves bind-mount sources at start, so a folder that later became a symbolic link would be
// mounted from the link's target. The check re-applies the grant rules to the mount list
// (/etc/ananas-sftp/mounts) and compares each target with its source inside the unit's namespace;
// one deviation refuses the start.

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
)

const (
	mountsFile = "etc/ananas-sftp/mounts"
	// selfBin is the portal binary the unit runs.
	selfBin = "/usr/bin/nasportal"
)

// renderMounts is the content of the list of mounts: a "volume" line, then one line per mount
// "<rw|ro> <account> <source> <target>". The paths contain no blank (unitPathOK).
func renderMounts(volume string, ms []mountSpec) string {
	var b strings.Builder
	b.WriteString("# Written by nasportal (SFTP access). Read by \"nasportal sftp verify\" before every start. Do not edit.\n")
	fmt.Fprintf(&b, "volume %s\n", volume)
	sorted := append([]mountSpec(nil), ms...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].target() < sorted[j].target() })
	for _, m := range sorted {
		mode := "ro"
		if m.Write {
			mode = "rw"
		}
		fmt.Fprintf(&b, "%s %s %s %s\n", mode, m.Account, m.Source, m.target())
	}
	return b.String()
}

// parseMounts reads the list of mounts.
func parseMounts(r io.Reader) (volume string, ms []mountSpec, err error) {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		f := strings.Fields(l)
		switch {
		case len(f) == 2 && f[0] == "volume":
			volume = f[1]
		case len(f) == 4 && (f[0] == "rw" || f[0] == "ro"):
			m := mountSpec{Account: f[1], Source: f[2], Write: f[0] == "rw"}
			// the target is /<chrootBase>/<account>/<name>
			m.Name = strings.TrimPrefix(f[3], "/"+chrootBase+"/"+f[1]+"/")
			if f[3] != m.target() {
				return "", nil, fmt.Errorf("unexpected target %q", f[3])
			}
			ms = append(ms, m)
		default:
			return "", nil, fmt.Errorf("cannot read the line %q", l)
		}
	}
	if err := sc.Err(); err != nil {
		return "", nil, err
	}
	if volume == "" {
		return "", nil, fmt.Errorf("the list has no volume line")
	}
	return volume, ms, nil
}

// mountPoints reads the mount points of /proc/self/mountinfo (field 5, escapes decoded).
func mountPoints(mountinfo string) map[string]bool {
	out := map[string]bool{}
	f, err := os.Open(mountinfo)
	if err != nil {
		return out
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		fl := strings.Fields(sc.Text())
		if len(fl) > 4 {
			out[strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`).Replace(fl[4])] = true
		}
	}
	return out
}

func sameInode(a, b string) (bool, error) {
	var sa, sb syscall.Stat_t
	if err := syscall.Stat(a, &sa); err != nil {
		return false, err
	}
	if err := syscall.Stat(b, &sb); err != nil {
		return false, err
	}
	return sa.Ino == sb.Ino && sa.Dev == sb.Dev, nil
}

// verifyMounts returns one message per mount that does not pass; empty = everything is as granted.
func (s *Service) verifyMounts(ms []mountSpec, mountinfo string) []string {
	var bad []string
	vol, err := s.real(s.volume())
	if err != nil {
		return []string{fmt.Sprintf("the data volume %s is not available: %v", s.volume(), err)}
	}
	mounted := mountPoints(mountinfo)
	for _, m := range ms {
		fi, err := os.Lstat(s.p(m.Source))
		if err != nil {
			if os.IsNotExist(err) {
				continue // the unit skips a missing source ("-"): the client sees an empty folder
			}
			bad = append(bad, fmt.Sprintf("%s: %v", m.Source, err))
			continue
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			bad = append(bad, fmt.Sprintf("%s (account %s) is a symbolic link now: not mounting it", m.Source, m.Account))
			continue
		}
		rs, err := s.real(m.Source)
		if err != nil || rs != m.Source {
			bad = append(bad, fmt.Sprintf("%s (account %s) leads through a symbolic link: not mounting it", m.Source, m.Account))
			continue
		}
		if f := s.sourceCheck(m.Account, rs, vol); f != nil {
			bad = append(bad, fmt.Sprintf("%s (account %s) is not allowed any more: %s", m.Source, m.Account, f.Code))
			continue
		}
		if mounted[m.target()] {
			same, err := sameInode(s.p(m.Source), s.p(m.target()))
			if err != nil || !same {
				bad = append(bad, fmt.Sprintf("%s is not the folder %s: the mount shows another place", m.target(), m.Source))
			}
		}
	}
	return bad
}

// RunCLI is "nasportal sftp verify [--mountinfo file] <list of mounts>".
func RunCLI(args []string, stdout, stderr io.Writer) int {
	if len(args) < 1 || args[0] != "verify" {
		fmt.Fprintln(stderr, "usage: nasportal sftp verify [--mountinfo /proc/self/mountinfo] [/etc/ananas-sftp/mounts]")
		return 2
	}
	fl := flag.NewFlagSet("sftp verify", flag.ContinueOnError)
	fl.SetOutput(stderr)
	mi := fl.String("mountinfo", "/proc/self/mountinfo", "mount table of the namespace the check runs in")
	if err := fl.Parse(args[1:]); err != nil {
		return 2
	}
	list := "/" + mountsFile
	if fl.NArg() > 0 {
		list = fl.Arg(0)
	}
	f, err := os.Open(list)
	if err != nil {
		fmt.Fprintln(stderr, "ananas-sftp: refusing to start: cannot read the list of mounts:", err)
		return 1
	}
	defer f.Close()
	vol, ms, err := parseMounts(f)
	if err != nil {
		fmt.Fprintln(stderr, "ananas-sftp: refusing to start:", err)
		return 1
	}
	s := &Service{Root: "/", Volume: filepath.Clean(vol)}
	if bad := s.verifyMounts(ms, *mi); len(bad) > 0 {
		for _, b := range bad {
			fmt.Fprintln(stderr, "ananas-sftp: refusing to start:", b)
		}
		return 1
	}
	fmt.Fprintf(stdout, "ananas-sftp: %d mount(s) checked\n", len(ms))
	return 0
}
