package priv

// Task manager: end a process (SIGTERM, or SIGKILL when it does not react).
// Only the root helper may signal processes of other users. Protected: PID 1,
// kernel threads, the helper itself and its parent, the portal, systemd and
// the journal, D-Bus. The caller names the process it saw (comm); if the PID
// now belongs to another program, nothing happens (PID reuse).

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"

	"nasportal/internal/model"
	"nasportal/internal/processes"
)

// ProzessArgs: which process, which signal ("term" or "kill"), expected name.
// For units: Einheit and Aktion ("restart" or "stop"), Zusatz = the extra
// confirmation for critical units. For the priority: Nice (-10 … 19).
type ProcessArgs struct {
	PID    int    `json:"pid"`
	Name   string `json:"name"`
	Signal string `json:"signal,omitempty"`
	Unit   string `json:"unit,omitempty"`
	Action string `json:"action,omitempty"`
	Extra  bool   `json:"extra,omitempty"`
	Nice   int    `json:"nice,omitempty"`
}

// ProzessBackend is the privileged operation of the task manager.
type ProcessBackend interface {
	ProcessSignal(ctx context.Context, a ProcessArgs) error
	ProcessUnit(ctx context.Context, a ProcessArgs) error
	ProcessNice(ctx context.Context, a ProcessArgs) error
	// read only: I/O and open files of all processes, details of one
	ProcessIO(ctx context.Context) (map[int]processes.ProcIO, error)
	ProcessDetail(ctx context.Context, pid int) (processes.Detail, error)
}

var (
	_ ProcessBackend = (*Direct)(nil)
	_ ProcessBackend = Client{}
)

// GeschuetzteProzesse never get a signal from the portal.
var ProtectedProcesses = map[string]bool{
	"systemd": true, "init": true, "systemd-journal": true, "systemd-udevd": true, "systemd-logind": true,
	"dbus-daemon": true, "dbus-broker": true, "nasportal": true, "kthreadd": true,
}

func init() {
	adminOps["proc.unit"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		pb, ok := b.(ProcessBackend)
		if !ok || a.Process == nil {
			return nil, model.Errorf(model.KindUnavailable, "the helper cannot manage services")
		}
		return none(pb.ProcessUnit(ctx, *a.Process))
	}}
	adminOps["proc.nice"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		pb, ok := b.(ProcessBackend)
		if !ok || a.Process == nil {
			return nil, model.Errorf(model.KindUnavailable, "the helper cannot change priorities")
		}
		return none(pb.ProcessNice(ctx, *a.Process))
	}}
	adminOps["proc.io"] = opDef{false, func(ctx context.Context, b Backend, a Args) (any, error) {
		pb, ok := b.(ProcessBackend)
		if !ok {
			return nil, model.Errorf(model.KindUnavailable, "the helper cannot read process I/O")
		}
		return pb.ProcessIO(ctx)
	}}
	adminOps["proc.detail"] = opDef{false, func(ctx context.Context, b Backend, a Args) (any, error) {
		pb, ok := b.(ProcessBackend)
		if !ok || a.Process == nil {
			return nil, model.Errorf(model.KindUnavailable, "the helper cannot read process details")
		}
		return pb.ProcessDetail(ctx, a.Process.PID)
	}}
	adminOps["proc.signal"] = opDef{true, func(ctx context.Context, b Backend, a Args) (any, error) {
		pb, ok := b.(ProcessBackend)
		if !ok {
			return nil, model.Errorf(model.KindUnavailable, "the helper cannot end processes")
		}
		if a.Process == nil {
			return nil, model.Errorf(model.KindInvalid, "missing process")
		}
		return none(pb.ProcessSignal(ctx, *a.Process))
	}}
}

func (c Client) ProcessUnit(ctx context.Context, a ProcessArgs) error {
	return c.call(ctx, "proc.unit", Args{Process: &a}, nil)
}

func (c Client) ProcessNice(ctx context.Context, a ProcessArgs) error {
	return c.call(ctx, "proc.nice", Args{Process: &a}, nil)
}

func (c Client) ProcessIO(ctx context.Context) (map[int]processes.ProcIO, error) {
	var out map[int]processes.ProcIO
	err := c.call(ctx, "proc.io", Args{}, &out)
	return out, err
}

func (c Client) ProcessDetail(ctx context.Context, pid int) (processes.Detail, error) {
	var out processes.Detail
	err := c.call(ctx, "proc.detail", Args{Process: &ProcessArgs{PID: pid}}, &out)
	return out, err
}

func (c Client) ProcessSignal(ctx context.Context, a ProcessArgs) error {
	return c.call(ctx, "proc.signal", Args{Process: &a}, nil)
}

// PruefeProzess checks a request against /proc (root: "/proc" in production).
func CheckProcess(root string, a ProcessArgs, self, parents int) (syscall.Signal, error) {
	var sig syscall.Signal
	switch a.Signal {
	case "term":
		sig = syscall.SIGTERM
	case "kill":
		sig = syscall.SIGKILL
	default:
		return 0, model.Errorf(model.KindInvalid, "unknown signal %q", a.Signal)
	}
	if err := checkTarget(root, a, self, parents); err != nil {
		return 0, err
	}
	return sig, nil
}

