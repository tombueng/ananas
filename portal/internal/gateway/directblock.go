package gateway

// "Block direct access": a VM on the bridge is reachable on the LAN directly,
// the gateway only protects the way through nginx. With Service.BlockDirect
// (off by default) a rule in an own nft table drops forwarded traffic to the
// VM's web port(s) unless it comes from this machine. The rules are generated
// here without running anything; DirectApply loads them with a fall-back timer.
//
//	table inet gw_vm
//	delete table inet gw_vm
//	table inet gw_vm {
//	    chain forward {
//	        type filter hook forward priority filter; policy accept;
//	        ip daddr 192.168.1.147 tcp dport { 8123 } ip saddr != { 192.168.1.52 } drop comment "gw vm-homeassistant"
//	    }
//	}
//
// "table X / delete table X" is the idempotent idiom: the whole table is
// replaced in one atomic "nft -f", and the same two lines alone remove it.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"nasportal/internal/fsx"
)

// DirectParams are the facts the rules are generated from.
type DirectParams struct {
	Family string   // inet (default) | bridge
	Table  string   // default gw_vm
	Allow  []string // sources that keep access: this machine's addresses (IPs or CIDRs)
}

var nftNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,31}$`)

func (p DirectParams) norm() (DirectParams, error) {
	if p.Family == "" {
		p.Family = "inet"
	}
	if p.Table == "" {
		p.Table = "gw_vm"
	}
	if p.Family != "inet" && p.Family != "bridge" {
		return p, fmt.Errorf("nft family %q", p.Family)
	}
	if !nftNameRe.MatchString(p.Table) {
		return p, fmt.Errorf("nft table %q", p.Table)
	}
	for _, a := range p.Allow {
		if _, err := netip.ParsePrefix(a); err != nil {
			if _, err := netip.ParseAddr(a); err != nil {
				return p, fmt.Errorf("allowed source %q", a)
			}
		}
	}
	return p, nil
}

// BlockableTarget returns the address and port of a service target when the
// direct way can be blocked: an IP literal that is not this machine.
func BlockableTarget(d Service) (netip.Addr, int, error) {
	h, ps, err := net.SplitHostPort(d.Target)
	if err != nil {
		return netip.Addr{}, 0, fmt.Errorf("target %q is not host:port", d.Target)
	}
	a, err := netip.ParseAddr(strings.Trim(h, "[]"))
	if err != nil {
		return netip.Addr{}, 0, fmt.Errorf("target %q: blocking needs an IP address, not a name", d.Target)
	}
	if a.IsLoopback() || a.IsUnspecified() {
		return netip.Addr{}, 0, fmt.Errorf("target %q is this machine, nothing to block", d.Target)
	}
	port, _ := strconv.Atoi(ps)
	if port < 1 || port > 65535 {
		return netip.Addr{}, 0, fmt.Errorf("target port %q", ps)
	}
	return a.Unmap(), port, nil
}

// DirectPorts lists the ports of a service the block covers (sorted).
func DirectPorts(d Service) ([]int, error) {
	_, port, err := BlockableTarget(d)
	if err != nil {
		return nil, err
	}
	set := map[int]bool{port: true}
	for _, p := range d.BlockPorts {
		if p < 1 || p > 65535 {
			return nil, fmt.Errorf("port %d out of range", p)
		}
		set[p] = true
	}
	var out []int
	for p := range set {
		out = append(out, p)
	}
	sort.Ints(out)
	return out, nil
}

// DirectBlockRules renders the nft file for all services that have
// BlockDirect on and run behind the gateway (Enabled). Without any service
// the file only removes the table. Nothing is executed.
func DirectBlockRules(services []Service, p DirectParams) (string, error) {
	p, err := p.norm()
	if err != nil {
		return "", err
	}
	tbl := p.Family + " " + p.Table
	var b strings.Builder
	w := func(f string, a ...any) { fmt.Fprintf(&b, f+"\n", a...) }
	w("# Written by the nasportal app gateway (block direct access). Do not edit.")
	w("table %s", tbl)
	w("delete table %s", tbl)
	var rules []string
	sorted := append([]Service(nil), services...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].ID < sorted[j].ID })
	for _, d := range sorted {
		if !d.BlockDirect || !d.Enabled {
			continue
		}
		if !ValidID(d.ID) {
			return "", fmt.Errorf("invalid id %q", d.ID)
		}
		if d.Kind == "app" {
			return "", fmt.Errorf("%s: catalogue apps listen on 127.0.0.1 behind the gateway, nothing to block", d.ID)
		}
		addr, _, err := BlockableTarget(d)
		if err != nil {
			return "", fmt.Errorf("%s: %w", d.ID, err)
		}
		ports, err := DirectPorts(d)
		if err != nil {
			return "", fmt.Errorf("%s: %w", d.ID, err)
		}
		ps := make([]string, len(ports))
		for i, x := range ports {
			ps[i] = strconv.Itoa(x)
		}
		proto, saddr := "ip", ""
		if addr.Is6() {
			proto = "ip6"
		}
		var allow []string
		for _, a := range p.Allow {
			if pr, err := netip.ParsePrefix(a); err == nil {
				if pr.Addr().Unmap().Is6() == addr.Is6() {
					allow = append(allow, pr.String())
				}
			} else if ad, _ := netip.ParseAddr(a); ad.Unmap().Is6() == addr.Is6() {
				allow = append(allow, ad.Unmap().String())
			}
		}
		sort.Strings(allow)
		if len(allow) > 0 {
			saddr = fmt.Sprintf(" %s saddr != { %s }", proto, strings.Join(allow, ", "))
		}
		rules = append(rules, fmt.Sprintf("        %s daddr %s tcp dport { %s }%s drop comment \"gw %s\"", proto, addr, strings.Join(ps, ", "), saddr, d.ID))
	}
	if len(rules) == 0 {
		return b.String(), nil
	}
	w("table %s {", tbl)
	w("    chain forward {")
	w("        type filter hook forward priority filter; policy accept;")
	for _, r := range rules {
		w("%s", r)
	}
	w("    }")
	w("}")
	return b.String(), nil
}

// RemoveRules is the file that only removes the table.
func RemoveRules(p DirectParams) (string, error) { return DirectBlockRules(nil, p) }

// ---- applying with fall-back ----

// DirectTimerUnit is the transient unit that reverts an unconfirmed change.
const DirectTimerUnit = "nasportal-gw-direct-rollback"

// DirectStatus is what the page shows about the direct-access block.
type DirectStatus struct {
	Rules    string    `json:"rules"`              // what the stored switches would load
	Blocked  []string  `json:"blocked"`            // "vm-homeassistant 192.168.1.147:8123"
	Pending  bool      `json:"pending"`            // loaded, not confirmed yet
	Deadline time.Time `json:"deadline,omitempty"` // automatic fall-back at this time
	Loaded   bool      `json:"loaded"`             // confirmed rules are in place
}

type directPending struct {
	Deadline time.Time `json:"deadline"`
}

func (m *Manager) directPaths() (rules, confirmed, pending string) {
	return m.DirectFile, m.DirectFile + ".confirmed", m.DirectFile + ".pending"
}

func (m *Manager) directServices() ([]Service, error) {
	st, err := m.Store.Load()
	if err != nil {
		return nil, err
	}
	var out []Service
	for _, s := range st.List() {
		if s.BlockDirect && s.Enabled {
			out = append(out, s)
		}
	}
	return out, nil
}

// DirectPreview renders what DirectApply would load, and says what the
// switches currently mean. Runs nothing.
func (m *Manager) DirectPreview() (DirectStatus, error) {
	svcs, err := m.directServices()
	if err != nil {
		return DirectStatus{}, err
	}
	rules, err := DirectBlockRules(svcs, m.Direct)
	if err != nil {
		return DirectStatus{}, err
	}
	out := DirectStatus{Rules: rules, Blocked: []string{}}
	for _, s := range svcs {
		if a, _, err := BlockableTarget(s); err == nil {
			ports, _ := DirectPorts(s)
			for _, p := range ports {
				out.Blocked = append(out.Blocked, fmt.Sprintf("%s %s", s.ID, net.JoinHostPort(a.String(), strconv.Itoa(p))))
			}
		}
	}
	_, conf, pend := m.directPaths()
	if _, err := os.Stat(conf); err == nil {
		out.Loaded = true
	}
	var dp directPending
	if b, err := os.ReadFile(pend); err == nil && json.Unmarshal(b, &dp) == nil {
		out.Pending, out.Deadline = true, dp.Deadline
	}
	return out, nil
}

func (m *Manager) nft(ctx context.Context, args ...string) error {
	if m.Run == nil {
		return errors.New("nft is not available on this machine")
	}
	if out, err := m.Run(ctx, "nft", args...); err != nil {
		return fmt.Errorf("nft %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(out))
	}
	return nil
}

// DirectApply loads the rules and arms a fall-back timer (a transient
// systemd unit that runs `<self> gateway direct-block revert --config
// <cfg>`); the change stays only when DirectConfirm comes in time. With no
// service switched on it removes the table at once (no timer needed).
func (m *Manager) DirectApply(ctx context.Context, seconds int, self, cfgPath string) (DirectStatus, error) {
	opMu.Lock()
	defer opMu.Unlock()
	if m.DirectFile == "" {
		return DirectStatus{}, errors.New("direct block: no state file configured")
	}
	if _, _, pend := m.directPaths(); fileExists(pend) {
		return DirectStatus{}, errors.New("a change is waiting for confirmation; confirm or revert it first")
	}
	if seconds < 20 || seconds > 600 {
		seconds = 90
	}
	prev, err := m.DirectPreview()
	if err != nil {
		return prev, err
	}
	rules, _, pend := m.directPaths()
	if len(prev.Blocked) == 0 {
		return m.removeTable(ctx)
	}
	if err := os.MkdirAll(filepath.Dir(rules), 0o755); err != nil {
		return prev, err
	}
	if err := fsx.WriteFileAtomic(rules, []byte(prev.Rules), 0o600); err != nil {
		return prev, err
	}
	if err := m.nft(ctx, "-c", "-f", rules); err != nil {
		return prev, fmt.Errorf("rules rejected, nothing loaded: %w", err)
	}
	deadline := m.now().Add(time.Duration(seconds) * time.Second).UTC().Truncate(time.Second)
	if self != "" {
		args := []string{"--unit=" + DirectTimerUnit, "--on-active=" + strconv.Itoa(seconds), "--timer-property=AccuracySec=1s", "--", self, "gateway", "direct-block", "revert"}
		if cfgPath != "" {
			args = append(args, "--config", cfgPath)
		}
		if m.Run == nil {
			return prev, errors.New("no way to arm the fall-back timer, nothing loaded")
		}
		if out, err := m.Run(ctx, "systemd-run", args...); err != nil {
			return prev, fmt.Errorf("fall-back timer could not be armed, nothing loaded: %v: %s", err, strings.TrimSpace(out))
		}
	}
	if err := m.nft(ctx, "-f", rules); err != nil {
		_, _ = m.Run(ctx, "systemctl", "stop", DirectTimerUnit+".timer")
		return prev, err
	}
	b, _ := json.Marshal(directPending{Deadline: deadline})
	if err := fsx.WriteFileAtomic(pend, b, 0o600); err != nil {
		return prev, err
	}
	prev.Pending, prev.Deadline = true, deadline
	return prev, nil
}

