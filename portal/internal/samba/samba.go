// Package samba reads the Samba configuration (smb.conf) and the list of
// connected clients (smbstatus --json). Read only: nothing is changed.
package samba

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"nasportal/internal/model"
)

// Section is one [name] block with normalised keys.
type Section struct {
	Name   string
	Params map[string]string
}

// Conf is a parsed smb.conf.
type Conf struct {
	Global   map[string]string
	Sections []Section
}

// synonyms maps alternative parameter names to the canonical one.
// "invert" marks parameters whose meaning is the negation (writeable = !read only).
var synonyms = map[string]struct {
	name   string
	invert bool
}{
	"browsable":  {"browseable", false},
	"writeable":  {"read only", true},
	"writable":   {"read only", true},
	"write ok":   {"read only", true},
	"public":     {"guest ok", false},
	"directory":  {"path", false},
	"exec":       {"preexec", false},
	"vfs object": {"vfs objects", false},
}

var spaces = regexp.MustCompile(`\s+`)

func normKey(k string) string {
	return spaces.ReplaceAllString(strings.ToLower(strings.TrimSpace(k)), " ")
}

// Bool interprets Samba booleans (yes/no, true/false, 1/0, on/off).
func Bool(v string, def bool) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "yes", "true", "1", "on":
		return true
	case "no", "false", "0", "off":
		return false
	}
	return def
}

func invertBool(v string) string {
	if Bool(v, false) {
		return "no"
	}
	return "yes"
}

