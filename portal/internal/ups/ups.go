// Package ups reads an uninterruptible power supply from a NUT server (upsd)
// over the plain-text network protocol (TCP, default port 3493) and writes the
// status file /run/ananas/ups.json for other components (nasmelder).
package ups

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"nasportal/internal/config"
	"nasportal/internal/model"
)

// Timeout bounds one query (connect, send, read).
const Timeout = 4 * time.Second

// Vars returns all variables of one UPS (LIST VAR <name>).
func Vars(ctx context.Context, host string, port int, name string) (map[string]string, error) {
	d := net.Dialer{Timeout: Timeout}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(Timeout))
	if _, err := fmt.Fprintf(conn, "LIST VAR %s\nLOGOUT\n", name); err != nil {
		return nil, err
	}
	return ParseList(bufio.NewReader(conn), name)
}

// Get returns one variable (GET VAR <name> <var>).
func Get(ctx context.Context, host string, port int, name, variable string) (string, error) {
	d := net.Dialer{Timeout: Timeout}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return "", err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(Timeout))
	if _, err := fmt.Fprintf(conn, "GET VAR %s %s\nLOGOUT\n", name, variable); err != nil {
		return "", err
	}
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		return "", err
	}
	line = strings.TrimRight(line, "\r\n")
	if strings.HasPrefix(line, "ERR ") {
		return "", fmt.Errorf("nut: %s", strings.TrimPrefix(line, "ERR "))
	}
	f := splitFields(line)
	if len(f) < 4 || f[0] != "VAR" {
		return "", fmt.Errorf("nut: unexpected answer %q", line)
	}
	return f[3], nil
}

// ParseList reads a LIST VAR answer ("BEGIN LIST VAR x", "VAR x name "value"",
// "END LIST VAR x").
func ParseList(r *bufio.Reader, name string) (map[string]string, error) {
	vars := map[string]string{}
	begun := false
	for {
		line, err := r.ReadString('\n')
		line = strings.TrimRight(line, "\r\n")
		switch {
		case strings.HasPrefix(line, "ERR "):
			return nil, fmt.Errorf("nut: %s", strings.TrimPrefix(line, "ERR "))
		case strings.HasPrefix(line, "BEGIN LIST VAR"):
			begun = true
		case strings.HasPrefix(line, "END LIST VAR"):
			return vars, nil
		case begun && strings.HasPrefix(line, "VAR "):
			if f := splitFields(line); len(f) >= 4 {
				vars[f[2]] = f[3]
			}
		}
		if err != nil {
			if begun && len(vars) > 0 {
				return nil, fmt.Errorf("nut: answer cut off")
			}
			return nil, fmt.Errorf("nut: no answer (%v)", err)
		}
	}
}

// splitFields splits a protocol line into words; a double-quoted word may
// contain spaces and the escapes \" and \\.
func splitFields(s string) []string {
	var out []string
	for i := 0; i < len(s); {
		if s[i] == ' ' {
			i++
			continue
		}
		var b strings.Builder
		if s[i] == '"' {
			i++
			for i < len(s) && s[i] != '"' {
				if s[i] == '\\' && i+1 < len(s) {
					i++
				}
				b.WriteByte(s[i])
				i++
			}
			i++
		} else {
			for i < len(s) && s[i] != ' ' {
				b.WriteByte(s[i])
				i++
			}
		}
		out = append(out, b.String())
	}
	return out
}

// State maps NUT variables to the portal's UPS state.
func State(vars map[string]string) model.UPSState {
	st := model.UPSState{StatusRaw: vars["ups.status"]}
	tokens := strings.Fields(st.StatusRaw)
	has := func(x string) bool {
		for _, t := range tokens {
			if t == x {
				return true
			}
		}
		return false
	}
	switch {
	case has("LB"):
		st.Status = "LB"
	case has("OB"):
		st.Status = "OB"
	case has("OL"):
		st.Status = "OL"
	default:
		st.Status = "unknown"
	}
	st.Charge = num(vars["battery.charge"])
	st.Load = num(vars["ups.load"])
	st.Voltage = num(vars["input.voltage"])
	if r := num(vars["battery.runtime"]); r != nil {
		v := int(*r)
		st.Runtime = &v
	}
	st.Model = strings.TrimSpace(vars["device.mfr"] + " " + vars["device.model"])
	if st.Model == "" {
		st.Model = vars["ups.model"]
	}
	return st
}

func num(s string) *float64 {
	if s == "" {
		return nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return nil
	}
	return &v
}

// Evaluate builds the API/status-file object from a state and the thresholds.
func Evaluate(cfg config.UPS, st model.UPSState, now time.Time) model.UPS {
	u := model.UPS{Enabled: true, Available: true, Time: now.Unix(), State: &st,
		OnBattery: st.Status == "OB" || st.Status == "LB", LowBattery: st.Status == "LB",
		ShutdownOrder: append([]string{}, cfg.ShutdownOrder...)}
	if u.OnBattery {
		low := u.LowBattery ||
			(st.Charge != nil && *st.Charge <= float64(cfg.LowBatteryPercent)) ||
			(st.Runtime != nil && *st.Runtime <= cfg.RuntimeMinSeconds)
		u.ShutdownRecommended = low
	}
	return u
}

// Read queries the NUT server once.
func Read(ctx context.Context, cfg config.UPS, now time.Time) model.UPS {
	vars, err := Vars(ctx, cfg.NutHost, cfg.NutPort, cfg.UPSName)
	if err != nil {
		return model.UPS{Enabled: true, Time: now.Unix(), Error: err.Error(), ShutdownOrder: append([]string{}, cfg.ShutdownOrder...)}
	}
	return Evaluate(cfg, State(vars), now)
}

// WriteStatus writes the status file atomically (mode 0644, folder 0755).
func WriteStatus(path string, u model.UPS) error {
	if path == "" {
		return nil
	}
	data, err := json.MarshalIndent(u, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".ups-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Poller reads the UPS regularly, keeps the latest result and writes the
// status file.
type Poller struct {
	cfg  config.UPS
	logf func(string, ...any)
	mu   sync.Mutex
	last model.UPS
}

func NewPoller(cfg config.UPS, logf func(string, ...any)) *Poller {
	return &Poller{cfg: cfg, logf: logf, last: model.UPS{Enabled: true, Error: "not read yet"}}
}

// Latest returns the newest result.
func (p *Poller) Latest() model.UPS {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.last
}

func (p *Poller) store(u model.UPS) {
	p.mu.Lock()
	p.last = u
	p.mu.Unlock()
}

// Interval between two queries.
const Interval = 10 * time.Second

// Run polls until ctx ends.
func (p *Poller) Run(ctx context.Context) {
	failed := false
	for {
		u := Read(ctx, p.cfg, time.Now())
		p.store(u)
		if err := WriteStatus(p.cfg.StatusFile, u); err != nil && !failed {
			failed = true
			if p.logf != nil {
				p.logf("ups: status file %s: %v", p.cfg.StatusFile, err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(Interval):
		}
	}
}
