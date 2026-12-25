package catalog

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Host gives the generators access to the system (replaceable in tests).
type Host struct {
	Hostname func() (string, error)
	LANIP    func() (string, error)
	TZ       func() string
	DirOK    func(string) bool // absolute directory exists
}

// DefaultHost reads the real system below root ("/").
func DefaultHost(root string) Host {
	return Host{
		Hostname: os.Hostname,
		LANIP:    func() (string, error) { return LANIP(root) },
		TZ:       func() string { return TimeZone(root) },
		DirOK: func(p string) bool {
			st, err := os.Stat(filepath.Join(root, p))
			return err == nil && st.IsDir()
		},
	}
}

// Generators known in meta.toml ("generate = …").
var simpleGenerators = map[string]bool{"secret": true, "password": true, "hex32": true, "uuid": true,
	"hostname": true, "lan_ip": true, "tz": true, "uid": true, "gid": true}

var portArgRe = regexp.MustCompile(`^[0-9]{1,5}$`)

func checkGenerator(g string) error {
	if simpleGenerators[g] {
		return nil
	}
	if arg, ok := strings.CutPrefix(g, "host_url:"); ok && portArgRe.MatchString(arg) {
		return nil
	}
	if arg, ok := strings.CutPrefix(g, "https_url:"); ok && portArgRe.MatchString(arg) {
		return nil
	}
	if arg, ok := strings.CutPrefix(g, "dir:"); ok {
		for _, c := range strings.Split(arg, "|") {
			if !dirCandidate(c) {
				return fmt.Errorf("dir candidate %q must be absolute or ./name", c)
			}
		}
		return nil
	}
	return fmt.Errorf("unknown generator %q", g)
}

func dirCandidate(c string) bool {
	if strings.HasPrefix(c, "./") {
		return folderRe.MatchString(c[2:])
	}
	return filepath.IsAbs(c) && filepath.Clean(c) == c && c != "/" && !strings.ContainsAny(c, " '\"$")
}

const alnum = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789"

func randomString(n int) string {
	b := make([]byte, n)
	for i := range b {
		k, _ := rand.Int(rand.Reader, big.NewInt(int64(len(alnum))))
		b[i] = alnum[k.Int64()]
	}
	return string(b)
}

func uuid4() string {
	b := make([]byte, 16)
	rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// generate computes one value. Relative dir candidates are returned as is
// (the caller creates them inside the app folder).
func (h Host) generate(g string, owner string) (string, error) {
	uid, gid := "0", "0"
	if owner != "" {
		uid, gid, _ = strings.Cut(owner, ":")
	}
	switch g {
	case "secret":
		b := make([]byte, 32)
		rand.Read(b)
		return base64.RawURLEncoding.EncodeToString(b), nil
	case "password":
		return randomString(20), nil
	case "hex32":
		b := make([]byte, 16)
		rand.Read(b)
		return hex.EncodeToString(b), nil
	case "uuid":
		return uuid4(), nil
	case "hostname":
		return h.Hostname()
	case "lan_ip":
		return h.LANIP()
	case "tz":
		return h.TZ(), nil
	case "uid":
		return uid, nil
	case "gid":
		return gid, nil
	}
	if port, ok := strings.CutPrefix(g, "host_url:"); ok {
		ip, err := h.LANIP()
		return "http://" + ip + ":" + port, err
	}
	if port, ok := strings.CutPrefix(g, "https_url:"); ok {
		ip, err := h.LANIP()
		return "https://" + ip + ":" + port, err
	}
	if arg, ok := strings.CutPrefix(g, "dir:"); ok {
		cands := strings.Split(arg, "|")
		for _, c := range cands {
			if strings.HasPrefix(c, "./") || h.DirOK(c) {
				return c, nil
			}
		}
		return "", fmt.Errorf("none of the folders %v exists", cands)
	}
	return "", fmt.Errorf("unknown generator %q", g)
}

var reuseRe = map[string]*regexp.Regexp{
	"secret":   regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`),
	"password": regexp.MustCompile(`^[A-Za-z0-9]{20}$`),
	"hex32":    regexp.MustCompile(`^[0-9a-f]{32}$`),
	"uuid":     regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`),
}