// Parse reads smb.conf. include= lines are followed through readInclude
// (nil = ignore includes); variables (%m …) in include paths are skipped.
func Parse(data []byte, readInclude func(string) ([]byte, error)) (Conf, error) {
	c := Conf{Global: map[string]string{}}
	var cur map[string]string
	var parse func(data []byte, depth int) error
	parse = func(data []byte, depth int) error {
		sc := bufio.NewScanner(bytes.NewReader(data))
		sc.Buffer(make([]byte, 64*1024), 1<<20)
		var pending string
		for sc.Scan() {
			line := sc.Text()
			if strings.HasSuffix(line, `\`) { // continuation
				pending += strings.TrimSuffix(line, `\`)
				continue
			}
			line = strings.TrimSpace(pending + line)
			pending = ""
			if line == "" || line[0] == '#' || line[0] == ';' {
				continue
			}
			if line[0] == '[' {
				end := strings.IndexByte(line, ']')
				if end < 0 {
					return fmt.Errorf("broken section header %q", line)
				}
				name := strings.TrimSpace(line[1:end])
				if strings.EqualFold(name, "global") {
					cur = c.Global
					continue
				}
				c.Sections = append(c.Sections, Section{Name: name, Params: map[string]string{}})
				cur = c.Sections[len(c.Sections)-1].Params
				continue
			}
			k, v, ok := strings.Cut(line, "=")
			if !ok {
				continue // samba ignores such lines too
			}
			key, val := normKey(k), strings.TrimSpace(v)
			if s, ok := synonyms[key]; ok {
				key = s.name
				if s.invert {
					val = invertBool(val)
				}
			}
			if key == "include" {
				if readInclude != nil && depth < 3 && !strings.Contains(val, "%") && val != "registry" {
					if b, err := readInclude(val); err == nil {
						if err := parse(b, depth+1); err != nil {
							return err
						}
					}
				}
				continue
			}
			if cur == nil { // parameters before any section belong to [global]
				cur = c.Global
			}
			cur[key] = val
		}
		return sc.Err()
	}
	err := parse(data, 0)
	return c, err
}

func list(v string) []string {
	f := strings.FieldsFunc(v, func(r rune) bool { return r == ' ' || r == ',' || r == '\t' })
	if f == nil {
		return []string{}
	}
	return f
}

// Shares turns sections into shares. Share-level parameters set in [global]
// are defaults for every share (that is how Samba treats them). Printer
// sections are left out.
func (c Conf) Shares() []model.Share {
	var out []model.Share
	for _, s := range c.Sections {
		get := func(k string) (string, bool) {
			if v, ok := s.Params[k]; ok {
				return v, true
			}
			v, ok := c.Global[k]
			return v, ok
		}
		str := func(k string) string { v, _ := get(k); return v }
		boolean := func(k string, def bool) bool {
			if v, ok := get(k); ok {
				return Bool(v, def)
			}
			return def
		}
		lower := strings.ToLower(s.Name)
		if lower == "printers" || lower == "print$" || boolean("printable", false) || boolean("print ok", false) {
			continue
		}
		sh := model.Share{
			Name:           s.Name,
			Path:           s.Params["path"], // path is never inherited
			Comment:        str("comment"),
			Browseable:     boolean("browseable", true),
			ReadOnly:       boolean("read only", true),
			GuestOK:        boolean("guest ok", false),
			Available:      boolean("available", true),
			ValidUsers:     list(str("valid users")),
			HideUnreadable: boolean("hide unreadable", false),
		}
		if wl := list(str("write list")); len(wl) > 0 {
			sh.WriteList = wl
		}
		for _, o := range list(str("vfs objects")) {
			switch o {
			case "recycle":
				sh.Recycle = true
			case "shadow_copy2", "shadow_copy":
				sh.ShadowCopy = true
			}
		}
		sh.TimeMachine = boolean("fruit:time_machine", false)
		if sh.TimeMachine {
			sh.TimeMachineMax = str("fruit:time_machine_max_size")
		}
		if sh.Recycle {
			sh.RecycleRepo = str("recycle:repository")
			if sh.RecycleRepo == "" {
				sh.RecycleRepo = ".recycle"
			}
		}
		if lower == "homes" {
			sh.Special = "homes"
		}
		sh.PerUser = strings.ContainsAny(sh.Path, "%") || sh.Special == "homes"
		out = append(out, sh)
	}
	sort.SliceStable(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

// GlobalInfo extracts the interesting [global] settings.
func (c Conf) GlobalInfo() model.SambaGlobal {
	g := c.Global
	return model.SambaGlobal{Workgroup: g["workgroup"], NetbiosName: g["netbios name"], ServerString: g["server string"],
		Security: g["security"], MinProtocol: firstOf(g, "server min protocol", "min protocol"),
		ServerSigning: g["server signing"], SMBEncrypt: firstOf(g, "server smb encrypt", "smb encrypt")}
}

func firstOf(m map[string]string, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			return v
		}
	}
	return ""
}

// StaticPrefix returns the directory part of a share path before the first
// variable ("/srv/samba-home/%U" -> "/srv/samba-home", "/srv/h_%U" -> "/srv").
func StaticPrefix(p string) string {
	if i := strings.IndexByte(p, '%'); i >= 0 {
		p = p[:i]
		if !strings.HasSuffix(p, "/") {
			p = filepath.Dir(p)
		}
	}
	if p == "" || p == "." {
		return ""
	}
	return filepath.Clean(p)
}

// ---------------- smbstatus ----------------

type crypto struct {
	Cipher string `json:"cipher"`
	Degree string `json:"degree"`
}

type statusJSON struct {
	Version  string `json:"version"`
	Sessions map[string]struct {
		SessionID      string `json:"session_id"`
		Username       string `json:"username"`
		Groupname      string `json:"groupname"`
		RemoteMachine  string `json:"remote_machine"`
		Hostname       string `json:"hostname"`
		SessionDialect string `json:"session_dialect"`
		Encryption     crypto `json:"encryption"`
		Signing        crypto `json:"signing"`
	} `json:"sessions"`
	Tcons map[string]struct {
		Service     string `json:"service"`
		SessionID   string `json:"session_id"`
		Machine     string `json:"machine"`
		ConnectedAt string `json:"connected_at"`
		Encryption  crypto `json:"encryption"`
		Signing     crypto `json:"signing"`
	} `json:"tcons"`
}

func active(c crypto) bool {
	d := strings.ToLower(c.Degree)
	return c.Cipher != "" && c.Cipher != "-" && d != "" && d != "none"
}

// addressOf turns "ipv4:192.168.1.30:51234" or "ipv6:fe80::1:445" into the IP.
func addressOf(h string) string {
	for _, p := range []string{"ipv4:", "ipv6:"} {
		if rest, ok := strings.CutPrefix(h, p); ok {
			if i := strings.LastIndexByte(rest, ':'); i > 0 {
				return strings.Trim(rest[:i], "[]")
			}
			return rest
		}
	}
	return h
}

// ParseStatus interprets `smbstatus --json` (Samba ≥ 4.16).
func ParseStatus(data []byte) (model.SambaStatus, error) {
	var j statusJSON
	if err := json.Unmarshal(data, &j); err != nil {
		return model.SambaStatus{}, fmt.Errorf("smbstatus output unreadable: %w", err)
	}
	st := model.SambaStatus{Available: true, Version: j.Version, Sessions: len(j.Sessions), Connections: []model.SMBConnection{}}
	for _, tc := range j.Tcons {
		if tc.Service == "IPC$" {
			continue
		}
		c := model.SMBConnection{Share: tc.Service, Machine: tc.Machine, Encrypted: active(tc.Encryption), Signed: active(tc.Signing)}
		if t, err := time.Parse(time.RFC3339Nano, tc.ConnectedAt); err == nil {
			c.Since = t.Unix()
		}
		if s, ok := j.Sessions[tc.SessionID]; ok {
			c.User, c.Group, c.Protocol = s.Username, s.Groupname, s.SessionDialect
			c.Address = addressOf(s.Hostname)
			if s.RemoteMachine != "" {
				c.Machine = s.RemoteMachine
			}
			c.Encrypted = c.Encrypted || active(s.Encryption)
			c.Signed = c.Signed || active(s.Signing)
		}
		if c.Address == "" {
			c.Address = c.Machine
		}
		st.Connections = append(st.Connections, c)
	}
	sort.Slice(st.Connections, func(a, b int) bool {
		x, y := st.Connections[a], st.Connections[b]
		if x.Share != y.Share {
			return x.Share < y.Share
		}
		return x.User < y.User
	})
	return st, nil
}

// Status runs smbstatus --json (needs root).
func Status(ctx context.Context) (model.SambaStatus, error) {
	if _, err := exec.LookPath("smbstatus"); err != nil {
		return model.SambaStatus{}, model.Errorf(model.KindUnavailable, "smbstatus not installed (apt install samba)")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "smbstatus", "--json")
	cmd.Env = []string{"LC_ALL=C", "PATH=/usr/bin:/bin:/usr/sbin:/sbin"}
	out, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		msg := err.Error()
		if errors.As(err, &ee) && len(ee.Stderr) > 0 {
			msg = strings.TrimSpace(string(ee.Stderr))
		}
		return model.SambaStatus{}, model.Errorf(model.KindUnavailable, "smbstatus: %s", msg)
	}
	return ParseStatus(out)
}
