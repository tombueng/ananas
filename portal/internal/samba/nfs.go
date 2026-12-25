package samba

// Time Machine and NFS switches of a share.
//
// Time Machine: vfs fruit parameters in the share section (see ApplySpec).
// NFS: one /etc/exports.d/ananas-<share>.exports per share, NFSv4 only (a server
// setting the portal does not touch), clients as CIDR list, root_squash or all_squash.

import (
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"nasportal/internal/model"
)

var (
	tmSizeRe  = regexp.MustCompile(`^[1-9][0-9]{0,6}[GT]$`)
	exportRe  = regexp.MustCompile(`^/[A-Za-z0-9_./-]+$`)
	exportTag = "# Managed by nasportal (share %s) - do not edit by hand.\n"
)

const maxNFSClients = 32

// ValidTimeMachine checks the optional quota ("500G", "2T").
func ValidTimeMachine(spec model.ShareSpec) error {
	if spec.TimeMachineMaxSize == "" {
		return nil
	}
	if !spec.TimeMachine {
		return model.Errorf(model.KindInvalid, "Time Machine size limit needs Time Machine to be switched on")
	}
	if !tmSizeRe.MatchString(spec.TimeMachineMaxSize) {
		return model.Errorf(model.KindInvalid, "Time Machine size limit: a number with G or T, e.g. 500G or 2T")
	}
	return nil
}

// NormalizeClients validates the CIDR list and returns it in canonical form
// (network address, IPv6 in brackets as exports(5) wants it).
func NormalizeClients(in []string) ([]string, error) {
	if len(in) == 0 {
		return nil, model.Errorf(model.KindInvalid, "NFS: at least one client network (CIDR) is required")
	}
	if len(in) > maxNFSClients {
		return nil, model.Errorf(model.KindInvalid, "NFS: at most %d client networks", maxNFSClients)
	}
	seen := map[string]bool{}
	var out []string
	for _, c := range in {
		c = strings.TrimSpace(c)
		if strings.ContainsAny(c, "*?[]() \t\n\r,\\\"'#;") {
			return nil, model.Errorf(model.KindInvalid, "NFS: %q is not a CIDR network (no wildcards, names or options)", c)
		}
		p, err := netip.ParsePrefix(c)
		if err != nil {
			return nil, model.Errorf(model.KindInvalid, "NFS: %q is not a CIDR network such as 192.168.1.0/24", c)
		}
		if p.Bits() == 0 {
			return nil, model.Errorf(model.KindInvalid, "NFS: %q would allow everybody", c)
		}
		p = p.Masked()
		if !privateNet(p) {
			return nil, model.Errorf(model.KindInvalid, "NFS: %q is not a private network (10/8, 172.16/12, 192.168/16, 169.254/16, fc00::/7, fe80::/10, loopback): NFS has no real authentication", c)
		}
		s := p.String()
		if p.Addr().Is6() {
			s = "[" + p.Addr().String() + "]/" + strconv.Itoa(p.Bits())
		}
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out, nil
}

// privateNet reports whether the whole prefix lies in private, link-local or
// loopback address space.
func privateNet(p netip.Prefix) bool {
	for _, r := range privateRanges {
		if r.Bits() <= p.Bits() && r.Contains(p.Addr()) {
			return true
		}
	}
	return false
}

var privateRanges = func() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16", "127.0.0.0/8",
		"fc00::/7", "fe80::/10", "::1/128"} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

// ValidNFS checks an enabled export: private client networks, and a
// read-write export only with the explicit confirmation.
func ValidNFS(n model.NFSSpec) error {
	if _, err := NormalizeClients(n.Clients); err != nil {
		return err
	}
	if !n.ReadOnly && !n.ConfirmRW {
		return model.Errorf(model.KindInvalid, "NFS: read-write access needs confirm_rw (every device in the listed networks can then change files of any user); use read_only otherwise")
	}
	if n.AllSquash {
		if n.AnonUID < 0 || n.AnonUID > 65534 || n.AnonGID < 0 || n.AnonGID > 65534 {
			return model.Errorf(model.KindInvalid, "NFS: anon_uid and anon_gid must be between 1 and 65534 (0 = server default)")
		}
	} else if n.AnonUID != 0 || n.AnonGID != 0 {
		return model.Errorf(model.KindInvalid, "NFS: anon_uid and anon_gid need all_squash")
	}
	return nil
}

// ExportFileName is the exports file of a share.
func ExportFileName(dir, share string) string {
	return filepath.Join(dir, "ananas-"+fileName(share)+".exports")
}

// ExportText renders the exports file for a share folder.
func ExportText(share, path string, n model.NFSSpec) (string, error) {
	if !exportRe.MatchString(path) || strings.Contains(path, "..") {
		return "", model.Errorf(model.KindInvalid, "NFS: folder %q cannot be exported (letters, digits, _ . - /)", path)
	}
	clients, err := NormalizeClients(n.Clients)
	if err != nil {
		return "", err
	}
	mode := "rw"
	if n.ReadOnly {
		mode = "ro"
	}
	squash := "root_squash"
	if n.AllSquash {
		squash = "all_squash"
		if n.AnonUID > 0 {
			squash += ",anonuid=" + strconv.Itoa(n.AnonUID)
		}
		if n.AnonGID > 0 {
			squash += ",anongid=" + strconv.Itoa(n.AnonGID)
		}
	}
	opts := "(" + mode + ",sync,no_subtree_check," + squash + ")"
	var b strings.Builder
	b.WriteString(strings.Replace(exportTag, "%s", share, 1))
	b.WriteString(path)
	for _, c := range clients {
		b.WriteString(" " + c + opts)
	}
	b.WriteString("\n")
	return b.String(), nil
}

// ParseExport reads an exports file written by ExportText; ok=false when the
// file is missing or not in that form.
func ParseExport(data []byte) (model.ShareNFS, bool) {
	for _, l := range strings.Split(string(data), "\n") {
		l = strings.TrimSpace(l)
		if l == "" || l[0] == '#' {
			continue
		}
		f := strings.Fields(l)
		n := model.ShareNFS{Enabled: true, Clients: []string{}}
		for _, c := range f[1:] {
			host, opts, ok := strings.Cut(c, "(")
			if !ok {
				return model.ShareNFS{}, false
			}
			n.Clients = append(n.Clients, host)
			n.ReadOnly = strings.HasPrefix(opts, "ro,")
			for _, o := range strings.Split(strings.TrimSuffix(opts, ")"), ",") {
				switch {
				case o == "all_squash":
					n.AllSquash = true
				case strings.HasPrefix(o, "anonuid="):
					n.AnonUID, _ = strconv.Atoi(strings.TrimPrefix(o, "anonuid="))
				case strings.HasPrefix(o, "anongid="):
					n.AnonGID, _ = strconv.Atoi(strings.TrimPrefix(o, "anongid="))
				}
			}
		}
		return n, len(n.Clients) > 0
	}
	return model.ShareNFS{}, false
}

// ReadExport returns the export of a share, nil when there is none.
func ReadExport(dir, share string) *model.ShareNFS {
	if dir == "" {
		return nil
	}
	b, err := os.ReadFile(ExportFileName(dir, share))
	if err != nil {
		return nil
	}
	if n, ok := ParseExport(b); ok {
		return &n
	}
	return nil
}

// NFSInstalled reports whether nfs-kernel-server (exportfs) is present.
func NFSInstalled() bool {
	for _, p := range []string{"/usr/sbin/exportfs", "/sbin/exportfs"} {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return true
		}
	}
	return false
}
