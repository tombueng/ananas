package assistants

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"nasportal/internal/sysexec"
)

// ---------------- WireGuard ----------------

// Peer: remote end of a tunnel.
type Peer struct {
	Key       string   `json:"key"`
	Endpoint  string   `json:"endpoint,omitempty"`
	Networks  []string `json:"networks"`
	Handshake int64    `json:"handshake"` // Unix, 0 = never
	Received  int64    `json:"received"`
	Sent      int64    `json:"sent"`
	Keepalive int      `json:"keepalive"`
	Connected bool     `json:"connected"` // handshake younger than 3 minutes
}

// Tunnel: a WireGuard interface wg-*.
type Tunnel struct {
	Name     string `json:"name"`
	Key      string `json:"key"` // public key
	Port     int    `json:"port"`
	Peers    []Peer `json:"peers"`
	Throttle string `json:"throttle,omitempty"` // tc qdisc, e.g. "tbf rate 20Mbit"
}

// ParseWGDump reads `wg show all dump` (interfaces starting with "wg-";
// private keys are never taken over).
func ParseWGDump(text string, now time.Time) []Tunnel {
	var out []Tunnel
	idx := map[string]int{}
	for _, line := range strings.Split(text, "\n") {
		f := strings.Split(strings.TrimRight(line, "\r"), "\t")
		if len(f) < 5 || !strings.HasPrefix(f[0], "wg-") {
			continue
		}
		if len(f) == 5 { // interface: name privkey pubkey port fwmark
			port, _ := strconv.Atoi(f[3])
			idx[f[0]] = len(out)
			out = append(out, Tunnel{Name: f[0], Key: f[2], Port: port, Peers: []Peer{}})
			continue
		}
		if len(f) < 9 {
			continue
		}
		// Peer: name pubkey psk endpoint allowed-ips handshake rx tx keepalive
		i, ok := idx[f[0]]
		if !ok {
			continue
		}
		p := Peer{Key: f[1], Networks: []string{}}
		if f[3] != "(none)" {
			p.Endpoint = f[3]
		}
		if f[4] != "(none)" {
			p.Networks = strings.Split(f[4], ",")
		}
		p.Handshake, _ = strconv.ParseInt(f[5], 10, 64)
		p.Received, _ = strconv.ParseInt(f[6], 10, 64)
		p.Sent, _ = strconv.ParseInt(f[7], 10, 64)
		p.Keepalive, _ = strconv.Atoi(f[8])
		p.Connected = p.Handshake > 0 && now.Unix()-p.Handshake < 180
		out[i].Peers = append(out[i].Peers, p)
	}
	return out
}

// ParseTC summarises `tc qdisc show dev X` ("" = no throttle).
func ParseTC(text string) string {
	for _, l := range strings.Split(text, "\n") {
		f := strings.Fields(l)
		if len(f) < 2 || f[0] != "qdisc" {
			continue
		}
		switch f[1] {
		case "noqueue", "pfifo_fast", "fq_codel", "mq", "fq":
			continue
		}
		s := f[1]
		for i := 2; i+1 < len(f); i++ {
			if f[i] == "rate" {
				s += " " + f[i+1]
				break
			}
		}
		return s
	}
	return ""
}

// ---------------- systemd ----------------

// Unit: state of a systemd unit.
type Unit struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Active      string `json:"active"` // active, inactive, activating, failed
	Below       string `json:"below"`
	Result      string `json:"result,omitempty"`
	Start       int64  `json:"start,omitempty"` // last start (service)
	End         int64  `json:"end,omitempty"`
	Next        int64  `json:"next,omitempty"` // Timer
	Last        int64  `json:"last,omitempty"` // Timer
}

type unitJSON struct {
	Unit        string `json:"unit"`
	Active      string `json:"active"`
	Sub         string `json:"sub"`
	Description string `json:"description"`
}

type timerJSON struct {
	Unit string `json:"unit"`
	Next int64  `json:"next"`
	Last int64  `json:"last"`
}

