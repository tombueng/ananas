package processes

import (
	"encoding/hex"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Datei is an open file descriptor.
type File struct {
	Fd     int    `json:"fd"`
	Target string `json:"z"`
	Art    string `json:"a"` // file, socket, pipe, other
}

// Verbindung is a network socket of the process.
type Connection struct {
	Proto string `json:"p"`
	Local string `json:"l"`
	Fern  string `json:"f,omitempty"`
	State string `json:"s,omitempty"`
}

// Detail is what the side panel shows beyond the list. Files and
// connections need root (ptrace access); without it they stay empty and
// Eingeschraenkt is set.
type Detail struct {
	PID         int               `json:"pid"`
	Arguments   []string          `json:"args,omitempty"`
	Program     string            `json:"exe,omitempty"`
	Workdir     string            `json:"cwd,omitempty"`
	Status      map[string]string `json:"status,omitempty"`
	Files       []File            `json:"files,omitempty"`
	FilesTotal  int               `json:"file_count"`
	Connections []Connection      `json:"net,omitempty"`
	Restricted  bool              `json:"eingeschraenkt,omitempty"`
}

var statusFields = []string{"VmPeak", "VmSize", "VmRSS", "RssAnon", "RssFile", "RssShmem", "VmSwap", "VmData", "Threads", "voluntary_ctxt_switches", "nonvoluntary_ctxt_switches", "Cpus_allowed_list", "SigQ"}

var tcpState = map[string]string{"01": "ESTABLISHED", "02": "SYN_SENT", "03": "SYN_RECV", "04": "FIN_WAIT1", "05": "FIN_WAIT2",
	"06": "TIME_WAIT", "07": "CLOSE", "08": "CLOSE_WAIT", "09": "LAST_ACK", "0A": "LISTEN", "0B": "CLOSING"}

func hexAddress(s string) string {
	a, p, ok := strings.Cut(s, ":")
	if !ok {
		return s
	}
	port, _ := strconv.ParseUint(p, 16, 32)
	raw, err := hex.DecodeString(a)
	if err != nil {
		return s
	}
	// the kernel prints 32-bit words in host byte order (little endian)
	for i := 0; i+3 < len(raw); i += 4 {
		raw[i], raw[i+1], raw[i+2], raw[i+3] = raw[i+3], raw[i+2], raw[i+1], raw[i]
	}
	ip := net.IP(raw)
	if len(raw) == 4 {
		return fmt.Sprintf("%s:%d", ip, port)
	}
	return fmt.Sprintf("[%s]:%d", ip, port)
}

func sockets(dir string, inodes map[string]bool) []Connection {
	var out []Connection
	for _, proto := range []string{"tcp", "tcp6", "udp", "udp6"} {
		b, err := os.ReadFile(filepath.Join(dir, "net", proto))
		if err != nil {
			continue
		}
		for i, line := range strings.Split(string(b), "\n") {
			f := strings.Fields(line)
			if i == 0 || len(f) < 10 || !inodes[f[9]] {
				continue
			}
			v := Connection{Proto: proto, Local: hexAddress(f[1])}
			if f[2] != "00000000:0000" && !strings.HasPrefix(f[2], "00000000000000000000000000000000:0000") {
				v.Fern = hexAddress(f[2])
			}
			if strings.HasPrefix(proto, "tcp") {
				v.State = tcpState[strings.ToUpper(f[3])]
			}
			out = append(out, v)
		}
	}
	return out
}

// LiesDetail reads the details of one process. procRoot is "/proc".
func LiesDetail(procRoot string, pid int) (Detail, bool) {
	dir := filepath.Join(procRoot, strconv.Itoa(pid))
	if _, err := os.Stat(dir); err != nil {
		return Detail{}, false
	}
	d := Detail{PID: pid, Status: map[string]string{}}
	if b, err := os.ReadFile(filepath.Join(dir, "cmdline")); err == nil && len(b) > 0 {
		if len(b) > 4096 {
			b = b[:4096]
		}
		d.Arguments = strings.Split(strings.TrimRight(string(b), "\x00"), "\x00")
	}
	if b, err := os.ReadFile(filepath.Join(dir, "status")); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			k, v, ok := strings.Cut(line, ":")
			if !ok {
				continue
			}
			for _, w := range statusFields {
				if k == w {
					d.Status[k] = strings.TrimSpace(v)
				}
			}
		}
	}
	d.Program, _ = os.Readlink(filepath.Join(dir, "exe"))
	d.Workdir, _ = os.Readlink(filepath.Join(dir, "cwd"))
	fds, err := os.ReadDir(filepath.Join(dir, "fd"))
	if err != nil {
		d.Restricted = true
		return d, true
	}
	d.FilesTotal = len(fds)
	inodes := map[string]bool{}
	for _, e := range fds {
		fd, _ := strconv.Atoi(e.Name())
		target, err := os.Readlink(filepath.Join(dir, "fd", e.Name()))
		if err != nil {
			continue
		}
		art := "other"
		switch {
		case strings.HasPrefix(target, "socket:["):
			art = "socket"
			inodes[strings.TrimSuffix(strings.TrimPrefix(target, "socket:["), "]")] = true
		case strings.HasPrefix(target, "pipe:"):
			art = "pipe"
		case strings.HasPrefix(target, "/"):
			art = "file"
		}
		if len(d.Files) < 300 {
			d.Files = append(d.Files, File{fd, target, art})
		}
	}
	sort.Slice(d.Files, func(i, j int) bool { return d.Files[i].Fd < d.Files[j].Fd })
	d.Connections = sockets(dir, inodes)
	if len(d.Connections) > 200 {
		d.Connections = d.Connections[:200]
	}
	return d, true
}
