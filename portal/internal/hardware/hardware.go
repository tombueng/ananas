// Package hardware reads the state of the ds218plus-hw service and passes
// commands to it.
//
// Protocol of ds218plus-hw:
//   - /run/ds218plus/state.json is rewritten atomically every 10 s.
//   - /run/ds218plus/cmd holds one command line; the service polls it every
//     0.15 s, executes it and deletes the file.
package hardware

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"nasportal/internal/model"
)

// StaleAfter: the service writes every 10 s; older data means it hangs.
const StaleAfter = 35 * time.Second

// Fan limits of the MCU (below 15 % it reports a fan failure).
const (
	FanMin = 15
	FanMax = 99
)

// ParseCommand validates a command and returns the exact line for the cmd file.
// Accepted: beep, led-test, auto, fan <15..99>.
func ParseCommand(name string, value int) (string, error) {
	switch name {
	case "beep", "led-test", "auto":
		return name, nil
	case "fan":
		if value < FanMin || value > FanMax {
			return "", model.Errorf(model.KindInvalid, "fan speed must be between %d and %d %%", FanMin, FanMax)
		}
		return "fan " + strconv.Itoa(value), nil
	}
	return "", model.Errorf(model.KindInvalid, "unknown hardware command %q", name)
}

// ParseLine validates a complete command line (as received by the helper).
func ParseLine(line string) (string, error) {
	f := strings.Fields(line)
	if len(f) == 0 || strings.ContainsAny(line, "\n\r\x00") {
		return "", model.Errorf(model.KindInvalid, "empty or malformed command")
	}
	switch {
	case len(f) == 1:
		return ParseCommand(f[0], 0)
	case len(f) == 2 && f[0] == "fan":
		v, err := strconv.Atoi(f[1])
		if err != nil {
			return "", model.Errorf(model.KindInvalid, "fan speed must be a number")
		}
		return ParseCommand("fan", v)
	}
	return "", model.Errorf(model.KindInvalid, "unknown hardware command %q", line)
}

// WriteCommand hands a validated line to the service. If a previous command
// has not been picked up yet, it waits up to wait, then gives up with
// KindBusy. The file appears atomically (write to temp file + rename), so the
// service never reads a half-written line.
func WriteCommand(path, line string, wait time.Duration) error {
	line, err := ParseLine(line)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return model.Errorf(model.KindUnavailable, "hardware service directory %s missing – is ds218plus-hw running?", dir)
	}
	deadline := time.Now().Add(wait)
	for {
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			break
		}
		if time.Now().After(deadline) {
			return model.Errorf(model.KindBusy, "previous hardware command not yet processed")
		}
		time.Sleep(50 * time.Millisecond)
	}
	tmp, err := os.CreateTemp(dir, ".cmd-*")
	if err != nil {
		return fmt.Errorf("create command file: %w", err)
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(line + "\n"); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// ReadState loads state.json and judges its freshness.
func ReadState(path, modelName string, now time.Time) model.Hardware {
	hw := model.Hardware{Model: modelName}
	if path == "" {
		hw.None = true // no hardware service on this machine (see Detect)
		return hw
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			hw.Error = "state file missing – ds218plus-hw not running"
		} else {
			hw.Error = err.Error()
		}
		return hw
	}
	st, err := ParseState(data)
	if err != nil {
		hw.Error = err.Error()
		return hw
	}
	hw.Available = true
	hw.State = &st
	hw.Age = now.Sub(time.Unix(st.Time, 0)).Seconds()
	if hw.Age < 0 {
		hw.Age = 0
	}
	hw.Stale = hw.Age > StaleAfter.Seconds()
	hw.FanManual = st.FanMode != "" && st.FanMode != "auto"
	hw.BootFallback = bootFallback(filepath.Join(filepath.Dir(path), "startversuch"))
	return hw
}

// bootFallback reports whether the boot-attempt counter recorded a fallback start ("2").
func bootFallback(path string) bool {
	b, err := os.ReadFile(path)
	return err == nil && strings.TrimSpace(string(b)) == "2"
}

// ParseState decodes state.json.
func ParseState(data []byte) (model.HWState, error) {
	var st model.HWState
	if err := json.Unmarshal(data, &st); err != nil {
		return st, fmt.Errorf("state file unreadable: %w", err)
	}
	if st.Time == 0 {
		return st, errors.New("state file has no timestamp")
	}
	return st, nil
}

// BayOfPort maps a libata port name ("ata1") to the bay number (1).
func BayOfPort(port string) int {
	n, err := strconv.Atoi(strings.TrimPrefix(port, "ata"))
	if err != nil || !strings.HasPrefix(port, "ata") {
		return 0
	}
	return n
}