// DirectConfirm keeps the loaded rules: stops the timer and remembers the
// file as the state to return to.
func (m *Manager) DirectConfirm(ctx context.Context) (DirectStatus, error) {
	opMu.Lock()
	defer opMu.Unlock()
	rules, conf, pend := m.directPaths()
	if !fileExists(pend) {
		return DirectStatus{}, errors.New("nothing is waiting for confirmation")
	}
	if m.Run != nil {
		if out, err := m.Run(ctx, "systemctl", "stop", DirectTimerUnit+".timer"); err != nil {
			return DirectStatus{}, fmt.Errorf("could not stop the fall-back timer: %v: %s", err, strings.TrimSpace(out))
		}
	}
	b, err := os.ReadFile(rules)
	if err != nil {
		return DirectStatus{}, err
	}
	if err := fsx.WriteFileAtomic(conf, b, 0o600); err != nil {
		return DirectStatus{}, err
	}
	_ = os.Remove(pend)
	return m.DirectPreview()
}

// DirectRevert goes back to the last confirmed rules, or removes the table
// when there are none (also what the fall-back timer runs). Idempotent.
func (m *Manager) DirectRevert(ctx context.Context) (DirectStatus, error) {
	opMu.Lock()
	defer opMu.Unlock()
	rules, conf, pend := m.directPaths()
	if m.Run != nil {
		_, _ = m.Run(ctx, "systemctl", "stop", DirectTimerUnit+".timer")
	}
	b, err := os.ReadFile(conf)
	if err != nil {
		return m.removeTable(ctx)
	}
	if err := m.nft(ctx, "-f", conf); err != nil {
		return DirectStatus{}, err
	}
	_ = fsx.WriteFileAtomic(rules, b, 0o600)
	_ = os.Remove(pend)
	return m.DirectPreview()
}

// removeTable deletes the nft table and forgets the stored rules.
func (m *Manager) removeTable(ctx context.Context) (DirectStatus, error) {
	rules, conf, pend := m.directPaths()
	rm, err := RemoveRules(m.Direct)
	if err != nil {
		return DirectStatus{}, err
	}
	tmp := rules + ".remove"
	if err := os.MkdirAll(filepath.Dir(tmp), 0o755); err != nil {
		return DirectStatus{}, err
	}
	if err := fsx.WriteFileAtomic(tmp, []byte(rm), 0o600); err != nil {
		return DirectStatus{}, err
	}
	defer os.Remove(tmp)
	if err := m.nft(ctx, "-f", tmp); err != nil {
		return DirectStatus{}, err
	}
	for _, p := range []string{conf, pend, rules} {
		_ = os.Remove(p)
	}
	return m.DirectPreview()
}

// DirectRestore loads the confirmed rules (boot); no timer. Nothing to do
// when there are none.
func (m *Manager) DirectRestore(ctx context.Context) error {
	opMu.Lock()
	defer opMu.Unlock()
	_, conf, _ := m.directPaths()
	if !fileExists(conf) {
		return nil
	}
	return m.nft(ctx, "-f", conf)
}

func fileExists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}