// pruefeZiel: the process must still be the one the caller saw, and it must
// not be protected.
func checkTarget(root string, a ProcessArgs, self, parents int) error {
	if a.PID <= 1 || a.PID == self || a.PID == parents {
		return model.Errorf(model.KindDenied, "this process is protected")
	}
	dir := filepath.Join(root, strconv.Itoa(a.PID))
	stat, err := os.ReadFile(filepath.Join(dir, "stat"))
	if err != nil {
		return model.Errorf(model.KindNotFound, "process %d is no longer running", a.PID)
	}
	i := bytes.IndexByte(stat, '(')
	j := bytes.LastIndexByte(stat, ')')
	if i < 0 || j < i {
		return model.Errorf(model.KindNotFound, "process %d is no longer running", a.PID)
	}
	comm := string(stat[i+1 : j])
	f := strings.Fields(string(stat[j+1:]))
	if len(f) > 1 && f[1] == "2" {
		return model.Errorf(model.KindDenied, "kernel threads cannot be ended")
	}
	if cmd, _ := os.ReadFile(filepath.Join(dir, "cmdline")); len(cmd) == 0 {
		return model.Errorf(model.KindDenied, "kernel threads cannot be ended")
	}
	if a.Name != comm {
		return model.Errorf(model.KindConflict, "process %d is now %q, not %q – nothing done", a.PID, comm, a.Name)
	}
	if ProtectedProcesses[comm] {
		return model.Errorf(model.KindDenied, "%s is protected", comm)
	}
	return nil
}

// ProzessSignal sends the signal after the checks.
func (d *Direct) ProcessSignal(_ context.Context, a ProcessArgs) error {
	sig, err := CheckProcess("/proc", a, os.Getpid(), os.Getppid())
	if err != nil {
		return err
	}
	if err := syscall.Kill(a.PID, sig); err != nil {
		return model.Errorf(model.KindUnavailable, "signal to %d: %v", a.PID, err)
	}
	return nil
}

// ---- priority ----

// PruefeNice validates a priority change.
func CheckNice(root string, a ProcessArgs, self, parents int) error {
	if a.Nice < -10 || a.Nice > 19 {
		return model.Errorf(model.KindInvalid, "priority must be between -10 and 19")
	}
	return checkTarget(root, a, self, parents)
}

// ProzessNice sets the nice value of all threads of the process.
func (d *Direct) ProcessNice(_ context.Context, a ProcessArgs) error {
	if err := CheckNice("/proc", a, os.Getpid(), os.Getppid()); err != nil {
		return err
	}
	tasks, _ := os.ReadDir(filepath.Join("/proc", strconv.Itoa(a.PID), "task"))
	if len(tasks) == 0 {
		return model.Errorf(model.KindNotFound, "process %d is no longer running", a.PID)
	}
	for _, t := range tasks {
		tid, err := strconv.Atoi(t.Name())
		if err != nil {
			continue
		}
		if err := syscall.Setpriority(syscall.PRIO_PROCESS, tid, a.Nice); err != nil && err != syscall.ESRCH {
			return model.Errorf(model.KindUnavailable, "priority of %d: %v", a.PID, err)
		}
	}
	return nil
}

// ---- systemd units ----

var unitRe = regexp.MustCompile(`^[A-Za-z0-9:_.@\\-]{1,100}\.service$`)

// EinheitGesperrt: units the portal never stops or restarts.
func UnitBlocked(u string) bool {
	switch u {
	case "nasportal-helper.service", "dbus.service", "dbus-broker.service", "init.scope", "polkit.service", "rescue.service", "emergency.service":
		return true
	}
	return strings.HasPrefix(u, "systemd-") || strings.HasPrefix(u, "user@") || strings.HasPrefix(u, "user-runtime-dir@") ||
		strings.HasPrefix(u, "getty@") || strings.HasPrefix(u, "serial-getty@")
}

// EinheitKritisch: units that need the extra confirmation.
func UnitCritical(u string) bool {
	switch u {
	case "ssh.service", "sshd.service", "nasportal.service", "libvirtd.service", "virtqemud.service", "docker.service",
		"containerd.service", "NetworkManager.service", "networking.service", "nginx.service", "smbd.service", "wg-quick@wg0.service":
		return true
	}
	return strings.HasPrefix(u, "wg-quick@")
}

// PruefeEinheit validates a request for a unit.
func CheckUnit(a ProcessArgs) error {
	if a.Action != "restart" && a.Action != "stop" {
		return model.Errorf(model.KindInvalid, "unknown action %q", a.Action)
	}
	if !unitRe.MatchString(a.Unit) {
		return model.Errorf(model.KindInvalid, "invalid unit name")
	}
	if UnitBlocked(a.Unit) {
		return model.Errorf(model.KindDenied, "%s is protected", a.Unit)
	}
	if UnitCritical(a.Unit) && !a.Extra {
		return model.Errorf(model.KindDenied, "%s is critical and needs the additional confirmation", a.Unit)
	}
	return nil
}

// ProzessEinheit restarts or stops a systemd service.
func (d *Direct) ProcessUnit(ctx context.Context, a ProcessArgs) error {
	if err := CheckUnit(a); err != nil {
		return err
	}
	args := []string{a.Action}
	if a.Unit == "nasportal.service" {
		args = append(args, "--no-block") // the portal restarts itself: answer first
	}
	args = append(args, a.Unit)
	if out, err := d.run(ctx, "", "systemctl", args...); err != nil {
		return model.Errorf(model.KindUnavailable, "%s %s: %s", a.Action, a.Unit, out)
	}
	return nil
}

// ---- read-only ----

func (d *Direct) ProcessIO(_ context.Context) (map[int]processes.ProcIO, error) {
	return processes.LiesIO("/proc"), nil
}

func (d *Direct) ProcessDetail(_ context.Context, pid int) (processes.Detail, error) {
	det, ok := processes.LiesDetail("/proc", pid)
	if !ok {
		return det, model.Errorf(model.KindNotFound, "process %d is no longer running", pid)
	}
	return det, nil
}