// ParseUnits reads `systemctl list-units --all -o json`.
func ParseUnits(data []byte) ([]Unit, error) {
	var l []unitJSON
	if err := json.Unmarshal(data, &l); err != nil {
		return nil, err
	}
	out := make([]Unit, 0, len(l))
	for _, u := range l {
		out = append(out, Unit{Name: u.Unit, Description: u.Description, Active: u.Active, Below: u.Sub})
	}
	return out, nil
}

// ParseTimers reads `systemctl list-timers --all -o json` (microseconds).
func ParseTimers(data []byte) (map[string][2]int64, error) {
	var l []timerJSON
	if err := json.Unmarshal(data, &l); err != nil {
		return nil, err
	}
	m := map[string][2]int64{}
	for _, t := range l {
		m[t.Unit] = [2]int64{t.Next / 1e6, t.Last / 1e6}
	}
	return m, nil
}

// ParseShow reads `systemctl show --timestamp=unix -p …` (blocks per unit).
func ParseShow(text string) map[string]map[string]string {
	out := map[string]map[string]string{}
	cur := map[string]string{}
	flush := func() {
		if id := cur["Id"]; id != "" {
			out[id] = cur
		}
		cur = map[string]string{}
	}
	for _, l := range strings.Split(text, "\n") {
		if strings.TrimSpace(l) == "" {
			flush()
			continue
		}
		if k, v, ok := strings.Cut(l, "="); ok {
			cur[k] = v
		}
	}
	flush()
	return out
}

func unixStamp(v string) int64 {
	n, _ := strconv.ParseInt(strings.TrimPrefix(v, "@"), 10, 64)
	return n
}

// ---------------- Kopia jobs ----------------

// Spur: timestamp file of a job (/var/lib/kopia/<job>.ok).
type Spur struct {
	File    string `json:"file"`
	Present bool   `json:"present"`
	At      int64  `json:"time,omitempty"`
}

// Job: a Kopia backup job (units kopia-<name>.service/.timer).
type Job struct {
	Name       string `json:"name"`
	Service    *Unit  `json:"service,omitempty"`
	Timer      *Unit  `json:"timer,omitempty"`
	Check      *Unit  `json:"check,omitempty"`
	CheckTimer *Unit  `json:"check_timer,omitempty"`
	Spur       Spur   `json:"trace"`
	Sample     Spur   `json:"sample"`
	Running    bool   `json:"running"`
	Level      string `json:"level"` // ok, warnung, kritisch, info
}

// Partner: status page of the backup partner.
type Partner struct {
	At        int64    `json:"time"`
	WireGuard bool     `json:"wireguard"` // wg present
	Tunnel    []Tunnel `json:"tunnel"`
	Jobs      []Job    `json:"jobs"`
	Services  []Unit   `json:"services"` // tunnel-* units
	Failure   []string `json:"error"`
}

var jobRe = regexp.MustCompile(`^kopia-([A-Za-z0-9_.@-]+?)(-pruefen)?\.(service|timer)$`)