// reusable decides whether a value from an existing .env may be kept on a
// reinstall. The folder may have been changed by anyone with
// write access, so only secrets in their exact format and harmless plain
// values without a generator survive; user/group IDs, folders, addresses
// and host names are always generated again.
func reusable(e EnvDef, v string) bool {
	if re, ok := reuseRe[e.Generate]; ok {
		return re.MatchString(v)
	}
	if e.Generate != "" {
		return false
	}
	return len(v) <= 200 && plainValue.MatchString(v) && !strings.Contains(v, "..")
}

// Values computes all .env values; on a reinstall the secrets of the
// earlier installation are kept (see reusable).
func (h Host) Values(m Meta, existing map[string]string) (map[string]string, error) {
	out := map[string]string{}
	for _, e := range m.Env {
		if v, ok := existing[e.Name]; ok && reusable(e, v) {
			out[e.Name] = v
			continue
		}
		v := e.Default
		if e.Generate != "" {
			var err error
			if v, err = h.generate(e.Generate, m.Owner); err != nil {
				return nil, fmt.Errorf("%s: %w", e.Name, err)
			}
		}
		out[e.Name] = v
	}
	return out, nil
}

var plainValue = regexp.MustCompile(`^[A-Za-z0-9_./:@+=,-]*$`)

// EnvText renders .env in template order. Values with other characters are
// single-quoted (no interpolation by docker compose).
func EnvText(m Meta, values map[string]string) (string, error) {
	var b strings.Builder
	b.WriteString("# Generated by the nasportal app catalog (" + m.ID + "). Contains credentials – do not share.\n")
	for _, e := range m.Env {
		v := values[e.Name]
		if strings.ContainsAny(v, "\n\r'") {
			return "", fmt.Errorf("%s: value contains forbidden characters", e.Name)
		}
		if e.Description != "" {
			b.WriteString("# " + e.Description + "\n")
		}
		if !plainValue.MatchString(v) {
			v = "'" + v + "'"
		}
		b.WriteString(e.Name + "=" + v + "\n")
	}
	return b.String(), nil
}

// ParseEnv reads KEY=value lines (as written by EnvText).
func ParseEnv(data []byte) map[string]string {
	out := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok || !envRe.MatchString(k) {
			continue
		}
		if len(v) >= 2 && (v[0] == '\'' && v[len(v)-1] == '\'' || v[0] == '"' && v[len(v)-1] == '"') {
			v = v[1 : len(v)-1]
		}
		out[k] = v
	}
	return out
}

// LANIP returns the first IPv4 address of the interface with the default route.
func LANIP(root string) (string, error) {
	data, err := os.ReadFile(filepath.Join(root, "proc/net/route"))
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(data), "\n")[1:] {
		f := strings.Fields(line)
		if len(f) < 2 || f[1] != "00000000" {
			continue
		}
		ifc, err := net.InterfaceByName(f[0])
		if err != nil {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && ipn.IP.To4() != nil {
				return ipn.IP.String(), nil
			}
		}
	}
	return "", fmt.Errorf("no IPv4 address on the default route")
}

// TimeZone returns the system time zone name (Europe/Berlin as fallback).
func TimeZone(root string) string {
	if b, err := os.ReadFile(filepath.Join(root, "etc/timezone")); err == nil {
		if tz := strings.TrimSpace(string(b)); tz != "" {
			return tz
		}
	}
	if l, err := os.Readlink(filepath.Join(root, "etc/localtime")); err == nil {
		if _, tz, ok := strings.Cut(l, "zoneinfo/"); ok && tz != "" {
			return tz
		}
	}
	return "Europe/Berlin"
}

// ownerIDs parses "uid:gid" (empty = root).
func ownerIDs(owner string) (int, int) {
	if owner == "" {
		return 0, 0
	}
	u, g, _ := strings.Cut(owner, ":")
	uid, _ := strconv.Atoi(u)
	gid, _ := strconv.Atoi(g)
	return uid, gid
}