// Jobs groups kopia-* units and rates the trace (30 h warning,
// 72 h critical; if the job is running right now, only a hint).
func Jobs(units []Unit, spurDir string, now time.Time) []Job {
	m := map[string]*Job{}
	var names []string
	for i := range units {
		u := units[i]
		mm := jobRe.FindStringSubmatch(u.Name)
		if mm == nil {
			continue
		}
		a, ok := m[mm[1]]
		if !ok {
			a = &Job{Name: mm[1]}
			m[mm[1]] = a
			names = append(names, mm[1])
		}
		switch {
		case mm[2] == "" && mm[3] == "service":
			a.Service = &u
		case mm[2] == "" && mm[3] == "timer":
			a.Timer = &u
		case mm[3] == "service":
			a.Check = &u
		default:
			a.CheckTimer = &u
		}
	}
	sort.Strings(names)
	out := make([]Job, 0, len(names))
	for _, n := range names {
		a := m[n]
		a.Spur = spur(filepath.Join(spurDir, n+".ok"))
		a.Sample = spur(filepath.Join(spurDir, n+".geprueft"))
		a.Running = a.Service != nil && (a.Service.Active == "activating" || a.Service.Active == "active" && a.Service.Below == "running")
		alter := now.Unix() - a.Spur.At
		switch {
		case a.Service != nil && a.Service.Active == "failed":
			a.Level = LevelCritical
		case !a.Spur.Present || alter > 30*3600:
			a.Level = LevelWarning
			if a.Running {
				a.Level = LevelNote
			} else if a.Spur.Present && alter > 72*3600 {
				a.Level = LevelCritical
			}
		default:
			a.Level = LevelOK
		}
		out = append(out, *a)
	}
	return out
}

func spur(p string) Spur {
	s := Spur{File: p}
	if st, err := os.Stat(p); err == nil {
		s.Present, s.At = true, st.ModTime().Unix()
	}
	return s
}

// LiesPartner collects the state (as root: wg show, /var/lib/kopia).
// run executes programs (sysexec.Run, a fake in tests).
func LiesPartner(ctx context.Context, run sysexec.Cmd, spurDir string, now time.Time) Partner {
	p := Partner{At: now.Unix(), Tunnel: []Tunnel{}, Jobs: []Job{}, Services: []Unit{}, Failure: []string{}}
	if out, err := run(ctx, "", "wg", "show", "all", "dump"); err == nil {
		p.WireGuard = true
		p.Tunnel = ParseWGDump(out, now)
		for i := range p.Tunnel {
			if t, err := run(ctx, "", "tc", "qdisc", "show", "dev", p.Tunnel[i].Name); err == nil {
				p.Tunnel[i].Throttle = ParseTC(t)
			}
		}
	} else if !strings.Contains(err.Error(), "executable file not found") {
		p.WireGuard = true
		p.Failure = append(p.Failure, "wg: "+err.Error())
	}
	if p.Tunnel == nil {
		p.Tunnel = []Tunnel{}
	}
	out, err := run(ctx, "", "systemctl", "list-units", "--all", "--no-pager", "-o", "json", "kopia-*", "tunnel-*")
	if err != nil {
		p.Failure = append(p.Failure, "systemctl: "+err.Error())
		return p
	}
	units, err := ParseUnits([]byte(out))
	if err != nil {
		p.Failure = append(p.Failure, "systemctl: "+err.Error())
		return p
	}
	if t, err := run(ctx, "", "systemctl", "list-timers", "--all", "--no-pager", "-o", "json", "kopia-*", "tunnel-*"); err == nil {
		if tm, err := ParseTimers([]byte(t)); err == nil {
			for i := range units {
				if v, ok := tm[units[i].Name]; ok {
					units[i].Next, units[i].Last = v[0], v[1]
				}
			}
		}
	}
	var services []string
	for _, u := range units {
		if strings.HasSuffix(u.Name, ".service") {
			services = append(services, u.Name)
		}
	}
	if len(services) > 0 {
		args := append([]string{"show", "--timestamp=unix", "-p", "Id,Result,ExecMainStartTimestamp,ExecMainExitTimestamp"}, services...)
		if s, err := run(ctx, "", "systemctl", args...); err == nil {
			show := ParseShow(s)
			for i := range units {
				if v, ok := show[units[i].Name]; ok {
					units[i].Result = v["Result"]
					units[i].Start = unixStamp(v["ExecMainStartTimestamp"])
					units[i].End = unixStamp(v["ExecMainExitTimestamp"])
				}
			}
		}
	}
	p.Jobs = Jobs(units, spurDir, now)
	for _, u := range units {
		if strings.HasPrefix(u.Name, "tunnel-") {
			p.Services = append(p.Services, u)
		}
	}
	return p
}
